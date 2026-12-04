// The live page （直播）: grouped channel list from the current
// config's live sources plus standalone imports, with per-source
// failure lines and favorite marks — wired to app.Service with
// async loads. Channel taps show the not-yet notice: the player
// page is a later task.
package main

import (
	"context"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

type liveState struct {
	started bool
	loading bool
	groups  []liveGroupVM
	failed  []string // human failure lines, one per failed source
	err     string   // whole-load failure
	notice  string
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
	top, _, _, _ := c.SafeArea()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).FillWidth().Padding(top+10, 16, 10, 16).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, "直播频道").FontSize(18).Bold().TextColor(colText)
			ui.Box(c).Grow(1).Basis(0)
			if ui.Button(c, "刷新").Clicked() {
				s.loadLive()
			}
		})
		if s.live.notice != "" {
			ui.Text(c, s.live.notice).FontSize(13).TextColor(colAccentLt).
				Background(colAccentSft).Radius(8).Padding(8, 12).Margin(0, 16, 8, 16)
		}
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 24, 0).Children(func() {
				s.liveBody(c)
			})
		})
	})
}

func (s *shell) liveBody(c *ui.Context) {
	for i, line := range s.live.failed {
		ui.Text(c.Key(i), line).FontSize(13).TextColor(colAccentLt).Padding(6, 16, 0, 16)
	}
	switch {
	case s.live.loading && liveChannelCount(s.live.groups) == 0:
		ui.Text(c, "加载中…").FontSize(14).TextColor(colMuted).Padding(16, 16)
	case s.live.err != "":
		ui.Column(c).Padding(16, 16).Gap(10).Children(func() {
			ui.Text(c, s.live.err).FontSize(14).TextColor(colMuted)
			if ui.Button(c, "重试").Clicked() {
				s.loadLive()
			}
		})
	case liveChannelCount(s.live.groups) == 0:
		ui.Text(c, "还没有直播频道，去「设置」导入带直播的配置").FontSize(14).TextColor(colMuted).Padding(16, 16)
	default:
		for gi, g := range s.live.groups {
			g := g
			ui.Column(c.Key(gi)).FillWidth().Children(func() {
				if g.Name != "" {
					ui.Text(c, g.Name).FontSize(15).Bold().TextColor(colText).Padding(16, 16, 4, 16)
				}
				for ci, ch := range g.Channels {
					s.liveChannelRow(c.Key(ci), ch)
				}
			})
		}
	}
}

func (s *shell) liveChannelRow(c *ui.Context, ch liveChannelRow) {
	row := ui.Row(c).FillWidth().Padding(7, 16).Gap(10).AlignItems(ui.Center)
	row.Children(func() {
		logo := ui.Box(c).Width(44).Height(30).Radius(6).Clip().Background(colPlaceholder).Shrink(0)
		logo.Children(func() {
			if ch.Logo != "" {
				netimage.Image(c, ch.Logo, netimage.Options{MaxSide: 160, Placeholder: colPlaceholder}).Fill()
			}
		})
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, ch.Name).FontSize(15).TextColor(colText).SingleLine().MaxLines(1)
			if ch.SourceName != "" {
				ui.Text(c, ch.SourceName).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
		star := "☆"
		starColor := colFaint
		if ch.Favorite {
			star = "★"
			starColor = colGold
		}
		starEl := ui.Text(c, star).FontSize(18).TextColor(starColor).Padding(6, 4).Shrink(0)
		if starEl.Clicked() {
			s.toggleLiveFavorite(ch)
		}
	})
	if row.Clicked() {
		s.live.notice = "播放还没接上，下一步接播放器"
	}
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
