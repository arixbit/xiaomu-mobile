package jarspider

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arixbit/xiaomu-mobile/internal/config"
)

type fakeBridge struct {
	created  []string
	destroyed []string
	calls    []string
}

func (f *fakeBridge) Create(jarPath, apiClass, ext string) (string, error) {
	f.created = append(f.created, jarPath+"|"+apiClass+"|"+ext)
	return "h1", nil
}

func (f *fakeBridge) Call(handle, method, argsJSON string) (string, error) {
	f.calls = append(f.calls, method+" "+argsJSON)
	switch method {
	case "home":
		return `{"class":[{"type_id":"1","type_name":"电影"}],"list":[{"vod_id":"9","vod_name":"示例片","vod_pic":"https://example.com/p.jpg"}]}`, nil
	case "category", "search":
		return `{"list":[{"vod_id":"9","vod_name":"示例片"}],"pagecount":3}`, nil
	case "detail":
		return `{"list":[{"vod_name":"示例片","vod_play_from":"线路A","vod_play_url":"第1集$https://example.com/1.m3u8#第2集$https://example.com/2.m3u8"}]}`, nil
	case "player":
		return `{"parse":0,"url":"https://example.com/1.m3u8","header":{"User-Agent":"UA"}}`, nil
	}
	return "", errors.New("unknown method")
}

func (f *fakeBridge) Destroy(handle string) error {
	f.destroyed = append(f.destroyed, handle)
	return nil
}

func TestSessionFlow(t *testing.T) {
	jarBytes := []byte("fake-dex")
	sum := md5.Sum(jarBytes)
	md5hex := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(jarBytes)
	}))
	defer srv.Close()

	fake := &fakeBridge{}
	old := newBridge
	newBridge = func() (Bridge, error) { return fake, nil }
	defer func() { newBridge = old }()

	site := config.Site{
		Key: "k", Name: "示例", Kind: config.KindCSP, API: "csp_XPath",
		Ext: "ext-value", Jar: srv.URL + "/spider.jar;md5;" + md5hex,
	}
	ctx := context.Background()
	sess, cats, err := Open(ctx, site, t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(cats) != 1 || cats[0].Name != "电影" {
		t.Fatalf("cats = %+v", cats)
	}
	if len(fake.created) != 1 || !strings.Contains(fake.created[0], "|XPath|ext-value") {
		t.Fatalf("created = %v", fake.created)
	}
	home, err := sess.Home(ctx)
	if err != nil || len(home.Videos) != 1 {
		t.Fatalf("Home = %+v, %v", home, err)
	}
	page, err := sess.Category(ctx, "1", 2)
	if err != nil || len(page.Videos) != 1 || !page.HasNext {
		t.Fatalf("Category = %+v, %v", page, err)
	}
	detail, err := sess.Detail(ctx, "9")
	if err != nil || len(detail.Sources) != 1 || len(detail.Sources[0].Episodes) != 2 {
		t.Fatalf("Detail = %+v, %v", detail, err)
	}
	play, err := sess.Play(ctx, "线路A", detail.Sources[0].Episodes[0])
	if err != nil || play.URL != "https://example.com/1.m3u8" || play.Headers["User-Agent"] != "UA" {
		t.Fatalf("Play = %+v, %v", play, err)
	}
	sess.Close()
	if len(fake.destroyed) != 1 {
		t.Fatalf("destroyed = %v", fake.destroyed)
	}
}

func TestFetchJarMD5Mismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer srv.Close()
	if _, err := fetchJar(context.Background(), srv.URL+"/s.jar;md5;00000000000000000000000000000000", t.TempDir()); err == nil {
		t.Fatal("want md5 mismatch error")
	}
}
