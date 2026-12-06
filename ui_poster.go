// Poster loading for remote cover images. Replaces ui/netimage: its
// cache abandons pictures that are not re-asked for within 2 seconds,
// which fits continuously-rendered views but not this app's
// render-on-update shell — slow CDNs lost the race and covers stayed
// placeholders. This loader fetches once per URL (browser UA +
// same-origin Referer for anti-hotlink CDNs), decodes, keeps the
// bitmap in memory, and asks the shell to redraw when it lands.
// Failures are logged once per URL.
package main

import (
	"container/list"
	"context"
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
	mu      sync.Mutex
	entries map[string]*posterEntry
	client  *http.Client
	loads   chan struct{}
	recent  list.List
	bytes   int
	pending int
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
	if rawURL == "" {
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
	if src == nil && key != rawURL {
		if thumbnail := posters.entries[rawURL]; thumbnail != nil {
			src = thumbnail.src
		}
	}
	posters.mu.Unlock()

	var picture ui.Element
	if src != nil {
		picture = ui.Image(c, src).Fit(ui.Cover)
	} else {
		picture = ui.Box(c).Background(colPlaceholder)
	}
	picture.Role(ui.RoleImage)
	if entry == nil && picture.InViewMargin(posterPrefetchMargin) {
		posters.start(rawURL, key, maxSide, c.Services())
	}
	return picture
}

func (p *posterCache) start(rawURL, key string, maxSide int, window ui.Services) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries[key] == nil && p.pending < posterMaxPending {
		p.entries[key] = &posterEntry{}
		p.pending++
		go p.fetch(rawURL, key, maxSide, window)
	}
}

func (p *posterCache) fetch(rawURL, key string, maxSide int, window ui.Services) {
	// Bound both downloads and decoding so a new grid cannot start them all at once.
	p.loads <- struct{}{}
	src, err := p.download(rawURL, maxSide)
	<-p.loads
	p.mu.Lock()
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
	p.mu.Unlock()
	if err != nil {
		attrs := []slog.Attr{logging.Err(err)}
		if u, perr := url.Parse(rawURL); perr == nil {
			attrs = append(attrs, logging.URL(u))
		}
		logging.Warn(context.Background(), "poster load failed", attrs...)
	}
	window.Invalidate()
}

func (p *posterCache) download(rawURL string, maxSide int) (ui.ImageSource, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", posterUA)
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		req.Header.Set("Referer", u.Scheme+"://"+u.Host+"/")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &posterHTTPError{status: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return nil, err
	}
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
