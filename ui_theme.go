// Design tokens from the finalized mobile prototype
// (~/workspace/xiaomu/mobile-prototype/index.html + MOTION.md) and the
// desktop palette (xiaomu-desktop cmd/xiaomu/theme.go). Style A:
// Apple-native, Liquid Glass only on floating controls (tab bar,
// search, panels), content flat. The glass blur itself is not landed
// yet — floating surfaces use the prototype's translucent tints.
package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Palette (prototype :root + desktop darkBackdrop, verbatim values).
var (
	colBG          = ui.Hex("#0b1530")
	colText        = ui.Hex("#f4f6fb")
	colMuted       = ui.RGBA(206, 212, 228, 0.74)
	colFaint       = ui.RGBA(168, 176, 198, 0.56)
	colAccent      = ui.Hex("#FF5A40") // rgb(255,90,64)
	colAccentLt    = ui.RGB(255, 174, 154)
	colAccentSft   = ui.RGBA(255, 90, 64, 0.18)
	colGold        = ui.RGB(252, 206, 98)
	colOK          = ui.Hex("#3ecf8e")
	colLine        = ui.RGBA(255, 255, 255, 0.09)
	colFlat        = ui.Hex("#141a2e")
	colFlat2       = ui.Hex("#1a2138")
	colPlaceholder = ui.Hex("#1a2138")

	// Floating-control tints (prototype --glass-*; blur pending).
	colGlassPanel  = ui.RGBA(13, 17, 28, 0.84)
	colGlassSearch = ui.RGBA(9, 14, 28, 0.62)
	colGlassBorder = ui.RGBA(255, 255, 255, 0.13)
)

// backdrop is the ambient page gradient (prototype --ambient's linear
// part; desktop darkBackdrop stops verbatim).
var backdrop = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
	{Color: ui.Hex("#0b1530"), At: 0},
	{Color: ui.Hex("#1e2846"), At: 0.42},
	{Color: ui.Hex("#4d3047"), At: 0.76},
	{Color: ui.Hex("#1b1422"), At: 1},
}}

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
