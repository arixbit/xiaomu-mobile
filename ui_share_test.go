package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestShareQRCodeAndCardRender(t *testing.T) {
	grid, err := encodeQR(shareDownloadURL)
	if err != nil {
		t.Fatalf("encodeQR failed: %v", err)
	}
	if len(grid) < 21 || len(grid) != len(grid[0]) {
		t.Fatalf("unexpected QR dimensions: %dx%d", len(grid), len(grid[0]))
	}
	// Verify top-left finder pattern outer dark border.
	for i := 0; i < 7; i++ {
		if !grid[0][i] || !grid[6][i] || !grid[i][0] || !grid[i][6] {
			t.Fatalf("broken finder pattern at index %d", i)
		}
	}

	// Render movie card with a 2:3 poster.
	poster := image.NewRGBA(image.Rect(0, 0, 200, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 200; x++ {
			poster.SetRGBA(x, y, color.RGBA{R: 210, G: 80, B: 60, A: 255})
		}
	}
	dom := extractPosterDominantRGB(poster)
	if dom.R < 190 || dom.B > 80 {
		t.Fatalf("dominant RGB should reflect poster color: %+v", dom)
	}

	movieRGBA, moviePNG, err := buildShareCard("深空回声", "", poster)
	if err != nil {
		t.Fatalf("buildShareCard(movie) failed: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(moviePNG)); err != nil {
		t.Fatalf("exported movie PNG invalid: %v", err)
	}
	wantMovieH := shareCardHeightFor(sharePosterHeight(poster), false) * shareCardScale
	if movieRGBA.Bounds().Dx() != shareCardWidth*shareCardScale || movieRGBA.Bounds().Dy() != wantMovieH {
		t.Fatalf("movie card size = %v, want %dx%d", movieRGBA.Bounds(), shareCardWidth*shareCardScale, wantMovieH)
	}
	// Corners must be opaque dark ink (no white/transparent matting).
	corner := movieRGBA.RGBAAt(0, 0)
	if corner.A != 255 || corner.R > 40 || corner.G > 40 || corner.B > 40 {
		t.Fatalf("expected opaque dark card corner, got %+v", corner)
	}

	// Series card includes watching progress chrome (+30 DIP).
	seriesRGBA, _, err := buildShareCard("星海漫游记", "第 3 集", nil)
	if err != nil {
		t.Fatalf("buildShareCard(series fallback) failed: %v", err)
	}
	wantSeriesH := shareCardHeightFor(sharePosterDefaultH, true) * shareCardScale
	if seriesRGBA.Bounds().Dy() != wantSeriesH {
		t.Fatalf("series card height = %d, want %d", seriesRGBA.Bounds().Dy(), wantSeriesH)
	}
}

func TestShareEpisodeAndFilenameFormatting(t *testing.T) {
	if got := formatShareEpisode("第12集"); got != "第 12 集" {
		t.Fatalf("formatShareEpisode(第12集) = %q", got)
	}
	if got := formatShareEpisode("HD"); got != "" {
		t.Fatalf("formatShareEpisode(HD) = %q, want empty", got)
	}
	if got := formatShareEpisode("2026-06-25 第6期"); got != "2026-06-25 第6期" {
		t.Fatalf("formatShareEpisode(variety) = %q", got)
	}
	if got := shareDefaultFilename("星海/漫游:记?"); got != "小幕-星海-漫游-记.png" {
		t.Fatalf("shareDefaultFilename = %q", got)
	}
	if got := shareDefaultFilename("   "); got != "小幕-分享卡片.png" {
		t.Fatalf("shareDefaultFilename(empty) = %q", got)
	}
}

func TestDetailAndPlayerShareModalFlow(t *testing.T) {
	s := fakeShell()
	poster := image.NewRGBA(image.Rect(0, 0, 160, 240))
	allowFetch := make(chan struct{})
	s.fetchSharePoster = func(ctx context.Context, _ string) (image.Image, error) {
		select {
		case <-allowFetch:
			return poster, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	var copiedBytes []byte
	s.copyShareImage = func(b []byte) error {
		copiedBytes = append([]byte(nil), b...)
		return nil
	}
	var sharedOpts mygo.ShareOptions
	s.shareFiles = func(o mygo.ShareOptions) error {
		sharedOpts = o
		return nil
	}

	// 1. Detail page exposes share button and opens modal with resume episode.
	s.detail = &detailState{
		detail: catalog.Detail{
			Name: "星海漫游记",
			Pic:  "https://example.com/poster.jpg",
			Sources: []catalog.Source{{
				Name:     "主线路",
				Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}, {Name: "第3集"}},
			}},
		},
		hasResume: true,
		resume:    store.History{Episode: "第3集", Position: 120, Duration: 2400},
	}
	tt := ui.NewTester(s.view, 390, 844)
	tt.SetInsets(44, 0, 34, 0)
	if err := tt.Click("分享"); err != nil {
		t.Fatalf("detail Click 分享: %v", err)
	}
	if !s.share.open || s.share.episode != "第 3 集" {
		t.Fatalf("expected share modal open with 第 3 集, got open=%v ep=%q", s.share.open, s.share.episode)
	}
	close(allowFetch)
	waitUI(t, tt, func() bool { return !s.share.busy })
	if len(s.share.png) == 0 {
		t.Fatalf("share card PNG was not generated: %s", s.share.err)
	}

	if err := tt.Click("复制图片"); err != nil {
		t.Fatalf("Click 复制图片: %v", err)
	}
	if len(copiedBytes) == 0 || !s.share.copied || !tt.HasText("已复制图片") {
		t.Fatal("copyShareCard should write PNG bytes and mark copied")
	}
	if err := tt.Click("分享图片"); err != nil {
		t.Fatalf("Click 分享图片: %v", err)
	}
	if len(sharedOpts.Files) != 1 || !strings.HasSuffix(sharedOpts.Files[0], ".png") {
		t.Fatalf("expected one shared PNG file, got %+v", sharedOpts)
	}
	if info, err := os.Stat(sharedOpts.Files[0]); err != nil || info.Size() == 0 {
		t.Fatalf("shared PNG file missing or empty: %v", err)
	}

	// System back closes share modal without closing detail.
	tt.Key(0, ui.KeyBack)
	if s.share.open || s.detail == nil {
		t.Fatal("system back should close only the share modal")
	}

	// 2. Neither portrait nor landscape player shows a share button.
	s.detail = nil
	s.player = &playerState{
		title:  "星海漫游记",
		pic:    "https://example.com/poster.jpg",
		detail: catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		epIdx:  1,
	}
	s.refresh()
	tt.Frame()
	if _, ok := tt.Find("分享"); ok {
		t.Fatal("portrait player should not show share button")
	}
	s.player.fullscreen = true
	s.refresh()
	tt.Resize(844, 390)
	if _, ok := tt.Find("分享"); ok {
		t.Fatal("landscape fullscreen player should not show share button")
	}
}
