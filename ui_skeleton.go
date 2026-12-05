package main

import "github.com/egoist/mygo/ui"

// Skeleton screens: static placeholder shapes matching the final
// layout, shown while network data loads (replaces bare "加载中…"
// text). No shimmer animation — zero redraw cost; shapes mirror the
// real cells so content does not jump when it arrives.

func skelLine(c *ui.Context, w, h float32) {
	ui.Box(c).Width(w).Height(h).Radius(4).Background(colPlaceholder)
}

func skelLineFill(c *ui.Context, h float32) {
	ui.Box(c).FillWidth().Height(h).Radius(4).Background(colPlaceholder)
}

// skelPosterGrid mirrors posterCell: 3/4.2 poster + two title lines
// (MinHeight 32) + one meta line, in the shared 4-column grid.
func skelPosterGrid(c *ui.Context) {
	posterGrid(c).Children(func() {
		for i := 0; i < 8; i++ {
			ui.Column(c.Key(i)).Gap(4).Children(func() {
				ui.Box(c).FillWidth().AspectRatio(3.0 / 4.2).Radius(9).Background(colPlaceholder)
				ui.Column(c).Height(32).Gap(6).Children(func() {
					skelLineFill(c, 11)
					ui.Box(c).WidthPercent(60).Height(11).Radius(4).Background(colPlaceholder)
				})
				skelLine(c, 36, 10)
			})
		}
	})
}

// skelCWStrip mirrors cwCardView: 16:9 still + title + episode +
// progress bar, sized for 2.5 per row.
func skelCWStrip(c *ui.Context) {
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	w := (width-left-right-16)/2.5 - 10
	if w < 110 {
		w = 110
	}
	if w > 200 {
		w = 200
	}
	ui.ScrollHorizontal(c).FillWidth().Gap(10).Padding(4, 16, 4, 16).Children(func() {
		for i := 0; i < 3; i++ {
			ui.Column(c.Key(i)).Width(w).Shrink(0).Gap(4).Children(func() {
				ui.Box(c).Width(w).Height(w * 9 / 16).Radius(9).Background(colPlaceholder)
				skelLine(c, w*0.8, 12)
				skelLine(c, w*0.5, 10)
				ui.Box(c).Width(w).Height(3).Radius(2).Background(colPlaceholder)
			})
		}
	})
}

// skelDetailBody mirrors detailBody below the header: title, meta,
// intro lines, play button, episode chips.
func skelDetailBody(c *ui.Context) {
	ui.Column(c).FillWidth().Padding(16, 16).Gap(10).Children(func() {
		ui.Box(c).WidthPercent(55).Height(20).Radius(5).Background(colPlaceholder)
		ui.Box(c).WidthPercent(40).Height(12).Radius(4).Background(colPlaceholder)
		skelLineFill(c, 12)
		skelLineFill(c, 12)
		ui.Box(c).WidthPercent(70).Height(12).Radius(4).Background(colPlaceholder)
		ui.Box(c).Width(120).Height(40).Radius(20).Background(colPlaceholder)
		ui.Row(c).Gap(8).Children(func() {
			for i := 0; i < 5; i++ {
				ui.Box(c.Key(i)).Width(52).Height(34).Radius(10).Background(colPlaceholder)
			}
		})
	})
}

// skelLiveRows mirrors liveChannelRow cards: 44×44 logo + name/now
// lines in a radius-18 card.
func skelLiveRows(c *ui.Context) {
	for i := 0; i < 6; i++ {
		ui.Row(c.Key(i)).Margin(8, 16, 0, 16).Padding(12, 12).Gap(10).AlignItems(ui.Center).
			Background(colFlat).Border(1, colLineSoft).Radius(18).Children(func() {
			ui.Box(c).Size(44, 44).Radius(14).Background(colPlaceholder).Shrink(0)
			ui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
				ui.Box(c).WidthPercent(45).Height(14).Radius(4).Background(colPlaceholder)
				ui.Box(c).WidthPercent(30).Height(11).Radius(4).Background(colPlaceholder)
			})
		})
	}
}
