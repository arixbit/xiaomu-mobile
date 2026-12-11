package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectAPK(t *testing.T) {
	ok := "https://github.com/arixbit/xiaomu-mobile/releases/download/v0.0.5/xiaomu-0.0.5.apk"
	if !DirectAPK(ok) {
		t.Fatalf("DirectAPK(%q) = false", ok)
	}
	for _, raw := range []string{
		"http://github.com/a/b.apk",
		"https://example.com/xiaomu.apk",
		"https://github.com/arixbit/xiaomu-mobile/releases/tag/v0.0.5",
		"https://user:token@github.com/a/b.apk",
		"https://objects.githubusercontent.com/not-an-apk",
	} {
		if DirectAPK(raw) {
			t.Fatalf("DirectAPK(%q) = true, want false", raw)
		}
	}
	asset := "https://release-assets.githubusercontent.com/github-production-release-asset/xiaomu-0.0.5.apk"
	if !DirectAPK(asset) {
		t.Fatalf("DirectAPK(%q) = false", asset)
	}
}

func TestDownloadUpdateFollowsGitHubRedirect(t *testing.T) {
	const body = "PK\x03\x04fake-apk"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), Version) {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		switch r.URL.Path {
		case "/release/SHA256SUMS":
			if r.URL.RawQuery != "" {
				t.Error("APK query copied to checksum request")
			}
			_, _ = fmt.Fprintf(w, "%x  xiaomu.apk\n", sha256.Sum256([]byte(body)))
			return
		case "/release/xiaomu.apk":
			http.Redirect(w, r, "/blob/object", http.StatusFound)
			return
		}
		w.Header().Set("Content-Length", "12")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "updates", "xiaomu.apk")
	var last, total int64
	err := downloadUpdate(context.Background(), srv.URL+"/release/xiaomu.apk?token=secret-token", dest, func(written, size int64) {
		last, total = written, size
	}, srv.Client(), allowLocal, int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != body {
		t.Fatalf("file = %q, err %v", got, err)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal("partial file left behind")
	}
	if last != int64(len(body)) || total != int64(len(body)) {
		t.Fatalf("progress = %d/%d", last, total)
	}
}

func TestDownloadUpdateRejectsBadPayloads(t *testing.T) {
	var hits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/SHA256SUMS":
			for _, name := range []string{"evil-redirect.apk", "page.apk", "big.apk", "missing.apk"} {
				_, _ = fmt.Fprintf(w, "%064x  %s\n", 0, name)
			}
		case "/evil-redirect.apk":
			http.Redirect(w, r, "https://example.com/xiaomu.apk", http.StatusFound)
		case "/page.apk":
			_, _ = w.Write([]byte("<html>not an apk</html>"))
		case "/big.apk":
			_, _ = w.Write([]byte("PK\x03\x04" + strings.Repeat("x", 64)))
		case "/missing.apk":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()

	t.Run("redirect leaves github", func(t *testing.T) {
		err := downloadUpdate(context.Background(), srv.URL+"/evil-redirect.apk?token=secret-token", filepath.Join(dir, "a.apk"), nil, srv.Client(), allowLocal, maxUpdateBytes)
		if err == nil || strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "example.com") {
			t.Fatalf("err = %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "a.apk")); !os.IsNotExist(statErr) {
			t.Fatal("refused download still wrote a file")
		}
	})
	t.Run("html is not an apk", func(t *testing.T) {
		err := downloadUpdate(context.Background(), srv.URL+"/page.apk", filepath.Join(dir, "b.apk"), nil, srv.Client(), allowLocal, maxUpdateBytes)
		if err == nil || !strings.Contains(err.Error(), "not an apk") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		err := downloadUpdate(context.Background(), srv.URL+"/big.apk", filepath.Join(dir, "c.apk"), nil, srv.Client(), allowLocal, 8)
		if err == nil || !strings.Contains(err.Error(), "too large") {
			t.Fatalf("err = %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "c.apk.part")); !os.IsNotExist(statErr) {
			t.Fatal("oversized partial file left behind")
		}
	})
	t.Run("http status", func(t *testing.T) {
		err := downloadUpdate(context.Background(), srv.URL+"/missing.apk?token=secret-token", filepath.Join(dir, "f.apk"), nil, srv.Client(), allowLocal, maxUpdateBytes)
		if err == nil || strings.Contains(err.Error(), "secret-token") || !strings.Contains(err.Error(), "HTTP 404") {
			t.Fatalf("err = %v", err)
		}
	})
	before := hits
	if err := DownloadUpdate(context.Background(), "http://github.com/a/b.apk", filepath.Join(dir, "d.apk"), nil); err == nil {
		t.Fatal("http url was accepted")
	}
	if err := DownloadUpdate(context.Background(), "https://example.com/a.apk", filepath.Join(dir, "e.apk"), nil); err == nil {
		t.Fatal("foreign host was accepted")
	}
	if hits != before {
		t.Fatal("refused urls still hit the server")
	}
}

func TestDownloadUpdateRequiresMatchingChecksum(t *testing.T) {
	const apk = "PK\x03\x04demo"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(apk)))
	entry := hash + "  xiaomu.apk\n"
	cases := []struct {
		name, sums string
		status     int
	}{
		{"manifest unavailable", "", http.StatusNotFound},
		{"manifest redirect to another host", "", http.StatusFound},
		{"different APK bytes", fmt.Sprintf("%064x  xiaomu.apk\n", 0), http.StatusOK},
		{"substring filename", hash + "  other-xiaomu.apk\n", http.StatusOK},
		{"unrelated directory", hash + "  old/xiaomu.apk\n", http.StatusOK},
		{"duplicate filename", entry + entry, http.StatusOK},
		{"invalid hex digest", strings.Repeat("g", 64) + "  xiaomu.apk\n", http.StatusOK},
		{"illegal digest is not skipped", strings.Repeat("g", 64) + "  xiaomu.apk\n" + entry, http.StatusOK},
		{"comments only", "# note\r\n\nnot a sum\n", http.StatusOK},
		{"comment then duplicate", "# note\n" + entry + entry, http.StatusOK},
		{"oversized manifest", entry + strings.Repeat("\n", 64<<10), http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/SHA256SUMS":
					if tc.status == http.StatusFound {
						http.Redirect(w, r, "https://example.com/SHA256SUMS", tc.status)
						return
					}
					w.WriteHeader(tc.status)
					_, _ = fmt.Fprint(w, tc.sums)
				case "/xiaomu.apk":
					_, _ = fmt.Fprint(w, apk)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			dir := t.TempDir()
			dest := filepath.Join(dir, "update.apk")
			err := downloadUpdate(context.Background(), srv.URL+"/xiaomu.apk", dest, nil, srv.Client(), allowLocal, maxUpdateBytes)
			if !errors.Is(err, ErrUpdateChecksum) {
				t.Fatalf("got %v, want checksum error", err)
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 0 {
				t.Fatalf("rejected download left %v, err %v", files, err)
			}
		})
	}
}

func TestDownloadUpdateIgnoresUnrelatedChecksumLines(t *testing.T) {
	const apk = "PK\x03\x04demo"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(apk)))
	sums := strings.Join([]string{
		"# release checksums",
		"this line is not a checksum",
		strings.Repeat("z", 40) + "  other.apk",
		hash + "  unrelated.apk",
		hash + " *xiaomu.apk",
		"",
	}, "\n")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = fmt.Fprint(w, sums)
		case "/xiaomu.apk":
			_, _ = fmt.Fprint(w, apk)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "update.apk")
	if err := downloadUpdate(context.Background(), srv.URL+"/xiaomu.apk", dest, nil, srv.Client(), allowLocal, maxUpdateBytes); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != apk {
		t.Fatalf("file = %q, err %v", got, err)
	}
}

func TestDownloadUpdateDoesNotCapTransfer(t *testing.T) {
	const apk = "PK\x03\x04demo"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(apk)))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/SHA256SUMS" {
			_, _ = fmt.Fprintf(w, "%s  xiaomu.apk\n", hash)
			return
		}
		if _, err := w.Write([]byte(apk[:4])); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(apk[4:]))
	}))
	defer srv.Close()
	base := srv.Client()
	inner := base.Transport
	base.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if _, ok := req.Context().Deadline(); ok {
			t.Errorf("transfer request has a deadline: %s", req.URL.EscapedPath())
		}
		return inner.RoundTrip(req)
	})
	dest := filepath.Join(t.TempDir(), "update.apk")
	if err := downloadUpdate(context.Background(), srv.URL+"/xiaomu.apk", dest, nil, base, allowLocal, maxUpdateBytes); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != apk {
		t.Fatalf("file = %q, err %v", got, err)
	}
}

func TestDownloadUpdateCancelStopsTransfer(t *testing.T) {
	const apk = "PK\x03\x04demo"
	started := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = fmt.Fprintf(w, "%x  xiaomu.apk\n", sha256.Sum256([]byte(apk)))
		case "/xiaomu.apk":
			close(started)
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	errc := make(chan error, 1)
	go func() {
		errc <- downloadUpdate(ctx, srv.URL+"/xiaomu.apk", filepath.Join(dir, "update.apk"), nil, srv.Client(), allowLocal, maxUpdateBytes)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	cancel()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("cancelled download succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop the download")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("cancelled download left %v, err %v", files, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestDownloadErrorHidesURL(t *testing.T) {
	err := downloadError(&url.Error{Op: "Get", URL: "https://github.com/a.apk?token=secret-token", Err: errors.New("connection refused")})
	if strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "https://") {
		t.Fatalf("error leaked the url: %v", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error = %v", err)
	}
}

func TestVersionMatchesManifest(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	const key = `"version": "`
	i := strings.Index(string(data), key)
	if i < 0 {
		t.Fatal("mygo.json has no version")
	}
	rest := string(data)[i+len(key):]
	got := rest[:strings.Index(rest, `"`)]
	if got != Version {
		t.Fatalf("mygo.json version %s, app.Version %s; release builds show the wrong current version when these differ", got, Version)
	}
}

func allowLocal(host string) bool {
	return host == "127.0.0.1"
}
