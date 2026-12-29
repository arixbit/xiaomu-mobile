package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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
	item      mediaserver.Item
	items     []mediaserver.Item
	next      int
	pauseAuto bool
	scroll    *ui.ScrollState
}

func (s *shell) openMediaSettings() {
	m := &mediaState{}
	s.media = m
	s.loadMediaServers(m)
}

func (s *shell) loadMediaServers(m *mediaState) {
	c := ui.Current()
	m.busy, m.err = true, ""
	go logging.Guard("loadMediaServers", func() {
		rows, err := s.svc.MediaServers()
		s.postUI(c, func() {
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

func (s *shell) privateLibrary(m *mediaState) {
	if m.accountID == 0 && !m.busy && len(m.servers) > 0 {
		s.openMediaAccount(m, m.servers[0].ID)
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		noticeBanner(s.credentialNotice, 4, 4)
		if len(m.browse) > 1 {
			p := m.browse[len(m.browse)-1]
			ui.Row().Style(style.Width(style.Fill), style.Padding(4, 16), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				backControl("返回").OnClick(s.action(func() {
					m.backToParent()
				}))
				ui.Text(p.item.Name).Style(style.FontSize(17), style.FontWeight(style.Bold), style.Grow(1), style.Basis(0), style.SingleLine(true), style.MaxLines(1))
				s.headerGear()
			})
		} else if len(m.servers) > 1 {
			ui.Row().Style(style.Width(style.Fill), style.Padding(4, 8, 4, 16), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(8)).Children(func() {
					for _, account := range m.servers {
						selected := m.accountID == account.ID
						chip(account.ServerName+" · "+account.Username, selected).Style(style.MinHeight(36)).Role(ui.RoleButton).Label(account.ServerName + " " + account.Username).Checked(selected).OnClick(s.action(func() {
							if !selected {
								s.openMediaAccount(m, account.ID)
							}
						}))
					}
				})
				s.headerGear()
			})
		} else {
			s.gearRow()
		}
		if len(m.browse) > 0 {
			s.mediaBrowseView(m, m.browse[len(m.browse)-1])
		} else if m.busy {
			ui.Text("正在加载媒体库…").Style(style.TextColor(colMuted), style.Padding(10, 16))
		} else if m.err != "" {
			ui.Column().Style(style.Width(style.Fill), style.Padding(10, 16), style.Gap(8)).Children(func() {
				ui.Text(m.err).Style(style.TextColor(colAccentLt))
				ui.Button("重试").OnClick(s.action(func() {
					s.openMediaAccount(m, m.accountID)
				}))
			})
		}
	})
}

func (s *shell) mediaAccountRows(m *mediaState) {
	if m.busy {
		ui.Text("正在处理…").Style(style.TextColor(colMuted))
	}
	if m.err != "" {
		ui.Text(m.err).Style(style.TextColor(colAccentLt))
	}
	for _, row := range m.servers {
		ui.Column().Key(row.ID).Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(6), style.Radius(14), style.Background(colFlat)).Children(func() {
			ui.Text(row.ServerName).Style(style.FontSize(16), style.FontWeight(style.Bold), style.SingleLine(true), style.MaxLines(1))
			ui.Text(mediaserver.Product(row.Product).DisplayName()+" · "+row.Username).Style(style.FontSize(13), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
			ui.Row().Style(style.Gap(16), style.Wrap(true)).Children(func() {
				ui.Text("重新登录").Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(6, 4)).
					Role(ui.RoleButton).Disabled(m.busy).OnClick(s.action(func() {
					m.form, m.pass, m.err, m.remove = &row, "", "", 0
				}))
				remove := "移除"
				if m.remove == row.ID {
					remove = "确认移除"
				}
				ui.Text(remove).Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(6, 4)).
					Role(ui.RoleButton).Disabled(m.busy).OnClick(s.action(func() {
					if m.remove == row.ID {
						s.removeMediaAccount(m, row.ID)
					} else {
						m.remove = row.ID
					}
				}))
			})
		})
	}
}

func (s *shell) mediaSheet(m *mediaState) {
	if m.form != nil {
		s.mediaLoginSheet(m)
		return
	}
	s.sheetShell("管理媒体库", s.mediaBack, func() {
		noticeBanner(s.credentialNotice, 0, 0)
		s.mediaAccountRows(m)
		accentButton("＋ 添加账号").Disabled(m.busy).OnClick(s.action(func() {
			m.form, m.address, m.user, m.pass, m.err = &store.MediaServer{}, "", "", "", ""
			m.remove = 0
		}))
	})
}

func (s *shell) mediaLoginSheet(m *mediaState) {
	form := m.form
	title := "添加服务器账号"
	if form.ID != 0 {
		title = "重新登录 " + mediaserver.Product(form.Product).DisplayName()
	}
	s.sheetShell(title, s.mediaBack, func() {
		if m.form != form {
			return
		}
		noticeBanner(s.credentialNotice, 0, 0)
		if form.ID == 0 {
			fieldLabel("服务器地址")
			fieldInput(&m.address, "https://example.com").Keyboard(ui.KeyboardURL).Label("服务器地址").Disabled(m.busy)
			fieldLabel("用户名")
			fieldInput(&m.user, "服务器用户名").Label("用户名").Disabled(m.busy)
		} else {
			ui.Text(form.ServerName+" · "+form.Username).Style(style.FontSize(15), style.TextColor(colMuted))
		}
		fieldLabel("密码")
		password := fieldInput(&m.pass, "服务器密码").Password(true).ReturnKey(ui.ReturnGo)
		password.Label("密码").Disabled(m.busy)
		label := "登录"
		if m.busy {
			label = "正在登录…"
		}
		login := s.action(func() {
			if !m.busy {
				s.saveMediaAccount(m)
			}
		})
		accentButton(label).Disabled(m.busy).OnClick(login)
		password.OnSubmit(login)
		if m.err != "" {
			ui.Text(m.err).Style(style.FontSize(13), style.TextColor(colAccentLt))
		}
	})
}

func (s *shell) runMedia(m *mediaState, fn func(context.Context) (func(), error)) {
	c := ui.Current()
	ctx := m.begin()
	go logging.Guard("runMedia", func() {
		apply, err := fn(ctx)
		s.postUI(c, func() {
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
			p.applyPage(start, page)
		}, nil
	})
}

func (p *mediaPage) showsEpisodesOnly() bool {
	return p.item.Type == "Series" || p.item.Type == "Season"
}

func (p *mediaPage) hasVisibleItems() bool {
	if p.showsEpisodesOnly() {
		for _, item := range p.items {
			if item.Playable {
				return true
			}
		}
		return false
	}
	return len(p.items) > 0
}

func (p *mediaPage) applyPage(start int, page mediaserver.Page) {
	episodesOnly := p.showsEpisodesOnly()
	existing := p.items
	if start == 0 {
		existing = nil
	}
	seen := make(map[string]struct{}, len(existing)+len(page.Items))
	for _, it := range existing {
		if it.ID != "" {
			seen[it.ID] = struct{}{}
		}
	}
	merged := existing
	visibleAdded := 0
	for _, it := range page.Items {
		if it.ID != "" {
			if _, dup := seen[it.ID]; dup {
				continue
			}
			seen[it.ID] = struct{}{}
		}
		merged = append(merged, it)
		if !episodesOnly || it.Playable {
			visibleAdded++
		}
	}
	p.items = merged
	if page.Next <= start {
		p.next = 0
	} else {
		p.next = page.Next
	}
	p.pauseAuto = p.next > 0 && visibleAdded == 0
}

func (s *shell) mediaBrowseView(m *mediaState, p *mediaPage) {
	pageScroll().TrackScroll(keepScroll(&p.scroll)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, tabPageBottomPadding, 0), style.Gap(8)).Children(func() {
			switch {
			case p.item.ID == "":
				s.mediaLibraryTiles(m, p.items)
			case p.showsEpisodesOnly():
				s.mediaEpisodeList(m, p)
			default:
				s.mediaPosterGrid(m, p)
			}
			switch {
			case !m.busy && m.err == "" && p.next > 0 && p.pauseAuto:
				s.mediaManualNext(m, p)
			case p.hasVisibleItems():
				s.paginationFooter(m.busy, m.err, p.next > 0, func() {
					s.loadMediaPage(m, p, p.next)
				})
			case m.busy:
				ui.Text("正在加载…").Style(style.TextColor(colMuted), style.Padding(8, 16))
			case m.err != "":
				ui.Column().Style(style.Padding(8, 16), style.Gap(8)).Children(func() {
					ui.Text(m.err).Style(style.TextColor(colAccentLt))
					ui.Button("重试").OnClick(s.action(func() {
						s.loadMediaPage(m, p, p.next)
					}))
				})
			case p.next > 0:
				loadMoreSentinel(s.action(func() {
					s.loadMediaPage(m, p, p.next)
				}))
			default:
				ui.Text("这里还没有内容").Style(style.TextColor(colMuted), style.Padding(8, 16))
			}
		})
	})
}

func (s *shell) mediaManualNext(m *mediaState, p *mediaPage) {
	note := "这一页没有可显示的内容"
	if p.hasVisibleItems() {
		note = "这一页没有新的可显示内容"
	}
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(12, 16), style.Gap(8)).Children(func() {
		ui.Text(note).Style(style.FontSize(13), style.TextColor(colMuted))
		chip("继续加载", false).Style(style.Padding(6, 16)).Role(ui.RoleButton).OnClick(s.action(func() {
			s.loadMediaPage(m, p, p.next)
		}))
	})
}

func (s *shell) mediaLibraryTiles(m *mediaState, libraries []mediaserver.Item) {
	ui.Box().Style(style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(10), style.Padding(6, 16), style.Width(style.Fill)).Children(func() {
		for _, library := range libraries {
			tile := ui.Column().Key(library.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).
				Role(ui.RoleButton).Label(library.Name)
			tile.Children(func() {
				if library.ImageURL != "" {
					mediaPoster(m.session, library.ImageURL).Style(style.Width(style.Fill), style.AspectRatio(16.0/9.0), style.Radius(12))
				} else {
					ui.Row().Style(style.Width(style.Fill), style.AspectRatio(16.0/9.0), style.Radius(12), style.Background(colFlat), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						iconBox(24, colMuted, iconStackedPosters)
					})
				}
				ui.Text(library.Name).Style(style.FontSize(14), style.FontWeight(style.Bold), style.SingleLine(true), style.MaxLines(1))
			})
			tile.OnClick(s.action(func() {
				s.openMediaPage(m, library)
			}))
		}
	})
}

func (s *shell) mediaPosterGrid(m *mediaState, p *mediaPage) {
	posterGrid().Children(func() {
		for i, item := range p.items {
			cell := ui.Column().Key(i).Style(style.MinWidth(0), style.Gap(4)).Role(ui.RoleButton).Label(item.Name)
			cell.Children(func() {
				mediaPoster(m.session, item.ImageURL).Style(style.Width(style.Fill), style.AspectRatio(3.0/4.2), style.Radius(9))
				ui.Text(item.Name).Style(style.FontSize(12), style.SingleLine(true), style.MaxLines(1))
			})
			cell.OnClick(s.action(func() {
				if !m.busy || len(p.items) > 0 {
					if item.Playable {
						m.stop()
						s.openMediaPlayer(m.session, "", item.Name, []catalog.Episode{{ID: item.ID, Name: item.Name}}, 0)
					} else {
						s.openMediaPage(m, item)
					}
				}
			}))
		}
	})
}

func (s *shell) mediaEpisodeList(m *mediaState, p *mediaPage) {
	ui.Column().Style(style.Padding(6, 16), style.Gap(6)).Children(func() {
		episodes := mediaEpisodes(p.items)
		seriesID := p.item.ID
		if p.item.Type == "Season" {
			seriesID = p.item.SeriesID
			if seriesID == "" && len(p.items) > 0 {
				seriesID = p.items[0].SeriesID
			}
		}
		for i, ep := range episodes {
			ui.Button(ep.Name).Key(ep.ID).Disabled(m.busy).OnClick(s.action(func() {
				title := p.item.Name
				if p.item.Type == "Season" && len(p.items) > 0 && p.items[0].SeriesName != "" {
					title = p.items[0].SeriesName
				}
				s.openMediaPlayer(m.session, seriesID, title, episodes, i)
			}))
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

func mediaPoster(session mediaserver.Session, rawURL string) *ui.ImageElement {
	// A fresh login gets its own cache entries, including on servers
	// that reuse image URLs across accounts.
	key := fmt.Sprintf("media:%x:%s", sha256.Sum256([]byte(session.Product.StorageServerID(session.ServerID)+"\x00"+session.UserID+"\x00"+session.AccessToken)), rawURL)
	return posterImageWith(rawURL, key, 360, func() (ui.ImageSource, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := mediaserver.Artwork(ctx, session, rawURL, posterBodyLimit)
		if err != nil {
			return nil, err
		}
		return decodePoster(data, 360)
	})
}
