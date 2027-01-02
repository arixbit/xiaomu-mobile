package main

import (
	"context"
	"log/slog"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"

	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

const (
	stallObserve = 5 * time.Second
	stallRetry   = 8 * time.Second
	stallTimeout = 15 * time.Second
)

// Owned by the UI thread. The playback timer is shared with the startup
// deadline, so only one can act on an episode at a time.
type playbackStall struct {
	since       time.Time
	target      time.Duration
	seekFrom    time.Duration
	seeking     bool
	cache       time.Duration
	retried     bool
	offerRetry  bool
	cancelProbe context.CancelFunc
}

func (p *playerState) trackPosition(now time.Time, pos time.Duration, seeking bool) {
	p.stall.stopProbe()
	p.stall = playbackStall{since: now, target: pos, seeking: seeking, seekFrom: p.vp.Position}
	if p.started && p.failoverTimer != nil {
		p.failoverTimer.Reset(stallObserve)
	}
}

func (w *playbackStall) stopProbe() {
	if w.cancelProbe != nil {
		w.cancelProbe()
		w.cancelProbe = nil
	}
}

// A single frame after a retry can be followed by another underrun. Keep
// the original deadline until a full second of media has actually played.
func (w *playbackStall) recovered(pos time.Duration) bool {
	return !w.retried && !w.offerRetry || pos-w.target >= time.Second
}

func (s *shell) playbackProgress(p *playerState, st videoplayer.State, now time.Time, clockSeeking, clockLanded bool) {
	if st.Ended || st.Error != "" {
		p.cancelPlaybackTimeout()
		return
	}
	if !st.Ready || p.pictureInput.mode == pictureRewind || p.engineSeeking {
		return
	}
	if w := &p.stall; w.seeking {
		if clockSeeking {
			return
		}
		if clockLanded {
			w.seeking = false
			return
		}
		// A paused engine can land too. Only allow overshoot consistent
		// with playback since the seek, never an unrelated cached range.
		d := st.Position - w.target
		limit := min(stallRetry, 3*time.Second+time.Duration(float64(now.Sub(w.since))*p.effectivePlaybackRate()))
		// Engines without a post-start watchdog can report sparsely and
		// have no recovery deadline. Keep following their playback clock.
		unwatched := p.started && p.playRequested() && p.failoverTimer == nil
		if d >= -min(2*time.Second, w.target/2) && d <= 2*time.Second ||
			st.Playing && d > 0 && (d <= limit || unwatched) && (w.seekFrom <= w.target || st.Position < w.seekFrom) {
			w.seeking = false
		}
		return
	}
	if clockSeeking {
		return
	}
	// A second drag previews independently, but cancel must reveal the
	// actual landing of the preceding seek.
	if p.seekDragging || !p.playRequested() || s.playbackInactive || p.backgroundPaused ||
		!st.Playing || st.Position <= p.vp.Position || p.resumeTarget > 0 || p.needsResumeSeek() {
		return
	}
	if !p.started {
		// Ready includes buffering. A jump to a resume point isn't playback.
		if !p.vp.Playing {
			return
		}
		p.started = true
		p.cancelPlaybackTimeout()
		s.recordSourceSuccessOnce(p)
		s.watchPlayback(p)
	}
	if p.failoverTimer != nil && p.stall.recovered(st.Position) {
		p.trackPosition(now, st.Position, false)
	}
}

func (s *shell) watchPlayback(p *playerState) {
	v, ok := p.player.(mpvSnapshotter)
	if !ok || p.live || p.mediaSession != nil || s.pip.separateLayer || p.closing || !p.playRequested() {
		return
	}
	token, generation, engine := p.failoverToken, p.openGeneration, p.engineGeneration
	p.failoverTimer = afterPlayerFunc(stallObserve, func() {
		s.update(func() {
			if s.player != p || p.closing || p.failoverToken != token || p.openGeneration != generation ||
				p.engineGeneration != engine || !p.playRequested() || p.backgroundPaused || s.playbackInactive {
				return
			}
			s.checkStall(p, v.Snapshot(), time.Now())
		})
	})
}

// Only count data contiguous with the requested position. CacheDuration
// can still describe the previous position while a seek is outstanding.
func (w *playbackStall) playableCache(snap mpv.Snapshot) time.Duration {
	if !w.seeking {
		return snap.CacheDuration
	}
	for _, r := range snap.CachedRanges {
		if r.Start <= w.target && w.target < r.End {
			return r.End - w.target
		}
	}
	return 0
}

func (s *shell) playbackTimeoutDeferred(p *playerState) bool {
	return s.pip.resigned || p.seekDragging || p.pictureInput.mode == pictureScrub ||
		p.pictureInput.mode == pictureRewind || p.pictureInput.mode == pictureFastForward
}

// An external pause is not a network error. Leave resume to the user.
func (s *shell) acceptNativePause(p *playerState, snap mpv.Snapshot) bool {
	if !snap.Paused && snap.State != mpv.StatePaused {
		return false
	}
	p.cancelPlaybackTimeout()
	p.bufferAfter = time.Time{}
	p.updateScreenAwake(false, mygo.Power.KeepAwake)
	s.syncPiP(p)
	return true
}

// A native update may be ahead of either the timer or a source lookup
// on the UI queue. Recheck before taking any recovery action.
func (s *shell) stallResolved(p *playerState, snap mpv.Snapshot, now time.Time) bool {
	if snap.EOF || snap.State == mpv.StateEnded || snap.State == mpv.StateError {
		p.cancelPlaybackTimeout()
		return true
	}
	if s.acceptNativePause(p, snap) {
		return true
	}
	w := &p.stall
	pos := snap.Position
	if p.usesEpisodeClock() && p.ads.clock.offset > 0 && pos < w.target {
		pos = p.ads.clock.offset + pos
		if snap.Duration > 0 && pos > snap.Duration {
			pos = snap.Duration
		}
	}
	if !w.seeking && snap.State == mpv.StatePlaying && pos > w.target && w.recovered(pos) {
		p.trackPosition(now, pos, false)
		return true
	}
	return false
}

func (s *shell) checkStall(p *playerState, snap mpv.Snapshot, now time.Time) {
	w := &p.stall
	elapsed := now.Sub(w.since)
	// A timer may already have posted its callback when progress reset it.
	if w.offerRetry {
		return
	}
	if elapsed < stallObserve {
		p.failoverTimer.Reset(stallObserve - elapsed)
		return
	}
	if s.playbackTimeoutDeferred(p) {
		w.since = now
		p.failoverTimer.Reset(stallObserve)
		return
	}
	if s.stallResolved(p, snap, now) {
		return
	}
	cache := w.playableCache(snap)
	growing := cache > w.cache
	w.cache = cache
	if elapsed >= stallTimeout {
		if !growing && p.autoFailover && !p.failoverUsed {
			if target, ok := pickFailoverTarget(p, now); ok {
				if target.kind == failoverTargetLine {
					s.startFailover(p, target, "缓冲超时", nil)
					return
				}
				s.probeStallSource(p, target)
			}
		}
		// Leave the timer idle until actual progress or a new manual seek.
		// Slow streams can keep filling while the user considers a retry.
		w.offerRetry = true
		return
	}
	if elapsed >= stallRetry && elapsed <= stallTimeout-3*time.Second && !growing && !w.retried && snap.Seekable &&
		(snap.State == mpv.StateBuffering || snap.State == mpv.StatePlaying) {
		w.retried = true
		logging.Warn(context.Background(), "mpv stalled, retrying seek", slog.Int64("stall_ms", elapsed.Milliseconds()), slog.Int64("cache_ms", cache.Milliseconds()))
		// Stay on the same engine and proxy. Do not reset this deadline,
		// issue Play, or enqueue a second attempt without real progress.
		p.player.Seek(w.target)
	}
	delay := stallTimeout - elapsed
	if !w.retried {
		delay = min(delay, stallRetry-stallObserve)
	}
	p.failoverTimer.Reset(delay)
}

// Keep the current engine and proxy alive while checking the alternate.
// Progress, a new seek, a pause or teardown cancels the outstanding check.
func (s *shell) probeStallSource(p *playerState, target failoverTarget) {
	ep, ok := p.currentEpisode()
	if !ok || ep.Name == "" || s.svc == nil || p.stall.cancelProbe != nil {
		return
	}
	src := p.sources[target.srcIdx]
	ctx, cancel := context.WithTimeout(context.Background(), p.effectiveStartupTimeout())
	p.stall.cancelProbe = cancel
	go logging.Guard("probeStallSource", func() {
		detail, err := s.svc.Detail(ctx, src.configID, src.entry, src.videoID)
		s.update(func() {
			if ctx.Err() != nil {
				return
			}
			p.stall.stopProbe()
			if err != nil || s.player != p || p.closing || !p.playRequested() || p.backgroundPaused ||
				s.playbackInactive || s.playbackTimeoutDeferred(p) || !p.autoFailover || p.failoverUsed {
				return
			}
			if v, ok := p.player.(mpvSnapshotter); ok {
				snap := v.Snapshot()
				if s.stallResolved(p, snap, time.Now()) || p.stall.playableCache(snap) > p.stall.cache {
					return
				}
			}
			s.startFailover(p, target, "缓冲超时", &detail)
		})
	})
}

func (s *shell) retryStalledPlayback(p *playerState) {
	if s.player != p || p.closing || !p.stall.offerRetry || !p.playRequested() || s.playbackInactive || s.pip.resigned {
		return
	}
	p.startPos = p.ads.plan.ToOriginal(p.stall.target).Seconds()
	p.failoverUsed = false
	p.failoverUndo = nil
	s.teardownEngine(p)
	s.openEpisode(p, true)
}
