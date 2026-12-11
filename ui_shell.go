// The navigation shell: gradient backdrop, four tabs （主页 / 片库 /
// 直播 / 设置） over one window, page state kept in the shell struct
// so switching tabs never rebuilds a page (prototype: 返回回来源屏；
// the keyed page box also keeps each tab's scroll, as in MyGo's
// mobile example). The tab bar is the prototype's floating glass
// capsule (self-drawn; mobile.BottomBar cannot take that shape).
package main

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
)

const (
	tabHome = iota
	tabLibrary
	tabPrivate
	tabLive
	tabSettings
)

// Bottom padding lets the last item scroll clear of the floating tab bar.
const tabPageBottomPadding = 96

type shell struct {
	win      *mygo.Window
	svc      *app.Service
	playback *playback.Service
	tab      int

	home        homeState
	library     libraryState
	live        liveState
	settings    settingsState
	search      searchState
	private     mediaState
	serversRead bool

	credentialNotice string

	// Overlay pages over the tabs: detail (back returns to the
	// origin tab, whose state is untouched) and the player.
	detail *detailState
	player *playerState
	scan   *scanState
	media  *mediaState

	playbackInactive bool
	favoriteWrites   map[string]*detailFavoriteWrite
}

func newShell(a *app.App) *shell {
	sh := &shell{svc: a.Service, playback: a.Playback}
	if a.TemporaryCredentials() {
		sh.credentialNotice = "系统安全存储暂时不可用。本次登录仅在应用运行期间有效，重启后需重新登录。"
	}
	a.Playback.SetSniffer(sh.sniffPage)
	return sh
}

// update runs fn on the UI thread and rebuilds (mygo Window.Update).
// Safe before the window exists: the state change still applies and
// the first frame picks it up.
func (s *shell) update(fn func()) {
	if s.win == nil {
		fn()
		return
	}
	s.win.Update(fn)
}

func (s *shell) view(c *ui.Context) {
	if !s.serversRead && s.svc != nil {
		s.serversRead = true
		s.loadMediaServers(&s.private)
	}
	// Android's system back arrives as KeyEscape then KeyBack; take it
	// only when there is somewhere to go back to, so at the root the
	// system still exits the app.
	if s.canGoBack() && (c.Shortcut(0, ui.KeyBack) || c.Shortcut(0, ui.KeyEscape)) {
		s.goBack()
	}
	// The window root is padded by the safe area. Pages draw in an
	// overlay so their surfaces reach the physical edges; controls
	// stay inside the padding applied below.
	theme := appTheme(c)
	c.SetTheme(theme)
	top, right, bottom, left := c.SafeArea()
	ui.Overlay(c, func() {
		page := ui.Column(c.Key("shell")).Absolute().Left(0).Right(0).Top(0).Bottom(0).TextColor(colText)
		switch {
		case s.player != nil && s.player.fullscreen:
			// The picture starts under the status inset. That strip keeps
			// the page gradient; the stage itself stays black.
			page.Padding(top, 0, 0, 0).Draw(drawBackdrop)
		case s.player != nil:
			// Same top strip. The gesture inset stays clear of the page.
			page.Padding(top, 0, bottom, 0).Draw(drawBackdrop)
		default:
			page.Padding(top, right, bottom, left).Draw(drawBackdrop)
		}
		page.Children(func() {
			// Overlay pages replace the tabs wholesale; the tab
			// states underneath stay alive for the return.
			if s.player != nil {
				s.playerView(c)
				return
			}
			if s.scan != nil {
				s.scanView(c)
				return
			}
			if s.detail != nil {
				s.detailView(c)
				return
			}
			if s.search.open {
				s.searchView(c)
				return
			}
			// Keyed by tab: each page keeps its own scroll and
			// element state across switches.
			ui.Box(c.Key(s.tab)).FillWidth().Grow(1).Basis(0).MinHeight(0).Clip().Children(func() {
				switch s.tab {
				case tabLibrary:
					s.libraryView(c)
				case tabPrivate:
					s.privateLibrary(c, &s.private)
				case tabLive:
					s.liveView(c)
				case tabSettings:
					s.settingsView(c)
				default:
					s.homeView(c)
				}
			})
			s.tabBar(c)
		})
	})
}

func (s *shell) tabBar(c *ui.Context) {
	_, right, bottom, left := c.SafeArea()
	if bottom > 120 { // keyboard up
		return
	}
	if (s.tab == tabSettings && (s.settings.sheet != setSheetNone || s.settings.panOpen || s.media != nil)) ||
		(s.tab == tabLive && s.live.importOpen) {
		return
	}
	// Absolute edges are the window's, so the bar has to clear the
	// gesture area itself.
	hasPrivate := len(s.private.servers) > 0
	bar := ui.Row(c).Absolute().Left(max(20, left)).Right(max(20, right)).Bottom(10+bottom).
		Radius(999).
		Padding(5, 5).Gap(4).Role(ui.RoleTabList)
	liquidGlassChrome(c, bar).Children(func() {
		for i, t := range shellTabs {
			if i == tabPrivate && !hasPrivate {
				continue
			}
			on := i == s.tab
			labelCol, iconCol := colMuted, colMuted
			item := ui.Column(c.Key(i)).Grow(1).Basis(0).AlignItems(ui.Center).
				Padding(4, 0, 3, 0).Gap(1).Radius(999).
				Role(ui.RoleTab).Label(t.label).Checked(on)
			if hasPrivate {
				item.MinHeight(44).Justify(ui.Center)
			}
			if on {
				labelCol, iconCol = colAccentLt, colAccent
				item.Background(colAccentSft)
			}
			item.Children(func() {
				iconBox(c, 20, iconCol, t.icon)
				ui.Text(c, t.label).FontSize(10).TextColor(labelCol).
					TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, 0.35)).NoWrap()
			})
			if item.Clicked() {
				if s.tab == tabHome && i != tabHome {
					s.home.resumeRequest++
				}
				s.tab = i
			}
		}
	})
}

type shellTab struct {
	label string
	icon  iconDraw
}

// Tab icons share a 24×24 view box and a 1.8 stroke.
var shellTabs = []shellTab{
	{"主页", iconHome},
	{"片库", iconStackedPosters},
	{"媒体库", iconLayers},
	{"直播", iconTV},
	{"设置", iconGear},
}

// background runs fn off the UI thread with a cancellable context
// derived from context.Background (page loads/searches).
func background(fn func(ctx context.Context)) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	go logging.Guard("background", func() { fn(ctx) })
	return cancel
}

// canGoBack reports whether the system back key has somewhere to go.
func (s *shell) canGoBack() bool {
	return s.player != nil || s.media != nil || s.scan != nil || s.detail != nil ||
		s.search.open || s.settings.sheet != setSheetNone ||
		s.settings.panOpen || s.live.importOpen || s.tab != tabHome
}

// goBack unwinds one level of UI, innermost first.
func (s *shell) goBack() {
	switch {
	case s.player != nil:
		p := s.player
		switch {
		case p.locked:
			// Locked: back does nothing; the floating unlock button
			// is the way out.
		case p.panel != panelNone:
			p.panel = panelNone
		case p.fullscreen:
			s.exitFullscreen(p)
		default:
			s.closePlayer()
		}
	case s.media != nil:
		s.mediaBack()
	case s.scan != nil:
		s.closeScan()
	case s.detail != nil && s.detail.epsOpen:
		s.detail.epsOpen = false
	case s.detail != nil:
		s.closeDetail()
	case s.search.open:
		s.closeSearch()
	case s.settings.sheet == setSheetPanLogin:
		s.closePanLogin()
	case s.settings.sheet == setSheetUpdate:
		s.dismissUpdateSheet()
	case s.settings.panOpen:
		s.settings.panOpen = false
	case s.live.importOpen:
		s.live.importOpen = false
	case s.settings.sheet == setSheetImportLive:
		s.settings.sheet = setSheetLiveSources
	case s.settings.sheet != setSheetNone:
		s.settings.sheet = setSheetNone
	case s.tab == tabPrivate && len(s.private.browse) > 1:
		s.private.backToParent()
	case s.tab != tabHome:
		s.tab = tabHome
	}
}
