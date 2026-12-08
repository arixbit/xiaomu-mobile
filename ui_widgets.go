// Shared prototype components: chips, option rows, the bottom
// sheet shell, the custom switch, form fields and the stroked SVG
// icons — one implementation per prototype class (.chip, .opt,
// .sheet, .switch, .field, .svgi) reused across pages.
package main

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// chip is the prototype .chip: flat pill, accent-soft when on.
// The caller handles the tap via the returned element's Clicked().
func chip(c *ui.Context, label string, on bool) ui.Element {
	bg, fg, brd := colFlat, colText, colLine
	if on {
		bg, fg, brd = colAccentSft, colAccentLt, colAccentBrd
	}
	// The frame carries the height. A Text given that height keeps its
	// glyphs on the top line and leaves the rest of the stroke empty.
	row := ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Background(bg).
		Border(1, brd).Radius(999).Padding(5, 12).MaxWidthPercent(100).Shrink(0)
	row.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(fg).SingleLine().MaxLines(1)
	})
	return row
}

// pageScroll takes the space left by the page header or other fixed controls.
func pageScroll(c *ui.Context) ui.Element {
	return ui.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0)
}

func backControl(c *ui.Context, label string) ui.Element {
	return ui.Text(c, "‹").FontSize(24).TextColor(colText).TextAlign(ui.Center).
		Size(40, 40).Padding(4, 0).Shrink(0).Background(colBackBtnBG).
		Border(1, colBackBtnBd).Radius(20).Role(ui.RoleButton).Label(label)
}

// optRow is the prototype .opt: a full-width option line with a
// bottom divider and an accent ✓ shown when selected. right is an
// optional muted note before the check ("" = none).
func optRow(c *ui.Context, label, right string, on bool) ui.Element {
	row := ui.Row(c).FillWidth().Padding(13, 4).Gap(8).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(colOptLine)
	row.Children(func() {
		ui.Text(c, label).FontSize(15).TextColor(colText).Grow(1).Basis(0).SingleLine().MaxLines(1)
		if right != "" {
			ui.Text(c, right).FontSize(12).TextColor(colMuted).Shrink(0)
		}
		ck := colAccent
		if !on {
			ck = ui.Transparent
		}
		ui.Text(c, "✓").FontSize(15).TextColor(ck).Shrink(0)
	})
	return row
}

// divider is a 1px hairline (menu-card row separators, .mi border).
func divider(c *ui.Context, col ui.Color) {
	ui.Box(c).FillWidth().Height(1).Background(col)
}

// sheetShell renders the prototype bottom sheet: dim mask, then a
// gradient panel pinned to the bottom with 32px top corners, a
// drag handle and a title row with ✕. body fills the scroll area.
// Tapping the mask or ✕ calls onClose.
func sheetShell(c *ui.Context, title string, onClose func(), body func()) {
	mask := ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Background(colMask)
	if mask.Clicked() {
		onClose()
	}
	sheet := ui.Column(c).Absolute().Left(0).Right(0).Bottom(0).MaxHeightPercent(82).
		LinearGradient(sheetGradient).Radius(32, 32, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(colSheetBrd).
		Padding(16, 16, 16, 16).Gap(10)
	sheet.Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Justify(ui.Center).Children(func() {
			ui.Box(c).Width(40).Height(5).Radius(3).Background(colHandle)
		})
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(16).Bold().TextColor(colText).Grow(1).Basis(0)
			if ui.Text(c, "✕").FontSize(18).TextColor(colMuted).Padding(2, 6).Clicked() {
				onClose()
			}
		})
		ui.Scroll(c).FillWidth().Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(body)
		})
	})
}

// switchControl is the prototype .switch: 46×27 capsule, 21px white
// knob, accent when on. Returns true when tapped (caller flips).
func switchControl(c *ui.Context, on bool) bool {
	bg := ui.RGBA(255, 255, 255, 0.12)
	if on {
		bg = colAccent
	}
	track := ui.Box(c).Width(46).Height(27).Radius(999).Background(bg).
		Border(1, ui.RGBA(255, 255, 255, 0.13)).Shrink(0)
	track.Children(func() {
		x := float32(2)
		if on {
			x = 21 // 2 + 19 travel (prototype translateX(19px))
		}
		ui.Box(c).Width(21).Height(21).Radius(999).Background(ui.RGB(255, 255, 255)).
			Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.4)).
			Absolute().Left(x).Top(2)
	})
	return track.Clicked()
}

// switchOptRow is a .opt line whose right side is a switch (the
// prototype settings sheet rows).
func switchOptRow(c *ui.Context, label string, on *bool, save func(bool)) {
	ui.Row(c).FillWidth().Padding(13, 4).Gap(8).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(colOptLine).Children(func() {
		ui.Text(c, label).FontSize(15).TextColor(colText).Grow(1).Basis(0)
		if switchControl(c, *on) {
			*on = !*on
			if save != nil {
				save(*on)
			}
		}
	})
}

// fieldLabel is the prototype .field label (12px muted, above).
func fieldLabel(c *ui.Context, label string) {
	ui.Text(c, label).FontSize(12).TextColor(colMuted)
}

// fieldInput styles a TextInput as the prototype .field input:
// flat2 fill, line border, radius 14, padding 12, 15px.
func fieldInput(c *ui.Context, value *string, placeholder string) ui.Element {
	return ui.TextInput(c, value).Placeholder(placeholder).FontSize(15).
		Background(colFlat2).Border(1, colLine).Radius(14).Padding(12, 12).FillWidth()
}

// accentButton is the prototype .btn (full-width accent pill).
func accentButton(c *ui.Context, label string) ui.Element {
	return ui.Text(c, label).FontSize(15).Bold().TextColor(ui.RGB(255, 255, 255)).
		Background(colAccent).Radius(999).Padding(13, 16).FillWidth().TextAlign(ui.Center)
}

// ghostButton is the prototype .btn.ghost (flat2 pill with border).
func ghostButton(c *ui.Context, label string) ui.Element {
	return ui.Text(c, label).FontSize(15).TextColor(colText).
		Background(colFlat2).Border(1, colLine).Radius(999).Padding(13, 16).FillWidth().TextAlign(ui.Center)
}

func toggleLabel(open bool) string {
	if open {
		return "收起 ›"
	}
	return "全部 ›"
}

func expandableChipStrip(c *ui.Context, open bool, height, padV float32, choices func()) {
	if open {
		ui.Row(c).FillWidth().Wrap().Gap(8).Padding(padV, 16, 0, 16).Children(choices)
		return
	}
	row := ui.ScrollHorizontal(c).FillWidth().Gap(8).Padding(padV, 16)
	if height > 0 {
		row.Height(height)
	}
	row.Children(choices)
}

func retryBlock(c *ui.Context, msg string, padV, padH float32, onRetry func()) {
	ui.Column(c).Padding(padV, padH).Gap(10).Children(func() {
		ui.Text(c, msg).FontSize(14).TextColor(colMuted)
		if ui.Button(c, "重试").Clicked() {
			onRetry()
		}
	})
}

func noticeBanner(c *ui.Context, msg string, mTop, mBottom float32) {
	if msg == "" {
		return
	}
	ui.Text(c, msg).FontSize(13).TextColor(colAccentLt).
		Background(colAccentSft).Radius(8).Padding(8, 12).Margin(mTop, 16, mBottom, 16)
}

type urlImportSheetOpts struct {
	title, label, placeholder, hint, errText string
	dst                                      *string
	busy, showScan, scanLive                 bool
	onClose, onSubmit                        func()
}

func (s *shell) urlImportSheet(c *ui.Context, o urlImportSheetOpts) {
	sheetShell(c, o.title, o.onClose, func() {
		fieldLabel(c, o.label)
		in := fieldInput(c, o.dst, o.placeholder)
		in.Keyboard(ui.KeyboardURL).ReturnKey(ui.ReturnGo)
		if ghostButton(c, "📋 从剪贴板粘贴").Clicked() {
			s.pasteInto(o.dst)
		}
		if o.showScan && ghostButton(c, "📷 扫码导入").Clicked() {
			s.openScan(o.scanLive)
		}
		btnLabel := "导入"
		if o.busy {
			btnLabel = "导入中…"
		}
		if accentButton(c, btnLabel).Clicked() || in.Submitted() {
			o.onSubmit()
		}
		if o.errText != "" {
			ui.Text(c, o.errText).FontSize(13).TextColor(colAccentLt)
		}
		ui.Text(c, o.hint).FontSize(12).TextColor(colMuted)
	})
}

// --- icons (prototype inline SVG, stroke 1.8, round caps/joins) ---

// iconDraw draws one stroked icon path into a 24×24 box scaled to r.
type iconDraw func(p *ui.Path, r ui.Rect)

// iconBox renders a stroked icon at the given size/color.
func iconBox(c *ui.Context, size float32, col ui.Color, draw iconDraw) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(paint *ui.Painter, r ui.Rect) {
		var path ui.Path
		path.Cap(ui.RoundCap).Join(ui.RoundJoin)
		draw(&path, r)
		paint.StrokePath(&path, 1.8*size/24, col)
	})
}

// iconFill renders a filled icon at the given size/color.
func iconFill(c *ui.Context, size float32, col ui.Color, draw iconDraw) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(paint *ui.Painter, r ui.Rect) {
		var path ui.Path
		draw(&path, r)
		paint.FillPath(&path, col)
	})
}

// pt maps a prototype SVG coordinate (24×24 viewBox) into r.
func pt(r ui.Rect, x, y float32) (float32, float32) {
	return r.X + x*r.W/24, r.Y + y*r.H/24
}

func pathPoly(p *ui.Path, r ui.Rect, closed bool, pts ...[2]float32) {
	if len(pts) == 0 {
		return
	}
	p.MoveTo(pt(r, pts[0][0], pts[0][1]))
	for _, xy := range pts[1:] {
		p.LineTo(pt(r, xy[0], xy[1]))
	}
	if closed {
		p.Close()
	}
}

func pathRect(p *ui.Path, r ui.Rect, x, y, w, h float32) {
	pathPoly(p, r, true, [2]float32{x, y}, [2]float32{x + w, y}, [2]float32{x + w, y + h}, [2]float32{x, y + h})
}

func pathSegs(p *ui.Path, r ui.Rect, segs ...[4]float32) {
	for _, s := range segs {
		p.MoveTo(pt(r, s[0], s[1]))
		p.LineTo(pt(r, s[2], s[3]))
	}
}

func pathQuad(p *ui.Path, r ui.Rect, cx, cy, x, y float32) {
	x1, y1 := pt(r, cx, cy)
	x2, y2 := pt(r, x, y)
	p.QuadTo(x1, y1, x2, y2)
}

func pathCube(p *ui.Path, r ui.Rect, c1x, c1y, c2x, c2y, ex, ey float32) {
	x1, y1 := pt(r, c1x, c1y)
	x2, y2 := pt(r, c2x, c2y)
	x3, y3 := pt(r, ex, ey)
	p.CubeTo(x1, y1, x2, y2, x3, y3)
}

func iconHome(p *ui.Path, r ui.Rect) {
	pathPoly(p, r, true, [2]float32{3, 11}, [2]float32{12, 3}, [2]float32{21, 11},
		[2]float32{21, 20}, [2]float32{15, 20}, [2]float32{15, 14}, [2]float32{9, 14}, [2]float32{9, 20}, [2]float32{3, 20})
}

func iconStackedPosters(p *ui.Path, r ui.Rect) {
	p.MoveTo(pt(r, 8, 3))
	p.LineTo(pt(r, 18, 3))
	pathQuad(p, r, 20, 3, 20, 5)
	p.LineTo(pt(r, 20, 17))

	p.MoveTo(pt(r, 6, 6))
	p.LineTo(pt(r, 14, 6))
	pathQuad(p, r, 16, 6, 16, 8)
	p.LineTo(pt(r, 16, 19))
	pathQuad(p, r, 16, 21, 14, 21)
	p.LineTo(pt(r, 6, 21))
	pathQuad(p, r, 4, 21, 4, 19)
	p.LineTo(pt(r, 4, 8))
	pathQuad(p, r, 4, 6, 6, 6)
	p.Close()

	pathPoly(p, r, true, [2]float32{9, 11}, [2]float32{13, 13.5}, [2]float32{9, 16})
}

func iconTV(p *ui.Path, r ui.Rect) {
	pathRect(p, r, 2.5, 6, 19, 13)
	pathPoly(p, r, false, [2]float32{8.5, 3}, [2]float32{12, 6}, [2]float32{15.5, 3})
	pathPoly(p, r, true, [2]float32{10, 9.8}, [2]float32{10, 14.2}, [2]float32{13.8, 12})
}

func iconGear(p *ui.Path, r ui.Rect) {
	cx, cy := pt(r, 12, 12)
	p.Circle(cx, cy, 3*r.W/24)
	const teeth = 8
	for i := 0; i < teeth*4; i++ {
		a := float64(i) * math.Pi / (teeth * 2)
		rad := float32(7.4)
		if i%4 == 1 || i%4 == 2 {
			rad = 9.2
		}
		x, y := pt(r, 12+rad*float32(math.Cos(a)), 12+rad*float32(math.Sin(a)))
		if i == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	p.Close()
}

func iconSearch(p *ui.Path, r ui.Rect) {
	cx, cy := pt(r, 11, 11)
	p.Circle(cx, cy, 7*r.W/24)
	pathSegs(p, r, [4]float32{21, 21, 16.5, 16.5})
}

func iconLayers(p *ui.Path, r ui.Rect) {
	pathPoly(p, r, true, [2]float32{12, 3}, [2]float32{21, 8}, [2]float32{12, 13}, [2]float32{3, 8})
	pathPoly(p, r, false, [2]float32{3, 13}, [2]float32{12, 18}, [2]float32{21, 13})
}

func iconCloud(p *ui.Path, r ui.Rect) {
	pathPoly(p, r, false, [2]float32{17.5, 19}, [2]float32{9, 19})
	pathCube(p, r, 5.1, 19, 2, 15.9, 2, 12)
	pathCube(p, r, 2, 8.1, 5.1, 5, 9, 5)
	pathCube(p, r, 12.6, 5, 15.3, 7.1, 15.71, 10)
	p.LineTo(pt(r, 17.5, 10))
	pathCube(p, r, 20, 10, 22, 12, 22, 14.5)
	pathCube(p, r, 22, 17, 20, 19, 17.5, 19)
	p.Close()
}

func iconSliders(p *ui.Path, r ui.Rect) {
	pathSegs(p, r, [4]float32{4, 7, 14, 7}, [4]float32{4, 17, 8, 17}, [4]float32{14, 17, 20, 17})
	for _, c := range [][2]float32{{17, 7}, {11, 17}} {
		cx, cy := pt(r, c[0], c[1])
		p.Circle(cx, cy, 2.2*r.W/24)
	}
}

func iconRefresh(p *ui.Path, r ui.Rect) {
	p.MoveTo(pt(r, 21, 12))
	pathCube(p, r, 21, 17, 17, 21, 12, 21)
	pathCube(p, r, 7, 21, 3, 17, 3, 12)
	pathCube(p, r, 3, 7, 7, 3, 12, 3)
	pathCube(p, r, 14.8, 3, 17.2, 4, 18.4, 5.6)
	pathPoly(p, r, false, [2]float32{21, 3}, [2]float32{21, 9}, [2]float32{15, 9})
}

func iconInfo(p *ui.Path, r ui.Rect) {
	cx, cy := pt(r, 12, 12)
	p.Circle(cx, cy, 9*r.W/24)
	pathSegs(p, r, [4]float32{12, 11, 12, 16}, [4]float32{12, 8, 12, 8.01})
}

// Player glyphs (24×24 view box).

func iconPlay(p *ui.Path, r ui.Rect) {
	pathPoly(p, r, true, [2]float32{7, 4.5}, [2]float32{7, 19.5}, [2]float32{20, 12})
}

func iconPause(p *ui.Path, r ui.Rect) {
	pathRect(p, r, 6, 4.5, 4, 15)
	pathRect(p, r, 14, 4.5, 4, 15)
}

func iconPrev(p *ui.Path, r ui.Rect) {
	pathRect(p, r, 6, 5, 2.4, 14)
	pathPoly(p, r, true, [2]float32{20, 5.5}, [2]float32{20, 18.5}, [2]float32{9.5, 12})
}

func iconNext(p *ui.Path, r ui.Rect) {
	pathRect(p, r, 15.6, 5, 2.4, 14)
	pathPoly(p, r, true, [2]float32{4, 5.5}, [2]float32{4, 18.5}, [2]float32{14.5, 12})
}

func iconFullscreen(p *ui.Path, r ui.Rect) {
	pathSegs(p, r,
		[4]float32{4, 9, 4, 4}, [4]float32{4, 4, 9, 4},
		[4]float32{20, 9, 20, 4}, [4]float32{20, 4, 15, 4},
		[4]float32{4, 15, 4, 20}, [4]float32{4, 20, 9, 20},
		[4]float32{20, 15, 20, 20}, [4]float32{20, 20, 15, 20},
	)
}

func iconDanmaku(p *ui.Path, r ui.Rect) {
	pathRect(p, r, 3, 5, 18, 14)
	pathSegs(p, r, [4]float32{7, 10, 13, 10}, [4]float32{7, 14, 17, 14})
}

func iconMore(p *ui.Path, r ui.Rect) {
	for _, x := range []float32{5, 12, 19} {
		cx, cy := pt(r, x, 12)
		p.Circle(cx, cy, 1.8*r.W/24)
	}
}

func iconStar(p *ui.Path, r ui.Rect) {
	pathPoly(p, r, true,
		[2]float32{12, 3.5}, [2]float32{14.6, 8.8}, [2]float32{20.5, 9.7},
		[2]float32{16.2, 13.8}, [2]float32{17.2, 19.6}, [2]float32{12, 16.9},
		[2]float32{6.8, 19.6}, [2]float32{7.8, 13.8}, [2]float32{3.5, 9.7}, [2]float32{9.4, 8.8},
	)
}
