// The library page （片库）: 我的追剧 horizontal strip + 豆瓣榜单
// with category tabs over a 4-column poster grid — wired to
// app.Service with async loads, same pattern as the home page.
// Poster taps show the not-yet notice: the detail page is a later
// task.
package main

import (
	"context"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

type libraryState struct {
	started bool

	favs        []favCard
	favsLoaded  bool
	favsLoading bool
	favsErr     string
	favsRead    uint64

	chartTab     int
	charts       [len(chartTabs)][]hotCard
	chartFeeds   [len(chartTabs)]douban.Feed
	chartLoaded  [len(chartTabs)]bool
	chartLoading [len(chartTabs)]bool
	chartErr     [len(chartTabs)]string

	scroll *ui.ScrollState
	notice string
}

// loadLibrary kicks the first loads: favorites + the selected chart.
func (s *shell) loadLibrary() {
	s.loadFavorites()
	s.loadChart(s.library.chartTab, false)
}

func (s *shell) loadFavorites() {
	s.library.favsRead++
	read := s.library.favsRead
	s.library.favsLoading = true
	s.library.favsErr = ""
	go logging.Guard("loadFavorites", func() {
		favorites, err := s.svc.Favorites()
		s.update(func() {
			if s.library.favsRead != read {
				return
			}
			s.library.favsLoading = false
			s.library.favsLoaded = true
			if err != nil {
				s.library.favsErr = "追剧列表没读出来，稍后再试"
				return
			}
			s.library.favs = favCards(favorites)
		})
	})
}

func (s *shell) loadChart(tab int, next bool) {
	if tab < 0 || tab >= len(chartTabs) || s.library.chartLoading[tab] {
		return
	}
	current := s.library.chartFeeds[tab]
	if next && !current.HasMore() {
		return
	}
	s.library.chartLoading[tab] = true
	s.library.chartErr[tab] = ""
	kind := chartTabs[tab].kind
	go logging.Guard("loadChart", func() {
		ctx := context.Background()
		var feed douban.Feed
		var err error
		if next {
			feed, err = s.svc.DoubanNextPage(ctx, current)
		} else {
			feed, err = s.svc.DoubanFeed(ctx, kind, false)
		}
		s.update(func() {
			s.library.chartLoading[tab] = false
			s.library.chartLoaded[tab] = true
			if next && err != nil {
				s.library.chartErr[tab] = "下一页没拉到，稍后再试"
				return
			}
			s.library.chartFeeds[tab] = feed
			s.library.charts[tab] = hotCards(feed.Subjects)
			if err != nil && len(feed.Subjects) == 0 {
				s.library.chartErr[tab] = chartErrorText(err)
			}
		})
	})
}

func (s *shell) libraryView() {
	if !s.library.started {
		s.library.started = true
		s.loadLibrary()
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		noticeBanner(s.library.notice, 8, 0)
		s.gearRow()
		pageScroll().TrackScroll(keepScroll(&s.library.scroll)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, tabPageBottomPadding, 0)).Children(func() {
				sectionTitle("我的追剧")
				s.favoritesSection()
				sectionTitle("豆瓣榜单")
				s.chartSection()
			})
		})
	})
}

func (s *shell) favoritesSection() {
	switch {
	case s.library.favsLoading && !s.library.favsLoaded:
		skelCWStrip()
	case s.library.favsErr != "":
		s.retryBlock(s.library.favsErr, 12, 16, s.loadFavorites)
	case len(s.library.favs) == 0:
		ui.Text("还没追剧，在详情页点「追剧」就会出现在这里").Style(style.FontSize(14), style.TextColor(colMuted), style.Padding(12, 16))
	default:
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Gap(10), style.Padding(4, 16, 4, 16)).Children(func() {
			for _, card := range s.library.favs {
				s.favCardView(card)
			}
		})
	}
}

// favCardView: portrait poster with an optional 有新集 badge, title
// and progress line below (prototype follow strip).
func (s *shell) favCardView(card favCard) {
	const w = 104
	col := ui.Column().Style(style.Width(w), style.NoShrink(true), style.Gap(4))
	col.Children(func() {
		if card.Badge == "" {
			posterImage(card.Pic, 300).Style(style.Width(w), style.AspectRatio(3.0/4.2), style.Radius(9))
		} else {
			ui.Box().Style(style.Width(w), style.AspectRatio(3.0/4.2)).Children(func() {
				posterImage(card.Pic, 300).Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(9))
				ui.Text(card.Badge).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(colAccentText), style.Background(colAccent), style.Radius(6), style.Padding(2, 6), style.Margin(6))
			})
		}
		ui.Text(card.Title).Style(style.FontSize(12), style.TextColor(colText), style.SingleLine(true), style.MaxLines(1))
		if card.Progress != "" {
			ui.Text(card.Progress).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
		}
	})
	col.OnClick(s.action(func() {
		s.openFavorite(card)
	}))
}

// openFavorite opens the detail page on the favorite's saved site;
// entry-less favorites fall back to a title search (the desktop's
// search fallback for follow checks).
func (s *shell) openFavorite(card favCard) {
	if card.VideoID == "" || card.EntryKey == "" {
		s.searchTitle(card.Title)
		return
	}
	go logging.Guard("openFavorite", func() {
		entry, err := s.svc.EntryByKey(card.ConfigID, card.EntryKey)
		s.update(func() {
			if err != nil {
				s.library.notice = "这个源已经不在了，先搜一下再看"
				return
			}
			s.openDetail([]detailSource{{
				configID: card.ConfigID, entry: entry, videoID: card.VideoID,
				label: entry.Label(),
			}}, 0, card.Title)
		})
	})
}

func (s *shell) chartSection() {
	ui.Row().Style(style.Width(style.Fill), style.Padding(10, 16, 0, 16), style.Gap(8)).Children(func() {
		for i, tab := range chartTabs {
			item := chip(tab.label, s.library.chartTab == i).
				Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Padding(5, 4), style.TextAlign(style.Center))
			item.OnClick(s.action(func() {
				if s.library.chartTab != i {
					s.library.chartTab = i
					if !s.library.chartLoaded[i] {
						s.loadChart(i, false)
					}
				}
			}))
		}
	})
	tab := s.library.chartTab
	switch {
	case s.library.chartLoading[tab] && len(s.library.charts[tab]) == 0:
		skelPosterGrid()
	case len(s.library.charts[tab]) == 0 && s.library.chartErr[tab] != "":
		s.retryBlock(s.library.chartErr[tab], 12, 16, func() { s.loadChart(tab, false) })
	case len(s.library.charts[tab]) == 0:
		ui.Text("暂时没有榜单内容").Style(style.FontSize(14), style.TextColor(colMuted), style.Padding(12, 16))
	default:
		posterGrid().Children(func() {
			for _, card := range s.library.charts[tab] {
				posterCell(card).OnClick(s.action(func() {
					s.openDiscoveryDetail(card)
				}))
			}
		})
		s.paginationFooter(
			s.library.chartLoading[tab],
			s.library.chartErr[tab],
			s.library.chartFeeds[tab].HasMore(),
			func() { s.loadChart(tab, true) },
		)
	}
}
