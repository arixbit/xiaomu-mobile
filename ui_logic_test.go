package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/iptv"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestCancelledDownloadCannotFinishItsRetry(t *testing.T) {
	s := &shell{}
	old, cancel := context.WithCancel(t.Context())
	s.settings.updateCtx, s.settings.updateCancel = old, cancel
	s.settings.sheet = setSheetUpdate
	s.goBack()
	if old.Err() != context.Canceled || s.settings.sheet != setSheetNone {
		t.Fatal("back did not cancel the download and dismiss its sheet")
	}
	retry := t.Context()
	s.settings.updateCtx = retry
	s.settings.sheet = setSheetUpdate
	s.settings.updateProgress = 42
	s.finishUpdate(old, nil, "旧下载完成")
	if s.settings.updateCtx != retry || s.settings.sheet != setSheetUpdate || s.settings.updateProgress != 42 || s.settings.notice != "" {
		t.Fatal("stale download changed the active update")
	}
}

func TestProgressFraction(t *testing.T) {
	cases := []struct {
		pos, dur, want float64
	}{
		{0, 0, 0}, {10, 0, 0}, {0, 100, 0}, {50, 100, 0.5},
		{100, 100, 1}, {120, 100, 1}, {-5, 100, 0},
	}
	for _, tc := range cases {
		if got := progressFraction(tc.pos, tc.dur); got != tc.want {
			t.Errorf("progressFraction(%v,%v) = %v, want %v", tc.pos, tc.dur, got, tc.want)
		}
	}
}

func TestPlaybackKeepsScreenAwakeOnlyWhilePlaying(t *testing.T) {
	p := &playerState{}
	var held, acquired bool
	keepAwake := func(_ string, display bool) func() {
		if held || !display {
			t.Fatal("playback should acquire one display assertion at a time")
		}
		held, acquired = true, true
		return func() {
			if !held {
				t.Fatal("playback released an inactive display assertion")
			}
			held = false
		}
	}
	for _, st := range []videoplayer.State{
		{},
		{Playing: true},
		{Playing: true, Position: time.Second},
		{Ready: true},
		{Playing: true},
		{Playing: true, Ended: true},
		{Playing: true},
		{Playing: true, Error: "test error"},
		{Playing: true},
	} {
		p.updateScreenAwake(st.Playing && !st.Ended && st.Error == "", keepAwake)
		if held != (st.Playing && !st.Ended && st.Error == "") {
			t.Fatalf("display assertion does not match playback state %+v", st)
		}
	}
	(&shell{}).teardownEngine(p)
	if held || p.releaseAwake != nil || !acquired {
		t.Fatal("closing the player should release its display assertion")
	}
}

func TestPlaybackStaysPausedWhenAppReturns(t *testing.T) {
	p := &playerState{
		bufferAfter:  time.Now(),
		pictureInput: pictureGesture{mode: pictureBrightness},
		levelsReady:  true,
		vp:           videoplayer.State{Ready: true, Playing: true, Position: 19 * time.Second, Duration: time.Minute},
	}
	released := false
	p.releaseAwake = func() { released = true }
	s := &shell{player: p}
	s.setPlaybackInactive(true)
	if !s.playbackInactive || !p.backgroundPaused || p.playRequested() || !released || p.levelsReady {
		t.Fatal("leaving the app should suspend playback and release the display assertion")
	}
	if p.pictureInput != (pictureGesture{}) || p.startPos != 19 {
		t.Fatal("leaving the app should cancel the gesture and preserve the playback position")
	}
	s.playbackActivated(false)
	if !s.playbackInactive {
		t.Fatal("an activation without a visible window should leave playback inactive")
	}
	s.playbackActivated(true)
	if s.playbackInactive || !p.backgroundPaused || p.playRequested() || p.releaseAwake != nil {
		t.Fatal("returning to the app should leave playback paused")
	}
	p.vp.Position = 0 // a late report from the interrupted player
	if p.canRecordPosition() || p.startPos != 19 || !s.controlsVisible(p) {
		t.Fatal("returning should expose Play and keep the pre-lock position despite a stale player report")
	}
	p.seekPlayback(&picturePlaybackLog{}, 27*time.Second)
	if p.startPos != 27 {
		t.Fatal("a new seek after unlocking should replace the pre-lock position")
	}
}

func TestEpisodeLine(t *testing.T) {
	cases := map[string]string{
		"":        "",
		"  ":      "",
		"3":       "看到第3集",
		"03":      "看到第3集",
		"第3集":     "看到第3集",
		"EP3":     "看到EP3",
		"  第12集 ": "看到第12集",
	}
	for in, want := range cases {
		if got := episodeLine(in); got != want {
			t.Errorf("episodeLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCwCardsAndEmptySection(t *testing.T) {
	if showContinueSection(cwCards(nil)) {
		t.Error("empty history must hide the section")
	}
	cards := cwCards([]store.History{
		{Name: "甲剧", Episode: "3", Pic: "https://example.com/a.jpg", Position: 30, Duration: 60},
		{Name: "乙片", Position: 0, Duration: 0},
	})
	if !showContinueSection(cards) || len(cards) != 2 {
		t.Fatalf("cards = %+v", cards)
	}
	if cards[0].Episode != "看到第3集" || cards[0].Progress != 0.5 {
		t.Errorf("card0 = %+v", cards[0])
	}
	if cards[1].Episode != "" || cards[1].Progress != 0 {
		t.Errorf("card1 = %+v", cards[1])
	}
}

func TestHotCardsMeta(t *testing.T) {
	cards := hotCards([]douban.Subject{
		{Title: "剧", Episodes: "更新至第5集", Rating: "8.1"},
		{Title: "片", Rating: "7.5"},
		{Title: "无"},
	})
	if cards[0].Meta != "更新至第5集" || cards[1].Meta != "" || cards[2].Meta != "" {
		t.Errorf("metas = %q %q %q", cards[0].Meta, cards[1].Meta, cards[2].Meta)
	}
}

func TestFailureText(t *testing.T) {
	for _, class := range []library.Class{
		library.ClassTimeout, library.ClassNetwork, library.ClassParse,
		library.ClassUnsupported, library.ClassAuth, library.ClassPlatform,
		library.ClassNone,
	} {
		if got := failureText(&library.Failure{Class: class, Err: errors.New("boom")}); got == "" {
			t.Errorf("class %q: empty text", class)
		}
	}
	if got := failureText(nil); got != "" {
		t.Errorf("nil failure = %q", got)
	}
}

func TestSearchEmptyText(t *testing.T) {
	if got := searchEmptyText(nil); got != "" {
		t.Errorf("nil err = %q", got)
	}
	if got := searchEmptyText(store.ErrNotFound); got == "" {
		t.Error("ErrNotFound must give the import-guide line")
	}
	if got := searchEmptyText(errors.New("x")); got == "" {
		t.Error("generic err must give a line")
	}
}

func TestFavCards(t *testing.T) {
	cards := favCards([]app.FavoriteView{
		{Favorite: store.Favorite{Name: "甲剧", Pic: "https://example.com/a.jpg"}, HasNew: true, Progress: "看到第3集／更新到第5集"},
		{Favorite: store.Favorite{Name: "乙剧"}, HasNew: false, Progress: "未开始"},
	})
	if len(cards) != 2 || cards[0].Badge != "有新集" || cards[1].Badge != "" {
		t.Fatalf("cards = %+v", cards)
	}
	if cards[0].Title != "甲剧" || cards[0].Progress != "看到第3集／更新到第5集" {
		t.Errorf("card0 = %+v", cards[0])
	}
	if got := favCards(nil); len(got) != 0 {
		t.Errorf("nil favorites = %+v", got)
	}
}

func TestChartKindsOrder(t *testing.T) {
	kinds := [...]douban.Kind{douban.Movie, douban.TV, douban.Show, douban.Animation, douban.Documentary}
	labels := [...]string{"电影", "电视", "综艺", "动画", "纪录片"}
	if len(chartTabs) != len(kinds) {
		t.Fatalf("tabs = %v", chartTabs)
	}
	for i, tab := range chartTabs {
		if tab.kind != kinds[i] || tab.label != labels[i] {
			t.Errorf("tab %d = %v, want %q / %q", i, tab, labels[i], kinds[i])
		}
	}
}

func TestLiveGroupsOf(t *testing.T) {
	groups := liveGroupsOf(app.LiveResult{Groups: []app.LiveGroup{
		{Name: "央视", Channels: []app.LiveChannel{
			{SourceID: 1, SourceName: "示例源", Channel: iptv.Channel{Name: "CCTV-1", Logo: "https://example.com/l.png"}, Favorite: true},
			{SourceID: 1, SourceName: "示例源", Channel: iptv.Channel{Name: "CCTV-5"}},
		}},
		{Name: "卫视", Channels: []app.LiveChannel{
			{SourceID: 2, SourceName: "另一源", Channel: iptv.Channel{Name: "湖南卫视"}},
		}},
	}})
	if len(groups) != 2 || liveChannelCount(groups) != 3 {
		t.Fatalf("groups = %+v", groups)
	}
	row := groups[0].Channels[0]
	if row.Name != "CCTV-1" || !row.Favorite || row.SourceID != 1 || row.Group != "央视" || row.SourceName != "示例源" {
		t.Errorf("row = %+v", row)
	}
	if got := liveGroupsOf(app.LiveResult{}); len(got) != 0 || liveChannelCount(got) != 0 {
		t.Errorf("empty result = %+v", got)
	}
}

func TestLiveFailureText(t *testing.T) {
	if got := liveFailureText("示例源"); got != "「示例源」没拉到，检查网络后重试" {
		t.Errorf("got %q", got)
	}
	if got := liveFailureText(""); got != "「直播源」没拉到，检查网络后重试" {
		t.Errorf("got %q", got)
	}
}

func TestConfigRowsOf(t *testing.T) {
	rows := configRowsOf([]store.Config{
		{ID: 1, Name: "主配置", IsCurrent: true},
		{ID: 2, Name: "  ", LastError: "拉取失败"},
	})
	if rows[0].Name != "主配置" || !rows[0].IsCurrent || rows[0].LastError != "" {
		t.Errorf("row0 = %+v", rows[0])
	}
	if rows[1].Name != "未命名配置" || rows[1].LastError != "拉取失败" {
		t.Errorf("row1 = %+v", rows[1])
	}
}

func TestImportErrorText(t *testing.T) {
	if got := importErrorText(nil); got != "" {
		t.Errorf("nil = %q", got)
	}
	const known = "这个地址里没有影视站点，也没有直播频道"
	if got := importErrorText(errors.New(known)); got != known {
		t.Errorf("known wording must pass through, got %q", got)
	}
	if got := importErrorText(errors.New("dial timeout")); got != "导入没成功：dial timeout" {
		t.Errorf("generic = %q", got)
	}
}

func TestPanRowsOf(t *testing.T) {
	rows := panRowsOf([]app.PanProviderState{
		{Label: "夸克网盘", LoggedIn: true},
		{Label: "百度网盘", LoggedIn: false},
	})
	if rows[0].StatusText != "已添加授权" || rows[0].ActionText != "移除授权" || !rows[0].LoggedIn {
		t.Errorf("row0 = %+v", rows[0])
	}
	if rows[1].StatusText != "未添加授权" || rows[1].ActionText != "添加授权" || rows[1].LoggedIn {
		t.Errorf("row1 = %+v", rows[1])
	}
}

func TestPixelQualityTextUsesTheRealFrame(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		want string
	}{
		{0, 0, ""},
		{1920, 1080, "1080P"},
		{1080, 1920, "1080P"},
		{1280, 720, "720P"},
		{1920, 800, "800P"},
		{2560, 1440, "2K"},
		{3840, 2160, "4K"},
		{854, 480, "480P"},
	} {
		if got := pixelQualityText(tc.w, tc.h); got != tc.want {
			t.Errorf("pixelQualityText(%d,%d) = %q, want %q", tc.w, tc.h, got, tc.want)
		}
	}
	p := &playerState{}
	p.vp.Width, p.vp.Height = 1280, 720
	p.opened = &playback.Opened{Stream: 0, Streams: []catalog.Stream{{Quality: "1080p", Label: "高清"}}}
	if p.qualityBadge() != "720P" {
		t.Fatalf("measured frame should beat the source label, got %q", p.qualityBadge())
	}
	p.vp.Width, p.vp.Height = 0, 0
	if p.qualityBadge() != "1080P" {
		t.Fatalf("before a frame, the source quality should show, got %q", p.qualityBadge())
	}
}

func TestQualityIndex(t *testing.T) {
	if qualityIndex("") != 0 || qualityIndex("auto") != 0 || qualityIndex("1080P") != 3 || qualityIndex("original") != 4 || qualityIndex("720p") != 0 {
		t.Error("quality index mapping wrong")
	}
	if len(qualityLabels) != len(qualityValues) {
		t.Error("quality labels/values length mismatch")
	}
}

// --- 详情/播放 ---

func detailFixture() catalog.Detail {
	return catalog.Detail{
		Name: "示例剧", Year: "2024", Type: "电视剧",
		Sources: []catalog.Source{
			{Name: "线路一", Episodes: []catalog.Episode{{Name: "第1集", ID: "a1"}, {Name: "第2集", ID: "a2"}, {Name: "第3集", ID: "a3"}}},
			{Name: "线路二", Episodes: []catalog.Episode{{Name: "01", ID: "b1"}, {Name: "02", ID: "b2"}}},
		},
	}
}

func TestEpisodeIndexByName(t *testing.T) {
	eps := detailFixture().Sources[0].Episodes
	if episodeIndexByName(eps, "第2集") != 1 {
		t.Error("exact match failed")
	}
	if episodeIndexByName(eps, "02") != 1 {
		t.Error("number match failed")
	}
	if episodeIndexByName(eps, "EP3") != 2 {
		t.Error("EP match failed")
	}
	if episodeIndexByName(eps, "第9集") != -1 || episodeIndexByName(eps, "") != -1 {
		t.Error("miss should be -1")
	}
	if episodeNumberOf("第03集") != 3 || episodeNumberOf("EP12") != 12 || episodeNumberOf("正片") != 0 {
		t.Error("episodeNumberOf wrong")
	}
}

func TestEpisodeChipLabel(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"第2集", "2"},
		{"第 03 集", "03"},
		{"第十二集", "十二"},
		{"第2集（加长版）", "第2集（加长版）"},
		{"第一部花絮合集", "第一部花絮合集"},
		{"正片", "正片"},
	} {
		if got := episodeChipLabel(tc.input); got != tc.want {
			t.Errorf("episodeChipLabel(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestResumeSelection(t *testing.T) {
	d := detailFixture()
	li, ei := resumeSelection(d, store.History{Line: "线路二", Episode: "02"}, true)
	if li != 1 || ei != 1 {
		t.Errorf("resume = %d,%d want 1,1", li, ei)
	}
	li, ei = resumeSelection(d, store.History{Line: "没了", Episode: "第3集"}, true)
	if li != 0 || ei != 2 {
		t.Errorf("fallback line = %d,%d want 0,2", li, ei)
	}
	li, ei = resumeSelection(d, store.History{}, false)
	if li != 0 || ei != 0 {
		t.Errorf("fresh = %d,%d want 0,0", li, ei)
	}
}

func TestResumePlaybackSelectionKeepsPositionOnlyForSameEpisode(t *testing.T) {
	detail := catalog.Detail{Sources: []catalog.Source{
		{Name: "原线路", Episodes: []catalog.Episode{{Name: "第1集"}}},
		{Name: "备用线路", Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}},
	}}
	history := store.History{Line: "原线路", Episode: "02", Position: 120}
	if line, episode, position := resumePlaybackSelection(detail, history); line != 1 || episode != 1 || position != 120 {
		t.Fatalf("resume = (%d, %d, %v), want the matching episode on the other line", line, episode, position)
	}
	history.Episode = "第3集"
	if line, episode, position := resumePlaybackSelection(detail, history); line != 0 || episode != 0 || position != 0 {
		t.Fatalf("resume = (%d, %d, %v), want the first episode at the start", line, episode, position)
	}
}

func TestPlayButtonLabel(t *testing.T) {
	if playButtonLabel("第12集", 11, true) != "继续播放 第12集" {
		t.Error("resume label should name the saved episode")
	}
	if playButtonLabel("03", 2, false) != "播放第3集" {
		t.Error("numeric label wrong")
	}
	if playButtonLabel("第3集", 2, false) != "播放第3集" || playButtonLabel("", 0, false) != "播放第1集" || playButtonLabel("正片", 0, false) != "播放第1集" {
		t.Error("plain label wrong")
	}
}

func TestTitleGroupsOf(t *testing.T) {
	groups := []searchGroup{
		{Site: "慢站", Latency: 900 * time.Millisecond, Videos: []searchVideo{{Title: "示例剧", VideoID: "s1"}, {Title: "另一部", VideoID: "s2"}}},
		{Site: "快站", Latency: 120 * time.Millisecond, Videos: []searchVideo{{Title: "示例剧", VideoID: "f1"}}},
		{Site: "坏站", Failure: "连不上这个源，检查网络或换个源"},
	}
	titles := titleGroupsOf(groups)
	if len(titles) != 2 {
		t.Fatalf("titles = %d, want 2", len(titles))
	}
	if titles[0].Title != "示例剧" || len(titles[0].Sources) != 2 {
		t.Fatalf("first group = %+v", titles[0])
	}
	if titles[0].Sources[0].Label != "快站" || !titles[0].Sources[0].Fastest || titles[0].Sources[1].Fastest {
		t.Errorf("fastest marking wrong: %+v", titles[0].Sources)
	}
	if latencyText(120*time.Millisecond) != "120ms" || latencyText(0) != "" {
		t.Error("latencyText wrong")
	}
}

func TestFormatClockAndRate(t *testing.T) {
	if formatClock(0) != "0:00" || formatClock(754*time.Second) != "12:34" || formatClock(3723*time.Second) != "1:02:03" {
		t.Error("formatClock wrong")
	}
	if rateLabel(1) != "1.0×" || rateLabel(1.5) != "1.5×" || rateLabel(0.75) != "0.75×" {
		t.Error("rateLabel wrong")
	}
}

func TestEstimatedMediaPosition(t *testing.T) {
	now := time.Now()
	p := &playerState{rate: 2}
	p.vp.Playing = true
	p.vp.Position = time.Second
	p.anchorPos = time.Second
	p.anchorAt = now
	if got, want := p.estimatedMediaPosition(now.Add(100*time.Millisecond)), time.Second+200*time.Millisecond; got != want {
		t.Fatalf("playing clock = %v, want %v", got, want)
	}
	if got := p.estimatedMediaPosition(now.Add(5 * time.Second)); got != time.Second+danmakuClockLead {
		t.Fatalf("lead cap = %v, want %v", got, time.Second+danmakuClockLead)
	}
	p.vp.Playing = false
	if got := p.estimatedMediaPosition(now.Add(time.Second)); got != time.Second {
		t.Fatalf("paused clock = %v", got)
	}
	p.vp.Playing = true
	p.anchorPos = time.Second
	p.anchorAt = time.Now()
	p.setPlaybackRate(1)
	if p.rate != 1 || p.anchorPos < time.Second || p.anchorPos > time.Second+20*time.Millisecond {
		t.Fatalf("rate change anchor = %v at %v", p.anchorPos, p.rate)
	}
}

func TestDanmakuPrefsAndFilter(t *testing.T) {
	p := danmakuPrefs{Size: 99, Opacity: 2, Speed: 9, Area: 0, Density: "x"}.normalized()
	if p.Size != danmakuDefaultSize || p.Opacity != danmakuDefaultOpacity || p.Speed != 0.5 || p.Area != 0.5 || p.Density != "" {
		t.Errorf("normalized = %+v", p)
	}
	comments := []danmaku.Comment{
		{Time: time.Second, Mode: 1, Color: 0xffffff, Text: "前方高能"},
		{Time: 2 * time.Second, Mode: 1, Color: 0xffffff, Text: "剧透警告"},
		{Time: 3 * time.Second, Mode: 5, Color: 0xffffff, Text: "顶部弹幕"},
	}
	got := filterDanmaku(comments, danmakuPrefs{Blocked: "剧透", HideTop: true})
	if len(got) != 1 || got[0].Text != "前方高能" {
		t.Errorf("filtered = %+v", got)
	}
	if rows, gap := danmakuDensityParams("low"); rows != 4 || gap != 48 {
		t.Error("low density params wrong")
	}
	if rows, gap := danmakuDensityParams("high"); rows != 18 || gap != 8 {
		t.Error("high density params wrong")
	}
	if rows, gap := danmakuDensityParams(""); rows != 12 || gap != 12 {
		t.Error("default density params wrong")
	}
	if clampDanmakuOffset(time.Minute) != 10*time.Second || clampDanmakuOffset(-time.Minute) != -10*time.Second {
		t.Error("offset clamp wrong")
	}
}

func TestDanmakuStatusText(t *testing.T) {
	if danmakuStatusText(app.DanmakuMatched, 42, nil) != "已加载 42 条" {
		t.Error("matched text wrong")
	}
	if danmakuStatusText(app.DanmakuCandidates, 0, nil) == "" || danmakuStatusText(app.DanmakuEmpty, 0, nil) == "" {
		t.Error("candidate/empty text missing")
	}
	if danmakuStatusText(app.DanmakuMatched, 0, errors.New("x")) != "匹配失败，点这里手动搜" {
		t.Error("error text wrong")
	}
}

func TestPlayerErrorText(t *testing.T) {
	f := &library.Failure{Class: library.ClassNetwork, Err: errors.New("boom")}
	if playerErrorText(f) != failureText(f) {
		t.Error("classified error should reuse failure wording")
	}
	if playerErrorText(errors.New("raw")) != "播放失败，检查网络后重试" {
		t.Error("raw error wording wrong")
	}
	if playerErrorText(nil) != "" || detailErrorText(nil) != "" {
		t.Error("nil should be empty")
	}
}

func TestDensityPctMapping(t *testing.T) {
	if densityPctFromValue("low") != 20 || densityPctFromValue("") != 50 || densityPctFromValue("high") != 80 {
		t.Error("pct from value wrong")
	}
	cases := map[float64]string{0: "low", 34: "low", 35: "", 50: "", 65: "", 66: "high", 100: "high"}
	for pct, want := range cases {
		if got := densityValueFromPct(pct); got != want {
			t.Errorf("densityValueFromPct(%v) = %q, want %q", pct, got, want)
		}
	}
	// Round-trip: every stored value survives pct→value.
	for _, v := range []string{"", "low", "high"} {
		if got := densityValueFromPct(densityPctFromValue(v)); got != v {
			t.Errorf("round trip %q -> %q", v, got)
		}
	}
}

func TestSearchStatusText(t *testing.T) {
	if got := searchStatusText(8, 3, 0, false); got != "正在搜 8 个源 · 已返回 3" {
		t.Errorf("streaming = %q", got)
	}
	if got := searchStatusText(0, 3, 0, false); got != "正在搜各源 · 已返回 3" {
		t.Errorf("unknown total = %q", got)
	}
	if got := searchStatusText(8, 8, 1, true); got != "8 个源搜完 · 1 个超时" {
		t.Errorf("done+timeout = %q", got)
	}
	if got := searchStatusText(8, 8, 0, true); got != "8 个源搜完" {
		t.Errorf("done = %q", got)
	}
}

func TestSearchGroupTimeoutFlag(t *testing.T) {
	g := searchGroupOf(library.SiteResult{Failure: &library.Failure{Class: library.ClassTimeout, Err: errors.New("t")}})
	if !g.Timeout || g.Failure == "" {
		t.Errorf("timeout group = %+v", g)
	}
	g = searchGroupOf(library.SiteResult{Failure: &library.Failure{Class: library.ClassNetwork, Err: errors.New("n")}})
	if g.Timeout {
		t.Errorf("network group marked timeout: %+v", g)
	}
}
