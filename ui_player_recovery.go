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
	since      time.Time
	target     time.Duration
	seeking    bool
	cache      time.Duration
	retried    bool
	offerRetry bool
}

func (p *playerState) trackPosition(now time.Time, pos time.Duration, seeking bool) {
	p.stall = playbackStall{since: now, target: pos, seeking: seeking}
	if p.started && p.failoverTimer != nil {
		p.failoverTimer.Reset(stallObserve)
	}
}

func (s *shell) playbackProgress(p *playerState, st videoplayer.State, now time.Time) {
	if st.Ended || st.Error != "" {
		p.cancelPlaybackTimeout()
		return
	}
	if !p.playRequested() || s.playbackInactive || p.backgroundPaused || !st.Ready ||
		p.seekDragging || p.pictureInput.mode == pictureRewind {
		return
	}
	if p.stall.seeking {
		// Late notifications from the old position must not undo a seek.
		if d := st.Position - p.stall.target; d >= -2*time.Second && d <= 2*time.Second {
			p.stall.seeking = false
		}
		return
	}
	if !st.Playing || st.Position <= p.vp.Position || p.resumeTarget > 0 || p.needsResumeSeek() {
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
	if p.failoverTimer != nil {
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

func (s *shell) checkStall(p *playerState, snap mpv.Snapshot, now time.Time) {
	w := &p.stall
	elapsed := now.Sub(w.since)
	// A timer may already have posted its callback when progress reset it.
	if elapsed < stallObserve {
		p.failoverTimer.Reset(stallObserve - elapsed)
		return
	}
	if s.pip.resigned || p.seekDragging || p.pictureInput.mode == pictureScrub ||
		p.pictureInput.mode == pictureRewind || p.pictureInput.mode == pictureFastForward {
		w.since = now
		p.failoverTimer.Reset(stallObserve)
		return
	}
	if snap.EOF || snap.State == mpv.StateEnded || snap.State == mpv.StateError {
		p.cancelPlaybackTimeout()
		return
	}
	if snap.Paused || snap.State == mpv.StatePaused {
		// An external pause is not a network error. Leave resume to the user.
		p.cancelPlaybackTimeout()
		p.bufferAfter = time.Time{}
		p.updateScreenAwake(false, mygo.Power.KeepAwake)
		s.syncPiP(p)
		return
	}
	if !w.seeking && snap.State == mpv.StatePlaying && snap.Position > w.target {
		// A position update may still be waiting behind the timer on the UI queue.
		p.trackPosition(now, snap.Position, false)
		return
	}
	cache := w.playableCache(snap)
	growing := cache > w.cache
	w.cache = cache
	if elapsed >= stallTimeout {
		if !growing && p.autoFailover && !p.failoverUsed {
			if _, ok := pickFailoverTarget(p, now); ok && s.handlePlaybackFailure(p, "缓冲超时", false, nil) {
				return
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

func (s *shell) retryStalledPlayback(p *playerState) {
	if s.player != p || p.closing || !p.stall.offerRetry || !p.playRequested() || s.playbackInactive || s.pip.resigned {
		return
	}
	p.startPos = p.stall.target.Seconds()
	p.failoverUsed = false
	p.failoverUndo = nil
	s.teardownEngine(p)
	s.openEpisode(p, true)
}
