package main

import (
	"errors"
	"testing"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/iptv"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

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
	if cards[0].Meta != "更新至第5集" || cards[1].Meta != "7.5 分" || cards[2].Meta != "" {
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
	if len(chartKinds) != 3 || len(chartLabels) != 3 {
		t.Fatalf("kinds=%v labels=%v", chartKinds, chartLabels)
	}
	if chartKinds[0] != douban.Movie || chartKinds[1] != douban.TV || chartKinds[2] != douban.Show {
		t.Errorf("kinds = %v", chartKinds)
	}
	if chartLabels[0] != "电影" || chartLabels[1] != "电视" || chartLabels[2] != "综艺" {
		t.Errorf("labels = %v", chartLabels)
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
	if rows[0].StatusText != "已登录" || rows[0].ActionText != "退出" || !rows[0].LoggedIn {
		t.Errorf("row0 = %+v", rows[0])
	}
	if rows[1].StatusText != "未登录" || rows[1].ActionText != "登录" || rows[1].LoggedIn {
		t.Errorf("row1 = %+v", rows[1])
	}
}

func TestQualityAndDensityIndex(t *testing.T) {
	if qualityIndex("") != 0 || qualityIndex("auto") != 0 || qualityIndex("1080P") != 3 || qualityIndex("original") != 4 || qualityIndex("720p") != 0 {
		t.Error("quality index mapping wrong")
	}
	if len(qualityLabels) != len(qualityValues) {
		t.Error("quality labels/values length mismatch")
	}
	if danmakuDensityIndex("") != 0 || danmakuDensityIndex("low") != 1 || danmakuDensityIndex("high") != 2 || danmakuDensityIndex("x") != 0 {
		t.Error("density index mapping wrong")
	}
}
