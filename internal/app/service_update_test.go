package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// bumpVersion returns v with its last numeric segment incremented,
// so the tests stay valid when Version moves.
func bumpVersion(v string) string {
	parts := strings.Split(v, ".")
	n, _ := strconv.Atoi(parts[len(parts)-1])
	parts[len(parts)-1] = strconv.Itoa(n + 1)
	return strings.Join(parts, ".")
}

// releaseServer fakes the GitHub releases endpoint with made-up
// release data only. It also records the request headers.
func releaseServer(t *testing.T, status int, payload any, gotHeaders *http.Header) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotHeaders != nil {
			*gotHeaders = r.Header.Clone()
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(server.Close)
	return server
}

func updateTestService(t *testing.T, server *httptest.Server) *Service {
	t.Helper()
	_, s := newTestService(t)
	s.updateURL = server.URL + "/repos/arixbit/xiaomu-mobile/releases"
	return s
}

func TestCheckUpdateHasUpdate(t *testing.T) {
	latest := bumpVersion(Version)
	var headers http.Header
	server := releaseServer(t, http.StatusOK, []map[string]any{{"tag_name": "v" + Version}, {
		"tag_name": "v" + bumpVersion(latest), "draft": true,
	}, {"tag_name": "v9.9.9-dev"}, {
		"tag_name":   "v" + latest,
		"prerelease": true,
		"name":       "小幕 v" + latest,
		"body":       "修了几个问题。",
		"html_url":   "https://example.com/releases/v" + latest,
		"assets": []map[string]any{
			{"name": "xiaomu-" + latest + ".apk", "browser_download_url": "https://example.com/dl/xiaomu-" + latest + ".apk"},
			{"name": "SHA256SUMS", "browser_download_url": "https://example.com/dl/SHA256SUMS"},
		},
	}}, &headers)
	s := updateTestService(t, server)

	info, err := s.CheckUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.HasUpdate {
		t.Fatalf("HasUpdate = false, want true (latest %s, current %s)", latest, Version)
	}
	if info.LatestVersion != latest {
		t.Fatalf("LatestVersion = %q, want %q", info.LatestVersion, latest)
	}
	if info.Notes != "修了几个问题。" {
		t.Fatalf("Notes = %q", info.Notes)
	}
	if info.DownloadURL != "https://example.com/dl/xiaomu-"+latest+".apk" {
		t.Fatalf("DownloadURL = %q, want the APK asset", info.DownloadURL)
	}
	if info.ReleaseURL != "https://example.com/releases/v"+latest {
		t.Fatalf("ReleaseURL = %q", info.ReleaseURL)
	}
	if got := headers.Get("Accept"); got != "application/vnd.github+json" {
		t.Fatalf("Accept header = %q", got)
	}
	if got := headers.Get("User-Agent"); got != "xiaomu-mobile/"+Version {
		t.Fatalf("User-Agent header = %q", got)
	}
}

func TestCheckUpdateNoAPKAssetFallsBackToReleasePage(t *testing.T) {
	latest := bumpVersion(Version)
	server := releaseServer(t, http.StatusOK, []map[string]any{{
		"tag_name": "v" + latest,
		"html_url": "https://example.com/releases/v" + latest,
		"assets":   []map[string]any{},
	}}, nil)
	s := updateTestService(t, server)

	info, err := s.CheckUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.HasUpdate || info.DownloadURL != info.ReleaseURL {
		t.Fatalf("info = %+v, want HasUpdate with DownloadURL = release page", info)
	}
}

func TestCheckUpdateUpToDate(t *testing.T) {
	server := releaseServer(t, http.StatusOK, []map[string]any{{
		"tag_name": "v" + Version,
		"html_url": "https://example.com/releases/v" + Version,
		"assets": []map[string]any{
			{"name": "xiaomu.apk", "browser_download_url": "https://example.com/dl/xiaomu.apk"},
		},
	}}, nil)
	s := updateTestService(t, server)

	info, err := s.CheckUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.HasUpdate {
		t.Fatalf("HasUpdate = true for the running version %s", Version)
	}
	if info.LatestVersion != Version {
		t.Fatalf("LatestVersion = %q, want %q", info.LatestVersion, Version)
	}
}

func TestCheckUpdateFailure(t *testing.T) {
	t.Run("http 500", func(t *testing.T) {
		server := releaseServer(t, http.StatusInternalServerError, nil, nil)
		s := updateTestService(t, server)
		if _, err := s.CheckUpdate(context.Background()); err == nil {
			t.Fatal("want error on HTTP 500")
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := server.URL
		server.Close() // nothing listens there anymore
		_, s := newTestService(t)
		s.updateURL = url
		if _, err := s.CheckUpdate(context.Background()); err == nil {
			t.Fatal("want error when the endpoint is unreachable")
		}
	})
	t.Run("bad json", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not json"))
		}))
		t.Cleanup(server.Close)
		s := updateTestService(t, server)
		if _, err := s.CheckUpdate(context.Background()); err == nil {
			t.Fatal("want error on malformed JSON")
		}
	})
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.0.2", "0.0.1", 1},
		{"0.0.1", "0.0.1", 0},
		{"0.0.1", "0.0.2", -1},
		{"0.1", "0.0.9", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.0", "0.0.0", 0},
		{"", "0.0.1", -1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
