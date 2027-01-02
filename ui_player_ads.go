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
	return p.ads.plan.ToOriginal(p.confirmedPosition()).Seconds()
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
	pos, ok := p.resumeCarryPosition()
	if !ok {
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
	pos := p.confirmedPosition()
	changed := false
	for i, c := range p.ads.plan.Cuts {
		if c.At > pos && !p.vp.Ended {
			break
		}
		if i < p.ads.noticed {
			continue
		}
		p.ads.noticed = i + 1
		if pos-c.At > 4*time.Second {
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
	} else if carry, ok := p.resumeCarryPosition(); ok {
		p.startPos = p.ads.plan.ToOriginal(carry).Seconds()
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
	p.started = false
	p.cancelPlaybackTimeout()
	p.stall = playbackStall{}
	if video, ok := p.player.(*mpvVideo); ok && s.pip.separateLayer && s.pip.active {
		_ = video.Stop()
	} else if p.player != nil {
		p.player.Destroy()
		p.player = nil
	}
	if p.recorder != nil && p.hasConfirmedPosition() {
		p.recorder.Finish(p.originalPosition(), p.originalDuration(), p.vp.Ended)
	}
	p.closeOpened()
	p.ads = adPlayback{restored: p.ads.plan, startPaused: paused}
	p.seeked = false
	p.resumeTarget = 0
	p.vp = videoplayer.State{}
	p.engineSeeking = false
	p.nonClockUnconfirmed = false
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
		if carry, ok := p.resumeCarryPosition(); ok {
			start = p.ads.plan.ToOriginal(carry).Seconds()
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

func (p *playerState) hasConfirmedPosition() bool {
	if p.ads.pending || p.vp.Error != "" || p.resumeTarget > 0 || p.needsResumeSeek() {
		return false
	}
	if p.usesEpisodeClock() {
		if p.ads.clock.hasConfirmed {
			return true
		}
		return p.vp.Ready && !p.engineSeeking && !p.ads.clock.seekPending(p.ads.clock.now())
	}
	return p.vp.Ready && !p.nonClockUnconfirmed
}

func (p *playerState) confirmedPosition() time.Duration {
	if p.usesEpisodeClock() && p.ads.clock.hasConfirmed {
		return p.ads.clock.confirmed
	}
	return p.vp.Position
}

func (p *playerState) resumeCarryPosition() (time.Duration, bool) {
	if !p.ads.pending && p.vp.Error == "" {
		if p.usesEpisodeClock() && p.ads.clock.seekPending(p.ads.clock.now()) {
			return p.ads.clock.seekTarget, true
		}
		if p.stall.seeking {
			return p.stall.target, true
		}
	}
	if p.hasConfirmedPosition() {
		return p.confirmedPosition(), true
	}
	return 0, false
}

const maxPriorSeekTargets = 16

type clockObservation struct {
	display      time.Duration
	confirmed    time.Duration
	hasConfirmed bool
	seeking      bool
	landed       bool
}

// A discontinuity may temporarily restart the decoder clock at zero.
// Keep one episode clock that separates raw decoder reports, the last
// confirmed playback position, pending user seek targets, and UI display.
// Never send a corrective seek to the decoder.
type episodeClock struct {
	nowFn func() time.Time

	offset       time.Duration
	lastRaw      time.Duration
	lastRawAt    time.Time
	confirmed    time.Duration
	hasConfirmed bool

	seekOrigin   time.Duration
	hasOrigin    bool
	seekTarget   time.Duration
	seekUntil    time.Time
	priorTargets []time.Duration
	sawZero      bool
	seekZeroRaw  time.Duration
	holding      bool
}

func (c *episodeClock) now() time.Time {
	if c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *episodeClock) clearSeek() {
	c.seekOrigin = 0
	c.hasOrigin = false
	c.seekTarget = 0
	c.seekUntil = time.Time{}
	c.priorTargets = nil
	c.sawZero = false
	c.seekZeroRaw = 0
	c.holding = false
}

func (c *episodeClock) seekPending(now time.Time) bool {
	return !c.seekUntil.IsZero() && now.Before(c.seekUntil)
}

func (c *episodeClock) extendSeek(now time.Time) {
	if c.seekPending(now) {
		c.seekUntil = now.Add(15 * time.Second)
	}
}

func (c *episodeClock) seek(target time.Duration) {
	c.seekAt(c.confirmed, c.hasConfirmed, target)
}

func appendPriorTarget(priors []time.Duration, superseded, next time.Duration) []time.Duration {
	out := priors[:0]
	for _, p := range priors {
		if p != next && p != superseded {
			out = append(out, p)
		}
	}
	if superseded != next {
		out = append(out, superseded)
	}
	if len(out) > maxPriorSeekTargets {
		out = append([]time.Duration(nil), out[len(out)-maxPriorSeekTargets:]...)
	}
	return out
}

func (c *episodeClock) seekAt(from time.Duration, hasFrom bool, target time.Duration) {
	now := c.now()
	var origin time.Duration
	var hasOrigin bool
	var priors []time.Duration
	if c.seekPending(now) {
		origin, hasOrigin = c.seekOrigin, c.hasOrigin
		priors = appendPriorTarget(c.priorTargets, c.seekTarget, target)
	} else {
		if c.hasConfirmed {
			origin, hasOrigin = c.confirmed, true
		} else if hasFrom {
			origin, hasOrigin = from, true
		}
		if c.offset > 0 && c.lastRaw != target {
			priors = appendPriorTarget(nil, c.lastRaw, target)
		}
	}
	c.offset = 0
	c.lastRaw = 0
	c.lastRawAt = time.Time{}
	c.seekOrigin = origin
	c.hasOrigin = hasOrigin
	c.seekTarget = target
	c.seekUntil = now.Add(15 * time.Second)
	c.priorTargets = priors
	c.sawZero = false
	c.seekZeroRaw = 0
	c.holding = false
}

func (c *episodeClock) isStaleSeekPos(pos time.Duration) bool {
	distTarget := (pos - c.seekTarget).Abs()
	if c.hasOrigin && c.seekTarget != c.seekOrigin {
		if c.seekTarget < c.seekOrigin {
			margin := min(2*time.Second, (c.seekOrigin-c.seekTarget)/2)
			if pos >= c.seekOrigin-margin {
				return true
			}
		} else {
			back := min(2*time.Second, (c.seekTarget-c.seekOrigin)/2)
			fwd := min(4*time.Second, (c.seekTarget-c.seekOrigin)/2)
			if pos >= c.seekOrigin-back && pos <= c.seekOrigin+fwd {
				return true
			}
		}
	}
	for _, prior := range c.priorTargets {
		if prior != c.seekTarget && (pos-prior).Abs() <= distTarget {
			return true
		}
	}
	return false
}

func (c *episodeClock) isMainClockRecovery(raw, duration time.Duration, now time.Time, rate float64, playing bool) bool {
	if c.offset <= 0 || raw <= c.lastRaw || raw < c.offset-2*time.Second {
		return false
	}
	curPos := c.offset + c.lastRaw
	jump := raw - c.lastRaw
	if playing && !c.lastRawAt.IsZero() && now.After(c.lastRawAt) {
		if rate <= 0 {
			rate = 1
		}
		expected := time.Duration(float64(now.Sub(c.lastRawAt)) * rate)
		if expected >= 5*time.Second {
			errRel := (jump - expected).Abs()
			errMain := (raw - (curPos + expected)).Abs()
			if errRel <= errMain && errRel <= max(10*time.Second, expected/4) {
				return false
			}
		}
	}
	if duration > 0 && c.offset+raw > duration+5*time.Second && raw <= duration && curPos-raw <= min(30*time.Second, c.offset/2) {
		return true
	}
	back := curPos - raw
	if back <= 10*time.Second {
		return jump >= c.offset-10*time.Second
	}
	maxEarlyBack := min(25*time.Second, c.offset/4)
	return c.lastRaw <= 30*time.Second && back <= maxEarlyBack && jump >= c.offset-maxEarlyBack
}

func (c *episodeClock) confirm(raw, pos time.Duration, now time.Time) {
	c.lastRaw = raw
	c.lastRawAt = now
	c.confirmed = pos
	c.hasConfirmed = true
}

func (c *episodeClock) observe(prev, st videoplayer.State, now time.Time, rate float64) clockObservation {
	return c.observeState(prev, st, now, rate, false, false)
}

func (c *episodeClock) observeState(prev, st videoplayer.State, now time.Time, rate float64, engineSeeking, engineBuffering bool) clockObservation {
	if !st.Ready || st.Error != "" || st.Ended || st.Duration <= 0 {
		c.offset = 0
		c.lastRaw = 0
		c.lastRawAt = time.Time{}
		c.sawZero = false
		c.seekZeroRaw = 0
		c.holding = false
		if st.Error != "" {
			c.clearSeek()
			c.confirmed = 0
			c.hasConfirmed = false
			return clockObservation{display: st.Position}
		}
		if st.Ended {
			c.clearSeek()
			pos := st.Position
			if pos <= 0 && st.Duration > 0 {
				pos = st.Duration
			}
			c.confirmed = pos
			c.hasConfirmed = st.Ready
			return clockObservation{display: pos, confirmed: pos, hasConfirmed: c.hasConfirmed}
		}
		if c.seekPending(now) {
			c.holding = true
			disp := c.seekTarget
			if st.Duration > 0 {
				disp = min(st.Duration, disp)
			}
			return clockObservation{display: disp, confirmed: c.confirmed, hasConfirmed: c.hasConfirmed, seeking: true}
		}
		return clockObservation{display: st.Position, confirmed: c.confirmed, hasConfirmed: c.hasConfirmed}
	}

	// A seek can report unready, stale positions, superseded targets, zero,
	// then the real landing. Hold the requested target for UI display while
	// keeping confirmed equal to the last reliable decoder position.
	if c.seekPending(now) {
		if !c.hasOrigin && prev.Ready && !prev.Ended {
			c.seekOrigin = prev.Position
			c.hasOrigin = true
			if !c.hasConfirmed {
				c.confirmed = prev.Position
				c.hasConfirmed = true
			}
		}
		targetDisplay := min(st.Duration, c.seekTarget)
		if engineSeeking || engineBuffering {
			c.holding = true
			c.extendSeek(now)
			return clockObservation{display: targetDisplay, confirmed: c.confirmed, hasConfirmed: c.hasConfirmed, seeking: true}
		}
		raw := st.Position
		if c.seekTarget < 15*time.Second {
			if !c.isStaleSeekPos(raw) && (raw <= 5*time.Second || (raw-c.seekTarget).Abs() <= max(2*time.Second, min(5*time.Second, c.seekTarget)) || raw < 15*time.Second) {
				c.clearSeek()
				c.confirm(raw, raw, now)
				return clockObservation{display: raw, confirmed: raw, hasConfirmed: true, landed: true}
			}
			c.holding = true
			return clockObservation{display: targetDisplay, confirmed: c.confirmed, hasConfirmed: c.hasConfirmed, seeking: true}
		}
		if raw <= 5*time.Second {
			c.sawZero = true
			c.seekZeroRaw = raw
			c.lastRaw = raw
			c.lastRawAt = now
			c.holding = true
			return clockObservation{display: targetDisplay, confirmed: c.confirmed, hasConfirmed: c.hasConfirmed, seeking: true}
		}
		if c.sawZero && c.seekTarget >= 90*time.Second && raw > c.seekZeroRaw && raw-c.seekZeroRaw <= 5*time.Second && raw < 15*time.Second {
			target := c.seekTarget
			c.clearSeek()
			c.offset = target
			pos := min(st.Duration, c.offset+raw)
			c.confirm(raw, pos, now)
			return clockObservation{display: pos, confirmed: pos, hasConfirmed: true, landed: true}
		}
		if !c.isStaleSeekPos(raw) {
			tol := min(10*time.Second, max(2*time.Second, c.seekTarget-6*time.Second))
			distTarget := (raw - c.seekTarget).Abs()
			landed := distTarget <= tol
			if !landed && raw >= 15*time.Second {
				closerThanOrigin := !c.hasOrigin || c.seekTarget == c.seekOrigin || distTarget < (raw-c.seekOrigin).Abs()
				if raw >= c.seekTarget && closerThanOrigin {
					landed = true
				} else if raw < c.seekTarget && c.seekTarget-raw <= 30*time.Second && closerThanOrigin && (!c.hasOrigin || c.seekTarget != c.seekOrigin) {
					landed = true
				}
			}
			if landed {
				c.clearSeek()
				c.confirm(raw, raw, now)
				return clockObservation{display: raw, confirmed: raw, hasConfirmed: true, landed: true}
			}
		}
		c.holding = true
		return clockObservation{display: targetDisplay, confirmed: c.confirmed, hasConfirmed: c.hasConfirmed, seeking: true}
	}
	if !c.seekUntil.IsZero() {
		c.clearSeek()
	}
	if engineSeeking {
		return clockObservation{display: st.Position, confirmed: c.confirmed, hasConfirmed: c.hasConfirmed, seeking: true}
	}

	raw := st.Position
	prevPos := prev.Position
	if c.hasConfirmed {
		prevPos = c.confirmed
	}
	if c.offset > 0 {
		if c.isMainClockRecovery(raw, st.Duration, now, rate, prev.Playing && st.Playing) {
			c.offset = 0
			c.confirm(raw, raw, now)
			return clockObservation{display: raw, confirmed: raw, hasConfirmed: true}
		}
		if prev.Ready && !prev.Ended && prev.Duration == st.Duration && c.lastRaw >= 90*time.Second && raw <= 5*time.Second {
			c.offset = min(st.Duration, c.offset+c.lastRaw)
			pos := min(st.Duration, c.offset+raw)
			c.confirm(raw, pos, now)
			return clockObservation{display: pos, confirmed: pos, hasConfirmed: true}
		}
		pos := min(st.Duration, c.offset+raw)
		c.confirm(raw, pos, now)
		return clockObservation{display: pos, confirmed: pos, hasConfirmed: true}
	}
	if prev.Ready && !prev.Ended && prev.Duration == st.Duration &&
		prevPos >= 90*time.Second && raw <= 5*time.Second {
		c.offset = prevPos
		pos := min(st.Duration, c.offset+raw)
		c.confirm(raw, pos, now)
		return clockObservation{display: pos, confirmed: pos, hasConfirmed: true}
	}
	c.confirm(raw, raw, now)
	return clockObservation{display: raw, confirmed: raw, hasConfirmed: true}
}

func (c *episodeClock) normalize(prev videoplayer.State, st *videoplayer.State) {
	obs := c.observe(prev, *st, c.now(), 1)
	if !st.Ready || st.Error != "" || st.Ended || st.Duration <= 0 {
		return
	}
	if obs.seeking && c.seekTarget < 15*time.Second {
		return
	}
	st.Position = obs.display
}
