package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
)

// BenchmarkDanmakuPaint compares one steady-state frame of the old
// overlay (five TextLayout draws per comment) with the baked stamp
// blit. Glyph caches are warm. Positions move every frame.
func BenchmarkDanmakuPaint(b *testing.B) {
	b.Run("empty", func(b *testing.B) {
		benchDanmakuPaint(b, 0, false)
	})
	for _, n := range []int{36, 120} {
		b.Run(fmt.Sprintf("legacy/%d", n), func(b *testing.B) {
			benchDanmakuPaint(b, n, true)
		})
		b.Run(fmt.Sprintf("stamp/%d", n), func(b *testing.B) {
			benchDanmakuPaint(b, n, false)
		})
	}
}

func benchDanmakuPaint(b *testing.B, n int, legacy bool) {
	p := benchPlayer(n)
	area := ui.Rect{W: 800, H: 700}
	layouts := map[string]*ui.TextLayout{}
	var tick int
	var paintNs int64
	var paints int
	var shown int
	view := func(c *ui.Context) {
		ui.Box(c).Size(800, 700).Draw(func(paint *ui.Painter, _ ui.Rect) {
			at := time.Duration(tick%30) * 16 * time.Millisecond
			p.dmMeasureSize = 22
			sprites := p.dmScreen.Frame(time.Second+at, area.W, area.H, 22, 1, p.measureDanmaku)
			shown = len(sprites)
			t0 := time.Now()
			if legacy {
				benchLegacyDanmaku(paint, area, sprites, layouts, 22, 0.85)
			} else {
				p.paintDanmaku(paint, area, sprites, 22, 0.85)
			}
			paintNs += time.Since(t0).Nanoseconds()
			paints++
		})
	}
	tt := ui.NewTester(view, 800, 700)
	for range 3 {
		tick++
		tt.Frame()
	}
	paintNs, paints = 0, 0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tick++
		tt.Frame()
	}
	if paints > 0 {
		b.ReportMetric(float64(paintNs)/float64(paints), "paint-ns")
	}
	b.ReportMetric(float64(shown), "sprites")
}

func benchPlayer(n int) *playerState {
	comments := make([]danmaku.Comment, n)
	for i := range comments {
		comments[i] = danmaku.Comment{
			Time:  time.Duration(i%2) * time.Second,
			Mode:  1,
			Color: 0xffffff,
			Text:  fmt.Sprintf("前方高能弹幕%04d", i),
		}
	}
	p := &playerState{
		rate: 1,
		vp:   videoplayer.State{Ready: true, Playing: true, Width: 1280, Height: 720},
	}
	p.dmScreen.SetDensity(n, 8)
	p.dmScreen.Reset(comments)
	return p
}

func benchLegacyDanmaku(paint *ui.Painter, area ui.Rect, sprites []danmaku.Sprite, layouts map[string]*ui.TextLayout, size, opacity float32) {
	outline := ui.RGBA(0, 0, 0, opacity*0.85)
	paint.Clip(area, 0, func() {
		for i := range sprites {
			sp := &sprites[i]
			layout := layouts[sp.Text]
			if layout == nil {
				layout = ui.ShapeText(sp.Text, ui.Font{Size: size}, 0)
				layouts[sp.Text] = layout
			}
			color := ui.RGBA(uint8(sp.Color>>16), uint8(sp.Color>>8), uint8(sp.Color), opacity)
			x, y := area.X+sp.X, area.Y+sp.Y
			paint.TextLayout(layout, x-1, y, outline)
			paint.TextLayout(layout, x+1, y, outline)
			paint.TextLayout(layout, x, y-1, outline)
			paint.TextLayout(layout, x, y+1, outline)
			paint.TextLayout(layout, x, y, color)
		}
	})
}
