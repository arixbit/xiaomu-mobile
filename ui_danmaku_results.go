package main

import (
	"context"
	"embed"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

//go:embed resources/icons/danmaku/*.png
var danmakuMarkFiles embed.FS

var danmakuPlatformMarks = map[string]ui.ImageSource{
	"B站":   danmakuMark("bilibili.png"),
	"爱奇艺":  danmakuMark("iqiyi.png"),
	"芒果TV": danmakuMark("mango.png"),
	"腾讯视频": danmakuMark("tencent.png"),
	"优酷":   danmakuMark("youku.png"),
}

func danmakuMark(name string) ui.ImageSource {
	data, _ := danmakuMarkFiles.ReadFile("resources/icons/danmaku/" + name)
	image, _ := ui.DecodeImage(data)
	return image
}

func danmakuPlatformMark(c *ui.Context, name string) {
	if mark := danmakuPlatformMarks[name]; mark != nil {
		ui.Image(c, mark).Size(24, 24).Radius(5).Shrink(0).Role(ui.RoleImage).Label(name)
		return
	}
	ui.Text(c, name).FontSize(11).TextColor(colAccentLt).MaxWidth(44).SingleLine().Shrink(0)
}

func (p *playerState) danmakuCurrentCard(c *ui.Context) {
	platform, title := danmakuCandidateLabel(p.dmSource)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(7, 10).
		Background(ui.RGBA(255, 255, 255, 0.06)).Border(1, ui.RGBA(255, 255, 255, 0.09)).
		Radius(12).Margin(0, 0, 6, 0).Children(func() {
		if platform == "弹幕" {
			iconBox(c, 24, colText, iconDanmaku)
		} else {
			danmakuPlatformMark(c, platform)
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Text(c, "当前弹幕").FontSize(11).TextColor(colMuted).Grow(1).Basis(0).MinWidth(0).SingleLine()
				ui.Text(c, danmakuCountNumber(len(p.dmRaw))+" 条").FontSize(11).TextColor(colMuted).Shrink(0)
			})
			danmakuScrollingTitle(c, title)
		})
	})
}

const (
	danmakuCountPending     = -1
	danmakuCountUnavailable = -2
	danmakuCountWorkers     = 3
)

func (p *playerState) danmakuCandidateCountText(id string) string {
	count, known := p.dmCounts[id]
	if id != "" && id == p.dmSource.ID {
		count, known = len(p.dmRaw), true
	}
	switch {
	case count == danmakuCountUnavailable || id == "":
		return "数量暂不可用"
	case !known || count == danmakuCountPending:
		return "正在统计…"
	default:
		return "弹幕 " + danmakuCountNumber(count)
	}
}

func danmakuCountNumber(count int) string {
	if count >= danmaku.MaxComments {
		return fmt.Sprintf("%d+", count)
	}
	return fmt.Sprint(count)
}

func (p *playerState) rememberDanmakuCount(id string, count int) {
	if p.dmCounts == nil {
		p.dmCounts = make(map[string]int)
	}
	p.dmCounts[id] = count
}

// Search responses contain titles and episode IDs. Load counts for visible
// results with a small concurrency limit, and keep only the counts.
func (s *shell) countDanmakuCandidate(p *playerState, id string) {
	if id == "" || id == p.dmSource.ID || p.dmCounting >= danmakuCountWorkers ||
		p.episodeCtx == nil || p.episodeCtx.Err() != nil || s.svc == nil {
		return
	}
	if _, exists := p.dmCounts[id]; exists {
		return
	}
	p.rememberDanmakuCount(id, danmakuCountPending)
	p.dmCounting++
	episodeCtx := p.episodeCtx
	go logging.Guard("countDanmakuCandidate", func() {
		ctx, cancel := context.WithTimeout(episodeCtx, 30*time.Second)
		defer cancel()
		comments, err := s.svc.DanmakuComments(ctx, id)
		count := len(comments)
		if err != nil {
			count = danmakuCountUnavailable
		}
		s.update(func() {
			if s.player == p && p.episodeCtx == episodeCtx {
				p.dmCounting--
				if p.dmCounts[id] == danmakuCountPending {
					p.rememberDanmakuCount(id, count)
				}
			}
		})
	})
}

func danmakuScrollingTitle(c *ui.Context, title string) {
	const fontSize = 12.5
	if c.Preferences().ReduceMotion {
		ui.Text(c, title).FillWidth().FontSize(fontSize).TextColor(colText)
		return
	}
	const pause = time.Second
	const speed = 32 // DIPs per second
	box := ui.Box(c).FillWidth().Height(18).Role(ui.RoleGroup).Label(title)
	start := ui.Local(box, title, func() time.Time { return time.Time{} })
	span := ui.Span{Text: title, Size: fontSize, Color: colText}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		w, h := p.MeasureText(0, span)
		overflow := w - r.W
		var offset float32
		if overflow > 0 && r.W > 0 {
			now := p.Now()
			if start.IsZero() {
				*start = now
			}
			travel := time.Duration(float64(overflow) / speed * float64(time.Second))
			period := travel + 2*pause
			elapsed := now.Sub(*start) % period
			switch {
			case elapsed < pause:
				p.After(pause - elapsed)
			case elapsed < pause+travel:
				offset = float32((elapsed - pause).Seconds() * speed)
				p.AnimationFrameRate(30)
			default:
				offset = overflow
				p.After(period - elapsed)
			}
		}
		p.Clip(r, 0, func() {
			p.RichText(r.X-offset, r.Y+(r.H-h)/2, 0, span)
		})
	})
}
