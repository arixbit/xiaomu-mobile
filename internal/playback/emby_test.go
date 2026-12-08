package playback

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/arixbit/xiaomu-mobile/internal/mediaserver"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestOpenMediaForwardsRangeAndUsesAccountHistory(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Emby-Token")
		if token != "token-a" && token != "token-b" {
			t.Error("upstream request has no account token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/Users/a/Items/movie", "/Users/b/Items/movie":
			fmt.Fprint(w, `{"Id":"movie","Name":"示例电影","Type":"Movie","MediaSources":[{"Id":"version","Container":"mp4","SupportsDirectPlay":true}]}`)
		case "/Videos/movie/stream.mp4":
			if token != "token-a" || r.Header.Get("Range") != "bytes=2-4" ||
				r.URL.Query().Get("static") != "true" || r.URL.Query().Get("MediaSourceId") != "version" {
				t.Error("stream lost the account, byte range, or direct-play parameters")
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Range", "bytes 2-4/7")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, "234")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	st, err := store.Open(t.TempDir() + "/data.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := New(st, "")
	defer svc.Close()

	ref := HistoryRef{ServerID: "server", MediaProduct: mediaserver.ProductEmby, UserID: "a", VideoID: "movie", Name: "示例电影"}
	svc.RecordStart(ref, 0).Finish(42, 100, false)
	// Closing a newly opened player before it seeks must preserve the last position.
	svc.RecordStart(ref, 42).Finish(0, 0, false)

	session := mediaserver.Session{
		BaseURL: upstream.URL, Product: mediaserver.ProductEmby, ServerID: "server",
		UserID: "a", AccessToken: "token-a", DeviceID: "device",
	}
	opened, start, err := svc.OpenMedia(context.Background(), session, "movie")
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	local, err := url.Parse(opened.URL)
	if err != nil || local.Hostname() != "127.0.0.1" || strings.Contains(opened.URL, "token-a") || local.RawQuery != "" || start != 42 {
		t.Fatalf("expected private loopback URL and saved position 42, got position %v (URL parse error %v)", start, err)
	}
	req, err := http.NewRequest(http.MethodGet, opened.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=2-4")
	resp, err := upstream.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusPartialContent || string(body) != "234" {
		t.Fatalf("proxy response = %d %q, %v", resp.StatusCode, body, err)
	}

	session.UserID, session.AccessToken = "b", "token-b"
	other, start, err := svc.OpenMedia(context.Background(), session, "movie")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if start != 0 {
		t.Fatalf("different account resumed at %v", start)
	}
	history, err := st.MediaHistory("server", "a", "movie")
	if err != nil || history.Position != 42 {
		t.Fatalf("account A history = %+v, %v", history, err)
	}
	if _, err := st.MediaHistory("server", "b", "movie"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("account B history lookup = %v", err)
	}
}
