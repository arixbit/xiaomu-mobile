// The detail page follows detail-fav-v2.html: poster with the
// top scrim and the bottom fade, then play, synopsis with the
// favorite star, episodes, then sources.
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

	lineIdx    int
	epIdx      int
	epsOpen    bool
	srcOpen    bool
	lineOpen   bool
	synOpen    bool
	epRevealed int

	fav       bool
	favLoaded bool
	favRead   uint64
	favErr    string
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
	d.favErr = ""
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
			d.epRevealed = -1
			s.loadDetailFavorite(d)
		})
	}()
}

func (s *shell) loadDetailFavorite(d *detailState) {
	name := d.detail.Name
	if name == "" {
		return
	}
	d.favRead++
	read := d.favRead
	if write := s.favoriteWrites[store.NameKey(name)]; write != nil {
		d.fav, d.favLoaded = write.desired, true
		return
	}
	d.favLoaded = false
	go func() {
		fav, err := s.svc.IsFavorite(name)
		s.update(func() {
			if s.detail == d && d.favRead == read {
				d.favLoaded = true
				if err == nil {
					d.fav = fav
				}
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

// fiveChipWidth fits exactly five episode squares in the row.
// The next one starts at the clip, so it does not peek in.
func fiveChipWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	inner := width - left - right - 32
	if inner < 160 {
		inner = 160
	}
	return (inner - 4*8) / 5
}

func scrollEpisodeStrip(scroll *ui.ScrollState, index int, chipW float32) {
	scroll.X = float32(max(0, index-2)) * (chipW + 8)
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
		ui.Box(c).Absolute().Top(0).Right(0).Bottom(0).Left(0).Draw(drawBackdrop)
		ui.Scroll(c).Absolute().Top(0).Right(right).Bottom(bottom).Left(left).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, detailTail, 0).Children(func() {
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
					s.detailLoadingStack(c, d)
				default:
					s.detailBody(c, d)
				}
			})
		})
		// The poster runs under the status icons. The fade keeps them
		// readable without a separate bar.
		ui.Box(c).Absolute().Top(0).Right(0).Left(0).Height(max(top+44, 88)).
			LinearGradient(topBarGradient).PassThrough()
		ui.Row(c).Absolute().Top(top + 8).Left(left + 14).PassThrough().Children(func() {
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
	_, _, bottom, _ := c.SafeArea()
	heroHeight := d.detailHeroHeight(max(height-bottom, 0))
	seam := float32(1)
	if height > 0 {
		seam = heroHeight / height
	}
	ui.Box(c).FillWidth().Height(heroHeight).Shrink(0).Clip().LinearGradient(detailPosterWash(backdropColor(seam))).Children(func() {
		if pic != "" {
			// The wash sits behind the picture. Masking the picture (instead
			// of laying a gradient on top of it) is what makes the lower half
			// actually disappear: the image would otherwise cover that layer.
			largePosterImage(c, pic).Absolute().Left(0).Right(0).Top(0).Bottom(0).
				Background(ui.Transparent).ObjectPosition(0.5, 0.28).
				MaskLinearGradient(detailPosterMask())
		}
		ui.Column(c).Absolute().Left(16).Right(16).Bottom(28).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(27).Bold().TextColor(colText).TextAlign(ui.Center).
				TextShadow(0, 2, 10, ui.RGBA(0, 0, 0, 0.55)).FillWidth().MaxLines(2)
		})
	})
}

// Collapsed detail chrome, measured top to bottom. The poster takes
// whatever height is left in the viewport, so play, a two-line
// synopsis, one episode row and the source rows fill one screen on
// any phone. Expanding a section scrolls; it does not shrink the poster.
const (
	detailPlayTop   float32 = 12
	detailPlayH     float32 = 48
	detailGap       float32 = 14
	detailHeadH     float32 = 44
	detailSynH      float32 = 44
	detailMoreH     float32 = 28
	detailChipH     float32 = 36
	detailLineGap   float32 = 8
	detailLineHeadH float32 = 28
	detailTail      float32 = 8
	detailHeroMin   float32 = 188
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

func (d *detailState) detailHeroHeight(viewport float32) float32 {
	// Until the detail arrives, reserve the common case: a synopsis
	// and more than one line. A known single line or an empty synopsis
	// gives that room to the poster instead.
	synopsis := d.detail.Content != "" || d.detail.Name == ""
	lines := len(d.detail.Sources) != 1
	hero := viewport - detailChromeHeight(synopsis, lines)
	if hero < detailHeroMin {
		return detailHeroMin
	}
	return hero
}

// detailPosterWash is the opaque color the poster dissolves into.
// end is the page gradient at the poster's bottom edge, so the fade
// does not meet the page on a different color.
func detailPosterWash(end ui.Color) ui.LinearGradient {
	return ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: ui.Hex("#0b1530"), At: 0},
		{Color: ui.Hex("#0b1530"), At: 0.38},
		{Color: end, At: 0.72},
		{Color: end, At: 1},
	}}
}

// detailPosterMask keeps the picture where the design's overlay is
// transparent and removes it where that overlay becomes solid.
func detailPosterMask() ui.LinearGradient {
	return ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: ui.RGBA(255, 255, 255, 0.82), At: 0},
		{Color: ui.RGB(255, 255, 255), At: 0.38},
		{Color: ui.RGBA(255, 255, 255, 0.45), At: 0.72},
		{Color: ui.Transparent, At: 1},
	}}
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

func (s *shell) detailBody(c *ui.Context, d *detailState) {
	ep, hasEp := d.currentEpisode()
	detailPlaySlot(c, func() {
		label := playButtonLabel(ep.Name, d.epIdx, d.isResumeEpisode())
		// The pill carries the height. A Text of that height keeps the
		// words on the top line and leaves the rest of the button empty.
		play := ui.Row(c).FillWidth().Height(detailPlayH).AlignItems(ui.Center).
			Background(colAccent).Radius(999).Role(ui.RoleButton).Disabled(!hasEp || d.loading)
		play.Children(func() {
			ui.Text(c, "▶ "+label).FontSize(16).Bold().TextColor(ui.RGB(255, 255, 255)).
				TextAlign(ui.Center).Grow(1).Basis(0).MinWidth(0).SingleLine().MaxLines(1)
		})
		if play.Clicked() {
			s.openPlayerFromDetail(d)
		}
	})
	detailSectionRow(c, "简介", detailGap, func() { s.detailFavStar(c, d) })
	if d.favErr != "" {
		ui.Text(c, d.favErr).FontSize(12).TextColor(colAccentLt).Padding(0, 16, 6, 16)
	}
	if syn := d.detail.Content; syn != "" {
		synEl := ui.Text(c, syn).FontSize(13.5).FixedLineHeight(22).TextColor(ui.RGBA(244, 246, 251, 0.9)).Padding(0, 16)
		if !d.synOpen {
			synEl.Height(detailSynH).MaxLines(2).Clip()
		}
		toggle := "展开简介"
		if d.synOpen {
			toggle = "收起简介"
		}
		if ui.Text(c, toggle).FontSize(13).TextColor(colAccentLt).Height(detailMoreH).Padding(6, 16, 0, 16).Role(ui.RoleButton).Clicked() {
			d.synOpen = !d.synOpen
		}
	}
	if d.loading {
		detailEpisodeSkeleton(c)
	} else {
		s.episodesSection(c, d, nil)
	}
	s.sourcesSection(c, d)
}

// detailLoadingStack mirrors the collapsed page while the title or
// its sources are still arriving, so the poster and the rows do not
// jump when the real text shows up.
func (s *shell) detailLoadingStack(c *ui.Context, d *detailState) {
	detailPlaySlot(c, func() {
		ui.Box(c).FillWidth().Height(detailPlayH).Radius(999).Background(colPlaceholder)
	})
	detailSectionRow(c, "简介", detailGap, func() {
		ui.Box(c).Size(20, 20).Radius(10).Background(colPlaceholder)
	})
	ui.Column(c).FillWidth().Height(detailSynH).Padding(0, 16).Gap(8).Clip().Children(func() {
		skelLineFill(c, 12)
		skelLine(c, 180, 12)
	})
	ui.Box(c).FillWidth().Height(detailMoreH).Padding(8, 16, 0, 16).Children(func() {
		ui.Box(c).Width(72).Height(12).Radius(4).Background(colPlaceholder)
	})
	detailEpisodeSkeleton(c)
	s.sourcesSection(c, d)
}

func detailEpisodeSkeleton(c *ui.Context) {
	detailSectionRow(c, "选集", detailGap, func() {
		ui.Box(c).Width(48).Height(12).Radius(4).Background(colPlaceholder)
	})
	ui.Row(c).FillWidth().Height(detailChipH).Gap(8).Padding(0, 16).Children(func() {
		skelChoiceChips(c, 4, 62, detailChipH, 12)
	})
}

func detailPlaySlot(c *ui.Context, body func()) {
	ui.Column(c).FillWidth().Padding(detailPlayTop, 16, 0, 16).Children(body)
}

func (s *shell) detailFavStar(c *ui.Context, d *detailState) {
	colr := colMuted
	if d.fav {
		colr = colAccent
	}
	btn := ui.Column(c).Size(32, 32).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Role(ui.RoleButton).Label("追剧").Disabled(!d.favLoaded || d.loading || d.detail.Name == "" || len(d.sources) == 0)
	btn.Children(func() {
		if d.fav {
			iconFill(c, 20, colr, iconStar)
		} else {
			iconBox(c, 20, colr, iconStar)
		}
	})
	if btn.Clicked() {
		s.toggleDetailFavorite(d)
	}
}

func (s *shell) toggleDetailFavorite(d *detailState) {
	name := d.detail.Name
	if name == "" || d.srcIdx < 0 || d.srcIdx >= len(d.sources) {
		return
	}
	src := d.sources[d.srcIdx]
	key := store.NameKey(name)
	write := s.favoriteWrites[key]
	start := write == nil
	if start {
		write = &detailFavoriteWrite{saved: d.fav}
		if s.favoriteWrites == nil {
			s.favoriteWrites = make(map[string]*detailFavoriteWrite)
		}
		s.favoriteWrites[key] = write
	}
	d.favRead++
	d.favErr = ""
	d.fav = !d.fav
	write.desired = d.fav
	write.revision++
	write.favorite = store.Favorite{
		Name: name, Pic: d.detail.Pic, ConfigID: src.configID,
		SiteKey: src.entry.Site.Key, EntryKey: src.entry.Key(), VideoID: src.videoID,
	}
	if start {
		s.saveDetailFavorite(key, write)
	}
}

type detailFavoriteWrite struct {
	favorite store.Favorite
	desired  bool
	saved    bool
	revision uint64
}

func (s *shell) saveDetailFavorite(key string, write *detailFavoriteWrite) {
	favorite, desired, revision := write.favorite, write.desired, write.revision
	go func() {
		var err error
		if desired {
			err = s.svc.AddFavorite(favorite)
		} else {
			err = s.svc.RemoveFavorite(favorite.Name)
			if errors.Is(err, store.ErrNotFound) {
				err = nil // the requested state already exists
			}
		}
		s.update(func() {
			if s.finishDetailFavorite(key, write, desired, revision, err) {
				s.saveDetailFavorite(key, write)
			} else {
				s.loadFavorites()
			}
		})
	}()
}

// finishDetailFavorite serializes writes per title. A tap that arrived
// during a write keeps its optimistic state until the latest intent settles.
func (s *shell) finishDetailFavorite(key string, write *detailFavoriteWrite, attempted bool, revision uint64, err error) bool {
	if err == nil {
		write.saved = attempted
	}
	if write.revision != revision && write.desired != write.saved {
		return true
	}
	delete(s.favoriteWrites, key)
	if d := s.detail; d != nil && store.NameKey(d.detail.Name) == key {
		d.favRead++
		d.favLoaded = true
		d.fav = write.saved
		if write.desired != write.saved {
			d.favErr = "追剧状态没保存成功，请再试一次"
		}
	}
	return false
}

// episodesSection renders 选集： one horizontal row (auto-scrolled
// to the current episode) + 全部 expanding to a grid. A player
// shares its scroll position with the strip and plays on selection.
func (s *shell) episodesSection(c *ui.Context, d *detailState, p *playerState) {
	eps := d.currentEpisodes()
	inPlayer := p != nil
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
	if d.epsOpen {
		ui.Grid(c).Columns(5).Gap(8).Padding(2, 16).FillWidth().Children(func() {
			for i, ep := range eps {
				s.episodeChip(c.Key(i), d, i, ep, inPlayer, 0)
			}
		})
		return
	}
	chipW := fiveChipWidth(c)
	row := ui.ScrollHorizontal(c).FillWidth().Height(detailChipH).Gap(8).Padding(0, 16).Clip().Scrollbars(false)
	scroll := &d.epScroll
	revealed := &d.epRevealed
	if inPlayer {
		scroll = &p.epScroll
		revealed = &p.epRevealed
	}
	if *revealed != d.epIdx {
		*revealed = d.epIdx
		scrollEpisodeStrip(scroll, d.epIdx, chipW)
	}
	row.TrackScroll(scroll).Children(func() {
		for i, ep := range eps {
			s.episodeChip(c.Key(i), d, i, ep, inPlayer, chipW)
		}
	})
}

// episodeChip is the prototype .ep: fixed 52 wide, flat fill,
// hairline border, radius 14; selected is accent-soft.
func (s *shell) episodeChip(c *ui.Context, d *detailState, i int, ep catalog.Episode, inPlayer bool, chipW float32) {
	bg, fg, brd := ui.RGBA(255, 255, 255, 0.07), colText, ui.RGBA(255, 255, 255, 0.08)
	if i == d.epIdx {
		bg, fg, brd = colAccentSft, colAccentLt, colAccentBrd
	}
	chip := ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Background(bg).
		Border(1, brd).Radius(12).Shrink(0)
	chip.Children(func() {
		ui.Text(c, episodeChipLabel(ep.Name)).FontSize(13).TextColor(fg).
			TextAlign(ui.Center).SingleLine().MaxLines(1)
	})
	if d.epsOpen {
		chip.FillWidth().Padding(10, 4)
	} else {
		chip.Width(chipW).Height(detailChipH).Padding(0, 4)
	}
	if chip.Clicked() {
		d.epIdx = i
		if inPlayer {
			s.switchPlayerEpisode(i)
		}
	}
}

// sourcesSection renders 可选源: latency on each chip, a horizontal
// row that expands in place, and a 线路 row only when the chosen
// source has more than one line.
func (s *shell) sourcesSection(c *ui.Context, d *detailState) {
	waitingForSources := d.findingSources && len(d.sources) == 0
	status := ""
	switch {
	case waitingForSources:
		status = "正在查找片源…"
	case d.loading:
		status = "正在加载线路…"
	case d.err != "":
		status = "线路加载失败"
	case d.findingSources:
		status = fmt.Sprintf("已找到 %d 个源", len(d.sources))
	}
	detailSectionRow(c, "可选源", detailGap, func() {
		if status != "" {
			ui.Text(c, status).FontSize(12).TextColor(colMuted)
			return
		}
		action := "全部 ›"
		if d.srcOpen {
			action = "收起 ›"
		}
		if ui.Text(c, action).FontSize(12.5).TextColor(colMuted).Clicked() {
			d.srcOpen = !d.srcOpen
		}
	})
	if waitingForSources {
		ui.Row(c).FillWidth().Height(detailChipH).Gap(8).Padding(0, 16).Children(func() {
			skelChoiceChips(c, 3, 72, detailChipH, 999)
		})
	} else if len(d.sources) > 0 {
		choices := func() {
			for i, src := range d.sources {
				label := src.label
				if ms := latencyText(src.latency); ms != "" {
					label += " " + ms
				}
				if chip(c.Key(i), label, i == d.srcIdx).Height(detailChipH).Clicked() && i != d.srcIdx {
					keep := ""
					if ep, ok := d.currentEpisode(); ok {
						keep = ep.Name
					}
					d.srcIdx = i
					d.lineOpen = false
					s.loadDetail(d, keep)
				}
			}
		}
		if d.srcOpen {
			ui.Row(c).FillWidth().Wrap().Gap(8).Padding(0, 16).Children(choices)
		} else {
			ui.ScrollHorizontal(c).FillWidth().Height(detailChipH).Gap(8).Padding(0, 16).Children(choices)
		}
	}
	if (waitingForSources || d.loading || d.err != "") && len(d.detail.Sources) != 1 {
		detailLineSkeleton(c)
		return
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
	choices := func() {
		for i, line := range d.detail.Sources {
			if chip(c.Key(i), line.Name, i == d.lineIdx).Height(detailChipH).Clicked() && i != d.lineIdx {
				keep := ""
				if ep, ok := d.currentEpisode(); ok {
					keep = ep.Name
				}
				d.lineIdx = i
				d.epIdx = 0
				if ei := episodeIndexByName(d.currentEpisodes(), keep); ei >= 0 {
					d.epIdx = ei
				}
				d.epRevealed = -1
			}
		}
	}
	if d.lineOpen {
		ui.Row(c).FillWidth().Wrap().Gap(8).Padding(0, 16).Children(choices)
	} else {
		ui.ScrollHorizontal(c).FillWidth().Height(detailChipH).Gap(8).Padding(0, 16).Children(choices)
	}
}

func detailLineSkeleton(c *ui.Context) {
	ui.Row(c).FillWidth().Height(detailLineHeadH).Margin(detailLineGap, 0, 0, 0).Padding(0, 16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "线路").FontSize(12).TextColor(colMuted)
		ui.Box(c).Grow(1).Basis(0)
		ui.Box(c).Width(48).Height(12).Radius(4).Background(colPlaceholder)
	})
	ui.Row(c).FillWidth().Height(detailChipH).Gap(8).Padding(0, 16).Children(func() {
		skelChoiceChips(c, 3, 64, detailChipH, 999)
	})
}
