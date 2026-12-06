// The live page （直播）: grouped channel cards from the current
// config's live sources plus standalone imports, with per-source
// failure lines and favorite marks — wired to app.Service with
// async loads. The header chip opens the import-live sheet
// (prototype sh-import-live).
package main

import (
	"context"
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
	rows    []liveDisplayRow

	importOpen bool
	importURL  string
	importing  bool
}

type liveDisplayRow struct {
	heading string
	channel *liveChannelRow
}

func (l *liveState) channelRows() []liveDisplayRow {
	if l.rows == nil {
		l.rows = make([]liveDisplayRow, 0, liveChannelCount(l.groups)+len(l.groups))
		for _, group := range l.groups {
			if group.Name != "" {
				l.rows = append(l.rows, liveDisplayRow{heading: group.Name})
			}
			for i := range group.Channels {
				l.rows = append(l.rows, liveDisplayRow{channel: &group.Channels[i]})
			}
		}
	}
	return l.rows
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
				return
			}
			s.live.groups = liveGroupsOf(result)
			s.live.rows = nil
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
					s.live.importOpen = true
				}
			})
			if s.live.notice != "" {
				ui.Text(c, s.live.notice).FontSize(13).TextColor(colAccentLt).
					Background(colAccentSft).Radius(8).Padding(8, 12).Margin(0, 16, 8, 16)
			}
			s.liveList(c)
		})
		if s.live.importOpen {
			s.importLiveSheet(c)
		}
	})
}

// importLiveSheet is the prototype sh-import-live: address field,
// clipboard paste, import. Import goes through ImportConfig, which
// accepts live-only documents as standalone live sources.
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
		ui.Text(c, "导入后直播 tab 的频道列表会换成这个源的频道。小幕不内置、不推荐任何直播源，只用你信得过的。").
			FontSize(12).TextColor(colMuted)
	})
}

func (s *shell) startLiveImport() {
	raw := strings.TrimSpace(s.live.importURL)
	if raw == "" || s.live.importing {
		return
	}
	s.live.importing = true
	go func() {
		_, err := s.svc.ImportConfig(context.Background(), raw, false)
		s.update(func() {
			s.live.importing = false
			if err != nil {
				s.live.notice = importErrorText(err)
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

func (s *shell) liveList(c *ui.Context) {
	empty := s.live.err != "" || liveChannelCount(s.live.groups) == 0
	var channels []liveDisplayRow
	if !empty {
		channels = s.live.channelRows()
	}
	failures := len(s.live.failed)
	count := failures + len(channels) + 1
	if empty {
		count++
	}
	ui.List(c, nil, count).FillWidth().Grow(1).Basis(0).MinHeight(0).Rows(func(row ui.ListRow) {
		c, i := row.Context, row.Index
		switch {
		case i < failures:
			ui.Text(c, s.live.failed[i]).FontSize(13).TextColor(colAccentLt).Padding(6, 16, 0, 16)
		case i == count-1:
			ui.Box(c).Height(tabPageBottomPadding)
		case empty:
			s.liveEmpty(c)
		default:
			item := channels[i-failures]
			if item.channel == nil {
				ui.Text(c, item.heading).FontSize(15).Bold().TextColor(colText).Padding(16, 16, 4, 16)
			} else {
				s.liveChannelRow(c, *item.channel)
			}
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
	default:
		ui.Text(c, "还没有直播频道，点右上导入频道表").FontSize(14).TextColor(colMuted).Padding(16, 16)
	}
}

// liveChannelRow is the prototype .chan card: flat fill, hairline
// border, radius 18; 44×44 logo block, name + now line, LIVE dot.
// The favorite star (real feature, no prototype slot) stays small
// at the right edge.
func (s *shell) liveChannelRow(c *ui.Context, ch liveChannelRow) {
	row := ui.Row(c).Margin(8, 16, 0, 16).Padding(12, 12).Gap(10).AlignItems(ui.Center).
		Background(colFlat).Border(1, colLineSoft).Radius(18)
	row.Children(func() {
		logo := ui.Box(c).Size(44, 44).Radius(14).Clip().Background(colFlat2).Border(1, colLine).Shrink(0)
		logo.Children(func() {
			if ch.Logo != "" {
				posterImage(c, ch.Logo, 160).Fill()
			} else {
				ui.Text(c, firstRune(ch.Name)).FontSize(16).Bold().TextColor(colText).
					Absolute().Left(0).Right(0).Top(0).Bottom(0).TextAlign(ui.Center).Padding(11, 0)
			}
		})
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, ch.Name).FontSize(15).TextColor(colText).SingleLine().MaxLines(1)
			// No EPG in the data yet: the source name stands in for
			// the prototype's 正在播 line.
			if ch.SourceName != "" {
				ui.Text(c, ch.SourceName).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
		ui.Text(c, "● LIVE").FontSize(11).TextColor(colAccent).Shrink(0)
		star := "☆"
		starColor := colFaint
		if ch.Favorite {
			star = "★"
			starColor = colGold
		}
		starEl := ui.Text(c, star).FontSize(16).TextColor(starColor).Padding(6, 2).Shrink(0)
		if starEl.Clicked() {
			s.toggleLiveFavorite(ch)
		}
	})
	if row.Clicked() {
		s.openLivePlayer(ch)
	}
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
