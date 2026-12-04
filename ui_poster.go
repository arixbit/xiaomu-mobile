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
	src     ui.ImageSource
	started bool
	failed  bool
}

type posterCache struct {
	mu      sync.Mutex
	entries map[string]*posterEntry
	client  *http.Client
}

var posters = &posterCache{
	entries: map[string]*posterEntry{},
	client:  &http.Client{Timeout: 30 * time.Second},
}

const posterUA = "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36"

// posterRedraw asks the shell to render again after a poster lands;
// set once by newShell.
var posterRedraw func()

// posterImage renders the cover at rawURL, or a placeholder box while
// it loads (or after it failed). maxSide bounds the decoded bitmap.
func posterImage(c *ui.Context, rawURL string, maxSide int) ui.Element {
	if rawURL == "" {
		return ui.Box(c).Background(colPlaceholder).Role(ui.RoleImage)
	}
	posters.mu.Lock()
	e := posters.entries[rawURL]
	if e == nil {
		e = &posterEntry{}
		posters.entries[rawURL] = e
	}
	src, failed := e.src, e.failed
	if src == nil && !failed && !e.started {
		e.started = true
		go fetchPoster(rawURL, maxSide)
	}
	posters.mu.Unlock()
	if src == nil {
		return ui.Box(c).Background(colPlaceholder).Role(ui.RoleImage)
	}
	return ui.Image(c, src).Fit(ui.Cover).Role(ui.RoleImage)
}

func fetchPoster(rawURL string, maxSide int) {
	src, err := downloadPoster(rawURL, maxSide)
	posters.mu.Lock()
	if e := posters.entries[rawURL]; e != nil {
		if err != nil {
			e.failed = true
		} else {
			e.src = src
		}
	}
	posters.mu.Unlock()
	if err != nil {
		attrs := []slog.Attr{logging.Err(err)}
		if u, perr := url.Parse(rawURL); perr == nil {
			attrs = append(attrs, logging.URL(u))
		}
		logging.Warn(context.Background(), "poster load failed", attrs...)
		return
	}
	if posterRedraw != nil {
		posterRedraw()
	}
}

func downloadPoster(rawURL string, maxSide int) (ui.ImageSource, error) {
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
	resp, err := posters.client.Do(req)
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
