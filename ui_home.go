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

	"github.com/egoist/mygo/style"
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
	s.loadContinueWatchingWithCtx(nil)
}

func (s *shell) loadContinueWatchingWithCtx(c *ui.Context) {
	if s.svc == nil {
		return
	}
	s.home.cwRead++
	read := s.home.cwRead
	go logging.Guard("loadContinueWatching", func() {
		items, err := s.svc.ContinueWatching(0)
		cards := cwCards(items)
		s.postUI(c, func() {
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

func (s *shell) homeView() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		s.homeHeader()
		s.showResumeNotice()
		pageScroll().TrackScroll(keepScroll(&s.homeScroll)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, tabPageBottomPadding, 0)).Children(func() {
				s.homeSections()
			})
		})
	})
}

func (s *shell) showResumeNotice() {
	if s.home.resumeNotice == "" {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(6), style.Background(colAccentSft), style.Radius(8), style.Padding(8, 12), style.Margin(8, 16, 0, 16)).Children(func() {
		ui.Text(s.home.resumeNotice).Style(style.FontSize(13), style.TextColor(colAccentLt))
		if s.home.resumeTitle != "" {
			ui.Button("搜索同名影片").OnClick(s.action(func() {
				title := s.home.resumeTitle
				s.home.resumeNotice, s.home.resumeTitle = "", ""
				s.searchTitle(title)
			}))
		}
	})
}

// homeHeader is the logo and name. Search lives on the dock. The gear
// appears only after a media server takes the settings tab.
func (s *shell) homeHeader() {
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 16), style.Gap(10), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.Gap(7), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			if src := logoImage(); src != nil {
				ui.Image(func() ui.ImageSource { return src }).Style(style.Width(26), style.Height(26), style.Radius(6), style.NoShrink(true))
			}
			ui.Text("小幕").Style(style.FontSize(19), style.FontWeight(style.Bold), style.LetterSpacing(1.1), style.TextColor(colText), style.NoShrink(true))
		})
		if len(s.private.servers) > 0 {
			ui.Box().Style(style.Grow(1), style.Basis(0))
			s.headerGear()
		}
	})
}

func (s *shell) homeSections() {
	if showContinueSection(s.home.cw) {
		sectionTitle("继续观看")
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Gap(10), style.Padding(4, 16, 4, 16)).Children(func() {
			for _, card := range s.home.cw {
				s.cwCardView(card)
			}
		})
	}
	sectionTitle("实时热门")
	switch {
	case s.home.hotLoading && len(s.home.hot) == 0:
		skelPosterGrid()
	case s.home.hotErr != "":
		s.retryBlock(s.home.hotErr, 12, 16, s.loadHot)
	case len(s.home.hot) == 0:
		ui.Text("暂时没有热门内容").Style(style.FontSize(14), style.TextColor(colMuted), style.Padding(12, 16))
	default:
		posterGrid().Children(func() {
			for _, card := range s.home.hot {
				s.hotCardView(card)
			}
		})
	}
}

const posterGridGutter, posterGridGap = 16, 10

func posterGridColumns() int {
	c := ui.Current()
	const maxPosterWidth = 125
	width := c.Size().Peek().Width
	insets := c.SafeArea().Peek()
	right, left := insets.Right, insets.Left
	available := width - left - right - 2*posterGridGutter
	return max(4, int(math.Ceil(float64(available+posterGridGap)/(maxPosterWidth+posterGridGap))))
}

func posterGrid() ui.Element {
	return ui.Box().Style(style.Columns(style.Repeat(posterGridColumns(), style.Fr(1))), style.Gap(posterGridGap), style.Padding(10, posterGridGutter), style.Width(style.Fill))
}

func sectionTitle(title string) {
	ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(colText), style.Padding(16, 16, 4, 16))
}

// cwCardView: top-bottom card sized so 2.5 show per row — 16:9 still,
// title, episode, progress bar below (prototype final rules).
func (s *shell) cwCardView(card cwCard) {
	c := ui.Current()
	width := c.Size().Peek().Width
	insets := c.SafeArea().Peek()
	right, left := insets.Right, insets.Left
	w := (width-left-right-16)/2.5 - 10
	if w < 110 {
		w = 110
	}
	if w > 200 {
		w = 200
	}
	col := ui.Column().Style(style.Width(w), style.NoShrink(true), style.Gap(4))
	col.Children(func() {
		s.resumeArtwork(card).Style(style.Width(w), style.Height(w*9/16), style.Radius(9), style.Background(colPlaceholder))
		ui.Text(card.Title).Style(style.FontSize(13), style.TextColor(colText), style.SingleLine(true), style.MaxLines(1))
		if card.Episode != "" {
			ui.Text(card.Episode).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
		}
		if source := s.resumeMediaSource(card); source != "" {
			ui.Text(source).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
		}
		progressBar(card.Progress)
	})
	col.OnClick(s.action(func() {
		s.resumeCard(card)
	}))
}

func (s *shell) resumeArtwork(card cwCard) *ui.ImageElement {
	// A saved exit frame is the still. Covers and server artwork fill cards that have none.
	if card.Frame != nil {
		return posterImageFit("", "", 450, ui.Contain, card.Frame, nil)
	}
	if card.Kind == store.HistoryKindMedia && s.svc != nil {
		key := fmt.Sprintf("resume:%s:%s:%s", card.SiteKey, card.MediaUser, card.VideoID)
		return posterImageFit(key, key, 450, ui.Contain, nil, func() (ui.ImageSource, error) {
			if session, err := s.svc.MediaSessionForHistory(card.SiteKey, card.MediaUser); err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				targets := [][2]string{{card.VideoID, "Thumb"}, {card.VideoID, "Backdrop/0"}}
				if card.EntryKey != "" && card.EntryKey != card.VideoID {
					targets = append(targets, [2]string{card.EntryKey, "Thumb"}, [2]string{card.EntryKey, "Backdrop/0"})
				}
				targets = append(targets, [2]string{card.VideoID, "Primary"})
				for _, target := range targets {
					rawURL := strings.TrimRight(session.BaseURL, "/") + "/Items/" + url.PathEscape(target[0]) + "/Images/" + target[1] + "?maxWidth=450&quality=80"
					data, err := mediaserver.Artwork(ctx, session, rawURL, posterBodyLimit)
					if err == nil {
						if image, err := decodePoster(data, 450); err == nil {
							return image, nil
						}
					}
				}
			}
			return nil, nil
		})
	}
	return posterImageFit(card.Pic, card.Pic, 450, ui.Contain, nil, nil)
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
		health := s.svc.SourceHealthMap()
		prefEntry, prefLine, _ := s.svc.PreferredSource(title)
		now := time.Now()
		s.svc.ResumeTitleSources(ctx, title, func(match app.TitleMatch) {
			ek := safeEntryKey(match.Entry)
			h := health[ek]
			degraded := app.IsSourceDegraded(h, now)
			preferred := !degraded && prefEntry != "" && prefEntry == ek
			pLine := ""
			if preferred {
				pLine = prefLine
			}
			s.update(func() {
				if s.player != p || p.closing || ctx.Err() != nil {
					return
				}
				for _, source := range p.sources {
					if source.configID == match.ConfigID && safeEntryKey(source.entry) == ek {
						return
					}
				}
				p.sources = append(p.sources, detailSource{
					configID: match.ConfigID, entry: match.Entry, videoID: string(match.Video.ID),
					label: match.Entry.Label(), latency: match.Latency,
					degraded: degraded, consecutiveFailures: h.ConsecutiveFailures,
					preferred: preferred, preferredLine: pLine,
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
func progressBar(frac float64) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(3), style.Radius(2), style.Background(style.RGBA(255, 255, 255, 0.12)), style.Overflow(style.Clip)).Children(func() {
		if frac > 0 {
			ui.Box().Style(style.Grow(float32(frac)), style.Basis(0), style.Height(3), style.Background(colAccent))
		}
		if frac < 1 {
			ui.Box().Style(style.Grow(float32(1-frac)), style.Basis(0), style.Height(3))
		}
	})
}

// hotCardView: borderless rounded poster, title + meta below on the
// background (prototype poster rules: no border/shadow/card backing,
// no genre label). The detail page looks up playback sources after opening.
func (s *shell) hotCardView(card hotCard) {
	posterCell(card).OnClick(s.action(func() {
		s.openDiscoveryDetail(card)
	}))
}

// posterCell is the shared borderless poster cell （主页实时热门 /
// 片库豆瓣榜单）: rounded poster only, title + meta below on the
// background. The caller handles the tap.
func posterCell(card hotCard) ui.Element {
	col := ui.Column().Style(style.Gap(4))
	col.Children(func() {
		thumbnailPosterImage(card.Cover, card.Thumb, 300).Style(style.Width(style.Fill), style.AspectRatio(3.0/4.2), style.Radius(9))
		ui.Text(card.Title).Style(style.FontSize(12), style.TextColor(colText), style.SingleLine(true), style.MaxLines(1))
		if card.Meta != "" {
			ui.Text(card.Meta).Style(style.FontSize(10), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
		}
	})
	return col
}
