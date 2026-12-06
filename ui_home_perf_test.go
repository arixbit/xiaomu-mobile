package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/egoist/mygo/ui"
)

func BenchmarkHomeScroll(b *testing.B) {
	s := fakeShell()
	s.home.hot = nil
	const cover = "https://example.com/benchmark-cover.png"
	bitmap := image.NewRGBA(image.Rect(0, 0, 214, 300))
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(color.RGBA{R: 240, A: 255}), image.Point{}, draw.Src)
	posters.mu.Lock()
	posters.entries[cover] = &posterEntry{src: ui.NewBitmap(bitmap)}
	posters.mu.Unlock()
	b.Cleanup(func() {
		posters.mu.Lock()
		delete(posters.entries, cover)
		posters.mu.Unlock()
	})
	for i := range 24 {
		s.home.hot = append(s.home.hot, hotCard{Title: fmt.Sprintf("示例影片 %d", i), Cover: cover, Meta: "8.0"})
	}
	b.ReportAllocs()
	tt := ui.NewTester(s.view, 390, 844)
	tt.SetScale(3)
	tt.SetInsets(54, 0, 34, 0)
	b.ResetTimer()
	for i := range b.N {
		dy := float32(12)
		if i%2 == 1 {
			dy = -dy
		}
		tt.Scroll(190, 500, 0, dy)
	}
}
