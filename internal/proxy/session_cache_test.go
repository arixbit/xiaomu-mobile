package proxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionPlaylistIsolation(t *testing.T) {
	for _, mode := range []string{"preview", "closed", "concurrent"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			got, release := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := hits.Add(1)
				if mode != "preview" && n == 1 {
					close(got)
					select {
					case <-release:
					case <-time.After(3 * time.Second):
						t.Error("release timeout")
					}
				}
				w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
				fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nbody%d.ts\n#EXT-X-ENDLIST\n", n)
			}))
			defer srv.Close()
			p, e := StartSessions()
			if e != nil {
				t.Fatal(e)
			}
			defer p.Close()
			id, u := p.RegisterSession(SessionConfig{URL: srv.URL + "/v.m3u8"})
			c := http.Client{Timeout: 5 * time.Second}
			get := func(url string) int {
				r, e := c.Get(url)
				if e != nil {
					t.Error(e)
					return 0
				}
				defer r.Body.Close()
				b, e := io.ReadAll(r.Body)
				if e != nil || r.StatusCode != 200 {
					t.Error(e, r.StatusCode)
					return 0
				}
				for i := 1; i <= 3; i++ {
					if strings.Contains(string(b), fmt.Sprintf("body%d.ts", i)) {
						return i
					}
				}
				t.Error("unknown body")
				return 0
			}
			if mode == "preview" {
				a, b := get(u+"?preview=1"), get(u)
				t.Logf("preview=%d main=%d upstream=%d", a, b, hits.Load())
				if a != 1 || b != 2 || hits.Load() != 2 {
					t.Error("unexpected playlist cache behavior")
				}
				return
			}
			res := make(chan int, 1)
			go func() { res <- get(u) }()
			select {
			case <-got:
			case <-time.After(3 * time.Second):
				t.Fatal("no request")
			}
			if mode == "closed" {
				p.RemoveSession(id)
				close(release)
				a := <-res
				p.mu.RLock()
				n := len(p.playlists)
				p.mu.RUnlock()
				t.Logf("late GET=%d cache entries after remove=%d", a, n)
				if n != 0 {
					t.Error("unexpected playlist cache behavior")
				}
				return
			}
			second := make(chan int, 1)
			go func() { second <- get(u) }()
			close(release)
			b := <-second
			a := <-res
			last := get(u)
			t.Logf("slow=%d fast=%d cached=%d upstream=%d", a, b, last, hits.Load())
			if a != 1 || b != 1 || last != 1 || hits.Load() != 1 {
				t.Error("unexpected playlist cache behavior")
			}
		})
	}
}

func TestAdDiscoveryWaiters(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var hits atomic.Int32
	raw := header + seq("show/ep", 1, 20) + cue(20, seq("insert/spot", 1, 2)) + seq("show/ep", 21, 20) + endTag
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-time.After(3 * time.Second):
				t.Error("upstream timeout")
			}
		}
		fmt.Fprint(w, raw)
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/v.m3u8", SmartAds: true})
	first := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); p.ServeHTTP(first, httptest.NewRequest("GET", u, nil)) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("missing first request")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", u, nil))
	if _, ok := p.AdPlan(id); ok || hits.Load() != 1 {
		t.Fatal("canceled waiter published")
	}
	_, other := p.RegisterSession(SessionConfig{URL: up.URL + "/v.m3u8"})
	if len(fixtureURIs(getFixture(t, other))) != 42 {
		t.Fatal("policy leak")
	}
	second := httptest.NewRecorder()
	releaseSecond := make(chan struct{})
	go func() { defer close(releaseSecond); p.ServeHTTP(second, httptest.NewRequest("GET", u, nil)) }()
	close(release)
	<-done
	<-releaseSecond
	if hits.Load() != 2 || first.Body.String() != second.Body.String() || len(fixtureURIs(first.Body.String())) != 40 {
		t.Fatal("inconsistent first reads", hits.Load())
	}
}

func markedVODFixture() string {
	return header + seq("show/main", 1, 20) + cue(20, seq("insert/spot", 1, 2)) + seq("show/main", 21, 20) + endTag
}

func TestSessionBypassedMasterRefresh(t *testing.T) {
	var rootHits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.m3u8" {
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n/live.m3u8?variant=fixture%d\n", rootHits.Add(1))
			return
		}
		fmt.Fprint(w, strings.TrimSuffix(markedVODFixture(), endTag)) // child is live.
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/index.m3u8", SmartAds: true})
	first := fixtureURIs(getFixture(t, u))[0]
	if len(fixtureURIs(getFixture(t, first))) != 42 {
		t.Fatal("live child changed")
	}
	if plan, ready := p.AdPlan(id); !ready || len(plan.Cuts) != 0 {
		t.Fatal("expected bypass", plan, ready)
	}
	p.mu.Lock()
	clear(p.playlists)
	p.mu.Unlock() // model TTL expiry of the ordinary, non-pinned cache.
	second := fixtureURIs(getFixture(t, u))[0]
	if rootHits.Load() != 2 || first == second {
		t.Fatalf("after bypass and TTL expiry, root never refreshed: hits=%d changed=%v", rootHits.Load(), first != second)
	}
}

func TestSessionMP4ConcurrentRanges(t *testing.T) {
	for _, tc := range []struct{ enable, warm bool }{{true, true}, {true, false}, {false, true}, {false, false}} {
		enable := tc.enable
		t.Run(fmt.Sprintf("enabled=%t/warm=%t", enable, tc.warm), func(t *testing.T) {
			first, second, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "video/mp4")
				switch r.Header.Get("Range") {
				case "bytes=0-127":
					close(first)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					w.Header().Set("Content-Range", "bytes 0-127/256")
					w.WriteHeader(http.StatusPartialContent)
				case "bytes=128-255":
					close(second)
					w.Header().Set("Content-Range", "bytes 128-255/256")
					w.WriteHeader(http.StatusPartialContent)
				default:
					fmt.Fprint(w, strings.Repeat("b", 256))
					return
				}
				fmt.Fprint(w, strings.Repeat("b", 128))
			}))
			defer up.Close()
			p, err := StartSessions()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/movie.mp4", SmartAds: enable})
			if tc.warm {
				getFixture(t, u)
				if plan, ready := p.AdPlan(id); !ready || len(plan.Cuts) != 0 {
					t.Fatal("MP4 should be classified", ready)
				}
			}
			c := &http.Client{Timeout: 3 * time.Second}
			get := func(rg string, done chan error) {
				req, e := http.NewRequest(http.MethodGet, u, nil)
				if e != nil {
					done <- e
					return
				}
				req.Header.Set("Range", rg)
				r, e := c.Do(req)
				if e != nil {
					done <- e
					return
				}
				defer r.Body.Close()
				if r.StatusCode != http.StatusPartialContent {
					done <- fmt.Errorf("status %d", r.StatusCode)
					return
				}
				_, e = io.Copy(io.Discard, r.Body)
				done <- e
			}
			a, b := make(chan error, 1), make(chan error, 1)
			go get("bytes=0-127", a)
			select {
			case <-first:
			case <-time.After(time.Second):
				close(release)
				t.Fatal("first range didn't reach upstream")
			}
			go get("bytes=128-255", b)
			blocked := false
			select {
			case <-second:
			case <-time.After(500 * time.Millisecond):
				blocked = true
			}
			close(release)
			if e := <-a; e != nil {
				t.Fatal(e)
			}
			if e := <-b; e != nil {
				t.Fatal(e)
			}
			if blocked {
				t.Error("second non-HLS range did not reach upstream until first released")
			}
		})
	}
}

func TestSessionWarmPreviewChildren(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.m3u8" {
			fmt.Fprint(w, header+seq("show/main", 1, 1)+endTag)
			return
		}
		fmt.Fprint(w, strings.Repeat("b", 128))
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/index.m3u8"})
	getFixture(t, u)
	before, _ := p.SessionBytesDownloaded(id)
	getFixture(t, fixtureURIs(getFixture(t, u+"?preview=1"))[0])
	after, _ := p.SessionBytesDownloaded(id)
	if body := getFixture(t, u); strings.Contains(body, "preview=1") {
		t.Fatal("preview polluted formal cache")
	}
	if before != after {
		t.Fatalf("warm playlist preview child counted as main playback: %d extra bytes", after-before)
	}
}

func TestSessionPendingMasterVersionConsistency(t *testing.T) {
	var rootHits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.m3u8" {
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n/child.m3u8?version=fixture%d\n", rootHits.Add(1))
			return
		}
		fmt.Fprint(w, markedVODFixture())
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/index.m3u8", SmartAds: true})
	first := fixtureURIs(getFixture(t, u))[0]
	if _, ready := p.AdPlan(id); ready {
		t.Fatal("master alone decided")
	}
	p.mu.Lock()
	clear(p.playlists)
	p.mu.Unlock() // simulate the shared cache expiring or being evicted before the first child GET.
	second := fixtureURIs(getFixture(t, u))[0]
	b := len(fixtureURIs(getFixture(t, second)))
	a := len(fixtureURIs(getFixture(t, first)))
	plan, ready := p.AdPlan(id)
	if first != second || rootHits.Load() != 1 || a != 40 || b != 40 || !ready || plan.Playable != 400*time.Second {
		t.Fatalf("same session, emitted child URLs differ=%t, earlier child=%d segments, later child=%d segments, published clock=%v, ready=%v", first != second, a, b, plan.Playable, ready)
	}
}

func TestSessionNonzeroRangeCannotDecidePlaylist(t *testing.T) {
	raw := markedVODFixture()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "resource", time.Time{}, strings.NewReader(raw))
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	reg := func() (string, string) {
		return p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
	}
	id, u := reg()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=64-191")
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	part, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 206 || string(part) != raw[64:192] {
		t.Fatal("unexpected partial response", resp.StatusCode, err)
	}
	p.ConfirmRangePlayback(id) // A premature Ready cannot turn a middle slice into a file header.
	_, early := p.AdPlan(id)
	got := len(fixtureURIs(getFixture(t, u)))
	_, control := reg()
	if n := len(fixtureURIs(getFixture(t, control))); n != 40 {
		t.Fatal("control didn't filter", n)
	}
	if early || got != 40 {
		t.Fatalf("nonzero partial response prematurely decided=%t, next complete request=%d segments (control 40)", early, got)
	}
}

func TestSessionNonAuthoritativePlaylist(t *testing.T) {
	raw := markedVODFixture()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/typed" {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		if r.Header.Get("Range") != "" {
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, raw[:80])
			return
		}
		w.WriteHeader(http.StatusNonAuthoritativeInfo)
		fmt.Fprint(w, raw)
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, path := range []string{"/typed", "/sniffed", "/retry"} {
		t.Run(path[1:], func(t *testing.T) {
			id, u := p.RegisterSession(SessionConfig{URL: up.URL + path, SmartAds: true})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
			if path == "/retry" {
				req.Header.Set("Range", "bytes=0-79")
			}
			w := httptest.NewRecorder()
			p.ServeHTTP(w, req)
			plan, ready := p.AdPlan(id)
			n := len(fixtureURIs(w.Body.String()))
			if w.Code != http.StatusOK || !ready || n != 40 || plan.Playable != 400*time.Second {
				t.Fatalf("status=%d ready=%t segments=%d playable=%v", w.Code, ready, n, plan.Playable)
			}
		})
	}
}

func TestSessionRangeDiscoveryJoinsFullFetch(t *testing.T) {
	raw := markedVODFixture()
	var probes, full atomic.Int32
	both := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			if probes.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
			case <-r.Context().Done():
				return
			}
		} else {
			full.Add(1)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "resource", time.Time{}, strings.NewReader(raw))
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
	c := http.Client{Timeout: 3 * time.Second}
	results := make(chan string, 2)
	for range 2 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=0-127")
		go func() {
			resp, err := c.Do(req)
			if err != nil {
				t.Error(err)
				results <- ""
				return
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Error(err)
			}
			results <- string(body)
		}()
	}
	a, b := <-results, <-results
	plan, ready := p.AdPlan(id)
	if a != b || len(fixtureURIs(a)) != 40 || full.Load() != 1 || !ready || len(plan.Cuts) != 1 {
		t.Fatal("concurrent playlist discovery diverged", full.Load(), ready, len(plan.Cuts))
	}
}

func TestSessionExpiredVariant(t *testing.T) {
	for _, status := range []int{http.StatusGone, http.StatusNotFound, http.StatusForbidden, http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var roots, firstHits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/index.m3u8":
					fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n/child%d.m3u8\n", roots.Add(1))
				case "/child1.m3u8":
					// HEAD, preview and the first formal GET fail. The old
					// origin can come back, but must not expose a second clock.
					if firstHits.Add(1) <= 3 {
						w.WriteHeader(status)
						return
					}
					fmt.Fprint(w, markedVODFixture())
				case "/child2.m3u8":
					fmt.Fprint(w, markedVODFixture())
				default:
					w.WriteHeader(status)
				}
			}))
			defer up.Close()
			p, err := StartSessions()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			id, root := p.RegisterSession(SessionConfig{URL: up.URL + "/index.m3u8", SmartAds: true})
			child := func() string {
				t.Helper()
				urls := fixtureURIs(getFixture(t, root))
				if len(urls) != 1 {
					t.Fatal("unexpected child count", len(urls))
				}
				return urls[0]
			}
			checkStatus := func(method, url string, want int) {
				t.Helper()
				w := httptest.NewRecorder()
				p.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, url, nil))
				if w.Code != want {
					t.Fatalf("status %d, want %d", w.Code, want)
				}
			}
			old := child()
			checkStatus(http.MethodHead, old, status)
			checkStatus(http.MethodGet, previewURL(old), status)
			checkStatus(http.MethodGet, p.Base()+"/s/"+id+"/sub?url="+up.URL+"/other", status)
			if _, ready := p.AdPlan(id); ready || child() != old || roots.Load() != 1 {
				t.Fatal("non-authoritative failure changed pending master")
			}
			checkStatus(http.MethodGet, old, status)
			// Retry immediately, without clearing the ordinary TTL cache.
			next := child()
			if _, ready := p.AdPlan(id); ready || old == next || roots.Load() != 2 {
				t.Fatal("failed variant did not release pending master", roots.Load(), ready)
			}
			checkStatus(http.MethodGet, old, http.StatusGone)
			if _, ready := p.AdPlan(id); ready {
				t.Fatal("expired child decided replacement plan")
			}
			if n := len(fixtureURIs(getFixture(t, next))); n != 40 {
				t.Fatal("replacement was not filtered", n)
			}
			checkStatus(http.MethodGet, old, http.StatusGone)
			if plan, ready := p.AdPlan(id); !ready || plan.Playable != 400*time.Second || child() != next || firstHits.Load() != 3 {
				t.Fatal("stale URL mixed with replacement", ready, firstHits.Load())
			}
			_, original := p.OriginalSession(id)
			if n := len(fixtureURIs(getFixture(t, fixtureURIs(getFixture(t, original))[0]))); n != 42 {
				t.Fatal("replacement lost original", n)
			}
		})
	}
}

func TestSessionLateRangeUsesSnapshot(t *testing.T) {
	for _, master := range []bool{false, true} {
		t.Run(fmt.Sprint(master), func(t *testing.T) {
			raw := markedVODFixture()
			if master {
				raw = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n/child.m3u8?padding=" + strings.Repeat("x", 160) + "\n"
			}
			entered, release := make(chan struct{}), make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/child.m3u8" {
					fmt.Fprint(w, markedVODFixture())
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				if r.Header.Get("Range") != "" {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes 64-191/%d", len(raw)))
					w.WriteHeader(http.StatusPartialContent)
					w.(http.Flusher).Flush()
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					fmt.Fprint(w, raw[64:192])
					return
				}
				fmt.Fprint(w, raw)
			}))
			defer up.Close()
			p, err := StartSessions()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			id, root := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, root, nil)
			req.Header.Set("Range", "bytes=64-191")
			late := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { defer close(done); p.ServeHTTP(late, req) }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			out := getFixture(t, root)
			if master {
				getFixture(t, fixtureURIs(out)[0])
			}
			if plan, ready := p.AdPlan(id); !ready || plan.Playable != 400*time.Second {
				t.Fatal("missing plan", ready)
			}
			close(release)
			<-done
			if late.Code != http.StatusOK || late.Body.String() != out || late.Header().Get("Content-Range") != "" || late.Header().Get("Content-Length") != fmt.Sprint(len(out)) {
				t.Fatal("inflight range served origin bytes after snapshot", late.Code)
			}
		})
	}
}

func TestSessionVariantRetrySameOriginURL(t *testing.T) {
	var roots, attempts atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Error("local variant revision sent upstream")
		}
		if r.URL.Path == "/root" {
			roots.Add(1)
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n/child\n")
			return
		}
		switch attempts.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			w.WriteHeader(http.StatusGone)
		default:
			fmt.Fprint(w, markedVODFixture())
		}
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id, root := p.RegisterSession(SessionConfig{URL: up.URL + "/root", SmartAds: true})
	first := fixtureURIs(getFixture(t, root))[0]
	try := func() int {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, first, nil))
		return w.Code
	}
	if try() != http.StatusServiceUnavailable || fixtureURIs(getFixture(t, root))[0] != first || roots.Load() != 1 {
		t.Fatal("transient failure retired healthy master")
	}
	if try() != http.StatusGone {
		t.Fatal("expected permanent loss")
	}
	next := fixtureURIs(getFixture(t, root))[0]
	if next == first || try() != http.StatusGone || attempts.Load() != 2 {
		t.Fatal("retired request reused by replacement")
	}
	if len(fixtureURIs(getFixture(t, next))) != 40 {
		t.Fatal("new revision not filtered")
	}
	if plan, ready := p.AdPlan(id); !ready || len(plan.Cuts) != 1 || roots.Load() != 2 {
		t.Fatal("replacement plan missing")
	}
}

func TestSessionSniffedAcceptedPlaylist(t *testing.T) {
	raw := markedVODFixture()
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusAccepted)
		}
		fmt.Fprint(w, raw)
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil))
	body := w.Body.String()
	plan, ready := p.AdPlan(id)
	if w.Code != http.StatusOK || !strings.HasPrefix(body, "#EXTM3U\n") || len(fixtureURIs(body)) != 42 || !ready || len(plan.Cuts) != 0 {
		t.Fatalf("first status=%d prefix=%t segments=%d ready=%t cuts=%v", w.Code, strings.HasPrefix(body, "#EXTM3U\n"), len(fixtureURIs(body)), ready, plan.Cuts)
	}
	p.mu.RLock()
	cached := len(p.playlists)
	p.mu.RUnlock()
	if cached != 0 {
		t.Fatalf("202 response should not be cached, got %d entries", cached)
	}

	w2 := httptest.NewRecorder()
	p.ServeHTTP(w2, httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil))
	body2 := w2.Body.String()
	plan2, ready2 := p.AdPlan(id)
	if w2.Code != http.StatusOK || len(fixtureURIs(body2)) != 42 || !ready2 || len(plan2.Cuts) != 0 {
		t.Fatalf("second status=%d segments=%d ready=%t cuts=%v", w2.Code, len(fixtureURIs(body2)), ready2, plan2.Cuts)
	}
}

func TestSessionLargeRangePlaylistClosesBeforeRetry(t *testing.T) {
	closed := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Header.Get("Range") != "" {
			defer close(closed)
			w.Header().Set("Content-Range", "bytes 0-524287/600000")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n", strings.Repeat("#EXTINF:10,\nshow/ep.ts\n", 12000))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			return
		}
		select {
		case <-closed:
			fmt.Fprint(w, markedVODFixture())
		case <-time.After(400 * time.Millisecond):
			w.WriteHeader(http.StatusTooManyRequests)
			t.Errorf("first range is still open while requesting full playlist")
		}
	}))
	defer up.Close()
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.readTimeout = time.Second
	_, u := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	r.Header.Set("Range", "bytes=0-524287")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != http.StatusOK || len(fixtureURIs(w.Body.String())) != 40 {
		t.Fatalf("retry result = %d segments = %d, want 200 and 40", w.Code, len(fixtureURIs(w.Body.String())))
	}
}

func TestSessionIncompleteAcceptedPlaylistDoesNotLock(t *testing.T) {
	for _, mode := range []string{"empty", "unfinished", "oversize", "oversize_200", "valid", "preview"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			raw := markedVODFixture()
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/octet-stream")
				if hits.Add(1) == 1 {
					if mode != "oversize_200" {
						w.WriteHeader(http.StatusAccepted)
					}
					switch mode {
					case "empty":
						fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n")
						return
					case "unfinished":
						fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\n")
						return
					case "oversize", "oversize_200":
						w.(http.Flusher).Flush()
						fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nshow/ep1.ts\n#", strings.Repeat("x", playlistLimit), "\n#EXT-X-ENDLIST\n")
						return
					}
				}
				fmt.Fprint(w, raw)
			}))
			defer up.Close()
			p, err := StartSessions()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
			get := func(uri string) (int, int, bool, int) {
				w := httptest.NewRecorder()
				p.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, uri, nil))
				plan, ready := p.AdPlan(id)
				return w.Code, len(fixtureURIs(w.Body.String())), ready, len(plan.Cuts)
			}
			first := u
			if mode == "preview" {
				first += "?preview=1"
			}
			code1, uris1, ready1, _ := get(first)
			code2, uris2, ready2, cuts2 := get(u)
			t.Logf("first status=%d uris=%d decided=%v, second status=%d uris=%d decided=%v cuts=%d hits=%d",
				code1, uris1, ready1, code2, uris2, ready2, cuts2, hits.Load())
			switch mode {
			case "valid":
				if code1 != http.StatusOK || !ready1 || code2 != http.StatusOK || !ready2 || uris2 != 42 || cuts2 != 0 {
					t.Fatalf("valid 202 did not lock original: first=(%d,%v) second=(%d,%d,%v,%d)", code1, ready1, code2, uris2, ready2, cuts2)
				}
			case "preview":
				if code1 != http.StatusOK || ready1 || code2 != http.StatusOK || !ready2 || uris2 != 40 || cuts2 != 1 {
					t.Fatalf("preview 202 locked session: first=(%d,%v) second=(%d,%d,%v,%d)", code1, ready1, code2, uris2, ready2, cuts2)
				}
			default:
				if code1 != http.StatusBadGateway || ready1 || code2 != http.StatusOK || !ready2 || uris2 != 40 || cuts2 != 1 {
					t.Fatalf("incomplete/oversize response locked session: first=(%d,%v) second=(%d,%d,%v,%d)", code1, ready1, code2, uris2, ready2, cuts2)
				}
			}
		})
	}
}

func TestSessionPlaylistIntegrityMatrix(t *testing.T) {
	t.Run("invalid_responses_return_502_without_locking_or_caching", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
			child  bool
		}{
			{"202_empty", http.StatusAccepted, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n", false},
			{"202_dangling_extinf", http.StatusAccepted, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\n", false},
			{"202_truncated_uri", http.StatusAccepted, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nshow/clip%2", false},
			{"202_invalid_key_uri", http.StatusAccepted, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXT-X-KEY:METHOD=AES-128,URI=\"key%2\"\n#EXTINF:10,\nshow/ep1.ts\n", false},
			{"202_unclosed_key_quote", http.StatusAccepted, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXT-X-KEY:METHOD=AES-128,URI=\"key.key\n#EXTINF:10,\nshow/ep1.ts\n", false},
			{"202_non_http_uri", http.StatusAccepted, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nftp://example.com/seg.ts\n", false},
			{"200_dangling_extinf", http.StatusOK, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\n", false},
			{"200_dangling_before_endlist", http.StatusOK, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nshow/ep1.ts\n#EXTINF:10,\n#EXT-X-ENDLIST\n", false},
			{"200_truncated_uri", http.StatusOK, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nshow/clip%2\n#EXT-X-ENDLIST\n", false},
			{"200_master_no_variant", http.StatusOK, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\n", false},
			{"200_multi_master_dangling", http.StatusOK, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=500000\nlow.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\n", false},
			{"200_bad_map_uri", http.StatusOK, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXT-X-MAP:URI=\"init%2\"\n#EXTINF:10,\nshow/ep1.ts\n#EXT-X-ENDLIST\n", false},
			{"200_empty_key_uri", http.StatusOK, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXT-X-KEY:METHOD=AES-128,URI=\"\"\n#EXTINF:10,\nshow/ep1.ts\n#EXT-X-ENDLIST\n", false},
			{"200_oversize", http.StatusOK, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nshow/ep1.ts\n#" + strings.Repeat("x", playlistLimit) + "\n#EXT-X-ENDLIST\n", false},
			{"203_master_no_variant", http.StatusNonAuthoritativeInfo, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\n", false},
			{"203_dangling_extinf", http.StatusNonAuthoritativeInfo, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\n", false},
			{"200_valid_master_invalid_child", http.StatusOK, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\n", true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var hits atomic.Int32
				up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
					if tc.child && r.URL.Path == "/resource" {
						fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\n/child.m3u8\n")
						return
					}
					if hits.Add(1) == 1 {
						w.WriteHeader(tc.status)
						if tc.name == "200_oversize" {
							w.(http.Flusher).Flush()
						}
						fmt.Fprint(w, tc.body)
						return
					}
					fmt.Fprint(w, markedVODFixture())
				}))
				defer up.Close()
				p, err := StartSessions()
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
				get := func(uri string) *httptest.ResponseRecorder {
					w := httptest.NewRecorder()
					p.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, uri, nil))
					return w
				}
				target := u
				if tc.child {
					master := get(u)
					if master.Code != http.StatusOK {
						t.Fatalf("master status=%d", master.Code)
					}
					links := fixtureURIs(master.Body.String())
					if len(links) != 1 {
						t.Fatalf("master links=%v", links)
					}
					target = links[0]
				}
				first := get(target)
				_, early := p.AdPlan(id)
				p.mu.RLock()
				cached := len(p.playlists)
				p.mu.RUnlock()
				if first.Code != http.StatusBadGateway || early || cached != 0 {
					t.Fatalf("first code=%d earlyDecided=%t cached=%d, want 502/false/0", first.Code, early, cached)
				}
				second := get(target)
				plan, ready := p.AdPlan(id)
				if second.Code != http.StatusOK || !ready || len(plan.Cuts) != 1 || len(fixtureURIs(second.Body.String())) != 40 {
					t.Fatalf("retry code=%d ready=%t cuts=%d segs=%d, want 200/true/1/40", second.Code, ready, len(plan.Cuts), len(fixtureURIs(second.Body.String())))
				}
			})
		}
	})

	t.Run("valid_hls_structures_stay_deliverable", func(t *testing.T) {
		raw := markedVODFixture()
		cases := []struct {
			name      string
			status    int
			body      string
			wantSegs  int
			wantCuts  int
			wantCache bool
		}{
			{"202_locks_original", http.StatusAccepted, raw, 42, 0, false},
			{"200_filters", http.StatusOK, raw, 40, 1, false},
			{"203_filters", http.StatusNonAuthoritativeInfo, raw, 40, 1, false},
			{"live_no_endlist", http.StatusOK, strings.TrimSuffix(raw, endTag), 42, 0, false},
			{
				name:   "encrypted_map_byterange_query_and_data_key",
				status: http.StatusOK,
				body: "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:10\n" +
					"#EXT-X-KEY:METHOD=AES-128,URI=\"data:application/octet-stream;base64,AAAA\"\n" +
					"#EXT-X-MAP:URI=\"init.mp4?token=1\"\n" +
					"#EXTINF:10,\n#EXT-X-BYTERANGE:1000@0\nhttps://cdn.example/seg.m4s?sig=abc\n" +
					"#EXTINF:10,\nseg2.m4s?part=2\n#EXT-X-ENDLIST\n",
				wantSegs:  2,
				wantCuts:  0,
				wantCache: true,
			},
			{
				name:      "multi_variant_master",
				status:    http.StatusOK,
				body:      "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=500000\nlow.m3u8?q=1\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\nhigh.m3u8?q=2\n",
				wantSegs:  2,
				wantCuts:  0,
				wantCache: true,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
					if tc.status == http.StatusAccepted && r.Header.Get("X-Second") == "" {
						w.WriteHeader(http.StatusAccepted)
					} else {
						w.WriteHeader(tc.status)
					}
					fmt.Fprint(w, tc.body)
				}))
				defer up.Close()
				p, err := StartSessions()
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
				w := httptest.NewRecorder()
				p.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil))
				plan, ready := p.AdPlan(id)
				segs := len(fixtureURIs(w.Body.String()))
				p.mu.RLock()
				cached := len(p.playlists)
				p.mu.RUnlock()
				if w.Code != http.StatusOK || !ready || segs != tc.wantSegs || len(plan.Cuts) != tc.wantCuts {
					t.Fatalf("code=%d ready=%t segs=%d cuts=%d, want 200/true/%d/%d", w.Code, ready, segs, len(plan.Cuts), tc.wantSegs, tc.wantCuts)
				}
				if (cached > 0) != tc.wantCache {
					t.Fatalf("cached=%d wantCache=%t", cached, tc.wantCache)
				}
				if tc.status == http.StatusAccepted {
					w2 := httptest.NewRecorder()
					req2 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
					req2.Header.Set("X-Second", "1")
					p.ServeHTTP(w2, req2)
					if w2.Code != http.StatusOK || len(fixtureURIs(w2.Body.String())) != 42 {
						t.Fatalf("202 original did not stay locked: code=%d segs=%d", w2.Code, len(fixtureURIs(w2.Body.String())))
					}
				}
			})
		}
	})

	t.Run("preview_and_206_probe_do_not_lock_session", func(t *testing.T) {
		raw := markedVODFixture()
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, "resource", time.Time{}, strings.NewReader(raw))
		}))
		defer up.Close()
		p, err := StartSessions()
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		id, u := p.RegisterSession(SessionConfig{URL: up.URL + "/resource", SmartAds: true})
		prev := httptest.NewRecorder()
		p.ServeHTTP(prev, httptest.NewRequestWithContext(t.Context(), http.MethodGet, u+"?preview=1", nil))
		if _, ready := p.AdPlan(id); prev.Code != http.StatusOK || ready {
			t.Fatalf("preview locked session: code=%d ready=%t", prev.Code, ready)
		}
		probeReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
		probeReq.Header.Set("Range", "bytes=64-127")
		probe := httptest.NewRecorder()
		p.ServeHTTP(probe, probeReq)
		if _, ready := p.AdPlan(id); probe.Code != http.StatusPartialContent || ready {
			t.Fatalf("206 probe locked session: code=%d ready=%t", probe.Code, ready)
		}
		full := httptest.NewRecorder()
		p.ServeHTTP(full, httptest.NewRequestWithContext(t.Context(), http.MethodGet, u, nil))
		plan, ready := p.AdPlan(id)
		if full.Code != http.StatusOK || !ready || len(plan.Cuts) != 1 || len(fixtureURIs(full.Body.String())) != 40 {
			t.Fatalf("final full fetch code=%d ready=%t cuts=%d segs=%d", full.Code, ready, len(plan.Cuts), len(fixtureURIs(full.Body.String())))
		}
	})
}
