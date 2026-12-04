// The home page （主页）: brand + search on top, continue-watching
// strip, 实时热门 poster grid — wired to app.Service with async
// loads. Submitting a search swaps the sections for a simple
// per-site result list (the full search page lands later). Taps on
// cards/posters show an explicit not-yet notice: detail and player
// pages are later tasks.
package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/library"
)

type homeState struct {
	started bool

	cw       []cwCard
	cwLoaded bool

	hot        []hotCard
	hotLoading bool
	hotErr     string

	query        string
	searching    bool
	searchDone   bool
	groups       []searchGroup
	searchErr    string
	searchCancel context.CancelFunc

	notice string
}

// loadHome kicks the first data loads (continue watching + hot
// feed). Called once the window exists; safe to call again for
// retry (hot only).
func (s *shell) loadHome() {
	s.home.started = true
	s.loadContinueWatching()
	s.loadHot()
}

// loadContinueWatching (re)loads the resume strip. Also called after
// config changes in settings so the strip never shows stale rows.
func (s *shell) loadContinueWatching() {
	go func() {
		items, err := s.svc.ContinueWatching(0)
		s.update(func() {
			s.home.cwLoaded = true
			if err == nil {
				s.home.cw = cwCards(items)
			}
		})
	}()
}

func (s *shell) loadHot() {
	s.update(func() {
		s.home.hotLoading = true
		s.home.hotErr = ""
	})
	go func() {
		feed, err := s.svc.DoubanFeed(context.Background(), douban.Hot, false)
		s.update(func() {
			s.home.hotLoading = false
			s.home.hot = hotCards(feed.Subjects)
			if err != nil && len(feed.Subjects) == 0 {
				s.home.hotErr = hotErrorText(err)
			}
		})
	}()
}

func (s *shell) startSearch() {
	keyword := strings.TrimSpace(s.home.query)
	if keyword == "" {
		return
	}
	if s.home.searchCancel != nil {
		s.home.searchCancel()
	}
	s.home.searching = true
	s.home.searchDone = false
	s.home.groups = nil
	s.home.searchErr = ""
	s.home.notice = ""
	s.home.searchCancel = background(func(ctx context.Context) {
		err := s.svc.SearchAll(ctx, keyword, func(r library.SiteResult) {
			g := searchGroupOf(r)
			s.update(func() {
				s.home.groups = append(s.home.groups, g)
			})
		})
		s.update(func() {
			s.home.searchDone = true
			if err != nil && ctx.Err() == nil {
				s.home.searchErr = searchEmptyText(err)
			}
		})
	})
}

func (s *shell) stopSearch() {
	if s.home.searchCancel != nil {
		s.home.searchCancel()
		s.home.searchCancel = nil
	}
	s.home.searching = false
	s.home.groups = nil
	s.home.searchErr = ""
	s.home.query = ""
}

func (s *shell) homeView(c *ui.Context) {
	top, _, _, _ := c.SafeArea()
	ui.Column(c).Fill().Children(func() {
		s.homeHeader(c, top)
		if s.home.notice != "" {
			ui.Text(c, s.home.notice).FontSize(13).TextColor(colAccentLt).
				Background(colAccentSft).Radius(8).Padding(8, 12).Margin(8, 16, 0, 16)
		}
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 24, 0).Children(func() {
				if s.home.searching {
					s.searchResults(c)
				} else {
					s.homeSections(c)
				}
			})
		})
	})
}

// homeHeader: logo + 小幕 on the left, search box on the right,
// side by side (prototype home top bar).
func (s *shell) homeHeader(c *ui.Context, top float32) {
	ui.Row(c).FillWidth().Padding(top+10, 16, 10, 16).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
		if src := logoImage(); src != nil {
			ui.Image(c, src).Size(26, 26).Radius(6).Shrink(0)
		}
		ui.Text(c, "小幕").FontSize(17).Bold().TextColor(colText).Shrink(0)
		in := ui.TextInput(c, &s.home.query).Label("搜索").
			Placeholder("搜索影片、演员…").
			Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch).
			Background(colGlassSearch).Radius(10).Grow(1).Basis(0)
		if in.Submitted() {
			s.startSearch()
		}
		if s.home.searching {
			cancel := ui.Text(c, "取消").FontSize(15).TextColor(colAccentLt).Shrink(0).Padding(6, 4)
			if cancel.Clicked() {
				s.stopSearch()
			}
		}
	})
}

func (s *shell) homeSections(c *ui.Context) {
	if showContinueSection(s.home.cw) {
		sectionTitle(c, "继续观看")
		ui.ScrollHorizontal(c).FillWidth().Gap(10).Padding(4, 16, 4, 16).Children(func() {
			for i, card := range s.home.cw {
				s.cwCardView(c.Key(i), card)
			}
		})
	}
	sectionTitle(c, "实时热门")
	switch {
	case s.home.hotLoading && len(s.home.hot) == 0:
		ui.Text(c, "加载中…").FontSize(14).TextColor(colMuted).Padding(12, 16)
	case s.home.hotErr != "":
		ui.Column(c).Padding(12, 16).Gap(10).Children(func() {
			ui.Text(c, s.home.hotErr).FontSize(14).TextColor(colMuted)
			if ui.Button(c, "重试").Clicked() {
				s.loadHot()
			}
		})
	case len(s.home.hot) == 0:
		ui.Text(c, "暂时没有热门内容").FontSize(14).TextColor(colMuted).Padding(12, 16)
	default:
		ui.Grid(c).Columns(4).Gap(10).Padding(10, 16).FillWidth().Children(func() {
			for i, card := range s.home.hot {
				s.hotCardView(c.Key(i), card)
			}
		})
	}
}

func sectionTitle(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(16).Bold().TextColor(colText).Padding(16, 16, 4, 16)
}

// cwCardView: 148pt top-bottom card — 16:9 still, title, episode,
// progress bar below (prototype final continue-watching rules).
func (s *shell) cwCardView(c *ui.Context, card cwCard) {
	const w = 148
	col := ui.Column(c).Width(w).Shrink(0).Gap(4)
	col.Children(func() {
		thumb := ui.Box(c).Width(w).Height(83).Radius(9).Clip().Background(colPlaceholder)
		thumb.Children(func() {
			if card.Pic != "" {
				netimage.Image(c, card.Pic, netimage.Options{MaxSide: 450, Placeholder: colPlaceholder}).Fill()
			}
		})
		ui.Text(c, card.Title).FontSize(13).TextColor(colText).SingleLine().MaxLines(1)
		if card.Episode != "" {
			ui.Text(c, card.Episode).FontSize(11).TextColor(colMuted).SingleLine().MaxLines(1)
		}
		progressBar(c, card.Progress)
	})
	if col.Clicked() {
		s.home.notice = "播放还没接上，下一步接播放器"
	}
}

// progressBar is the thin accent-on-track bar under a card.
func progressBar(c *ui.Context, frac float64) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	ui.Row(c).FillWidth().Height(3).Radius(2).Background(ui.RGBA(255, 255, 255, 0.12)).Clip().Children(func() {
		if frac > 0 {
			ui.Box(c).Grow(float32(frac)).Basis(0).Height(3).Background(colAccent)
		}
		if frac < 1 {
			ui.Box(c).Grow(float32(1 - frac)).Basis(0).Height(3)
		}
	})
}

// hotCardView: borderless rounded poster, title + meta below on the
// background (prototype poster rules: no border/shadow/card backing,
// no genre label).
func (s *shell) hotCardView(c *ui.Context, card hotCard) {
	if posterCell(c, card).Clicked() {
		s.home.notice = "详情页还没做，下一步接详情"
	}
}

// posterCell is the shared borderless poster cell （主页实时热门 /
// 片库豆瓣榜单）: rounded poster only, title + meta below on the
// background. The caller handles the tap.
func posterCell(c *ui.Context, card hotCard) ui.Element {
	col := ui.Column(c).Gap(4)
	col.Children(func() {
		poster := ui.Box(c).FillWidth().AspectRatio(3.0 / 4.2).Radius(9).Clip().Background(colPlaceholder)
		poster.Children(func() {
			if card.Cover != "" {
				netimage.Image(c, card.Cover, netimage.Options{MaxSide: 300, Placeholder: colPlaceholder}).Fill()
			}
		})
		ui.Text(c, card.Title).FontSize(12).TextColor(colText).MaxLines(2)
		if card.Meta != "" {
			ui.Text(c, card.Meta).FontSize(11).TextColor(colMuted).SingleLine().MaxLines(1)
		}
	})
	return col
}

func (s *shell) searchResults(c *ui.Context) {
	if s.home.searchErr != "" {
		ui.Text(c, s.home.searchErr).FontSize(14).TextColor(colMuted).Padding(16, 16)
		return
	}
	if len(s.home.groups) == 0 {
		if s.home.searchDone {
			ui.Text(c, "没搜到结果，换个词试试").FontSize(14).TextColor(colMuted).Padding(16, 16)
		} else {
			ui.Text(c, "正在搜各源…").FontSize(14).TextColor(colMuted).Padding(16, 16)
		}
		return
	}
	for gi, g := range s.home.groups {
		g := g
		ui.Column(c.Key(gi)).FillWidth().Children(func() {
			head := g.Site
			if g.Failure != "" {
				head = fmt.Sprintf("%s · %s", g.Site, g.Failure)
			} else {
				head = fmt.Sprintf("%s · %d 条", g.Site, len(g.Videos))
			}
			ui.Text(c, head).FontSize(14).Bold().TextColor(colText).Padding(14, 16, 4, 16).SingleLine().MaxLines(1)
			for vi, v := range g.Videos {
				s.searchRow(c.Key(vi), v)
			}
		})
	}
	if !s.home.searchDone {
		ui.Text(c, "还在搜其他源…").FontSize(13).TextColor(colFaint).Padding(12, 16)
	}
}

func (s *shell) searchRow(c *ui.Context, v searchVideo) {
	row := ui.Row(c).FillWidth().Padding(6, 16).Gap(10).AlignItems(ui.Center)
	row.Children(func() {
		poster := ui.Box(c).Width(54).Height(72).Radius(8).Clip().Background(colPlaceholder).Shrink(0)
		poster.Children(func() {
			if v.Pic != "" {
				netimage.Image(c, v.Pic, netimage.Options{MaxSide: 200, Placeholder: colPlaceholder}).Fill()
			}
		})
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			ui.Text(c, v.Title).FontSize(15).TextColor(colText).SingleLine().MaxLines(1)
			if v.Remarks != "" {
				ui.Text(c, v.Remarks).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
	})
	if row.Clicked() {
		s.home.notice = "详情页还没做，下一步接详情"
	}
}
