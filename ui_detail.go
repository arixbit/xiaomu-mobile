// The detail page shows the poster with the top scrim and the bottom
// fade, then play, synopsis with the favorite star, episodes, and sources.
package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// detailSource is one site's offer of the title being viewed.
type detailSource struct {
	configID            int64
	entry               library.Entry
	videoID             string
	label               string
	latency             time.Duration
	fastest             bool
	degraded            bool
	consecutiveFailures int
	preferred           bool
	preferredLine       string
}

const detailEpisodeDoubleTapDelay = 300 * time.Millisecond

const (
	detailTabEpisodes = iota
	detailTabSources
)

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

	lineIdx      int
	epIdx        int
	synOpen      bool
	activeTab    int
	activeTabSet bool
	tabIndInit   bool
	tabIndTab    int
	tabIndKey    string
	tabCenters   map[int]float32
	epRangePage  int
	epRangeSet   bool
	epTappedAt   time.Time

	fav       bool
	favLoaded bool
	favRead   uint64
	favErr    string
	resume    store.History
	hasResume bool

	scroll *ui.ScrollState
	cancel context.CancelFunc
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
		health := s.svc.SourceHealthMap()
		prefEntry, prefLine, _ := s.svc.PreferredSource(title)
		now := time.Now()
		err := s.svc.LookupTitleSources(ctx, title, func(match app.TitleMatch) {
			entryKey := safeEntryKey(match.Entry)
			h := health[entryKey]
			degraded := app.IsSourceDegraded(h, now)
			preferred := !degraded && prefEntry != "" && prefEntry == entryKey
			pLine := ""
			if preferred {
				pLine = prefLine
			}
			src := detailSource{
				configID: match.ConfigID, entry: match.Entry, videoID: string(match.Video.ID),
				label: match.Entry.Label(), latency: match.Latency,
				degraded: degraded, consecutiveFailures: h.ConsecutiveFailures,
				preferred: preferred, preferredLine: pLine,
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
	d.epTappedAt = time.Time{}
	d.err = ""
	d.favErr = ""
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go logging.Guard("loadDetail", func() {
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
			if !hasResume && src.preferredLine != "" {
				if li := lineIndexByName(detail, src.preferredLine); li >= 0 {
					d.lineIdx = li
				}
			}
			if keepEpisode != "" {
				if ei := episodeIndexByName(d.currentEpisodes(), keepEpisode); ei >= 0 {
					d.epIdx = ei
				}
			}
			d.epRangeSet = false
			s.loadDetailFavorite(d)
		})
	})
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
	go logging.Guard("loadDetailFavorite", func() {
		fav, err := s.svc.IsFavorite(name)
		s.update(func() {
			if s.detail == d && d.favRead == read {
				d.favLoaded = true
				if err == nil {
					d.fav = fav
				}
			}
		})
	})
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

// refreshDetailResume reloads the current detail source's saved watch
// history after the player closes so reopening from the same detail page
// uses the latest episode and position instead of stale load-time state.
func (s *shell) refreshDetailResume(d *detailState) {
	if d == nil || d.loading || s.svc == nil || d.srcIdx < 0 || d.srcIdx >= len(d.sources) {
		return
	}
	src := d.sources[d.srcIdx]
	resume, hasResume, err := s.svc.HistoryFor(src.configID, src.entry.Site.Key, src.videoID)
	if err != nil {
		return
	}
	prevResume, prevHas := d.resume, d.hasResume
	d.resume, d.hasResume = resume, hasResume
	if hasResume && (!prevHas || resume.Line != prevResume.Line || resume.Episode != prevResume.Episode) {
		lineIdx, epIdx := resumeSelection(d.detail, resume, true)
		if lineIdx != d.lineIdx || epIdx != d.epIdx {
			d.lineIdx, d.epIdx = lineIdx, epIdx
			d.epRangeSet = false
		}
	}
}

func (s *shell) closeDetail() {
	s.closeShareDialog()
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

func (s *shell) detailView() {
	c := ui.Current()
	d := s.detail
	insets := c.SafeArea().Peek()
	top, right, bottom, left := insets.Top, insets.Right, insets.Bottom, insets.Left
	ui.Overlay(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Right(0), style.Bottom(0), style.Left(0)).Draw(drawBackdrop)
		ui.ScrollView().TrackScroll(keepScroll(&d.scroll)).Style(style.Position(style.Absolute), style.Top(0), style.Right(right), style.Bottom(bottom), style.Left(left)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, detailTail, 0)).Children(func() {
				s.detailHeader(d)
				switch {
				case d.err != "":
					if len(d.sources) > 0 {
						s.sourcesSection(d)
					}
					s.retryBlock(d.err, 12, 16, func() {
						if len(d.sources) == 0 {
							s.findDetailSources(d)
						} else {
							s.loadDetail(d, "")
						}
					})
				case d.findingSources && len(d.sources) == 0, d.loading && d.detail.Name == "":
					s.detailLoadingStack(d)
				default:
					s.detailBody(d)
				}
			})
		})
		// The poster runs under the status icons. The fade keeps them
		// readable without a separate bar.
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Right(0), style.Left(0), style.Height(max(top+44, 88)), ui.GradientFill(topBarGradient)).PassThrough(true)
		ui.Row().Style(style.Position(style.Absolute), style.Top(top+6), style.Left(left+12), style.Right(right+12), style.Align(style.Center)).PassThrough(true).Children(func() {
			backControl("返回").OnClick(s.action(func() {
				s.closeDetail()
			}))
			ui.Box().Style(style.Grow(1), style.Basis(0)).PassThrough(true)
			if strings.TrimSpace(d.detail.Name) != "" || strings.TrimSpace(d.hint) != "" {
				shareCircleControl(40, "分享").OnClick(s.action(func() {
					s.openDetailShare()
				}))
			}
		})
	})
}

func (s *shell) detailHeader(d *detailState) {
	c := ui.Current()
	title := d.detail.Name
	if title == "" {
		title = d.hint
	}
	pic := d.coverHint
	if pic == "" {
		pic = d.detail.Pic
	}
	height := c.Size().Peek().Height
	bottom := c.SafeArea().Peek().Bottom
	heroHeight := d.detailHeroHeight(max(height-bottom, 0))
	seam := float32(1)
	if height > 0 {
		seam = heroHeight / height
	}
	ui.Box().Style(style.Width(style.Fill), style.Height(heroHeight), style.NoShrink(true), style.Overflow(style.Clip), ui.GradientFill(detailPosterWash(backdropColor(seam)))).Children(func() {
		if pic != "" {
			// The wash sits behind the picture. Masking the picture (instead
			// of laying a gradient on top of it) is what makes the lower half
			// actually disappear: the image would otherwise cover that layer.
			largePosterImage(pic).ObjectPosition(0.5, 0.28).Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0), style.Background(style.Transparent)).Mask(ui.Mask{Image: detailPosterMask()})
		}
		ui.Column().Style(style.Position(style.Absolute), style.Left(16), style.Right(16), style.Bottom(28), style.Align(style.Center)).Children(func() {
			ui.Text(title).Style(style.FontSize(27), style.FontWeight(style.Bold), style.TextColor(colText), style.TextAlign(style.Center), ui.TextShadow(0, 2, 10, style.RGBA(0, 0, 0, 0.55)), style.Width(style.Fill), style.MaxLines(2))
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
func detailPosterWash(end style.Color) ui.LinearGradient {
	return ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: style.Hex("#0b1530"), At: 0},
		{Color: style.Hex("#0b1530"), At: 0.38},
		{Color: end, At: 0.72},
		{Color: end, At: 1},
	}}
}

// detailPosterMask keeps the picture where the design's overlay is
// transparent and removes it where that overlay becomes solid.
func detailPosterMask() ui.LinearGradient {
	return ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: style.RGBA(255, 255, 255, 0.82), At: 0},
		{Color: style.RGB(255, 255, 255), At: 0.38},
		{Color: style.RGBA(255, 255, 255, 0.45), At: 0.72},
		{Color: style.Transparent, At: 1},
	}}
}

func detailSectionRow(title string, gap float32, trailing func()) {
	ui.Row().Style(style.Width(style.Fill), style.Height(detailHeadH), style.Margin(gap, 0, 0, 0), style.Padding(0, 16), style.Align(style.Center)).Children(func() {
		ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(colText))
		ui.Box().Style(style.Grow(1), style.Basis(0))
		if trailing != nil {
			trailing()
		}
	})
}

func (s *shell) detailBody(d *detailState) {
	ep, hasEp := d.currentEpisode()
	detailPlaySlot(func() {
		label := playButtonLabel(ep.Name, d.epIdx, d.isResumeEpisode())
		// The pill carries the height. A Text of that height keeps the
		// words on the top line and leaves the rest of the button empty.
		play := ui.Row().Style(style.Width(style.Fill), style.Height(detailPlayH), style.Align(style.Center), style.Background(colAccent), style.Radius(999)).Role(ui.RoleButton).Disabled(!hasEp || d.loading)
		play.Children(func() {
			ui.Text("▶ "+label).Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(colAccentText), style.TextAlign(style.Center), style.Grow(1), style.Basis(0), style.MinWidth(0), style.SingleLine(true), style.MaxLines(1))
		})
		play.OnClick(s.action(func() {
			d.epTappedAt = time.Time{}
			s.openPlayerFromDetail(d)
		}))
	})
	detailSectionRow("简介", detailGap, func() { s.detailFavStar(d) })
	if d.favErr != "" {
		ui.Text(d.favErr).Style(style.FontSize(12), style.TextColor(colAccentLt), style.Padding(0, 16, 6, 16))
	}
	if syn := d.detail.Content; syn != "" {
		synEl := ui.Text(syn).Style(style.FontSize(13.5), style.FixedLineHeight(22), style.TextColor(style.RGBA(244, 246, 251, 0.9)), style.Padding(0, 16))
		if !d.synOpen {
			synEl.Style(style.Height(detailSynH), style.MaxLines(2), style.Overflow(style.Clip))
		}
		toggle := "展开简介"
		if d.synOpen {
			toggle = "收起简介"
		}
		ui.Text(toggle).Style(style.FontSize(13), style.TextColor(colAccentLt), style.Height(detailMoreH), style.Padding(6, 16, 0, 16)).Role(ui.RoleButton).OnClick(s.action(func() {
			d.synOpen = !d.synOpen
		}))
	}
	s.detailLowerSection(d)
}

// detailLoadingStack mirrors the final Plan B page while the title or
// its sources are still arriving, so the poster, nav strip and grid/rows
// stay put when real content arrives.
func (s *shell) detailLoadingStack(d *detailState) {
	detailPlaySlot(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(detailPlayH), style.Radius(999), style.Background(colPlaceholder))
	})
	detailSectionRow("简介", detailGap, func() {
		ui.Box().Style(style.Width(20), style.Height(20), style.Radius(10), style.Background(colPlaceholder))
	})
	ui.Column().Style(style.Width(style.Fill), style.Height(detailSynH), style.Padding(0, 16), style.Gap(8), style.Overflow(style.Clip)).Children(func() {
		skelLineFill(12)
		skelLine(180, 12)
	})
	ui.Box().Style(style.Width(style.Fill), style.Height(detailMoreH), style.Padding(8, 16, 0, 16)).Children(func() {
		ui.Box().Style(style.Width(72), style.Height(12), style.Radius(4), style.Background(colPlaceholder))
	})
	active := detailTabEpisodes
	if d.activeTabSet && d.activeTab == detailTabSources {
		active = detailTabSources
	}
	s.detailNavStrip(d, active)
	if active == detailTabSources {
		s.detailSourcesBlock(d, false)
	} else {
		skelEpisodeGrid(16)
	}
}

func detailPlaySlot(body func()) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(detailPlayTop, 16, 0, 16)).Children(body)
}

func (s *shell) detailFavStar(d *detailState) {
	colr := colMuted
	if d.fav {
		colr = colAccent
	}
	btn := ui.Column().Style(style.Width(44), style.Height(44), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).
		Role(ui.RoleButton).Label("追剧").Disabled(!d.favLoaded || d.loading || d.detail.Name == "" || len(d.sources) == 0)
	btn.Children(func() {
		if d.fav {
			iconFill(20, colr, iconStar)
		} else {
			iconBox(20, colr, iconStar)
		}
	})
	btn.OnClick(s.action(func() {
		s.toggleDetailFavorite(d)
	}))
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
	go logging.Guard("saveDetailFavorite", func() {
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
	})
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

func (d *detailState) sourceStatusText() string {
	switch {
	case d.findingSources && len(d.sources) == 0:
		return "正在查找片源…"
	case d.loading:
		return "正在加载线路…"
	case d.err != "":
		return "线路加载失败"
	case d.findingSources:
		return fmt.Sprintf("已找到 %d 个源", len(d.sources))
	default:
		return ""
	}
}

// detailLowerSection renders everything below the synopsis:
// multi-episode titles (or titles still loading) use a flat 选集 · 片源
// tab strip (no 全部 ›); single-episode titles skip 选集 and show 片源 directly.
func (s *shell) detailLowerSection(d *detailState) {
	eps := d.currentEpisodes()
	multiEp := len(eps) > 1 || d.loading
	hasSources := len(d.sources) > 0 || len(d.detail.Sources) > 1 || d.findingSources

	if !multiEp {
		if hasSources {
			s.detailSourcesBlock(d, true)
		}
		return
	}
	if !hasSources {
		detailSectionRow("选集", detailGap, nil)
		if d.loading {
			skelEpisodeGrid(16)
		} else {
			s.episodesSection(d)
		}
		return
	}

	active := detailTabEpisodes
	if d.activeTabSet && (d.activeTab == detailTabEpisodes || d.activeTab == detailTabSources) {
		active = d.activeTab
	}
	s.detailNavStrip(d, active)
	if active == detailTabSources {
		s.detailSourcesBlock(d, false)
	} else if d.loading {
		skelEpisodeGrid(16)
	} else {
		s.episodesSection(d)
	}
}

func (s *shell) detailNavStrip(d *detailState, active int) {
	c := ui.Current()
	const (
		navPadX float32 = 16
		navGap  float32 = 24
		tabPadX float32 = navGap / 2
	)
	tabs := []int{detailTabEpisodes, detailTabSources}
	status := d.sourceStatusText()
	if d.tabCenters == nil {
		d.tabCenters = make(map[int]float32, len(tabs))
	}
	cursor := navPadX - tabPadX
	for _, tab := range tabs {
		label := "选集"
		if tab == detailTabSources {
			label = "片源"
		}
		txtStyle := style.Of(style.FontSize(14.5))
		if tab == active {
			txtStyle = style.Of(style.FontSize(15), style.FontWeight(style.Bold))
		}
		w := c.ShapeText(label, txtStyle, 0).Width + tabPadX*2
		d.tabCenters[tab] = cursor + w/2
		cursor += w
	}
	const sig = "ep|src"
	targetX := d.tabCenters[active]
	ind := s.detailTabInd
	if ind != nil {
		if !d.tabIndInit || d.tabIndKey != sig {
			d.tabIndInit = true
			d.tabIndKey = sig
			d.tabIndTab = active
			ind.Jump(targetX)
		} else if d.tabIndTab != active || abs32(ind.Target()-targetX) > 0.5 {
			d.tabIndTab = active
			ind.Set(targetX)
		}
	}

	ui.Box().Style(style.Width(style.Fill), style.Height(44), style.Margin(detailGap, 0, 8, 0)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(44), style.Padding(0, navPadX-tabPadX), style.Align(style.Center)).Children(func() {
			for _, tab := range tabs {
				tab := tab
				on := tab == active
				label := "选集"
				if tab == detailTabSources {
					label = "片源"
				}
				fg := colMuted
				size := float32(14.5)
				if on {
					fg = colText
					size = 15
				}
				item := ui.Row().Style(style.Height(44), style.Padding(0, tabPadX), style.Align(style.Center), style.NoShrink(true)).
					Role(ui.RoleButton).Label(label)
				item.Children(func() {
					txt := ui.Text(label).Style(style.FontSize(size), style.TextColor(fg), style.SingleLine(true))
					if on {
						txt.Style(style.FontWeight(style.Bold))
					}
				})
				item.OnClick(s.action(func() {
					d.activeTab = tab
					d.activeTabSet = true
				}))
			}
			ui.Box().Style(style.Grow(1), style.Basis(0))
			if status != "" {
				ui.Text(status).Style(style.FontSize(12), style.TextColor(colMuted), style.SingleLine(true), style.NoShrink(true), style.Padding(0, tabPadX, 0, 0))
			}
		})
		if ind != nil {
			ui.Box().Style(
				style.Position(style.Absolute), style.Left(-9), style.Bottom(1),
				style.Width(18), style.Height(3), style.Radius(1.5), style.Background(colAccent),
				ui.LivePose(ui.AnimatedPose{X: ind}),
			).PassThrough(true)
		} else {
			ui.Box().Style(
				style.Position(style.Absolute), style.Left(targetX-9), style.Bottom(1),
				style.Width(18), style.Height(3), style.Radius(1.5), style.Background(colAccent),
			).PassThrough(true)
		}
	})
}

// episodesSection renders flat 选集 directly (5-column grid + 20-episode
// range selector when >20, or left-aligned full rows for long/dated labels).
func (s *shell) episodesSection(d *detailState) {
	c := ui.Current()
	eps := d.currentEpisodes()
	if len(eps) == 0 {
		ui.Text("这个源没有剧集").Style(style.FontSize(13), style.TextColor(colMuted), style.Padding(8, 16))
		return
	}
	start, end := 0, len(eps)
	if len(eps) > portraitEpisodeRangeSize {
		pages := (len(eps) + portraitEpisodeRangeSize - 1) / portraitEpisodeRangeSize
		if !d.epRangeSet {
			d.epRangePage = d.epIdx / portraitEpisodeRangeSize
		}
		if d.epRangePage < 0 {
			d.epRangePage = 0
		}
		if d.epRangePage >= pages {
			d.epRangePage = pages - 1
		}
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Gap(18), style.Padding(0, 16, 10, 16)).Children(func() {
			for page := range pages {
				page := page
				from := page*portraitEpisodeRangeSize + 1
				to := min((page+1)*portraitEpisodeRangeSize, len(eps))
				label := fmt.Sprintf("%d–%d", from, to)
				fg := colFaint
				if page == d.epRangePage {
					fg = colAccentLt
				}
				ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(fg), style.Padding(4, 0), style.NoShrink(true)).
					Role(ui.RoleButton).OnClick(s.action(func() {
					d.epRangePage = page
					d.epRangeSet = true
				}))
			}
		})
		start = d.epRangePage * portraitEpisodeRangeSize
		end = min(start+portraitEpisodeRangeSize, len(eps))
	}
	selected := -1
	if d.epIdx >= start && d.epIdx < end {
		selected = d.epIdx - start
	}
	showEpisodeChoices(episodeNames(eps[start:end]), selected, true, nil, nil, portraitEpisodeRowWidth(), 16, false, func(i int) {
		defer s.refresh()
		if d.pickEpisode(start+i, c.Now()) {
			s.openPlayerFromDetail(d)
		}
	})
}

// pickEpisode selects immediately and reports a second tap on the same chip.
func (d *detailState) pickEpisode(index int, now time.Time) bool {
	double := index == d.epIdx && !d.epTappedAt.IsZero() && now.Sub(d.epTappedAt) <= detailEpisodeDoubleTapDelay
	d.epIdx = index
	if double {
		d.epTappedAt = time.Time{}
	} else {
		d.epTappedAt = now
	}
	return double
}

func (s *shell) sourcesSection(d *detailState) {
	s.detailSourcesBlock(d, true)
}

// detailSourcesBlock renders a flat vertical list of sources with 线路 chips underneath (no 全部 ›).
func (s *shell) detailSourcesBlock(d *detailState, showHeading bool) {
	waitingForSources := d.findingSources && len(d.sources) == 0
	status := d.sourceStatusText()
	if showHeading {
		detailSectionRow("片源", detailGap, func() {
			if status != "" {
				ui.Text(status).Style(style.FontSize(12), style.TextColor(colMuted))
			}
		})
	}
	if waitingForSources {
		skelSourceRows(16, 3)
	} else if len(d.sources) > 0 {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, 16)).Children(func() {
			for i, src := range d.sources {
				i, src := i, src
				selected := i == d.srcIdx
				nameColor := colText
				switch {
				case selected:
					nameColor = colAccentLt
				case src.degraded:
					nameColor = colMuted
				}
				row := ui.Row().Key(i).Style(
					style.Width(style.Fill), style.MinHeight(46),
					style.Padding(9, 2), style.Gap(10), style.Align(style.Center),
				)
				if i < len(d.sources)-1 {
					row.Style(style.BorderColor(colLineSoft), style.BorderWidth(0, 0, 1, 0))
				}
				row.Children(func() {
					ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
						nameText := ui.Text(src.label).Style(style.FontSize(14), style.TextColor(nameColor), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.MaxLines(1))
						if selected {
							nameText.Style(style.FontWeight(style.Bold))
						}
						if src.degraded {
							ui.Text("连续失败").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(colAccentLt), style.NoShrink(true))
						} else if src.preferred {
							ui.Text("上次可用").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(colOK), style.NoShrink(true))
						}
					})
					if ms := latencyText(src.latency); ms != "" {
						msColor := colFaint
						if selected {
							msColor = colAccentLt
						}
						ui.Text(ms).Style(style.FontSize(12), style.TextColor(msColor), style.NoShrink(true))
					}
				})
				row.OnClick(s.action(func() {
					if i != d.srcIdx {
						keep := ""
						if ep, ok := d.currentEpisode(); ok {
							keep = ep.Name
						}
						d.srcIdx = i
						s.loadDetail(d, keep)
					}
				}))
			}
		})
	}
	if (waitingForSources || d.loading || d.err != "") && len(d.detail.Sources) != 1 {
		skelLineChips(16, true)
		return
	}
	if len(d.detail.Sources) <= 1 {
		return
	}
	topPad := float32(16)
	if len(d.sources) == 0 {
		topPad = 2
	}
	ui.Text("线路").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(colFaint), style.Padding(topPad, 16, 8, 16))
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Padding(0, 16)).Children(func() {
		for i, line := range d.detail.Sources {
			i, line := i, line
			chip(line.Name, i == d.lineIdx).Style(style.Height(detailChipH)).OnClick(s.action(func() {
				if i != d.lineIdx {
					keep := ""
					if ep, ok := d.currentEpisode(); ok {
						keep = ep.Name
					}
					d.lineIdx = i
					d.epTappedAt = time.Time{}
					d.epIdx = 0
					if ei := episodeIndexByName(d.currentEpisodes(), keep); ei >= 0 {
						d.epIdx = ei
					}
					d.epRangeSet = false
				}
			}))
		}
	})
}
