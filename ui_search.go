// The search page （搜索子页）: opened from the home top search box,
// full-screen over the tabs (no tab bar, prototype s-search).
// Idle state: 搜索历史 chips, 热门搜索 chips, 继续观看 strip.
// Results: 按片聚合 (one title, N source rows under it, fastest
// first) or 按源分组 (one section per source), with the prototype
// status line counting answered sources and timeouts. Search runs
// on submit / chip tap (the prototype's per-keystroke fake search
// would hammer real sources).
package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/library"
)

const (
	searchModeAgg = iota
	searchModeSrc
)

type searchState struct {
	open         bool
	query        string
	pendingFocus bool

	mode       int
	filter     int // 0 全部 / 1 只看我的库 / 2 有弹幕 (prototype示意，未接过滤）
	filterNote string

	searching    bool
	searchDone   bool
	groups       []searchGroup
	searchErr    string
	searchCancel context.CancelFunc
	searchCfgID  int64
	total        int // enabled sites in the current config (status line)

	resultGroupCount int
	resultTitles     []titleGroup
	resultRows       [2][]searchResultRow

	history       []string
	historyLoaded bool
}

// A section heading uses item -1. Other rows point into the same group.
type searchResultRow struct {
	group, item int
}

func (q *searchState) prepareResults() {
	if q.resultGroupCount == len(q.groups) {
		return
	}
	q.resultGroupCount = len(q.groups)
	q.resultTitles = titleGroupsOf(q.groups)
	q.resultRows = [2][]searchResultRow{}
	for i, title := range q.resultTitles {
		q.resultRows[searchModeAgg] = append(q.resultRows[searchModeAgg], searchResultRow{i, -1})
		for j := range title.Sources {
			q.resultRows[searchModeAgg] = append(q.resultRows[searchModeAgg], searchResultRow{i, j})
		}
	}
	for i, group := range q.groups {
		q.resultRows[searchModeSrc] = append(q.resultRows[searchModeSrc], searchResultRow{i, -1})
		for j := range group.Videos {
			q.resultRows[searchModeSrc] = append(q.resultRows[searchModeSrc], searchResultRow{i, j})
		}
	}
}

// openSearch enters the search page (home search box tap).
func (s *shell) openSearch() {
	s.search.open = true
	s.search.pendingFocus = true
	s.loadSearchHistory()
}

// closeSearch returns to the home tab, cancelling any live search.
func (s *shell) closeSearch() {
	s.cancelSearch()
	s.search.open = false
}

func (s *shell) cancelSearch() {
	if s.search.searchCancel != nil {
		s.search.searchCancel()
		s.search.searchCancel = nil
	}
	s.search.searching = false
}

func (s *shell) loadSearchHistory() {
	go func() {
		history, err := s.svc.SearchHistory(20)
		s.update(func() {
			s.search.historyLoaded = true
			if err == nil {
				s.search.history = history
			}
		})
	}()
}

// runSearch starts a cross-source search for the current query.
func (s *shell) runSearch() {
	keyword := strings.TrimSpace(s.search.query)
	if keyword == "" {
		return
	}
	if s.search.searchCancel != nil {
		s.search.searchCancel()
	}
	s.search.searching = true
	s.search.searchDone = false
	s.search.groups = nil
	s.search.resultGroupCount = -1
	s.search.resultTitles = nil
	s.search.resultRows = [2][]searchResultRow{}
	s.search.total, s.search.searchCfgID = 0, 0
	s.search.searchErr = ""
	s.search.filterNote = ""
	go func() { _ = s.svc.RecordSearch(keyword) }()
	s.search.searchCancel = background(func(ctx context.Context) {
		if cfg, err := s.svc.CurrentConfig(); err == nil {
			sites, _ := s.svc.Sites(cfg.ID)
			enabled := 0
			for _, site := range sites {
				if site.Enabled && !site.Missing {
					enabled++
				}
			}
			s.update(func() {
				if ctx.Err() != nil {
					return
				}
				s.search.searchCfgID = cfg.ID
				s.search.total = enabled
			})
		}
		err := s.svc.SearchAll(ctx, keyword, func(r library.SiteResult) {
			g := searchGroupOf(r)
			s.update(func() {
				if ctx.Err() == nil {
					s.search.groups = append(s.search.groups, g)
				}
			})
		})
		s.update(func() {
			if ctx.Err() != nil {
				return
			}
			s.search.searchDone = true
			if err != nil {
				s.search.searchErr = searchEmptyText(err)
			}
		})
	})
}

// searchTitle opens the search page pre-filled with one title and
// searches it (poster taps on the discovery lists).
func (s *shell) searchTitle(title string) {
	s.tab = tabHome
	s.search.query = title
	s.search.open = true
	s.search.pendingFocus = false
	s.loadSearchHistory()
	s.runSearch()
}

func (s *shell) searchView(c *ui.Context) {
	ui.Column(c).Fill().Children(func() {
		// Header: ‹ + capsule search box (prototype s-search).
		ui.Row(c).FillWidth().Padding(8, 16, 4, 6).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			if ui.Text(c, "‹").FontSize(22).TextColor(colText).Padding(6, 8).Shrink(0).Clicked() {
				s.closeSearch()
			}
			bg, border := floatingChrome(c)
			box := ui.Row(c).Grow(1).Basis(0).Height(44).AlignItems(ui.Center).Gap(8).
				Background(bg).Border(1, border).Radius(999).
				Padding(0, 14)
			box.Children(func() {
				iconBox(c, 20, colMuted, iconSearch)
				in := ui.TextInputBase(c, &s.search.query).Placeholder("搜片名，跨站一起搜").
					FontSize(15).Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch).
					TextColor(colText).Grow(1).Basis(0).MinWidth(0)
				if s.search.pendingFocus {
					in.Focus()
					s.search.pendingFocus = false
				}
				if in.Submitted() {
					s.runSearch()
				}
				if s.search.query != "" {
					if ui.Text(c, "✕").FontSize(15).TextColor(colMuted).Padding(4, 4).Shrink(0).Clicked() {
						s.search.query = ""
						s.cancelSearch()
						s.search.groups = nil
						s.search.searchErr = ""
					}
				}
			})
		})
		if s.search.searching {
			s.searchResults(c)
		} else {
			pageScroll(c).Children(func() {
				ui.Column(c).FillWidth().Padding(0, 0, 16, 0).Children(func() {
					s.searchIdle(c)
				})
			})
		}
	})
}

// searchIdle: history chips, hot-search chips, continue-watching.
func (s *shell) searchIdle(c *ui.Context) {
	if len(s.search.history) > 0 {
		ui.Text(c, "搜索历史").FontSize(16).Bold().TextColor(colText).
			TextShadow(0, 1, 4, colTextSh).Padding(16, 16, 4, 16)
		ui.Row(c).FillWidth().Wrap().Gap(8).Padding(8, 16).Children(func() {
			for i, h := range s.search.history {
				if chip(c.Key(i), h, false).Clicked() {
					s.search.query = h
					s.runSearch()
				}
			}
		})
	}
	if len(s.home.hot) > 0 {
		ui.Text(c, "热门搜索").FontSize(16).Bold().TextColor(colText).
			TextShadow(0, 1, 4, colTextSh).Padding(16, 16, 4, 16)
		ui.Row(c).FillWidth().Wrap().Gap(8).Padding(8, 16).Children(func() {
			n := min(len(s.home.hot), 8)
			for i := 0; i < n; i++ {
				title := s.home.hot[i].Title
				if chip(c.Key(i), title, false).Clicked() {
					s.search.query = title
					s.runSearch()
				}
			}
		})
	}
	if showContinueSection(s.home.cw) {
		sectionTitle(c, "继续观看")
		ui.ScrollHorizontal(c).FillWidth().Gap(12).Padding(10, 16, 6, 16).Children(func() {
			for i, card := range s.home.cw {
				s.cwCardView(c.Key(i), card)
			}
		})
	}
}

func (s *shell) searchResults(c *ui.Context) {
	q := &s.search
	q.prepareResults()
	mode := q.mode
	rows := q.resultRows[mode]
	if q.searchErr != "" {
		rows = nil
	}
	ui.List(c.Key(mode), nil, len(rows)+2).FillWidth().Grow(1).Basis(0).MinHeight(0).Rows(func(row ui.ListRow) {
		c, i := row.Context, row.Index
		switch {
		case i == 0:
			s.searchResultHeader(c, mode, len(rows))
		case i == len(rows)+1:
			ui.Box(c).Height(16)
		default:
			item := rows[i-1]
			if mode == searchModeSrc {
				s.searchGroupedRow(c, q.groups[item.group], item.item)
			} else {
				tg := q.resultTitles[item.group]
				if item.item < 0 {
					s.searchTitleRow(c, tg)
				} else {
					s.searchSourceRow(c, tg, item.item, tg.Sources[item.item])
				}
			}
		}
	})
}

func (s *shell) searchResultHeader(c *ui.Context, mode, rows int) {
	// Mode chips + status line (prototype searchMain header).
	timeouts := 0
	for _, g := range s.search.groups {
		if g.Timeout {
			timeouts++
		}
	}
	ui.Row(c).FillWidth().Wrap().Padding(4, 16, 0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		if chip(c, "按片聚合", s.search.mode == searchModeAgg).Clicked() {
			s.search.mode = searchModeAgg
		}
		if chip(c, "按源分组", s.search.mode == searchModeSrc).Clicked() {
			s.search.mode = searchModeSrc
		}
		ui.Text(c, searchStatusText(s.search.total, len(s.search.groups), timeouts, s.search.searchDone)).
			FontSize(11).TextColor(colMuted).TextAlign(ui.End).MaxLines(2).MaxWidthPercent(100).Grow(1).Shrink(0)
	})
	// Filter chips (prototype示意； real filtering not wired yet).
	ui.Row(c).FillWidth().Padding(10, 16, 0, 16).Gap(8).Children(func() {
		labels := []string{"全部", "只看我的库", "有弹幕"}
		for i, label := range labels {
			if chip(c.Key(i), label, s.search.filter == i).Clicked() {
				s.search.filter = i
				if i == 0 {
					s.search.filterNote = ""
				} else {
					s.search.filterNote = "这个筛选下一步接，先按全部显示"
				}
			}
		}
	})
	if s.search.filterNote != "" {
		ui.Text(c, s.search.filterNote).FontSize(12).TextColor(colMuted).Padding(8, 16, 0, 16)
	}
	if s.search.searchErr != "" {
		ui.Text(c, s.search.searchErr).FontSize(14).TextColor(colMuted).Padding(16, 16)
		return
	}
	if rows == 0 {
		if s.search.searchDone {
			ui.Text(c, "没搜到结果，换个词试试").FontSize(14).TextColor(colMuted).Padding(16, 16)
		}
		return
	}
	if mode == searchModeAgg {
		ui.Row(c).FillWidth().Padding(16, 16, 4, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("找到 %d 部", len(s.search.resultTitles))).FontSize(16).Bold().TextColor(colText).
				TextShadow(0, 1, 4, colTextSh).Shrink(0)
			ui.Text(c, "同名已合并 · 点源直接进，里面可换源").FontSize(12).TextColor(colMuted).
				TextAlign(ui.End).MaxLines(2).Grow(1).Basis(0).MinWidth(0)
		})
	}
}

func (s *shell) searchTitleRow(c *ui.Context, tg titleGroup) {
	titleRow := ui.Row(c).FillWidth().Padding(12, 16).Gap(12).AlignItems(ui.Center)
	titleRow.Children(func() {
		posterImage(c, tg.Pic, 200).Width(54).AspectRatio(3.0 / 4.2).Radius(8).Shrink(0)
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, tg.Title).FontSize(15).TextColor(colText).SingleLine().MaxLines(1)
			if len(tg.Sources) > 0 && tg.Sources[0].Remarks != "" {
				ui.Text(c, tg.Sources[0].Remarks).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
		ui.Text(c, fmt.Sprintf("%d 个源 ›", len(tg.Sources))).FontSize(12).TextColor(colMuted).Shrink(0)
	})
	if titleRow.Clicked() && len(tg.Sources) > 0 {
		// Title tap opens the fastest source (prototype).
		s.searchSourceRowOpen(tg, 0)
	}
}

// searchSourceRowOpen opens the detail on tg.Sources[idx] with the
// whole group switchable inside.
func (s *shell) searchSourceRowOpen(tg titleGroup, idx int) {
	sources := make([]detailSource, 0, len(tg.Sources))
	for _, ts := range tg.Sources {
		sources = append(sources, detailSource{
			configID: s.search.searchCfgID, entry: ts.Entry, videoID: ts.VideoID,
			label: ts.Label, latency: ts.Latency, fastest: ts.Fastest,
		})
	}
	s.openDetail(sources, idx, tg.Title)
}

// searchSourceRow: one source under a title, indented to the poster
// edge (prototype .srcrow padding-left 88).
func (s *shell) searchSourceRow(c *ui.Context, tg titleGroup, idx int, src titleSource) {
	row := ui.Row(c).FillWidth().Padding(9, 16, 9, 88).Gap(10).AlignItems(ui.Center)
	if idx == len(tg.Sources)-1 {
		row.BorderWidth(0, 0, 1, 0).BorderColor(colLine)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, src.Label).FontSize(13).TextColor(colText).SingleLine().MaxLines(1)
			if src.Remarks != "" {
				ui.Text(c, src.Remarks).FontSize(11).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
		ms := latencyText(src.Latency)
		if ms != "" {
			col := colMuted
			text := ms
			if src.Fastest {
				col = colOK
				text += " ·最快"
			}
			ui.Text(c, text).FontSize(12).TextColor(col).MinWidth(64).TextAlign(ui.End).Shrink(0)
		}
	})
	if row.Clicked() {
		s.searchSourceRowOpen(tg, idx)
	}
}

// searchGroupedRow draws one source heading or one result under it.
func (s *shell) searchGroupedRow(c *ui.Context, g searchGroup, item int) {
	if item < 0 {
		status := ""
		switch {
		case g.Failure != "":
			status = g.Failure
		default:
			status = fmt.Sprintf("%d 条", len(g.Videos))
			if ms := latencyText(g.Latency); ms != "" {
				status += " · " + ms
			}
		}
		ui.Row(c).FillWidth().Padding(14, 16, 4, 16).AlignItems(ui.Center).Children(func() {
			ui.Text(c, g.Site).FontSize(14).Bold().TextColor(colText).Grow(1).Basis(0).SingleLine().MaxLines(1)
			ui.Text(c, status).FontSize(12).TextColor(colMuted).MaxWidthPercent(50).Shrink(0).SingleLine().MaxLines(1)
		})
		return
	}
	v := g.Videos[item]
	row := ui.Row(c).Margin(0, 16).Padding(12, 0).Gap(12).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(colLineSoft)
	row.Children(func() {
		posterImage(c, v.Pic, 200).Width(54).AspectRatio(3.0 / 4.2).Radius(8).Shrink(0)
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, v.Title).FontSize(15).TextColor(colText).SingleLine().MaxLines(1)
			if v.Remarks != "" {
				ui.Text(c, v.Remarks).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
	})
	if row.Clicked() {
		s.openDetail([]detailSource{{
			configID: s.search.searchCfgID, entry: g.Entry, videoID: v.VideoID,
			label: g.Site, latency: g.Latency,
		}}, 0, v.Title)
	}
}
