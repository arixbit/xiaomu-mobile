package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// Collapsed chrome under the poster. The poster takes the height
// that is left in the safe area, so sources stay on the first screen.
const (
	detailPlayTop   float32 = 12
	detailPlayH     float32 = 48
	detailGap       float32 = 12
	detailHeadH     float32 = 40
	detailSynH      float32 = 44
	detailMoreH     float32 = 26
	detailChipH     float32 = 36
	detailLineGap   float32 = 8
	detailLineHeadH float32 = 26
	detailTail      float32 = 12
	detailHeroMin   float32 = 220
	detailHeroMax   float32 = 340
	chipGap         float32 = 8
	chipRowLimit            = 20
)

func detailChromeHeight(synopsis, lines bool) float32 {
	h := detailPlayTop + detailPlayH
	h += detailGap + detailHeadH
	if synopsis {
		h += detailSynH + detailMoreH
	}
	h += detailGap + detailHeadH + detailChipH
	h += detailGap + detailHeadH + detailChipH
	if lines {
		h += detailLineGap + detailLineHeadH + detailChipH
	}
	return h + detailTail
}

func (d *detailState) reservesSynopsis() bool {
	return d.detail.Content != "" || d.detail.Name == ""
}

func (d *detailState) reservesLines() bool {
	return len(d.detail.Sources) != 1
}

func (d *detailState) detailHeroHeight(viewport float32) float32 {
	hero := viewport - detailChromeHeight(d.reservesSynopsis(), d.reservesLines())
	if hero < detailHeroMin {
		return detailHeroMin
	}
	if hero > detailHeroMax {
		return detailHeroMax
	}
	return hero
}

func detailContentWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	inner := width - left - right - 32
	if inner < 160 {
		inner = 160
	}
	return inner
}

// episodeChipWidth fits exactly five squares; the sixth starts at the clip.
func episodeChipWidth(c *ui.Context) float32 {
	return (detailContentWidth(c) - 4*chipGap) / 5
}

func (s *shell) detailView(c *ui.Context) {
	d := s.detail
	ui.Column(c).Fill().Children(func() {
		switch {
		case d.err != "":
			s.detailHeader(c, d)
			ui.Column(c).Padding(20, 16).Gap(10).Children(func() {
				ui.Text(c, d.err).FontSize(14).TextColor(colMuted)
				if ui.Button(c, "重试").Clicked() {
					s.loadDetail(d, "")
				}
			})
		default:
			pageScroll(c).Children(func() {
				ui.Column(c).FillWidth().Padding(0, 0, detailTail, 0).Children(func() {
					s.detailHeader(c, d)
					if d.loading && d.detail.Name == "" {
						skelDetailBody(c)
						return
					}
					s.detailBody(c, d)
				})
			})
		}
	})
}

func (s *shell) detailHeader(c *ui.Context, d *detailState) {
	pic := d.detail.Pic
	title := d.detail.Name
	if title == "" {
		title = d.hint
	}
	_, height := c.Size()
	top, _, bottom, _ := c.SafeArea()
	viewport := height - top - bottom
	if viewport < 320 {
		viewport = 320
	}
	hero := d.detailHeroHeight(viewport)
	wash := backdropAt((top + hero) / height)
	if height <= 0 {
		wash = backdropAt(0.4)
	}
	head := ui.Box(c).FillWidth().Height(hero).Shrink(0).Clip().LinearGradient(ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: ui.RGB(0, 0, 0), At: 0},
			{Color: ui.RGB(0, 0, 0), At: 0.18},
			{Color: wash, At: 1},
		},
	})
	head.Children(func() {
		if pic != "" {
			posterImage(c, pic, 1080).Fill().ObjectPosition(0.5, 0.28).MaskLinearGradient(ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(255, 255, 255, 0.5), At: 0},
					{Color: ui.RGB(255, 255, 255), At: 0.2},
					{Color: ui.RGB(255, 255, 255), At: 0.5},
					{Color: ui.RGBA(255, 255, 255, 0.4), At: 0.75},
					{Color: ui.Transparent, At: 1},
				},
			})
		}
		ui.Box(c).Absolute().Left(0).Right(0).Top(0).Height(64).LinearGradient(topBarGradient).PassThrough()
		back := ui.Text(c, "‹").FontSize(22).TextColor(colText).TextAlign(ui.Center).
			Background(colBackBtnBG).Border(1, colBackBtnBd).Radius(19).
			Size(38, 38).Absolute().Left(14).Top(8).Role(ui.RoleButton)
		if back.Clicked() {
			s.closeDetail()
		}
		ui.Text(c, title).FontSize(26).Bold().TextColor(colText).TextAlign(ui.Center).
			TextShadow(0, 2, 10, ui.RGBA(0, 0, 0, 0.55)).
			Absolute().Left(16).Right(16).Bottom(22).MaxLines(2)
	})
}

func (s *shell) detailBody(c *ui.Context, d *detailState) {
	ep, hasEp := d.currentEpisode()
	ui.Column(c).FillWidth().Padding(detailPlayTop, 16, 0, 16).Children(func() {
		label := playButtonLabel(ep.Name, d.epIdx, d.isResumeEpisode())
		play := ui.Text(c, "▶ "+label).FontSize(16).Bold().TextColor(ui.RGB(255, 255, 255)).TextAlign(ui.Center).
			Background(colAccent).Radius(999).FillWidth().Height(detailPlayH).
			SingleLine().MaxLines(1).Role(ui.RoleButton).Disabled(!hasEp)
		if play.Clicked() {
			s.openPlayerFromDetail(d)
		}
	})
	detailSectionRow(c, "简介", detailGap, func() { s.detailFavStar(c, d) })
	if syn := d.detail.Content; syn != "" {
		synEl := ui.Text(c, syn).FontSize(13.5).FixedLineHeight(22).TextColor(colSyn).Padding(0, 16)
		if !d.synOpen {
			synEl.MaxLines(2).Height(detailSynH).Clip()
		}
		toggle := "展开简介"
		if d.synOpen {
			toggle = "收起简介"
		}
		if ui.Text(c, toggle).FontSize(13).TextColor(colAccentLt).Height(detailMoreH).Padding(4, 16, 0, 16).Role(ui.RoleButton).Clicked() {
			d.synOpen = !d.synOpen
		}
	}
	s.episodesSection(c, d, false)
	s.sourcesSection(c, d)
}

func (s *shell) detailFavStar(c *ui.Context, d *detailState) {
	btn := ui.Column(c).Size(32, 32).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Role(ui.RoleButton).Label("追剧")
	btn.Children(func() {
		if d.fav {
			iconStarFill(c, 20, colAccent)
		} else {
			iconBox(c, 20, colMuted, iconStar)
		}
	})
	if btn.Clicked() {
		s.toggleDetailFavorite(d)
	}
}

func (s *shell) toggleDetailFavorite(d *detailState) {
	if d.srcIdx < 0 || d.srcIdx >= len(d.sources) {
		return
	}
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

func detailSectionRow(c *ui.Context, title string, gap float32, trailing func()) {
	ui.Row(c).FillWidth().Height(detailHeadH).Margin(gap, 0, 0, 0).Padding(0, 16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(16).Bold().TextColor(colText)
		ui.Box(c).Grow(1).Basis(0)
		if trailing != nil {
			trailing()
		}
	})
}

func (s *shell) episodesSection(c *ui.Context, d *detailState, inPlayer bool) {
	eps := d.currentEpisodes()
	chipW := episodeChipWidth(c)
	detailSectionRow(c, "选集", detailGap, func() {
		toggle := "全部 ›"
		if d.epsOpen {
			toggle = "收起 ›"
		}
		if ui.Text(c, toggle).FontSize(12.5).TextColor(colMuted).Clicked() {
			d.epsOpen = !d.epsOpen
		}
	})
	if len(eps) == 0 {
		ui.Text(c, "这个源没有剧集").FontSize(13).TextColor(colMuted).Padding(8, 16)
		return
	}
	if d.epRevealed != d.epIdx {
		d.epRevealed = d.epIdx
		x := float32(max(0, d.epIdx-2)) * (chipW + chipGap)
		d.epScroll.ScrollTo(x, 0, ui.Smooth)
	}
	if d.epsOpen {
		ui.Grid(c).Columns(5).Gap(chipGap).Padding(0, 16).FillWidth().Children(func() {
			for i, ep := range eps {
				s.episodeChip(c.Key(i), d, i, ep, inPlayer, 0)
			}
		})
		return
	}
	ui.ScrollHorizontal(c).FillWidth().Height(detailChipH).Gap(chipGap).Padding(0, 16).Clip().
		TrackScroll(&d.epScroll).Children(func() {
		for i, ep := range eps {
			s.episodeChip(c.Key(i), d, i, ep, inPlayer, chipW)
		}
	})
}

func (s *shell) episodeChip(c *ui.Context, d *detailState, i int, ep catalog.Episode, inPlayer bool, width float32) {
	bg, fg, brd := colFlat, colText, colLine
	if i == d.epIdx {
		bg, fg, brd = colAccentSft, colAccentLt, colAccentBrd
	}
	chip := ui.Text(c, episodeChipLabel(ep.Name)).FontSize(13).TextColor(fg).Background(bg).
		Border(1, brd).Radius(12).Height(detailChipH).Shrink(0).
		TextAlign(ui.Center).SingleLine().MaxLines(1)
	if width > 0 {
		chip.Width(width)
	} else {
		chip.FillWidth()
	}
	if chip.Clicked() {
		d.epIdx = i
		d.scrollToCurrentEpisode()
		if inPlayer {
			s.switchPlayerEpisode(i)
		}
	}
}

func (s *shell) episodeGrid(c *ui.Context, d *detailState, inPlayer bool, chipH float32) {
	eps := d.currentEpisodes()
	ui.Grid(c).Columns(5).Gap(6).FillWidth().Children(func() {
		for i, ep := range eps {
			bg, fg, brd := colFlat, colText, colLine
			if i == d.epIdx {
				bg, fg, brd = colAccentSft, colAccentLt, colAccentBrd
			}
			chip := ui.Text(c.Key(i), episodeChipLabel(ep.Name)).FontSize(12).TextColor(fg).Background(bg).
				Border(1, brd).Radius(8).Height(chipH).FillWidth().
				TextAlign(ui.Center).SingleLine().MaxLines(1)
			if chip.Clicked() {
				d.epIdx = i
				if inPlayer {
					s.switchPlayerEpisode(i)
				}
			}
		}
	})
}

func (s *shell) sourcesSection(c *ui.Context, d *detailState) {
	detailSectionRow(c, "可选源", detailGap, func() {
		action := "全部 ›"
		if d.srcOpen {
			action = "收起 ›"
		}
		if ui.Text(c, action).FontSize(12.5).TextColor(colMuted).Clicked() {
			d.srcOpen = !d.srcOpen
		}
	})
	if len(d.sources) == 0 {
		ui.Text(c, "没有可选源").FontSize(13).TextColor(colMuted).Padding(4, 16)
	} else {
		labels := make([]string, len(d.sources))
		for i, src := range d.sources {
			labels[i] = src.label
			if ms := latencyText(src.latency); ms != "" {
				labels[i] += " " + ms
			}
		}
		s.choiceRows(c, labels, d.srcIdx, d.srcOpen, func(i int) {
			if i == d.srcIdx {
				return
			}
			keep := ""
			if ep, ok := d.currentEpisode(); ok {
				keep = ep.Name
			}
			d.srcIdx = i
			d.lineOpen = false
			if s.detail == d {
				s.loadDetail(d, keep)
			}
		})
	}
	if len(d.detail.Sources) <= 1 {
		return
	}
	ui.Row(c).FillWidth().Height(detailLineHeadH).Margin(detailLineGap, 0, 0, 0).Padding(0, 16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "线路").FontSize(12).TextColor(colMuted)
		ui.Box(c).Grow(1).Basis(0)
		action := "全部 ›"
		if d.lineOpen {
			action = "收起 ›"
		}
		if ui.Text(c, action).FontSize(12.5).TextColor(colMuted).Clicked() {
			d.lineOpen = !d.lineOpen
		}
	})
	labels := make([]string, len(d.detail.Sources))
	for i, line := range d.detail.Sources {
		labels[i] = line.Name
	}
	s.choiceRows(c, labels, d.lineIdx, d.lineOpen, func(i int) {
		if i == d.lineIdx {
			return
		}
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
	})
}

func (s *shell) choiceRows(c *ui.Context, labels []string, selected int, expanded bool, pick func(int)) {
	chips := func(indexes []int) {
		for _, i := range indexes {
			if chip(c.Key(i), labels[i], i == selected).Clicked() {
				pick(i)
			}
		}
	}
	if !expanded {
		ui.ScrollHorizontal(c).FillWidth().Height(detailChipH).Gap(chipGap).Padding(0, 16).Children(func() {
			all := make([]int, len(labels))
			for i := range labels {
				all[i] = i
			}
			chips(all)
		})
		return
	}
	for r, row := range packChipRows(labels, chipRowLimit) {
		ui.Row(c.Key(fmt.Sprintf("row-%d", r))).FillWidth().Wrap().Gap(chipGap).Padding(0, 16, chipGap, 16).Children(func() {
			chips(row)
		})
	}
}
