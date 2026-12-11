// The home page （主页）: brand + search capsule on top (tap opens
// the search page, ui_search.go), continue-watching strip,
// 实时热门 poster grid — wired to app.Service with async loads.
package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/mediaserver"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

type homeState struct {
	started bool

	cw       []cwCard
	cwLoaded bool
	cwRead   uint64

	hot        []hotCard
	hotLoading bool
	hotErr     string

	resumeRequest uint64
	resumeNotice  string
	resumeTitle   string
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
	s.home.cwRead++
	read := s.home.cwRead
	go logging.Guard("loadContinueWatching", func() {
		items, err := s.svc.ContinueWatching(0)
		cards := cwCards(items)
		s.update(func() {
			if s.home.cwRead != read {
				return
			}
			s.home.cwLoaded = true
			if err == nil {
				s.home.cw = cards
			}
		})
	})
}

func (s *shell) loadHot() {
	s.update(func() {
		s.home.hotLoading = true
		s.home.hotErr = ""
	})
	go logging.Guard("loadHot", func() {
		feed, err := s.svc.DoubanFeed(context.Background(), douban.Hot, false)
		s.update(func() {
			s.home.hotLoading = false
			s.home.hot = hotCards(feed.Subjects)
			if err != nil && len(feed.Subjects) == 0 {
				s.home.hotErr = hotErrorText(err)
			}
		})
	})
}

func (s *shell) homeView(c *ui.Context) {
	ui.Column(c).Fill().Children(func() {
		s.homeHeader(c)
		s.showResumeNotice(c)
		pageScroll(c).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, tabPageBottomPadding, 0).Children(func() {
				s.homeSections(c)
			})
		})
	})
}

func (s *shell) showResumeNotice(c *ui.Context) {
	if s.home.resumeNotice == "" {
		return
	}
	ui.Column(c).FillWidth().AlignItems(ui.Start).Gap(6).Background(colAccentSft).
		Radius(8).Padding(8, 12).Margin(8, 16, 0, 16).Children(func() {
		ui.Text(c, s.home.resumeNotice).FontSize(13).TextColor(colAccentLt)
		if s.home.resumeTitle != "" && ui.Button(c, "搜索同名影片").Clicked() {
			title := s.home.resumeTitle
			s.home.resumeNotice, s.home.resumeTitle = "", ""
			s.searchTitle(title)
		}
	})
}

// homeHeader: logo + 小幕 on the left, search capsule on the right,
// side by side (prototype home top bar). The capsule is a button
// into the search page, not an input.
func (s *shell) homeHeader(c *ui.Context) {
	ui.Row(c).FillWidth().Padding(10, 16, 6, 16).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Shrink(0).Children(func() {
			if src := logoImage(); src != nil {
				ui.Image(c, src).Size(26, 26).Radius(6).Shrink(0)
			}
			ui.Text(c, "小幕").FontSize(19).Bold().LetterSpacing(1.1).TextColor(colText).Shrink(0)
		})
		box := ui.Row(c).Grow(1).Basis(0).Height(38).AlignItems(ui.Center).Gap(8).
			Radius(999).Padding(0, 13)
		liquidGlassChrome(c, box).Children(func() {
			iconBox(c, 20, colMuted, iconSearch)
			ui.Text(c, "搜索影片、演员…").FontSize(13.5).TextColor(colMuted).SingleLine().MaxLines(1)
		})
		if box.Clicked() {
			s.openSearch()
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
		skelPosterGrid(c)
	case s.home.hotErr != "":
		retryBlock(c, s.home.hotErr, 12, 16, s.loadHot)
	case len(s.home.hot) == 0:
		ui.Text(c, "暂时没有热门内容").FontSize(14).TextColor(colMuted).Padding(12, 16)
	default:
		posterGrid(c).Children(func() {
			for i, card := range s.home.hot {
				s.hotCardView(c.Key(i), card)
			}
		})
	}
}

const posterGridGutter, posterGridGap = 16, 10

func posterGridColumns(c *ui.Context) int {
	const maxPosterWidth = 125
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	available := width - left - right - 2*posterGridGutter
	return max(4, int(math.Ceil(float64(available+posterGridGap)/(maxPosterWidth+posterGridGap))))
}

func posterGrid(c *ui.Context) ui.Element {
	return ui.Grid(c).Columns(posterGridColumns(c)).Gap(posterGridGap).Padding(10, posterGridGutter).FillWidth()
}

func sectionTitle(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(16).Bold().TextColor(colText).Padding(16, 16, 4, 16)
}

// cwCardView: top-bottom card sized so 2.5 show per row — 16:9 still,
// title, episode, progress bar below (prototype final rules).
func (s *shell) cwCardView(c *ui.Context, card cwCard) {
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	w := (width-left-right-16)/2.5 - 10
	if w < 110 {
		w = 110
	}
	if w > 200 {
		w = 200
	}
	col := ui.Column(c).Width(w).Shrink(0).Gap(4)
	col.Children(func() {
		s.resumeArtwork(c, card).Width(w).Height(w * 9 / 16).Radius(9).Background(colPlaceholder)
		ui.Text(c, card.Title).FontSize(13).TextColor(colText).SingleLine().MaxLines(1)
		if card.Episode != "" {
			ui.Text(c, card.Episode).FontSize(11).TextColor(colMuted).SingleLine().MaxLines(1)
		}
		if source := s.resumeMediaSource(card); source != "" {
			ui.Text(c, source).FontSize(11).TextColor(colMuted).SingleLine().MaxLines(1)
		}
		progressBar(c, card.Progress)
	})
	if col.Clicked() {
		s.resumeCard(card)
	}
}

func (s *shell) resumeArtwork(c *ui.Context, card cwCard) ui.Element {
	if card.Kind == store.HistoryKindMedia && s.svc != nil {
		key := fmt.Sprintf("resume:%s:%s:%s:%t", card.SiteKey, card.MediaUser, card.VideoID, card.Frame != nil)
		return posterImageFit(c, key, key, 450, ui.Contain, card.Frame, func() (ui.ImageSource, error) {
			if session, err := s.svc.MediaSessionForHistory(card.SiteKey, card.MediaUser); err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				targets := [][2]string{{card.VideoID, "Thumb"}, {card.VideoID, "Backdrop/0"}}
				if card.EntryKey != "" && card.EntryKey != card.VideoID {
					targets = append(targets, [2]string{card.EntryKey, "Thumb"}, [2]string{card.EntryKey, "Backdrop/0"})
				}
				if card.Frame == nil {
					targets = append(targets, [2]string{card.VideoID, "Primary"})
				}
				for _, target := range targets {
					rawURL := strings.TrimRight(session.BaseURL, "/") + "/Items/" + url.PathEscape(target[0]) + "/Images/" + target[1] + "?maxWidth=450&quality=80"
					data, err := mediaserver.Artwork(ctx, session, rawURL, posterBodyLimit)
					if err == nil {
						if image, err := decodePoster(data, 450); err == nil && (card.Frame == nil || landscapeArtwork(image)) {
							return image, nil
						}
					}
				}
			}
			return nil, nil
		})
	}
	if card.Frame != nil {
		return posterImageFit(c, card.Pic, "resume-cover:"+card.Pic, 450, ui.Contain, card.Frame, func() (ui.ImageSource, error) {
			cover, err := posters.download(card.Pic, 450)
			if err == nil && landscapeArtwork(cover) {
				return cover, nil
			}
			return nil, err
		})
	}
	return posterImageFit(c, card.Pic, card.Pic, 450, ui.Contain, nil, nil)
}

func landscapeArtwork(src ui.ImageSource) bool {
	if bitmap, ok := src.(*ui.Bitmap); ok {
		width, height := bitmap.Size()
		return width > height
	}
	return false
}

func (s *shell) resumeMediaSource(card cwCard) string {
	if card.Kind != store.HistoryKindMedia || len(s.private.servers) < 2 {
		return ""
	}
	for _, row := range s.private.servers {
		if row.UserID == card.MediaUser && mediaserver.Product(row.Product).StorageServerID(row.ServerID) == card.SiteKey {
			return row.ServerName + " · " + row.Username
		}
	}
	return ""
}

// resumeCard reopens a continue-watching title straight into the
// player at its saved episode and position (prototype: tap
// resumes directly). The entry is resolved from the stored key;
// a gone site/config degrades to a notice.
func (s *shell) resumeCard(card cwCard) {
	s.setPlaybackInactive(false)
	s.home.resumeRequest++
	request, fromSearch := s.home.resumeRequest, s.search.open
	s.home.resumeTitle = strings.TrimSpace(card.Title)
	s.home.resumeNotice = ""
	if card.Kind == store.HistoryKindMedia {
		s.home.resumeTitle = ""
		s.resumeMediaCard(card, request, fromSearch)
		return
	}
	if card.VideoID == "" || card.EntryKey == "" {
		s.home.resumeNotice = "这条记录缺少原片源信息"
		return
	}
	go logging.Guard("resumeCard", func() {
		entry, err := s.svc.EntryByKey(card.ConfigID, card.EntryKey)
		var detail catalog.Detail
		message := ""
		switch {
		case errors.Is(err, store.ErrNotFound):
			message = "原片源已不可用"
		case err != nil:
			message = "原片源信息读取失败"
		default:
			detail, err = s.svc.Detail(context.Background(), card.ConfigID, entry, card.VideoID)
			if err != nil {
				message = detailErrorText(err)
			}
		}
		s.update(func() {
			if !s.canOpenResume(request, fromSearch) {
				return
			}
			if message != "" {
				s.home.resumeNotice = message
				if s.home.resumeTitle != "" {
					s.openDiscoveryDetail(hotCard{Title: card.Title, Cover: card.Pic})
				}
				return
			}
			lineIdx, epIdx, position := resumePlaybackSelection(detail, storeHistoryOf(card))
			if lineIdx >= len(detail.Sources) || epIdx >= len(detail.Sources[lineIdx].Episodes) {
				s.home.resumeNotice = "原片源没有可播剧集"
				if s.home.resumeTitle != "" {
					s.openDiscoveryDetail(hotCard{Title: card.Title, Cover: card.Pic})
				}
				return
			}
			p := &playerState{
				title: detail.Name, pic: detail.Pic, detail: detail,
				sources: []detailSource{{
					configID: card.ConfigID, entry: entry, videoID: card.VideoID, label: entry.Label(),
				}},
				lineIdx: lineIdx, epIdx: epIdx, fromTab: tabHome, startPos: position,
			}
			if p.title == "" {
				p.title = card.Title
			}
			s.launchPlayer(p)
			s.findResumeSources(p, card.Title)
		})
	})
}

// Find alternatives in the background while the saved source opens.
func (s *shell) findResumeSources(p *playerState, title string) {
	p.resumeLookupCancel = background(func(ctx context.Context) {
		s.svc.ResumeTitleSources(ctx, title, func(match app.TitleMatch) {
			s.update(func() {
				if s.player != p || p.closing || ctx.Err() != nil {
					return
				}
				for _, source := range p.sources {
					if source.configID == match.ConfigID && source.entry.Key() == match.Entry.Key() {
						return
					}
				}
				p.sources = append(p.sources, detailSource{
					configID: match.ConfigID, entry: match.Entry, videoID: string(match.Video.ID),
					label: match.Entry.Label(), latency: match.Latency,
				})
			})
		})
	})
}

func (s *shell) canOpenResume(request uint64, fromSearch bool) bool {
	return s.home.resumeRequest == request && s.tab == tabHome &&
		s.search.open == fromSearch && s.detail == nil && s.player == nil
}

func (s *shell) resumeMediaCard(card cwCard, request uint64, fromSearch bool) {
	if card.VideoID == "" || card.SiteKey == "" || card.MediaUser == "" {
		s.home.resumeNotice = "这条记录缺少原服务器或剧集信息"
		return
	}
	go logging.Guard("resumeMediaCard", func() {
		session, err := s.svc.MediaSessionForHistory(card.SiteKey, card.MediaUser)
		index := 0
		episodeName := card.EpisodeName
		if episodeName == "" {
			episodeName = card.Title
		}
		episodes := []catalog.Episode{{ID: card.VideoID, Name: episodeName}}
		if err == nil && card.EntryKey != "" {
			// The saved item can still play on its own if the series list has changed.
			if items, seriesErr := mediaserver.SeriesEpisodes(context.Background(), session, card.EntryKey); seriesErr == nil {
				list := mediaEpisodes(items)
				for i, item := range list {
					if item.ID == card.VideoID {
						episodes, index = list, i
						break
					}
				}
			}
		}
		s.update(func() {
			if !s.canOpenResume(request, fromSearch) {
				return
			}
			if err != nil {
				s.home.resumeNotice = mediaErrorText(err)
				return
			}
			s.openMediaPlayer(session, card.EntryKey, card.Title, episodes, index)
		})
	})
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
// no genre label). The detail page looks up playback sources after opening.
func (s *shell) hotCardView(c *ui.Context, card hotCard) {
	if posterCell(c, card).Clicked() {
		s.openDiscoveryDetail(card)
	}
}

// posterCell is the shared borderless poster cell （主页实时热门 /
// 片库豆瓣榜单）: rounded poster only, title + meta below on the
// background. The caller handles the tap.
func posterCell(c *ui.Context, card hotCard) ui.Element {
	col := ui.Column(c).Gap(4)
	col.Children(func() {
		posterImage(c, card.Cover, 300).FillWidth().AspectRatio(3.0 / 4.2).Radius(9)
		ui.Text(c, card.Title).FontSize(12).TextColor(colText).SingleLine().MaxLines(1)
		if card.Meta != "" {
			ui.Text(c, card.Meta).FontSize(10).TextColor(colMuted).SingleLine().MaxLines(1)
		}
	})
	return col
}
