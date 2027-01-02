package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const header = "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:10\n"
const disc = "#EXT-X-DISCONTINUITY\n"
const endTag = "#EXT-X-ENDLIST\n"

func seq(pre string, i, n int) string {
	var b strings.Builder
	makeSegLines(&b, pre, i, n, 10)
	return b.String()
}
func cue(n int, body string) string {
	return fmt.Sprintf("#EXT-X-CUE-OUT:%d\n%s#EXT-X-CUE-IN\n", n, body)
}
func makeSegLines(b *strings.Builder, prefix string, start, count, dur int) {
	for i := start; i < start+count; i++ {
		fmt.Fprintf(b, "#EXTINF:%d.0,\n%s%03d.ts\n", dur, prefix, i)
	}
}
func fixtureURIs(body string) (out []string) {
	for _, l := range strings.Split(body, "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return
}

func getFixture(t *testing.T, u string) string {
	t.Helper()
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(err, resp.StatusCode)
	}
	return string(b)
}

func TestAdSession(t *testing.T) {
	for _, master := range []bool{false, true} {
		t.Run(fmt.Sprint(master), func(t *testing.T) {
			var ads, hits atomic.Int32
			raw := header + seq("show/ep", 1, 20) + cue(20, seq("insert/spot", 1, 2)) + seq("show/ep", 21, 20) + endTag
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.WriteHeader(http.StatusGone)
					return
				}
				switch r.URL.Path {
				case "/start":
					http.Redirect(w, r, "/d/root", 302)
					return
				case "/d/root":
					if master {
						fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,CODECS=\"avc1.4d401f,mp4a.40.2\"\nchild\n")
						return
					}
					fallthrough
				case "/d/child":
					hits.Add(1)
					fmt.Fprint(w, raw)
				default:
					if strings.Contains(r.URL.Path, "insert") {
						ads.Add(1)
					}
					fmt.Fprint(w, r.URL.Path)
				}
			}))
			defer up.Close()
			px, err := StartSessions()
			if err != nil {
				t.Fatal(err)
			}
			defer px.Close()
			id, u := px.RegisterSession(SessionConfig{URL: up.URL + "/start", SmartAds: true})
			fetch := func(u string) string {
				b := getFixture(t, u)
				if master {
					b = getFixture(t, fixtureURIs(b)[0])
				}
				return b
			}
			if len(fixtureURIs(fetch(u+"?preview=1"))) != 42 {
				t.Fatal("preview changed")
			}
			if _, ready := px.AdPlan(id); ready {
				t.Fatal("early plan")
			}
			body := fetch(u)
			if len(fixtureURIs(body)) != 40 {
				t.Fatal("missing filter")
			}
			for i, uri := range fixtureURIs(body) {
				if got := getFixture(t, uri); got != fmt.Sprintf("/d/show/ep%03d.ts", i+1) {
					t.Fatal(got)
				}
			}
			plan, ready := px.AdPlan(id)
			if !ready || plan.ToOriginal(200*time.Second) != 220*time.Second || ads.Load() != 0 {
				t.Fatal(plan, ads.Load())
			}
			px.mu.Lock()
			px.playlists = nil
			px.mu.Unlock()
			if fetch(u) != body {
				t.Fatal("cache changed")
			}
			checkHead := func(u string) {
				t.Helper()
				resp, err := http.Head(u)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/vnd.apple.mpegurl" || resp.ContentLength != int64(len(getFixture(t, u))) {
					t.Errorf("snapshot HEAD: %d %v", resp.StatusCode, resp.Header)
				}
			}
			checkHead(u)
			if master {
				checkHead(fixtureURIs(getFixture(t, u))[0])
			}
			_, original := px.OriginalSession(id)
			px.RemoveSession(id)
			checkHead(original)
			if master {
				checkHead(fixtureURIs(getFixture(t, original))[0])
			}
			if len(fixtureURIs(fetch(original))) != 42 || hits.Load() != 2 {
				t.Fatal("original not pinned", hits.Load())
			}
		})
	}
}
func TestLiveStaysOriginal(t *testing.T) {
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, header+seq("show/ep", 1, 20)+cue(20, seq("insert/spot", 1, 2))+seq("show/ep", 21, 20))
		if hits.Add(1) > 1 {
			fmt.Fprint(w, endTag)
		}
	}))
	defer up.Close()
	px, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer px.Close()
	_, u := px.RegisterSession(SessionConfig{URL: up.URL + "/root.m3u8", SmartAds: true})
	for range 2 {
		if len(fixtureURIs(getFixture(t, u))) != 42 {
			t.Fatal("changed live")
		}
	}
	if hits.Load() != 2 {
		t.Fatal("live not refreshed")
	}
}

func TestAdDiscoveryScope(t *testing.T) {
	raw := header + seq("show/ep", 1, 20) + cue(20, seq("insert/spot", 1, 2)) + seq("show/ep", 21, 20) + endTag
	var ranged, full atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			return
		}
		if r.URL.Path == "/root" {
			if r.Header.Get("Range") != "" {
				ranged.Add(1)
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, raw[:80])
				return
			}
			full.Add(1)
		}
		fmt.Fprint(w, raw)
	}))
	defer up.Close()
	px, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer px.Close()
	id, u := px.RegisterSession(SessionConfig{URL: up.URL + "/root", SmartAds: true})
	head, err := http.Head(u)
	if err != nil {
		t.Fatal(err)
	}
	head.Body.Close()
	if len(fixtureURIs(getFixture(t, px.Base()+"/s/"+id+"/sub?url="+up.URL+"/foreign"))) != 42 {
		t.Fatal("foreign filtered")
	}
	if _, ok := px.AdPlan(id); ok {
		t.Fatal("early decision")
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-79")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || len(fixtureURIs(string(data))) != 40 || ranged.Load() != 1 || full.Load() != 1 {
		t.Fatal("bad full response", err, ranged.Load(), full.Load())
	}
	p, ok := px.AdPlan(id)
	if !ok || len(p.Cuts) != 1 {
		t.Fatal(p)
	}
	p.Cuts[0].Start = 0
	other, _ := px.AdPlan(id)
	if other.Cuts[0].Start != 200*time.Second {
		t.Fatal("mutable snapshot")
	}
}

func TestNestedMasterStaysOriginal(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nb\n")
		case "/b":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nc\n")
		default:
			fmt.Fprint(w, header+seq("main", 1, 20)+cue(20, seq("slot/ad", 1, 2))+seq("main", 21, 20)+endTag)
		}
	}))
	defer up.Close()
	px, err := StartSessions()
	if err != nil {
		t.Fatal(err)
	}
	defer px.Close()
	id, u := px.RegisterSession(SessionConfig{URL: up.URL + "/a", SmartAds: true})
	for range 2 {
		u = fixtureURIs(getFixture(t, u))[0]
	}
	if len(fixtureURIs(getFixture(t, u))) != 42 {
		t.Fatal("recursive master filtered")
	}
	if p, ok := px.AdPlan(id); !ok || len(p.Cuts) != 0 {
		t.Fatal("recursive master plan", p)
	}
}

func TestFilterVODWrapper(t *testing.T) {
	const base = "https://example.com/path/master.m3u8"
	clean := header + seq("show/ep", 1, 20) + endTag
	out, plan := filterVOD(clean, base)
	if out != clean || plan.Original != 0 || plan.Playable != 0 || len(plan.Cuts) != 0 {
		t.Fatalf("clean playlist should not publish a plan: changed=%t plan=%+v", out != clean, plan)
	}

	raw := markedVODFixture()
	out, plan = filterVOD(raw, base)
	if len(plan.Cuts) != 1 || strings.Contains(out, "insert/spot") || plan.Original != 420*time.Second || plan.Playable != 400*time.Second {
		t.Fatalf("filtered playlist mismatch: plan=%+v", plan)
	}

	master := "#EXTM3U\n#EXT-X-STREAM-INF:PROGRAM-ID=1,BANDWIDTH=500000\nmain.m3u8\n"
	if got := singleVariant(master, base); got != "https://example.com/path/main.m3u8" {
		t.Fatalf("singleVariant = %q, want https://example.com/path/main.m3u8", got)
	}
}
