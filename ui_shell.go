// The navigation shell: gradient backdrop, four tabs （主页 / 片库 /
// 直播 / 设置） over one window, page state kept in the shell struct
// so switching tabs never rebuilds a page (prototype: 返回回来源屏；
// the keyed page box also keeps each tab's scroll, as in MyGo's
// mobile example). Only 主页 is wired this round; the other three
// are titled placeholders.
package main

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
)

const (
	tabHome = iota
	tabLibrary
	tabLive
	tabSettings
)

type shell struct {
	win      *mygo.Window
	svc      *app.Service
	playback *playback.Service
	tab      int

	home     homeState
	library  libraryState
	live     liveState
	settings settingsState

	// Overlay pages over the tabs: detail (back returns to the
	// origin tab, whose state is untouched) and the player.
	detail *detailState
	player *playerState
}

func newShell(svc *app.Service, pb *playback.Service) *shell {
	return &shell{svc: svc, playback: pb}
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
	ui.Themed(c.Key("shell"), appTheme(c)).Fill().Background(ui.Transparent).Children(func() {
		ui.Box(c).Fill().LinearGradient(backdrop).TextColor(colText).Children(func() {
			// Overlay pages replace the tabs wholesale; the tab
			// states underneath stay alive for the return.
			if s.player != nil {
				s.playerView(c)
				return
			}
			if s.detail != nil {
				s.detailView(c)
				return
			}
			ui.Column(c).Fill().Children(func() {
				// Keyed by tab: each page keeps its own scroll and
				// element state across switches.
				ui.Box(c.Key(s.tab)).Grow(1).Basis(0).FillWidth().Children(func() {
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
				mobile.BottomBar(c, &s.tab, shellTabs...)
			})
		})
	})
}

// Tab icons: simple stroked paths in a 24x24 box, as in MyGo's mobile
// example (BarButton.Icon draws with ui.Painter).
func strokeIcon(draw func(p *ui.Path, r ui.Rect)) func(p *ui.Painter, r ui.Rect, color ui.Color) {
	return func(p *ui.Painter, r ui.Rect, color ui.Color) {
		var path ui.Path
		draw(&path, r)
		p.StrokePath(&path, 1.8, color)
	}
}

var shellTabs = []mobile.BarButton{
	{Label: "主页", Icon: strokeIcon(func(p *ui.Path, r ui.Rect) {
		// House: roof + walls.
		p.MoveTo(r.X+4, r.Y+11).LineTo(r.X+12, r.Y+4).LineTo(r.X+20, r.Y+11)
		p.MoveTo(r.X+6.5, r.Y+9.5).LineTo(r.X+6.5, r.Y+20).LineTo(r.X+17.5, r.Y+20).LineTo(r.X+17.5, r.Y+9.5)
	})},
	{Label: "片库", Icon: strokeIcon(func(p *ui.Path, r ui.Rect) {
		// Four poster squares.
		for _, o := range [][2]float32{{4, 4}, {13, 4}, {4, 13}, {13, 13}} {
			x, y := r.X+o[0], r.Y+o[1]
			p.MoveTo(x, y).LineTo(x+7, y).LineTo(x+7, y+7).LineTo(x, y+7).Close()
		}
	})},
	{Label: "直播", Icon: strokeIcon(func(p *ui.Path, r ui.Rect) {
		// Screen + play triangle.
		p.MoveTo(r.X+3, r.Y+5).LineTo(r.X+21, r.Y+5).LineTo(r.X+21, r.Y+19).LineTo(r.X+3, r.Y+19).Close()
		p.MoveTo(r.X+10.5, r.Y+9).LineTo(r.X+10.5, r.Y+15).LineTo(r.X+15.5, r.Y+12).Close()
	})},
	{Label: "设置", Icon: strokeIcon(func(p *ui.Path, r ui.Rect) {
		// Gear: hub circle + six spokes.
		p.Circle(r.X+12, r.Y+12, 3.2)
		p.MoveTo(r.X+12, r.Y+3.5).LineTo(r.X+12, r.Y+6.5)
		p.MoveTo(r.X+12, r.Y+17.5).LineTo(r.X+12, r.Y+20.5)
		p.MoveTo(r.X+3.5, r.Y+12).LineTo(r.X+6.5, r.Y+12)
		p.MoveTo(r.X+17.5, r.Y+12).LineTo(r.X+20.5, r.Y+12)
		p.MoveTo(r.X+6, r.Y+6).LineTo(r.X+8.2, r.Y+8.2)
		p.MoveTo(r.X+15.8, r.Y+15.8).LineTo(r.X+18, r.Y+18)
		p.MoveTo(r.X+18, r.Y+6).LineTo(r.X+15.8, r.Y+8.2)
		p.MoveTo(r.X+8.2, r.Y+15.8).LineTo(r.X+6, r.Y+18)
	})},
}

// background runs fn off the UI thread with a cancellable context
// derived from context.Background (page loads/searches).
func background(fn func(ctx context.Context)) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	go fn(ctx)
	return cancel
}
