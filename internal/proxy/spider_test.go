package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSpiderScopedPlaylist(t *testing.T) {
	p, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const site = "https://example.com"
	const cdn = "https://cdn.example.com"
	calls := 0
	p.publicClient.Transport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("User-Agent") != "fixture" {
			t.Error("lost User-Agent")
		}
		if (r.Header.Get("X-Private") != "") != (r.URL.Host == "example.com") {
			t.Error("wrong header origin")
		}
		h := http.Header{}
		code := 200
		body := "media"
		switch r.URL.String() {
		case site + "/list.m3u8":
			body = "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"https://127.0.0.1/key\"\n" + cdn + "/part.ts\nredirect\nhttp://cdn.example.com/plain.ts\nhttp://10.0.0.1/no.ts\nhttps://10.0.0.1/no.ts\nproxy://do=foreign\n"
		case site + "/redirect":
			code = 302
			h.Set("Location", cdn+"/target")
		case cdn + "/part.ts", cdn + "/target", "http://cdn.example.com/plain.ts":
		default:
			t.Error("unregistered upstream")
		}
		return &http.Response{StatusCode: code, Request: r, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	id, root := p.RegisterSession(SessionConfig{URL: site + "/list.m3u8", Lifetime: t.Context(), Headers: map[string]string{"X-Private": "fixture", "User-Agent": "fixture"}})
	fetch := func(raw string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		p.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), "GET", raw, nil))
		if w.Code != want {
			t.Fatalf("unexpected status %d", w.Code)
		}
		return w.Body.String()
	}
	body := fetch(root, 200)
	lines := strings.Split(body, "\n")
	if len(lines) != 9 || strings.Contains(body, "https://") || strings.Contains(body, "proxy://") {
		t.Fatal(body)
	}
	fetch(strings.Split(lines[1], "\"")[1], 404)
	for _, line := range lines[2:5] {
		if fetch(line, 200) != "media" {
			t.Fatal("missing media")
		}
	}
	for _, line := range lines[5:8] {
		fetch(line, 404)
	}
	fetch(p.Base()+"/s/"+id+"/sub?url=https://example.com/forged", 404)
	fetch(p.Base()+"/u?url=https://example.com/forged", 404)
	if calls != 5 {
		t.Fatal("unexpected upstream calls", calls)
	}
}
