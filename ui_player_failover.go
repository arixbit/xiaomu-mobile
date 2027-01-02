package main

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/pan"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

const (
	failoverTargetLine = iota + 1
	failoverTargetSource
)

const failoverNoticeDuration = 8 * time.Second

var (
	startupTimeoutOptions = []int{10, 15, 20, 30}
	afterPlayerFunc       = time.AfterFunc
)

type failoverTarget struct {
	kind    int
	lineIdx int
	srcIdx  int
	label   string
}

type failoverUndoState struct {
	srcIdx         int
	lineIdx        int
	epIdx          int
	lineName       string
	epName         string
	startPos       float64
	failedEntryKey string
	failRecorded   <-chan struct{}
	fromLabel      string
	toLabel        string
	reason         string
	expiresAt      time.Time
}

func (u *failoverUndoState) message() string {
	if u == nil {
		return ""
	}
	if u.fromLabel != "" {
		return fmt.Sprintf("「%s」%s，已切到「%s」", u.fromLabel, u.reason, u.toLabel)
	}
	return fmt.Sprintf("%s，已自动切到「%s」", u.reason, u.toLabel)
}

func (s *shell) loadPlayerFailoverPrefs(p *playerState) {
	p.autoFailover = true
	timeoutSec := app.DefaultStartupTimeoutSec
	if s.svc != nil {
		_, _ = s.svc.GetSetting(app.SettingAutoFailover, &p.autoFailover)
		_, _ = s.svc.GetSetting(app.SettingStartupTimeoutSec, &timeoutSec)
		p.sourceHealth = s.svc.SourceHealthMap()
		p.sourceLatencies = s.svc.SourceLatencyMap()
	}
	p.startupTimeout = time.Duration(app.NormalizeStartupTimeoutSec(timeoutSec)) * time.Second
}

func (p *playerState) effectiveStartupTimeout() time.Duration {
	if p.startupTimeout > 0 {
		return p.startupTimeout
	}
	return time.Duration(app.DefaultStartupTimeoutSec) * time.Second
}

func (p *playerState) cancelPlaybackTimeout() {
	p.failoverToken++
	p.stall.stopProbe()
	p.stall.offerRetry = false
	if p.failoverTimer != nil {
		p.failoverTimer.Stop()
		p.failoverTimer = nil
	}
}

func (s *shell) armStartupTimeout(p *playerState, generation uint64) {
	p.cancelPlaybackTimeout()
	if p.live || p.mediaSession != nil || p.closing || s.playbackInactive || p.backgroundPaused {
		return
	}
	timeout := p.effectiveStartupTimeout()
	token := p.failoverToken
	p.failoverTimer = afterPlayerFunc(timeout, func() {
		s.update(func() {
			s.handleStartupTimeout(p, generation, token)
		})
	})
}

func (s *shell) handleStartupTimeout(p *playerState, generation, token uint64) {
	if s.player != p || p.closing || p.openGeneration != generation || p.failoverToken != token {
		return
	}
	if p.started || s.playbackInactive || p.backgroundPaused || !p.opening && !p.playRequested() {
		return
	}
	if !p.opening && p.player == nil {
		return
	}
	if s.playbackTimeoutDeferred(p) {
		s.armStartupTimeout(p, generation)
		return
	}
	if v, ok := p.player.(mpvSnapshotter); ok && s.acceptNativePause(p, v.Snapshot()) {
		return
	}
	if s.restoreOriginal(p, nil, "去广起播超时，已恢复原版") {
		return
	}
	s.handlePlaybackFailure(p, "起播超时", true, nil)
}

// shouldSkipFailover returns true for errors that require user action or
// reflect platform limitations rather than a broken stream/source.
func shouldSkipFailover(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return true
	}
	if p, ok := pan.AuthRequiredProvider(err); ok && p == pan.ProviderQuark {
		return true
	}
	var failure *library.Failure
	if errors.As(err, &failure) {
		return failure.Class == library.ClassAuth || failure.Class == library.ClassPlatform
	}
	return false
}

func (p *playerState) currentOriginLabel() string {
	src, hasSrc := p.currentSource()
	line, hasLine := p.currentLine()
	switch {
	case hasSrc && src.label != "" && hasLine && line.Name != "" && len(p.detail.Sources) > 1:
		return src.label + "·" + line.Name
	case hasSrc && src.label != "":
		return src.label
	case hasLine && line.Name != "":
		return line.Name
	default:
		return ""
	}
}

// pickFailoverTarget chooses the best next line on the current source, or
// otherwise the best next healthy/fastest source for this title.
func pickFailoverTarget(p *playerState, now time.Time) (failoverTarget, bool) {
	if p == nil || p.live || p.mediaSession != nil {
		return failoverTarget{}, false
	}
	curEpName := ""
	if ep, ok := p.currentEpisode(); ok {
		curEpName = ep.Name
	}
	// 1. Try another line on the current source that has the current episode.
	if n := len(p.detail.Sources); n > 1 && !p.needsSourceDetail {
		for offset := 1; offset < n; offset++ {
			li := (p.lineIdx + offset) % n
			line := p.detail.Sources[li]
			if len(line.Episodes) == 0 {
				continue
			}
			if curEpName == "" || episodeIndexByName(line.Episodes, curEpName) >= 0 {
				label := line.Name
				if label == "" {
					label = fmt.Sprintf("线路%d", li+1)
				}
				return failoverTarget{kind: failoverTargetLine, lineIdx: li, label: label}, true
			}
		}
	}
	// 2. Try another source sorted by health, preferred status, and latency.
	type candidate struct {
		idx       int
		src       detailSource
		degraded  bool
		latency   time.Duration
		failCount int
	}
	var cands []candidate
	for i, src := range p.sources {
		if i == p.srcIdx {
			continue
		}
		ek := safeEntryKey(src.entry)
		h := p.sourceHealth[ek]
		degraded := src.degraded || app.IsSourceDegraded(h, now)
		lat := src.latency
		if lat <= 0 && ek != "" {
			lat = p.sourceLatencies[ek]
		}
		cands = append(cands, candidate{
			idx:       i,
			src:       src,
			degraded:  degraded,
			latency:   lat,
			failCount: max(src.consecutiveFailures, h.ConsecutiveFailures),
		})
	}
	if len(cands) == 0 {
		return failoverTarget{}, false
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.degraded != b.degraded {
			return !a.degraded
		}
		if !a.degraded && a.src.preferred != b.src.preferred {
			return a.src.preferred
		}
		if a.degraded && a.failCount != b.failCount {
			return a.failCount < b.failCount
		}
		aKnown, bKnown := a.latency > 0, b.latency > 0
		if aKnown != bKnown {
			return aKnown
		}
		if aKnown && a.latency != b.latency {
			return a.latency < b.latency
		}
		return false
	})
	best := cands[0]
	label := best.src.label
	if label == "" {
		label = fmt.Sprintf("源%d", best.idx+1)
	}
	return failoverTarget{kind: failoverTargetSource, srcIdx: best.idx, label: label}, true
}

func (s *shell) recordSourceFailureOnce(p *playerState) (string, <-chan struct{}) {
	if p.live || p.mediaSession != nil {
		return "", nil
	}
	if p.recordedFailGen == p.openGeneration {
		src, _ := p.currentSource()
		return safeEntryKey(src.entry), nil
	}
	p.recordedFailGen = p.openGeneration
	src, ok := p.currentSource()
	if !ok {
		return "", nil
	}
	entryKey := safeEntryKey(src.entry)
	if entryKey == "" {
		return "", nil
	}
	if p.sourceHealth == nil {
		p.sourceHealth = map[string]store.SourceHealth{}
	}
	h := p.sourceHealth[entryKey]
	h.EntryKey = entryKey
	h.ConsecutiveFailures++
	h.TotalFailures++
	h.LastFailureAt = time.Now().Unix()
	p.sourceHealth[entryKey] = h
	p.sources[p.srcIdx].consecutiveFailures = h.ConsecutiveFailures
	p.sources[p.srcIdx].degraded = app.IsSourceDegraded(h, time.Now())
	if s.svc != nil {
		title := p.title
		done := make(chan struct{})
		go logging.Guard("recordSourceFailure", func() {
			defer close(done)
			_ = s.svc.RecordSourcePlaybackFailure(title, entryKey)
		})
		return entryKey, done
	}
	return entryKey, nil
}

func (s *shell) recordSourceSuccessOnce(p *playerState) {
	if p.live || p.mediaSession != nil || p.recordedReadyGen == p.openGeneration {
		return
	}
	p.recordedReadyGen = p.openGeneration
	src, ok := p.currentSource()
	if !ok {
		return
	}
	line, _ := p.currentLine()
	entryKey := safeEntryKey(src.entry)
	if entryKey == "" {
		return
	}
	if p.sourceHealth == nil {
		p.sourceHealth = map[string]store.SourceHealth{}
	}
	h := p.sourceHealth[entryKey]
	h.EntryKey = entryKey
	h.ConsecutiveFailures = 0
	h.TotalSuccesses++
	h.LastSuccessAt = time.Now().Unix()
	p.sourceHealth[entryKey] = h
	p.sources[p.srcIdx].consecutiveFailures = 0
	p.sources[p.srcIdx].degraded = false
	if s.svc != nil {
		title, lineName := p.title, line.Name
		go logging.Guard("recordSourceSuccess", func() {
			_ = s.svc.RecordSourcePlaybackSuccess(title, entryKey, lineName)
		})
	}
	if p.failoverUndo != nil {
		p.failoverUndo.expiresAt = time.Now().Add(failoverNoticeDuration)
	}
}

// handlePlaybackFailure records a source failure and, if enabled and not yet
// used for this attempt, automatically switches once to the next line or source.
// Returns true when an automatic switch has been started.
func (s *shell) handlePlaybackFailure(p *playerState, reason string, isTimeout bool, origErr error) bool {
	p.cancelPlaybackTimeout()
	if p.live || p.mediaSession != nil || p.closing || s.playbackInactive || p.backgroundPaused {
		return false
	}
	if shouldSkipFailover(origErr) {
		return false
	}
	if p.autoFailover && !p.failoverUsed {
		if target, ok := pickFailoverTarget(p, time.Now()); ok {
			s.startFailover(p, target, reason, nil)
			return true
		}
	}
	s.recordSourceFailureOnce(p)
	if isTimeout {
		p.opening = false
		if p.cancel != nil {
			p.cancel()
			p.cancel = nil
		}
		s.teardownEngine(p)
		p.openErr = "起播超时，检查网络或换个源试试"
	}
	return false
}

func (s *shell) startFailover(p *playerState, target failoverTarget, reason string, prepared *catalog.Detail) {
	keepPos := p.sourcePosition()
	lineName, epName := "", ""
	if line, ok := p.currentLine(); ok {
		lineName = line.Name
	}
	if ep, ok := p.currentEpisode(); ok {
		epName = ep.Name
	}
	var li, ei int
	if prepared != nil {
		var matched bool
		li, ei, matched = findSourceEpisode(*prepared, epName)
		if !matched {
			return
		}
	}
	failedEntryKey, failRecorded := s.recordSourceFailureOnce(p)
	p.failoverUndo = &failoverUndoState{
		srcIdx:         p.srcIdx,
		lineIdx:        p.lineIdx,
		epIdx:          p.epIdx,
		lineName:       lineName,
		epName:         epName,
		startPos:       keepPos,
		failedEntryKey: failedEntryKey,
		failRecorded:   failRecorded,
		fromLabel:      p.currentOriginLabel(),
		toLabel:        target.label,
		reason:         reason,
		expiresAt:      time.Now().Add(failoverNoticeDuration),
	}
	p.failoverUsed = true
	p.skipNotice = nil
	if target.kind == failoverTargetLine {
		s.selectPlayerLineKeepPosition(p, target.lineIdx, keepPos)
	} else if prepared != nil {
		s.teardownEngine(p)
		p.srcIdx, p.detail, p.needsSourceDetail = target.srcIdx, *prepared, false
		p.lineIdx, p.epIdx, p.startPos = li, ei, keepPos
		p.contentStart = true
		p.epRevealed, p.epRangeSet = -1, false
		s.reloadPlayerSkipMarker(p)
		s.openEpisode(p, true)
	} else {
		p.srcIdx = target.srcIdx
		s.loadPlayerSourceKeeping(p, "", epName, keepPos)
	}
}

func (s *shell) selectPlayerLineKeepPosition(p *playerState, idx int, keepPos float64) {
	if p.closing {
		return
	}
	keep := ""
	if ep, ok := p.currentEpisode(); ok {
		keep = ep.Name
	}
	s.teardownEngine(p)
	p.lineIdx = idx
	p.epIdx = 0
	if line, ok := p.currentLine(); ok {
		if ei := episodeIndexByName(line.Episodes, keep); ei >= 0 {
			p.epIdx = ei
		}
	}
	p.epRevealed = -1
	p.startPos = keepPos
	p.contentStart = true
	s.openCurrentEpisode(p)
}

// revertFailover restores the previous source/line and rolls back its failure penalty.
func (s *shell) revertFailover(p *playerState) {
	undo := p.failoverUndo
	if undo == nil || p.closing {
		return
	}
	p.failoverUndo = nil
	// Keep failoverUsed = true so restoring a slow source won't immediately re-trigger failover.
	p.failoverUsed = true
	if undo.failedEntryKey != "" {
		if h, ok := p.sourceHealth[undo.failedEntryKey]; ok {
			if h.ConsecutiveFailures > 0 {
				h.ConsecutiveFailures--
			}
			if h.TotalFailures > 0 {
				h.TotalFailures--
			}
			p.sourceHealth[undo.failedEntryKey] = h
			if undo.srcIdx >= 0 && undo.srcIdx < len(p.sources) {
				p.sources[undo.srcIdx].consecutiveFailures = h.ConsecutiveFailures
				p.sources[undo.srcIdx].degraded = app.IsSourceDegraded(h, time.Now())
			}
		}
		if s.svc != nil {
			ek := undo.failedEntryKey
			wait := undo.failRecorded
			go logging.Guard("revertSourceFailure", func() {
				if wait != nil {
					<-wait
				}
				_ = s.svc.RevertSourcePlaybackFailure(ek)
			})
		}
	}
	if undo.srcIdx == p.srcIdx && !p.needsSourceDetail {
		s.teardownEngine(p)
		p.lineIdx = undo.lineIdx
		p.epIdx = undo.epIdx
		p.startPos = undo.startPos
		p.contentStart = true
		p.epRevealed = -1
		s.openCurrentEpisode(p)
		return
	}
	if undo.srcIdx >= 0 && undo.srcIdx < len(p.sources) {
		p.srcIdx = undo.srcIdx
		s.loadPlayerSourceKeeping(p, undo.lineName, undo.epName, undo.startPos)
	}
}

// stageActionToast renders an unobtrusive floating notice on the video stage
// for automatic failover or intro/outro skip with an optional one-tap undo button.
func (s *shell) stageActionToast(p *playerState, fullscreen bool, now time.Time) {
	// Expiring a notice must not remount the slider under a held finger.
	clock := ui.NewSignal(now)
	ui.Dynamic(func() {
		s.renderActionToast(p, fullscreen, clock)
	})
}

func (s *shell) renderActionToast(p *playerState, fullscreen bool, clock *ui.Signal[time.Time]) {
	now := clock.Get()
	var text, actionLabel string
	var onAction, onDismiss func()
	var expiresAt time.Time

	switch {
	case p.ads.tailTimer == nil && p.failoverUndo != nil && (p.opening || now.Before(p.failoverUndo.expiresAt)):
		text = p.failoverUndo.message()
		actionLabel = "切回原源"
		expiresAt = p.failoverUndo.expiresAt
		onAction = func() { s.revertFailover(p) }
		onDismiss = func() { p.failoverUndo = nil }
	case p.skipNotice != nil && now.Before(p.skipNotice.expiresAt):
		text = p.skipNotice.message
		actionLabel = p.skipNotice.actionLabel
		expiresAt = p.skipNotice.expiresAt
		notice := p.skipNotice
		onAction = func() {
			if s.player == p && p.skipNotice == notice {
				s.undoLastSkip(p)
			}
		}
		onDismiss = func() {
			if s.player == p && p.skipNotice == notice {
				p.skipNotice = nil
				s.finishTailReplay(p, p.engineGeneration)
			}
		}
	default:
		if p.failoverUndo != nil && !p.opening && !now.Before(p.failoverUndo.expiresAt) {
			p.failoverUndo = nil
		}
		if p.skipNotice != nil && !now.Before(p.skipNotice.expiresAt) {
			p.skipNotice = nil
		}
		return
	}

	c := ui.Current()
	insets := c.SafeArea().Peek()
	bottom := float32(54)
	if fullscreen {
		bottom = insets.Bottom + 76
	}
	left := insets.Left + 12
	right := insets.Right + 12

	if !expiresAt.IsZero() && expiresAt.After(now) && !(p.failoverUndo != nil && p.opening) {
		ui.OnCleanup(c.After(expiresAt.Sub(now), func() {
			if s.player == p {
				clock.Set(c.Now())
			}
		}))
	}

	ui.Row().Style(
		style.Position(style.Absolute),
		style.Left(left), style.Right(right), style.Bottom(bottom),
		style.Justify(style.Start),
	).PassThrough(true).Children(func() {
		ui.Row().Style(
			style.Align(style.Center), style.Gap(8),
			style.Background(colGlassPanel),
			style.BorderWidth(1), style.BorderColor(colGlassBorder),
			style.Radius(999), style.Padding(6, 12),
			style.MaxWidth(style.Percent(100)),
		).Children(func() {
			ui.Text(text).Style(
				style.FontSize(12), style.TextColor(colText),
				style.SingleLine(true), style.MaxLines(1),
				style.Shrink(1), style.MinWidth(0),
			)
			if actionLabel != "" {
				ui.Text(actionLabel).Style(
					style.FontSize(12), style.FontWeight(style.Bold),
					style.TextColor(colAccentLt),
					style.Background(colAccentSft),
					style.Radius(999), style.Padding(3, 9),
					style.NoShrink(true),
				).Role(ui.RoleButton).OnClick(s.action(onAction))
			}
			ui.Text("✕").Style(
				style.FontSize(12), style.TextColor(colMuted),
				style.Padding(2, 4), style.NoShrink(true),
			).Role(ui.RoleButton).Label("关闭提示").OnClick(s.action(onDismiss))
		})
	})
}
