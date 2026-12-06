package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/douban"
)

func TestPageHeadersUseTopInsetOnce(t *testing.T) {
	for _, tc := range []struct {
		name  string
		label string
		open  func(*shell)
	}{
		{"home", "搜索影片、演员…", func(s *shell) { s.tab = tabHome }},
		{"library", "我的追剧", func(s *shell) { s.tab = tabLibrary }},
		{"live", "直播频道", func(s *shell) { s.tab = tabLive }},
		{"settings", "小幕", func(s *shell) { s.tab = tabSettings }},
		{"cloud accounts", "网盘账号", func(s *shell) { s.tab, s.settings.panOpen = tabSettings, true }},
		{"search", "‹", func(s *shell) { s.search.open = true }},
		{"detail", "‹", func(s *shell) { s.detail = &detailState{hint: "示例", loading: true} }},
		{"QR scanner", "扫码导入", func(s *shell) { s.scan = &scanState{} }},
		{"portrait player", "‹", func(s *shell) { s.player = &playerState{opening: true} }},
		{"fullscreen player", "‹", func(s *shell) { s.player = &playerState{opening: true, fullscreen: true} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const topInset = 24
			s := fakeShell()
			tc.open(s)
			tt := ui.NewTester(s.view, 320, 700)
			base, ok := tt.Find(tc.label)
			if !ok {
				t.Fatalf("header control %q is missing", tc.label)
			}

			tt.SetInsets(topInset, 0, 16, 0)
			inset, ok := tt.Find(tc.label)
			if !ok || inset.Y-base.Y != topInset {
				t.Fatalf("%q should move down by one top inset: base %+v, with inset %+v", tc.label, base, inset)
			}

			bg := tt.Image().RGBAAt(160, topInset/4)
			if bg.R != colBG.R || bg.G != colBG.G || bg.B != colBG.B || bg.A != colBG.A {
				t.Errorf("top inset background = %v, want %v", bg, colBG)
			}
		})
	}
}

func TestNarrowPageRowsStayInsideTheirMargins(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tab   int
		label string
	}{
		{"settings", tabSettings, "›"},
		{"live", tabLive, "☆"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeShell()
			s.tab = tc.tab
			tt := ui.NewTester(s.view, 320, 700)
			tt.SetInsets(24, 0, 16, 0)
			r, ok := tt.Find(tc.label)
			if !ok || r.X+r.W > 304 {
				t.Fatalf("trailing control %q must fit before the page margin: %+v", tc.label, r)
			}
		})
	}
}

func TestImportSheetFitsAboveKeyboard(t *testing.T) {
	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetImport
	tt := ui.NewTester(s.view, 320, 700)
	tt.SetInsets(24, 0, 310, 0)
	for _, label := range []string{"导入配置", "配置地址（粘贴链接）", "导入"} {
		r, ok := tt.Find(label)
		if !ok || r.H <= 0 || r.Y < 24 || r.Y+r.H > 390 {
			t.Errorf("%q must be visible above the keyboard: %+v", label, r)
		}
	}
}

func TestPlaybackErrorKeepsRetryClear(t *testing.T) {
	s := fakeShell()
	s.player = &playerState{title: "示例", live: true}
	s.player.vp.Error = "media error"
	tt := ui.NewTester(s.view, 320, 700)
	tt.SetInsets(24, 0, 16, 0)
	if !tt.HasText("重试") || tt.HasText("▶") {
		t.Fatal("a playback error must show the retry action without a play control over it")
	}
}

func TestPosterGridFitsPhoneAndTablet(t *testing.T) {
	for _, tc := range []struct {
		name    string
		width   int
		columns int
	}{
		{"compact phone", 320, 4},
		{"phone", 390, 4},
		{"tablet", 768, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeShell()
			s.home.cw = nil
			titles := []string{"甲", "乙", "丙", "丁", "戊", "己", "庚"}
			s.home.hot = nil
			for _, title := range titles {
				s.home.hot = append(s.home.hot, hotCard{Title: title, Meta: "8.0"})
			}
			tt := ui.NewTester(s.view, tc.width, 700)
			first, ok := tt.Find(titles[0])
			lastInRow, lastOK := tt.Find(titles[tc.columns-1])
			next, nextOK := tt.Find(titles[tc.columns])
			if !ok || !lastOK || !nextOK || first.Y != lastInRow.Y || next.Y <= first.Y {
				t.Fatalf("expected %d posters in the first row: first %+v, last %+v, next %+v", tc.columns, first, lastInRow, next)
			}
		})
	}
}

func TestTabsCanBeTappedWithSystemInsets(t *testing.T) {
	s := fakeShell()
	tt := ui.NewTester(s.view, 320, 700)
	tt.SetInsets(24, 0, 24, 0)
	for _, target := range []struct {
		label string
		tab   int
	}{
		{"片库", tabLibrary}, {"直播", tabLive}, {"设置", tabSettings}, {"主页", tabHome},
	} {
		r, ok := tt.Find(target.label)
		if !ok || r.Y+r.H > 676 || r.H <= 0 {
			t.Fatalf("tab %q must be visible above the system bar: %+v", target.label, r)
		}
		x, y := r.X+r.W/2, r.Y+r.H/2
		tt.FingerDown(x, y)
		tt.FingerUp(x, y)
		tt.Frame()
		if s.tab != target.tab {
			t.Fatalf("tap on %q left tab index at %d", target.label, s.tab)
		}
	}
}

func TestHomePostersScrollBehindTabBar(t *testing.T) {
	const cover = "https://example.com/overlay-test.png"
	bitmap := image.NewRGBA(image.Rect(0, 0, 30, 42))
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(color.RGBA{R: 240, A: 255}), image.Point{}, draw.Src)
	posters.mu.Lock()
	posters.entries[cover] = &posterEntry{src: ui.NewBitmap(bitmap)}
	posters.mu.Unlock()
	t.Cleanup(func() {
		posters.mu.Lock()
		delete(posters.entries, cover)
		posters.mu.Unlock()
	})

	s := fakeShell()
	s.home.hot = nil
	for i := 1; i <= 24; i++ {
		s.home.hot = append(s.home.hot, hotCard{Title: fmt.Sprintf("示例 %d", i), Cover: cover, Meta: "样本"})
	}
	s.home.hot[len(s.home.hot)-1].Meta = "最后一条简介"
	tt := ui.NewTester(s.view, 390, 844)
	tt.SetInsets(54, 0, 34, 0)
	tab, ok := tt.Find("片库")
	if !ok {
		t.Fatal("missing tab bar")
	}
	first, ok := tt.Find("示例 1")
	if !ok {
		t.Fatal("missing first poster")
	}
	tt.FingerDown(190, 500)
	tt.FingerMove(190, 440)
	tt.FingerMove(190, 400)
	tt.FingerUp(190, 400)
	moved, ok := tt.Find("示例 1")
	if !ok || moved.Y >= first.Y || s.search.open {
		t.Fatalf("swiping up should move the grid without opening a poster: before %+v, after %+v", first, moved)
	}
	x, y := int(tab.X+tab.W/4), int(tab.Y+tab.H*0.75)
	withPoster := tt.Image().RGBAAt(x, y)

	tt.Scroll(190, 500, 0, 2000)
	last, ok := tt.Find("最后一条简介")
	if !ok || last.Y+last.H > tab.Y-8 {
		t.Fatalf("last poster must scroll fully above the tab bar: %+v, tab %+v", last, tab)
	}
	withoutPoster := tt.Image().RGBAAt(x, y)
	if int(withPoster.R)-int(withoutPoster.R) < 25 {
		t.Fatalf("red poster should show through the tab bar: with poster %v, at scroll end %v", withPoster, withoutPoster)
	}

	tt.Scroll(190, 500, 0, -2000)
	tt.Scroll(190, 500, 0, 100)
	tt.FingerDown(float32(x), float32(y))
	tt.FingerUp(float32(x), float32(y))
	tt.Frame()
	if s.tab != tabLibrary || s.search.open {
		t.Fatal("tap on the tab bar should open the tab above the poster")
	}
}

func TestOtherTabPagesScrollBehindTabBar(t *testing.T) {
	for _, tc := range []struct {
		name string
		tab  int
		last string
	}{
		{"片库", tabLibrary, "榜单片尾"},
		{"直播", tabLive, "最后一个频道"},
		{"设置", tabSettings, disclaimerPrivacy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeShell()
			s.tab = tc.tab
			for range 4 {
				s.library.charts[0] = append(s.library.charts[0], hotCard{Title: "示例电影"})
				s.live.groups[0].Channels = append(s.live.groups[0].Channels, liveChannelRow{Name: "示例频道"})
			}
			s.library.charts[0] = append(s.library.charts[0], hotCard{Title: "榜单片尾"})
			s.live.groups[0].Channels = append(s.live.groups[0].Channels, liveChannelRow{Name: "最后一个频道"})

			tt := ui.NewTester(s.view, 320, 480)
			tt.SetInsets(24, 0, 24, 0)
			tab, ok := tt.Find("主页")
			if !ok {
				t.Fatal("missing tab bar")
			}
			before := tt.Image()
			tt.Scroll(160, 210, 0, 2000)
			last, ok := tt.Find(tc.last)
			if !ok || last.Y < 24 || last.Y+last.H > tab.Y-8 {
				t.Fatalf("last item should be fully visible above the tab bar: %+v, tab %+v", last, tab)
			}
			after := tt.Image()
			for y := int(tab.Y + tab.H/2); y < int(tab.Y+tab.H-3); y++ {
				for x := 40; x < 280; x++ {
					if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
						return
					}
				}
			}
			t.Fatal("the content visible through the tab bar should change when scrolling")
		})
	}
}

func TestSettingsDisclaimerSitsAboveTabBar(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		scroll        bool
		notice        bool
	}{
		{320, 480, true, true},
		{390, 844, false, true},
		{768, 1024, false, false},
	} {
		t.Run(fmt.Sprintf("%dx%d", tc.width, tc.height), func(t *testing.T) {
			s := fakeShell()
			s.tab = tabSettings
			if tc.notice {
				s.settings.notice = "示例通知：这是一段足够长的设置通知，用来检查文字换行时是否仍然给免责声明留出正确的空隙。"
			}
			tt := ui.NewTester(s.view, tc.width, tc.height)
			tt.SetInsets(24, 0, 24, 0)
			if tc.scroll {
				before, _ := tt.Find(s.settings.notice)
				tt.Scroll(160, 210, 0, 2000)
				if after, ok := tt.Find(s.settings.notice); !ok || after != before {
					t.Fatal("settings notice should stay visible while the page scrolls")
				}
			}
			about, aboutOK := tt.Find("关于小幕")
			heading, headingOK := tt.Find("免责声明")
			copy, copyOK := tt.Find(disclaimerText)
			privacy, privacyOK := tt.Find(disclaimerPrivacy)
			tab, tabOK := tt.Find("主页")
			if !aboutOK || !headingOK || !copyOK || !privacyOK || !tabOK {
				t.Fatal("missing settings footer or navigation text")
			}
			if heading.Y < about.Y+about.H || heading.Y < 24 || copy.Y < heading.Y+heading.H || privacy.Y < copy.Y+copy.H {
				t.Fatalf("settings footer lines should appear in order: row %+v, heading %+v, copy %+v, privacy %+v", about, heading, copy, privacy)
			}
			if gap := tab.Y - (privacy.Y + privacy.H); gap < 12 || gap > 36 {
				t.Fatalf("last line should sit just above navigation: gap to tab label = %.1f", gap)
			}
		})
	}
}

func TestAboutSettingsShowsTemporaryHint(t *testing.T) {
	s := fakeShell()
	s.tab = tabSettings
	tt := ui.NewTester(s.view, 320, 700)
	tt.SetInsets(24, 0, 24, 0)
	footer, _ := tt.Find("免责声明")
	if tt.HasText(aboutMessage) {
		t.Fatal("about hint should be hidden initially")
	}
	if err := tt.Click("关于小幕"); err != nil {
		t.Fatal(err)
	}
	hint, ok := tt.Find(aboutMessage)
	tab, tabOK := tt.Find("设置")
	if !ok || !tabOK || hint.X < 16 || hint.X+hint.W > 304 || hint.Y+hint.H >= tab.Y {
		t.Fatalf("about hint should fit above navigation: hint %+v, tab %+v", hint, tab)
	}
	if after, ok := tt.Find("免责声明"); !ok || after != footer {
		t.Fatal("about hint should leave the footer in place")
	}
	tt.Advance(2 * time.Second)
	if err := tt.Click("关于小幕"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText(aboutMessage) {
		t.Fatal("tapping again should restart the hint timeout")
	}
	tt.Advance(2 * time.Second)
	if tt.HasText(aboutMessage) {
		t.Fatal("about hint should disappear automatically")
	}
}

func TestLibraryChartTabsFillOneRowAndSwitchCharts(t *testing.T) {
	s := fakeShell()
	s.tab = tabLibrary
	titles := [...]string{"电影榜样本", "电视榜样本", "综艺榜样本", "动画榜样本", "纪录片榜样本"}
	for i, title := range titles {
		s.library.chartLoaded[i] = true
		s.library.charts[i] = []hotCard{{Title: title}}
	}
	tt := ui.NewTester(s.view, 320, 700)
	first, ok := tt.Find("电影")
	if !ok || first.X != 16 {
		t.Fatalf("first chart chip should start at the left margin: %+v", first)
	}
	for i, label := range []string{"电影", "电视", "综艺", "动画", "纪录片"} {
		r, ok := tt.Find(label)
		if !ok || r.Y != first.Y || r.W != first.W {
			t.Fatalf("chart chip %q should have the same width and row as the first: %+v, first %+v", label, r, first)
		}
		if i == len(titles)-1 && r.X+r.W != 304 {
			t.Fatalf("last chart chip should reach the right margin: %+v", r)
		}
		x, y := r.X+r.W/2, r.Y+r.H/2
		tt.FingerDown(x, y)
		tt.FingerUp(x, y)
		tt.Frame()
		if !tt.HasText(titles[i]) {
			t.Fatalf("tapping %q should show %q", label, titles[i])
		}
	}
}

func TestLibraryChartScrollTriggersOnlyNearEnd(t *testing.T) {
	state := libraryState{scroll: ui.ScrollState{MaxY: 500}}
	state.scroll.Y = 300
	if state.scrolledNearEnd() {
		t.Fatal("should not load more while far from the bottom")
	}
	state.scroll.Y = 480
	if !state.scrolledNearEnd() {
		t.Fatal("scrolling near the bottom should load the next page")
	}
	if state.scrolledNearEnd() {
		t.Fatal("redrawing at the same offset should not load another page")
	}
}

func TestLibraryChartNextPageErrorKeepsCardsAndRetry(t *testing.T) {
	s := fakeShell()
	s.tab = tabLibrary
	s.library.chartFeeds[0] = douban.Feed{Kind: douban.Movie, Next: 24, Total: 48}
	s.library.chartErr[0] = "下一页没拉到，稍后再试"
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText("流浪地球2") || !tt.HasText("重试") {
		t.Fatal("next-page error should keep the poster grid and show a retry action")
	}
}

func TestCompactSearchKeepsSourceLabelVisible(t *testing.T) {
	s := fakeShell()
	s.search.open, s.search.searching, s.search.searchDone = true, true, true
	s.search.total = 21
	s.search.groups = []searchGroup{
		{Site: "示例源", Videos: []searchVideo{{Title: "示例影片", Remarks: "很长的更新说明会在窄屏占满一整行并挤掉来源名称"}}},
	}
	tt := ui.NewTester(s.view, 320, 700)
	tt.SetInsets(24, 0, 24, 0)
	for _, label := range []string{"找到 1 部", "示例源"} {
		r, ok := tt.Find(label)
		if !ok || r.W < 28 || r.X+r.W > 304 {
			t.Errorf("search label %q needs room inside the page margins: %+v", label, r)
		}
	}
	if err := tt.Click("按源分组"); err != nil {
		t.Fatal(err)
	}
	if s.search.mode != searchModeSrc || !tt.HasText("示例影片") {
		t.Fatal("switching to source groups should show the same result")
	}
}

func TestLongListsReachTheirLastResult(t *testing.T) {
	for _, page := range []string{"live", "search-by-title", "search-by-source"} {
		t.Run(page, func(t *testing.T) {
			s := fakeShell()
			const last = "最后一项"
			switch page {
			case "live":
				s.tab = tabLive
				for i := range 500 {
					s.live.groups[0].Channels = append(s.live.groups[0].Channels, liveChannelRow{Name: fmt.Sprintf("频道 %d", i)})
				}
				s.live.groups = append(s.live.groups, liveGroupVM{Name: "尾部分组", Channels: []liveChannelRow{{Name: last}}})
			default:
				s.search.open, s.search.searching, s.search.searchDone = true, true, true
				if page == "search-by-source" {
					s.search.mode = searchModeSrc
				}
				g := searchGroup{Site: "示例站点"}
				for i := range 500 {
					g.Videos = append(g.Videos, searchVideo{Title: fmt.Sprintf("结果 %d", i)})
				}
				g.Videos = append(g.Videos, searchVideo{Title: last})
				s.search.groups = []searchGroup{g}
			}
			tt := ui.NewTester(s.view, 390, 844)
			if tt.HasText(last) {
				t.Fatal("offscreen result was built before scrolling")
			}
			tt.Scroll(175, 350, 0, 100000)
			if !tt.HasText(last) {
				t.Fatal("last result is missing after scrolling to the end")
			}
		})
	}
}
