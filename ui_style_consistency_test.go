package main

import (
	"context"
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func srgbToLinear(c float64) float64 {
	v := c / 255.0
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func relativeLuminance(r, g, b float64) float64 {
	return 0.2126*srgbToLinear(r) + 0.7152*srgbToLinear(g) + 0.0722*srgbToLinear(b)
}

func wcagContrast(fg, bg style.Color) float64 {
	a := float64(fg.A) / 255.0
	r := float64(fg.R)*a + float64(bg.R)*(1-a)
	g := float64(fg.G)*a + float64(bg.G)*(1-a)
	b := float64(fg.B)*a + float64(bg.B)*(1-a)
	l1 := relativeLuminance(r, g, b)
	l2 := relativeLuminance(float64(bg.R), float64(bg.G), float64(bg.B))
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func TestThemeContrastConsistency(t *testing.T) {
	for _, stop := range backdropStops {
		faintRatio := wcagContrast(colFaint, stop.Color)
		mutedRatio := wcagContrast(colMuted, stop.Color)
		if faintRatio < 4.5 {
			t.Errorf("colFaint over stop %.2f (#%02x%02x%02x) contrast = %.2f:1, want >= 4.5:1",
				stop.At, stop.Color.R, stop.Color.G, stop.Color.B, faintRatio)
		}
		if faintRatio >= mutedRatio {
			t.Errorf("colFaint contrast %.2f:1 over stop %.2f should remain dimmer than colMuted %.2f:1",
				faintRatio, stop.At, mutedRatio)
		}
	}

	if colAccent != style.Hex("#FF5A40") {
		t.Fatalf("colAccent changed: got %+v, want #FF5A40", colAccent)
	}
	if got := appTheme().AccentText; got != colAccentText {
		t.Fatalf("appTheme().AccentText = %+v, want colAccentText %+v", got, colAccentText)
	}
	if ratio := wcagContrast(colAccentText, colAccent); ratio < 4.5 {
		t.Fatalf("colAccentText on colAccent contrast = %.2f:1, want >= 4.5:1", ratio)
	}
}

func rectsOverlap(a, b ui.Rect) bool {
	const tol = 0.5
	return a.X < b.X+b.W-tol && a.X+a.W > b.X+tol &&
		a.Y < b.Y+b.H-tol && a.Y+a.H > b.Y+tol
}

func assertNoOverlap(t *testing.T, scope string, named map[string]ui.Rect) {
	t.Helper()
	keys := make([]string, 0, len(named))
	for k := range named {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			a, b := named[keys[i]], named[keys[j]]
			if rectsOverlap(a, b) {
				t.Errorf("%s: hit rects overlap: %q %+v and %q %+v", scope, keys[i], a, keys[j], b)
			}
		}
	}
}

func assertMinTouchTarget(t *testing.T, scope string, tt *ui.Tester, labels ...string) map[string]ui.Rect {
	t.Helper()
	rects := make(map[string]ui.Rect, len(labels))
	for _, label := range labels {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s: missing control %q", scope, label)
		}
		if r.W < 44 || r.H < 44 {
			t.Errorf("%s: %q hit target = %.1fx%.1f, want >= 44x44", scope, label, r.W, r.H)
		}
		rects[label] = r
	}
	return rects
}

func TestExpandedTouchTargetsAndNoOverlap(t *testing.T) {
	episodes := []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}, {Name: "第3集"}}
	detail := catalog.Detail{
		Name:    "示例影片",
		Pic:     "https://example.com/poster.jpg",
		Content: "一段用于检查布局与触控热区的示例简介。",
		Sources: []catalog.Source{{Name: "线路一", Episodes: episodes}},
	}
	sources := []detailSource{
		{entry: testSiteEntry("src-a", "示例源 A"), label: "示例源 A"},
		{entry: testSiteEntry("src-b", "示例源 B"), label: "示例源 B"},
	}

	for _, vp := range []struct {
		name        string
		w, h        float32
		top, bottom float32
	}{
		{"phone-390x844", 390, 844, 44, 34},
		{"narrow-320x568", 320, 568, 28, 20},
	} {
		t.Run("detail-"+vp.name, func(t *testing.T) {
			s := fakeShell()
			s.fetchSharePoster = func(ctx context.Context, _ string) (image.Image, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			s.favoriteWrites = map[string]*detailFavoriteWrite{
				store.NameKey(detail.Name): {saved: false, desired: false},
			}
			s.detail = &detailState{sources: sources, detail: detail, favLoaded: true}
			tt := ui.NewTester(s.view, vp.w, vp.h)
			tt.SetInsets(vp.top, 0, vp.bottom, 0)

			rects := assertMinTouchTarget(t, vp.name, tt, "返回", "分享", "追剧", "选集", "片源")
			play, ok := tt.Find("▶ 播放第1集")
			if !ok {
				t.Fatalf("%s: missing play button", vp.name)
			}
			syn, ok := tt.Find("展开简介")
			if !ok {
				t.Fatalf("%s: missing synopsis toggle", vp.name)
			}
			assertNoOverlap(t, vp.name+" header", map[string]ui.Rect{
				"返回": rects["返回"],
				"分享": rects["分享"],
			})
			assertNoOverlap(t, vp.name+" fav", map[string]ui.Rect{
				"追剧":   rects["追剧"],
				"播放按钮": play,
				"展开简介": syn,
				"选集":   rects["选集"],
				"片源":   rects["片源"],
			})
			assertNoOverlap(t, vp.name+" detail tabs", map[string]ui.Rect{
				"选集": rects["选集"],
				"片源": rects["片源"],
			})

			// Outer corner of the 44x44 favorite hit target should toggle fav.
			fav := rects["追剧"]
			tt.ClickAt(ui.Point{X: fav.X + 2, Y: fav.Y + 2})
			if !s.detail.fav {
				t.Errorf("%s: tapping outer corner of 追剧 (%.1f, %.1f) did not toggle favorite", vp.name, fav.X+2, fav.Y+2)
			}
			// Outer corner of the 44x44 share hit target should open share modal.
			share := rects["分享"]
			tt.ClickAt(ui.Point{X: share.X + 2, Y: share.Y + 2})
			if !s.share.open {
				t.Errorf("%s: tapping outer corner of 分享 (%.1f, %.1f) did not open share modal", vp.name, share.X+2, share.Y+2)
			}
			if w := tt.OwnedWrites(); len(w) > 0 {
				t.Errorf("%s: unexpected owned writes after tapping 分享: %v", vp.name, w)
			}
			s.closeShareDialog()
			s.refresh()
			tt.Frame()
			// Outer corner of the 44x44 back hit target should close detail.
			back := rects["返回"]
			tt.ClickAt(ui.Point{X: back.X + 2, Y: back.Y + 2})
			if s.detail != nil {
				t.Errorf("%s: tapping outer corner of 返回 (%.1f, %.1f) did not close detail", vp.name, back.X+2, back.Y+2)
			}
		})
	}

	t.Run("portrait-player", func(t *testing.T) {
		s := fakeShell()
		s.player = &playerState{
			title:   "示例影片",
			rate:    1,
			sources: sources,
			detail:  detail,
		}
		tt := ui.NewTester(s.view, 320, 700)
		tt.SetInsets(48, 8, 34, 8)

		rects := assertMinTouchTarget(t, "portrait", tt, "返回", "播放", "全屏", "选集", "片源", "播放设置", "弹幕设置")
		seek, ok := tt.Find("播放进度")
		if !ok {
			t.Fatal("portrait: missing 播放进度")
		}
		assertNoOverlap(t, "portrait bottom bar", map[string]ui.Rect{
			"播放":   rects["播放"],
			"播放进度": seek,
			"全屏":   rects["全屏"],
		})
		assertNoOverlap(t, "portrait tabs", map[string]ui.Rect{
			"选集":   rects["选集"],
			"片源":   rects["片源"],
			"播放设置": rects["播放设置"],
			"弹幕设置": rects["弹幕设置"],
		})
	})

	t.Run("fullscreen-player", func(t *testing.T) {
		s := fakeShell()
		s.player = &playerState{
			title:      "示例影片",
			fullscreen: true,
			rate:       1,
			sources:    sources,
			detail:     detail,
			epIdx:      1,
		}
		tt := ui.NewTester(s.view, 568, 320)
		tt.SetInsets(0, 30, 16, 20)

		// Fullscreen renders two controls labelled "退出全屏" (top 34x34 header
		// button and bottom 44x44 transport glyph) and two labelled "播放"
		// (64x64 center circle and 44x44 transport glyph). Verify the transport
		// bar controls by selecting nodes in the lower half of the viewport.
		rects := assertMinTouchTarget(t, "fullscreen", tt, "上一集", "下一集", "弹幕", "更多")
		for _, label := range []string{"播放", "退出全屏"} {
			var found ui.Rect
			ok := false
			for _, n := range tt.Access().Nodes {
				if n.Label == label && n.Bounds.Y > 200 {
					found = ui.Rect{X: float32(n.Bounds.X), Y: float32(n.Bounds.Y), W: float32(n.Bounds.W), H: float32(n.Bounds.H)}
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("fullscreen: missing bottom-bar control %q", label)
			}
			if found.W < 44 || found.H < 44 {
				t.Errorf("fullscreen: bottom-bar %q hit target = %.1fx%.1f, want >= 44x44", label, found.W, found.H)
			}
			rects[label] = found
		}
		seek, ok := tt.Find("播放进度")
		if !ok {
			t.Fatal("fullscreen: missing 播放进度")
		}
		rate, ok := tt.Find("倍速")
		if !ok {
			t.Fatal("fullscreen: missing 倍速")
		}
		ep, ok := tt.Find("选集")
		if !ok {
			t.Fatal("fullscreen: missing 选集")
		}
		assertNoOverlap(t, "fullscreen transport", map[string]ui.Rect{
			"上一集":  rects["上一集"],
			"播放":   rects["播放"],
			"下一集":  rects["下一集"],
			"播放进度": seek,
			"弹幕":   rects["弹幕"],
			"倍速":   rate,
			"选集":   ep,
			"更多":   rects["更多"],
			"退出全屏": rects["退出全屏"],
		})
	})

	t.Run("dock-search-orb", func(t *testing.T) {
		s := fakeShell()
		tt := ui.NewTester(s.view, 320, 700)
		tt.SetInsets(48, 0, 34, 0)
		search, ok := tt.Find("搜索")
		if !ok {
			t.Fatal("dock: missing 搜索")
		}
		if search.W != 56 || search.H != 56 {
			t.Errorf("dock: 搜索 size = %.1fx%.1f, want 56x56", search.W, search.H)
		}
		settings, ok := tt.Find("设置")
		if !ok {
			t.Fatal("dock: missing 设置")
		}
		assertNoOverlap(t, "dock", map[string]ui.Rect{
			"搜索": search,
			"设置": settings,
		})
	})
}
