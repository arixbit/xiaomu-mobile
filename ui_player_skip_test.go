package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

type spySkipEngine struct {
	testVideoEngine
	seeks []time.Duration
}

func (e *spySkipEngine) Seek(pos time.Duration) {
	e.seek = pos
	e.seeks = append(e.seeks, pos)
}
func (e *spySkipEngine) Play()                           {}
func (e *spySkipEngine) Pause()                          {}
func (e *spySkipEngine) SetRate(float64)                 {}
func (e *spySkipEngine) SetVolume(float64)               {}
func (e *spySkipEngine) Destroy()                        { e.closed = true }
func (e *spySkipEngine) OnState(func(videoplayer.State)) {}

func TestSkipPanelFollowsPlaybackPosition(t *testing.T) {
	p := &playerState{
		detail:       catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		rate:         1,
		releaseAwake: func() {},
	}
	s := &shell{player: p}
	engine := &testVideoEngine{}
	s.attachEngine(p, engine, true)
	defer s.teardownEngine(p)
	state := videoplayer.State{Ready: true, Playing: true, Position: 28 * time.Second, Duration: 3 * time.Minute}
	engine.notify(state)
	tt := ui.NewTester(func() {
		p.controlsUntil = ui.Current().Now().Add(time.Second)
		s.view()
	}, 390, 844)
	defer tt.Close()
	if err := tt.Click("播放设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasExactText("0:28 / 3:00") {
		t.Fatalf("missing initial skip clock: %v", tt.Texts())
	}
	views := engine.views
	if err := tt.Focus("片头时长"); err != nil {
		t.Fatal(err)
	}
	tt.Type("12")
	state.Position = 45 * time.Second
	engine.notify(state)
	tt.Frame()
	if !tt.HasExactText("0:45/3:00") || !tt.HasExactText("0:45 / 3:00") {
		t.Fatalf("player and skip clocks diverged: %v", tt.Texts())
	}
	track, ok := tt.Find("片头片尾进度")
	if !ok {
		t.Fatal("missing skip track")
	}
	markerAt := func(f float32) bool {
		c := tt.Image().RGBAAt(int(track.X+track.W*f), int(track.Center().Y))
		return c.R > 240 && c.G > 240 && c.B > 240
	}
	if !markerAt(0.25) || markerAt(0.75) {
		t.Fatal("skip marker should be at 0:45")
	}

	// The settings pane outlives the auto-hiding transport controls.
	tt.Advance(1100 * time.Millisecond)
	state.Position = 135 * time.Second
	engine.notify(state)
	tt.Frame()
	if _, shown := tt.Find("播放进度"); shown || !tt.HasExactText("2:15 / 3:00") || !markerAt(0.75) || markerAt(0.25) {
		t.Fatalf("skip progress with hidden controls: shown=%v texts=%v", shown, tt.Texts())
	}
	if engine.views != views || !tt.Focused("片头时长") || p.skipIntroDraft != "12" {
		t.Fatalf("progress disturbed playback or editing: views=%d draft=%q", engine.views, p.skipIntroDraft)
	}

	state.Playing = false
	engine.notify(state)
	tt.Advance(2 * time.Second)
	seek, ok := tt.Find("播放进度")
	if !ok || !tt.HasExactText("2:15 / 3:00") || !markerAt(0.75) {
		t.Fatalf("paused progress: %v", tt.Texts())
	}
	tt.FingerDown(seek.Center())
	state.Position = 136 * time.Second
	engine.notify(state)
	tt.Frame()
	if !tt.HasExactText("1:30/3:00") || !tt.HasExactText("1:30 / 3:00") || !markerAt(0.5) {
		t.Fatalf("lost slider preview: %v", tt.Texts())
	}
	tt.FingerCancel()
	if engine.seeks != 0 || !tt.HasExactText("2:16 / 3:00") || !markerAt(136.0/180) {
		t.Fatalf("cancel should restore latest progress without seeking: seeks=%d texts=%v", engine.seeks, tt.Texts())
	}

	// A half-width picture drag commits a 30-second seek before the next engine report.
	to := ui.Point{X: 295, Y: 100}
	tt.FingerDown(ui.Point{X: 100, Y: 100})
	tt.FingerMove(to)
	tt.FingerUp(to)
	if engine.seeks != 1 || engine.seek != 166*time.Second || !tt.HasExactText("2:46 / 3:00") || !markerAt(166.0/180) {
		t.Fatalf("picture seek: seeks=%d target=%v texts=%v", engine.seeks, engine.seek, tt.Texts())
	}
	state.Playing = true
	state.Position = state.Duration - 100*time.Millisecond
	engine.notify(state)
	tt.Frame()
	if !tt.HasExactText("2:59 / 3:00") || !markerAt(1-1.5/track.W) {
		t.Fatalf("resumed progress should reach the end of the track: %v", tt.Texts())
	}
}

func TestMarkIntroOutroAndSourceIsolation(t *testing.T) {
	s, st := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	eB := testSiteEntry("src-b", "源B")
	eng := &spySkipEngine{}
	p := &playerState{
		title:             "《长剧》",
		sources:           []detailSource{{entry: eA, label: "源A"}, {entry: eB, label: "源B"}},
		srcIdx:            0,
		detail:            catalog.Detail{Sources: []catalog.Source{{Name: "默认", Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		player:            eng,
		vp:                videoplayer.State{Ready: true, Playing: true, Position: 95 * time.Second, Duration: 2700 * time.Second},
		skipGlobalEnabled: true,
	}
	s.player = p
	s.reloadPlayerSkipMarker(p)

	tt := ui.NewTester(s.view, 390, 844)
	defer tt.Close()
	if err := tt.Click("播放设置"); err != nil {
		t.Fatalf("Click 播放设置: %v", err)
	}
	if !tt.HasText("片头未设") && !tt.HasText("片头 未设") {
		t.Fatal("portrait settings pane should show 片头 未设 before marking")
	}
	if err := tt.Click("片头取当前"); err != nil {
		t.Fatalf("Click 片头取当前: %v", err)
	}
	if p.skipMarker.IntroSec != 95 {
		t.Fatalf("IntroSec = %v, want 95", p.skipMarker.IntroSec)
	}
	if !tt.HasText("片头 1:35") {
		t.Fatal("intro meta should display marked timestamp 片头 1:35")
	}

	// Move to 43:00 of 45:00 and mark outro (-2:00 from end).
	p.vp.Position = 2580 * time.Second
	s.refresh()
	tt.Frame()
	if err := tt.Click("片尾取当前"); err != nil {
		t.Fatalf("Click 片尾取当前: %v", err)
	}
	if p.skipMarker.OutroSec != 120 {
		t.Fatalf("OutroSec = %v, want 120", p.skipMarker.OutroSec)
	}
	if !tt.HasText("片尾 -2:00") {
		t.Fatal("outro meta should display marked remaining duration 片尾 -2:00")
	}

	// Switch immediately, even if source A's last write is still pending.
	p.srcIdx = 1
	s.reloadPlayerSkipMarker(p)
	if p.skipMarker.IntroSec != 0 || p.skipMarker.OutroSec != 0 {
		t.Fatalf("source B should start without source A's markers: %+v", p.skipMarker)
	}

	p.srcIdx = 0
	s.reloadPlayerSkipMarker(p)
	if p.skipMarker.IntroSec != 95 || p.skipMarker.OutroSec != 120 || !p.skipMarker.Enabled {
		t.Fatalf("source A lost the latest markers: %+v", p.skipMarker)
	}
	waitUI(t, tt, func() bool {
		m, found, err := st.GetSkipMarker(p.skipScopeKey)
		if err != nil {
			t.Fatal(err)
		}
		return found && m.IntroSec == 95 && m.OutroSec == 120 && m.Enabled
	})
}

func TestSkipMarkerRapidEditsAndClear(t *testing.T) {
	s, st := testShellWithStore(t)
	p := &playerState{title: "长剧", skipGlobalEnabled: true}
	s.reloadPlayerSkipMarker(p)
	key := p.skipScopeKey
	synctest.Test(t, func(t *testing.T) {
		s.setIntroSeconds(p, 90)
		s.setOutroSeconds(p, 120)
		s.clearSkipMarker(p)
		s.setIntroSeconds(p, 45)
		s.toggleShowSkipEnabled(p)
		synctest.Wait()
		m, found, err := st.GetSkipMarker(key)
		if err != nil || !found || m.IntroSec != 45 || m.OutroSec != 0 || m.Enabled {
			t.Fatalf("latest marker not saved: %+v, found=%v err=%v", m, found, err)
		}

		s.setOutroSeconds(p, 60)
		s.clearSkipMarker(p)
		s.reloadPlayerSkipMarker(p)
		if p.hasSkipMarkers() || !p.skipMarker.Enabled {
			t.Fatal("reloading after clear restored an older marker")
		}
		synctest.Wait()
		if _, found, err := st.GetSkipMarker(key); err != nil || found {
			t.Fatalf("an earlier save survived clear: found=%v err=%v", found, err)
		}
	})
}

func TestAutoSkipIntroAndOneTapUndo(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	eng := &spySkipEngine{}
	p := &playerState{
		title:             "长剧",
		sources:           []detailSource{{entry: eA, label: "源A"}},
		detail:            catalog.Detail{Sources: []catalog.Source{{Name: "默认", Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		epIdx:             1,
		startPos:          0,
		player:            eng,
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, Enabled: true},
	}
	s.player = p

	st := videoplayer.State{Ready: true, Playing: true, Position: 2 * time.Second, Duration: 2700 * time.Second}
	p.vp = st
	if !s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("expected intro auto-skip to fire on fresh episode start")
	}
	if len(eng.seeks) != 1 || eng.seeks[0] != 90*time.Second {
		t.Fatalf("expected seek to 90s, got %v", eng.seeks)
	}
	if p.skipNotice == nil || p.skipNotice.undoKind != skipUndoIntro {
		t.Fatalf("expected intro undo notice, got %+v", p.skipNotice)
	}

	// Stage shows toast with "撤销"; tapping it seeks back to 2s and suppresses re-skip.
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText("已跳过片头 1:30") || !tt.HasText("撤销") {
		t.Fatal("expected stage toast with 已跳过片头 1:30 and 撤销")
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("Click 撤销: %v", err)
	}
	if len(eng.seeks) != 2 || eng.seeks[1] != 2*time.Second {
		t.Fatalf("undo should seek back to 2s, got %v", eng.seeks)
	}
	if s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("intro skip must not re-fire after user undid it on this episode")
	}
}

func TestIntroSkipDoesNotOverrideResume(t *testing.T) {
	s, _ := testShellWithStore(t)
	eng := &spySkipEngine{}
	p := &playerState{
		title:             "长剧",
		startPos:          30, // resumed at 0:30 inside intro
		seeked:            true,
		player:            eng,
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, Enabled: true},
	}
	st := videoplayer.State{Ready: true, Playing: true, Position: 30 * time.Second, Duration: 2700 * time.Second}
	if s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("intro skip should not override a mid-episode resume position")
	}
	if len(eng.seeks) != 0 {
		t.Fatalf("unexpected seek on resume: %v", eng.seeks)
	}
}

func TestAutoSkipOutroAdvancesAndUndoes(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	eng := &spySkipEngine{}
	p := &playerState{
		title:   "长剧",
		sources: []detailSource{{entry: eA, label: "源A"}},
		detail: catalog.Detail{
			Sources: []catalog.Source{{
				Name:     "默认",
				Episodes: []catalog.Episode{{Name: "第1集", ID: "ep1"}, {Name: "第2集", ID: "ep2"}},
			}},
		},
		epIdx:             0,
		player:            eng,
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, OutroSec: 120, Enabled: true},
		skipIntroDone:     true,
	}
	s.player = p

	st := videoplayer.State{Ready: true, Playing: true, Position: 2582 * time.Second, Duration: 2700 * time.Second}
	p.vp = st
	// Without a window the episode completion runs on its worker. Let it
	// finish before inspecting the player or starting another request.
	synctest.Test(t, func(t *testing.T) {
		if !s.maybeApplyAutoSkip(p, st, time.Now()) {
			t.Fatal("expected outro auto-skip to advance to next episode")
		}
		synctest.Wait()
		if p.epIdx != 1 {
			t.Fatalf("epIdx = %d, want 1", p.epIdx)
		}
		if p.skipNotice == nil || p.skipNotice.undoKind != skipUndoOutro || p.skipNotice.prevEpIdx != 0 {
			t.Fatalf("expected outro undo notice for ep 0, got %+v", p.skipNotice)
		}

		// Undo returns to episode 0 at 2582s with both skip flags suppressed.
		s.undoLastSkip(p)
		synctest.Wait()
		if p.epIdx != 0 || p.startPos != 2582 || !p.skipIntroDone || !p.skipOutroDone {
			t.Fatalf("after outro undo: epIdx=%d startPos=%v introDone=%v outroDone=%v",
				p.epIdx, p.startPos, p.skipIntroDone, p.skipOutroDone)
		}

		// On the last episode, outro skip does nothing (never cuts off finale).
		p.epIdx = 1
		p.skipOutroDone = false
		if s.maybeApplyAutoSkip(p, st, time.Now()) {
			t.Fatal("outro skip must not fire on the last episode")
		}
	})
}

func TestSkipToggleClearAndFullscreenUI(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	p := &playerState{
		title:             "长剧",
		sources:           []detailSource{{entry: eA, label: "源A"}},
		detail:            catalog.Detail{Sources: []catalog.Source{{Name: "默认", Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		player:            &spySkipEngine{},
		vp:                videoplayer.State{Ready: true, Playing: true, Position: 60 * time.Second, Duration: 2400 * time.Second},
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{ScopeKey: "site:长剧\x00" + eA.Key(), IntroSec: 60, Enabled: true},
		skipScopeKey:      "site:长剧\x00" + eA.Key(),
	}
	s.player = p

	// Portrait toggle, nudge & clear inside 设置 tab.
	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("播放设置"); err != nil {
		t.Fatalf("Click 播放设置: %v", err)
	}
	if err := tt.Click("片头加5秒"); err != nil {
		t.Fatalf("Click 片头加5秒: %v", err)
	}
	if p.skipMarker.IntroSec != 65 {
		t.Fatalf("IntroSec after +5s = %v, want 65", p.skipMarker.IntroSec)
	}
	if err := tt.Click("片头减5秒"); err != nil {
		t.Fatalf("Click 片头减5秒: %v", err)
	}
	if p.skipMarker.IntroSec != 60 {
		t.Fatalf("IntroSec after -5s = %v, want 60", p.skipMarker.IntroSec)
	}
	if err := tt.Click("本剧自动跳过"); err != nil {
		t.Fatalf("Click 本剧自动跳过: %v", err)
	}
	if p.skipActive() {
		t.Fatal("toggling skip off should disable skip")
	}
	if err := tt.Click("清除标记"); err != nil {
		t.Fatalf("Click 清除标记: %v", err)
	}
	if p.hasSkipMarkers() || !tt.HasText("片头 未设") {
		t.Fatal("clearing skip should reset markers and meta label")
	}

	// Single-episode movie hides 选集, defaults to 片源, and keeps 设置 (speed only, no skip section).
	movie := &playerState{
		title:   "示例电影",
		sources: []detailSource{{entry: eA, label: "源A"}},
		detail: catalog.Detail{Sources: []catalog.Source{
			{Name: "主线路", Episodes: []catalog.Episode{{Name: "HD"}}},
			{Name: "备用线", Episodes: []catalog.Episode{{Name: "HD"}}},
		}},
		player: &spySkipEngine{},
	}
	s.player = movie
	s.refresh()
	tt.Frame()
	if tt.HasText("选集") || !tt.HasText("片源") || !tt.HasText("设置") || !tt.HasText("源A") || !tt.HasText("主线路") {
		t.Fatal("single-episode movie should hide 选集, keep 设置, and default to 片源 with sources and lines")
	}
	if err := tt.Click("播放设置"); err != nil {
		t.Fatalf("movie Click 播放设置: %v", err)
	}
	if !tt.HasText("播放倍速") || tt.HasText("片头片尾跳过") {
		t.Fatal("single-episode movie 设置 tab should show speed only and hide skip controls")
	}
	s.player = p
	s.refresh()
	tt.Frame()

	// Fullscreen 设置 drawer tab exposes speed and intro/outro controls.
	p.fullscreen = true
	p.panel = panelMore
	p.landscapeMoreTab = landscapeMoreSettings
	s.refresh()
	tt.Resize(844, 390)
	tt.SetInsets(0, 24, 12, 36)
	if !tt.HasText("播放倍速") || !tt.HasText("片头片尾跳过") || !tt.HasText("片头取当前") || !tt.HasText("片尾取当前") {
		t.Fatal("fullscreen 设置 drawer tab should expose speed and intro/outro controls")
	}
}

func TestParseAndApplyManualSkipDuration(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"", 0, true},
		{"0", 0, true},
		{"90", 90, true},
		{"1:30", 90, true},
		{"02：05", 125, true},
		{"abc", 0, false},
		{"-10", 0, false},
		{"1:2:3", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseSkipDuration(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseSkipDuration(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}

	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	p := &playerState{
		title:   "长剧",
		sources: []detailSource{{entry: eA, label: "源A"}},
		vp:      videoplayer.State{Ready: true, Duration: 2400 * time.Second},
	}
	p.skipIntroDraft = "1:30"
	s.applySkipDraft(p, false)
	if p.skipMarker.IntroSec != 90 || p.skipIntroDraft != "1:30" {
		t.Fatalf("manual intro draft failed: sec=%v draft=%q", p.skipMarker.IntroSec, p.skipIntroDraft)
	}
	p.skipOutroDraft = "120"
	s.applySkipDraft(p, true)
	if p.skipMarker.OutroSec != 120 || p.skipOutroDraft != "2:00" {
		t.Fatalf("manual outro draft failed: sec=%v draft=%q", p.skipMarker.OutroSec, p.skipOutroDraft)
	}
	p.skipIntroDraft = "bad"
	s.applySkipDraft(p, false)
	if p.skipMarker.IntroSec != 90 || p.skipIntroDraft != "1:30" {
		t.Fatalf("invalid draft should restore previous value: sec=%v draft=%q", p.skipMarker.IntroSec, p.skipIntroDraft)
	}
}

func TestSkipMarkGuardrailsAndManualSeek(t *testing.T) {
	s, _ := testShellWithStore(t)
	p := &playerState{
		title:             "长剧",
		vp:                videoplayer.State{Ready: true, Position: 0, Duration: 2400 * time.Second},
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, OutroSec: 120, Enabled: true},
	}

	// Reject intro at 0s.
	s.markIntroEnd(p)
	if p.skipMarker.IntroSec != 90 {
		t.Fatalf("0s should not overwrite intro marker: %v", p.skipMarker.IntroSec)
	}
	// Reject outro before 10s.
	p.vp.Position = 5 * time.Second
	s.markOutroStart(p)
	if p.skipMarker.OutroSec != 120 {
		t.Fatalf("5s should not overwrite outro marker: %v", p.skipMarker.OutroSec)
	}
	// Manual seek into outro suppresses outro skip for this episode.
	p.noteManualSeek(2300 * time.Second)
	if !p.skipOutroDone {
		t.Fatal("manual seek into outro should suppress outro auto-skip")
	}
	// Manual seek into intro suppresses intro skip for this episode.
	p.noteManualSeek(20 * time.Second)
	if !p.skipIntroDone {
		t.Fatal("manual seek into intro should suppress intro auto-skip")
	}
}
