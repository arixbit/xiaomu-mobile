package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/pan"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func testSiteEntry(key, name string) library.Entry {
	return library.Entry{
		Config: &config.Config{URL: "https://example.com/config.json"},
		Site:   config.Site{Key: key, Name: name, API: "https://example.com/" + key},
	}
}

func testShellWithStore(t *testing.T) (*shell, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	a := &app.App{Store: st}
	svc := app.NewService(a)
	pb := playback.New(st, "auto")
	t.Cleanup(func() { _ = pb.Close() })
	return &shell{svc: svc, playback: pb}, st
}

func TestTitleGroupsHealthDemotionAndPreferred(t *testing.T) {
	now := time.Now()
	eBad := testSiteEntry("bad", "挂掉源")
	eSlow := testSiteEntry("slow", "慢速源")
	ePref := testSiteEntry("pref", "可用源")

	groups := []searchGroup{
		{
			Site:    "挂掉源",
			Entry:   eBad,
			Latency: 40 * time.Millisecond,
			Videos:  []searchVideo{{Title: "示例剧", VideoID: "1"}},
		},
		{
			Site:    "慢速源",
			Entry:   eSlow,
			Latency: 180 * time.Millisecond,
			Videos:  []searchVideo{{Title: "示例剧", VideoID: "2"}},
		},
		{
			Site:    "可用源",
			Entry:   ePref,
			Latency: 120 * time.Millisecond,
			Videos:  []searchVideo{{Title: "示例剧", VideoID: "3"}},
		},
	}
	health := map[string]store.SourceHealth{
		eBad.Key(): {
			EntryKey:            eBad.Key(),
			ConsecutiveFailures: app.SourceDemoteThreshold,
			LastFailureAt:       now.Unix(),
		},
	}
	memory := map[string]store.SourceMemory{
		store.NameKey("示例剧"): {
			NameKey:           store.NameKey("示例剧"),
			PreferredEntryKey: ePref.Key(),
			PreferredLine:     "主线路",
		},
	}

	titles := titleGroupsWithHealth(groups, health, memory, now)
	if len(titles) != 1 || len(titles[0].Sources) != 3 {
		t.Fatalf("unexpected titles: %+v", titles)
	}
	srcs := titles[0].Sources
	if srcs[0].Label != "可用源" || !srcs[0].Preferred || srcs[0].Degraded || !srcs[0].Fastest {
		t.Fatalf("expected preferred healthy fastest first: %+v", srcs[0])
	}
	if srcs[1].Label != "慢速源" || srcs[1].Degraded || srcs[1].Fastest {
		t.Fatalf("expected healthy slower second: %+v", srcs[1])
	}
	if srcs[2].Label != "挂掉源" || !srcs[2].Degraded || srcs[2].Fastest {
		t.Fatalf("expected degraded fast source demoted last and not fastest: %+v", srcs[2])
	}

	// 按源分组 mode also demotes degraded groups behind healthy groups.
	ordered := searchGroupsWithHealth(groups, health, now)
	if ordered[len(ordered)-1].Site != "挂掉源" || !ordered[len(ordered)-1].Degraded {
		t.Fatalf("expected degraded group last in grouped search: %+v", ordered)
	}

	// Search UI shows "连续失败" and "上次可用" badges.
	s := fakeShell()
	s.search.open = true
	s.search.searching = true
	s.search.searchDone = true
	s.search.groups = groups
	s.search.health = health
	s.search.memory = memory
	s.search.resultGroupCount = -1
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText("连续失败") || !tt.HasText("上次可用") {
		t.Fatalf("search UI should display health badges (连续失败 / 上次可用)")
	}
}

func TestPickFailoverTargetPrefersNextLineThenHealthyFastestSource(t *testing.T) {
	now := time.Now()
	e1 := testSiteEntry("s1", "源1")
	e2 := testSiteEntry("s2", "源2-慢")
	e3 := testSiteEntry("s3", "源3-快但挂")
	e4 := testSiteEntry("s4", "源4-快")

	// 1. Next line on current source with matching episode wins first.
	p := &playerState{
		title:  "示例剧",
		srcIdx: 0,
		sources: []detailSource{
			{entry: e1, label: "源1", latency: 100 * time.Millisecond},
			{entry: e4, label: "源4-快", latency: 50 * time.Millisecond},
		},
		detail: catalog.Detail{
			Sources: []catalog.Source{
				{Name: "线路A", Episodes: []catalog.Episode{{Name: "第1集", ID: "a1"}}},
				{Name: "线路B", Episodes: []catalog.Episode{{Name: "第1集", ID: "b1"}}},
			},
		},
		lineIdx: 0,
		epIdx:   0,
	}
	target, ok := pickFailoverTarget(p, now)
	if !ok || target.kind != failoverTargetLine || target.lineIdx != 1 || target.label != "线路B" {
		t.Fatalf("expected failover to 线路B, got %+v ok=%v", target, ok)
	}

	// 2. When no other line has the episode, pick fastest healthy source over degraded fast source.
	p.detail.Sources = []catalog.Source{
		{Name: "线路A", Episodes: []catalog.Episode{{Name: "第1集", ID: "a1"}}},
	}
	p.sources = []detailSource{
		{entry: e1, label: "源1", latency: 100 * time.Millisecond},
		{entry: e2, label: "源2-慢", latency: 220 * time.Millisecond},
		{entry: e3, label: "源3-快但挂", latency: 30 * time.Millisecond, degraded: true, consecutiveFailures: 3},
		{entry: e4, label: "源4-快", latency: 80 * time.Millisecond},
	}
	target, ok = pickFailoverTarget(p, now)
	if !ok || target.kind != failoverTargetSource || target.srcIdx != 3 || target.label != "源4-快" {
		t.Fatalf("expected failover to 源4-快, got %+v ok=%v", target, ok)
	}

	// 3. Stored latency map is used when detailSource.latency is zero.
	p.sources[3].latency = 0
	p.sourceLatencies = map[string]time.Duration{e4.Key(): 60 * time.Millisecond}
	target, ok = pickFailoverTarget(p, now)
	if !ok || target.kind != failoverTargetSource || target.srcIdx != 3 {
		t.Fatalf("expected stored latency to rank 源4-快 first, got %+v ok=%v", target, ok)
	}
}

func TestAutoFailoverOnceAndRevertRestoresHealth(t *testing.T) {
	// Local server that holds requests until cancelled so async reload does not
	// fail immediately during the revert assertion.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	makeEntry := func(key, name string) library.Entry {
		return library.Entry{
			Config: &config.Config{URL: "https://example.com/config.json"},
			Site:   config.Site{Key: key, Name: name, Kind: config.KindJSON, API: srv.URL + "/" + key},
		}
	}

	s, _ := testShellWithStore(t)
	eSlow := makeEntry("slow-src", "慢速源")
	eFast := makeEntry("fast-src", "备用源")
	p := &playerState{
		title:        "示例剧",
		autoFailover: true,
		srcIdx:       0,
		sources: []detailSource{
			{entry: eSlow, label: "慢速源", videoID: "v1", latency: 200 * time.Millisecond},
			{entry: eFast, label: "备用源", videoID: "v2", latency: 80 * time.Millisecond},
		},
		detail: catalog.Detail{
			Sources: []catalog.Source{
				{Name: "线路1", Episodes: []catalog.Episode{{Name: "第1集", ID: "e1"}}},
				{Name: "线路2", Episodes: []catalog.Episode{{Name: "第1集", ID: "e2"}}},
			},
		},
		lineIdx:        0,
		epIdx:          0,
		startPos:       12,
		openGeneration: 1,
		opening:        true,
	}
	s.player = p
	// Mount before starting either request so even cancelled completions
	// use the UI queue rather than accessing the player on their worker.
	lineView := ui.NewTester(s.view, 390, 844)
	defer lineView.Close()

	// A stalled seek must carry the requested target to the other line,
	// even when the native engine still reports the old position.
	p.opening, p.started = false, true
	p.player = &testVideoEngine{}
	p.bufferAfter = time.Now()
	p.vp = videoplayer.State{Ready: true, Position: 19 * time.Second, Duration: time.Hour}
	p.rate, p.volume, p.volumeAdjusted = 1.5, .7, true
	p.seekPlayback(p.player, 29*time.Minute+22*time.Second)
	s.checkStall(p, mpv.Snapshot{State: mpv.StateBuffering}, p.stall.since.Add(stallTimeout))
	if p.startPos != 1762 || p.rate != 1.5 || p.playerVolume() != .7 || p.failoverUndo == nil || p.failoverUndo.startPos != 1762 {
		t.Fatal("failover lost the requested position or playback options")
	}
	if p.cancel != nil {
		p.cancel()
	}
	if p.lineIdx != 1 || !p.failoverUsed || p.failoverUndo == nil {
		t.Fatalf("unexpected failover state: lineIdx=%d used=%v undo=%+v", p.lineIdx, p.failoverUsed, p.failoverUndo)
	}
	if p.failoverUndo.fromLabel != "慢速源·线路1" || p.failoverUndo.toLabel != "线路2" {
		t.Fatalf("unexpected undo labels: %+v", p.failoverUndo)
	}

	// Second failure in the same attempt must NOT auto-switch again (auto-switch once).
	if s.handlePlaybackFailure(p, "起播超时", true, nil) {
		t.Fatal("expected at most one automatic failover per playback attempt")
	}
	if p.lineIdx != 1 || p.openErr == "" {
		t.Fatalf("second timeout should stay on line 1 with error: line=%d err=%q", p.lineIdx, p.openErr)
	}

	// Separate cross-source failover test: 慢速源 fails once -> switches to 备用源 ->
	// clicking "切回原源" reverts to 慢速源 and rolls back its failure penalty.
	s2, st2 := testShellWithStore(t)
	p2 := &playerState{
		title:        "示例剧",
		autoFailover: true,
		srcIdx:       0,
		sources: []detailSource{
			{entry: eSlow, label: "慢速源", videoID: "v1", latency: 200 * time.Millisecond},
			{entry: eFast, label: "备用源", videoID: "v2", latency: 80 * time.Millisecond},
		},
		detail: catalog.Detail{
			Sources: []catalog.Source{
				{Name: "单线路", Episodes: []catalog.Episode{{Name: "第1集", ID: "e1"}}},
			},
		},
		lineIdx:        0,
		epIdx:          0,
		startPos:       12,
		openGeneration: 1,
		opening:        true,
	}
	s2.player = p2
	tt := ui.NewTester(s2.view, 390, 844)
	defer tt.Close()
	if !s2.handlePlaybackFailure(p2, "起播超时", true, nil) {
		t.Fatal("expected cross-source failover to 备用源")
	}
	if p2.cancel != nil {
		p2.cancel()
	}
	if p2.srcIdx != 1 || p2.failoverUndo == nil || p2.failoverUndo.toLabel != "备用源" {
		t.Fatalf("expected failover to 备用源 (srcIdx=1), got srcIdx=%d undo=%+v", p2.srcIdx, p2.failoverUndo)
	}

	// Render player with failover toast and click "切回原源".
	p2.openErr = ""
	p2.opening = false
	p2.vp = videoplayer.State{Ready: true, Playing: true, Duration: time.Hour}
	p2.player = &testVideoEngine{}
	p2.failoverUndo.expiresAt = time.Now().Add(time.Minute)
	s2.refresh()
	tt.Frame()
	if !tt.HasText("切回原源") {
		t.Fatal("expected stage toast to display 切回原源 undo button")
	}
	if err := tt.Click("切回原源"); err != nil {
		t.Fatalf("Click 切回原源: %v", err)
	}
	if p2.cancel != nil {
		p2.cancel()
	}
	if p2.srcIdx != 0 || p2.failoverUndo != nil || !p2.failoverUsed {
		t.Fatalf("after revert: srcIdx=%d undo=%+v used=%v", p2.srcIdx, p2.failoverUndo, p2.failoverUsed)
	}
	// The revert worker waits for the initial failure write before undoing it.
	waitUI(t, tt, func() bool {
		h, found, err := st2.GetSourceHealth(eSlow.Key())
		if err != nil {
			t.Fatal(err)
		}
		return found && h.ConsecutiveFailures == 0 && h.TotalFailures == 0 && !app.IsSourceDegraded(h, time.Now())
	})
}

func TestPlaybackReadyRecordsSuccessAndPreferredSource(t *testing.T) {
	s, st := testShellWithStore(t)
	e1 := testSiteEntry("src-ok", "稳定源")
	for range 2 {
		if err := st.RecordSourceFailure(e1.Key()); err != nil {
			t.Fatal(err)
		}
	}

	p := &playerState{
		title:   "示例剧",
		srcIdx:  0,
		sources: []detailSource{{entry: e1, label: "稳定源", degraded: true, consecutiveFailures: 2}},
		detail: catalog.Detail{
			Sources: []catalog.Source{{Name: "高速线路", Episodes: []catalog.Episode{{Name: "第1集"}}}},
		},
		openGeneration: 7,
	}
	s.recordSourceSuccessOnce(p)
	if p.sources[0].degraded || p.sources[0].consecutiveFailures != 0 {
		t.Fatalf("local source state should reset on success: %+v", p.sources[0])
	}
	// The preferred source is saved after the health counters.
	deadline := time.Now().Add(2 * time.Second)
	entryKey, line, ok := s.svc.PreferredSource("示例剧")
	for !ok && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		entryKey, line, ok = s.svc.PreferredSource("示例剧")
	}
	if !ok || entryKey != e1.Key() || line != "高速线路" {
		t.Fatalf("PreferredSource = (%q, %q, %v), want (%q, 高速线路, true)", entryKey, line, ok, e1.Key())
	}
	h, found, err := st.GetSourceHealth(e1.Key())
	if err != nil || !found || h.ConsecutiveFailures != 0 || h.TotalSuccesses != 1 {
		t.Fatalf("expected consecutive failures reset to 0: %+v, found=%v err=%v", h, found, err)
	}
}

func TestShouldSkipFailoverOnAuthAndPlatformErrors(t *testing.T) {
	if !shouldSkipFailover(&library.Failure{Class: library.ClassAuth, Err: errors.New("401")}) {
		t.Fatal("ClassAuth should skip failover")
	}
	if !shouldSkipFailover(&library.Failure{Class: library.ClassPlatform, Err: errors.ErrUnsupported}) {
		t.Fatal("ClassPlatform should skip failover")
	}
	if !shouldSkipFailover(&pan.AuthRequiredError{Provider: pan.ProviderQuark}) {
		t.Fatal("Quark auth error should skip failover")
	}
	if shouldSkipFailover(&library.Failure{Class: library.ClassTimeout, Err: errors.New("timeout")}) {
		t.Fatal("ClassTimeout should allow failover")
	}
	if shouldSkipFailover(&library.Failure{Class: library.ClassNetwork, Err: errors.New("dial")}) {
		t.Fatal("ClassNetwork should allow failover")
	}
}

func TestPlaybackSettingsAutoFailoverAndSkipControls(t *testing.T) {
	s, st := testShellWithStore(t)
	s.tab = tabSettings
	s.settings.started = true
	s.settings.autoFailover = true
	s.settings.startupTimeoutSec = 15
	s.settings.skipIntroOutro = true
	s.settings.sheet = setSheetPlayback
	s.settingsOver = ui.NewSignal(true)

	tt := ui.NewTester(s.view, 390, 844)
	defer tt.Close()
	for _, want := range []string{"播放失败自动换源", "起播超时阈值", "10秒", "15秒", "20秒", "30秒", "自动跳过片头片尾"} {
		if !tt.HasText(want) {
			t.Errorf("playback settings sheet missing %q", want)
		}
	}
	if err := tt.Click("20秒"); err != nil {
		t.Fatalf("Click 20秒: %v", err)
	}
	if s.settings.startupTimeoutSec != 20 {
		t.Fatalf("startupTimeoutSec = %d, want 20", s.settings.startupTimeoutSec)
	}
	waitUI(t, tt, func() bool {
		var saved int
		found, err := st.GetSetting(app.SettingStartupTimeoutSec, &saved)
		if err != nil {
			t.Fatal(err)
		}
		return found && saved == 20
	})
}

func TestStallChecksAlternateBeforeSwitching(t *testing.T) {
	for _, tc := range []struct {
		name, alternate string
	}{
		{"missing", "第2集"},
		{"matching", "EP19"},
		{"new seek", "第19集"},
		{"pause", "第19集"},
		{"native pause", "第19集"},
		{"recovered", "第19集"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan struct{}, 1)
			finished := make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/backup" {
					http.NotFound(w, r)
					return
				}
				if tc.name == "new seek" || tc.name == "pause" {
					received <- struct{}{}
					<-r.Context().Done()
					finished <- struct{}{}
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"list":[{"vod_id":"2","vod_name":"示例剧","vod_play_from":"直链","vod_play_url":"第1集$http://%s/1.mp4#%s$http://%s/2.mp4"}]}`, r.Host, tc.alternate, r.Host)
			}))
			defer srv.Close()
			s, _ := testShellWithStore(t)
			source := func(key string) detailSource {
				e := testSiteEntry(key, key)
				e.Site.Kind, e.Site.API = config.KindJSON, srv.URL+"/"+key
				return detailSource{entry: e, label: key, videoID: "2"}
			}
			v := &recoveryVideo{snap: mpv.Snapshot{State: mpv.StateBuffering}}
			p := &playerState{
				title: "示例剧", openGeneration: 1, autoFailover: true, started: true, rate: 1,
				sources: []detailSource{source("current"), source("backup")},
				player:  v, bufferAfter: time.Now(),
				vp:     videoplayer.State{Ready: true, Position: 1762 * time.Second, Duration: time.Hour},
				detail: catalog.Detail{Sources: []catalog.Source{{Name: "主线", Episodes: []catalog.Episode{{Name: "第19集", ID: "19"}}}}},
			}
			s.player = p
			tt := ui.NewTester(func() { s.viewCtx.Store(ui.Current()) }, 390, 844)
			defer tt.Close()
			defer func() {
				if p.cancel != nil {
					p.cancel()
				}
				s.teardownEngine(p)
			}()
			p.trackPosition(time.Now(), p.vp.Position, false)
			s.checkStall(p, mpv.Snapshot{State: mpv.StateBuffering}, p.stall.since.Add(stallTimeout))
			if v.closed || p.srcIdx != 0 || p.failoverUsed {
				t.Fatal("current playback lost before checking alternate")
			}
			switch tc.name {
			case "new seek", "pause":
				waitUI(t, tt, func() bool { return len(received) > 0 })
				if tc.name == "pause" {
					s.togglePlay(p)
				} else {
					p.seekPlayback(v, time.Minute)
				}
				waitUI(t, tt, func() bool { return len(finished) > 0 })
				if p.stall.offerRetry || p.stall.cancelProbe != nil || p.failoverUsed || v.closed {
					t.Fatal("stale probe survived a new user action")
				}
			case "native pause", "recovered":
				if tc.name == "native pause" {
					v.snap.Paused = true
				} else {
					v.snap.State, v.snap.Position = mpv.StatePlaying, p.vp.Position+time.Second
				}
				waitUI(t, tt, func() bool { return p.stall.cancelProbe == nil })
				if v.closed || p.stall.offerRetry || p.failoverUsed || p.playRequested() == v.snap.Paused {
					t.Fatal("source lookup ignored the updated native state")
				}
			case "missing":
				waitUI(t, tt, func() bool { return p.stall.cancelProbe == nil })
				ep, _ := p.currentEpisode()
				if ep.Name != "第19集" || p.player != v || v.closed || !p.stall.offerRetry || p.recordedFailGen != 0 || p.srcIdx != 0 || p.failoverUsed {
					t.Fatal("missing alternate replaced or penalized current playback")
				}
			case "matching":
				waitUI(t, tt, func() bool { return p.failoverUsed && !p.opening })
				ep, _ := p.currentEpisode()
				if ep.Name != tc.alternate || p.srcIdx != 1 || !v.closed || p.startPos != 1762 || p.failoverUndo == nil || p.failoverUndo.startPos != 1762 {
					t.Fatalf("alternate lost episode or position: ep=%q start=%.0f", ep.Name, p.startPos)
				}
			}
		})
	}
}

func TestAutomaticSourceMissingStartupEpisode(t *testing.T) {
	s, _ := playingPiPTest(false)
	p := s.player
	p.srcIdx, p.failoverUsed, p.needsSourceDetail = 1, true, true
	p.detail = catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "第19集"}}}}}
	p.failoverUndo = &failoverUndoState{epName: "第19集", startPos: 1762}
	ctx := p.beginPlayerRequest()
	defer p.cancel()
	alt := catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "第1集"}}}}}
	if s.applyPlayerSourceKeeping(p, ctx, alt, nil, "", "第19集", 1762) || p.openErr == "" || p.opening || p.srcIdx != 0 || p.startPos != 1762 || p.needsSourceDetail {
		t.Fatal("startup failover should leave the original episode available for retry")
	}
}
