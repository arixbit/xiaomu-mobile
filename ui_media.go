package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/mediaserver"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

type mediaState struct {
	accountID int64
	servers   []store.MediaServer
	form      *store.MediaServer
	address   string
	user      string
	pass      string
	remove    int64

	session mediaserver.Session
	browse  []*mediaPage

	busy   bool
	err    string
	cancel context.CancelFunc
}

type mediaPage struct {
	item   mediaserver.Item
	items  []mediaserver.Item
	next   int
	scroll ui.ScrollState
}

func (s *shell) openMediaSettings() {
	m := &mediaState{}
	s.media = m
	s.loadMediaServers(m)
}

func (s *shell) loadMediaServers(m *mediaState) {
	m.busy, m.err = true, ""
	go logging.Guard("loadMediaServers", func() {
		rows, err := s.svc.MediaServers()
		s.update(func() {
			if !s.activeMedia(m) {
				return
			}
			m.busy, m.err = false, mediaErrorText(err)
			if err != nil {
				return
			}
			m.servers = rows
			library := &s.private
			s.serversRead = true
			library.servers = rows
			if len(rows) == 0 && s.tab == tabPrivate {
				s.tab = tabLibrary
			}
			for _, row := range rows {
				if row.ID == library.accountID {
					return
				}
			}
			library.resetAccount()
		})
	})
}

func (s *shell) activeMedia(m *mediaState) bool {
	return s.media == m || &s.private == m
}

func (m *mediaState) resetAccount() {
	m.stop()
	m.accountID, m.session, m.browse = 0, mediaserver.Session{}, nil
}

func mediaErrorText(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, store.ErrNotFound):
		return "这个账号已移除"
	default:
		return err.Error()
	}
}

func (m *mediaState) begin() context.Context {
	m.stop()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.busy, m.err = true, ""
	return ctx
}

func (m *mediaState) stop() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.busy, m.err = false, ""
}

func (s *shell) mediaBack() {
	m := s.media
	if m.busy {
		return
	}
	if m.form != nil {
		m.form, m.pass, m.err = nil, "", ""
		return
	}
	m.stop()
	s.media = nil
}

func (m *mediaState) backToParent() {
	m.stop()
	m.browse = m.browse[:len(m.browse)-1]
}

func (s *shell) privateLibrary(c *ui.Context, m *mediaState) {
	if m.accountID == 0 && !m.busy && len(m.servers) > 0 {
		s.openMediaAccount(m, m.servers[0].ID)
	}
	ui.Column(c).Fill().Children(func() {
		noticeBanner(c, s.credentialNotice, 4, 4)
		if len(m.browse) > 1 {
			p := m.browse[len(m.browse)-1]
			ui.Row(c).FillWidth().Padding(4, 16).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if backControl(c, "返回").Clicked() {
					m.backToParent()
				}
				ui.Text(c, p.item.Name).FontSize(17).Bold().Grow(1).Basis(0).SingleLine().MaxLines(1)
			})
		} else if len(m.servers) > 1 {
			ui.ScrollHorizontal(c).FillWidth().Padding(4, 16).Gap(8).Shrink(0).Children(func() {
				for _, account := range m.servers {
					selected := m.accountID == account.ID
					if chip(c.Key(account.ID), account.ServerName+" · "+account.Username, selected).
						MinHeight(36).Role(ui.RoleButton).Label(account.ServerName+" "+account.Username).Checked(selected).Clicked() && !selected {
						s.openMediaAccount(m, account.ID)
					}
				}
			})
		}
		if len(m.browse) > 0 {
			s.mediaBrowseView(c, m, m.browse[len(m.browse)-1])
		} else if m.busy {
			ui.Text(c, "正在加载媒体库…").TextColor(colMuted).Padding(10, 16)
		} else if m.err != "" {
			ui.Column(c).FillWidth().Padding(10, 16).Gap(8).Children(func() {
				ui.Text(c, m.err).TextColor(colAccentLt)
				if ui.Button(c, "重试").Clicked() {
					s.openMediaAccount(m, m.accountID)
				}
			})
		}
	})
}

func (s *shell) mediaAccountRows(c *ui.Context, m *mediaState) {
	if m.busy {
		ui.Text(c, "正在处理…").TextColor(colMuted)
	}
	if m.err != "" {
		ui.Text(c, m.err).TextColor(colAccentLt)
	}
	for _, row := range m.servers {
		ui.Column(c.Key(row.ID)).FillWidth().Padding(12, 14).Gap(6).Radius(14).Background(colFlat).Children(func() {
			ui.Text(c, row.ServerName).FontSize(16).Bold().SingleLine().MaxLines(1)
			ui.Text(c, mediaserver.Product(row.Product).DisplayName()+" · "+row.Username).FontSize(13).TextColor(colMuted).SingleLine().MaxLines(1)
			ui.Row(c).Gap(16).Wrap().Children(func() {
				if ui.Text(c, "重新登录").FontSize(12).TextColor(colMuted).Padding(6, 4).
					Role(ui.RoleButton).Disabled(m.busy).Clicked() {
					m.form, m.pass, m.err, m.remove = &row, "", "", 0
				}
				remove := "移除"
				if m.remove == row.ID {
					remove = "确认移除"
				}
				if ui.Text(c, remove).FontSize(12).TextColor(colMuted).Padding(6, 4).
					Role(ui.RoleButton).Disabled(m.busy).Clicked() {
					if m.remove == row.ID {
						s.removeMediaAccount(m, row.ID)
					} else {
						m.remove = row.ID
					}
				}
			})
		})
	}
}

func (s *shell) mediaSheet(c *ui.Context, m *mediaState) {
	if m.form != nil {
		s.mediaLoginSheet(c, m)
		return
	}
	sheetShell(c, "管理媒体库", s.mediaBack, func() {
		noticeBanner(c, s.credentialNotice, 0, 0)
		s.mediaAccountRows(c, m)
		if accentButton(c, "＋ 添加账号").Disabled(m.busy).Clicked() {
			m.form, m.address, m.user, m.pass, m.err = &store.MediaServer{}, "", "", "", ""
			m.remove = 0
		}
	})
}

func (s *shell) mediaLoginSheet(c *ui.Context, m *mediaState) {
	form := m.form
	title := "添加服务器账号"
	if form.ID != 0 {
		title = "重新登录 " + mediaserver.Product(form.Product).DisplayName()
	}
	sheetShell(c, title, s.mediaBack, func() {
		if m.form != form {
			return
		}
		noticeBanner(c, s.credentialNotice, 0, 0)
		if form.ID == 0 {
			fieldLabel(c, "服务器地址")
			fieldInput(c, &m.address, "https://example.com").Label("服务器地址").Keyboard(ui.KeyboardURL).Disabled(m.busy)
			fieldLabel(c, "用户名")
			fieldInput(c, &m.user, "服务器用户名").Label("用户名").Disabled(m.busy)
		} else {
			ui.Text(c, form.ServerName+" · "+form.Username).FontSize(15).TextColor(colMuted)
		}
		fieldLabel(c, "密码")
		password := fieldInput(c, &m.pass, "服务器密码").Password().Label("密码").ReturnKey(ui.ReturnGo).Disabled(m.busy)
		label := "登录"
		if m.busy {
			label = "正在登录…"
		}
		if accentButton(c, label).Disabled(m.busy).Clicked() || (!m.busy && password.Submitted()) {
			s.saveMediaAccount(m)
		}
		if m.err != "" {
			ui.Text(c, m.err).FontSize(13).TextColor(colAccentLt)
		}
	})
}

func (s *shell) runMedia(m *mediaState, fn func(context.Context) (func(), error)) {
	ctx := m.begin()
	go logging.Guard("runMedia", func() {
		apply, err := fn(ctx)
		s.update(func() {
			if !s.activeMedia(m) || ctx.Err() != nil {
				return
			}
			m.stop()
			if err != nil {
				m.err = mediaErrorText(err)
			}
			if apply != nil {
				apply()
			}
		})
	})
}

func (s *shell) saveMediaAccount(m *mediaState) {
	row, address, user, password := *m.form, strings.TrimSpace(m.address), strings.TrimSpace(m.user), m.pass
	if row.ID == 0 && (address == "" || user == "") {
		m.err = "请填写服务器地址和用户名"
		return
	}
	m.pass = ""
	s.runMedia(m, func(ctx context.Context) (func(), error) {
		saved, err := s.svc.SaveMediaServer(ctx, address, user, password, row)
		if err != nil {
			return nil, err
		}
		return func() {
			m.form = nil
			if library := &s.private; library.accountID == saved.ID {
				library.resetAccount()
			}
			s.loadMediaServers(m)
			s.loadContinueWatching()
		}, nil
	})
}

func (s *shell) removeMediaAccount(m *mediaState, id int64) {
	s.runMedia(m, func(ctx context.Context) (func(), error) {
		if err := s.svc.RemoveMediaServer(ctx, id); err != nil {
			return func() { m.remove = 0 }, err
		}
		return func() {
			m.remove = 0
			s.loadMediaServers(m)
			s.loadContinueWatching()
		}, nil
	})
}

func (s *shell) openMediaAccount(m *mediaState, id int64) {
	m.resetAccount()
	m.accountID = id
	s.runMedia(m, func(context.Context) (func(), error) {
		session, err := s.svc.MediaSession(id)
		if err != nil {
			return nil, err
		}
		return func() {
			m.session = session
			s.openMediaPage(m, mediaserver.Item{Name: session.ServerName})
		}, nil
	})
}

func (s *shell) openMediaPage(m *mediaState, item mediaserver.Item) {
	p := &mediaPage{item: item}
	m.browse = append(m.browse, p)
	s.loadMediaPage(m, p, 0)
}

func (s *shell) loadMediaPage(m *mediaState, p *mediaPage, start int) {
	session, item := m.session, p.item
	s.runMedia(m, func(ctx context.Context) (func(), error) {
		var page mediaserver.Page
		var err error
		switch {
		case item.ID == "":
			page.Items, err = mediaserver.Libraries(ctx, session)
		case item.Type == "Series":
			page.Items, err = mediaserver.SeriesEpisodes(ctx, session, item.ID)
		default:
			sort := mediaserver.SortName
			if item.Type == "Season" {
				sort = mediaserver.SortIndex
			}
			page, err = mediaserver.Children(ctx, session, item.ID, sort, start, 48)
		}
		if err != nil {
			return nil, err
		}
		return func() {
			if start == 0 {
				p.items = page.Items
			} else {
				p.items = append(p.items, page.Items...)
			}
			p.next = page.Next
		}, nil
	})
}

func (s *shell) mediaBrowseView(c *ui.Context, m *mediaState, p *mediaPage) {
	pageScroll(c.Key(p.item.ID)).TrackScroll(&p.scroll).Children(func() {
		ui.Column(c).FillWidth().Padding(0, 0, tabPageBottomPadding, 0).Gap(8).Children(func() {
			switch {
			case p.item.ID == "":
				s.mediaLibraryTiles(c, m, p.items)
			case p.item.Type == "Series" || p.item.Type == "Season":
				s.mediaEpisodeList(c, m, p)
			default:
				s.mediaPosterGrid(c, m, p)
			}
			ui.Column(c).Padding(8, 16).Gap(8).Children(func() {
				switch {
				case m.busy:
					ui.Text(c, "正在加载…").TextColor(colMuted)
				case m.err != "":
					ui.Text(c, m.err).TextColor(colAccentLt)
					if ui.Button(c, "重试").Clicked() {
						s.loadMediaPage(m, p, p.next)
					}
				case len(p.items) == 0 && p.next == 0:
					ui.Text(c, "这里还没有内容").TextColor(colMuted)
				}
				if !m.busy && m.err == "" && p.next > 0 && ui.Button(c, "加载更多").Clicked() {
					s.loadMediaPage(m, p, p.next)
				}
			})
		})
	})
}

func (s *shell) mediaLibraryTiles(c *ui.Context, m *mediaState, libraries []mediaserver.Item) {
	ui.Grid(c).Columns(2).Gap(10).Padding(6, 16).FillWidth().Children(func() {
		for _, library := range libraries {
			tile := ui.Column(c.Key(library.ID)).FillWidth().MinWidth(0).Gap(6).
				Role(ui.RoleButton).Label(library.Name)
			tile.Children(func() {
				if library.ImageURL != "" {
					mediaPoster(c, m.session, library.ImageURL).FillWidth().AspectRatio(16.0 / 9.0).Radius(12)
				} else {
					ui.Row(c).FillWidth().AspectRatio(16.0 / 9.0).Radius(12).Background(colFlat).
						AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						iconBox(c, 24, colMuted, iconStackedPosters)
					})
				}
				ui.Text(c, library.Name).FontSize(14).Bold().SingleLine().MaxLines(1)
			})
			if tile.Clicked() {
				s.openMediaPage(m, library)
			}
		}
	})
}

func (s *shell) mediaPosterGrid(c *ui.Context, m *mediaState, p *mediaPage) {
	posterGrid(c).Children(func() {
		for i, item := range p.items {
			cell := ui.Column(c.Key(i)).MinWidth(0).Gap(4).Role(ui.RoleButton).Label(item.Name)
			cell.Children(func() {
				mediaPoster(c, m.session, item.ImageURL).FillWidth().AspectRatio(3.0 / 4.2).Radius(9)
				ui.Text(c, item.Name).FontSize(12).SingleLine().MaxLines(1)
			})
			if cell.Clicked() && (!m.busy || len(p.items) > 0) {
				if item.Playable {
					m.stop()
					s.openMediaPlayer(m.session, "", item.Name, []catalog.Episode{{ID: item.ID, Name: item.Name}}, 0)
				} else {
					s.openMediaPage(m, item)
				}
			}
		}
	})
}

func (s *shell) mediaEpisodeList(c *ui.Context, m *mediaState, p *mediaPage) {
	ui.Column(c).Padding(6, 16).Gap(6).Children(func() {
		episodes := mediaEpisodes(p.items)
		seriesID := p.item.ID
		if p.item.Type == "Season" {
			seriesID = p.item.SeriesID
			if seriesID == "" && len(p.items) > 0 {
				seriesID = p.items[0].SeriesID
			}
		}
		for i, ep := range episodes {
			if ui.Button(c.Key(ep.ID), ep.Name).Disabled(m.busy).Clicked() {
				title := p.item.Name
				if p.item.Type == "Season" && len(p.items) > 0 && p.items[0].SeriesName != "" {
					title = p.items[0].SeriesName
				}
				s.openMediaPlayer(m.session, seriesID, title, episodes, i)
			}
		}
	})
}

func mediaEpisodes(items []mediaserver.Item) []catalog.Episode {
	var episodes []catalog.Episode
	for _, item := range items {
		if !item.Playable {
			continue
		}
		name := item.Name
		if item.Type == "Episode" && item.IndexNumber > 0 {
			name = fmt.Sprintf("第%d季 第%d集 · %s", item.ParentIndexNumber, item.IndexNumber, name)
		}
		episodes = append(episodes, catalog.Episode{ID: item.ID, Name: name})
	}
	return episodes
}

func mediaPoster(c *ui.Context, session mediaserver.Session, rawURL string) ui.Element {
	// A fresh login gets its own cache entries, including on servers
	// that reuse image URLs across accounts.
	key := fmt.Sprintf("media:%x:%s", sha256.Sum256([]byte(session.Product.StorageServerID(session.ServerID)+"\x00"+session.UserID+"\x00"+session.AccessToken)), rawURL)
	return posterImageWith(c, rawURL, key, 360, func() (ui.ImageSource, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := mediaserver.Artwork(ctx, session, rawURL, posterBodyLimit)
		if err != nil {
			return nil, err
		}
		return decodePoster(data, 360)
	})
}
