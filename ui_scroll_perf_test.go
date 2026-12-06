package main

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

func BenchmarkAppScroll(b *testing.B) {
	for _, page := range []string{"library", "live", "search-by-title", "search-by-source", "settings"} {
		b.Run(page, func(b *testing.B) {
			s := fakeShell()
			switch page {
			case "library":
				s.tab = tabLibrary
				for i := range 24 {
					s.library.charts[0] = append(s.library.charts[0], hotCard{Title: fmt.Sprintf("影片 %d", i), Meta: "8.0"})
				}
			case "live":
				s.tab = tabLive
				for i := range 2000 {
					s.live.groups[0].Channels = append(s.live.groups[0].Channels, liveChannelRow{Name: fmt.Sprintf("频道 %d", i)})
				}
			case "settings":
				s.tab = tabSettings
				s.settings.aboutOpen = true
			default:
				s.search.open, s.search.searching, s.search.searchDone = true, true, true
				if page == "search-by-source" {
					s.search.mode = searchModeSrc
				}
				for i := range 20 {
					g := searchGroup{Site: fmt.Sprintf("示例站点 %d", i)}
					for j := range 30 {
						g.Videos = append(g.Videos, searchVideo{Title: fmt.Sprintf("搜索结果 %d", i*30+j), VideoID: fmt.Sprint(j)})
					}
					s.search.groups = append(s.search.groups, g)
				}
			}
			tt := ui.NewTester(s.view, 390, 844)
			tt.SetInsets(54, 0, 34, 0)
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				dy := float32(12)
				if i%2 == 1 {
					dy = -dy
				}
				tt.Scroll(190, 500, 0, dy)
			}
		})
	}
}
