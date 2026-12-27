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
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

const (
	searchModeAgg = iota
	searchModeSrc
)

type searchState struct {
	open         bool
	query        string
	pendingFocus bool

	mode      int
	submitted string

	searching    bool
	searchDone   bool
	groups       []searchGroup
	searchErr    string
	searchCancel context.CancelFunc
	searchCfgID  int64
	total        int // enabled sites in the current config (status line)

	resultGroupCount int
	resultGroups     []searchGroup
	resultTitles     []titleGroup
	resultRows       [2][]searchResultRow
	scroll           [2]*ui.ScrollState
	health           map[string]store.SourceHealth
	memory           map[string]store.SourceMemory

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
	now := time.Now()
	q.resultGroupCount = len(q.groups)
	q.resultGroups = searchGroupsWithHealth(q.groups, q.health, now)
	q.resultTitles = titleGroupsWithHealth(q.groups, q.health, q.memory, now)
	q.resultRows = [2][]searchResultRow{}
	for i, title := range q.resultTitles {
		q.resultRows[searchModeAgg] = append(q.resultRows[searchModeAgg], searchResultRow{i, -1})
		for j := range title.Sources {
			q.resultRows[searchModeAgg] = append(q.resultRows[searchModeAgg], searchResultRow{i, j})
		}
	}
	for i, group := range q.resultGroups {
		q.resultRows[searchModeSrc] = append(q.resultRows[searchModeSrc], searchResultRow{i, -1})
		for j := range group.Videos {
			q.resultRows[searchModeSrc] = append(q.resultRows[searchModeSrc], searchResultRow{i, j})
		}
	}
}

// openSearch enters the search page (home search box tap).
func (s *shell) openSearch() {
	s.home.resumeRequest++
	s.search.open = true
	s.search.pendingFocus = true
	s.loadSearchHistory()
}

// closeSearch returns to the home tab, cancelling any live search.
func (s *shell) closeSearch() {
	s.home.resumeRequest++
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

// resetSearchResults drops any in-flight or retained search results after
// the active config or its sites change.
func (s *shell) resetSearchResults() {
	s.cancelSearch()
	s.search.searchDone = false
	s.search.submitted = ""
	s.search.groups = nil
	s.search.resultGroupCount = -1
	s.search.resultGroups = nil
	s.search.resultTitles = nil
	s.search.resultRows = [2][]searchResultRow{}
	s.search.scroll = [2]*ui.ScrollState{}
	s.search.health = nil
	s.search.memory = nil
	s.search.total, s.search.searchCfgID = 0, 0
	s.search.searchErr = ""
}

func (s *shell) loadSearchHistory() {
	go logging.Guard("loadSearchHistory", func() {
		history, err := s.svc.SearchHistory(20)
		s.update(func() {
			s.search.historyLoaded = true
			if err == nil {
				s.search.history = history
			}
		})
	})
}

// runSearch starts a cross-source search for the current query.
func (s *shell) runSearch() {
	keyword := strings.TrimSpace(s.search.query)
	if keyword == "" {
		return
	}
	s.home.resumeRequest++
	if s.search.searchCancel != nil {
		s.search.searchCancel()
	}
	s.search.searching = true
	s.search.searchDone = false
	s.search.groups = nil
	s.search.resultGroupCount = -1
	s.search.resultGroups = nil
	s.search.resultTitles = nil
	s.search.resultRows = [2][]searchResultRow{}
	s.search.scroll = [2]*ui.ScrollState{}
	s.search.health = nil
	s.search.memory = nil
	s.search.total, s.search.searchCfgID = 0, 0
	s.search.searchErr = ""
	s.search.submitted = keyword
	s.search.searchCancel = background(func(ctx context.Context) {
		health := s.svc.SourceHealthMap()
		memory := s.svc.SourceMemoryMap()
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
				s.search.health = health
				s.search.memory = memory
				s.search.resultGroupCount = -1
			})
		} else {
			s.update(func() {
				if ctx.Err() != nil {
					return
				}
				s.search.health = health
				s.search.memory = memory
				s.search.resultGroupCount = -1
			})
		}
		err := s.svc.SearchAll(ctx, keyword, func(r library.SiteResult) {
			g := searchGroupOf(r)
			s.update(func() {
				if ctx.Err() == nil {
					s.search.groups = append(s.search.groups, g)
					s.search.total = r.Total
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

// searchTitle opens the search page and finds available sources for a title.
func (s *shell) searchTitle(title string) {
	s.tab = tabHome
	s.search.query = title
	s.search.open = true
	s.search.pendingFocus = false
	s.loadSearchHistory()
	s.runSearch()
}

func (s *shell) searchView() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// Header: ‹ + capsule search box (prototype s-search).
		ui.Row().Style(style.Width(style.Fill), style.Padding(8, 16, 4, 6), style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Text("‹").Style(style.FontSize(22), style.TextColor(colText), style.Padding(6, 8), style.NoShrink(true)).OnClick(s.action(func() {
				s.closeSearch()
			}))
			bg, border := floatingChrome()
			box := ui.Row().Style(style.Grow(1), style.Basis(0), style.Height(44), style.Align(style.Center), style.Gap(8), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Radius(999), style.Padding(0, 14))
			box.Children(func() {
				iconBox(20, colMuted, iconSearch)
				query := ui.NewSignal(s.search.query)
				in := ui.TextInputBase(query).OnChange(func() { s.search.query = query.Peek() }).Placeholder("搜片名，跨站一起搜").
					Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch)
				in.Style(style.FontSize(15), style.TextColor(colText), style.Grow(1), style.Basis(0), style.MinWidth(0))
				if s.search.pendingFocus {
					in.AutoFocus()
					s.search.pendingFocus = false
				}
				in.OnSubmit(s.action(func() {
					s.runSearch()
				}))
				ui.Show(func() bool { return query.Get() != "" }, func() {
					ui.Text("✕").Style(style.FontSize(15), style.TextColor(colMuted), style.Padding(4, 4), style.NoShrink(true)).OnClick(s.action(func() {
						s.search.query = ""
						s.cancelSearch()
						s.search.groups = nil
						s.search.searchErr = ""
					}))
				})
			})
		})
		if s.search.searching {
			s.searchResults()
		} else {
			pageScroll().Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 16, 0)).Children(func() {
					s.searchIdle()
				})
			})
		}
	})
}

func (s *shell) searchChipGroup(title string, items []string) {
	if len(items) == 0 {
		return
	}
	ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(colText), ui.TextShadow(0, 1, 4, colTextSh), style.Padding(16, 16, 4, 16))
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Padding(8, 16)).Children(func() {
		for _, term := range items {
			chip(term, false).OnClick(s.action(func() {
				s.search.query = term
				s.runSearch()
			}))
		}
	})
}

// searchIdle: history chips, hot-search chips, continue-watching.
func (s *shell) searchIdle() {
	s.showResumeNotice()
	s.searchChipGroup("搜索历史", s.search.history)
	hot := make([]string, 0, min(len(s.home.hot), 8))
	for i := range min(len(s.home.hot), 8) {
		hot = append(hot, s.home.hot[i].Title)
	}
	s.searchChipGroup("热门搜索", hot)
	if showContinueSection(s.home.cw) {
		sectionTitle("继续观看")
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Gap(12), style.Padding(10, 16, 6, 16)).Children(func() {
			for _, card := range s.home.cw {
				s.cwCardView(card)
			}
		})
	}
}

func (s *shell) searchResults() {
	q := &s.search
	q.prepareResults()
	mode := q.mode
	rows := q.resultRows[mode]
	groups, titles := q.resultGroups, q.resultTitles
	indexedList(len(rows)+2, func(i int) {
		switch {
		case i == 0:
			s.searchResultHeader(mode)
		case i == len(rows)+1:
			ui.Box().Style(style.Height(16))
		default:
			item := rows[i-1]
			if mode == searchModeSrc {
				s.searchGroupedRow(groups[item.group], item.item)
			} else {
				tg := titles[item.group]
				if item.item < 0 {
					s.searchTitleRow(tg)
				} else {
					s.searchSourceRow(tg, item.item, tg.Sources[item.item])
				}
			}
		}
	}).TrackScroll(keepScroll(&q.scroll[mode]))
}

func (s *shell) searchResultHeader(mode int) {
	// Mode chips + status line (prototype searchMain header).
	timeouts, failures, untrusted := 0, 0, 0
	for _, g := range s.search.groups {
		if g.Failure != "" {
			failures++
		}
		if g.Timeout {
			timeouts++
		}
		if g.Untrusted {
			untrusted++
		}
	}
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Padding(4, 16, 0, 16), style.Gap(8), style.Align(style.Center)).Children(func() {
		chip("按片聚合", s.search.mode == searchModeAgg).OnClick(s.action(func() {
			s.search.mode = searchModeAgg
		}))
		chip("按源分组", s.search.mode == searchModeSrc).OnClick(s.action(func() {
			s.search.mode = searchModeSrc
		}))
		ui.Text(searchStatusText(s.search.total, len(s.search.groups), timeouts, s.search.searchDone)).
			Style(style.FontSize(11), style.TextColor(colMuted), style.TextAlign(style.End), style.MaxLines(2), style.MaxWidth(style.Percent(100)), style.Grow(1), style.NoShrink(true))
	})
	count := len(s.search.resultTitles)
	if s.search.searchDone {
		message := s.search.searchErr
		if message == "" {
			switch {
			case failures > 0 && failures == len(s.search.groups):
				message = "所有片源搜索失败"
			case failures > 0 && count == 0:
				message = "已响应的片源没搜到结果，其余片源搜索失败"
			case failures > 0:
				message = "部分片源搜索失败"
			case count == 0 && len(s.search.groups) == 0:
				message = "当前配置没有可搜索的片源"
			case count == 0:
				message = "没搜到结果，换个词试试"
			}
		}
		if message != "" {
			ui.Column().Style(style.Width(style.Fill), style.Padding(10, 16), style.Gap(6), style.Align(style.Start)).Children(func() {
				ui.Text(message).Style(style.FontSize(13), style.TextColor(colMuted))
				if untrusted > 0 {
					ui.Text("有 JAR 源尚未授权，请到「设置 → 影视源」确认信任").Style(style.FontSize(12), style.TextColor(colAccentLt))
				}
				if failures > 0 {
					ui.Button("重试搜索").OnClick(s.action(func() {
						s.search.query = s.search.submitted
						s.runSearch()
					}))
				}
			})
		}
	}
	if mode == searchModeAgg && count > 0 {
		ui.Row().Style(style.Width(style.Fill), style.Padding(16, 16, 4, 16), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Textf("找到 %d 部", count).Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(colText), ui.TextShadow(0, 1, 4, colTextSh), style.NoShrink(true))
			ui.Text("同名已合并 · 点源直接进，里面可换源").Style(style.FontSize(12), style.TextColor(colMuted), style.TextAlign(style.End), style.MaxLines(2), style.Grow(1), style.Basis(0), style.MinWidth(0))
		})
	}
}

func searchPosterInfo(pic, title, remarks string) {
	posterImage(pic, 200).Style(style.Width(54), style.AspectRatio(3.0/4.2), style.Radius(8), style.NoShrink(true))
	ui.Column().Style(style.Grow(1), style.Basis(0), style.Gap(2)).Children(func() {
		ui.Text(title).Style(style.FontSize(15), style.TextColor(colText), style.SingleLine(true), style.MaxLines(1))
		if remarks != "" {
			ui.Text(remarks).Style(style.FontSize(12), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
		}
	})
}

func (s *shell) searchTitleRow(tg titleGroup) {
	titleRow := ui.Row().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(12), style.Align(style.Center))
	titleRow.Children(func() {
		remarks := ""
		if len(tg.Sources) > 0 {
			remarks = tg.Sources[0].Remarks
		}
		searchPosterInfo(tg.Pic, tg.Title, remarks)
		ui.Textf("%d 个源 ›", len(tg.Sources)).Style(style.FontSize(12), style.TextColor(colMuted), style.NoShrink(true))
	})
	titleRow.OnClick(s.action(func() {
		if len(tg.Sources) > 0 {
			// Title tap opens the fastest source (prototype).
			s.searchSourceRowOpen(tg, 0)
		}
	}))
}

// searchSourceRowOpen opens the detail on tg.Sources[idx] with the
// whole group switchable inside.
func (s *shell) searchSourceRowOpen(tg titleGroup, idx int) {
	sources := make([]detailSource, 0, len(tg.Sources))
	for _, ts := range tg.Sources {
		sources = append(sources, detailSource{
			configID: s.search.searchCfgID, entry: ts.Entry, videoID: ts.VideoID,
			label: ts.Label, latency: ts.Latency, fastest: ts.Fastest,
			degraded: ts.Degraded, consecutiveFailures: ts.ConsecutiveFailures,
			preferred: ts.Preferred, preferredLine: ts.PreferredLine,
		})
	}
	s.openDetail(sources, idx, tg.Title)
}

// searchSourceRow: one source under a title, indented to the poster
// edge (prototype .srcrow padding-left 88).
func (s *shell) searchSourceRow(tg titleGroup, idx int, src titleSource) {
	row := ui.Row().Style(style.Width(style.Fill), style.Padding(9, 16, 9, 88), style.Gap(10), style.Align(style.Center))
	if idx == len(tg.Sources)-1 {
		row.Style(style.BorderWidth(0, 0, 1, 0), style.BorderColor(colLine))
	}
	row.Children(func() {
		labelColor := colText
		if src.Degraded {
			labelColor = colMuted
		}
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(src.Label).Style(style.FontSize(13), style.TextColor(labelColor), style.SingleLine(true), style.MaxLines(1), style.Shrink(1), style.MinWidth(0))
				if src.Degraded {
					ui.Text("连续失败").Style(
						style.FontSize(10), style.TextColor(colAccentLt),
						style.Background(colAccentSft), style.Radius(6),
						style.Padding(1, 5), style.NoShrink(true),
					)
				} else if src.Preferred {
					ui.Text("上次可用").Style(
						style.FontSize(10), style.TextColor(colOK),
						style.Background(style.RGBA(62, 207, 142, 0.14)), style.Radius(6),
						style.Padding(1, 5), style.NoShrink(true),
					)
				}
			})
			if src.Remarks != "" {
				ui.Text(src.Remarks).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
			}
		})
		ms := latencyText(src.Latency)
		if ms != "" {
			col := colMuted
			text := ms
			if src.Fastest && !src.Degraded {
				col = colOK
				text += " ·最快"
			}
			ui.Text(text).Style(style.FontSize(12), style.TextColor(col), style.MinWidth(64), style.TextAlign(style.End), style.NoShrink(true))
		}
	})
	row.OnClick(s.action(func() {
		s.searchSourceRowOpen(tg, idx)
	}))
}

// searchGroupedRow draws one source heading or one result under it.
func (s *shell) searchGroupedRow(g searchGroup, item int) {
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
		nameColor := colText
		if g.Degraded {
			nameColor = colMuted
		}
		ui.Row().Style(style.Width(style.Fill), style.Padding(14, 16, 4, 16), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(g.Site).Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(nameColor), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.MaxLines(1))
			if g.Degraded {
				ui.Text("连续失败").Style(
					style.FontSize(10), style.TextColor(colAccentLt),
					style.Background(colAccentSft), style.Radius(6),
					style.Padding(1, 5), style.NoShrink(true),
				)
			}
			ui.Box().Style(style.Grow(1), style.Basis(0))
			ui.Text(status).Style(style.FontSize(12), style.TextColor(colMuted), style.MaxWidth(style.Percent(50)), style.NoShrink(true), style.SingleLine(true), style.MaxLines(1))
		})
		return
	}
	v := g.Videos[item]
	row := ui.Row().Style(style.Margin(0, 16), style.Padding(12, 0), style.Gap(12), style.Align(style.Center), style.BorderColor(colLineSoft), style.BorderWidth(0, 0, 1, 0))
	row.Children(func() { searchPosterInfo(v.Pic, v.Title, v.Remarks) })
	row.OnClick(s.action(func() {
		s.openDetail([]detailSource{{
			configID: s.search.searchCfgID, entry: g.Entry, videoID: v.VideoID,
			label: g.Site, latency: g.Latency,
			degraded: g.Degraded, consecutiveFailures: g.ConsecutiveFailures,
		}}, 0, v.Title)
	}))
}
