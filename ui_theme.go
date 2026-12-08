// Design tokens from the finalized mobile prototype
// (~/workspace/xiaomu/mobile-prototype/index.html + MOTION.md) and the
// desktop palette (xiaomu-desktop cmd/xiaomu/theme.go). Style A:
// Apple-native floating controls with translucent tints.
package main

import (
	"image"
	"image/color"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

const appBackground = "#0b1530"

// Palette (prototype :root + desktop darkBackdrop, verbatim values).
var (
	colBG          = ui.Hex(appBackground)
	colDetailBG    = ui.Hex("#241b2a")
	colText        = ui.Hex("#f4f6fb")
	colMuted       = ui.RGBA(206, 212, 228, 0.74)
	colFaint       = ui.RGBA(168, 176, 198, 0.56)
	colAccent      = ui.Hex("#FF5A40") // rgb(255,90,64)
	colAccentLt    = ui.RGB(255, 174, 154)
	colAccentSft   = ui.RGBA(255, 90, 64, 0.18)
	colAccentBrd   = ui.RGBA(255, 90, 64, 0.45) // .chip.on / .ep.on border
	colGold        = ui.RGB(252, 206, 98)
	colGoldBrd     = ui.RGBA(252, 206, 98, 0.35) // .poster .badge border
	colBadgeBG     = ui.RGBA(13, 17, 28, 0.78)   // .poster .badge bg
	colOK          = ui.Hex("#3ecf8e")
	colLine        = ui.RGBA(255, 255, 255, 0.09)
	colLineSoft    = ui.RGBA(255, 255, 255, 0.07) // --flat-brd, row dividers
	colOptLine     = ui.RGBA(255, 255, 255, 0.10) // .opt border-bottom
	colFlat        = ui.Hex("#141a2e")
	colFlat2       = ui.Hex("#1a2138")
	colPlaceholder = ui.Hex("#1a2138")
	colSyn         = ui.Hex("#d6dbe8") // .dsyn

	// Floating-control tints (prototype --glass-*).
	colGlassPanel  = ui.RGBA(13, 17, 28, 0.84)
	colGlassSearch = ui.RGBA(9, 14, 28, 0.62)
	colGlassBorder = ui.RGBA(255, 255, 255, 0.13)
	colGlassBrd12  = ui.RGBA(255, 255, 255, 0.12) // --glass-brd (tabbar)
	colGlassHi     = ui.RGBA(255, 255, 255, 0.38) // --glass-hi top inset

	// Sheet / mask / detail-header tints (prototype .sheet/.mask/.dhead).
	colMask      = ui.RGBA(4, 4, 12, 0.38)
	colSheetTop  = ui.RGB(24, 30, 48)
	colSheetBot  = ui.RGB(13, 17, 28)
	colSheetBrd  = ui.RGBA(255, 255, 255, 0.16)
	colHandle    = ui.RGBA(255, 255, 255, 0.50)
	colBackBtnBG = ui.RGBA(10, 14, 26, 0.42)
	colBackBtnBd = ui.RGBA(255, 255, 255, 0.16)
	colTextSh    = ui.RGBA(0, 0, 0, 0.40)

	// Player stage radial (prototype .stage) + bar gradients.
	colVideoBG       = ui.RGB(0, 0, 0)
	colPlayerControl = ui.RGBA(13, 17, 28, 0.45)
	colStageIn       = ui.Hex("#2c3a66")
	colStageOut      = ui.Hex("#0b1530")
	colBarShade      = ui.RGBA(0, 0, 0, 0.45)
	colBarShade2     = ui.RGBA(0, 0, 0, 0.50)
)

func floatingChrome(c *ui.Context) (bg, border ui.Color) {
	prefs := c.Preferences()
	bg, border = colGlassSearch, colGlassBorder
	if prefs.ReduceTransparency {
		bg = colFlat
	}
	if prefs.HighContrast {
		border = colGlassHi
	}
	return bg, border
}

func liquidGlassChrome(c *ui.Context, e ui.Element) ui.Element {
	bg, border := floatingChrome(c)
	e = e.Border(1, border)
	if c.Preferences().ReduceTransparency {
		return e.Background(bg)
	}
	return e.Material(glass.Glass{})
}

// sheetGradient is the bottom-sheet background (prototype .sheet).
var sheetGradient = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
	{Color: colSheetTop, At: 0},
	{Color: colSheetBot, At: 1},
}}

// stageGradient is the portrait stage background (prototype .stage:
// radial 120% 90% at 50% 30%, #2c3a66 → #0b1530 72%).
var stageGradient = ui.RadialGradient{
	Center: ui.Point{X: 0.5, Y: 0.3},
	Stops: []ui.GradientStop{
		{Color: colStageIn, At: 0},
		{Color: colStageOut, At: 0.72},
	},
}

// Player control-bar gradients (prototype .p-top / .p-bot).
var (
	topBarGradient = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: colBarShade, At: 0},
		{Color: ui.Transparent, At: 1},
	}}
	botBarGradient = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: ui.Transparent, At: 0},
		{Color: colBarShade2, At: 1},
	}}
)

// The ambient gradient varies only vertically. Sample it once so a scroll
// frame can use a texture instead of evaluating the stops for every pixel.
var backdropStops = [...]ui.GradientStop{
	{Color: colBG, At: 0},
	{Color: ui.Hex("#1e2846"), At: 0.42},
	{Color: ui.Hex("#4d3047"), At: 0.76},
	{Color: ui.Hex("#1b1422"), At: 1},
}

// backdropColor is the page gradient at at, 0 at the top and 1 at the bottom.
func backdropColor(at float32) ui.Color {
	if at <= 0 {
		return backdropStops[0].Color
	}
	if at >= 1 {
		return backdropStops[len(backdropStops)-1].Color
	}
	i := 0
	for i+1 < len(backdropStops) && at > backdropStops[i+1].At {
		i++
	}
	from, to := backdropStops[i], backdropStops[i+1]
	return from.Color.Mix(to.Color, (at-from.At)/(to.At-from.At))
}

var backdrop = func() *ui.Bitmap {
	const height = 512
	img := image.NewRGBA(image.Rect(0, 0, 1, height))
	for y := range height {
		c := backdropColor(float32(y) / (height - 1))
		img.SetRGBA(0, y, color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A})
	}
	return ui.NewBitmap(img)
}()

func drawBackdrop(p *ui.Painter, r ui.Rect) {
	p.Image(backdrop, r, ui.FillBox)
}

// Motion tokens (MOTION.md §一). Durations only for now; the eased
// transitions land with the animation pass.
const (
	durMicro = 120 * time.Millisecond // --dur-1: press, selection, focus
	durSmall = 200 * time.Millisecond // --dur-2: small in/out, all exits
	durLarge = 320 * time.Millisecond // --dur-3: page switches, sheets
	durXL    = 420 * time.Millisecond // --dur-4: reserved, largest changes

	distS float32 = 6  // --dist-s
	distM float32 = 14 // --dist-m
	distL float32 = 28 // --dist-l
)

// appTheme is Xiaomu's always-dark cinema theme, mirroring the
// desktop's appDarkTheme: DarkTheme + brand accent, with the
// prototype's text/surface colors so ui/mobile bars (BottomBar reads
// theme Surface/Accent/TextMuted) match the prototype.
func appTheme(c *ui.Context) *ui.Theme {
	th := ui.DarkTheme()
	th.Background = colBG
	th.Surface = colGlassPanel
	th.SurfaceHover = colFlat2
	th.SurfacePressed = colFlat2
	th.Border = colGlassBorder
	th.Text = colText
	th.TextMuted = colMuted
	th.Accent = colAccent
	th.AccentHover = ui.RGB(255, 106, 80)
	th.AccentPressed = colAccent
	th.AccentText = ui.RGB(255, 255, 255)
	th.InactiveAccent = colAccent
	th.Success = colOK
	if c != nil {
		th = th.WithPreferences(c.Preferences())
	}
	return th
}
