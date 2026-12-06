package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

type posterRoundTripper func(*http.Request) (*http.Response, error)

func (f posterRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPosterImageBoundsLoadsAndRefreshes(t *testing.T) {
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		const host = "https://example.com/"
		urls := []string{"a", "b", "c", "d", "e", "a"}
		started := make(chan string, len(urls)+1)
		release := make(chan struct{})
		original := posters
		t.Cleanup(func() { posters = original })
		posters = &posterCache{
			entries: map[string]*posterEntry{},
			loads:   make(chan struct{}, cap(original.loads)),
			client: &http.Client{Transport: posterRoundTripper(func(r *http.Request) (*http.Response, error) {
				started <- r.URL.Path
				<-release
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(jpegData.Bytes())),
				}, nil
			})},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Scroll(c).Fill().Children(func() {
				ui.Row(c).Children(func() {
					for i, path := range urls {
						posterImage(c.Key(i), host+path, 8).Size(8, 8)
					}
				})
				ui.Box(c).Height(400).Shrink(0)
				posterImage(c, host+"far", 8).Size(8, 8)
			})
		}, 64, 24)

		synctest.Wait()
		inFlight := len(started)
		before := tt.Image().RGBAAt(3, 3)
		close(release)
		if inFlight != 4 {
			t.Errorf("started %d loads before releasing responses, want 4", inFlight)
		}
		synctest.Wait()
		if len(started) != 5 {
			t.Errorf("made %d requests, want 5 distinct covers", len(started))
		}
		if !tt.FramePending() {
			t.Fatal("poster completion did not request a redraw")
		}
		tt.Frame()
		if after := tt.Image().RGBAAt(3, 3); after == before {
			t.Errorf("redraw still shows the placeholder at the first cover: %v", after)
		}
		tt.Scroll(12, 12, 0, 600)
		synctest.Wait()
		if len(started) != 6 {
			t.Errorf("made %d requests after reaching the far cover, want 6", len(started))
		}
	})
}

func TestDownloadPoster(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 56))
	for y := 0; y < 56; y++ {
		for x := 0; x < 40; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 80, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	var gotUA, gotReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotReferer = r.Header.Get("Referer")
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(buf.Bytes())
	}))
	defer srv.Close()

	src, err := posters.download(srv.URL+"/cover.jpg", 200)
	if err != nil {
		t.Fatalf("downloadPoster: %v", err)
	}
	if src == nil {
		t.Fatal("nil source")
	}
	if gotUA != posterUA {
		t.Fatalf("UA = %q", gotUA)
	}
	if gotReferer != srv.URL+"/" {
		t.Fatalf("Referer = %q", gotReferer)
	}
}

func TestLargePosterImageShowsThumbnailUntilSeparateDecodeCompletes(t *testing.T) {
	const cover = "https://example.com/picture.jpg"
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewGray(image.Rect(0, 0, 640, 960)), nil); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		original := posters
		t.Cleanup(func() { posters = original })
		sample := image.NewRGBA(image.Rect(0, 0, 20, 30))
		for y := range 30 {
			for x := range 20 {
				sample.SetRGBA(x, y, color.RGBA{R: 230, A: 255})
			}
		}
		thumb := ui.NewBitmap(sample)
		release := make(chan struct{})
		posters = &posterCache{
			entries: map[string]*posterEntry{cover: {src: thumb}},
			loads:   make(chan struct{}, 1),
			client: &http.Client{Transport: posterRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != cover {
					t.Errorf("hero request = %q, want the original cover URL", r.URL)
				}
				<-release
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data.Bytes()))}, nil
			})},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			largePosterImage(c, cover).Size(30, 40)
		}, 40, 50)
		synctest.Wait()
		first := tt.Image().RGBAAt(15, 15)
		close(release)
		if first.R < 200 || first.G != 0 || first.B != 0 {
			t.Errorf("cached thumbnail should fill the hero while the download waits: %v", first)
		}
		synctest.Wait()
		entry := posters.entries["detail:"+cover]
		if entry == nil || entry.src == nil {
			t.Fatal("large poster should load when a thumbnail of the same URL is already cached")
		}
		if w, h := entry.src.(*ui.Bitmap).Size(); w != 640 || h != 960 || posters.entries[cover].src != thumb {
			t.Fatalf("hero decoded at %dx%d or replaced its thumbnail", w, h)
		}
		tt.Frame()
		if after := tt.Image().RGBAAt(15, 15); after == first {
			t.Fatal("the full-sized image should replace its thumbnail after decoding")
		}
	})
}

func TestDownloadPosterHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	if _, err := posters.download(srv.URL+"/x.jpg", 200); err == nil {
		t.Fatal("expected error")
	}
}
