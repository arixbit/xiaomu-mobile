// The detail page （详情页）: header still + title, meta, synopsis,
// play button under the synopsis, episode row （单行横滑 + 全部展开
// 网格， auto-scrolled to the current episode), and the two-level
// 源与线路 selector (sources fastest-first in one horizontal row,
// lines flat under the selected source; switching source keeps the
// episode by name/number). Opened from search results, continue
// watching, the follow strip and chart posters (via search).
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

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
			if s.detail != d {
				return
			}
			d.loading = false
			if err != nil {
				if ctx.Err() == nil {
					d.err = detailErrorText(err)
				}
				return
			}
			d.detail = detail
			d.resume, d.hasResume = resume, hasResume
			d.lineIdx, d.epIdx = resumeSelection(detail, resume, hasResume)
			if keepEpisode != "" {
				if ei := episodeIndexByName(d.currentEpisodes(), keepEpisode); ei >= 0 {
					d.epIdx = ei
				}
			}
			d.scrollToCurrentEpisode()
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

func (d *detailState) scrollToCurrentEpisode() {
	const chipW, gap = 64, 8
	x := float32(d.epIdx*(chipW+gap)) - 16
	if x < 0 {
		x = 0
	}
	d.epScroll.ScrollTo(x, 0, ui.Smooth)
}

func (s *shell) closeDetail() {
	if s.detail != nil && s.detail.cancel != nil {
		s.detail.cancel()
	}
	s.detail = nil
}

func (s *shell) detailView(c *ui.Context) {
	d := s.detail
	top, _, _, _ := c.SafeArea()
	ui.Column(c).Fill().Children(func() {
		s.detailHeader(c, d, top)
		switch {
		case d.loading && d.detail.Name == "":
			ui.Text(c, "加载中…").FontSize(14).TextColor(colMuted).Padding(20, 16)
		case d.err != "":
			ui.Column(c).Padding(20, 16).Gap(10).Children(func() {
				ui.Text(c, d.err).FontSize(14).TextColor(colMuted)
				if ui.Button(c, "重试").Clicked() {
					s.loadDetail(d, "")
				}
			})
		default:
			ui.Scroll(c).Fill().Children(func() {
				ui.Column(c).FillWidth().Padding(0, 0, 28, 0).Children(func() {
					s.detailBody(c, d)
				})
			})
		}
	})
}

// detailHeader: backdrop still with back button and title over it
// (prototype .dhead).
func (s *shell) detailHeader(c *ui.Context, d *detailState, top float32) {
	pic := d.detail.Pic
	title := d.detail.Name
	if title == "" {
		title = d.hint
	}
	head := ui.Box(c).FillWidth().Height(200 + top).Shrink(0).Clip().Background(colPlaceholder)
	head.Children(func() {
		if pic != "" {
			netimage.Image(c, pic, netimage.Options{MaxSide: 900, Placeholder: colPlaceholder}).Fill()
		}
		back := ui.Text(c, "‹").FontSize(26).Bold().TextColor(colText).
			Background(colGlassPanel).Radius(16).Padding(2, 12).
			Absolute().Left(12).Top(top + 8)
		if back.Clicked() {
			s.closeDetail()
		}
		ui.Text(c, title).FontSize(20).Bold().TextColor(colText).
			Absolute().Left(16).Right(16).Bottom(12).MaxLines(2)
	})
}

func (s *shell) detailBody(c *ui.Context, d *detailState) {
	if meta := detailMetaLine(d.detail); meta != "" {
		ui.Text(c, meta).FontSize(13).TextColor(colMuted).Padding(12, 16, 0, 16)
	}
	if syn := d.detail.Content; syn != "" {
		synEl := ui.Text(c, syn).FontSize(14).TextColor(colText).Padding(8, 16, 0, 16)
		if !d.synOpen {
			synEl.MaxLines(3)
		}
		toggle := "展开"
		if d.synOpen {
			toggle = "收起"
		}
		if ui.Text(c, toggle).FontSize(13).TextColor(colAccentLt).Padding(4, 16).Clicked() {
			d.synOpen = !d.synOpen
		}
	}
	// Play + follow row: the play button sits under the synopsis,
	// visible without scrolling (prototype).
	ep, hasEp := d.currentEpisode()
	ui.Row(c).FillWidth().Padding(12, 16, 4, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		label := playButtonLabel(ep.Name, d.isResumeEpisode())
		play := ui.Text(c, "▶ "+label).FontSize(16).Bold().TextColor(ui.RGB(255, 255, 255)).
			Background(colAccent).Radius(12).Padding(12, 16).Grow(1).Basis(0)
		if play.Clicked() && hasEp {
			s.openPlayerFromDetail(d)
		}
		favLabel := "＋ 追剧"
		if d.fav {
			favLabel = "已追剧"
		}
		fav := ui.Text(c, favLabel).FontSize(14).TextColor(colText).
			Background(colGlassPanel).Radius(12).Padding(12, 14).Shrink(0)
		if fav.Clicked() {
			s.toggleDetailFavorite(d)
		}
	})
	s.episodesSection(c, d, false)
	s.sourcesSection(c, d)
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
// to the current episode) + 全部 expanding to a grid. inPlayer
// switches the tap behavior to direct play.
func (s *shell) episodesSection(c *ui.Context, d *detailState, inPlayer bool) {
	eps := d.currentEpisodes()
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
		ui.Grid(c).Columns(5).Gap(8).Padding(8, 16).FillWidth().Children(func() {
			for i, ep := range eps {
				s.episodeChip(c.Key(i), d, i, ep, inPlayer)
			}
		})
		return
	}
	row := ui.ScrollHorizontal(c).FillWidth().Gap(8).Padding(8, 16)
	row.TrackScroll(&d.epScroll).Children(func() {
		for i, ep := range eps {
			s.episodeChip(c.Key(i), d, i, ep, inPlayer)
		}
	})
}

func (s *shell) episodeChip(c *ui.Context, d *detailState, i int, ep catalog.Episode, inPlayer bool) {
	bg, fg := colFlat2, colText
	if i == d.epIdx {
		bg, fg = colAccent, ui.RGB(255, 255, 255)
	}
	chip := ui.Text(c, ep.Name).FontSize(13).TextColor(fg).Background(bg).
		Radius(9).Padding(8, 10).Shrink(0).SingleLine().MaxLines(1)
	if chip.Clicked() {
		d.epIdx = i
		if inPlayer {
			s.switchPlayerEpisode(i)
		}
	}
}

// sourcesSection renders 源与线路： sources in one horizontal row
// (fastest first, from search), lines flat under the selection.
func (s *shell) sourcesSection(c *ui.Context, d *detailState) {
	sectionTitle(c, "源与线路")
	if len(d.sources) > 1 {
		ui.ScrollHorizontal(c).FillWidth().Gap(8).Padding(4, 16).Children(func() {
			for i, src := range d.sources {
				label := src.label
				if ms := latencyText(src.latency); ms != "" {
					label += " · " + ms
				}
				if src.fastest {
					label += " · 最快"
				}
				bg, fg := colFlat2, colText
				if i == d.srcIdx {
					bg, fg = colAccent, ui.RGB(255, 255, 255)
				}
				chip := ui.Text(c.Key(i), label).FontSize(13).TextColor(fg).Background(bg).
					Radius(9).Padding(8, 10).Shrink(0).SingleLine().MaxLines(1)
				if chip.Clicked() && i != d.srcIdx {
					keep := ""
					if ep, ok := d.currentEpisode(); ok {
						keep = ep.Name
					}
					d.srcIdx = i
					// On the detail page this reloads in place; on
					// the player page the throwaway detail state is
					// synced back by syncFromDetail instead.
					if s.detail == d {
						s.loadDetail(d, keep)
					}
				}
			}
		})
	}
	if len(d.detail.Sources) > 1 {
		ui.ScrollHorizontal(c).FillWidth().Gap(8).Padding(6, 16).Children(func() {
			for i, line := range d.detail.Sources {
				bg, fg := colFlat2, colText
				if i == d.lineIdx {
					bg, fg = colAccent, ui.RGB(255, 255, 255)
				}
				chip := ui.Text(c.Key(i), line.Name).FontSize(13).TextColor(fg).Background(bg).
					Radius(9).Padding(8, 10).Shrink(0).SingleLine().MaxLines(1)
				if chip.Clicked() && i != d.lineIdx {
					keep := ""
					if ep, ok := d.currentEpisode(); ok {
						keep = ep.Name
					}
					d.lineIdx = i
					d.epIdx = 0
					if ei := episodeIndexByName(d.currentEpisodes(), keep); ei >= 0 {
						d.epIdx = ei
					}
					d.scrollToCurrentEpisode()
				}
			}
		})
	}
	if len(d.sources) == 1 && len(d.detail.Sources) <= 1 {
		src := d.sources[d.srcIdx]
		ui.Text(c, fmt.Sprintf("当前源：%s", src.label)).FontSize(13).TextColor(colMuted).Padding(4, 16)
	}
}
