// Page data and scroll positions live in the shell across navigation.
// The dock is a glass capsule of four icons plus a separate search circle.
package main

import (
	"context"
	"image"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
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
	win                                   *mygo.Window
	viewCtx                               atomic.Pointer[ui.Context]
	svc                                   *app.Service
	playback                              *playback.Service
	tab                                   int
	changed                               *ui.Signal[struct{}]
	pageAt                                *ui.Animated
	pageGoal                              *ui.Signal[int]
	pressScale                            [5]*ui.Animated
	portraitTabInd                        *ui.Animated
	detailTabInd                          *ui.Animated
	settingsOver                          *ui.Signal[bool]
	returnTab                             int
	dragOn, dragLocked                    bool
	dragBase                              int
	dragPage, dragX                       float32
	homeScroll, settingsScroll, panScroll *ui.ScrollState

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
	pip              pictureInPicture
	favoriteWrites   map[string]*detailFavoriteWrite
	skipWrites       skipMarkerWrites
	pendingDMEnabled atomic.Pointer[bool]

	share            shareState
	fetchSharePoster func(context.Context, string) (image.Image, error)
	copyShareImage   func([]byte) error
	shareFiles       func(mygo.ShareOptions) error
}

func newShell(a *app.App) *shell {
	sh := &shell{svc: a.Service, playback: a.Playback}
	sh.pip.separateLayer = runtime.GOOS == "ios"
	if a.TemporaryCredentials() {
		sh.credentialNotice = "系统安全存储暂时不可用。本次登录仅在应用运行期间有效，重启后需重新登录。"
	}
	a.Playback.SetSniffer(sh.sniffPage)
	return sh
}

// The model is shared with service callbacks. Notify the mounted page after
// a UI action or a posted result. Inputs, posters and playback progress have
// their own bindings so they don't remount the page on each change.
func (s *shell) refresh() {
	s.reconcileDock()
	// Remounting the transport bar cancels its active pointer. Coalesce
	// service, timeout and video metadata updates until release or cancel.
	if p := s.player; p != nil && p.seekDragging && p.player != nil && !p.closing &&
		!p.opening && !s.playbackInactive && !s.pip.active && !p.vp.Ended && p.vp.Error == "" {
		p.refreshAfterSeek = true
		return
	}
	if s.changed != nil {
		s.changed.Notify()
	}
}

func (s *shell) action(fn func()) func() {
	return func() {
		fn()
		s.refresh()
	}
}

func (s *shell) update(fn func()) {
	s.postUI(nil, fn)
}

func (s *shell) postUI(c *ui.Context, fn func()) {
	// Context.Post drops callbacks when the native window closes. Window.Update
	// can still run them without a current view while draining the quit queue.
	if c == nil && s.win != nil {
		s.win.Update(s.action(fn))
		return
	}
	// A mounted view (e.g. ui.Tester) still owns the model even without
	// a native window. Only a shell with no UI can apply results inline.
	if c == nil {
		c = s.viewCtx.Load()
	}
	if c != nil {
		c.Post(s.action(fn))
		return
	}
	fn()
}

func keepScroll(state **ui.ScrollState) *ui.ScrollState {
	if *state == nil {
		*state = ui.NewScrollState()
	}
	return *state
}

func (s *shell) view() {
	c := ui.Current()
	if s.win == nil {
		s.viewCtx.Store(c)
	}
	if !s.serversRead && s.svc != nil {
		s.serversRead = true
		s.loadMediaServers(&s.private)
	}
	s.prepareDockMotion()
	theme := appTheme()
	ui.Effect(func() { c.SetTheme(theme.WithPreferences(c.Preferences())) })
	s.changed = ui.NewSignal(struct{}{})
	// Grids and episode rows measure the usable width when built. A keyboard
	// changes the bottom inset only, so it needn't rebuild those rows.
	sideInsets := ui.NewMemo(func() float32 {
		in := c.SafeArea().Get()
		return in.Left + in.Right
	})
	ui.Overlay(func() {
		ui.Dynamic(func() {
			s.changed.Get()
			c.Size().Get()
			sideInsets.Get()
			c.Preferences()
			if s.player != nil {
				c.WindowHidden().Get()
				if s.player.fullscreen {
					c.SafeArea().Get()
				}
			} else if s.detail != nil {
				c.SafeArea().Get()
			}
			if s.canGoBack() {
				ui.Shortcut(0, ui.KeyBack, s.action(s.goBack))
				ui.Shortcut(0, ui.KeyEscape, s.action(s.goBack))
			}
			s.page()
			s.shareModal()
		})
		// Fade from the window color once, independent of data and inset
		// changes. Only the system launch screen draws the centered mark.
		if !s.canGoBack() {
			cover := ui.NewAnimated(1, ui.Animation{Duration: 180 * time.Millisecond})
			cover.Set(0)
			ui.Show(func() bool { return !cover.Settled() }, func() {
				ui.Box().PassThrough(true).Style(style.Position(style.Absolute),
					style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
					style.Background(colBG), ui.LiveOpacity(cover))
			})
		}
	})
}

// The window root is padded by the safe area. Paint the backdrop edge to
// edge in an overlay and inset the interactive parts.
func (s *shell) page() {
	c := ui.Current()
	page := ui.Column().Key("shell").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0), style.TextColor(colText))
	// The keyboard changes only the padding, keeping the focused input mounted.
	page.Style(style.Padding(func() style.Edges {
		in := c.SafeArea().Get()
		if s.player != nil {
			if s.pip.active && !s.pip.separateLayer {
				return style.Pad(0)
			}
			if s.player.wideStage(c) {
				return style.Pad(in.Top, 0, 0, 0)
			}
			return style.Pad(in.Top, 0, in.Bottom, 0)
		}
		return style.Pad(in.Top, in.Right, in.Bottom, in.Left)
	})).Draw(drawBackdrop)
	page.Children(func() {
		// Overlay pages replace the tabs wholesale; the tab
		// states underneath stay alive for the return.
		if s.player != nil {
			if s.pip.active && !s.pip.separateLayer {
				size := c.Size().Peek()
				ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colVideoBG)).Children(func() {
					if s.player.player != nil {
						playerVideo(s.player, size.Width, size.Height)
					}
				})
				return
			}
			s.playerView()
			return
		}
		if s.scan != nil {
			s.scanView()
			return
		}
		if s.detail != nil {
			s.detailView()
			return
		}
		if s.search.open {
			s.searchView()
			return
		}
		ui.Box().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
			ui.Show(func() bool { return s.settingsOver.Get() }, func() { s.settingsView() }, func() { s.tabPager() })
		})
		ui.Dynamic(s.dock)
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
	return s.share.open || s.player != nil || s.media != nil || s.scan != nil || s.detail != nil ||
		s.search.open || s.settings.sheet != setSheetNone ||
		s.settings.panOpen || s.live.importOpen || s.tab != tabHome
}

// goBack unwinds one level of UI, innermost first.
func (s *shell) goBack() {
	switch {
	case s.share.open:
		s.closeShareDialog()
	case s.player != nil:
		p := s.player
		switch {
		case p.locked:
			// Locked: back does nothing; the floating unlock button
			// is the way out.
		case p.panel != panelNone:
			if !p.fullscreen && p.portraitTab == portraitTabDanmaku {
				p.portraitTabSet = false
			}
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
	case s.detail != nil:
		s.closeDetail()
	case s.search.open:
		s.closeSearch()
	case s.settings.sheet == setSheetPanLogin:
		s.closePanLogin()
	case s.settings.sheet == setSheetUpdate:
		s.dismissUpdateSheet()
	case s.settings.aboutOpen:
		s.settings.aboutOpen = false
		s.settings.notice = ""
	case s.settings.panOpen:
		s.settings.panOpen = false
	case s.live.importOpen:
		s.live.importOpen = false
	case s.settings.sheet == setSheetImport:
		s.closeImport()
	case s.settings.sheet == setSheetImportLive:
		s.settings.sheet = setSheetLiveSources
	case s.settings.sheet == setSheetSources:
		s.closeSourcesSheet()
	case s.settings.sheet != setSheetNone:
		s.settings.sheet = setSheetNone
	case s.tab == tabPrivate && len(s.private.browse) > 1:
		s.private.backToParent()
	case s.settingsOver != nil && s.settingsOver.Peek():
		tab := tabHome
		if s.dockIndex(s.returnTab) >= 0 {
			tab = s.returnTab
		}
		s.settingsOver.Set(false)
		s.selectTab(tab)
	case s.tab != tabHome:
		s.selectTab(tabHome)
	}
}
