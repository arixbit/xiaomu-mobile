package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/douban"
)

func TestDetailPosterFadesAndFillsOneScreen(t *testing.T) {
	const cover = "https://example.com/fade-poster.png"
	bitmap := image.NewRGBA(image.Rect(0, 0, 8, 8))
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(color.RGBA{R: 240, G: 40, B: 40, A: 255}), image.Point{}, draw.Src)
	posters.mu.Lock()
	posters.entries["detail:"+cover] = &posterEntry{src: ui.NewBitmap(bitmap)}
	posters.mu.Unlock()
	t.Cleanup(func() {
		posters.mu.Lock()
		delete(posters.entries, "detail:"+cover)
		posters.mu.Unlock()
	})
	s := fakeShell()
	s.detail = &detailState{
		sources: []detailSource{{label: "示例源"}},
		detail: catalog.Detail{
			Name: "示例影片", Pic: cover, Content: "示例简介够两行",
			Sources: []catalog.Source{
				{Name: "线路一", Episodes: []catalog.Episode{{Name: "第1集"}}},
				{Name: "线路二", Episodes: []catalog.Episode{{Name: "第1集"}}},
			},
		},
	}
	tt := ui.NewTester(s.view, 390, 844)
	tt.SetInsets(28, 0, 24, 0)
	img := tt.Image()
	title, ok := tt.Find("示例影片")
	last, lastOK := tt.Find("线路二")
	if !ok || !lastOK {
		t.Fatal("title and the last line should both be on the collapsed page")
	}
	// The lower half of the poster, just above the title, is the wash
	// rather than the red picture. The middle of the poster stays red.
	low := img.RGBAAt(195, int(title.Y+title.H+12))
	mid := img.RGBAAt(195, int(title.Y*0.45))
	if low.R > 60 || low.B+15 < low.R || mid.R < 160 {
		t.Fatalf("poster should fade toward the page at the bottom and stay visible in the middle: low %v mid %v title %+v", low, mid, title)
	}
	viewport := float32(844 - 24)
	if last.Y < title.Y || last.Y+last.H > viewport || viewport-(last.Y+last.H) > 24 {
		t.Fatalf("collapsed detail should fill one screen, last row %+v viewport %.0f", last, viewport)
	}
}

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
		{"detail", "返回", func(s *shell) { s.detail = &detailState{hint: "示例", loading: true} }},
		{"QR scanner", "扫码导入", func(s *shell) { s.scan = &scanState{} }},
		{"portrait player", "返回", func(s *shell) { s.player = &playerState{opening: true} }},
		{"fullscreen player", "退出全屏", func(s *shell) { s.player = &playerState{opening: true, fullscreen: true} }},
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
			want := colBG
			// The detail poster paints behind the status bar on purpose.
			if s.detail == nil && (bg.R != want.R || bg.G != want.G || bg.B != want.B || bg.A != want.A) {
				t.Errorf("top inset background = %v, want %v", bg, want)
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
		{"live", tabLive, "收藏 CCTV-1"},
		{"live search", tabLive, "搜索频道"},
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

func TestDetailShowsSourceLinesAndEpisodesOnFirstScreen(t *testing.T) {
	const cover = "https://example.com/detail-hero-layout.png"
	posters.mu.Lock()
	posters.entries["detail:"+cover] = &posterEntry{src: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 120, 180)))}
	posters.mu.Unlock()
	t.Cleanup(func() {
		posters.mu.Lock()
		delete(posters.entries, "detail:"+cover)
		posters.mu.Unlock()
	})

	s := fakeShell()
	episodes := []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}
	s.detail = &detailState{
		sources: []detailSource{{label: "示例源 A"}, {label: "示例源 B"}},
		detail: catalog.Detail{
			Name:    "示例影片",
			Pic:     cover,
			Content: "示例简介",
			Sources: []catalog.Source{
				{Name: "线路一", Episodes: episodes},
				{Name: "线路二", Episodes: episodes},
				{Name: "线路三", Episodes: episodes},
			},
		},
	}
	tt := ui.NewTester(s.view, 390, 844)
	tt.SetInsets(28, 0, 24, 0)
	var end float32
	for _, labels := range [][]string{
		{"示例影片"}, {"▶ 播放第1集"}, {"简介", "追剧"}, {"示例简介"},
		{"选集"}, {"1", "2"}, {"可选源"},
		{"示例源 A", "示例源 B"}, {"线路一", "线路二", "线路三"},
	} {
		rowEnd := end
		for _, label := range labels {
			r, ok := tt.Find(label)
			if !ok || r.H <= 0 || r.W <= 0 || r.Y < end || r.Y+r.H > 820 {
				t.Fatalf("%q should be visible in order on the first screen: %+v", label, r)
			}
			rowEnd = max(rowEnd, r.Y+r.H)
		}
		end = rowEnd
	}
	if err := tt.Click("线路二"); err != nil || s.detail.lineIdx != 1 {
		t.Fatalf("line should be selectable on the first screen: %v", err)
	}
	if err := tt.Click("2"); err != nil {
		t.Fatal(err)
	}
	play, playOK := tt.Find("▶ 播放第2集")
	if !playOK || play.X != 16 || play.W != 358 {
		t.Fatalf("primary action should fill the space between its margins: %+v", play)
	}
	s.detail.loading = true
	tt.Frame()
	if !tt.HasText("正在加载线路…") || !tt.HasText("示例源 B") || tt.HasText("线路一") {
		t.Fatal("switching sources should keep source choices visible while hiding old lines")
	}
	if err := tt.Click("返回"); err != nil || s.detail != nil {
		t.Fatalf("back should stay reachable while switching sources: %v", err)
	}
}

func TestDiscoveryPosterKeepsOriginWhenLookupIsUnavailable(t *testing.T) {
	s := fakeShell()
	s.tab = tabLibrary
	s.svc = app.NewService(nil)
	synctest.Test(t, func(t *testing.T) {
		s.openDiscoveryDetail(hotCard{Title: "示例影片"})
		synctest.Wait()
		if s.detail == nil || s.detail.hint != "示例影片" || s.detail.findingSources || s.search.open || s.tab != tabLibrary {
			t.Fatal("opening a library poster should keep the library active and show detail")
		}
	})
	tt := ui.NewTester(s.view, 320, 568)
	if !tt.HasText("示例影片") || !tt.HasText("重试") {
		t.Fatal("an unavailable lookup should show the title and retry in detail")
	}
	if err := tt.Click("返回"); err != nil || s.detail != nil || s.tab != tabLibrary {
		t.Fatalf("closing detail should return to the library: %v", err)
	}
}

func TestDiscoveryDetailKeepsCoverAcrossLoadingStages(t *testing.T) {
	const chartCover = "https://example.com/chart-cover.png"
	const sourceCover = "https://example.com/source-cover.png"
	covers := map[string]color.RGBA{
		chartCover:  {R: 200, A: 255},
		sourceCover: {B: 220, A: 255},
	}
	posters.mu.Lock()
	for cover, tone := range covers {
		bitmap := image.NewRGBA(image.Rect(0, 0, 32, 48))
		draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(tone), image.Point{}, draw.Src)
		posters.entries["detail:"+cover] = &posterEntry{src: ui.NewBitmap(bitmap)}
	}
	posters.mu.Unlock()
	t.Cleanup(func() {
		posters.mu.Lock()
		for cover := range covers {
			delete(posters.entries, "detail:"+cover)
		}
		posters.mu.Unlock()
	})

	s := fakeShell()
	d := &detailState{hint: "示例影片", coverHint: chartCover, findingSources: true}
	s.detail = d
	tt := ui.NewTester(s.view, 320, 568)
	tt.SetInsets(42, 0, 24, 0)
	initial := tt.Image()
	if !tt.HasText("正在查找片源…") || !tt.HasText("选集") {
		t.Fatal("searching should show source and episode placeholders")
	}
	d.sources = []detailSource{{label: "示例源"}}
	d.loading = true
	tt.Frame()
	waitingForLines := tt.Image()
	if !tt.HasText("正在加载线路…") || !tt.HasText("示例源") || !tt.HasText("选集") {
		t.Fatal("the first source should replace its placeholder while the line and episode skeletons stay visible")
	}
	d.detail = catalog.Detail{Name: "示例影片", Pic: sourceCover, Sources: []catalog.Source{
		{Name: "线路一", Episodes: []catalog.Episode{{Name: "第1集"}}},
	}}
	d.loading = false
	d.findingSources = false
	tt.Frame()
	loaded := tt.Image()
	hero := initial.RGBAAt(160, 120)
	if hero.R < 120 || waitingForLines.RGBAAt(160, 120) != hero {
		t.Fatal("the same discovery cover should stay visible while sources load")
	}
	loadedPx := loaded.RGBAAt(160, 120)
	if loadedPx.R < 80 || loadedPx.B > loadedPx.R {
		t.Fatalf("the discovery cover should stay after the source responds, not be replaced: %v", loadedPx)
	}
	play, ok := tt.Find("▶ 播放第1集")
	if !ok || !tt.HasText("1") || tt.HasText("正在加载线路…") {
		t.Fatal("the completed detail should show its playable episode")
	}
	x, y := int(play.X+26), int(detailHeroMin+detailPlayTop+detailPlayH/2)
	placeholder := initial.RGBAAt(x, y)
	if placeholder.R != colPlaceholder.R || placeholder.G != colPlaceholder.G || placeholder.B != colPlaceholder.B ||
		waitingForLines.RGBAAt(x, y) != placeholder {
		t.Fatalf("the play skeleton should stay put while sources load: %v", placeholder)
	}
	if loaded.RGBAAt(int(play.X+26), int(play.Y+play.H/2)) == placeholder {
		t.Fatal("the loaded play button should replace its skeleton")
	}
}

func TestSystemBackCancelsBothDetailRequests(t *testing.T) {
	lookup, cancelLookup := context.WithCancel(context.Background())
	detail, cancelDetail := context.WithCancel(context.Background())
	defer cancelLookup()
	defer cancelDetail()
	s := fakeShell()
	s.detail = &detailState{findCancel: cancelLookup, cancel: cancelDetail}
	s.goBack()
	if s.detail != nil || lookup.Err() == nil || detail.Err() == nil {
		t.Fatal("leaving detail should cancel the source lookup and the selected source request")
	}
}

func TestDetailPlayLabelSitsInTheButton(t *testing.T) {
	s := fakeShell()
	s.detail = &detailState{detail: catalog.Detail{
		Name:    "示例影片",
		Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "第1集"}}}},
	}}
	tt := ui.NewTester(s.view, 390, 844)
	label, ok := tt.Find("▶ 播放第1集")
	if !ok || label.H <= 0 {
		t.Fatal("missing play button")
	}
	img := tt.Image()
	x := int(label.X) + 24
	mid := int(label.Y + label.H/2)
	on := func(y int) bool {
		if y < 0 || y >= img.Bounds().Dy() {
			return false
		}
		c := img.RGBAAt(x, y)
		return c.R > 200 && c.G > 40 && c.G < 160 && c.R > c.B+80
	}
	if !on(mid) {
		t.Fatalf("play label should sit on the button, color %v at %d,%d", img.RGBAAt(x, mid), x, mid)
	}
	top, bot := mid, mid
	for top > 0 && on(top-1) {
		top--
	}
	for bot+1 < img.Bounds().Dy() && on(bot+1) {
		bot++
	}
	if center := (top + bot) / 2; center-mid > 2 || mid-center > 2 {
		t.Fatalf("play label center y=%d, button %d-%d center %d", mid, top, bot, center)
	}
}

func TestDetailPosterCoversStatusBarAndBottomMatchesPage(t *testing.T) {
	const cover = "https://example.com/edge-to-edge-poster.png"
	bitmap := image.NewRGBA(image.Rect(0, 0, 32, 48))
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(color.RGBA{R: 240, A: 255}), image.Point{}, draw.Src)
	posters.mu.Lock()
	posters.entries["detail:"+cover] = &posterEntry{src: ui.NewBitmap(bitmap)}
	posters.mu.Unlock()
	t.Cleanup(func() {
		posters.mu.Lock()
		delete(posters.entries, "detail:"+cover)
		posters.mu.Unlock()
	})
	s := fakeShell()
	s.detail = &detailState{detail: catalog.Detail{Name: "示例影片", Pic: cover}}
	tt := ui.NewTester(s.view, 320, 568)
	tt.SetInsets(42, 0, 24, 0)
	img := tt.Image()
	if top := img.RGBAAt(160, 0); top.R <= 100 || top.R <= top.B {
		t.Fatalf("poster should reach the physical top edge behind the status bar: %v", top)
	}
	inset, body := img.RGBAAt(3, 567), img.RGBAAt(3, 535)
	near := func(a, b uint8) bool {
		if a < b {
			a, b = b, a
		}
		return a-b <= 40
	}
	if !near(inset.R, body.R) || !near(inset.G, body.G) || !near(inset.B, body.B) {
		t.Fatalf("gesture area should continue the page gradient, not a separate bar: %v vs %v", inset, body)
	}
	back, ok := tt.Find("返回")
	if !ok || back.Y < 42 {
		t.Fatalf("back should sit inside the safe area: %+v", back)
	}
}

func TestDetailSourceStripScrollsThroughFourteenSources(t *testing.T) {
	s := fakeShell()
	s.detail = &detailState{detail: catalog.Detail{Name: "示例影片"}}
	for i := range 14 {
		s.detail.sources = append(s.detail.sources, detailSource{label: fmt.Sprintf("示例源 %02d", i+1)})
	}
	tt := ui.NewTester(s.view, 320, 568)
	tt.SetInsets(42, 0, 24, 0)
	first, ok := tt.Find("示例源 01")
	if !ok || first.W == 0 || first.H == 0 {
		t.Fatalf("the first source should be visible: %+v", first)
	}
	if last, ok := tt.Find("示例源 14"); ok && last.W > 0 {
		t.Fatalf("the last source should start outside the viewport: %+v", last)
	}
	y := first.Y + first.H/2
	for range 10 {
		tt.FingerDown(285, y)
		tt.FingerMove(188, y)
		tt.FingerMove(70, y)
		tt.FingerUp(70, y)
	}
	last, ok := tt.Find("示例源 14")
	if !ok || last.W <= 0 || last.Y != first.Y || last.X+last.W > 304 || s.detail.srcIdx != 0 {
		t.Fatalf("horizontal swipes should reveal the last source without selecting one: %+v", last)
	}
}

func TestFullscreenControlsAndPanelsStayReachable(t *testing.T) {
	s := fakeShell()
	s.player = &playerState{
		title: "一部标题很长的示例影片", fullscreen: true, rate: 1,
		sources: []detailSource{{label: "原片源"}, {label: "备用片源"}},
		detail: catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{
			{Name: "第1集"}, {Name: "第2集"}, {Name: "第3集"},
		}}}},
		epIdx: 1,
	}
	tt := ui.NewTester(s.view, 568, 320)
	tt.SetInsets(0, 30, 16, 20)
	for _, label := range []string{"退出全屏", s.player.displayTitle(), "锁屏", "快退10秒", "播放", "快进10秒", "上一集", "下一集", "选集", "更多"} {
		bounds, ok := tt.Find(label)
		if !ok || bounds.X < 20 || bounds.X+bounds.W > 538 || bounds.Y+bounds.H > 304 {
			t.Fatalf("%q should fit inside the landscape safe area: %+v", label, bounds)
		}
	}
	for _, action := range []struct {
		label string
		panel int
	}{
		{"选集", panelEpisodes},
		{"关闭面板", panelNone},
		{"更多", panelMore},
		{"关闭面板", panelNone},
	} {
		if err := tt.Click(action.label); err != nil {
			t.Fatal(err)
		}
		if s.player.panel != action.panel {
			t.Fatalf("tap on %s opened panel %d, want %d", action.label, s.player.panel, action.panel)
		}
		if action.panel == panelEpisodes {
			back, backOK := tt.Find("退出全屏")
			close, closeOK := tt.Find("关闭面板")
			if !backOK || !closeOK || back.Y != close.Y || back.H != close.H {
				t.Fatalf("the episode drawer and back button should share the top row: back %+v, close %+v", back, close)
			}
			if !tt.HasText("可选源") || !tt.HasText("原片源") || !tt.HasText("备用片源") {
				t.Fatal("the landscape episode drawer should expose the saved and alternative sources")
			}
		}
	}
	if err := tt.Click("倍速"); err != nil {
		t.Fatal(err)
	}
	if s.player.panel != panelNone || s.player.rate != 1.25 {
		t.Fatalf("speed should cycle in place, panel %d rate %v", s.player.panel, s.player.rate)
	}
	back, _ := tt.Find("快退10秒")
	play, _ := tt.Find("播放")
	fwd, _ := tt.Find("快进10秒")
	lock, _ := tt.Find("锁屏")
	mid := float32(568) / 2
	if play.X > mid || play.X+play.W < mid || back.X+back.W > play.X || fwd.X < play.X+play.W || lock.X < fwd.X+fwd.W {
		t.Fatalf("play stays centered, skips sit beside it, lock sits on the right: back %+v play %+v fwd %+v lock %+v", back, play, fwd, lock)
	}
	if err := tt.Click("锁屏"); err != nil {
		t.Fatal(err)
	}
	if !s.player.locked || tt.HasText("更多") {
		t.Fatal("locking should hide playback controls")
	}
	if unlock, ok := tt.Find("解锁"); !ok || unlock != lock {
		t.Fatalf("the lock button should stay in place after locking: before %+v after %+v", lock, unlock)
	}
	if err := tt.Click("解锁"); err != nil {
		t.Fatal(err)
	}
	if s.player.locked || !tt.HasText("更多") {
		t.Fatal("unlocking should restore playback controls")
	}
}

func TestLandscapePlayerButtonsShowPressFeedback(t *testing.T) {
	s := fakeShell()
	s.player = &playerState{fullscreen: true, rate: 1}
	tt := ui.NewTester(s.view, 568, 320)
	tt.SetInsets(0, 30, 16, 20)
	for _, label := range []string{"快退10秒", "快进10秒", "锁屏", "解锁"} {
		bounds, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q button", label)
		}
		x, y := bounds.X+bounds.W/2, bounds.Y+bounds.H/2
		background := func() color.RGBA { return tt.Image().RGBAAt(int(x), int(bounds.Y)+8) }
		idle := background()
		tt.FingerDown(x, y)
		if pressed := background(); pressed.R <= idle.R || pressed.R <= pressed.G {
			t.Errorf("%q should show an accent-colored background during touch: idle %v, pressed %v", label, idle, pressed)
		}
		tt.FingerUp(x, y)
		if released := background(); released != idle {
			t.Errorf("%q should restore its background on release: idle %v, released %v", label, idle, released)
		}
	}
}

func TestDetailEpisodeStripFitsFiveAndFollowsResume(t *testing.T) {
	s := fakeShell()
	eps := make([]catalog.Episode, 24)
	for i := range eps {
		eps[i].Name = fmt.Sprintf("第%d集", i+1)
	}
	s.detail = &detailState{
		epIdx: 19,
		detail: catalog.Detail{
			Name:    "示例影片",
			Sources: []catalog.Source{{Name: "线路一", Episodes: eps}},
		},
	}
	tt := ui.NewTester(s.view, 390, 844)
	current, ok := tt.Find("20")
	if !ok || current.X < 16 || current.X+current.W > 374 {
		t.Fatalf("the resumed episode should sit inside the five-wide row: %+v", current)
	}
	if first, found := tt.Find("1"); found && first.X+first.W > 16 && first.W > 0 {
		t.Fatalf("episode 1 should have scrolled out of the resumed row: %+v", first)
	}
	sixth, found := tt.Find("6")
	if found && sixth.W > 0 && sixth.X < 374 {
		t.Fatalf("a sixth square should not peek into the row: %+v", sixth)
	}
	img := tt.Image()
	x := int(current.X + current.W/2)
	midY := int(current.Y + current.H/2)
	chipPx := func(y int) bool {
		if y < 0 || y >= img.Bounds().Dy() {
			return false
		}
		c := img.RGBAAt(x, y)
		return int(c.R) > int(c.B)+8 && c.R > 40
	}
	if !chipPx(midY) {
		t.Fatalf("episode label should sit on its chip, color %v at %d,%d", img.RGBAAt(x, midY), x, midY)
	}
	top, bot := midY, midY
	for top > 0 && chipPx(top-1) {
		top--
	}
	for bot+1 < img.Bounds().Dy() && chipPx(bot+1) {
		bot++
	}
	if chipMid := (top + bot) / 2; chipMid-midY > 3 || midY-chipMid > 3 {
		t.Fatalf("episode label center y=%d, chip %d-%d center %d", midY, top, bot, chipMid)
	}
}

func TestDanmakuSearchFillsFromTheEpisode(t *testing.T) {
	s := fakeShell()
	s.player = &playerState{
		title: "示例影片", panel: panelDanmaku, epIdx: 11,
		detail: catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{
			{Name: "第12集"},
		}}}},
	}
	tt := ui.NewTester(s.view, 390, 800)
	if s.player.dmQuery != "示例影片" || s.player.dmEp != "12" || !tt.HasText("片名") || !tt.HasText("集数") {
		t.Fatalf("danmaku search should be filled before a match, query %q episode %q", s.player.dmQuery, s.player.dmEp)
	}
}

func TestPortraitDanmakuSheetLayoutAndDismissal(t *testing.T) {
	s := fakeShell()
	episodes := make([]catalog.Episode, 10)
	for i := range episodes {
		episodes[i].Name = fmt.Sprintf("第%d集", i+1)
	}
	s.player = &playerState{
		title: "示例影片", dmStatus: "自动匹配中…",
		dmPrefs:      danmakuPrefs{Size: 22, Opacity: 0.85, ProtectSubtitle: true},
		dmCandidates: []danmaku.Episode{{Anime: "示例影片", Name: "【B站】 第1集"}},
		sources:      []detailSource{{label: "示例源 A"}, {label: "示例源 B"}},
		detail:       catalog.Detail{Sources: []catalog.Source{{Name: "线路一", Episodes: episodes}, {Name: "线路二", Episodes: episodes}}},
	}
	s.svc = app.NewService(nil)
	tt := ui.NewTester(s.view, 320, 880)
	tt.SetInsets(48, 0, 34, 0)
	open := func() {
		t.Helper()
		if err := tt.Click("弹幕设置"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(320 * time.Millisecond)
	}
	before, _ := tt.Find("1")
	open()
	first, firstOK := tt.Find("1")
	heading, headingOK := tt.Find("弹幕匹配")
	if !firstOK || !headingOK || first != before || first.Y+first.H >= heading.Y ||
		!tt.HasText("示例影片") || tt.HasText("可选源") || tt.HasText("线路一") {
		t.Fatalf("the panel should replace sources and lines below the unchanged episode strip: first %+v, heading %+v", first, heading)
	}
	if err := tt.Click("全部 ›"); err != nil {
		t.Fatal(err)
	}
	last, lastOK := tt.Find("10")
	heading, headingOK = tt.Find("弹幕匹配")
	if !lastOK || !headingOK || last.Y+last.H >= heading.Y {
		t.Fatalf("the panel should follow the last expanded row of episodes: last %+v, heading %+v", last, heading)
	}
	if err := tt.Click("收起 ›"); err != nil {
		t.Fatal(err)
	}
	if tt.Focused("片名") || tt.Focused("集数") {
		t.Fatal("opening the sheet should leave the search fields unfocused")
	}
	prevY := float32(48)
	for _, label := range []string{
		"关闭弹幕", "自动匹配中…", "片名", "B站", "稀疏", "大", "不透明度", "0.0s", "防挡字幕",
	} {
		r, ok := tt.Find(label)
		if !ok || r.Y < prevY || r.Y+r.H > 880-34 || r.X < 16 || r.X+r.W > 320-16 {
			t.Fatalf("%q should be inside the sheet in prototype order, after %.1f: %+v", label, prevY, r)
		}
		prevY = r.Y
	}
	if err := tt.Click("密集"); err != nil {
		t.Fatal(err)
	}
	if s.player.dmPrefs.Density != "high" || s.player.panel != panelDanmaku {
		t.Fatal("choosing a density should apply it and leave the sheet open")
	}
	if err := tt.Click("片名"); err != nil || !tt.Focused("片名") {
		t.Fatalf("tapping the title field should focus it: %v", err)
	}
	tt.SetInsets(48, 0, 480, 0)
	tt.Advance(320 * time.Millisecond)
	if r, ok := tt.Find("搜索"); !ok || r.Y+r.H > 400 {
		t.Fatalf("manual search should stay above the keyboard: %+v", r)
	}
	tt.SetInsets(48, 0, 34, 0)
	if err := tt.Click("关闭弹幕"); err != nil || s.player.panel != panelNone {
		t.Fatalf("close button did not dismiss the sheet: %v", err)
	}
	if !tt.HasText("可选源") || !tt.HasText("线路一") || tt.HasText("弹幕匹配") {
		t.Fatal("dismissing the panel should restore the sources and lines")
	}
	open()
	tt.ClickAt(160, 60)
	if s.player.panel != panelDanmaku {
		t.Fatal("the settings sit on the page, so a tap on the picture should leave them open")
	}
	if err := tt.Click("关闭弹幕"); err != nil || s.player.panel != panelNone {
		t.Fatal(err)
	}
	open()
	tt.Key(0, ui.KeyBack)
	if s.player.panel != panelNone {
		t.Fatal("system back did not dismiss the sheet")
	}
}

func TestLandscapeDanmakuPanelClearsChrome(t *testing.T) {
	s := fakeShell()
	s.svc = app.NewService(nil)
	matched := danmaku.Episode{ID: "1", Anime: "示例影片 (2026) 【动漫】 from bilibili1", Name: "【B站】 第1集"}
	s.player = &playerState{
		title: "示例影片", fullscreen: true, rate: 1,
		detail:       catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "第1集"}}}}},
		dmSource:     matched,
		dmRaw:        []danmaku.Comment{{Text: "示例弹幕"}},
		dmCandidates: []danmaku.Episode{matched},
	}
	s.player.vp.Width, s.player.vp.Height = 1920, 1080
	tt := ui.NewTester(s.view, 844, 390)
	tt.SetInsets(0, 24, 12, 36)
	badge, ok := tt.Find("1080P")
	if !ok || badge.X < 700 {
		t.Fatalf("quality badge should sit on the picture's right, got %+v", badge)
	}
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("1080P") {
		t.Fatal("the quality badge should hide while the match drawer covers that corner")
	}
	closeBtn, closeOK := tt.Find("关闭面板")
	backBtn, backOK := tt.Find("退出全屏")
	speed, speedOK := tt.Find("倍速")
	use, useOK := tt.Find("使用 B站 示例影片 (2026) 第1集")
	drawerTitle, titleOK := tt.Find("弹幕匹配")
	searchButton, searchOK := tt.Find("搜索")
	if !closeOK || !speedOK || !useOK || !titleOK || !searchOK || closeBtn.Y != 12 || closeBtn.W != 34 ||
		closeBtn.X+closeBtn.W != 844-24-8 || searchButton.X+searchButton.W != closeBtn.X+closeBtn.W ||
		drawerTitle.X != landscapePictureWidth(844, 36, 24)+8 {
		t.Fatalf("landscape match drawer should use the right pane's safe area: close %+v, use %+v", closeBtn, use)
	}
	if !backOK || backBtn.Y != closeBtn.Y || backBtn.H != closeBtn.H {
		t.Fatalf("the fullscreen back button and drawer close button should line up: back %+v, close %+v", backBtn, closeBtn)
	}
	if use.Y+use.H > speed.Y {
		t.Fatalf("match drawer runs into the bottom bar: use %+v speed %+v close %+v", use, speed, closeBtn)
	}
	for _, label := range []string{"当前弹幕", "弹幕 1", "片名", "集数", "弹幕设置", "稀疏", "大", "防挡字幕"} {
		if !tt.HasText(label) {
			t.Errorf("landscape match drawer is missing %q", label)
		}
	}
	searchWithCard, _ := tt.Find("搜索")
	logo, logoOK := tt.Find("B站")
	currentTitle, currentTitleOK := tt.Find("示例影片 (2026) 第1集")
	currentCount, currentCountOK := tt.Find("1 条")
	if !logoOK || !currentTitleOK || !currentCountOK || logo.W != 24 || logo.X+logo.W > currentTitle.X ||
		currentCount.Y+currentCount.H > currentTitle.Y || currentTitle.Y+currentTitle.H > searchWithCard.Y {
		t.Fatalf("the top card should show the matched platform, title and count: %+v %+v %+v", logo, currentTitle, currentCount)
	}
	s.player.dmRaw = nil
	s.player.dmSource = danmaku.Episode{}
	s.player.dmStatus = danmakuStatusText(app.DanmakuCandidates, 0, nil)
	tt.Frame()
	if search, ok := tt.Find("搜索"); !ok || search.Y >= searchWithCard.Y || tt.HasText(s.player.dmStatus) || !tt.HasText("B站") {
		t.Fatal("when manual selection is needed, the search and candidates should appear without a status card")
	}
	if err := tt.Click("更多"); err != nil || s.player.panel != panelNone {
		t.Fatalf("More should close the open drawer: %v", err)
	}
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	// Tap the picture to the left of the rewind button.
	tt.ClickAt(100, 160)
	if s.player.panel != panelNone {
		t.Fatal("a tap outside should close the landscape drawer")
	}
	for i := range 10 {
		s.player.dmCandidates = append(s.player.dmCandidates, danmaku.Episode{
			Anime: "示例影片", Name: fmt.Sprintf("【优酷】 第%d集", i+2),
		})
	}
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	tt.Scroll(730, 210, 0, 2000)
	if protect, ok := tt.Find("防挡字幕"); !ok || protect.Y < 12 || protect.Y+protect.H > 390-12-60 || protect.H <= 0 {
		t.Fatalf("the subtitle protection row should scroll into the drawer above the transport bar: %+v", protect)
	}
	if !tt.HasText("倍速") || s.player.panel != panelMore {
		t.Fatal("scrolling the drawer should leave playback controls visible")
	}
	if closeAfterScroll, ok := tt.Find("关闭面板"); !ok || closeAfterScroll != closeBtn {
		t.Fatalf("the drawer header should stay aligned when its content scrolls: before %+v, after %+v", closeBtn, closeAfterScroll)
	}
	if err := tt.Click("密集"); err != nil || s.player.dmPrefs.Density != "high" || s.player.panel != panelMore {
		t.Fatalf("selecting a density should apply it while keeping the landscape drawer open: %v", err)
	}
}

func TestDanmakuResultsKeepMarksAndActionsFixedWhileTitleScrolls(t *testing.T) {
	s := fakeShell()
	// The CI runner and mobile devices have different fallback fonts for CJK.
	const longTitle = "The Long Journey Across the Valley and Back Again, Episode One"
	s.player = &playerState{
		panel:    panelDanmaku,
		dmStatus: danmakuStatusText(app.DanmakuCandidates, 0, nil),
		dmCounts: map[string]int{"1": 19042, "2": 0, "3": danmakuCountUnavailable, "4": danmaku.MaxComments},
		dmCandidates: []danmaku.Episode{
			{ID: "1", Name: "【芒果】 " + longTitle},
			{ID: "2", Name: "【优酷】 示例片名"},
			{ID: "3", Name: "【腾讯】 示例片名"},
			{ID: "4", Name: "【爱奇艺】 示例片名"},
			{ID: "5", Name: "【B站】 示例片名"},
		},
	}
	tt := ui.NewTester(s.view, 320, 844)
	tt.SetInsets(44, 0, 34, 0)
	for _, platform := range []string{"芒果TV", "优酷", "腾讯视频", "爱奇艺", "B站"} {
		if _, ok := tt.AccessByRole(ui.RoleImage, platform); !ok {
			t.Errorf("missing official image labelled %q", platform)
		}
	}
	mark, _ := tt.Find("芒果TV")
	title, titleOK := tt.Find(longTitle)
	count, countOK := tt.Find("弹幕 19042")
	actionLabel := "使用 芒果TV " + longTitle
	action, actionOK := tt.Find(actionLabel)
	if !titleOK || !countOK || !actionOK || mark.W != 24 || title.X < mark.X+mark.W ||
		title.X+title.W > action.X || count.X != title.X || count.Y < title.Y+title.H || action.X+action.W > 304 {
		t.Fatalf("the narrow result should fit its mark, title, count and action: %+v %+v %+v %+v", mark, title, count, action)
	}
	for _, label := range []string{"弹幕 0", "数量暂不可用", "弹幕 50000+", "正在统计…"} {
		if !tt.HasText(label) {
			t.Errorf("missing candidate count state %q before any result is selected", label)
		}
	}
	before := tt.Image()
	tt.Advance(1500 * time.Millisecond)
	after := tt.Image()
	changed := false
	for y := int(title.Y); y < int(title.Y+title.H); y++ {
		for x := int(title.X); x < int(title.X+title.W); x++ {
			changed = changed || before.RGBAAt(x, y) != after.RGBAAt(x, y)
		}
	}
	if next, _ := tt.Find(actionLabel); !changed || next != action {
		t.Fatal("the long title should visibly scroll while the use button stays in place")
	}
}

func TestDanmakuTitleWrapsWithReducedMotion(t *testing.T) {
	const title = "这是一部片名特别长的示例电视剧"
	tt := ui.NewTesterWith(func(c *ui.Context) { danmakuScrollingTitle(c, title) }, 96, 160,
		ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	if bounds, ok := tt.Find(title); !ok || bounds.H <= 18 {
		t.Fatalf("reduced motion should show the title on multiple lines: %+v", bounds)
	}
}

func TestLandscapeDrawersSplitPictureAndRestoreFullscreen(t *testing.T) {
	s := fakeShell()
	s.player = &playerState{fullscreen: true, title: "示例影片"}
	width := landscapePictureWidth(844, 36, 24)
	if width != 36+0.65*(844-36-24) {
		t.Fatalf("the video should get 65%% of the usable width: %v", width)
	}
	if compact := landscapePictureWidth(568, 20, 30); 568-30-compact < 224 {
		t.Fatalf("the controls need a minimum width on compact screens: %v", compact)
	}
	for _, panel := range []int{panelEpisodes, panelMore} {
		s.player.panel = panel
		tt := ui.NewTester(s.view, 844, 390)
		tt.SetInsets(0, 24, 12, 36)
		img := tt.Image()
		black := color.RGBA{A: 255}
		if video := img.RGBAAt(int(width)-4, 215); video != black {
			t.Fatalf("panel %d should leave the picture area clear: %v", panel, video)
		}
		if sidebar := img.RGBAAt(int(width)+4, 215); sidebar != black {
			t.Fatalf("panel %d body should be a black veil over the stage: %v", panel, sidebar)
		}
		if header := img.RGBAAt(int(width)+4, 20); header != black {
			t.Fatalf("panel %d should share the black title band: %v", panel, header)
		}
		if below := img.RGBAAt(int(width)+4, 330); below != black {
			t.Fatalf("panel %d should stop above the transport bar: %v", panel, below)
		}
		if err := tt.Click("关闭面板"); err != nil {
			t.Fatal(err)
		}
		if video := tt.Image().RGBAAt(int(width)+4, 215); s.player.panel != panelNone || video != (color.RGBA{A: 255}) {
			t.Fatalf("closing panel %d should restore the fullscreen picture: %v", panel, video)
		}
	}
	s.player.panel = panelMore
	tt := ui.NewTester(s.view, 568, 320)
	tt.SetInsets(0, 30, 160, 20)
	if search, ok := tt.Find("搜索"); !ok || search.Y+search.H > 160 || tt.HasText("倍速") {
		t.Fatalf("manual search should stay above the landscape keyboard and clear of the transport row: %+v", search)
	}
}

func TestPlayerKeepsEpisodeAndProgressAcrossFullscreen(t *testing.T) {
	s := fakeShell()
	p := &playerState{title: "示例影片", epIdx: 1, seekPos: 90}
	p.vp.Position = 90 * time.Second
	p.vp.Duration = 5 * time.Minute
	s.player = p
	tt := ui.NewTester(s.view, 390, 700)
	for _, step := range []struct {
		label      string
		fullscreen bool
	}{
		{"全屏", true},
		{"退出全屏", false},
	} {
		if err := tt.Click(step.label); err != nil {
			t.Fatal(err)
		}
		if s.player != p || p.fullscreen != step.fullscreen || p.epIdx != 1 || p.seekPos != 90 || p.vp.Position != 90*time.Second {
			t.Fatalf("%s changed the playback session, episode or progress", step.label)
		}
	}
}

func TestPortraitPlayerEpisodeStripScrolls(t *testing.T) {
	s := fakeShell()
	episodes := make([]catalog.Episode, 12)
	for i := range episodes {
		episodes[i].Name = fmt.Sprintf("第%d集", i+1)
	}
	s.player = &playerState{
		title:  "示例影片",
		detail: catalog.Detail{Sources: []catalog.Source{{Name: "线路一", Episodes: episodes}}},
	}
	tt := ui.NewTester(s.view, 320, 700)
	tt.SetInsets(48, 0, 34, 0)
	if back, ok := tt.Find("返回"); !ok || back.Y < 48 {
		t.Fatalf("the back button should stay inside the safe area: %+v", back)
	}
	if !tt.HasText(s.player.title) || tt.HasText(s.player.displayTitle()) {
		t.Fatal("the portrait title should appear below the picture, without a duplicate episode title in the controls")
	}
	first, ok := tt.Find("5")
	if !ok {
		t.Fatal("missing initial episode in the strip")
	}
	y := first.Y + first.H/2
	tt.FingerDown(300, y)
	tt.FingerMove(180, y)
	tt.FingerMove(60, y)
	tt.FingerMove(20, y)
	tt.FingerUp(20, y)
	later, ok := tt.Find("7")
	if !ok || later.X >= 320 || s.player.epIdx != 0 {
		t.Fatalf("swiping the episode strip should reveal later episodes without starting one: %+v", later)
	}
}

func TestLivePageFiltersFlatListAndShowsFavoriteShortcuts(t *testing.T) {
	s := fakeShell()
	s.tab = tabLive
	s.live.groups = []liveGroupVM{
		{Name: "央视", Channels: []liveChannelRow{{Name: "CCTV 1", Group: "央视"}, {Name: "CCTV 6", Group: "央视", Favorite: true}}},
		{Name: "卫视", Channels: []liveChannelRow{{Name: "湖南卫视", Group: "卫视"}}},
	}
	tt := ui.NewTester(s.view, 390, 844)
	for _, label := range []string{"全部 3", "★ 收藏 1", "央视 2", "卫视 1", "我的收藏", "播放收藏 CCTV 6", "CCTV 1", "湖南卫视"} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("missing %q", label)
		}
	}
	logo, ok := tt.Find("台标 CCTV 1")
	if !ok || logo.W != liveLogoW || logo.H != liveLogoH || logo.W <= logo.H*2 {
		t.Fatalf("channel marks should stay wide and uncropped: %+v", logo)
	}
	for _, heading := range []string{"央视", "卫视"} {
		if _, ok := tt.Find(heading); ok {
			t.Fatalf("the flat list should not have a heading for %s", heading)
		}
	}
	if err := tt.Click("卫视 1"); err != nil || tt.HasText("CCTV 1") || !tt.HasText("湖南卫视") {
		t.Fatalf("the category should filter the flat list: %v", err)
	}
	if err := tt.Click("★ 收藏 1"); err != nil || tt.HasText("湖南卫视") || !tt.HasText("CCTV 6") {
		t.Fatalf("the favorites filter should show the saved channel: %v", err)
	}
	if err := tt.Click("全部 3"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("搜索频道"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cctv-1")
	if !tt.HasText("CCTV 1") || tt.HasText("CCTV 6") || tt.HasText("湖南卫视") {
		t.Fatal("search should match a channel despite spacing and hyphens")
	}
}

func TestLiveSourceDeleteViaSettings(t *testing.T) {
	a, err := app.Bootstrap(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	added, err := a.Store.AddStandaloneLiveSource("测试频道表", "https://example.com/live.m3u")
	if err != nil || !added {
		t.Fatalf("save playlist: %v", err)
	}
	sources, err := a.Service.LiveSources()
	if err != nil || len(sources) != 1 || !sources[0].Enabled {
		t.Fatalf("new source should be enabled by default: %+v, %v", sources, err)
	}
	s := fakeShell()
	s.svc = a.Service
	s.tab = tabSettings
	s.settings.sheet = setSheetLiveSources
	s.settings.liveSources = sources
	tt := ui.NewTester(s.view, 390, 844)
	for _, label := range []string{"删除", "取消", "删除"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if !tt.HasText("确认删除") || s.settings.confirmLiveDelete != sources[0].ID {
		t.Fatal("delete must expose confirmation for the selected source")
	}
	synctest.Test(t, func(t *testing.T) {
		s.deleteLiveSource(sources[0].ID)
		synctest.Wait()
	})
	tt.Frame()
	if tt.HasText("测试频道表") || !tt.HasText("已删除直播源") {
		t.Fatal("deleting should immediately update the management sheet")
	}
	if sources, err = a.Service.LiveSources(); err != nil || len(sources) != 0 {
		t.Fatalf("deleted source is still persisted: %+v, %v", sources, err)
	}
}

func TestLiveImportFailureIsVisibleInsideSheet(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start func(*shell)
		view  func(*shell, *ui.Context)
	}{
		{"直播", (*shell).startLiveImport, (*shell).importLiveSheet},
		{"设置", (*shell).startSettingsLiveImport, (*shell).importLiveSheetSettings},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeShell()
			s.svc = app.NewService(nil)
			s.live.importURL = "https://example.com/live.m3u"
			s.settings.importLiveURL = s.live.importURL
			synctest.Test(t, func(t *testing.T) {
				tc.start(s)
				synctest.Wait()
			})
			tt := ui.NewTester(func(c *ui.Context) { tc.view(s, c) }, 390, 750)
			if !tt.HasText(importErrorText(app.ErrNoStore)) {
				t.Fatal("the open import sheet should show the error")
			}
		})
	}
}

func TestLivePlayerControlsInPortraitAndFullscreen(t *testing.T) {
	s := fakeShell()
	s.player = &playerState{title: "示例频道", liveName: "示例频道", live: true}
	for _, mode := range []struct {
		fullscreen bool
		width      int
		height     int
	}{
		{false, 320, 700},
		{true, 568, 320},
	} {
		s.player.fullscreen = mode.fullscreen
		tt := ui.NewTester(s.view, mode.width, mode.height)
		if !tt.HasText("示例频道") || !tt.HasText("播放") {
			t.Fatal("live player should show the channel and transport control")
		}
		for _, label := range []string{"上一集", "下一集", "播放进度", "弹幕设置"} {
			if tt.HasText(label) {
				t.Errorf("live player unexpectedly shows %q", label)
			}
		}
	}
}

func TestPosterGridFitsPhoneAndTablet(t *testing.T) {
	for _, page := range []struct {
		name string
		tab  int
	}{{"home", tabHome}, {"library", tabLibrary}} {
		t.Run(page.name, func(t *testing.T) {
			s := fakeShell()
			s.tab = page.tab
			s.home.cw, s.home.hot = nil, nil
			s.library.favs, s.library.charts[0] = nil, nil
			titles := make([]string, 11)
			for i := range titles {
				titles[i] = fmt.Sprintf("影片 %d", i+1)
				card := hotCard{Title: titles[i], Meta: "8.0"}
				s.home.hot = append(s.home.hot, card)
				s.library.charts[0] = append(s.library.charts[0], card)
			}
			tt := ui.NewTester(s.view, 320, 700)
			for _, size := range []struct {
				width, height, columns int
				sideInset              float32
			}{
				{320, 700, 4, 0},
				{390, 844, 4, 0},
				{768, 1024, 6, 0},
				{1024, 1366, 8, 0},
				{1366, 1024, 10, 0},
				{768, 1024, 5, 36},
				{500, 1024, 4, 0},
			} {
				tt.SetSize(size.width, size.height)
				tt.SetInsets(0, size.sideInset, 0, size.sideInset)
				first, ok := tt.Find(titles[0])
				lastInRow, lastOK := tt.Find(titles[size.columns-1])
				next, nextOK := tt.Find(titles[size.columns])
				if !ok || !lastOK || !nextOK || first.Y != lastInRow.Y || next.Y <= first.Y {
					t.Fatalf("width %d, inset %.0f: expected %d posters in the first row: first %+v, last %+v, next %+v", size.width, size.sideInset, size.columns, first, lastInRow, next)
				}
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
	// Scan the bar's interior for the reddest pixel: the exact row a
	// poster image covers depends on grid metrics, but some part of
	// the bar must show the red poster through the glass. Poster red
	// (240,0,0) through the glass keeps a near-zero green channel;
	// the selected tab icon is accent (255,90,64) and must not count.
	redThroughBar := func() int {
		img := tt.Image()
		best := 0
		for yy := int(tab.Y) + 4; yy < int(tab.Y+tab.H)-4; yy++ {
			for xx := 24; xx < 366; xx += 4 {
				if px := img.RGBAAt(xx, yy); px.G < 40 && int(px.R) > best {
					best = int(px.R)
				}
			}
		}
		return best
	}
	// Scroll until a poster image actually sits behind the bar;
	// how far that takes depends on grid metrics.
	withPoster := redThroughBar()
	for i := 0; i < 40 && withPoster < 90; i++ {
		tt.Scroll(190, 500, 0, 24)
		withPoster = redThroughBar()
	}

	tt.Scroll(190, 500, 0, 2000)
	last, ok := tt.Find("最后一条简介")
	if !ok || last.Y+last.H > tab.Y-8 {
		t.Fatalf("last poster must scroll fully above the tab bar: %+v, tab %+v", last, tab)
	}
	withoutPoster := redThroughBar()
	if withPoster-withoutPoster < 25 {
		t.Fatalf("red poster should show through the tab bar: with poster R=%d, at scroll end R=%d", withPoster, withoutPoster)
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
		{390, 844, true, true},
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
			// Text metrics differ across platforms (CI Linux vs
			// macOS), which shifts the content-driven footer by a
			// line or so; keep the intent — above the nav, not
			// overlapping it, not floating far away.
			if gap := tab.Y - (privacy.Y + privacy.H); gap < 4 || gap > 48 {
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
	if !ok || first.X < 16 || first.X > 48 {
		t.Fatalf("first chart chip should start near the left margin: %+v", first)
	}
	var prev ui.Rect
	for i, label := range []string{"电影", "电视", "综艺", "动画", "纪录片"} {
		r, ok := tt.Find(label)
		if !ok || r.Y != first.Y || (i > 0 && r.X <= prev.X) {
			t.Fatalf("chart chip %q should stay on the first row, left to right: %+v, first %+v", label, r, first)
		}
		if i == len(titles)-1 && r.X+r.W < 260 {
			t.Fatalf("last chart chip should reach toward the right margin: %+v", r)
		}
		prev = r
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
