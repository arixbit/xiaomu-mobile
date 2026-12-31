package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"
)

type recoveryVideo struct {
	pipTestVideo
	snap mpv.Snapshot
}

func (v *recoveryVideo) Snapshot() mpv.Snapshot { return v.snap }

func TestBufferingActivityInterruption(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		manual, nativePause, stop, lock, ios bool
	}{
		{name: "brief onPause"},
		{name: "manual pause", manual: true},
		{name: "native pause", nativePause: true},
		{name: "onStop", stop: true},
		{name: "lock", lock: true},
		{name: "iOS", ios: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := playingPiPTest(tc.ios)
			p := s.player
			v := &recoveryVideo{snap: mpv.Snapshot{State: mpv.StateBuffering, Buffering: true, Paused: tc.nativePause}}
			p.player = v
			p.vp.Playing = false
			if tc.manual {
				s.togglePlay(p)
			}
			s.syncPiP(p)
			s.playbackResigned()
			if tc.stop {
				s.playbackSuspended()
			}
			if tc.lock {
				s.setPlaybackInactive(true)
			}
			p.releaseAwake = func() {}
			s.playbackForeground()
			want := !(tc.manual || tc.nativePause || tc.stop || tc.lock || tc.ios)
			if p.playRequested() != want || p.backgroundPaused == want || v.plays != 0 || want && v.pauses != 0 {
				t.Fatalf("requested=%v backgroundPaused=%v plays=%d pauses=%d", p.playRequested(), p.backgroundPaused, v.plays, v.pauses)
			}
		})
	}
}

func TestStartupNeedsPlaybackProgress(t *testing.T) {
	s, v := playingPiPTest(false)
	p := s.player
	p.openGeneration = 2
	p.vp = videoplayer.State{}
	s.attachEngine(p, v, true)
	s.armStartupTimeout(p, p.openGeneration)
	defer p.cancelPlaybackTimeout()
	st := videoplayer.State{Ready: true, Duration: time.Hour}
	v.notify(st)
	if p.failoverTimer == nil || p.recordedReadyGen != 0 {
		t.Fatal("buffering at zero was counted as success")
	}
	s.togglePlay(p)
	if p.failoverTimer != nil {
		t.Fatal("manual pause kept startup timeout armed")
	}
	p.releaseAwake = func() {}
	s.togglePlay(p)
	if p.failoverTimer == nil {
		t.Fatal("play did not rearm startup timeout")
	}
	st.Playing = true
	v.notify(st)
	if p.failoverTimer == nil {
		t.Fatal("stationary playing state counted as success")
	}
	st.Position = time.Second
	v.notify(st)
	if p.failoverTimer != nil || p.recordedReadyGen != p.openGeneration {
		t.Fatal("forward progress did not confirm startup")
	}
}

func TestSpeedChangeCannotOverridePause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &fakeMPVController{}
		q := newMPVCommandQueue(c, nil, "")
		defer q.Close()
		q.Pause()
		synctest.Wait()
		q.SetRate(1)
		synctest.Wait()
		ops, _, _ := c.snapshotOps()
		if got := strings.Join(ops, ","); got != "pause,speed=1" {
			t.Fatalf("unexpected commands: %s", got)
		}
	})
}

func TestRebufferPolicySpeedDropAndPrefetch(t *testing.T) {
	probe := &cacheProbe{stats: mpv.PlaybackStats{VideoBitrate: 800000}}
	var policy rebufferPolicy
	now := time.Unix(100, 0)
	st := mpv.Snapshot{State: mpv.StatePlaying, Speed: 2, Duration: time.Hour, Position: time.Minute, CacheDuration: time.Second, DownloadSpeed: 120000}
	sample := func() { policy.update(probe, st, now); now = now.Add(time.Second) }
	sample()
	sample()
	st.Speed = 1
	st.State = mpv.StateBuffering
	st.Buffering = true
	sample()
	if got := strings.Join(probe.writes, ","); got != "cache-pause-wait=2,cache-pause-wait=1" {
		t.Fatalf("2x wait leaked into 1x buffering: %s", got)
	}
	st.State = mpv.StatePlaying
	st.Buffering = false
	st.DownloadSpeed = 10000000
	for _, remaining := range []time.Duration{3 * time.Second, 2 * time.Second, time.Second} {
		st.CacheDuration = remaining
		st.Position += time.Second
		sample()
	}
	if !policy.extended {
		t.Fatal("prefetch masked a draining playable cache")
	}
	st.DownloadSpeed = 1000
	st.CacheDuration = 3 * time.Second
	sample()
	if policy.extended {
		t.Fatal("growing playable cache ignored")
	}
}

func stalledPlayer(t *testing.T) (*shell, *recoveryVideo, func(time.Duration)) {
	t.Helper()
	s, _ := playingPiPTest(false)
	// Use the same dispatch boundary as a mounted player. A bare shell
	// executes posted actions directly on the timer goroutine.
	tt := ui.NewTester(func() { s.viewCtx.Store(ui.Current()) }, 390, 844)
	t.Cleanup(tt.Close)
	advance := func(d time.Duration) {
		for d > 0 {
			step := min(time.Second, d)
			time.Sleep(step)
			synctest.Wait()
			tt.Frame()
			d -= step
		}
	}
	p := s.player
	v := &recoveryVideo{snap: mpv.Snapshot{State: mpv.StatePlaying, Speed: 1, Seekable: true, Duration: time.Hour, Position: time.Minute}}
	p.openGeneration = 1
	p.vp = videoplayer.State{}
	p.rate = 1
	s.attachEngine(p, v, true)
	v.notify(mpvState(v.snap))
	v.snap.Position += time.Second
	v.notify(mpvState(v.snap))
	v.snap.State = mpv.StateBuffering
	v.snap.Buffering = true
	v.notify(mpvState(v.snap))
	return s, v, advance
}

func TestPlayerStallRetriesTargetOnlyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, v, advance := stalledPlayer(t)
		p := s.player
		target := 29*time.Minute + 22*time.Second
		p.seekPlayback(v, target)
		v.snap.DownloadSpeed = 1000000
		v.snap.CachedRanges = []mpv.CacheRange{{Start: target + time.Minute, End: target + 2*time.Minute}}
		advance(8*time.Second - time.Millisecond)
		if v.seeks != 1 {
			t.Fatalf("early retry: %d", v.seeks)
		}
		advance(time.Millisecond)
		if v.seeks != 2 || v.seek != target || v.plays != 0 {
			t.Fatalf("seeks=%d target=%v play=%d", v.seeks, v.seek, v.plays)
		}
		advance(35 * time.Second)
		if v.seeks != 2 || v.closed || p.failoverUsed || p.player != v || !p.stall.offerRetry {
			t.Fatal("repeated retry or switched with auto-failover disabled")
		}
		s.teardownEngine(p)
	})
}

func TestPlayerStallWaitsForPlayableCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, v, advance := stalledPlayer(t)
		p := s.player
		advance(6 * time.Second)
		v.snap.CacheDuration = time.Second
		advance(3 * time.Second)
		if v.seeks != 0 || v.closed {
			t.Fatal("restarted during refill")
		}
		v.snap.State = mpv.StatePlaying
		v.snap.Buffering = false
		v.snap.Position += time.Second
		v.notify(mpvState(v.snap))
		advance(6 * time.Second)
		if v.seeks != 0 || v.closed {
			t.Fatal("stale timer fired after recovery")
		}
		s.teardownEngine(p)
	})
}

func TestPlayerStallDoesNotResumeOrReplace(t *testing.T) {
	for _, action := range []string{"pause", "lock", "native pause", "drag", "hold", "next", "error", "end", "unseekable"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, v, advance := stalledPlayer(t)
				p := s.player
				advance(7 * time.Second)
				switch action {
				case "pause":
					s.togglePlay(p)
					p.applyPlaybackRate(1)
				case "lock":
					s.setPlaybackInactive(true)
				case "native pause":
					v.snap.Paused = true
				case "drag":
					p.seekDragging = true
				case "hold":
					p.pictureInput.mode = pictureFastForward
				case "next":
					p.beginPlayerRequest()
					defer p.cancel()
				case "error":
					v.notify(videoplayer.State{Error: "failed"})
				case "end":
					v.notify(videoplayer.State{Ready: true, Ended: true})
				case "unseekable":
					v.snap.Seekable = false
				}
				advance(16 * time.Second)
				if v.seeks != 0 || v.plays != 0 || p.failoverUsed || p.stall.offerRetry != (action == "unseekable") {
					t.Fatalf("unexpected seek=%d plays=%d retry=%v", v.seeks, v.plays, p.stall.offerRetry)
				}
				if (action == "pause" || action == "native pause" || action == "lock") && p.playRequested() {
					t.Fatal("lost pause")
				}
				s.teardownEngine(p)
			})
		})
	}
}

func TestPlayerStallRetryClearsOnProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, v, advance := stalledPlayer(t)
		p := s.player
		p.autoFailover = true // no alternative
		advance(16 * time.Second)
		if !p.stall.offerRetry || v.seeks != 1 || v.closed {
			t.Fatal("no manual option for a single source")
		}
		v.snap.State = mpv.StatePlaying
		v.snap.Buffering = false
		v.snap.Position += time.Second
		v.notify(mpvState(v.snap))
		if p.stall.offerRetry {
			t.Fatal("manual retry outlived interruption")
		}
		advance(8 * time.Second)
		if v.seeks != 2 || v.seek != v.snap.Position {
			t.Fatalf("new stall should use latest position, got %d @ %s", v.seeks, v.seek)
		}
		s.teardownEngine(p)
	})
}

func TestPlayerStallRetryVisible(t *testing.T) {
	s, _ := playingPiPTest(false)
	p := s.player
	p.vp.Playing = false
	p.stall.offerRetry = true
	tt := ui.NewTester(s.view, 390, 844)
	defer tt.Close()
	if !tt.HasText("缓冲较慢，重试") || tt.HasText("视频缓冲") || !tt.HasText("暂停") {
		t.Fatalf("retry UI: %v", tt.Texts())
	}
	s.togglePlay(p)
	tt.Frame()
	if tt.HasText("缓冲较慢，重试") {
		t.Fatal("retry obscured pause")
	}
}

func TestStartupTimeoutWhileReadyAndResumeSeek(t *testing.T) {
	s, v := playingPiPTest(false)
	p := s.player
	p.openGeneration = 1
	p.startPos = 120
	p.vp = videoplayer.State{}
	s.attachEngine(p, v, true)
	s.armStartupTimeout(p, p.openGeneration)
	defer p.cancelPlaybackTimeout()
	st := videoplayer.State{Ready: true, Playing: true, Duration: time.Hour}
	v.notify(st)
	st.Position = 2 * time.Minute
	v.notify(st)
	if v.seek != st.Position || p.started || p.failoverTimer == nil {
		t.Fatal("resume seek was counted as progress")
	}
	s.handleStartupTimeout(p, p.openGeneration, p.failoverToken)
	if !v.closed || p.openErr == "" || p.startPos != 120 || p.recordedReadyGen != 0 {
		t.Fatal("startup timeout didn't handle stalled resume")
	}
}
