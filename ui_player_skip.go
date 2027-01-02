package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

const (
	skipUndoNone = iota
	skipUndoIntro
	skipUndoOutro
	skipUndoAd
)

const (
	skipNoticeDuration  = 6 * time.Second
	skipConfirmDuration = 4 * time.Second
)

type skipNoticeState struct {
	message     string
	actionLabel string
	undoKind    int
	prevEpIdx   int
	prevPos     float64
	expiresAt   time.Time
}

func playerSkipScope(p *playerState) (scopeKey, nameKey, entryKey string) {
	if p == nil || p.live {
		return "", "", ""
	}
	nameKey = store.NameKey(p.title)
	if nameKey == "" {
		return "", "", ""
	}
	if p.mediaSession != nil {
		serverID := p.mediaSession.Product.StorageServerID(p.mediaSession.ServerID)
		return app.MediaSkipScopeKey(p.title, serverID, p.mediaSeriesID), nameKey, serverID + ":" + p.mediaSeriesID
	}
	if src, ok := p.currentSource(); ok {
		ek := safeEntryKey(src.entry)
		return app.SiteSkipScopeKey(p.title, ek), nameKey, ek
	}
	return app.SiteSkipScopeKey(p.title, ""), nameKey, ""
}

func (s *shell) loadPlayerSkipState(p *playerState) {
	p.skipGlobalEnabled = true
	if s.svc != nil {
		_, _ = s.svc.GetSetting(app.SettingSkipIntroOutro, &p.skipGlobalEnabled)
	}
	s.reloadPlayerSkipMarker(p)
}

func (s *shell) reloadPlayerSkipMarker(p *playerState) {
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker = store.SkipMarker{
		ScopeKey: scopeKey,
		NameKey:  nameKey,
		EntryKey: entryKey,
		Enabled:  true,
	}
	if scopeKey == "" || s.svc == nil {
		return
	}
	// Switching sources can race a save. A pending clear keeps the defaults.
	s.skipWrites.mu.Lock()
	pending, writing := s.skipWrites.latest[scopeKey]
	s.skipWrites.mu.Unlock()
	if writing {
		if pending != nil {
			p.skipMarker = *pending
		}
	} else if m, found, err := s.svc.GetSkipMarker(scopeKey); err == nil && found {
		p.skipMarker = m
	}
	p.syncSkipDrafts()
}

func (p *playerState) syncSkipDrafts() {
	if p.skipMarker.IntroSec > 0 {
		p.skipIntroDraft = formatClock(time.Duration(p.skipMarker.IntroSec) * time.Second)
	} else {
		p.skipIntroDraft = ""
	}
	if p.skipMarker.OutroSec > 0 {
		p.skipOutroDraft = formatClock(time.Duration(p.skipMarker.OutroSec) * time.Second)
	} else {
		p.skipOutroDraft = ""
	}
	p.skipDraftRev++
}

// parseSkipDuration accepts seconds (e.g. "90") or m:ss (e.g. "1:30" / "1：30").
// An empty string means 0 (clear).
func parseSkipDuration(raw string) (float64, bool) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "：", ":"))
	if s == "" {
		return 0, true
	}
	if strings.Contains(s, ":") {
		parts := strings.Split(s, ":")
		if len(parts) != 2 {
			return 0, false
		}
		mins, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		secs, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil || mins < 0 || secs < 0 {
			return 0, false
		}
		return float64(mins*60 + secs), true
	}
	secs, err := strconv.Atoi(s)
	if err != nil || secs < 0 {
		return 0, false
	}
	return float64(secs), true
}

func (s *shell) setIntroSeconds(p *playerState, sec float64) {
	if p == nil || p.live {
		return
	}
	sec = math.Round(sec)
	if sec <= 0 {
		p.skipMarker.IntroSec = 0
		p.syncSkipDrafts()
		if !p.hasSkipMarkers() {
			s.deleteSkipMarkerStore(p.skipScopeKey)
		} else {
			s.persistSkipMarker(p.skipMarker)
		}
		s.showSkipConfirm(p, "已取消片头跳过")
		return
	}
	dur := p.originalDuration()
	if dur > 0 {
		maxAllowed := dur - 10
		if p.skipMarker.OutroSec > 0 {
			maxAllowed = min(maxAllowed, dur-p.skipMarker.OutroSec-5)
		}
		if maxAllowed < 1 {
			s.showSkipConfirm(p, "片长过短，无法设置片头")
			p.syncSkipDrafts()
			return
		}
		if sec > maxAllowed {
			sec = math.Floor(maxAllowed)
		}
	}
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker.ScopeKey = scopeKey
	p.skipMarker.NameKey = nameKey
	p.skipMarker.EntryKey = entryKey
	p.skipMarker.IntroSec = sec
	p.skipMarker.Enabled = true
	p.skipIntroDone = true
	p.syncSkipDrafts()
	s.persistSkipMarker(p.skipMarker)
	s.showSkipConfirm(p, fmt.Sprintf("已设片头 %s，下集自动跳过", formatClock(time.Duration(sec)*time.Second)))
}

func (s *shell) setOutroSeconds(p *playerState, sec float64) {
	if p == nil || p.live {
		return
	}
	sec = math.Round(sec)
	if sec <= 0 {
		p.skipMarker.OutroSec = 0
		p.syncSkipDrafts()
		if !p.hasSkipMarkers() {
			s.deleteSkipMarkerStore(p.skipScopeKey)
		} else {
			s.persistSkipMarker(p.skipMarker)
		}
		s.showSkipConfirm(p, "已取消片尾跳过")
		return
	}
	dur := p.originalDuration()
	if dur > 0 {
		maxAllowed := dur - 10
		if p.skipMarker.IntroSec > 0 {
			maxAllowed = min(maxAllowed, dur-p.skipMarker.IntroSec-5)
		}
		if maxAllowed < 1 {
			s.showSkipConfirm(p, "片长过短，无法设置片尾")
			p.syncSkipDrafts()
			return
		}
		if sec > maxAllowed {
			sec = math.Floor(maxAllowed)
		}
	}
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker.ScopeKey = scopeKey
	p.skipMarker.NameKey = nameKey
	p.skipMarker.EntryKey = entryKey
	p.skipMarker.OutroSec = sec
	p.skipMarker.Enabled = true
	p.skipOutroDone = true
	p.syncSkipDrafts()
	s.persistSkipMarker(p.skipMarker)
	s.showSkipConfirm(p, fmt.Sprintf("已设片尾（距结尾 %s），下集自动跳过", formatClock(time.Duration(sec)*time.Second)))
}

func (s *shell) applySkipDraft(p *playerState, outro bool) {
	raw := p.skipIntroDraft
	if outro {
		raw = p.skipOutroDraft
	}
	sec, ok := parseSkipDuration(raw)
	if !ok {
		p.syncSkipDrafts()
		s.showSkipConfirm(p, "请输入秒数（如 90）或 分:秒（如 1:30）")
		return
	}
	if outro {
		s.setOutroSeconds(p, sec)
	} else {
		s.setIntroSeconds(p, sec)
	}
}

func (s *shell) deleteSkipMarkerStore(scopeKey string) {
	s.queueSkipMarker(scopeKey, nil)
}

func (p *playerState) hasSkipMarkers() bool {
	return p.skipMarker.IntroSec > 0 || p.skipMarker.OutroSec > 0
}

func (p *playerState) skipActive() bool {
	return p.skipGlobalEnabled && p.skipMarker.Enabled
}

func (s *shell) persistSkipMarker(m store.SkipMarker) {
	s.queueSkipMarker(m.ScopeKey, &m)
}

// One writer per scope. Each edit replaces the pending snapshot (nil clears
// it), so an older save cannot overtake a newer save or resurrect a deletion.
type skipMarkerWrites struct {
	mu     sync.Mutex
	latest map[string]*store.SkipMarker
}

func (s *shell) queueSkipMarker(key string, m *store.SkipMarker) {
	if s.svc == nil || key == "" {
		return
	}
	w := &s.skipWrites
	w.mu.Lock()
	if w.latest == nil {
		w.latest = make(map[string]*store.SkipMarker)
	}
	_, writing := w.latest[key]
	w.latest[key] = m
	w.mu.Unlock()
	if writing {
		return
	}
	go logging.Guard("saveSkipMarker", func() {
		for {
			var err error
			if m == nil {
				err = s.svc.DeleteSkipMarker(key)
			} else {
				err = s.svc.SaveSkipMarker(*m)
			}
			if err != nil {
				logging.Warn(context.Background(), "skip marker write failed")
			}
			w.mu.Lock()
			next := w.latest[key]
			if next == m {
				delete(w.latest, key)
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
			m = next
		}
	})
}

func (s *shell) showSkipConfirm(p *playerState, msg string) {
	p.skipNotice = &skipNoticeState{
		message:   msg,
		expiresAt: time.Now().Add(skipConfirmDuration),
	}
}

func (s *shell) markIntroEnd(p *playerState) {
	if p == nil || p.live || !p.vp.Ready {
		if p != nil && !p.live {
			s.showSkipConfirm(p, "开始播放后再标记片头")
		}
		return
	}
	pos := p.originalPosition()
	dur := p.originalDuration()
	if pos < 1 {
		s.showSkipConfirm(p, "播放超过 1 秒后再标记片头")
		return
	}
	if dur > 0 && pos >= dur-10 {
		s.showSkipConfirm(p, "当前位置接近结尾，无法设为片头")
		return
	}
	if p.skipMarker.OutroSec > 0 && dur > 0 && pos >= dur-p.skipMarker.OutroSec-5 {
		s.showSkipConfirm(p, "片头结束不能晚于片尾开始")
		return
	}
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker.ScopeKey = scopeKey
	p.skipMarker.NameKey = nameKey
	p.skipMarker.EntryKey = entryKey
	p.skipMarker.IntroSec = math.Round(pos)
	p.skipMarker.Enabled = true
	p.skipIntroDone = true
	p.syncSkipDrafts()
	s.persistSkipMarker(p.skipMarker)
	s.showSkipConfirm(p, fmt.Sprintf("已记片头 %s，下集自动跳过", formatClock(time.Duration(p.skipMarker.IntroSec)*time.Second)))
}

func (s *shell) markOutroStart(p *playerState) {
	if p == nil || p.live || !p.vp.Ready || p.vp.Duration <= 0 {
		if p != nil && !p.live {
			s.showSkipConfirm(p, "获取片长后再标记片尾")
		}
		return
	}
	pos := p.originalPosition()
	dur := p.originalDuration()
	outroSec := dur - pos
	if pos < 10 {
		s.showSkipConfirm(p, "播放位置太靠前，无法设为片尾")
		return
	}
	if outroSec < 5 {
		s.showSkipConfirm(p, "已接近结尾，请稍往前标记片尾")
		return
	}
	if p.skipMarker.IntroSec > 0 && pos <= p.skipMarker.IntroSec+5 {
		s.showSkipConfirm(p, "片尾开始不能早于片头结束")
		return
	}
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker.ScopeKey = scopeKey
	p.skipMarker.NameKey = nameKey
	p.skipMarker.EntryKey = entryKey
	p.skipMarker.OutroSec = math.Round(outroSec)
	p.skipMarker.Enabled = true
	p.skipOutroDone = true
	p.syncSkipDrafts()
	s.persistSkipMarker(p.skipMarker)
	s.showSkipConfirm(p, fmt.Sprintf("已记片尾（距结尾 %s），下集自动跳过", formatClock(time.Duration(p.skipMarker.OutroSec)*time.Second)))
}

func (s *shell) toggleShowSkipEnabled(p *playerState) {
	if p == nil || p.live {
		return
	}
	if p.skipActive() {
		p.skipMarker.Enabled = false
		s.showSkipConfirm(p, "已关闭本剧自动跳过")
	} else {
		p.skipMarker.Enabled = true
		if !p.skipGlobalEnabled {
			p.skipGlobalEnabled = true
			s.saveSetting(app.SettingSkipIntroOutro, true)
		}
		s.showSkipConfirm(p, "已开启本剧自动跳过")
	}
	if p.hasSkipMarkers() {
		s.persistSkipMarker(p.skipMarker)
	}
}

func (s *shell) clearSkipMarker(p *playerState) {
	if p == nil || p.live {
		return
	}
	scopeKey := p.skipScopeKey
	p.skipMarker.IntroSec = 0
	p.skipMarker.OutroSec = 0
	p.skipMarker.Enabled = true
	p.skipNotice = nil
	p.syncSkipDrafts()
	s.deleteSkipMarkerStore(scopeKey)
	s.showSkipConfirm(p, "已清除本剧片头片尾标记")
}

// noteManualSeek prevents automatic intro/outro skipping from fighting an
// explicit user seek into the intro or outro region.
func (p *playerState) noteManualSeek(target time.Duration) {
	sec := p.ads.plan.ToOriginal(target).Seconds()
	if p.skipMarker.IntroSec > 0 && sec < p.skipMarker.IntroSec {
		p.skipIntroDone = true
	}
	if p.skipMarker.OutroSec > 0 && p.vp.Duration > 0 && sec >= p.originalDuration()-p.skipMarker.OutroSec {
		p.skipOutroDone = true
	}
}

// maybeApplyAutoSkip checks whether the current playback position should
// automatically skip the remembered intro or outro. Returns true when it
// triggered a seek or episode change.
func (s *shell) maybeApplyAutoSkip(p *playerState, st videoplayer.State, now time.Time) bool {
	if p == nil || p.live || p.closing || s.playbackInactive || p.backgroundPaused ||
		!st.Ready || st.Ended || st.Error != "" || p.seekDragging || p.stall.seeking || p.resumeTarget > 0 || p.needsResumeSeek() || p.engineSeeking ||
		(p.usesEpisodeClock() && p.ads.clock.seekPending(now)) {
		return false
	}
	if !p.skipActive() {
		return false
	}
	pos := p.ads.plan.ToOriginal(st.Position).Seconds()
	dur := st.Duration.Seconds()
	if len(p.ads.plan.Cuts) > 0 {
		dur = p.originalDuration()
	}

	// 1. Intro auto-skip: only on fresh episode starts (startPos < 5s) when
	// playback is still inside the marked intro region.
	if !p.skipIntroDone && p.skipMarker.IntroSec > 0 && p.player != nil {
		if p.startPos < 5 && (dur <= 0 || p.skipMarker.IntroSec < dur-10) && pos < p.skipMarker.IntroSec-0.5 {
			p.skipIntroDone = true
			target := p.ads.plan.ToPlayback(time.Duration(p.skipMarker.IntroSec * float64(time.Second)))
			p.seekPlayback(p.player, target)
			p.skipNotice = &skipNoticeState{
				message:     fmt.Sprintf("已跳过片头 %s", formatClock(target)),
				actionLabel: "撤销",
				undoKind:    skipUndoIntro,
				prevPos:     pos,
				expiresAt:   now.Add(skipNoticeDuration),
			}
			return true
		}
	}

	// 2. Outro auto-skip: only while actively playing when a next episode exists.
	if !p.skipOutroDone && p.skipMarker.OutroSec > 0 && st.Playing && dur > 0 {
		line, ok := p.currentLine()
		if ok && p.epIdx+1 < len(line.Episodes) {
			outroStart := dur - p.skipMarker.OutroSec
			if outroStart > 10 && outroStart > p.skipMarker.IntroSec+5 && pos >= outroStart && pos < dur-1 {
				prevEpIdx := p.epIdx
				nextName := line.Episodes[p.epIdx+1].Name
				p.skipOutroDone = true
				msg := "已跳过片尾，进入下一集"
				if nextName != "" {
					msg = fmt.Sprintf("已跳过片尾，进入%s", nextName)
				}
				notice := &skipNoticeState{
					message:     msg,
					actionLabel: "撤销",
					undoKind:    skipUndoOutro,
					prevEpIdx:   prevEpIdx,
					prevPos:     pos,
					expiresAt:   now.Add(skipNoticeDuration),
				}
				s.switchPlayerEpisode(p.epIdx + 1)
				p.skipNotice = notice
				return true
			}
		}
	}
	return false
}

// undoLastSkip reverses the most recent automatic intro or outro skip and
// suppresses re-triggering for the remainder of that episode.
func (s *shell) undoLastSkip(p *playerState) {
	if p == nil || p.skipNotice == nil || p.closing {
		return
	}
	n := p.skipNotice
	p.skipNotice = nil
	switch n.undoKind {
	case skipUndoAd:
		s.restoreOriginal(p, &n.prevPos, "已切到原版")
	case skipUndoIntro:
		p.skipIntroDone = true
		if p.player != nil {
			p.seekPlayback(p.player, p.ads.plan.ToPlayback(time.Duration(n.prevPos*float64(time.Second))))
		}
	case skipUndoOutro:
		line, ok := p.currentLine()
		if !ok || n.prevEpIdx < 0 || n.prevEpIdx >= len(line.Episodes) {
			return
		}
		s.teardownEngine(p)
		p.epIdx = n.prevEpIdx
		p.startPos = n.prevPos
		p.skipIntroDone = true
		p.skipOutroDone = true
		p.failoverUsed = false
		s.openEpisode(p, true)
	}
}

var playerRateChoices = []float64{0.5, 0.75, 1, 1.25, 1.5, 2}

func (s *shell) playbackSpeedGrid(p *playerState, cols int) {
	ui.Text("播放倍速").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(colFaint))
	cur := p.rate
	if cur <= 0 {
		cur = 1
	}
	ui.Box().Style(style.Columns(style.Repeat(cols, style.Fr(1))), style.Gap(6), style.Width(style.Fill)).Children(func() {
		for _, rate := range playerRateChoices {
			rate := rate
			on := math.Abs(cur-rate) < 0.01
			bg, fg, brd := style.RGBA(255, 255, 255, 0.05), colText, colLine
			if on {
				bg, fg, brd = style.RGBA(255, 90, 64, 0.22), colAccentLt, style.RGBA(255, 90, 64, 0.52)
			}
			label := playerRateText(rate)
			btn := ui.Row().Style(
				style.Width(style.Fill), style.Height(36),
				style.Align(style.Center), style.Justify(style.Center),
				style.Background(bg), style.BorderWidth(1), style.BorderColor(brd),
				style.Radius(10),
			).Role(ui.RoleButton).Label(label)
			btn.Children(func() {
				txt := ui.Text(label).Style(style.FontSize(12), style.TextColor(fg), style.SingleLine(true))
				if on {
					txt.Style(style.FontWeight(style.Bold))
				}
			})
			btn.OnClick(s.action(func() {
				p.applyPlaybackRate(rate)
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}))
		}
	})
}

func (s *shell) skipEditorRow(p *playerState, title, sub string, outro, compact bool) {
	var sec float64
	var draft *string
	var keyPrefix, inputLabel, minusLabel, plusLabel, nowLabel string
	if outro {
		sec = p.skipMarker.OutroSec
		draft = &p.skipOutroDraft
		keyPrefix, inputLabel = "skip-outro", "片尾时长"
		minusLabel, plusLabel, nowLabel = "片尾减5秒", "片尾加5秒", "片尾取当前"
	} else {
		sec = p.skipMarker.IntroSec
		draft = &p.skipIntroDraft
		keyPrefix, inputLabel = "skip-intro", "片头时长"
		minusLabel, plusLabel, nowLabel = "片头减5秒", "片头加5秒", "片头取当前"
	}
	if p.skipDraftRev == 0 {
		p.syncSkipDrafts()
	}
	inW, inH, btnH := float32(66), float32(32), float32(32)
	nudgeSize := float32(26)
	rowH := float32(50)
	if compact {
		inW, inH, btnH = 54, 28, 28
		nudgeSize = 24
		rowH = 42
	}
	inBG, inFG, inBrd := style.RGBA(255, 255, 255, 0.06), colText, colLine
	if sec > 0 {
		if outro {
			inBG, inFG, inBrd = style.RGBA(252, 206, 98, 0.14), colGold, style.RGBA(252, 206, 98, 0.44)
		} else {
			inBG, inFG, inBrd = colAccentSft, colAccentLt, colAccentBrd
		}
	}
	ui.Row().Style(
		style.Width(style.Fill), style.MinHeight(rowH),
		style.Align(style.Center), style.Gap(8),
		style.BorderColor(colLineSoft), style.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(38), style.Gap(1)).Children(func() {
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(colText), style.SingleLine(true))
			if !compact && sub != "" {
				ui.Text(sub).Style(style.FontSize(10.5), style.TextColor(colFaint), style.SingleLine(true))
			}
		})
		ui.Row().Style(style.Align(style.Center), style.Gap(5), style.NoShrink(true)).Children(func() {
			skipNudgeButton("−", minusLabel, nudgeSize).OnClick(s.action(func() {
				if outro {
					s.setOutroSeconds(p, p.skipMarker.OutroSec-5)
				} else {
					s.setIntroSeconds(p, p.skipMarker.IntroSec-5)
				}
			}))
			in := textInput(draft).
				Placeholder("0:00").
				ReturnKey(ui.ReturnDone).
				OnSubmit(s.action(func() { s.applySkipDraft(p, outro) }))
			in.Key(fmt.Sprintf("%s-%d", keyPrefix, p.skipDraftRev)).Label(inputLabel).Style(
				style.Width(inW), style.Height(inH),
				style.FontSize(12), style.TextColor(inFG), style.TextAlign(style.Center),
				style.Background(inBG), style.BorderWidth(1), style.BorderColor(inBrd),
				style.Radius(999), style.Padding(0, 6), style.NoShrink(true),
			)
			c := ui.Current()
			ui.Watch(c.SafeArea().Get, func(insets, _ ui.Insets) {
				if insets.Bottom > 120 && in.Focused() {
					ui.OnCleanup(c.After(0, func() { in.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center}) }))
				}
			})
			skipNudgeButton("+", plusLabel, nudgeSize).OnClick(s.action(func() {
				if outro {
					s.setOutroSeconds(p, p.skipMarker.OutroSec+5)
				} else {
					s.setIntroSeconds(p, p.skipMarker.IntroSec+5)
				}
			}))
			nowBtn := ui.Row().Style(
				style.Height(btnH), style.Padding(0, 10),
				style.Align(style.Center), style.Justify(style.Center),
				style.Background(style.RGBA(255, 255, 255, 0.06)),
				style.BorderWidth(1), style.BorderColor(colLine),
				style.Radius(999), style.NoShrink(true),
			).Role(ui.RoleButton).Label(nowLabel)
			nowBtn.Children(func() {
				ui.Text("取当前").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(colText), style.SingleLine(true))
			})
			nowBtn.OnClick(s.action(func() {
				if outro {
					s.markOutroStart(p)
				} else {
					s.markIntroEnd(p)
				}
			}))
		})
	})
}

func skipNudgeButton(glyph, label string, size float32) ui.Element {
	btn := ui.Row().Style(
		style.Width(size), style.Height(size),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(style.RGBA(255, 255, 255, 0.06)),
		style.BorderWidth(1), style.BorderColor(colLine),
		style.Radius(size/2), style.NoShrink(true),
	).Role(ui.RoleButton).Label(label)
	btn.Children(func() {
		ui.Text(glyph).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(colText), style.SingleLine(true))
	})
	return btn
}

// portraitSettingsPane renders playback speed (always) and intro/outro skip (for multi-episode titles).
func (s *shell) portraitSettingsPane(p *playerState) {
	if p.live {
		return
	}
	line, _ := p.currentLine()
	multiEp := len(line.Episodes) > 1
	ui.Column().Style(style.Width(style.Fill), style.Padding(4, 16, 16, 16), style.Gap(10)).Children(func() {
		s.playbackSpeedGrid(p, 6)
		s.adControls(p)
		if !multiEp {
			return
		}
		ui.Text("片头片尾跳过").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(colFaint), style.Padding(8, 0, 0, 0))
		s.skipControlsBody(p, false)
	})
}

// landscapeSettingsBody renders speed + intro/outro skip inside the landscape 设置 drawer tab.
func (s *shell) landscapeSettingsBody(p *playerState) {
	if p.live {
		return
	}
	line, _ := p.currentLine()
	multiEp := len(line.Episodes) > 1
	ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(0, 0, 8, 0)).Children(func() {
		s.playbackSpeedGrid(p, 3)
		s.adControls(p)
		if !multiEp {
			return
		}
		ui.Text("片头片尾跳过").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(colFaint), style.Padding(6, 0, 0, 0))
		s.skipControlsBody(p, true)
	})
}

func (s *shell) skipControlsBody(p *playerState, compact bool) {
	if !compact {
		dur := p.originalDuration()
		origPos := func(sec float64) time.Duration {
			return p.ads.plan.ToOriginal(time.Duration(sec * float64(time.Second)))
		}
		introFrac := min(0.45, progressFraction(p.skipMarker.IntroSec, dur))
		outroFrac := min(0.45, progressFraction(p.skipMarker.OutroSec, dur))
		value := p.seekSignal()
		track := ui.Box().Style(style.Width(style.Fill), style.Height(6)).Label("片头片尾进度")
		if dur > 0 {
			ui.Effect(func() {
				value.Get()
				track.Repaint()
			})
		}
		track.Draw(func(paint *ui.Painter, r ui.Rect) {
			y := r.Y + (r.H-4)/2
			paint.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: 4}, style.RGBA(255, 255, 255, 0.12), 2)
			if introFrac > 0 {
				paint.Fill(ui.Rect{X: r.X, Y: y, W: r.W * float32(introFrac), H: 4}, colAccent, 2)
			}
			if outroFrac > 0 {
				w := r.W * float32(outroFrac)
				paint.Fill(ui.Rect{X: r.X + r.W - w, Y: y, W: w, H: 4}, colGold, 2)
			}
			if dur > 0 {
				const markerWidth float32 = 3
				x := r.W*float32(progressFraction(origPos(value.Peek()).Seconds(), dur)) - markerWidth/2
				x = max(0, min(x, r.W-markerWidth))
				paint.Fill(ui.Rect{X: r.X + x, Y: r.Y, W: markerWidth, H: r.H}, style.RGB(255, 255, 255), markerWidth/2)
			}
		})
		introMeta, introColor := "片头 未设", colMuted
		if p.skipMarker.IntroSec > 0 {
			introMeta, introColor = "片头 "+formatClock(time.Duration(p.skipMarker.IntroSec)*time.Second), colAccentLt
		}
		outroMeta, outroColor := "片尾 未设", colMuted
		if p.skipMarker.OutroSec > 0 {
			outroMeta, outroColor = "片尾 -"+formatClock(time.Duration(p.skipMarker.OutroSec)*time.Second), colGold
		}
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(introMeta).Style(style.FontSize(12), style.TextColor(introColor))
			ui.Box().Style(style.Grow(1), style.Basis(0))
			if dur > 0 {
				ui.Text(func() string {
					return formatClock(origPos(value.Get())) + " / " + formatClock(time.Duration(dur*float64(time.Second)))
				}).Style(style.FontSize(11.5), style.TextColor(colFaint))
				ui.Box().Style(style.Grow(1), style.Basis(0))
			}
			ui.Text(outroMeta).Style(style.FontSize(12), style.TextColor(outroColor))
		})
	}
	s.skipEditorRow(p, "片头", "开头跳过", false, compact)
	s.skipEditorRow(p, "片尾", "距结尾", true, compact)
	if !compact {
		ui.Text("支持直接输入秒数（如 90）或 分:秒（如 1:30），± 每次微调 5 秒").Style(style.FontSize(11), style.TextColor(colFaint))
	}
	rowH := float32(46)
	if compact {
		rowH = 40
	}
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(rowH), style.Align(style.Center), style.BorderColor(colLineSoft), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Text("本剧自动跳过").Style(style.FontSize(13), style.TextColor(colText), style.Grow(1), style.Basis(0))
		switchControl(p.skipActive()).Role(ui.RoleCheckBox).Label("本剧自动跳过").Checked(p.skipActive()).OnClick(s.action(func() {
			s.toggleShowSkipEnabled(p)
		}))
	})
	if p.hasSkipMarkers() {
		clearRow := ui.Row().Style(style.Width(style.Fill), style.MinHeight(rowH-2), style.Align(style.Center), style.BorderColor(colLineSoft), style.BorderWidth(1, 0, 0, 0)).Role(ui.RoleButton).Label("清除标记")
		clearRow.Children(func() {
			ui.Text("清除标记").Style(style.FontSize(13), style.TextColor(colMuted), style.Grow(1), style.Basis(0))
			ui.Text("清除").Style(style.FontSize(12), style.TextColor(colFaint))
		})
		clearRow.OnClick(s.action(func() {
			s.clearSkipMarker(p)
		}))
	}
}
