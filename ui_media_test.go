package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/mediaserver"
	"github.com/arixbit/xiaomu-mobile/internal/secrets"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestLoginNoticeWhenPlatformSecretsUnavailable(t *testing.T) {
	t.Cleanup(func() { secrets.RegisterPlatform(nil) })
	for _, tc := range []struct {
		name      string
		platform  secrets.Store
		temporary bool
	}{
		{"unavailable", secrets.Unavailable{}, true},
		{"available", secrets.NewMemory(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			secrets.RegisterPlatform(func() secrets.Store { return tc.platform })
			dir := t.TempDir()
			a, err := app.Bootstrap(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { a.Close() })
			s := newShell(a)
			s.media = &mediaState{form: &store.MediaServer{}}
			s.settings.pan = a.Service.PanProviders()
			for name, view := range map[string]func(*ui.Context){
				"media login": func(c *ui.Context) { s.mediaLoginSheet(c, s.media) },
				"drive login": func(c *ui.Context) { s.panLoginSheet(c, func(string) error { return nil }) },
			} {
				tt := ui.NewTester(view, 390, 844)
				if got := tt.HasText("系统安全存储暂时不可用。本次登录仅在应用运行期间有效，重启后需重新登录。"); got != tc.temporary {
					t.Errorf("%s notice visible = %t, want %t", name, got, tc.temporary)
				}
			}
			if err := a.Secrets.Set("test.login", "test-value"); err != nil {
				t.Fatal(err)
			}
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			b, err := app.Bootstrap(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { b.Close() })
			if _, found, err := b.Secrets.Get("test.login"); err != nil || found == tc.temporary {
				t.Errorf("credential after restart: found = %t, error = %v", found, err)
			}
		})
	}
}

func TestEmbyNavigationBackAndPasswordForm(t *testing.T) {
	s := fakeShell()
	s.tab = tabSettings
	m := &mediaState{servers: []store.MediaServer{{ID: 2, Product: "emby", ServerName: "示例服务器", Username: "demo"}}}
	s.media = m
	tt := ui.NewTester(s.view, 320, 700)
	relogin, reloginFound := tt.Find("重新登录")
	remove, removeFound := tt.Find("移除")
	if !reloginFound || !removeFound || relogin.H > 34 || remove.H > 34 || relogin.Y != remove.Y {
		t.Fatalf("expected compact account actions on one line, got %+v and %+v", relogin, remove)
	}
	if err := tt.Click("移除"); err != nil || m.remove != 2 || !tt.HasText("确认移除") {
		t.Fatalf("remove did not ask for confirmation: %v", err)
	}
	if err := tt.Click("重新登录"); err != nil {
		t.Fatal(err)
	}
	if m.form == nil || !tt.HasText("重新登录 Emby") || !tt.HasText("示例服务器 · demo") {
		t.Fatal("missing saved account login form")
	}
	if err := tt.Click("✕"); err != nil {
		t.Fatal(err)
	}
	if m.form != nil || !tt.HasText("管理媒体库") {
		t.Fatal("closing the login sheet did not return to saved accounts")
	}
	if err := tt.Click("＋ 添加账号"); err != nil {
		t.Fatal(err)
	}
	title, found := tt.Find("添加服务器账号")
	login, loginFound := tt.Find("登录")
	if !found || !loginFound || title.Y < 300 || login.Y < 580 || !tt.HasText("影视源") {
		t.Fatalf("expected an add form over the bottom of settings, got title %v and button %v", title, login)
	}
	tt.Key(0, ui.KeyBack)
	if m.form != nil || !tt.HasText("管理媒体库") {
		t.Fatal("Android back did not return to the account sheet")
	}
	if err := tt.Click("✕"); err != nil || s.media != nil || s.tab != tabSettings {
		t.Fatalf("account sheet did not return to settings: %v", err)
	}
}

func TestEmbyRecordsPositionOnlyAfterResumeSeek(t *testing.T) {
	p := &playerState{
		mediaSession: &mediaserver.Session{},
		startPos:     42,
		vp:           videoplayer.State{Ready: true, Duration: 100 * time.Second},
	}
	if p.canRecordPosition() {
		t.Fatal("position recorded before requesting the resume seek")
	}
	p.seeked, p.resumeTarget = true, 42
	if p.canRecordPosition() {
		t.Fatal("position recorded before the seek landed")
	}
	p.vp.Position, p.resumeTarget = 42*time.Second, 0
	if !p.canRecordPosition() {
		t.Fatal("position was not recordable after the seek landed")
	}
}

func TestSiteResumeDoesNotOverwriteShortProgressBeforeSeek(t *testing.T) {
	p := &playerState{startPos: 1.5, vp: videoplayer.State{Ready: true, Duration: time.Minute}}
	if !p.needsResumeSeek() || p.canRecordPosition() {
		t.Fatal("a short saved position should still seek before recording")
	}
	p.seeked, p.resumeTarget = true, p.startPos
	if p.canRecordPosition() {
		t.Fatal("an old zero report should not overwrite the saved position")
	}
	p.resumeTarget, p.vp.Position = 0, 1500*time.Millisecond
	if !p.canRecordPosition() {
		t.Fatal("the landed position should be recordable")
	}
}

func TestPrivateLibraryTabOpensCollectionAndPreservesLibraryTab(t *testing.T) {
	s := fakeShell()
	s.tab = tabLibrary
	m := &s.private
	m.servers = []store.MediaServer{
		{ID: 1, ServerName: "家里的库", Username: "本人"},
		{ID: 2, ServerName: "第二个库", Username: "访客"},
	}
	m.accountID = 1
	m.browse = []*mediaPage{{items: []mediaserver.Item{{ID: "movies", Name: "家庭电影库"}}}}
	tt := ui.NewTester(s.view, 320, 700)
	if !tt.HasText("豆瓣榜单") || tt.HasText("家庭电影库") {
		t.Fatal("library tab should show its existing content")
	}
	if err := tt.Click("媒体库"); err != nil {
		t.Fatal(err)
	}
	if s.tab != tabPrivate || !tt.HasText("家庭电影库") || !tt.HasText("家里的库 · 本人") ||
		!tt.HasText("第二个库 · 访客") || tt.HasText("豆瓣榜单") || tt.HasText("继续观看") {
		t.Fatal("private tab should open the saved account's library")
	}
	if err := tt.Click("片库"); err != nil || !tt.HasText("豆瓣榜单") {
		t.Fatalf("library did not return: %v", err)
	}

	if err := tt.Click("媒体库"); err != nil {
		t.Fatal(err)
	}
	m.browse = append(m.browse, &mediaPage{item: mediaserver.Item{ID: "movies", Name: "家庭电影库"}, items: []mediaserver.Item{{Name: "示例影片", Playable: true}}})
	tt.Frame()
	if !tt.HasText("示例影片") {
		t.Fatal("private library did not show the current folder")
	}
	tt.Key(0, ui.KeyBack)
	if len(m.browse) != 1 || !tt.HasText("家庭电影库") || tt.HasText("示例影片") || s.tab != tabPrivate {
		t.Fatal("back did not return from the folder to the private library")
	}
}

func TestLibraryWithoutServersShowsDiscoveryWithoutASetupCard(t *testing.T) {
	s := fakeShell()
	s.tab = tabLibrary
	tt := ui.NewTester(s.view, 320, 700)
	if !tt.HasText("我的追剧") || !tt.HasText("豆瓣榜单") || tt.HasText("媒体库") || tt.HasText("媒体服务器") {
		t.Fatal("unconfigured library screen should keep the existing discovery sections")
	}
}

func TestFiveTabsFitNarrowPhone(t *testing.T) {
	const width, height, bottom = 320, 700, 34
	s := fakeShell()
	s.tab = tabLibrary
	tt := ui.NewTester(s.view, width, height)
	tt.SetInsets(48, 0, bottom, 0)
	labels := []string{"主页", "片库", "媒体库", "直播", "设置"}
	fourTabLibrary, ok := tt.Find("片库")
	if !ok || tt.HasText("媒体库") {
		t.Fatal("private tab appeared before adding an account")
	}
	s.private.servers = []store.MediaServer{{ID: 1}}
	tt.Frame()
	var previous ui.Rect
	for _, label := range labels {
		bounds, ok := tt.Find(label)
		if !ok || bounds.W < 44 || bounds.H < 44 {
			t.Fatalf("tab %q does not have a 44-point touch target: %+v", label, bounds)
		}
		if bounds.X < 20 || bounds.X+bounds.W > width-20 || bounds.Y+bounds.H > height-bottom-10 {
			t.Fatalf("tab %q extends outside the safe navigation area: %+v", label, bounds)
		}
		if previous.W != 0 && (bounds.X < previous.X+previous.W+3 || bounds.Y != previous.Y || math.Abs(float64(bounds.W-previous.W)) > 0.01) {
			t.Fatalf("tab %q is not evenly spaced on the same row: %+v after %+v", label, bounds, previous)
		}
		previous = bounds
	}
	s.private.servers = nil
	tt.Frame()
	restored, ok := tt.Find("片库")
	if !ok || tt.HasText("媒体库") || restored != fourTabLibrary {
		t.Fatal("four-tab layout did not return after removing the account")
	}
}

func TestHomeMediaCardsDistinguishMatchingTitlesFromDifferentAccounts(t *testing.T) {
	s := fakeShell()
	s.private.servers = []store.MediaServer{
		{ID: 1, Product: "emby", ServerID: "server", ServerName: "家庭服务器", UserID: "a", Username: "账号甲"},
		{ID: 2, Product: "emby", ServerID: "server", ServerName: "家庭服务器", UserID: "b", Username: "账号乙"},
	}
	s.home.cw = cwCards([]store.History{
		{Kind: store.HistoryKindMedia, SiteKey: "server", MediaUser: "b", VideoID: "movie", Name: "同名影片", Position: 40, Duration: 100},
		{Kind: store.HistoryKindMedia, SiteKey: "server", MediaUser: "a", VideoID: "movie", Name: "同名影片", Position: 20, Duration: 100},
	})
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText("继续观看") || !tt.HasText("家庭服务器 · 账号甲") || !tt.HasText("家庭服务器 · 账号乙") {
		t.Fatal("home did not identify the source accounts for identical media titles")
	}
	if first := s.home.cw[0]; first.Kind != store.HistoryKindMedia || first.MediaUser != "b" || first.SiteKey != "server" {
		t.Fatalf("home card lost its media identity: %+v", first)
	}
}
