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
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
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
	searchCfgID  int64 // current config at search time (detail wiring)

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
		if cfg, err := s.svc.CurrentConfig(); err == nil {
			s.update(func() { s.home.searchCfgID = cfg.ID })
		}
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
		s.resumeCard(card)
	}
}

// resumeCard reopens a continue-watching title straight into the
// player at its saved episode and position (prototype: tap
// resumes directly). The entry is resolved from the stored key;
// a gone site/config degrades to a notice.
func (s *shell) resumeCard(card cwCard) {
	if card.VideoID == "" || card.EntryKey == "" {
		s.home.notice = "这条记录缺少站点信息，先搜一下再看"
		return
	}
	s.home.notice = ""
	go func() {
		entry, err := s.svc.EntryByKey(card.ConfigID, card.EntryKey)
		if err != nil {
			s.update(func() { s.home.notice = "这个源已经不在了，去设置里看看配置" })
			return
		}
		detail, err := s.svc.Detail(context.Background(), card.ConfigID, entry, card.VideoID)
		s.update(func() {
			if err != nil {
				s.home.notice = detailErrorText(err)
				return
			}
			lineIdx, epIdx := resumeSelection(detail, storeHistoryOf(card), true)
			p := &playerState{
				title: detail.Name, pic: detail.Pic, detail: detail,
				sources: []detailSource{{
					configID: card.ConfigID, entry: entry, videoID: card.VideoID,
					label: entry.Label(),
				}},
				lineIdx: lineIdx, epIdx: epIdx, fromTab: tabHome,
				startPos: card.Position, rate: 1,
				controlsUntil: time.Now().Add(4 * time.Second),
			}
			if p.title == "" {
				p.title = card.Title
			}
			s.player = p
			s.loadDanmakuPrefs(p)
			s.openCurrentEpisode(p)
		})
	}()
}

func storeHistoryOf(card cwCard) store.History {
	return store.History{Line: card.Line, Episode: card.EpisodeName, Position: card.Position}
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
// no genre label). Douban items carry no site of their own, so a tap
// searches the title across the user's sources (the desktop's
// discovery flow); the detail opens from a source row there.
func (s *shell) hotCardView(c *ui.Context, card hotCard) {
	if posterCell(c, card).Clicked() {
		s.searchTitle(card.Title)
	}
}

// searchTitle runs a home search for one title (poster taps on the
// discovery lists, entry-less favorites).
func (s *shell) searchTitle(title string) {
	s.tab = tabHome
	s.home.query = title
	s.startSearch()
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

// searchResults renders the prototype's grouped search: one title
// with N source rows under it (latency ms + 最快 mark, fastest
// first); tapping a source row opens the detail on that source
// with the whole group switchable inside. Failed sites keep one
// failure line each, below the groups.
func (s *shell) searchResults(c *ui.Context) {
	if s.home.searchErr != "" {
		ui.Text(c, s.home.searchErr).FontSize(14).TextColor(colMuted).Padding(16, 16)
		return
	}
	titles := titleGroupsOf(s.home.groups)
	if len(titles) == 0 {
		if s.home.searchDone {
			ui.Text(c, "没搜到结果，换个词试试").FontSize(14).TextColor(colMuted).Padding(16, 16)
		} else {
			ui.Text(c, "正在搜各源…").FontSize(14).TextColor(colMuted).Padding(16, 16)
		}
	} else {
		for ti, tg := range titles {
			tg := tg
			ui.Column(c.Key(ti)).FillWidth().Children(func() {
				ui.Row(c).FillWidth().Padding(14, 16, 4, 16).Gap(10).AlignItems(ui.Center).Children(func() {
					poster := ui.Box(c).Width(40).Height(54).Radius(7).Clip().Background(colPlaceholder).Shrink(0)
					poster.Children(func() {
						if tg.Pic != "" {
							netimage.Image(c, tg.Pic, netimage.Options{MaxSide: 200, Placeholder: colPlaceholder}).Fill()
						}
					})
					ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
						ui.Text(c, tg.Title).FontSize(15).Bold().TextColor(colText).SingleLine().MaxLines(1)
						ui.Text(c, fmt.Sprintf("%d 个源", len(tg.Sources))).FontSize(12).TextColor(colMuted)
					})
				})
				for si, src := range tg.Sources {
					s.searchSourceRow(c.Key(si), tg, si, src)
				}
			})
		}
	}
	for gi, g := range s.home.groups {
		if g.Failure != "" {
			ui.Text(c.Key(1000+gi), fmt.Sprintf("%s · %s", g.Site, g.Failure)).
				FontSize(13).TextColor(colFaint).Padding(6, 16).SingleLine().MaxLines(1)
		}
	}
	if !s.home.searchDone {
		ui.Text(c, "还在搜其他源…").FontSize(13).TextColor(colFaint).Padding(12, 16)
	}
}

func (s *shell) searchSourceRow(c *ui.Context, tg titleGroup, idx int, src titleSource) {
	row := ui.Row(c).FillWidth().Padding(7, 16).Gap(8).AlignItems(ui.Center)
	row.Children(func() {
		ui.Box(c).Width(50).Shrink(0)
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, src.Label).FontSize(14).TextColor(colText).SingleLine().MaxLines(1)
			if src.Remarks != "" {
				ui.Text(c, src.Remarks).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
		if src.Fastest {
			ui.Text(c, "最快").FontSize(11).Bold().TextColor(colGold).Shrink(0)
		}
		if ms := latencyText(src.Latency); ms != "" {
			ui.Text(c, ms).FontSize(12).TextColor(colFaint).Shrink(0)
		}
		ui.Text(c, "›").FontSize(15).TextColor(colFaint).Shrink(0)
	})
	if row.Clicked() {
		sources := make([]detailSource, 0, len(tg.Sources))
		for _, ts := range tg.Sources {
			sources = append(sources, detailSource{
				configID: s.home.searchCfgID, entry: ts.Entry, videoID: ts.VideoID,
				label: ts.Label, latency: ts.Latency, fastest: ts.Fastest,
			})
		}
		s.openDetail(sources, idx, tg.Title)
	}
}
