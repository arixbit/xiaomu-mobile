// The navigation shell: gradient backdrop, four tabs （主页 / 片库 /
// 直播 / 设置） over one window, page state kept in the shell struct
// so switching tabs never rebuilds a page (prototype: 返回回来源屏；
// the keyed page box also keeps each tab's scroll, as in MyGo's
// mobile example). The tab bar is the prototype's floating translucent
// capsule (self-drawn; mobile.BottomBar cannot take that shape).
package main

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
)

const (
	tabHome = iota
	tabLibrary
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

	home     homeState
	library  libraryState
	live     liveState
	settings settingsState
	search   searchState

	// Overlay pages over the tabs: detail (back returns to the
	// origin tab, whose state is untouched) and the player.
	detail *detailState
	player *playerState
	scan   *scanState
}

func newShell(svc *app.Service, pb *playback.Service) *shell {
	sh := &shell{svc: svc, playback: pb}
	pb.SetSniffer(sh.sniffPage)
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
	if s.player != nil && s.player.fullscreen {
		theme.Background = colVideoBG
	}
	c.SetTheme(theme)
	top, right, bottom, left := c.SafeArea()
	ui.Overlay(c, func() {
		page := ui.Column(c.Key("shell")).Absolute().Left(0).Right(0).Top(0).Bottom(0).TextColor(colText)
		switch {
		case s.player != nil && s.player.fullscreen:
			page.Background(colVideoBG)
		case s.player != nil:
			// The page still reaches the physical edges. The picture
			// itself starts under the status bar; only the gesture bar
			// stays clear of the scrolling page.
			page.Padding(0, 0, bottom, 0).Draw(drawBackdrop)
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
	_, _, bottom, _ := c.SafeArea()
	if bottom > 120 { // keyboard up
		return
	}
	if (s.tab == tabSettings && (s.settings.sheet != setSheetNone || s.settings.panOpen)) ||
		(s.tab == tabLive && s.live.importOpen) {
		return
	}
	// Live backdrop effects force Metal to redraw the whole frame.
	// Absolute edges are the window's, so the bar has to clear the
	// gesture area itself.
	bg, border := floatingChrome(c)
	bar := ui.Row(c).Absolute().Left(20).Right(20).Bottom(10+bottom).
		Background(bg).Border(1, border).Radius(999).
		Padding(5, 5).Gap(4).Role(ui.RoleTabList)
	bar.Children(func() {
		for i, t := range shellTabs {
			on := i == s.tab
			labelCol, iconCol := colMuted, colMuted
			item := ui.Column(c.Key(i)).Grow(1).Basis(0).AlignItems(ui.Center).
				Padding(4, 0, 3, 0).Gap(1).Radius(999).
				Role(ui.RoleTab).Label(t.label).Checked(on)
			if on {
				labelCol, iconCol = colAccentLt, colAccent
				item.Background(colAccentSft)
			}
			item.Children(func() {
				iconBox(c, 20, iconCol, t.icon)
				ui.Text(c, t.label).FontSize(10).TextColor(labelCol).
					TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, 0.35)).NoWrap()
			})
			if item.Clicked() && !on {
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
	{"直播", iconTV},
	{"设置", iconGear},
}

// background runs fn off the UI thread with a cancellable context
// derived from context.Background (page loads/searches).
func background(fn func(ctx context.Context)) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	go fn(ctx)
	return cancel
}

// canGoBack reports whether the system back key has somewhere to go.
func (s *shell) canGoBack() bool {
	return s.player != nil || s.scan != nil || s.detail != nil ||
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
	case s.scan != nil:
		s.closeScan()
	case s.detail != nil && s.detail.epsOpen:
		s.detail.epsOpen = false
	case s.detail != nil:
		s.closeDetail()
	case s.search.open:
		s.closeSearch()
	case s.settings.panOpen:
		s.settings.panOpen = false
	case s.live.importOpen:
		s.live.importOpen = false
	case s.settings.sheet != setSheetNone:
		s.settings.sheet = setSheetNone
	case s.tab != tabHome:
		s.tab = tabHome
	}
}
