// The library page （片库）: 我的追剧 horizontal strip + 豆瓣榜单
// with category tabs over a 4-column poster grid — wired to
// app.Service with async loads, same pattern as the home page.
// Poster taps show the not-yet notice: the detail page is a later
// task.
package main

import (
	"context"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/douban"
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

	scroll      ui.ScrollState
	lastScrollY float32
	notice      string
}

func (l *libraryState) scrolledNearEnd() bool {
	y, end := l.scroll.Y, l.scroll.MaxY
	// Look for forward scrolling so a redraw at the old bottom cannot load an extra page.
	movedForward := y > l.lastScrollY
	l.lastScrollY = y
	return movedForward && end > 0 && y >= end-48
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
	go func() {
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
	}()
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
	go func() {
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
	}()
}

func (s *shell) libraryView(c *ui.Context) {
	if !s.library.started {
		s.library.started = true
		s.loadLibrary()
	}
	ui.Column(c).Fill().Children(func() {
		if s.library.notice != "" {
			ui.Text(c, s.library.notice).FontSize(13).TextColor(colAccentLt).
				Background(colAccentSft).Radius(8).Padding(8, 12).Margin(8, 16, 0, 16)
		}
		pageScroll(c).TrackScroll(&s.library.scroll).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, tabPageBottomPadding, 0).Children(func() {
				sectionTitle(c, "我的追剧")
				s.favoritesSection(c)
				sectionTitle(c, "豆瓣榜单")
				s.chartSection(c)
			})
		})
	})
	tab := s.library.chartTab
	if s.library.scrolledNearEnd() && s.library.chartErr[tab] == "" {
		s.loadChart(tab, true)
	}
}

func (s *shell) favoritesSection(c *ui.Context) {
	switch {
	case s.library.favsLoading && !s.library.favsLoaded:
		skelCWStrip(c)
	case s.library.favsErr != "":
		ui.Column(c).Padding(12, 16).Gap(10).Children(func() {
			ui.Text(c, s.library.favsErr).FontSize(14).TextColor(colMuted)
			if ui.Button(c, "重试").Clicked() {
				s.loadFavorites()
			}
		})
	case len(s.library.favs) == 0:
		ui.Text(c, "还没追剧，在详情页点「追剧」就会出现在这里").FontSize(14).TextColor(colMuted).Padding(12, 16)
	default:
		ui.ScrollHorizontal(c).FillWidth().Gap(10).Padding(4, 16, 4, 16).Children(func() {
			for i, card := range s.library.favs {
				s.favCardView(c.Key(i), card)
			}
		})
	}
}

// favCardView: portrait poster with an optional 有新集 badge, title
// and progress line below (prototype follow strip).
func (s *shell) favCardView(c *ui.Context, card favCard) {
	const w = 104
	col := ui.Column(c).Width(w).Shrink(0).Gap(4)
	col.Children(func() {
		if card.Badge == "" {
			posterImage(c, card.Pic, 300).Width(w).AspectRatio(3.0 / 4.2).Radius(9)
		} else {
			ui.Box(c).Width(w).AspectRatio(3.0 / 4.2).Children(func() {
				posterImage(c, card.Pic, 300).Fill().Radius(9)
				ui.Text(c, card.Badge).FontSize(10).Bold().TextColor(colText).
					Background(colAccent).Radius(6).Padding(2, 6).Margin(6)
			})
		}
		ui.Text(c, card.Title).FontSize(12).TextColor(colText).SingleLine().MaxLines(1)
		if card.Progress != "" {
			ui.Text(c, card.Progress).FontSize(11).TextColor(colMuted).SingleLine().MaxLines(1)
		}
	})
	if col.Clicked() {
		s.openFavorite(card)
	}
}

// openFavorite opens the detail page on the favorite's saved site;
// entry-less favorites fall back to a title search (the desktop's
// search fallback for follow checks).
func (s *shell) openFavorite(card favCard) {
	if card.VideoID == "" || card.EntryKey == "" {
		s.searchTitle(card.Title)
		return
	}
	go func() {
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
	}()
}

func (s *shell) chartSection(c *ui.Context) {
	ui.Row(c).FillWidth().Padding(10, 16, 0, 16).Gap(8).Children(func() {
		for i, tab := range chartTabs {
			item := chip(c.Key(i), tab.label, s.library.chartTab == i).
				Grow(1).Basis(0).MinWidth(0).Padding(5, 4).TextAlign(ui.Center)
			if item.Clicked() && s.library.chartTab != i {
				s.library.chartTab = i
				if !s.library.chartLoaded[i] {
					s.loadChart(i, false)
				}
			}
		}
	})
	tab := s.library.chartTab
	switch {
	case s.library.chartLoading[tab] && len(s.library.charts[tab]) == 0:
		skelPosterGrid(c)
	case len(s.library.charts[tab]) == 0 && s.library.chartErr[tab] != "":
		ui.Column(c).Padding(12, 16).Gap(10).Children(func() {
			ui.Text(c, s.library.chartErr[tab]).FontSize(14).TextColor(colMuted)
			if ui.Button(c, "重试").Clicked() {
				s.loadChart(tab, false)
			}
		})
	case len(s.library.charts[tab]) == 0:
		ui.Text(c, "暂时没有榜单内容").FontSize(14).TextColor(colMuted).Padding(12, 16)
	default:
		posterGrid(c).Children(func() {
			for i, card := range s.library.charts[tab] {
				if posterCell(c.Key(i), card).Clicked() {
					s.openDiscoveryDetail(card)
				}
			}
		})
		if s.library.chartFeeds[tab].HasMore() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(12, 16).Gap(6).Children(func() {
				switch {
				case s.library.chartLoading[tab]:
					ui.Text(c, "正在加载下一页…").FontSize(13).TextColor(colMuted)
				case s.library.chartErr[tab] != "":
					ui.Text(c, s.library.chartErr[tab]).FontSize(13).TextColor(colMuted)
					if ui.Button(c, "重试").Clicked() {
						s.loadChart(tab, true)
					}
				default:
					if ui.Button(c, "加载更多").Clicked() {
						s.loadChart(tab, true)
					}
				}
			})
		}
	}
}
