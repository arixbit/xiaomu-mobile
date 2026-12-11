// Poster loading for remote cover images. Replaces ui/netimage: its
// cache abandons pictures that are not re-asked for within 2 seconds,
// which fits continuously-rendered views but not this app's
// render-on-update shell — slow CDNs lost the race and covers stayed
// placeholders. This loader fetches once per URL (browser UA +
// same-origin Referer for anti-hotlink CDNs), decodes, keeps the
// bitmap in memory, saves reusable originals on disk, and asks the
// shell to redraw when the cover lands.
// Failures are logged once per URL.
package main

import (
	"container/list"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

type posterEntry struct {
	src    ui.ImageSource
	recent *list.Element
	bytes  int
}

type posterCache struct {
	mu       sync.Mutex
	entries  map[string]*posterEntry
	client   *http.Client
	loads    chan struct{}
	recent   list.List
	bytes    int
	pending  int
	requests map[string]*posterRequest

	diskDir string
	diskMu  sync.Mutex
}

type posterRequest struct {
	done chan struct{}
	data []byte
	err  error
}

var posters = &posterCache{
	entries: map[string]*posterEntry{},
	client:  &http.Client{Timeout: 30 * time.Second},
	loads:   make(chan struct{}, 4),
}

const posterUA = "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36"

const (
	posterCacheMaxEntries = 192
	posterCacheMaxBytes   = 32 << 20
	posterPrefetchMargin  = 120
	posterMaxPending      = 24
)

// posterImage renders the cover at rawURL, or a placeholder box while
// it loads (or after it failed). maxSide bounds the decoded bitmap.
func posterImage(c *ui.Context, rawURL string, maxSide int) ui.Element {
	return cachedPosterImage(c, rawURL, rawURL, maxSide)
}

// Keep the hero's decode separate from thumbnails of the same URL.
func largePosterImage(c *ui.Context, rawURL string) ui.Element {
	return cachedPosterImage(c, rawURL, "detail:"+rawURL, 1080)
}

func cachedPosterImage(c *ui.Context, rawURL, key string, maxSide int) ui.Element {
	return posterImageWith(c, rawURL, key, maxSide, nil)
}

// load, when supplied, keeps authenticated artwork in the memory cache only.
func posterImageWith(c *ui.Context, rawURL, key string, maxSide int, load func() (ui.ImageSource, error)) ui.Element {
	return posterImageFit(c, rawURL, key, maxSide, ui.Cover, nil, load)
}

func posterImageFit(c *ui.Context, rawURL, key string, maxSide int, fit ui.Fit, fallback ui.ImageSource, load func() (ui.ImageSource, error)) ui.Element {
	if rawURL == "" {
		if fallback != nil {
			return ui.Image(c, fallback).Fit(fit).Role(ui.RoleImage)
		}
		return ui.Box(c).Background(colPlaceholder).Role(ui.RoleImage)
	}
	posters.mu.Lock()
	entry := posters.entries[key]
	var src ui.ImageSource
	if entry != nil {
		src = entry.src
		if entry.recent != nil {
			posters.recent.MoveToFront(entry.recent)
		}
	}
	if src == nil && load == nil && key != rawURL {
		if thumbnail := posters.entries[rawURL]; thumbnail != nil {
			src = thumbnail.src
		}
	}
	posters.mu.Unlock()
	if src == nil {
		src = fallback
	}

	var picture ui.Element
	if src != nil {
		picture = ui.Image(c, src).Fit(fit)
	} else {
		picture = ui.Box(c).Background(colPlaceholder)
	}
	picture.Role(ui.RoleImage)
	if entry == nil && picture.InViewMargin(posterPrefetchMargin) {
		posters.start(rawURL, key, maxSide, c.Services(), load)
	}
	return picture
}

func (p *posterCache) start(rawURL, key string, maxSide int, window ui.Services, load func() (ui.ImageSource, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries[key] == nil && p.pending < posterMaxPending {
		p.entries[key] = &posterEntry{}
		p.pending++
		go logging.Guard("fetchPoster", func() { p.fetch(rawURL, key, maxSide, window, load) })
	}
}

func (p *posterCache) fetch(rawURL, key string, maxSide int, window ui.Services, load func() (ui.ImageSource, error)) {
	// Bound both downloads and decoding so a new grid cannot start them all at once.
	p.loads <- struct{}{}
	var src ui.ImageSource
	var err error
	defer func() {
		<-p.loads
		p.finish(key, src)
		window.Invalidate()
	}()
	if load == nil {
		src, err = p.download(rawURL, maxSide)
	} else {
		src, err = load()
	}
	if err != nil {
		attrs := []slog.Attr{logging.Err(err)}
		if u, perr := url.Parse(rawURL); perr == nil {
			attrs = append(attrs, logging.URL(u))
		}
		logging.Warn(context.Background(), "poster load failed", attrs...)
	}
}

func (p *posterCache) finish(key string, src ui.ImageSource) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending--
	if e := p.entries[key]; e != nil {
		e.src = src
		if bmp, ok := src.(*ui.Bitmap); ok {
			w, h := bmp.Size()
			e.bytes = w * h * 4
		}
		p.bytes += e.bytes
		e.recent = p.recent.PushFront(key)
		for p.recent.Len() > posterCacheMaxEntries || p.bytes > posterCacheMaxBytes {
			last := p.recent.Back()
			key := last.Value.(string)
			p.bytes -= p.entries[key].bytes
			delete(p.entries, key)
			p.recent.Remove(last)
		}
	}
}

func (p *posterCache) download(rawURL string, maxSide int) (ui.ImageSource, error) {
	// The hero and thumbnail use separate decoded sizes of the same original.
	p.mu.Lock()
	if request := p.requests[rawURL]; request != nil {
		p.mu.Unlock()
		<-request.done
		if request.err != nil {
			return nil, request.err
		}
		return decodePoster(request.data, maxSide)
	}
	request := &posterRequest{done: make(chan struct{}), err: errors.New("poster download interrupted")}
	if p.requests == nil {
		p.requests = make(map[string]*posterRequest)
	}
	p.requests[rawURL] = request
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		delete(p.requests, rawURL)
		close(request.done)
		p.mu.Unlock()
	}()
	data, src, err := p.loadPoster(rawURL, maxSide)
	request.data, request.err = data, err
	return src, err
}

func (p *posterCache) loadPoster(rawURL string, maxSide int) ([]byte, ui.ImageSource, error) {
	path := p.posterDiskPath(rawURL)
	if data := readPosterFile(path); data != nil {
		if src, err := decodePoster(data, maxSide); err == nil {
			return data, src, nil
		}
	}
	data, expires, err := p.fetchPosterBytes(rawURL)
	if err != nil {
		return nil, nil, err
	}
	src, err := decodePoster(data, maxSide)
	if err == nil && path != "" && !expires.IsZero() {
		p.savePosterFile(path, data, expires)
	}
	return data, src, err
}

const posterBodyLimit = 12 << 20

func (p *posterCache) fetchPosterBytes(rawURL string) ([]byte, time.Time, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	req.Header.Set("User-Agent", posterUA)
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		req.Header.Set("Referer", u.Scheme+"://"+u.Host+"/")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, &posterHTTPError{status: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, posterBodyLimit+1))
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(data) > posterBodyLimit {
		return nil, time.Time{}, errors.New("poster response exceeds size limit")
	}
	return data, posterExpiry(resp.Header, time.Now()), nil
}

func decodePoster(data []byte, maxSide int) (ui.ImageSource, error) {
	if maxSide <= 0 {
		maxSide = 450
	}
	if bmp, err := ui.DecodeBitmapScaled(data, maxSide); err == nil {
		return bmp, nil
	}
	return ui.DecodeImage(data)
}

type posterHTTPError struct{ status int }

func (e *posterHTTPError) Error() string {
	return "poster HTTP " + strings.TrimSpace(http.StatusText(e.status)) +
		" (" + itoa(e.status) + ")"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
