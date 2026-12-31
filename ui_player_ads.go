package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/proxy"
)

// The engine, scrubber and PiP stay on the playable clock. History,
// same-source resumes and skip markers use the original clock.
type adPlayback struct {
	clock        episodeClock
	plan         proxy.AdPlan
	restored     proxy.AdPlan // only for content time after returning to original
	pending      bool
	startPaused  bool // carry pause intent through an ad-mode switch
	noticed      int
	tailTimer    *time.Timer
	tailDeferred func()
}

func (p *playerState) syncAdPlan() bool {
	if !p.ads.pending {
		return true
	}
	plan, ready := p.opened.AdPlan()
	if !ready {
		return false
	}
	p.ads.plan = plan
	p.ads.pending = false
	if p.contentStart {
		p.startPos = plan.ToOriginal(time.Duration(p.startPos * float64(time.Second))).Seconds()
		p.contentStart = false
	}
	return true
}

func (p *playerState) originalPosition() float64 {
	return p.ads.plan.ToOriginal(p.vp.Position).Seconds()
}

func (p *playerState) originalDuration() float64 {
	if len(p.ads.plan.Cuts) > 0 {
		return p.ads.plan.Original.Seconds()
	}
	return p.vp.Duration.Seconds()
}

func (p *playerState) resumePosition() time.Duration {
	return p.ads.plan.ToPlayback(time.Duration(p.startPos * float64(time.Second)))
}

func (p *playerState) sourcePosition() float64 {
	pos := p.vp.Position
	if !p.canRecordPosition() {
		if p.contentStart {
			return p.startPos
		}
		pos = p.resumePosition()
	}
	return p.ads.restored.ToPlayback(pos).Seconds()
}

func (p *playerState) noteAdSkip(now time.Time) bool {
	if !p.canRecordPosition() {
		return false
	}
	changed := false
	for i, c := range p.ads.plan.Cuts {
		if c.At > p.vp.Position && !p.vp.Ended {
			break
		}
		if i < p.ads.noticed {
			continue
		}
		p.ads.noticed = i + 1
		if p.vp.Position-c.At > 4*time.Second {
			continue
		}
		p.skipNotice = &skipNoticeState{
			message:  fmt.Sprintf("已跳过 %.0f 秒广告", (c.End - c.Start).Seconds()),
			undoKind: skipUndoAd, actionLabel: "回看原版", prevPos: c.Start.Seconds(), expiresAt: now.Add(skipNoticeDuration),
		}
		changed = true
	}
	return changed
}

// A cut at EOF has no following frames on which to show the replay
// action. Keep the current session until the existing notice expires.
func (s *shell) waitForTailReplay(p *playerState, now time.Time) bool {
	if p.ads.tailTimer != nil {
		return true
	}
	n := p.skipNotice
	cuts := p.ads.plan.Cuts
	if n == nil || n.undoKind != skipUndoAd || !now.Before(n.expiresAt) || len(cuts) == 0 {
		return false
	}
	tail := cuts[len(cuts)-1]
	line, ok := p.currentLine()
	if tail.End != p.ads.plan.Original || n.prevPos != tail.Start.Seconds() || !ok || p.epIdx+1 >= len(line.Episodes) {
		return false
	}
	generation := p.engineGeneration
	win := s.win
	p.ads.tailTimer = afterPlayerFunc(n.expiresAt.Sub(now), func() {
		// A page refresh while dragging would unmount the pointer target.
		finish := func() { s.finishTailReplay(p, generation) }
		if win != nil {
			win.Update(finish)
		} else {
			finish()
		}
	})
	return true
}

func (p *playerState) cancelTailAdvance() {
	p.ads.tailDeferred = nil
	if p.ads.tailTimer != nil {
		p.ads.tailTimer.Stop()
		p.ads.tailTimer = nil
	}
}

func (p *playerState) resumeTailAdvance() {
	if finish := p.ads.tailDeferred; finish != nil {
		p.ads.tailDeferred = nil
		finish()
	}
}

func (s *shell) finishTailReplay(p *playerState, generation uint64) {
	if s.player != p || p.engineGeneration != generation || p.ads.tailTimer == nil {
		return
	}
	if p.seekDragging || p.pictureInput.mode == pictureScrub {
		// A committed seek cancels auto-next. A cancelled drag resumes it.
		p.ads.tailDeferred = func() { s.finishTailReplay(p, generation) }
		return
	}
	p.cancelTailAdvance()
	if p.vp.Ended && !p.closing && !s.playbackInactive && !p.backgroundPaused {
		s.advanceEpisode(p)
	}
	s.refresh()
}

// Matched comments follow programme time. A site-supplied track is
// aligned to that site's original stream. Apply the user offset once.
func (p *playerState) danmakuTime(pos time.Duration) (time.Duration, bool) {
	if p.dmSiteTrack {
		pos = p.ads.plan.ToOriginal(pos)
	} else {
		for _, cut := range p.ads.restored.Cuts {
			if pos >= cut.Start && pos < cut.End {
				return 0, false
			}
		}
		pos = p.ads.restored.ToPlayback(pos)
	}
	return pos + clampDanmakuOffset(time.Duration(p.dmOffset*float64(time.Second))), true
}

func (p *playerState) pausedForAdSwitch() bool {
	// Buffering may report Playing=false despite an active play request.
	// A replay from EOF is a new play request, not a manual pause.
	return p.player != nil && !p.playRequested() && !p.vp.Ended
}

// Restore without resolving the site again. Only a filtered session can
// create this replacement. Keep the recorder and invalidate old callbacks.
func (s *shell) restoreOriginal(p *playerState, replay *float64, message string) bool {
	if p.closing || p.opened == nil || s.player != p || !p.syncAdPlan() || len(p.ads.plan.Cuts) == 0 {
		return false
	}
	original := p.opened.Original()
	if original == nil {
		return false
	}
	if replay != nil {
		p.startPos = *replay
	} else if p.canRecordPosition() {
		p.startPos = p.originalPosition()
	}
	p.skipIntroDone = true
	outroStart := p.ads.plan.Original.Seconds() - p.skipMarker.OutroSec
	if p.skipMarker.OutroSec > 0 && p.startPos >= outroStart {
		p.skipOutroDone = true
	}
	if replay != nil {
		for _, c := range p.ads.plan.Cuts {
			if c.Start.Seconds() <= *replay && *replay < c.End.Seconds() {
				if c.End == p.ads.plan.Original || (p.skipMarker.OutroSec > 0 && c.End.Seconds() > outroStart) {
					p.skipOutroDone = true
				}
				break
			}
		}
	}
	paused := p.pausedForAdSwitch()
	p.forceResume = true
	p.openGeneration++
	p.engineGeneration++
	p.cancelStartupTimeout()
	if video, ok := p.player.(*mpvVideo); ok && s.pip.separateLayer && s.pip.active {
		_ = video.Stop()
	} else if p.player != nil {
		p.player.Destroy()
		p.player = nil
	}
	p.closeOpened()
	p.ads = adPlayback{restored: p.ads.plan, startPaused: paused}
	p.seeked = false
	p.resumeTarget = 0
	p.vp = videoplayer.State{}
	p.openErr = ""
	p.bufferSpeed = bufferDownloadSample{}
	p.pictureInput = pictureGesture{}
	p.seekDragging = false
	p.opening = false
	s.showSkipConfirm(p, message)
	if !paused {
		s.armStartupTimeout(p, p.openGeneration)
	}
	if !s.applyOpenedEpisode(p, original, p.startPos) {
		s.handlePlaybackFailure(p, "原版播放失败", false, nil)
	} else if p.dmPrefs.Enabled && len(p.dmRaw) == 0 && p.episodeCtx != nil {
		s.loadDanmaku(p, original)
	}
	return true
}

func (s *shell) toggleSmartAds(p *playerState) {
	if p.closing || s.player != p || p.needsSourceDetail {
		return
	}
	on := !p.smartAds
	if s.svc != nil {
		if err := s.svc.SetSetting(app.SettingSmartAds, on); err != nil {
			s.showSkipConfirm(p, "智能去广设置保存失败")
			return
		}
	}
	p.smartAds = on
	s.settings.smartAds = on
	if !on && s.restoreOriginal(p, nil, "已关闭智能去广，继续播放原版") {
		return
	}
	if p.opening && !p.live && p.mediaSession == nil || p.ads.pending || on && p.opened != nil && p.opened.SmartAdsEligible {
		start := p.startPos
		if p.canRecordPosition() {
			start = p.originalPosition()
		}
		p.ads.startPaused = p.pausedForAdSwitch()
		s.teardownEngine(p)
		p.startPos = start
		keepPos := start > 0 || p.contentStart || p.ads.startPaused
		s.openEpisode(p, keepPos)
	}
}

func (s *shell) adControls(p *playerState) {
	if p.live || p.mediaSession != nil || p.needsSourceDetail || p.opened == nil || !p.opened.SmartAdsEligible {
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(42), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text("智能去广").Style(style.FontSize(13), style.TextColor(colText), style.Grow(1))
		if len(p.ads.plan.Cuts) > 0 {
			ui.Text("回看原版").Style(style.FontSize(12), style.TextColor(colAccentLt), style.Padding(8, 4)).Role(ui.RoleButton).OnClick(s.action(func() {
				s.restoreOriginal(p, nil, "已切到原版")
			}))
		}
		switchControl(p.smartAds).Role(ui.RoleCheckBox).Label("智能去广").Checked(p.smartAds).OnClick(s.action(func() { s.toggleSmartAds(p) }))
	})
}

func (p *playerState) usesEpisodeClock() bool {
	return p.opened != nil && p.opened.SmartAdsEligible && !p.live
}

// A discontinuity may temporarily restart the decoder clock at zero.
// Keep one episode clock for the slider, gestures and recorder, even
// when filtering is off. Never send a corrective seek to the decoder.
type episodeClock struct {
	offset     time.Duration
	lastRaw    time.Duration
	lastPos    time.Duration
	hasLastPos bool
	seekFrom   time.Duration
	seekTarget time.Duration
	seekUntil  time.Time
	hasFrom    bool
	sawZero    bool
	holding    bool
}

func (c *episodeClock) clearSeek() {
	c.seekFrom = 0
	c.seekTarget = 0
	c.seekUntil = time.Time{}
	c.hasFrom = false
	c.sawZero = false
	c.holding = false
}

func (c *episodeClock) seekPending(now time.Time) bool {
	return !c.seekUntil.IsZero() && now.Before(c.seekUntil)
}

func (c *episodeClock) seek(target time.Duration) {
	c.seekAt(c.lastPos, c.hasLastPos, target)
}

func (c *episodeClock) seekAt(from time.Duration, hasFrom bool, target time.Duration) {
	now := time.Now()
	if c.seekPending(now) && c.hasFrom {
		// Preserve the original pre-seek stream origin across consecutive nudges.
		from, hasFrom = c.seekFrom, true
	}
	*c = episodeClock{
		lastPos:    from,
		hasLastPos: hasFrom,
		seekFrom:   from,
		hasFrom:    hasFrom,
		seekTarget: target,
		seekUntil:  now.Add(15 * time.Second),
	}
}

func (c *episodeClock) isStaleSeekPos(pos time.Duration) bool {
	if !c.hasFrom || c.seekTarget == c.seekFrom {
		return false
	}
	if c.seekTarget < c.seekFrom {
		margin := min(2*time.Second, (c.seekFrom-c.seekTarget)/2)
		return pos >= c.seekFrom-margin
	}
	margin := min(3*time.Second, (c.seekTarget-c.seekFrom)/2)
	return pos >= c.seekFrom-margin && pos <= c.seekFrom+margin
}

func (c *episodeClock) normalize(prev videoplayer.State, st *videoplayer.State) {
	if !st.Ready || st.Error != "" || st.Ended || st.Duration <= 0 {
		c.offset = 0
		c.lastRaw = 0
		c.sawZero = false
		c.holding = false
		if st.Error != "" || st.Ended {
			c.clearSeek()
			c.lastPos = 0
			c.hasLastPos = false
		}
		return
	}
	now := time.Now()
	// A seek can report unready, the old position, then zero, then the target.
	// Hold the requested seek target until a real landing or relative reset arrives,
	// while letting an intentional rewind to the opening seconds through immediately.
	if c.seekPending(now) {
		if !c.hasFrom && prev.Ready {
			c.seekFrom = prev.Position
			c.hasFrom = true
		}
		if c.seekTarget < 15*time.Second {
			c.holding = false
			c.lastRaw = st.Position
			c.lastPos = st.Position
			c.hasLastPos = true
			if (st.Position-c.seekTarget).Abs() <= 2*time.Second || st.Position <= 5*time.Second {
				c.clearSeek()
			}
			return
		}
		tol := min(10*time.Second, max(2*time.Second, c.seekTarget-6*time.Second))
		distTarget := (st.Position - c.seekTarget).Abs()
		if st.Position > 5*time.Second && distTarget <= tol && !c.isStaleSeekPos(st.Position) {
			c.clearSeek()
			c.lastRaw = st.Position
			c.lastPos = st.Position
			c.hasLastPos = true
			return
		}
		if st.Position <= 5*time.Second {
			c.sawZero = true
			c.lastRaw = st.Position
			c.holding = true
			st.Position = min(st.Duration, c.seekTarget)
			return
		}
		if c.sawZero && c.seekTarget >= 90*time.Second && st.Position > c.lastRaw && st.Position-c.lastRaw <= 5*time.Second && st.Position < 15*time.Second {
			target := c.seekTarget
			c.clearSeek()
			c.offset = target
			c.lastRaw = st.Position
			st.Position = min(st.Duration, c.offset+st.Position)
			c.lastPos = st.Position
			c.hasLastPos = true
			return
		}
		if !c.isStaleSeekPos(st.Position) && st.Position >= 15*time.Second &&
			(!c.hasFrom || c.seekTarget == c.seekFrom || distTarget < (st.Position-c.seekFrom).Abs()) {
			c.clearSeek()
			c.lastRaw = st.Position
			c.lastPos = st.Position
			c.hasLastPos = true
			return
		}
		c.holding = true
		st.Position = min(st.Duration, c.seekTarget)
		return
	}
	if !c.seekUntil.IsZero() {
		c.clearSeek()
	}

	// A relative clock may run for the rest of the episode. Drop the offset
	// when the decoder jumps forward across the offset back onto the main
	// episode timeline (nearest-timeline invariant), not on sparse relative ticks.
	if c.offset > 0 {
		if st.Position-c.lastRaw >= c.offset/2 && st.Position >= c.offset-2*time.Second {
			c.offset = 0
			c.lastRaw = st.Position
			c.lastPos = st.Position
			c.hasLastPos = true
			return
		}
		if prev.Ready && !prev.Ended && prev.Duration == st.Duration && c.lastRaw >= 90*time.Second && st.Position <= 5*time.Second {
			c.offset = prev.Position
			c.lastRaw = st.Position
			st.Position = min(st.Duration, c.offset+st.Position)
			c.lastPos = st.Position
			c.hasLastPos = true
			return
		}
		c.lastRaw = st.Position
		st.Position = min(st.Duration, c.offset+st.Position)
		c.lastPos = st.Position
		c.hasLastPos = true
		return
	}
	if prev.Ready && !prev.Ended && prev.Duration == st.Duration &&
		prev.Position >= 90*time.Second && st.Position <= 5*time.Second {
		c.offset = prev.Position
		c.lastRaw = st.Position
		st.Position = min(st.Duration, c.offset+st.Position)
		c.lastPos = st.Position
		c.hasLastPos = true
		return
	}
	c.lastRaw = st.Position
	c.lastPos = st.Position
	c.hasLastPos = true
}
