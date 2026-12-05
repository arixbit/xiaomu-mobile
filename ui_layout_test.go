package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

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
}
