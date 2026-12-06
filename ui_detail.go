// The detail page keeps playback, source and episode selection above the synopsis.
package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// detailSource is one site's offer of the title being viewed.
type detailSource struct {
	configID int64
	entry    library.Entry
	videoID  string
	label    string
	latency  time.Duration
	fastest  bool
}

type detailState struct {
	sources []detailSource
	srcIdx  int
	fromTab int

	loading bool
	err     string
	detail  catalog.Detail
	hint    string // title hint before the detail loads

	coverHint      string
	findingSources bool
	findCancel     context.CancelFunc

	lineIdx int
	epIdx   int
	epsOpen bool
	synOpen bool

	fav       bool
	resume    store.History
	hasResume bool

	epScroll ui.ScrollState
	cancel   context.CancelFunc
}

// openDetail opens the detail page on sources[idx] (the tapped
// source), keeping every source for in-page switching.
func (s *shell) openDetail(sources []detailSource, idx int, hint string) {
	if len(sources) == 0 || idx < 0 || idx >= len(sources) {
		return
	}
	d := &detailState{sources: sources, srcIdx: idx, fromTab: s.tab, hint: hint}
	s.detail = d
	s.loadDetail(d, "")
}

func (s *shell) openDiscoveryDetail(card hotCard) {
	title := strings.TrimSpace(card.Title)
	if title == "" {
		return
	}
	d := &detailState{fromTab: s.tab, hint: title, coverHint: card.Cover}
	s.detail = d
	s.findDetailSources(d)
}

func (s *shell) findDetailSources(d *detailState) {
	if d.findCancel != nil {
		d.findCancel()
	}
	d.findingSources = true
	d.err = ""
	title := d.hint
	d.findCancel = background(func(ctx context.Context) {
		err := s.svc.LookupTitleSources(ctx, title, func(match app.TitleMatch) {
			src := detailSource{
				configID: match.ConfigID, entry: match.Entry, videoID: string(match.Video.ID),
				label: match.Entry.Label(), latency: match.Latency,
			}
			s.update(func() {
				if s.detail != d || ctx.Err() != nil {
					return
				}
				d.sources = append(d.sources, src)
				if len(d.sources) == 1 {
					s.loadDetail(d, "")
				}
			})
		})
		s.update(func() {
			if s.detail != d || ctx.Err() != nil {
				return
			}
			d.findingSources = false
			if len(d.sources) == 0 {
				switch {
				case errors.Is(err, store.ErrNotFound):
					d.err = "还没导入配置，可在设置中导入片源"
				case err != nil:
					d.err = "片源查询失败，稍后重试"
				default:
					d.err = "当前配置里没有找到同名片源"
				}
			}
		})
	})
}

// loadDetail (re)loads the detail for the selected source.
// keepEpisode names the episode to keep selected across a source
// switch ("" = resume point / first episode).
func (s *shell) loadDetail(d *detailState, keepEpisode string) {
	if d.cancel != nil {
		d.cancel()
	}
	src := d.sources[d.srcIdx]
	d.loading = true
	d.err = ""
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() {
		detail, err := s.svc.Detail(ctx, src.configID, src.entry, src.videoID)
		var resume store.History
		var hasResume bool
		if err == nil {
			resume, hasResume, _ = s.svc.HistoryFor(src.configID, src.entry.Site.Key, src.videoID)
		}
		s.update(func() {
			if s.detail != d || ctx.Err() != nil {
				return
			}
			d.loading = false
			if err != nil {
				d.err = detailErrorText(err)
				return
			}
			if detail.Pic == "" {
				detail.Pic = d.coverHint
			}
			if d.findCancel != nil && d.coverHint == "" {
				d.coverHint = detail.Pic
			}
			d.detail = detail
			d.resume, d.hasResume = resume, hasResume
			d.lineIdx, d.epIdx = resumeSelection(detail, resume, hasResume)
			if keepEpisode != "" {
				if ei := episodeIndexByName(d.currentEpisodes(), keepEpisode); ei >= 0 {
					d.epIdx = ei
				}
			}
			scrollToEpisode(&d.epScroll, d.epIdx)
			s.loadDetailFavorite(d)
		})
	}()
}

func (s *shell) loadDetailFavorite(d *detailState) {
	name := d.detail.Name
	if name == "" {
		return
	}
	go func() {
		fav, _ := s.svc.IsFavorite(name)
		s.update(func() {
			if s.detail == d {
				d.fav = fav
			}
		})
	}()
}

func (d *detailState) currentEpisodes() []catalog.Episode {
	if d.lineIdx < 0 || d.lineIdx >= len(d.detail.Sources) {
		return nil
	}
	return d.detail.Sources[d.lineIdx].Episodes
}

func (d *detailState) currentEpisode() (catalog.Episode, bool) {
	eps := d.currentEpisodes()
	if d.epIdx < 0 || d.epIdx >= len(eps) {
		return catalog.Episode{}, false
	}
	return eps[d.epIdx], true
}

// isResumeEpisode reports whether the selection is the saved
// resume point (drives the 继续播放 label and start position).
func (d *detailState) isResumeEpisode() bool {
	if !d.hasResume {
		return false
	}
	ep, ok := d.currentEpisode()
	return ok && episodeIndexByName([]catalog.Episode{ep}, d.resume.Episode) == 0 &&
		(d.resume.Line == "" || d.lineIdx == lineIndexByName(d.detail, d.resume.Line))
}

func scrollToEpisode(scroll *ui.ScrollState, index int) {
	// Keep two chips of context before the current episode
	// (prototype (n-3)*62 → two full chips at 52+10).
	x := float32(max(0, index-2) * (52 + 10))
	scroll.ScrollTo(x, 0, ui.Smooth)
}

func (s *shell) closeDetail() {
	if d := s.detail; d != nil {
		if d.cancel != nil {
			d.cancel()
		}
		if d.findCancel != nil {
			d.findCancel()
		}
	}
	s.detail = nil
}

func (s *shell) detailView(c *ui.Context) {
	d := s.detail
	top, right, bottom, left := c.SafeArea()
	ui.Overlay(c, func() {
		ui.Box(c).Absolute().Top(0).Right(0).Bottom(0).Left(0).Background(colDetailBG)
		ui.Scroll(c).Absolute().Top(0).Right(right).Bottom(bottom).Left(left).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 28, 0).Children(func() {
				s.detailHeader(c, d)
				switch {
				case d.err != "":
					if len(d.sources) > 0 {
						s.sourcesSection(c, d)
					}
					ui.Column(c).Padding(12, 16).Gap(10).Children(func() {
						ui.Text(c, d.err).FontSize(14).TextColor(colMuted)
						if ui.Button(c, "重试").Clicked() {
							if len(d.sources) == 0 {
								s.findDetailSources(d)
							} else {
								s.loadDetail(d, "")
							}
						}
					})
				case d.findingSources && len(d.sources) == 0, d.loading && d.detail.Name == "":
					skelDetailActions(c)
					s.sourcesSection(c, d)
					skelDetailEpisodes(c)
				default:
					s.detailBody(c, d)
				}
			})
		})
		if top > 0 {
			ui.Box(c).Absolute().Top(0).Right(0).Left(0).Height(top).
				LinearGradient(topBarGradient).PassThrough()
		}
		ui.Row(c).Absolute().Top(top + 10).Left(left + 16).PassThrough().Children(func() {
			if backControl(c, "返回").Clicked() {
				s.closeDetail()
			}
		})
	})
}

func (s *shell) detailHeader(c *ui.Context, d *detailState) {
	title := d.detail.Name
	if title == "" {
		title = d.hint
	}
	pic := d.coverHint
	if pic == "" {
		pic = d.detail.Pic
	}
	_, height := c.Size()
	top, _, bottom, _ := c.SafeArea()
	heroHeight := min(310, max(148, (height-top-bottom)*0.39))
	if pic == "" {
		heroHeight = min(heroHeight, 176)
	}
	ui.Box(c).FillWidth().Height(heroHeight + top).Shrink(0).Clip().Children(func() {
		ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			Gradient(colPlaceholder, colDetailBG, 180)
		if pic != "" {
			largePosterImage(c, pic).Absolute().Left(0).Right(0).Top(0).Bottom(0).
				Background(ui.Transparent).ObjectPosition(0.5, 0.28).
				MaskLinearGradient(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
					{Color: colText, At: 0},
					{Color: colText, At: 0.45},
					{Color: ui.Transparent, At: 1},
				}})
		}
		ui.Column(c).Absolute().Left(20).Right(20).Bottom(12).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, title).FontSize(30).Bold().TextColor(colText).TextAlign(ui.Center).
				TextShadow(0, 2, 8, colTextSh).FillWidth().MaxLines(2)
			if meta := detailMetaLine(d.detail); meta != "" {
				ui.Text(c, meta).FontSize(13).TextColor(colMuted).TextAlign(ui.Center).FillWidth()
			}
		})
	})
}

func (s *shell) detailBody(c *ui.Context, d *detailState) {
	ep, hasEp := d.currentEpisode()
	ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(0, 18, 6, 18).Gap(10).Children(func() {
		label := playButtonLabel(ep.Name, d.isResumeEpisode())
		play := ui.Text(c, "▶ "+label).FontSize(16).Bold().TextColor(ui.RGB(255, 255, 255)).TextAlign(ui.Center).
			Background(colAccent).Radius(999).Padding(14, 16).FillWidth().
			SingleLine().MaxLines(1).Role(ui.RoleButton).Disabled(!hasEp || d.loading)
		if play.Clicked() {
			s.openPlayerFromDetail(d)
		}
		favLabel, favColor := "＋ 追剧", colText
		if d.fav {
			favLabel, favColor = "✓ 已追剧", colAccentLt
		}
		fav := ui.Text(c, favLabel).FontSize(14).TextColor(favColor).
			Background(colGlassPanel).Border(1, colGlassBorder).Radius(999).
			Padding(10, 20).Role(ui.RoleButton).Disabled(d.loading)
		if fav.Clicked() {
			s.toggleDetailFavorite(d)
		}
	})
	s.sourcesSection(c, d)
	if d.loading {
		skelDetailEpisodes(c)
	} else {
		s.episodesSection(c, d, nil)
	}
	if syn := d.detail.Content; syn != "" {
		sectionTitle(c, "简介")
		synEl := ui.Text(c, syn).FontSize(14).FixedLineHeight(22).TextColor(colSyn).Padding(0, 16)
		if !d.synOpen {
			synEl.MaxLines(3)
		}
		toggle := "展开简介"
		if d.synOpen {
			toggle = "收起简介"
		}
		if ui.Text(c, toggle).FontSize(13).TextColor(colAccentLt).Padding(8, 16).Role(ui.RoleButton).Clicked() {
			d.synOpen = !d.synOpen
		}
	}
}

func (s *shell) toggleDetailFavorite(d *detailState) {
	src := d.sources[d.srcIdx]
	name := d.detail.Name
	if name == "" {
		return
	}
	d.fav = !d.fav
	go func() {
		var err error
		if d.fav {
			err = s.svc.AddFavorite(store.Favorite{
				Name: name, Pic: d.detail.Pic, ConfigID: src.configID,
				SiteKey: src.entry.Site.Key, EntryKey: src.entry.Key(), VideoID: src.videoID,
			})
		} else {
			err = s.svc.RemoveFavorite(name)
		}
		if err != nil {
			s.update(func() { d.fav = !d.fav })
			return
		}
		s.update(func() { s.loadFavorites() })
	}()
}

// episodesSection renders 选集： one horizontal row (auto-scrolled
// to the current episode) + 全部 expanding to a grid. A player
// shares its scroll position with the strip and plays on selection.
func (s *shell) episodesSection(c *ui.Context, d *detailState, p *playerState) {
	eps := d.currentEpisodes()
	inPlayer := p != nil
	ui.Row(c).FillWidth().Padding(14, 16, 4, 16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "选集").FontSize(16).Bold().TextColor(colText)
		ui.Box(c).Grow(1).Basis(0)
		toggle := "全部 ›"
		if d.epsOpen {
			toggle = "收起"
		}
		if ui.Text(c, toggle).FontSize(13).TextColor(colMuted).Padding(4, 4).Clicked() {
			d.epsOpen = !d.epsOpen
		}
	})
	if len(eps) == 0 {
		ui.Text(c, "这个源没有剧集").FontSize(13).TextColor(colMuted).Padding(8, 16)
		return
	}
	if d.epsOpen {
		ui.Grid(c).Columns(4).Gap(10).Padding(10, 16).FillWidth().Children(func() {
			for i, ep := range eps {
				s.episodeChip(c.Key(i), d, i, ep, inPlayer)
			}
		})
		return
	}
	row := ui.ScrollHorizontal(c).FillWidth().Gap(10).Padding(8, 16)
	scroll := &d.epScroll
	if inPlayer {
		scroll = &p.epScroll
	}
	row.TrackScroll(scroll).Children(func() {
		for i, ep := range eps {
			s.episodeChip(c.Key(i), d, i, ep, inPlayer)
		}
	})
}

// episodeChip is the prototype .ep: fixed 52 wide, flat fill,
// hairline border, radius 14; selected is accent-soft.
func (s *shell) episodeChip(c *ui.Context, d *detailState, i int, ep catalog.Episode, inPlayer bool) {
	bg, fg, brd := colFlat, colText, colLine
	if i == d.epIdx {
		bg, fg, brd = colAccentSft, colAccentLt, colAccentBrd
	}
	chip := ui.Text(c, episodeChipLabel(ep.Name)).FontSize(14).TextColor(fg).Background(bg).
		Border(1, brd).Radius(14).Padding(11, 4).Shrink(0).
		TextAlign(ui.Center).SingleLine().MaxLines(1)
	if d.epsOpen {
		chip.FillWidth()
	} else {
		chip.Width(52)
	}
	if chip.Clicked() {
		d.epIdx = i
		if inPlayer {
			s.switchPlayerEpisode(i)
		}
	}
}

// sourcesSection renders 源与线路 (prototype srcBox): a muted
// subtitle, sources as chips in one horizontal row (fastest first,
// from search), lines as chips wrapped flat under the selection.
func (s *shell) sourcesSection(c *ui.Context, d *detailState) {
	inDetail := s.detail == d
	waitingForSources := inDetail && d.findingSources && len(d.sources) == 0
	if inDetail {
		status := fmt.Sprintf("%d 个源 · 当前 %d 条线路", len(d.sources), len(d.detail.Sources))
		if waitingForSources {
			status = "正在查找片源…"
		} else if d.loading {
			status = "正在加载线路…"
		} else if d.err != "" {
			status = "线路加载失败"
		} else if d.findingSources {
			status = "已找到 " + status
		}
		ui.Row(c).FillWidth().Padding(10, 16, 4, 16).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "源与线路").FontSize(16).Bold().TextColor(colText)
			ui.Text(c, status).FontSize(12).TextColor(colMuted)
		})
	} else {
		sectionTitle(c, "源与线路")
	}
	if waitingForSources {
		detailChoiceRow(c, "源", func() { skelChoiceChips(c, 3, 64, 24, 999) })
	} else if len(d.sources) > 1 || inDetail && len(d.sources) == 1 {
		if !inDetail {
			ui.Text(c, "源（按测速排序，最快在前）").FontSize(11).TextColor(colMuted).Padding(2, 16, 0, 16)
		}
		choices := func() {
			for i, src := range d.sources {
				label := src.label
				if !inDetail {
					if ms := latencyText(src.latency); ms != "" {
						label += " · " + ms
					}
					if src.fastest {
						label += " · 最快"
					}
				}
				if chip(c.Key(i), label, i == d.srcIdx).Clicked() && i != d.srcIdx {
					keep := ""
					if ep, ok := d.currentEpisode(); ok {
						keep = ep.Name
					}
					d.srcIdx = i
					// On the detail page this reloads in place; on
					// the player page the throwaway detail state is
					// synced back by syncFromDetail instead.
					if inDetail {
						s.loadDetail(d, keep)
					}
				}
			}
		}
		if inDetail {
			detailChoiceRow(c, "源", choices)
		} else {
			ui.ScrollHorizontal(c).FillWidth().Gap(8).Padding(6, 16).Children(choices)
		}
	}
	if inDetail && (d.loading || waitingForSources) {
		detailChoiceRow(c, "线路", func() { skelChoiceChips(c, 3, 48, 24, 999) })
		return
	}
	if inDetail && d.err != "" {
		return
	}
	if len(d.detail.Sources) > 1 || inDetail && len(d.detail.Sources) == 1 {
		choices := func() {
			for i, line := range d.detail.Sources {
				if chip(c.Key(i), line.Name, i == d.lineIdx).Clicked() && i != d.lineIdx {
					keep := ""
					if ep, ok := d.currentEpisode(); ok {
						keep = ep.Name
					}
					d.lineIdx = i
					d.epIdx = 0
					if ei := episodeIndexByName(d.currentEpisodes(), keep); ei >= 0 {
						d.epIdx = ei
					}
					if inDetail {
						scrollToEpisode(&d.epScroll, d.epIdx)
					}
				}
			}
		}
		if inDetail {
			detailChoiceRow(c, "线路", choices)
		} else {
			ui.Row(c).FillWidth().Wrap().Gap(8).Padding(6, 16).Children(choices)
		}
	}
	if !inDetail && len(d.sources) == 1 && len(d.detail.Sources) <= 1 {
		src := d.sources[d.srcIdx]
		ui.Text(c, fmt.Sprintf("当前源：%s", src.label)).FontSize(13).TextColor(colMuted).Padding(4, 16)
	}
}

func detailChoiceRow(c *ui.Context, label string, choices func()) {
	ui.Row(c).FillWidth().Gap(8).Padding(2, 16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Width(30).Shrink(0).FontSize(12).TextColor(colMuted)
		ui.ScrollHorizontal(c).Grow(1).Basis(0).MinWidth(0).Gap(8).Padding(4, 0, 7, 0).
			KeepScrollbars(true).ScrollbarStyle(ui.ScrollbarStyle{
			ThumbWidth: 2, TrackWidth: 4, Thumb: colFaint,
		}).Children(choices)
	})
}
