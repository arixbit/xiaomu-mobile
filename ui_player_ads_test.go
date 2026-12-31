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
	"github.com/arixbit/xiaomu-mobile/internal/mediaserver"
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

func TestEpisodeClockNudgeRewind(t *testing.T) {
	newEngine := func(t *testing.T) (*playerState, *testVideoEngine, func(int)) {
		t.Helper()
		eng := &testVideoEngine{}
		p := &playerState{opened: &playback.Opened{SmartAdsEligible: true}, releaseAwake: func() {}}
		s := &shell{player: p}
		s.attachEngine(p, eng, true)
		t.Cleanup(func() { s.teardownEngine(p) })
		report := func(n int) {
			eng.notify(videoplayer.State{Ready: true, Playing: true, Duration: 1200 * time.Second, Position: time.Duration(n) * time.Second})
		}
		return p, eng, report
	}

	t.Run("rewind_10s_ignores_stale_old_position", func(t *testing.T) {
		p, eng, report := newEngine(t)
		s := &shell{player: p}
		report(355)
		s.nudgePlayback(p, -playerNudgeStep)
		report(355)
		report(0)
		report(345)
		if eng.seek != 345*time.Second || p.seekPos != 345 || p.originalPosition() != 345 || !p.canRecordPosition() {
			t.Fatalf("sent=%v slider=%v history=%v recordable=%t", eng.seek, p.seekPos, p.originalPosition(), p.canRecordPosition())
		}
	})

	t.Run("forward_10s_ignores_advancing_old_position", func(t *testing.T) {
		p, eng, report := newEngine(t)
		s := &shell{player: p}
		report(355)
		s.nudgePlayback(p, playerNudgeStep)
		report(355)
		report(356)
		report(0)
		report(365)
		if eng.seek != 365*time.Second || p.seekPos != 365 || p.originalPosition() != 365 || !p.canRecordPosition() {
			t.Fatalf("sent=%v slider=%v history=%v recordable=%t", eng.seek, p.seekPos, p.originalPosition(), p.canRecordPosition())
		}
	})

	t.Run("rewind_10s_keyframe_landing", func(t *testing.T) {
		p, _, report := newEngine(t)
		s := &shell{player: p}
		report(355)
		s.nudgePlayback(p, -playerNudgeStep)
		report(355)
		report(0)
		report(342)
		if p.seekPos != 342 || !p.ads.clock.seekUntil.IsZero() {
			t.Fatalf("slider=%v seekUntil=%v", p.seekPos, p.ads.clock.seekUntil)
		}
	})
}

func TestAdAcceptedPlaylistCompletesReady(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n")
		for i := 1; i <= 40; i++ {
			fmt.Fprintf(w, "#EXTINF:10,\nshow/ep%d.ts\n", i)
		}
		fmt.Fprint(w, "#EXT-X-ENDLIST\n")
	}))
	defer up.Close()
	s, st := testShellWithStore(t)
	entry := library.Entry{Site: config.Site{Key: "fixture", Kind: config.KindJSON, API: up.URL}}
	o, err := s.playback.OpenEpisode(t.Context(), playback.EpisodeRequest{Platform: "ios", Entry: entry, Episode: catalog.Episode{ID: up.URL + "/resource.mp4"}})
	if err != nil {
		t.Fatal(err)
	}
	if !o.SmartAdsEligible {
		t.Fatal("ineligible")
	}
	s.win = &mygo.Window{}
	eng := &testVideoEngine{}
	ref := playback.HistoryRef{Entry: entry, Name: "测试", VideoID: "accepted", Episode: "1"}
	p := &playerState{
		opened:         o,
		ads:            adPlayback{pending: true},
		startPos:       40,
		openGeneration: 1,
		startupTimeout: time.Hour,
		recorder:       s.playback.NewRecorder(ref),
		releaseAwake:   func() {},
	}
	s.player = p
	defer s.teardownEngine(p)
	s.armStartupTimeout(p, p.openGeneration)
	s.attachEngine(p, eng, true)
	res, err := http.Get(o.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(b), "#EXT-X-ENDLIST") {
		t.Fatalf("invalid playlist status=%d err=%v", res.StatusCode, err)
	}
	for _, n := range []int{0, 1, 2, 3} {
		eng.notify(videoplayer.State{Ready: true, Playing: true, Duration: 400 * time.Second, Position: time.Duration(n) * time.Second})
	}
	if p.ads.pending || !p.vp.Ready || eng.seeks != 1 || eng.seek != 40*time.Second || p.failoverTimer != nil {
		t.Fatalf("status=%d pending=%t ready=%t seeks=%d seek=%v timer=%v", res.StatusCode, p.ads.pending, p.vp.Ready, eng.seeks, eng.seek, p.failoverTimer)
	}
	eng.notify(videoplayer.State{Ready: true, Playing: true, Duration: 400 * time.Second, Position: 40 * time.Second})
	if !p.canRecordPosition() {
		t.Fatal("expected position to be recordable after resume seek")
	}
	rows, err := st.ListHistory(store.HistoryKindSite, 0)
	if err != nil || len(rows) != 1 || rows[0].Position != 40 || rows[0].Duration != 400 {
		t.Fatalf("history=%v err=%v", rows, err)
	}
}

func TestEpisodeClockSparseRelativeCallbacks(t *testing.T) {
	t.Run("sparse_ticks_stay_relative_then_rejoin_main", func(t *testing.T) {
		var c episodeClock
		prev := videoplayer.State{Ready: true, Playing: true, Position: 355 * time.Second, Duration: 1200 * time.Second}
		for sec := 0; sec <= 360; sec++ {
			st := prev
			st.Position = time.Duration(sec) * time.Second
			c.normalize(prev, &st)
			if want := time.Duration(355+sec) * time.Second; st.Position != want {
				t.Fatalf("early error at %ds: %v", sec, st.Position)
			}
			prev = st
		}
		st := prev
		st.Position = 375 * time.Second
		c.normalize(prev, &st)
		if st.Position != 730*time.Second {
			t.Fatalf("decoder 360 to 375: got %v, want 730s", st.Position)
		}
		prev = st
		st.Position = 405 * time.Second
		c.normalize(prev, &st)
		if st.Position != 760*time.Second {
			t.Fatalf("decoder 375 to 405: got %v, want 760s", st.Position)
		}
		prev = st
		st.Position = 761 * time.Second
		c.normalize(prev, &st)
		if st.Position != 761*time.Second || c.offset != 0 {
			t.Fatalf("expected rejoin at 761s offset=0, got %v offset=%v", st.Position, c.offset)
		}
	})

	t.Run("second_reset_after_long_relative_clock", func(t *testing.T) {
		var c episodeClock
		prev := videoplayer.State{Ready: true, Playing: true, Position: 355 * time.Second, Duration: 1200 * time.Second}
		for sec := 0; sec <= 100; sec++ {
			st := prev
			st.Position = time.Duration(sec) * time.Second
			c.normalize(prev, &st)
			prev = st
		}
		if prev.Position != 455*time.Second {
			t.Fatalf("before second reset got %v, want 455s", prev.Position)
		}
		for sec := 0; sec <= 10; sec++ {
			st := prev
			st.Position = time.Duration(sec) * time.Second
			c.normalize(prev, &st)
			prev = st
		}
		if c.offset != 455*time.Second || prev.Position != 465*time.Second {
			t.Fatalf("second reset offset=%v pos=%v, want offset=455s pos=465s", c.offset, prev.Position)
		}
	})
}

func TestAdPausedOriginalManualPlayStartupTimeout(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n")
		for i := 1; i <= 40; i++ {
			if i == 21 {
				fmt.Fprint(w, "#EXT-X-CUE-OUT:20\n#EXTINF:10,\ninsert/ad1.ts\n#EXTINF:10,\ninsert/ad2.ts\n#EXT-X-CUE-IN\n")
			}
			fmt.Fprintf(w, "#EXTINF:10,\nshow/ep%d.ts\n", i)
		}
		fmt.Fprint(w, "#EXT-X-ENDLIST\n")
	}))
	defer up.Close()
	s, _ := testShellWithStore(t)
	entry := library.Entry{Site: config.Site{Key: "fixture", Kind: config.KindJSON, API: up.URL}}
	o, err := s.playback.OpenEpisode(t.Context(), playback.EpisodeRequest{Platform: "ios", Entry: entry, Episode: catalog.Episode{ID: up.URL + "/v.m3u8"}})
	if err != nil {
		t.Fatal(err)
	}
	p := &playerState{
		releaseAwake:   func() {},
		openGeneration: 1,
		smartAds:       true,
		startupTimeout: time.Hour,
		detail:         catalog.Detail{Sources: []catalog.Source{{Name: "fixture", Episodes: []catalog.Episode{{Name: "ep1"}, {Name: "ep2"}}}}},
	}
	s.player = p
	s.win = &mygo.Window{}
	defer s.teardownEngine(p)
	old := openPlayerVideo
	defer func() { openPlayerVideo = old }()
	first, second := &testVideoEngine{}, &testVideoEngine{}
	opens := 0
	openPlayerVideo = func(_ *mygo.Window, u string, autoplay, _ bool) (videoEngine, error) {
		opens++
		if opens == 1 {
			return first, nil
		}
		if autoplay {
			t.Fatal("paused original switch should not autoplay")
		}
		return second, nil
	}
	if !s.applyOpenedEpisode(p, o, 210) {
		t.Fatal(p.openErr)
	}
	res, err := http.Get(o.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || strings.Contains(string(body), "ad1.ts") {
		t.Fatalf("expected filtered playlist, err=%v", err)
	}
	ready := videoplayer.State{Ready: true, Playing: true, Duration: 400 * time.Second}
	first.notify(ready)
	ready.Position = 202 * time.Second
	first.notify(ready)
	s.togglePlay(p)
	ready.Playing = false
	first.notify(ready)

	s.toggleSmartAds(p)
	if p.player != second || p.playRequested() || p.failoverTimer != nil {
		t.Fatalf("after paused switch: sameEngine=%t playRequested=%t timer=%v", p.player == second, p.playRequested(), p.failoverTimer)
	}
	s.handleStartupTimeout(p, p.openGeneration, p.failoverToken)
	if p.openErr != "" || p.player != second {
		t.Fatalf("timeout fired while paused: openErr=%q sameEngine=%t", p.openErr, p.player == second)
	}

	p.releaseAwake = func() {}
	s.togglePlay(p)
	if !p.playRequested() || p.vp.Ready || p.failoverTimer == nil {
		t.Fatalf("manual play before ready missing timeout: playRequested=%t ready=%t timer=%v", p.playRequested(), p.vp.Ready, p.failoverTimer)
	}
	oldGen, oldToken := p.openGeneration, p.failoverToken

	s.togglePlay(p)
	if p.failoverTimer != nil {
		t.Fatal("pause before ready should cancel startup timeout")
	}

	p.releaseAwake = func() {}
	s.togglePlay(p)
	if p.failoverTimer == nil {
		t.Fatal("resume before ready should re-arm startup timeout")
	}
	second.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second})
	if p.failoverTimer != nil {
		t.Fatal("ready should cancel startup timeout")
	}
	s.handleStartupTimeout(p, oldGen, oldToken)
	if p.openErr != "" || p.player != second {
		t.Fatal("stale startup timeout affected active session")
	}

	p.vp.Ready = false
	s.armStartupTimeout(p, p.openGeneration)
	if p.failoverTimer == nil {
		t.Fatal("expected armed timer before teardown")
	}
	s.switchPlayerEpisode(1)
	if p.cancel != nil {
		defer p.cancel()
	}
	s.teardownEngine(p)
	if p.failoverTimer != nil {
		t.Fatal("teardown should cancel startup timeout")
	}
}

func TestAdTailReplayNotCutByAutoOutroSkip(t *testing.T) {
	run := func(t *testing.T, cutAt int) (*shell, *playerState, *testVideoEngine) {
		t.Helper()
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n")
			for i := 1; i <= 41; i++ {
				if i == cutAt {
					fmt.Fprint(w, "#EXT-X-CUE-OUT:20\n#EXTINF:10,\ninsert/ad1.ts\n#EXTINF:10,\ninsert/ad2.ts\n#EXT-X-CUE-IN\n")
				}
				if i > 40 {
					break
				}
				fmt.Fprintf(w, "#EXTINF:10,\nshow/ep%d.ts\n", i)
			}
			fmt.Fprint(w, "#EXT-X-ENDLIST\n")
		}))
		t.Cleanup(up.Close)
		s, _ := testShellWithStore(t)
		entry := library.Entry{Site: config.Site{Key: "fixture", Kind: config.KindJSON, API: up.URL}}
		o, err := s.playback.OpenEpisode(t.Context(), playback.EpisodeRequest{Platform: "ios", Entry: entry, Episode: catalog.Episode{ID: up.URL + "/v.m3u8"}})
		if err != nil {
			t.Fatal(err)
		}
		p := &playerState{
			releaseAwake:      func() {},
			openGeneration:    1,
			smartAds:          true,
			startupTimeout:    time.Hour,
			skipGlobalEnabled: true,
			skipMarker:        store.SkipMarker{Enabled: true, OutroSec: 10},
			detail:            catalog.Detail{Sources: []catalog.Source{{Name: "fixture", Episodes: []catalog.Episode{{Name: "first"}, {Name: "second"}}}}},
		}
		s.player = p
		s.win = &mygo.Window{}
		t.Cleanup(func() { s.teardownEngine(p) })
		old := openPlayerVideo
		t.Cleanup(func() { openPlayerVideo = old })
		first, second := &testVideoEngine{}, &testVideoEngine{}
		opens := 0
		openPlayerVideo = func(_ *mygo.Window, u string, autoplay, _ bool) (videoEngine, error) {
			opens++
			if opens == 1 {
				return first, nil
			}
			return second, nil
		}
		if !s.applyOpenedEpisode(p, o, 0) {
			t.Fatal(p.openErr)
		}
		res, err := http.Get(o.URL)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || strings.Contains(string(body), "ad1.ts") {
			t.Fatalf("expected filtered playlist, err=%v", err)
		}
		ready := videoplayer.State{Ready: true, Playing: true, Duration: 400 * time.Second}
		first.notify(ready)
		if cutAt == 41 {
			ready.Position = 390 * time.Second
			first.notify(ready)
			ready.Ended, ready.Playing, ready.Position = true, false, 400*time.Second
			first.notify(ready)
		} else {
			ready.Position = 202 * time.Second
			first.notify(ready)
		}
		if p.skipNotice == nil || p.skipNotice.actionLabel != "回看原版" {
			t.Fatalf("missing replay notice: %+v", p.skipNotice)
		}
		p.releaseAwake = func() {}
		generation := p.engineGeneration
		tt := ui.NewTester(func() { s.stageActionToast(p, false, ui.Current().Now()) }, 390, 240)
		if err := tt.Click("回看原版"); err != nil {
			t.Fatal(err)
		}
		if cutAt == 41 {
			s.finishTailReplay(p, generation)
		}
		if p.epIdx != 0 || p.ads.tailTimer != nil {
			t.Fatalf("epIdx=%d tailTimer=%v", p.epIdx, p.ads.tailTimer)
		}
		return s, p, second
	}

	t.Run("tail_ad_replay_completes_last_10s", func(t *testing.T) {
		_, p, second := run(t, 41)
		defer func() {
			p.cancelStartupTimeout()
			if p.cancel != nil {
				p.cancel()
			}
		}()
		p.releaseAwake = func() {}
		second.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second, Position: 400 * time.Second})
		second.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second, Position: 410 * time.Second})
		second.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second, Position: 418 * time.Second})
		if p.epIdx != 0 || !p.skipOutroDone {
			t.Fatalf("replay of [400,420) truncated: epIdx=%d skipOutroDone=%t", p.epIdx, p.skipOutroDone)
		}
	})

	t.Run("mid_ad_replay_keeps_auto_outro_skip", func(t *testing.T) {
		_, p, second := run(t, 21)
		defer func() {
			p.cancelStartupTimeout()
			if p.cancel != nil {
				p.cancel()
			}
		}()
		p.releaseAwake = func() {}
		second.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second, Position: 200 * time.Second})
		second.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second, Position: 220 * time.Second})
		if p.epIdx != 0 || p.skipOutroDone {
			t.Fatalf("mid replay should keep outro skip enabled: epIdx=%d skipOutroDone=%t", p.epIdx, p.skipOutroDone)
		}
		second.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second, Position: 410 * time.Second})
		if p.epIdx != 1 {
			t.Fatalf("expected auto outro skip to advance to epIdx=1, got %d", p.epIdx)
		}
	})
}

func TestEpisodeClockMainRecoveryAfterLongRelative(t *testing.T) {
	for _, at := range []int{20, 60, 61, 75, 90, 150} {
		t.Run(fmt.Sprintf("raw_%d", at), func(t *testing.T) {
			var c episodeClock
			st := videoplayer.State{Ready: true, Playing: true, Duration: 1200 * time.Second, Position: 355 * time.Second}
			report := func(n int) {
				prev := st
				st.Position = time.Duration(n) * time.Second
				c.normalize(prev, &st)
			}
			for n := 0; n <= at; n++ {
				report(n)
			}
			if st.Position != time.Duration(355+at)*time.Second {
				t.Fatalf("before recovery got %v, want %ds", st.Position, 355+at)
			}
			// Main clock resumes three seconds behind the last extrapolated tick.
			back := 355 + at - 3
			report(back)
			got := st.Position
			report(back + 1)
			if got != time.Duration(back)*time.Second || st.Position != time.Duration(back+1)*time.Second || c.offset != 0 {
				t.Fatalf("after raw=%d (normalized=%d), main %d,%d became %v,%v offset=%v", at, 355+at, back, back+1, got, st.Position, c.offset)
			}
		})
	}

	t.Run("slider_danmaku_history_and_resume_store", func(t *testing.T) {
		s, _ := testShellWithStore(t)
		s.win = &mygo.Window{}
		eng := &testVideoEngine{}
		ref := playback.HistoryRef{Entry: testSiteEntry("fixture", "fixture"), VideoID: "clock", Line: "cur", Episode: "one"}
		p := &playerState{opened: &playback.Opened{SmartAdsEligible: true}, recorder: s.playback.NewRecorder(ref), releaseAwake: func() {}}
		s.player = p
		s.attachEngine(p, eng, true)
		report := func(sec int) {
			eng.notify(videoplayer.State{Ready: true, Playing: true, Duration: 1200 * time.Second, Position: time.Duration(sec) * time.Second})
		}
		report(355)
		for sec := 0; sec <= 61; sec++ {
			report(sec)
		}
		if p.seekPos != 416 || p.originalPosition() != 416 {
			t.Fatalf("after splice slider=%.0f orig=%.0f, want 416", p.seekPos, p.originalPosition())
		}
		report(413)
		report(414)
		dmPos, dmOK := p.danmakuTime(p.estimatedMediaPosition(time.Now()))
		if p.seekPos != 414 || p.originalPosition() != 414 || !dmOK || dmPos < 414*time.Second || dmPos > 416*time.Second {
			t.Fatalf("after recovery slider=%.0f orig=%.0f dmPos=%v dmOK=%t", p.seekPos, p.originalPosition(), dmPos, dmOK)
		}
		s.teardownEngine(p)
		if pos := s.playback.SiteEpisodePosition(0, ref.Entry.Site.Key, ref.VideoID, ref.Line, ref.Episode); pos != 414 {
			t.Fatalf("persisted resume %.0f, want 414", pos)
		}
	})
}

func TestEpisodeClockSeekLifecycle(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int))
	}{
		{
			name: "exact",
			run: func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int)) {
				s.nudgePlayback(p, -playerNudgeStep)
				report(355)
				report(0)
				report(345)
				if eng.seek != 345*time.Second || p.seekPos != 345 || p.originalPosition() != 345 || !p.canRecordPosition() {
					t.Fatalf("seek=%v slider=%.0f history=%.0f recordable=%t", eng.seek, p.seekPos, p.originalPosition(), p.canRecordPosition())
				}
			},
		},
		{
			name: "preparing",
			run: func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int)) {
				s.nudgePlayback(p, -playerNudgeStep)
				eng.notify(videoplayer.State{})
				if p.seekPos != 345 {
					t.Fatalf("unready callback clobbered slider to %.0f", p.seekPos)
				}
				report(355)
				report(0)
				report(345)
				if eng.seek != 345*time.Second || p.seekPos != 345 || p.originalPosition() != 345 || !p.canRecordPosition() {
					t.Fatalf("seek=%v slider=%.0f history=%.0f recordable=%t", eng.seek, p.seekPos, p.originalPosition(), p.canRecordPosition())
				}
			},
		},
		{
			name: "short_slider",
			run: func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int)) {
				p.seekPlayback(eng, 354*time.Second)
				report(355)
				report(0)
				report(354)
				if p.seekPos != 354 || p.originalPosition() != 354 || !p.canRecordPosition() {
					t.Fatalf("slider=%.0f history=%.0f recordable=%t", p.seekPos, p.originalPosition(), p.canRecordPosition())
				}
			},
		},
		{
			name: "keyframe_splice_direct",
			run: func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int)) {
				s.nudgePlayback(p, -playerNudgeStep)
				report(350)
				for sec := 0; sec <= 7; sec++ {
					report(sec)
				}
				if p.seekPos != 357 || p.originalPosition() != 357 || !p.canRecordPosition() {
					t.Fatalf("slider=%.0f history=%.0f recordable=%t, want 357", p.seekPos, p.originalPosition(), p.canRecordPosition())
				}
			},
		},
		{
			name: "keyframe_splice_after_stale_zero",
			run: func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int)) {
				s.nudgePlayback(p, -playerNudgeStep)
				report(355)
				report(0)
				report(350)
				for sec := 0; sec <= 7; sec++ {
					report(sec)
				}
				if p.seekPos != 357 || p.originalPosition() != 357 || !p.canRecordPosition() {
					t.Fatalf("slider=%.0f history=%.0f recordable=%t, want 357", p.seekPos, p.originalPosition(), p.canRecordPosition())
				}
			},
		},
		{
			name: "consecutive_forward_nudge_with_stale_tick",
			run: func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int)) {
				s.nudgePlayback(p, playerNudgeStep)
				report(356)
				s.nudgePlayback(p, playerNudgeStep)
				if eng.seek != 375*time.Second || p.seekPos != 375 {
					t.Fatalf("after two +10s clicks with stale tick 356: seek=%v slider=%.0f, want 375", eng.seek, p.seekPos)
				}
			},
		},
		{
			name: "consecutive_nudge_across_unready",
			run: func(t *testing.T, s *shell, p *playerState, eng *testVideoEngine, report func(int)) {
				s.nudgePlayback(p, playerNudgeStep)
				eng.notify(videoplayer.State{})
				s.nudgePlayback(p, playerNudgeStep)
				if eng.seek != 375*time.Second || p.seekPos != 375 {
					t.Fatalf("after two +10s clicks across unready: seek=%v slider=%.0f, want 375", eng.seek, p.seekPos)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := &testVideoEngine{}
			p := &playerState{opened: &playback.Opened{SmartAdsEligible: true}, releaseAwake: func() {}}
			s := &shell{player: p}
			s.attachEngine(p, eng, true)
			defer s.teardownEngine(p)
			report := func(n int) {
				eng.notify(videoplayer.State{Ready: true, Playing: true, Duration: 1200 * time.Second, Position: time.Duration(n) * time.Second})
			}
			report(355)
			tc.run(t, s, p, eng, report)
		})
	}
}

func TestAdResumeByRateStartupTimeout(t *testing.T) {
	newPaused := func(t *testing.T) (*shell, *playerState, *testVideoEngine) {
		t.Helper()
		eng := &testVideoEngine{}
		p := &playerState{
			opened:         &playback.Opened{SmartAdsEligible: true},
			openGeneration: 1,
			startupTimeout: time.Hour,
			rate:           1,
			releaseAwake:   func() {},
		}
		s := &shell{win: &mygo.Window{}, player: p}
		s.armStartupTimeout(p, p.openGeneration)
		s.attachEngine(p, eng, true)
		t.Cleanup(func() { s.teardownEngine(p) })
		if p.failoverTimer == nil {
			t.Fatal("initial timer missing")
		}
		s.togglePlay(p)
		if p.playRequested() || p.failoverTimer != nil {
			t.Fatalf("pause failed: playRequested=%t timer=%v", p.playRequested(), p.failoverTimer)
		}
		return s, p, eng
	}

	t.Run("portrait_settings_rate_click_arms_once_and_cancels_on_ready", func(t *testing.T) {
		s, p, eng := newPaused(t)
		tt := ui.NewTester(func() { s.portraitSettingsPane(p) }, 390, 400)
		if err := tt.Click("1.5x"); err != nil {
			t.Fatal(err)
		}
		if !p.playRequested() || p.vp.Ready || p.failoverTimer == nil {
			t.Fatalf("rate=%.1f play=%t ready=%t hasTimer=%t", p.rate, p.playRequested(), p.vp.Ready, p.failoverTimer != nil)
		}
		firstTimer, firstGen, firstToken := p.failoverTimer, p.openGeneration, p.failoverToken
		if err := tt.Click("2.0x"); err != nil {
			t.Fatal(err)
		}
		if p.failoverTimer != firstTimer || p.failoverToken != firstToken {
			t.Fatal("changing rate while already awaiting startup replaced timer")
		}
		p.releaseAwake = func() {}
		eng.notify(videoplayer.State{Ready: true, Playing: true, Duration: 420 * time.Second})
		if p.failoverTimer != nil {
			t.Fatal("ready did not cancel startup timeout")
		}
		if err := tt.Click("1.0x"); err != nil {
			t.Fatal(err)
		}
		if p.failoverTimer != nil {
			t.Fatal("changing rate after ready should not re-arm startup timeout")
		}
		s.handleStartupTimeout(p, firstGen, firstToken)
		if p.openErr != "" || p.player != eng {
			t.Fatalf("stale timeout affected active session: err=%q", p.openErr)
		}
	})

	t.Run("landscape_cycle_and_speed_panel_arm_timer", func(t *testing.T) {
		s1, p1, _ := newPaused(t)
		s1.cycleRate(p1)
		if !p1.playRequested() || p1.failoverTimer == nil {
			t.Fatalf("cycleRate play=%t hasTimer=%t", p1.playRequested(), p1.failoverTimer != nil)
		}

		s2, p2, _ := newPaused(t)
		p2.panel = panelSpeed
		tt := ui.NewTester(func() { s2.panelBody(p2) }, 390, 400)
		if err := tt.Click("1.5x"); err != nil {
			t.Fatal(err)
		}
		if !p2.playRequested() || p2.failoverTimer == nil {
			t.Fatalf("panelSpeed play=%t hasTimer=%t", p2.playRequested(), p2.failoverTimer != nil)
		}
	})

	t.Run("guards_skip_timer_for_live_media_closing_and_ended", func(t *testing.T) {
		for _, kind := range []string{"live", "media", "closing", "ended"} {
			t.Run(kind, func(t *testing.T) {
				eng := &testVideoEngine{}
				p := &playerState{
					opened:         &playback.Opened{SmartAdsEligible: true},
					openGeneration: 1,
					startupTimeout: time.Hour,
					rate:           1,
					live:           kind == "live",
					closing:        kind == "closing",
					releaseAwake:   func() {},
				}
				if kind == "media" {
					p.mediaSession = &mediaserver.Session{}
				}
				if kind == "ended" {
					p.vp.Ended = true
				}
				s := &shell{win: &mygo.Window{}, player: p}
				p.player = eng
				t.Cleanup(func() { p.cancelStartupTimeout() })
				s.applyPlaybackRate(p, 1.5)
				if p.failoverTimer != nil {
					t.Fatalf("%s unexpectedly armed startup timeout", kind)
				}
				if kind == "ended" && p.playRequested() {
					t.Fatal("ended playback should not request play on rate change")
				}
			})
		}
	})
}
