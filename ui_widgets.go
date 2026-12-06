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

func iconHome(p *ui.Path, r ui.Rect) {
	// M3 11l9-8 9 8v9a1 1 0 0 1-1 1h-5v-6h-6v6H4a1 1 0 0 1-1-1z
	x, y := pt(r, 3, 11)
	p.MoveTo(x, y)
	x, y = pt(r, 12, 3)
	p.LineTo(x, y)
	x, y = pt(r, 21, 11)
	p.LineTo(x, y)
	x, y = pt(r, 21, 20)
	p.LineTo(x, y)
	x, y = pt(r, 15, 20)
	p.LineTo(x, y)
	x, y = pt(r, 15, 14)
	p.LineTo(x, y)
	x, y = pt(r, 9, 14)
	p.LineTo(x, y)
	x, y = pt(r, 9, 20)
	p.LineTo(x, y)
	x, y = pt(r, 3, 20)
	p.LineTo(x, y).Close()
}

func iconStackedPosters(p *ui.Path, r ui.Rect) {
	// Only the top and right edges of the rear poster are exposed.
	p.MoveTo(pt(r, 8, 3))
	p.LineTo(pt(r, 18, 3))
	cx, cy := pt(r, 20, 3)
	x, y := pt(r, 20, 5)
	p.QuadTo(cx, cy, x, y)
	p.LineTo(pt(r, 20, 17))

	p.MoveTo(pt(r, 6, 6))
	p.LineTo(pt(r, 14, 6))
	cx, cy = pt(r, 16, 6)
	x, y = pt(r, 16, 8)
	p.QuadTo(cx, cy, x, y)
	p.LineTo(pt(r, 16, 19))
	cx, cy = pt(r, 16, 21)
	x, y = pt(r, 14, 21)
	p.QuadTo(cx, cy, x, y)
	p.LineTo(pt(r, 6, 21))
	cx, cy = pt(r, 4, 21)
	x, y = pt(r, 4, 19)
	p.QuadTo(cx, cy, x, y)
	p.LineTo(pt(r, 4, 8))
	cx, cy = pt(r, 4, 6)
	x, y = pt(r, 6, 6)
	p.QuadTo(cx, cy, x, y).Close()

	p.MoveTo(pt(r, 9, 11))
	p.LineTo(pt(r, 13, 13.5))
	p.LineTo(pt(r, 9, 16)).Close()
}

func iconTV(p *ui.Path, r ui.Rect) {
	// rect x2.5 y6 w19 h13 rx2; M8.5 3L12 6l3.5-3; M10 9.8v4.4l3.8-2.2z
	x, y := pt(r, 2.5, 6)
	p.MoveTo(x, y)
	x, y = pt(r, 21.5, 6)
	p.LineTo(x, y)
	x, y = pt(r, 21.5, 19)
	p.LineTo(x, y)
	x, y = pt(r, 2.5, 19)
	p.LineTo(x, y).Close()
	x, y = pt(r, 8.5, 3)
	p.MoveTo(x, y)
	x, y = pt(r, 12, 6)
	p.LineTo(x, y)
	x, y = pt(r, 15.5, 3)
	p.LineTo(x, y)
	x, y = pt(r, 10, 9.8)
	p.MoveTo(x, y)
	x, y = pt(r, 10, 14.2)
	p.LineTo(x, y)
	x, y = pt(r, 13.8, 12)
	p.LineTo(x, y).Close()
}

func iconGear(p *ui.Path, r ui.Rect) {
	// Toothed gear outline (the prototype's feather settings path
	// approximated with an 8-tooth polygon; MyGo Path has no arcs)
	// + hub circle r3.
	cx, cy := pt(r, 12, 12)
	p.Circle(cx, cy, 3*r.W/24)
	const teeth = 8
	rOut, rIn := float32(9.2), float32(7.4)
	for i := 0; i < teeth*4; i++ {
		a := float64(i) * math.Pi / (teeth * 2)
		rad := rIn
		if i%4 == 1 || i%4 == 2 {
			rad = rOut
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
	// circle cx11 cy11 r7; line 21,21 → 16.5,16.5
	cx, cy := pt(r, 11, 11)
	p.Circle(cx, cy, 7*r.W/24)
	x, y := pt(r, 21, 21)
	p.MoveTo(x, y)
	x, y = pt(r, 16.5, 16.5)
	p.LineTo(x, y)
}

func iconFilm(p *ui.Path, r ui.Rect) {
	// rect x3 y4 w18 h16 rx2 + film perforations
	x, y := pt(r, 3, 4)
	p.MoveTo(x, y)
	x, y = pt(r, 21, 4)
	p.LineTo(x, y)
	x, y = pt(r, 21, 20)
	p.LineTo(x, y)
	x, y = pt(r, 3, 20)
	p.LineTo(x, y).Close()
	for _, seg := range [][4]float32{{7, 4, 7, 20}, {17, 4, 17, 20}, {3, 9, 7, 9}, {3, 15, 7, 15}, {17, 9, 21, 9}, {17, 15, 21, 15}} {
		x, y = pt(r, seg[0], seg[1])
		p.MoveTo(x, y)
		x, y = pt(r, seg[2], seg[3])
		p.LineTo(x, y)
	}
}

func iconLayers(p *ui.Path, r ui.Rect) {
	// M12 3l9 5-9 5-9-5z; M3 13l9 5 9-5
	x, y := pt(r, 12, 3)
	p.MoveTo(x, y)
	x, y = pt(r, 21, 8)
	p.LineTo(x, y)
	x, y = pt(r, 12, 13)
	p.LineTo(x, y)
	x, y = pt(r, 3, 8)
	p.LineTo(x, y).Close()
	x, y = pt(r, 3, 13)
	p.MoveTo(x, y)
	x, y = pt(r, 12, 18)
	p.LineTo(x, y)
	x, y = pt(r, 21, 13)
	p.LineTo(x, y)
}

func iconCloud(p *ui.Path, r ui.Rect) {
	// M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z — arcs
	// approximated with cubic segments.
	x, y := pt(r, 17.5, 19)
	p.MoveTo(x, y)
	x, y = pt(r, 9, 19)
	p.LineTo(x, y)
	// big arc: from (9,19) up around to (15.71,10)
	c1x, c1y := pt(r, 5.1, 19)
	c2x, c2y := pt(r, 2, 15.9)
	ex, ey := pt(r, 2, 12)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	c1x, c1y = pt(r, 2, 8.1)
	c2x, c2y = pt(r, 5.1, 5)
	ex, ey = pt(r, 9, 5)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	c1x, c1y = pt(r, 12.6, 5)
	c2x, c2y = pt(r, 15.3, 7.1)
	ex, ey = pt(r, 15.71, 10)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	x, y = pt(r, 17.5, 10)
	p.LineTo(x, y)
	// small arc down to (17.5,19)
	c1x, c1y = pt(r, 20, 10)
	c2x, c2y = pt(r, 22, 12)
	ex, ey = pt(r, 22, 14.5)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	c1x, c1y = pt(r, 22, 17)
	c2x, c2y = pt(r, 20, 19)
	ex, ey = pt(r, 17.5, 19)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	p.Close()
}

func iconSliders(p *ui.Path, r ui.Rect) {
	// lines + knobs (prototype 播放与弹幕设置 icon)
	for _, seg := range [][4]float32{{4, 7, 14, 7}, {4, 17, 8, 17}, {14, 17, 20, 17}} {
		x, y := pt(r, seg[0], seg[1])
		p.MoveTo(x, y)
		x, y = pt(r, seg[2], seg[3])
		p.LineTo(x, y)
	}
	cx, cy := pt(r, 17, 7)
	p.Circle(cx, cy, 2.2*r.W/24)
	cx, cy = pt(r, 11, 17)
	p.Circle(cx, cy, 2.2*r.W/24)
}

func iconRefresh(p *ui.Path, r ui.Rect) {
	// M21 12a9 9 0 1 1-2.6-6.4; M21 3v6h-6
	cx, cy := pt(r, 12, 12)
	// arc approximated: start at (21,12) sweep around to (18.4,5.6)
	x, y := pt(r, 21, 12)
	p.MoveTo(x, y)
	_ = cx
	_ = cy
	c1x, c1y := pt(r, 21, 17)
	c2x, c2y := pt(r, 17, 21)
	ex, ey := pt(r, 12, 21)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	c1x, c1y = pt(r, 7, 21)
	c2x, c2y = pt(r, 3, 17)
	ex, ey = pt(r, 3, 12)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	c1x, c1y = pt(r, 3, 7)
	c2x, c2y = pt(r, 7, 3)
	ex, ey = pt(r, 12, 3)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	c1x, c1y = pt(r, 14.8, 3)
	c2x, c2y = pt(r, 17.2, 4)
	ex, ey = pt(r, 18.4, 5.6)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
	x, y = pt(r, 21, 3)
	p.MoveTo(x, y)
	x, y = pt(r, 21, 9)
	p.LineTo(x, y)
	x, y = pt(r, 15, 9)
	p.LineTo(x, y)
}

func iconInfo(p *ui.Path, r ui.Rect) {
	cx, cy := pt(r, 12, 12)
	p.Circle(cx, cy, 9*r.W/24)
	x, y := pt(r, 12, 11)
	p.MoveTo(x, y)
	x, y = pt(r, 12, 16)
	p.LineTo(x, y)
	x, y = pt(r, 12, 8)
	p.MoveTo(x, y)
	x, y = pt(r, 12, 8.01)
	p.LineTo(x, y)
}

// Player glyphs from index-v2.html (24×24 view box).

func iconPlay(p *ui.Path, r ui.Rect) {
	x, y := pt(r, 7, 4.5)
	p.MoveTo(x, y)
	x, y = pt(r, 7, 19.5)
	p.LineTo(x, y)
	x, y = pt(r, 20, 12)
	p.LineTo(x, y)
	p.Close()
}

func iconPause(p *ui.Path, r ui.Rect) {
	for _, box := range [][4]float32{{6, 4.5, 4, 15}, {14, 4.5, 4, 15}} {
		x0, y0 := pt(r, box[0], box[1])
		x1, y1 := pt(r, box[0]+box[2], box[1]+box[3])
		p.MoveTo(x0, y0)
		p.LineTo(x1, y0)
		p.LineTo(x1, y1)
		p.LineTo(x0, y1)
		p.Close()
	}
}

func iconPrev(p *ui.Path, r ui.Rect) {
	x0, y0 := pt(r, 6, 5)
	x1, y1 := pt(r, 8.4, 19)
	p.MoveTo(x0, y0)
	p.LineTo(x1, y0)
	p.LineTo(x1, y1)
	p.LineTo(x0, y1)
	p.Close()
	x, y := pt(r, 20, 5.5)
	p.MoveTo(x, y)
	x, y = pt(r, 20, 18.5)
	p.LineTo(x, y)
	x, y = pt(r, 9.5, 12)
	p.LineTo(x, y)
	p.Close()
}

func iconNext(p *ui.Path, r ui.Rect) {
	x0, y0 := pt(r, 15.6, 5)
	x1, y1 := pt(r, 18, 19)
	p.MoveTo(x0, y0)
	p.LineTo(x1, y0)
	p.LineTo(x1, y1)
	p.LineTo(x0, y1)
	p.Close()
	x, y := pt(r, 4, 5.5)
	p.MoveTo(x, y)
	x, y = pt(r, 4, 18.5)
	p.LineTo(x, y)
	x, y = pt(r, 14.5, 12)
	p.LineTo(x, y)
	p.Close()
}

func iconFullscreen(p *ui.Path, r ui.Rect) {
	for _, seg := range [][4]float32{
		{4, 9, 4, 4}, {4, 4, 9, 4},
		{20, 9, 20, 4}, {20, 4, 15, 4},
		{4, 15, 4, 20}, {4, 20, 9, 20},
		{20, 15, 20, 20}, {20, 20, 15, 20},
	} {
		x, y := pt(r, seg[0], seg[1])
		p.MoveTo(x, y)
		x, y = pt(r, seg[2], seg[3])
		p.LineTo(x, y)
	}
}

func iconDanmaku(p *ui.Path, r ui.Rect) {
	x, y := pt(r, 3, 5)
	p.MoveTo(x, y)
	x, y = pt(r, 21, 5)
	p.LineTo(x, y)
	x, y = pt(r, 21, 19)
	p.LineTo(x, y)
	x, y = pt(r, 3, 19)
	p.LineTo(x, y)
	p.Close()
	for _, seg := range [][4]float32{{7, 10, 13, 10}, {7, 14, 17, 14}} {
		x, y = pt(r, seg[0], seg[1])
		p.MoveTo(x, y)
		x, y = pt(r, seg[2], seg[3])
		p.LineTo(x, y)
	}
}

func iconLock(p *ui.Path, r ui.Rect) {
	x, y := pt(r, 5, 11)
	p.MoveTo(x, y)
	x, y = pt(r, 19, 11)
	p.LineTo(x, y)
	x, y = pt(r, 19, 20)
	p.LineTo(x, y)
	x, y = pt(r, 5, 20)
	p.LineTo(x, y)
	p.Close()
	x, y = pt(r, 8, 11)
	p.MoveTo(x, y)
	c1x, c1y := pt(r, 8, 6.2)
	c2x, c2y := pt(r, 16, 6.2)
	ex, ey := pt(r, 16, 11)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
}

func iconMore(p *ui.Path, r ui.Rect) {
	for _, x := range []float32{5, 12, 19} {
		cx, cy := pt(r, x, 12)
		p.Circle(cx, cy, 1.8*r.W/24)
	}
}

func iconStar(p *ui.Path, r ui.Rect) {
	x, y := pt(r, 12, 3.5)
	p.MoveTo(x, y)
	for _, xy := range [][2]float32{{14.6, 8.8}, {20.5, 9.7}, {16.2, 13.8}, {17.2, 19.6}, {12, 16.9}, {6.8, 19.6}, {7.8, 13.8}, {3.5, 9.7}, {9.4, 8.8}} {
		x, y = pt(r, xy[0], xy[1])
		p.LineTo(x, y)
	}
	p.Close()
}
