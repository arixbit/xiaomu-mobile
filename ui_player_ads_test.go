package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
	"github.com/arixbit/xiaomu-mobile/internal/proxy"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestAdPlaybackRecovery(t *testing.T) {
	for _, mode := range []string{"timeout", "duration", "error", "replay", "settingsReplay", "disable", "disablePaused", "background", "tail"} {
		t.Run(mode, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n")
				at := 21
				if mode == "tail" {
					at = 41
				}
				for i := 1; i <= 41; i++ {
					if i == at {
						fmt.Fprint(w, "#EXT-X-CUE-OUT:20\n#EXTINF:10,\ninsert/ad1.ts\n#EXTINF:10,\ninsert/ad2.ts\n#EXT-X-CUE-IN\n")
					}
					if i > 40 {
						break
					}
					fmt.Fprintf(w, "#EXTINF:10,\nshow/ep%d.ts\n", i)
				}
				fmt.Fprint(w, "#EXT-X-ENDLIST\n")
			}))
			defer up.Close()
			s, st := testShellWithStore(t)
			entry := library.Entry{Site: config.Site{Key: "fixture", Kind: config.KindJSON, API: up.URL}}
			o, err := s.playback.OpenEpisode(t.Context(), playback.EpisodeRequest{Platform: "ios", Entry: entry, Episode: catalog.Episode{ID: up.URL + "/v.m3u8"}})
			if err != nil {
				t.Fatal(err)
			}
			p := &playerState{releaseAwake: func() {}, openGeneration: 1, smartAds: true}
			s.player = p
			s.win = &mygo.Window{}
			defer s.teardownEngine(p)
			old := openPlayerVideo
			defer func() { openPlayerVideo = old }()
			first, second, third := &testVideoEngine{}, &testVideoEngine{}, &testVideoEngine{}
			opens := 0
			openPlayerVideo = func(_ *mygo.Window, u string, autoplay, _ bool) (videoEngine, error) {
				opens++
				if opens == 1 {
					return first, nil
				}
				if mode == "background" {
					if opens == 2 {
						if u != o.URL {
							t.Fatalf("foreground recovery should reuse filtered session URL")
						}
						if autoplay {
							t.Fatalf("foreground recovery before resume should not autoplay")
						}
						return second, nil
					}
					if opens == 3 {
						if u == o.URL {
							t.Fatalf("fallback after filtered engine failure must use original URL")
						}
						if !autoplay {
							t.Fatalf("fallback autoplay=false, want true")
						}
						return third, nil
					}
					t.Fatalf("unexpected reopen %d", opens)
				}
				if opens != 2 || u == o.URL {
					t.Fatal("unexpected reopen")
				}
				wantPlay := mode != "disablePaused"
				if autoplay != wantPlay {
					t.Fatalf("replacement autoplay=%t, want %t", autoplay, wantPlay)
				}
				return second, nil
			}
			ref := playback.HistoryRef{Entry: entry, Name: "测试", VideoID: "x", Episode: "1"}
			s.playback.RecordStart(ref, 210).Finish(210, 420, false)
			start := s.playback.SiteEpisodePosition(0, "fixture", "x", "", "1")
			if start != 210 {
				t.Fatal("old history", start)
			}
			if !s.applyOpenedEpisode(p, o, start) {
				t.Fatal(p.openErr)
			}
			p.recorder = s.playback.NewRecorder(ref)
			ready := videoplayer.State{Ready: true, Playing: true, Duration: 400 * time.Second}
			first.notify(ready)
			if first.seeks != 0 || p.canRecordPosition() {
				t.Fatal("early resume")
			}
			read := func(u string) string {
				r, e := http.Get(u)
				if e != nil {
					t.Fatal(e)
				}
				defer r.Body.Close()
				b, e := io.ReadAll(r.Body)
				if e != nil {
					t.Fatal(e)
				}
				return string(b)
			}
			if strings.Contains(read(o.URL), "ad1.ts") {
				t.Fatal("not filtered")
			}
			want := 210 * time.Second
			switch mode {
			case "tail":
				p.detail = catalog.Detail{Sources: []catalog.Source{{Name: "fixture", Episodes: []catalog.Episode{{Name: "first"}, {Name: "second"}}}}}
				first.notify(ready)
				ready.Position = 390 * time.Second
				first.notify(ready)
				ready.Ended, ready.Playing, ready.Position = true, false, 400*time.Second
				first.notify(ready)
				if p.epIdx != 0 || p.opened != o || p.skipNotice == nil || p.skipNotice.actionLabel != "回看原版" {
					t.Fatal("lost tail replay")
				}
				p.releaseAwake = func() {}
				generation := p.engineGeneration
				tt := ui.NewTester(func() { s.stageActionToast(p, false, ui.Current().Now()) }, 390, 240)
				if err := tt.Click("回看原版"); err != nil {
					t.Fatal(err)
				}
				s.finishTailReplay(p, generation) // simulate a callback queued before the tap
				if p.epIdx != 0 || p.ads.tailTimer != nil {
					t.Fatal("late callback advanced the replay")
				}
				want = 400 * time.Second
			case "timeout":
				s.handleStartupTimeout(p, p.openGeneration, p.failoverToken)
			case "duration":
				ready.Duration = 420 * time.Second
				first.notify(ready)
			default:
				first.notify(ready)
				if first.seek != 200*time.Second || p.canRecordPosition() {
					t.Fatal("resume", first.seek)
				}
				ready.Position = 202 * time.Second
				first.notify(ready)
				if p.skipNotice == nil || p.skipNotice.actionLabel != "回看原版" {
					t.Fatal("no notice")
				}
				if p.sourcePosition() != 202 {
					t.Fatal("cross source")
				}
				rows, e := st.ListHistory(store.HistoryKindSite, 0)
				if e != nil || len(rows) != 1 || rows[0].Position != 222 || rows[0].Duration != 420 {
					t.Fatal("history", rows, e)
				}
				want = 222 * time.Second
				switch mode {
				case "replay":
					p.skipMarker = store.SkipMarker{Enabled: true, OutroSec: 30}
					tt := ui.NewTester(func() { s.portraitSettingsPane(p) }, 390, 400)
					if !tt.HasText("智能去广") || !tt.HasText("回看原版") {
						t.Fatal(tt.Texts())
					}
					s.undoLastSkip(p)
					if p.skipOutroDone {
						t.Fatal("mid-episode replay disabled outro skip")
					}
					want = 200 * time.Second
				case "settingsReplay":
					p.skipMarker = store.SkipMarker{Enabled: true, OutroSec: 30}
					tt := ui.NewTester(func() { s.portraitSettingsPane(p) }, 390, 400)
					if err := tt.Click("回看原版"); err != nil {
						t.Fatal(err)
					}
					if p.skipOutroDone {
						t.Fatal("settings replay disabled outro skip")
					}
					want = 222 * time.Second
				case "disable", "disablePaused":
					if mode == "disablePaused" {
						s.togglePlay(p)
						ready.Playing = false
						first.notify(ready)
					}
					s.toggleSmartAds(p)
					if s.svc.SmartAdsEnabled() {
						t.Fatal("not persisted")
					}
					if mode == "disablePaused" && p.failoverTimer != nil {
						t.Fatal("paused restore armed startup timeout")
					}
				case "background":
					s.setPlaybackInactive(true)
					if p.startPos != 222 {
						t.Fatal(p.startPos)
					}
					first.notify(videoplayer.State{Error: "lost"})
					s.playbackForeground()
					if !first.closed || p.player != second || opens != 2 || p.opened != o || strings.Contains(read(p.opened.URL), "ad1.ts") {
						t.Fatalf("foreground recovery did not reuse filtered session: opens=%d sameOpened=%t", opens, p.opened == o)
					}
					second.notify(videoplayer.State{Ready: true, Duration: 400 * time.Second})
					p.releaseAwake = func() {}
					s.resumeInterruptedPlayback(p)
					if second.seek != 202*time.Second {
						t.Fatalf("filtered recovery seek=%v want=202s", second.seek)
					}
					second.notify(videoplayer.State{Error: "decode"})
				default:
					first.notify(videoplayer.State{Error: "decode"})
				}
			}
			replacement := second
			wantOpens := 2
			if mode == "background" {
				replacement = third
				wantOpens = 3
				if !second.closed {
					t.Fatal("filtered engine not closed before original fallback")
				}
			}
			if !first.closed || p.player != replacement || opens != wantOpens || !strings.Contains(read(p.opened.URL), "ad1.ts") {
				t.Fatal("missing original", opens)
			}
			first.notify(videoplayer.State{Error: "late"})
			replacement.notify(videoplayer.State{Ready: true, Duration: 420 * time.Second})
			if p.backgroundPaused {
				p.releaseAwake = func() {}
				s.resumeInterruptedPlayback(p)
			}
			if mode == "disablePaused" && (p.playRequested() || replacement.plays != 0) {
				t.Fatal("switching to the original resumed a paused player")
			}
			if replacement.seek != want {
				t.Fatalf("seek=%v want=%v", replacement.seek, want)
			}
			replacement.notify(videoplayer.State{Error: "again"})
			if opens != wantOpens || p.opened.Original() != nil {
				t.Fatal("retry loop")
			}
		})
	}
}

func TestAdClocks(t *testing.T) {
	plan := proxy.AdPlan{Original: 140 * time.Second, Playable: 120 * time.Second, Cuts: []proxy.AdCut{{Start: 0, End: 20 * time.Second, At: 0}}}
	eng := &testVideoEngine{}
	p := &playerState{player: eng, skipGlobalEnabled: true, skipMarker: store.SkipMarker{Enabled: true, IntroSec: 45}, ads: adPlayback{plan: plan}, vp: videoplayer.State{Ready: true, Playing: true, Position: time.Second, Duration: 120 * time.Second}}
	s := &shell{player: p}
	if !s.maybeApplyAutoSkip(p, p.vp, time.Now()) || eng.seek != 25*time.Second {
		t.Fatal("intro", eng.seek)
	}
	s.undoLastSkip(p)
	if eng.seek != time.Second {
		t.Fatal("undo", eng.seek)
	}
	p.vp.Position = 50 * time.Second
	s.markIntroEnd(p)
	if p.skipMarker.IntroSec != 70 {
		t.Fatal("stored intro", p.skipMarker)
	}
	p.vp.Position = 90 * time.Second
	s.markOutroStart(p)
	if p.skipMarker.OutroSec != 30 {
		t.Fatal("stored outro", p.skipMarker)
	}
	p.player = &mpvVideo{}
	s.pip.width = 320
	s.pip.active = true
	old := updatePiPTime
	defer func() { updatePiPTime = old }()
	var got, dur time.Duration
	updatePiPTime = func(_ uint64, position, duration time.Duration) { got, dur = position, duration }
	s.syncPiP(p)
	if got != 90*time.Second || dur != 120*time.Second {
		t.Fatal("PiP", got, dur)
	}
	p.dmOffset = 1
	p.dmSiteTrack = true
	if got, ok := p.danmakuTime(90 * time.Second); !ok || got != 111*time.Second {
		t.Fatal("site comments", got)
	}
	p.dmSiteTrack = false
	if got, ok := p.danmakuTime(90 * time.Second); !ok || got != 91*time.Second {
		t.Fatal("matched comments", got)
	}
	p.ads = adPlayback{restored: plan}
	if _, ok := p.danmakuTime(10 * time.Second); ok {
		t.Fatal("programme comments during insert")
	}
	if got, ok := p.danmakuTime(110 * time.Second); !ok || got != 91*time.Second {
		t.Fatal("restored comments", got)
	}
	p.vp.Position = 110 * time.Second
	if p.sourcePosition() != 90 || p.originalPosition() != 110 {
		t.Fatal("original after recovery")
	}
}

func TestAdLineSwitchFlushesOriginal(t *testing.T) {
	for _, mode := range []string{"manual", "automatic", "undo"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testShellWithStore(t)
			s.win = &mygo.Window{}
			e := testSiteEntry("fixture", "fixture")
			ref := playback.HistoryRef{Entry: e, VideoID: "synthetic", Line: "original", Episode: "same"}
			r := s.playback.NewRecorder(ref)
			r.Progress(220, 420, false) // last throttled disk write, just after the seam.
			p := &playerState{player: &testVideoEngine{}, recorder: r, startupTimeout: time.Hour,
				vp:     videoplayer.State{Ready: true, Playing: true, Position: 212 * time.Second, Duration: 400 * time.Second},
				ads:    adPlayback{plan: proxy.AdPlan{Original: 420 * time.Second, Playable: 400 * time.Second, Cuts: []proxy.AdCut{{Start: 200 * time.Second, End: 220 * time.Second, At: 200 * time.Second}}}},
				detail: catalog.Detail{Sources: []catalog.Source{{Name: "original", Episodes: []catalog.Episode{{Name: "same"}}}, {Name: "next", Episodes: []catalog.Episode{{Name: "same"}}}}},
			}
			s.player = p
			if !p.canRecordPosition() || p.originalPosition() != 232 || p.sourcePosition() != 212 {
				t.Fatal("incorrect setup")
			}

			switch mode {
			case "manual":
				s.selectPlayerLine(p, 1)
			case "automatic":
				s.selectPlayerLineKeepPosition(p, 1, p.sourcePosition())
			case "undo":
				p.failoverUndo = &failoverUndoState{lineIdx: 1, startPos: 212}
				s.revertFailover(p)
			}
			defer p.cancelStartupTimeout()
			defer p.cancel()
			if got := s.playback.SiteEpisodePosition(0, e.Site.Key, ref.VideoID, ref.Line, ref.Episode); got != 232 {
				t.Fatalf("old line %.0fs, want 232s", got)
			}
			if p.startPos != 212 || !p.contentStart || p.lineIdx != 1 {
				t.Fatalf("new line %d position %v", p.lineIdx, p.startPos)
			}
		})
	}
}

func TestAdTailAdvanceOnlyOnce(t *testing.T) {
	s, _ := testShellWithStore(t)
	s.win = &mygo.Window{}
	eng := &testVideoEngine{}
	p := &playerState{
		startupTimeout: time.Hour,
		ads:            adPlayback{plan: proxy.AdPlan{Original: 420 * time.Second, Playable: 400 * time.Second, Cuts: []proxy.AdCut{{Start: 400 * time.Second, End: 420 * time.Second, At: 400 * time.Second}}}},
		detail:         catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "one"}, {Name: "two"}, {Name: "three"}}}}},
	}
	s.player = p
	s.attachEngine(p, eng, false)
	gen := p.engineGeneration
	defer func() {
		p.cancelTailAdvance()
		p.cancelStartupTimeout()
		if p.cancel != nil {
			p.cancel()
		}
	}()
	eng.notify(videoplayer.State{Ready: true, Ended: true, Position: 400 * time.Second, Duration: 400 * time.Second})
	if p.epIdx != 0 || p.ads.tailTimer == nil || eng.closed {
		t.Fatal("old engine not held for replay")
	}
	s.finishTailReplay(p, gen)
	s.finishTailReplay(p, gen)
	if !eng.closed || p.epIdx != 1 || p.ads.tailTimer != nil || p.skipNotice != nil {
		t.Fatal("advance did not finish cleanly", p.epIdx)
	}
}

func TestAdToggleFlushesHistory(t *testing.T) {
	s, _ := testShellWithStore(t)
	s.win = &mygo.Window{}
	if err := s.svc.SetSetting(app.SettingSmartAds, false); err != nil {
		t.Fatal(err)
	}
	e := testSiteEntry("fixture", "fixture")
	ref := playback.HistoryRef{Entry: e, VideoID: "synthetic", Line: "cur", Episode: "one"}
	r := s.playback.NewRecorder(ref)
	r.Progress(220, 420, false)
	p := &playerState{player: &testVideoEngine{}, opened: &playback.Opened{SmartAdsEligible: true}, recorder: r, startupTimeout: time.Hour,
		vp:     videoplayer.State{Ready: true, Playing: true, Position: 232 * time.Second, Duration: 420 * time.Second},
		detail: catalog.Detail{Sources: []catalog.Source{{Name: "cur", Episodes: []catalog.Episode{{Name: "one"}}}}},
	}
	s.player = p
	if !p.canRecordPosition() {
		t.Fatal("initial position must be confirmed")
	}
	s.toggleSmartAds(p)
	defer p.cancelStartupTimeout()
	if p.cancel != nil {
		defer p.cancel()
	}
	if !s.svc.SmartAdsEnabled() || p.startPos != 232 {
		t.Fatal("toggle did not set up replacement", p.startPos)
	}
	if got := s.playback.SiteEpisodePosition(0, e.Site.Key, ref.VideoID, ref.Line, ref.Episode); got != 232 {
		t.Fatalf("toggle starts new request at 232s but only persisted %.0fs before destroying old engine", got)
	}
}

func TestAdTailSlider(t *testing.T) {
	for _, action := range []string{"commit", "cancel", "cancelBeforeDeadline", "pictureCommit", "pictureCancel"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testShellWithStore(t)
			s.win = &mygo.Window{}
			eng := &testVideoEngine{}
			p := &playerState{startupTimeout: time.Hour,
				ads:    adPlayback{plan: proxy.AdPlan{Original: 420 * time.Second, Playable: 400 * time.Second, Cuts: []proxy.AdCut{{Start: 400 * time.Second, End: 420 * time.Second, At: 400 * time.Second}}}},
				detail: catalog.Detail{Sources: []catalog.Source{{Episodes: []catalog.Episode{{Name: "old"}, {Name: "next"}}}}},
			}
			s.player = p
			s.attachEngine(p, eng, false)
			eng.notify(videoplayer.State{Ready: true, Ended: true, Position: 400 * time.Second, Duration: 400 * time.Second})
			defer func() {
				p.cancelTailAdvance()
				p.cancelStartupTimeout()
				if p.cancel != nil {
					p.cancel()
				}
			}()
			if p.ads.tailTimer == nil {
				t.Fatal("did not schedule the tail notice")
			}
			if strings.HasPrefix(action, "picture") {
				p.pictureInput = pictureGesture{mode: pictureScrub, target: 200 * time.Second}
				s.finishTailReplay(p, p.engineGeneration)
				if eng.closed {
					t.Fatal("interrupted picture scrub")
				}
				commit := action == "pictureCommit"
				p.finishPictureGesture(time.Now(), eng, commit)
				if p.ads.tailTimer != nil || (commit && (eng.closed || eng.seeks != 1)) || (!commit && (!eng.closed || eng.seeks != 0)) {
					t.Fatal("wrong auto-next after picture scrub", eng.closed, eng.seeks)
				}
				return
			}
			tt := ui.NewTester(func() {
				s.playerSeek(p)
				// Tester advances its own clock, separate from the engine callback.
				now := ui.Current().Now()
				p.skipNotice.expiresAt = now.Add(skipNoticeDuration)
				s.stageActionToast(p, false, now)
			}, 390, 240)
			r, ok := tt.Find("播放进度")
			if !ok {
				t.Fatal("no slider")
			}
			at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
			tt.FingerDown(at)
			if !p.seekDragging || eng.seeks != 0 {
				t.Fatal("not dragging", p.seekDragging, eng.seeks)
			}

			gen := p.engineGeneration
			if _, ok := tt.Find("回看原版"); !ok {
				t.Fatal("missing replay action")
			}
			if action == "cancelBeforeDeadline" {
				tt.FingerCancel()
				if p.ads.tailTimer == nil || eng.closed {
					t.Fatal("cancel lost original deadline")
				}
			} else {
				tt.Advance(skipNoticeDuration + time.Second)
				if _, ok := tt.Find("回看原版"); ok || !p.seekDragging {
					t.Fatal("expired action still visible or drag lost")
				}
				s.finishTailReplay(p, gen)
				if p.epIdx != 0 || eng.closed {
					t.Fatal("auto-next interrupted drag")
				}
				if action == "commit" {
					tt.FingerUp(at)
				} else {
					tt.FingerCancel()
				}
				if p.ads.tailTimer != nil {
					t.Fatal("deadline left pending")
				}
			}
			s.finishTailReplay(p, gen)
			if action == "commit" {
				if eng.seeks != 1 || eng.closed || p.epIdx != 0 {
					t.Fatal("seek failed to supersede deadline", eng.seeks, p.epIdx)
				}
			} else if !eng.closed || p.epIdx != 1 || eng.seeks != 0 {
				t.Fatal("cancel failed to resume auto-next", p.epIdx, eng.seeks)
			}
		})
	}
}

func TestAdRangeOnlyPlayback(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "film.mp4", time.Time{}, strings.NewReader(strings.Repeat("x", 256)))
	}))
	defer up.Close()
	s, _ := testShellWithStore(t)
	entry := library.Entry{Site: config.Site{Key: "fixture", Kind: config.KindJSON, API: up.URL}}
	o, err := s.playback.OpenEpisode(t.Context(), playback.EpisodeRequest{Platform: "ios", Entry: entry, Episode: catalog.Episode{ID: up.URL + "/film.mp4"}})
	if err != nil {
		t.Fatal(err)
	}
	s.win = &mygo.Window{}
	eng := &testVideoEngine{}
	p := &playerState{opened: o, ads: adPlayback{pending: true}, startPos: 40}
	s.player = p
	defer s.teardownEngine(p)
	s.attachEngine(p, eng, false)
	for _, part := range []struct {
		header string
		size   int
	}{{"bytes=0-1", 2}, {"bytes=2-127", 126}} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, o.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", part.header)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || len(body) != part.size || resp.StatusCode != http.StatusPartialContent {
			t.Fatal("range failed", err, len(body), resp.StatusCode)
		}
	}
	if _, ready := o.AdPlan(); ready {
		t.Fatal("partial alone decided the timeline")
	}
	eng.notify(videoplayer.State{Ready: true, Duration: 400 * time.Second})
	if plan, ready := o.AdPlan(); !ready || len(plan.Cuts) != 0 || p.ads.pending || eng.seeks != 1 {
		t.Fatal("range-only playback could not resume", ready, eng.seeks)
	}
}

func TestEpisodeClockSplice(t *testing.T) {
	var c episodeClock
	state := func(n int) videoplayer.State {
		return videoplayer.State{Ready: true, Playing: true, Position: time.Duration(n) * time.Second, Duration: 2787 * time.Second}
	}
	prev := state(355)
	for _, v := range [][2]int{{0, 355}, {3, 358}, {19, 374}, {375, 375}, {376, 376}} {
		st := state(v[0])
		c.normalize(prev, &st)
		if st.Position != state(v[1]).Position {
			t.Fatalf("got %v at %d", st.Position, v[0])
		}
		prev = st
	}
	c.seek(0)
	for _, n := range []int{376, 0, 1, 10} {
		st := state(n)
		c.normalize(prev, &st)
		if st.Position != state(n).Position {
			t.Fatal("explicit rewind blocked")
		}
		prev = st
	}
}

func TestEpisodeClockManualSeek(t *testing.T) {
	eng := &testVideoEngine{}
	p := &playerState{opened: &playback.Opened{SmartAdsEligible: true}, releaseAwake: func() {}}
	s := &shell{player: p}
	s.attachEngine(p, eng, true)
	defer s.teardownEngine(p)
	report := func(sec int) {
		eng.notify(videoplayer.State{Ready: true, Playing: true, Duration: 600 * time.Second, Position: time.Duration(sec) * time.Second})
	}
	report(355)
	p.seekPlayback(eng, 30*time.Second)
	report(355) // stale report before the seek takes effect
	report(0)
	if p.canRecordPosition() && p.originalPosition() == 0 {
		t.Fatal("transient zero can overwrite history")
	}
	report(30)
	if eng.seeks != 1 || p.seekPos != 30 || !p.canRecordPosition() || p.originalPosition() != 30 {
		t.Fatalf("seek count=%d slider=%v history=%v", eng.seeks, p.seekPos, p.originalPosition())
	}
}

func TestEpisodeClockLongReset(t *testing.T) {
	var c episodeClock
	prev := videoplayer.State{Ready: true, Playing: true, Position: 355 * time.Second, Duration: 1200 * time.Second}
	for sec := 0; sec <= 360; sec++ {
		st := prev
		st.Position = time.Duration(sec) * time.Second
		c.normalize(prev, &st)
		if want := time.Duration(355+sec) * time.Second; st.Position != want {
			t.Fatalf("decoder=%ds position=%v want %v", sec, st.Position, want)
		}
		prev = st
	}
	st := prev
	st.Position = 716 * time.Second
	c.normalize(prev, &st)
	if st.Position != 716*time.Second {
		t.Fatalf("offset still applied after clock recovery: %v", st.Position)
	}
}

func TestEpisodeClockRecoverBeforeOffsetPlusElapsed(t *testing.T) {
	for _, resumeSec := range []int{356, 370} {
		t.Run(fmt.Sprintf("resume_%d", resumeSec), func(t *testing.T) {
			var c episodeClock
			state := func(n int) videoplayer.State {
				return videoplayer.State{Ready: true, Playing: true, Position: time.Duration(n) * time.Second, Duration: 2787 * time.Second}
			}
			prev := state(355)
			for sec := 0; sec <= 20; sec++ {
				st := state(sec)
				c.normalize(prev, &st)
				if want := time.Duration(355+sec) * time.Second; st.Position != want {
					t.Fatalf("decoder=%ds position=%v want %v", sec, st.Position, want)
				}
				prev = st
			}
			st := state(resumeSec)
			c.normalize(prev, &st)
			if st.Position != time.Duration(resumeSec)*time.Second || c.offset != 0 {
				t.Fatalf("resume=%ds got %v offset=%v", resumeSec, st.Position, c.offset)
			}
			next := state(resumeSec + 1)
			c.normalize(st, &next)
			if next.Position != time.Duration(resumeSec+1)*time.Second {
				t.Fatalf("after recovery got %v", next.Position)
			}
		})
	}
}

func TestEpisodeClockSeekKeyframeToleranceAndSplice(t *testing.T) {
	state := func(n int) videoplayer.State {
		return videoplayer.State{Ready: true, Playing: true, Position: time.Duration(n) * time.Second, Duration: 2787 * time.Second}
	}

	t.Run("keyframe_landing_then_splice", func(t *testing.T) {
		var c episodeClock
		prev := state(100)
		c.seek(350 * time.Second)
		landed := state(354)
		c.normalize(prev, &landed)
		if !c.seekUntil.IsZero() || landed.Position != 354*time.Second {
			t.Fatalf("keyframe landing did not clear seek guard: until=%v pos=%v", c.seekUntil, landed.Position)
		}
		prev = landed
		for sec := 0; sec <= 19; sec++ {
			st := state(sec)
			c.normalize(prev, &st)
			if want := time.Duration(354+sec) * time.Second; st.Position != want {
				t.Fatalf("splice decoder=%ds got %v want %v", sec, st.Position, want)
			}
			prev = st
		}
		back := state(374)
		c.normalize(prev, &back)
		if back.Position != 374*time.Second || c.offset != 0 {
			t.Fatalf("did not rejoin main clock: pos=%v offset=%v", back.Position, c.offset)
		}
	})

	t.Run("seek_into_relative_clock", func(t *testing.T) {
		var c episodeClock
		prev := state(360)
		c.seek(360 * time.Second)
		for sec := 0; sec <= 10; sec++ {
			st := state(sec)
			c.normalize(prev, &st)
			if st.Position < 360*time.Second {
				t.Fatalf("decoder=%ds penetrated seek guard to %v", sec, st.Position)
			}
			prev = st
		}
		if c.offset != 360*time.Second || prev.Position != 370*time.Second {
			t.Fatalf("expected relative clock offset=360s pos=370s, got offset=%v pos=%v", c.offset, prev.Position)
		}
	})
}

func TestAdToggleWhileOpening(t *testing.T) {
	s, _ := testShellWithStore(t)
	s.win = &mygo.Window{}
	p := &playerState{
		opening:        true,
		smartAds:       true,
		openGeneration: 1,
		startupTimeout: time.Hour,
		detail:         catalog.Detail{Sources: []catalog.Source{{Name: "cur", Episodes: []catalog.Episode{{Name: "one"}}}}},
	}
	s.player = p
	s.toggleSmartAds(p)
	defer p.cancelStartupTimeout()
	if p.cancel != nil {
		defer p.cancel()
	}
	if p.smartAds || s.svc.SmartAdsEnabled() {
		t.Fatal("toggle did not disable smart ads")
	}
	if p.openGeneration != 2 || p.contentStart || p.startPos != 0 {
		t.Fatalf("expected restarted opening request: gen=%d contentStart=%t startPos=%v", p.openGeneration, p.contentStart, p.startPos)
	}
}

func TestApplyPlayerSourceKeepingUnmatchedEpisode(t *testing.T) {
	s, _ := testShellWithStore(t)
	ctx := t.Context()
	p := &playerState{episodeCtx: ctx}
	s.player = p
	detail := catalog.Detail{Sources: []catalog.Source{{
		Name:     "main",
		Episodes: []catalog.Episode{{Name: "ep1"}, {Name: "ep2"}},
	}}}
	if !s.applyPlayerSourceKeeping(p, ctx, detail, nil, "main", "missing", 120) {
		t.Fatal("expected apply success")
	}
	if p.lineIdx != 0 || p.epIdx != 0 || p.startPos != 0 || p.contentStart {
		t.Fatalf("unmatched episode polluted contentStart: line=%d ep=%d startPos=%v contentStart=%t", p.lineIdx, p.epIdx, p.startPos, p.contentStart)
	}
}
