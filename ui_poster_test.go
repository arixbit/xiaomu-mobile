package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

	src, err := downloadPoster(srv.URL+"/cover.jpg", 200)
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

func TestDownloadPosterHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	if _, err := downloadPoster(srv.URL+"/x.jpg", 200); err == nil {
		t.Fatal("expected error")
	}
}
