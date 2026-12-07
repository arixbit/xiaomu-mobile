// The live page shows a flat channel list, with filters and favorite shortcuts.
package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

type liveState struct {
	started bool
	loading bool
	groups  []liveGroupVM
	failed  []string // human failure lines, one per failed source
	err     string   // whole-load failure
	notice  string
	query   string
	filter  string
	list    ui.ListState

	importOpen  bool
	importURL   string
	importing   bool
	importError string
}

const liveFavoritesFilter = "favorites"

var liveSearchReplacer = strings.NewReplacer(" ", "", "-", "")

func liveSearchKey(text string) string {
	return liveSearchReplacer.Replace(strings.ToLower(strings.TrimSpace(text)))
}

func (l *liveState) channelRows() (rows, favorites []liveChannelRow) {
	query := liveSearchKey(l.query)
	for _, group := range l.groups {
		for _, ch := range group.Channels {
			if ch.Favorite {
				favorites = append(favorites, ch)
			}
			if l.filter != "" && l.filter != "group:"+group.Name && (l.filter != liveFavoritesFilter || !ch.Favorite) {
				continue
			}
			if query == "" || strings.Contains(liveSearchKey(ch.Name), query) {
				rows = append(rows, ch)
			}
		}
	}
	return rows, favorites
}

func (s *shell) loadLive() {
	s.live.loading = true
	s.live.err = ""
	go func() {
		result, err := s.svc.LiveChannels(context.Background())
		s.update(func() {
			s.live.loading = false
			if err != nil {
				s.live.err = "频道列表没拉到，检查网络后重试"
				s.live.groups = nil
				return
			}
			s.live.groups = liveGroupsOf(result)
			if strings.HasPrefix(s.live.filter, "group:") {
				name := strings.TrimPrefix(s.live.filter, "group:")
				s.live.filter = ""
				for _, group := range s.live.groups {
					if group.Name == name {
						s.live.filter = "group:" + name
						break
					}
				}
			}
			s.live.failed = s.live.failed[:0]
			for _, f := range result.Failed {
				s.live.failed = append(s.live.failed, liveFailureText(f.SourceName))
			}
		})
	}()
}

func (s *shell) liveView(c *ui.Context) {
	if !s.live.started {
		s.live.started = true
		s.loadLive()
	}
	ui.Box(c).Fill().Children(func() {
		ui.Column(c).Fill().Children(func() {
			ui.Row(c).FillWidth().Padding(10, 16, 6, 16).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "直播频道").FontSize(18).Bold().TextColor(colText)
				ui.Box(c).Grow(1).Basis(0)
				if chip(c, "导入频道表", false).Clicked() {
					s.live.importError = ""
					s.live.importOpen = true
				}
			})
			if s.live.notice != "" {
				ui.Text(c, s.live.notice).FontSize(13).TextColor(colAccentLt).
					Background(colAccentSft).Radius(8).Padding(8, 12).Margin(0, 16, 8, 16)
			}
			before := s.live.query
			ui.Row(c.Key("live-search")).AlignItems(ui.Center).Gap(7).
				Background(colFlat).Border(1, colLineSoft).Radius(999).Padding(6, 12).Margin(6, 16, 6, 16).Shrink(0).
				Children(func() {
					iconBox(c, 16, colMuted, iconSearch)
					ui.TextInput(c, &s.live.query).Label("搜索频道").Placeholder("搜台名，比如 CCTV-1").
						FontSize(14).BorderWidth(0).Grow(1).Basis(0).MinWidth(0).Keyboard(ui.KeyboardSearch)
				})
			if s.live.query != before {
				s.live.list.ScrollTo(0, ui.Start)
			}
			filter := s.live.filter
			channels, favorites := s.live.channelRows()
			s.liveFilters(c, len(favorites))
			if s.live.filter != filter {
				channels, _ = s.live.channelRows()
			}
			s.liveList(c, channels, favorites)
		})
		if s.live.importOpen {
			s.importLiveSheet(c)
		}
	})
}

func (s *shell) liveFilters(c *ui.Context, favorites int) {
	ui.ScrollHorizontal(c.Key("live-filters")).FillWidth().Shrink(0).Gap(8).Padding(5, 16).Scrollbars(false).Children(func() {
		filter := func(key, name string, count int) {
			if chip(c.Key(key), fmt.Sprintf("%s %d", name, count), s.live.filter == key).Role(ui.RoleButton).Clicked() {
				s.live.filter = key
				s.live.list.ScrollTo(0, ui.Start)
			}
		}
		filter("", "全部", liveChannelCount(s.live.groups))
		filter(liveFavoritesFilter, "★ 收藏", favorites)
		for _, group := range s.live.groups {
			filter("group:"+group.Name, group.Name, len(group.Channels))
		}
	})
}

func (s *shell) liveFavoriteStrip(c *ui.Context, favorites []liveChannelRow) {
	ui.Column(c).FillWidth().Padding(6, 0).Gap(5).Children(func() {
		ui.Text(c, "我的收藏").FontSize(13).TextColor(colMuted).Padding(0, 16)
		ui.ScrollHorizontal(c).FillWidth().Gap(8).Padding(2, 16).Scrollbars(false).Children(func() {
			for i, ch := range favorites {
				card := ui.Column(c.Key(i)).Width(liveLogoW).Shrink(0).AlignItems(ui.Center).Gap(3).Role(ui.RoleButton).Label("播放收藏 " + ch.Name)
				card.Children(func() {
					liveChannelLogo(c, ch)
					ui.Text(c, ch.Name).FontSize(11).TextColor(colText).SingleLine().MaxLines(1)
					ui.Text(c, "● 直播").FontSize(10).TextColor(colAccent)
				})
				if card.Clicked() {
					s.openLivePlayer(ch)
				}
			}
		})
	})
}

// importLiveSheet is the prototype sh-import-live: address field,
// clipboard paste and import.
func (s *shell) importLiveSheet(c *ui.Context) {
	sheetShell(c, "导入直播源", func() { s.live.importOpen = false }, func() {
		fieldLabel(c, "直播源地址（M3U / TXT 频道表链接）")
		in := fieldInput(c, &s.live.importURL, "https://…/channels.m3u")
		in.Keyboard(ui.KeyboardURL).ReturnKey(ui.ReturnGo)
		if ghostButton(c, "📋 从剪贴板粘贴").Clicked() {
			s.pasteInto(&s.live.importURL)
		}
		label := "导入"
		if s.live.importing {
			label = "导入中…"
		}
		if accentButton(c, label).Clicked() || in.Submitted() {
			s.startLiveImport()
		}
		if s.live.importError != "" {
			ui.Text(c, s.live.importError).FontSize(13).TextColor(colAccentLt)
		}
		ui.Text(c, "启用的直播源会一起显示在直播页。可在设置里管理直播源。").
			FontSize(12).TextColor(colMuted)
	})
}

func (s *shell) startLiveImport() {
	raw := strings.TrimSpace(s.live.importURL)
	if raw == "" || s.live.importing {
		return
	}
	s.live.importing = true
	s.live.importError = ""
	s.update(func() {})
	go func() {
		err := s.svc.ImportLiveSources(context.Background(), raw)
		s.update(func() {
			s.live.importing = false
			if err != nil {
				s.live.importError = importErrorText(err)
				return
			}
			s.live.importURL = ""
			s.live.importOpen = false
			s.live.notice = "导入成功"
			s.loadLive()
			s.reloadLiveSources()
		})
	}()
}

func (s *shell) liveList(c *ui.Context, channels, favorites []liveChannelRow) {
	empty := len(channels) == 0
	showFavorites := len(favorites) > 0 && s.live.filter == "" && strings.TrimSpace(s.live.query) == ""
	failures := len(s.live.failed)
	firstChannel := failures
	if showFavorites {
		firstChannel++
	}
	count := firstChannel + len(channels) + 1
	if empty {
		count++
	}
	ui.List(c, &s.live.list, count).FillWidth().Grow(1).Basis(0).MinHeight(0).Rows(func(row ui.ListRow) {
		c, i := row.Context, row.Index
		switch {
		case i < failures:
			ui.Text(c, s.live.failed[i]).FontSize(13).TextColor(colAccentLt).Padding(6, 16, 0, 16)
		case i < firstChannel:
			s.liveFavoriteStrip(c, favorites)
		case i == count-1:
			ui.Box(c).Height(tabPageBottomPadding)
		case empty:
			s.liveEmpty(c)
		default:
			s.liveChannelRow(c, channels[i-firstChannel])
		}
	})
}

func (s *shell) liveEmpty(c *ui.Context) {
	switch {
	case s.live.loading:
		skelLiveRows(c)
	case s.live.err != "":
		ui.Column(c).Padding(16, 16).Gap(10).Children(func() {
			ui.Text(c, s.live.err).FontSize(14).TextColor(colMuted)
			if ui.Button(c, "重试").Clicked() {
				s.loadLive()
			}
		})
	case strings.TrimSpace(s.live.query) != "":
		ui.Text(c, "没有找到匹配的频道").FontSize(14).TextColor(colMuted).Padding(16)
	case s.live.filter == liveFavoritesFilter:
		ui.Text(c, "还没有收藏频道，点频道右侧的星标即可收藏").FontSize(14).TextColor(colMuted).Padding(16)
	default:
		ui.Text(c, "还没有直播频道，点右上导入频道表").FontSize(14).TextColor(colMuted).Padding(16, 16)
	}
}

// liveChannelRow is the prototype .chan card: flat fill, hairline
// border, radius 18; the station mark sits in the row with no frame,
// then the name, the now line and the LIVE dot.
// The favorite star (real feature, no prototype slot) stays small
// at the right edge.
func (s *shell) liveChannelRow(c *ui.Context, ch liveChannelRow) {
	row := ui.Row(c).Margin(8, 16, 0, 16).Padding(12, 12).Gap(10).AlignItems(ui.Center).
		Background(colFlat).Border(1, colLineSoft).Radius(18)
	row.Children(func() {
		liveChannelLogo(c, ch)
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, ch.Name).FontSize(15).TextColor(colText).SingleLine().MaxLines(1)
			meta := fmt.Sprintf("%s · %d 条线路", ch.Group, len(ch.Streams))
			if ch.SourceName != "" {
				meta += " · " + ch.SourceName
			}
			ui.Text(c, meta).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
		})
		ui.Text(c, "● LIVE").FontSize(11).TextColor(colAccent).Shrink(0)
		star := "☆"
		starColor := colFaint
		if ch.Favorite {
			star = "★"
			starColor = colGold
		}
		action := "收藏 "
		if ch.Favorite {
			action = "取消收藏 "
		}
		starEl := ui.Text(c, star).FontSize(16).TextColor(starColor).Padding(6, 2).Shrink(0).Role(ui.RoleButton).Label(action + ch.Name)
		if starEl.Clicked() {
			s.toggleLiveFavorite(ch)
		}
	})
	if row.Clicked() {
		s.openLivePlayer(ch)
	}
}

const (
	liveLogoW float32 = 88
	liveLogoH float32 = 36
)

// liveChannelLogo shows the station mark on its own. The marks are long
// strips, so the slot is wide and the picture keeps its proportions.
// There is no plate, border or corner around it.
func liveChannelLogo(c *ui.Context, ch liveChannelRow) {
	label := "台标 " + ch.Name
	if ch.Logo != "" {
		posterImage(c, ch.Logo, 360).Size(liveLogoW, liveLogoH).Fit(ui.Contain).Shrink(0).
			Role(ui.RoleImage).Label(label)
		return
	}
	ui.Column(c).Size(liveLogoW, liveLogoH).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
		Role(ui.RoleImage).Label(label).Children(func() {
		ui.Text(c, firstRune(ch.Name)).FontSize(15).Bold().TextColor(colText)
	})
}

// firstRune is the channel's first character for the logo block.
func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return "?"
}

// toggleLiveFavorite flips the favorite mark optimistically, then
// persists off the UI thread; a failed write reloads the list.
func (s *shell) toggleLiveFavorite(ch liveChannelRow) {
	for gi := range s.live.groups {
		for ci := range s.live.groups[gi].Channels {
			row := &s.live.groups[gi].Channels[ci]
			if row.SourceID == ch.SourceID && row.Name == ch.Name && row.Group == ch.Group {
				row.Favorite = !row.Favorite
			}
		}
	}
	go func() {
		var err error
		if ch.Favorite {
			err = s.svc.RemoveLiveFavorite(ch.SourceID, ch.Name, ch.Group)
		} else {
			err = s.svc.AddLiveFavorite(ch.SourceID, ch.Name, ch.Group)
		}
		if err != nil {
			s.update(func() { s.loadLive() })
		}
	}()
}
