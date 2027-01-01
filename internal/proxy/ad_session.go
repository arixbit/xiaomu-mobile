package proxy

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

func validPlaylistURI(base, ref string) bool {
	if ref == "" || strings.ContainsAny(ref, " \t\r\n") {
		return false
	}
	ru, err := url.Parse(ref)
	if err != nil {
		return false
	}
	resolved := ru
	if !ru.IsAbs() {
		bu, err := url.Parse(base)
		if err != nil || bu.Scheme == "" || bu.Host == "" {
			return false
		}
		resolved = bu.ResolveReference(ru)
	}
	return resolved.Host != "" && (resolved.Scheme == "http" || resolved.Scheme == "https")
}

func validTagURIs(base, line string) bool {
	rest := line
	for {
		lower := strings.ToLower(rest)
		idx := strings.Index(lower, "uri=")
		if idx < 0 {
			return true
		}
		if idx > 0 {
			prev := rest[idx-1]
			if prev != ',' && prev != ':' && prev != ' ' && prev != '\t' {
				rest = rest[idx+4:]
				continue
			}
		}
		val := rest[idx+4:]
		val = strings.TrimLeft(val, " \t")
		if val == "" {
			return false
		}
		if val[0] == '"' || val[0] == '\'' {
			quote := val[0]
			end := strings.IndexByte(val[1:], quote)
			if end < 0 {
				return false
			}
			ref := val[1 : 1+end]
			ru, err := url.Parse(ref)
			if ref == "" || err != nil {
				return false
			}
			if ru.Scheme == "" || ru.Scheme == "http" || ru.Scheme == "https" {
				if !validPlaylistURI(base, ref) {
					return false
				}
			}
			rest = val[1+end+1:]
			continue
		}
		end := strings.IndexAny(val, ", \t")
		ref := val
		if end >= 0 {
			ref = val[:end]
			rest = val[end:]
		} else {
			rest = ""
		}
		ru, err := url.Parse(ref)
		if ref == "" || err != nil {
			return false
		}
		if ru.Scheme == "" || ru.Scheme == "http" || ru.Scheme == "https" {
			if !validPlaylistURI(base, ref) {
				return false
			}
		}
	}
}

// playablePlaylist checks that a playlist begins with #EXTM3U, contains at
// least one syntactically valid media or variant URI, has valid tag URIs, and
// has no dangling #EXTINF or #EXT-X-STREAM-INF entries.
func playablePlaylist(raw, base string) bool {
	sawHeader := false
	expectURI := false
	uris := 0
	for line := range strings.SplitSeq(raw, "\n") {
		trim := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if trim == "" {
			continue
		}
		if !sawHeader {
			if trim != "#EXTM3U" {
				return false
			}
			sawHeader = true
			continue
		}
		if strings.HasPrefix(trim, "#") {
			switch {
			case trim == "#EXTINF" || strings.HasPrefix(trim, "#EXTINF:") ||
				trim == "#EXT-X-STREAM-INF" || strings.HasPrefix(trim, "#EXT-X-STREAM-INF:"):
				if expectURI {
					return false
				}
				expectURI = true
			case trim == "#EXT-X-ENDLIST":
				if expectURI {
					return false
				}
			case strings.HasPrefix(trim, "#EXT-X-KEY:") ||
				strings.HasPrefix(trim, "#EXT-X-MAP:") ||
				strings.HasPrefix(trim, "#EXT-X-MEDIA:") ||
				strings.HasPrefix(trim, "#EXT-X-I-FRAME-STREAM-INF:"):
				if !validTagURIs(base, trim) {
					return false
				}
			}
			continue
		}
		if !validPlaylistURI(base, trim) {
			return false
		}
		uris++
		expectURI = false
	}
	return sawHeader && uris > 0 && !expectURI
}

// A single root and, at most, its sole muxed variant can publish a
// timeline. Neither the TTL cache nor arbitrary /sub requests decide it.
type playlistSnapshot struct {
	base, raw, output string
}
type adSession struct {
	enabled, decided    bool
	rangeRead           bool
	plan                AdPlan
	child               string
	revision            uint64 // changes only when a pending variant expires
	rootList, childList playlistSnapshot
}

// ConfirmRangePlayback lets a decoder that opened a file entirely via
// ranges use the original clock. A partial HTTP response alone cannot
// distinguish a media file from the middle of an extensionless playlist.
func (p *Proxy) ConfirmRangePlayback(id string) {
	s, ok := p.session(id)
	if !ok {
		return
	}
	select {
	case s.discovery <- struct{}{}:
		defer func() { <-s.discovery }()
	default:
		return // a complete response is being classified
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ads.rangeRead && !s.ads.decided && s.ads.child == "" {
		s.direct = true
		s.ads.bypass()
	}
}

func (p *Proxy) AdPlan(id string) (AdPlan, bool) {
	s, ok := p.session(id)
	if !ok {
		return AdPlan{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	plan := s.ads.plan
	plan.Cuts = slices.Clone(plan.Cuts)
	return plan, !s.ads.enabled || s.ads.decided
}

// OriginalSession remounts the bytes that produced the plan under a fresh
// id. Re-wrap relative URIs against the redirect destination, but keep the
// credential origin bound to the original request.
func (p *Proxy) OriginalSession(id string) (string, string) {
	s, ok := p.session(id)
	if !ok {
		return "", ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.ads.plan.Cuts) == 0 {
		return "", ""
	}
	original := adSession{decided: true, child: s.ads.child, rootList: s.ads.rootList, childList: s.ads.childList}
	original.rootList.output = ""
	original.childList.output = ""
	return p.registerSession(SessionConfig{URL: s.targetURL, Headers: s.headers, Filename: s.filename, ParserHeaders: s.parser}, original)
}

type playlistRequest struct {
	key        string
	variantTag string // local revision on a single-variant URI
	revision   uint64
	session    *proxySession
	child      bool
	scoped     bool // Lifetime/Spider sandboxed playlist neutralized by wrapSub
	probe      bool // unknown root Range, defer discovery until response headers or prefix
	gate       chan struct{}
}

func (r *playlistRequest) release() {
	if r.gate != nil {
		<-r.gate
		r.gate = nil
	}
}

func writeHLS(w http.ResponseWriter, out string, head bool) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(http.StatusOK)
	if !head {
		_, _ = io.WriteString(w, out)
	}
}

// Serialize playlist discovery and cache misses. HEAD and speculative
// ranges can read a snapshot without waiting for media data.
func (r *playlistRequest) begin(ctx context.Context, w http.ResponseWriter, s *proxySession, target string, sub, head bool, wrap func(string) string) bool {
	s.mu.RLock()
	allowed := !sub || s.ads.child == target
	direct := s.direct
	pending := s.ads.enabled && !s.ads.decided
	revision := s.ads.revision
	s.mu.RUnlock()
	versioned := sub && (r.variantTag != "" || allowed && s.ads.enabled)
	if versioned && r.variantTag != strconv.FormatUint(revision, 10) {
		http.Error(w, "variant expired", http.StatusGone)
		return false
	}
	if !allowed {
		// A speculative sub request cannot seed discovery.
		if pending {
			r.key = ""
		}
		return true
	}
	if direct {
		return true
	}
	if !head && !r.probe {
		select {
		case s.discovery <- struct{}{}:
			r.gate = s.discovery
		case <-s.removed:
			http.Error(w, "session closed", http.StatusGone)
			return false
		case <-ctx.Done():
			return false
		}
	}
	s.mu.RLock()
	// Recheck after waiting: the preceding request may have refreshed
	// the master or classified this stream as an ordinary media file.
	if sub && revision != s.ads.revision {
		s.mu.RUnlock()
		r.release()
		http.Error(w, "variant expired", http.StatusGone)
		return false
	}
	if s.direct || sub && s.ads.child != target {
		s.mu.RUnlock()
		r.release()
		r.key = ""
		return true
	}
	// Even a provisional master has already exposed its unique child.
	// Keep that pair across cache eviction until the child commits or bypasses.
	snap := s.ads.rootList
	if sub {
		snap = s.ads.childList
	}
	revision = s.ads.revision
	s.mu.RUnlock()
	if snap.raw != "" {
		r.release()
		if snap.output == "" {
			snap.output = rewriteM3U8(snap.raw, snap.base, wrap)
		}
		writeHLS(w, snap.output, head)
		return false
	}
	if !head {
		if r.session != nil && r.revision != revision {
			// An old speculative range may not republish a retired master.
			r.release()
			http.Error(w, "variant expired", http.StatusGone)
			return false
		}
		r.session = s
		r.child = sub
		r.revision = revision
	}
	return true
}

// Only a formal GET holding discovery for the authorized child can
// retire its master. A transient upstream failure can retry the same URI.
func (r *playlistRequest) expireVariant(status int) {
	if !r.child || r.session == nil {
		return
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
	default:
		return
	}
	s := r.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ads.enabled && !s.ads.decided && s.ads.revision == r.revision {
		s.ads.child = ""
		s.ads.rootList = playlistSnapshot{}
		s.ads.rangeRead = false
		s.ads.revision++
	}
}

// A provisional master is needed for recovery only if its child was
// filtered. On bypass the ordinary cache controls subsequent refreshes.
func (a *adSession) bypass() {
	a.decided = true
	a.child = ""
	a.rootList = playlistSnapshot{}
}

func (r *playlistRequest) directMedia(complete, leadingRange bool) {
	if s := r.session; s != nil {
		s.mu.Lock()
		if complete {
			s.direct = !r.child
			s.ads.bypass()
		} else if leadingRange && !r.child && s.ads.enabled && !s.ads.decided && s.ads.child == "" {
			s.ads.rangeRead = true
		}
		s.mu.Unlock()
	}
	r.release()
}

func (r *playlistRequest) rewrite(ctx context.Context, base, raw string, wrap func(string) string, complete bool) string {
	s := r.session
	if s == nil || !s.ads.enabled {
		return rewriteM3U8(raw, base, wrap)
	}
	s.mu.RLock()
	decided := s.ads.decided
	s.mu.RUnlock()
	if decided {
		return rewriteM3U8(raw, base, wrap)
	}
	if !complete {
		// Once a validated original playlist is ready to hand to the player on
		// a formal request, lock this session to the original timeline without
		// filtering or caching it as a complete 200/203 representation.
		r.key = ""
		output := rewriteM3U8(raw, base, wrap)
		if ctx.Err() == nil {
			s.mu.Lock()
			select {
			case <-s.removed:
			default:
				if !s.ads.decided {
					s.ads.bypass()
				}
			}
			s.mu.Unlock()
		}
		return output
	}
	var variant string
	if !r.child {
		variant = singleVariant(raw, base)
	}
	if variant != "" {
		// A refreshed master may even reuse the same origin URL. Keep
		// old player retries distinguishable without retaining a URL list.
		local := wrap
		tag := "&variant=" + strconv.FormatUint(r.revision, 10)
		wrap = func(raw string) string { return local(raw) + tag }
	}
	var plan AdPlan
	result := raw
	if variant == "" {
		result, plan = filterVOD(raw, base)
	}
	output := rewriteM3U8(result, base, wrap)
	if ctx.Err() != nil {
		r.key = ""
		return output
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.removed:
		return rewriteM3U8(raw, base, wrap)
	default:
	}
	snap := playlistSnapshot{base, raw, output}
	switch {
	case variant != "":
		s.ads.child = variant
		s.ads.rootList = snap // provisional until the child commits
		r.key = ""            // never replay a retired master from the TTL cache
	case len(plan.Cuts) == 0:
		s.ads.bypass()
	default:
		s.ads.plan = plan
		s.ads.decided = true
		if r.child {
			s.ads.childList = snap
		} else {
			s.ads.rootList = snap
		}
		r.key = ""
	}
	return output
}
