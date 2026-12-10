package main

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
)

const (
	episodeGap          = 8
	episodeMaxColumns   = 5
	episodeChipMinWidth = 44
	episodeChipMaxWidth = 68
	episodeNextPeek     = 16
	episodeChipPadX     = 4
	episodeWideChipPadX = 8
	// Horizontal padding (8+8), the 1px border on each side, and 2px of
	// slack so the measured glyphs are not clipped.
	episodeContentExtra float32 = 20
)

// portraitEpisodeRowWidth is the width inside the 16pt page margins.
func portraitEpisodeRowWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	inner := width - left - right - 32
	if inner < 160 {
		inner = 160
	}
	return inner
}

// landscapeEpisodeRowWidth is the episode panel's content width. The
// drawer pads 8pt on each side and the safe-area inset on the right.
func landscapeEpisodeRowWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	picture := landscapePictureWidth(width, left, right)
	return max(episodeChipMinWidth, width-picture-right-16)
}

func episodeNames(eps []catalog.Episode) []string {
	names := make([]string, len(eps))
	for i, ep := range eps {
		names[i] = ep.Name
	}
	return names
}

func equalEpisodeChipWidth(rowWidth float32) float32 {
	return (rowWidth - float32(episodeMaxColumns-1)*episodeGap) / episodeMaxColumns
}

func measureEpisodeWidths(c *ui.Context, names []string, standardWidth float32) []float32 {
	widths := make([]float32, len(names))
	for i, name := range names {
		// Measure the selected style so selection never changes the layout.
		span := ui.Span{Text: episodeChipLabel(name), Size: 13, Weight: 700}
		textWidth, _ := c.MeasureText(0, span)
		widths[i] = standardWidth
		if textWidth+2*episodeChipPadX+2 > standardWidth+0.5 {
			widths[i] = float32(math.Ceil(float64(textWidth))) + episodeContentExtra
		}
	}
	return widths
}

// scrollEpisodeStripWidths parks the selected chip inside the row,
// keeping up to two earlier chips beside it when they fit.
func scrollEpisodeStripWidths(scroll *ui.ScrollState, index int, widths []float32, gap, view float32) {
	if index < 0 || len(widths) == 0 {
		return
	}
	if index >= len(widths) {
		index = len(widths) - 1
	}
	var origin float32
	for i := 0; i < index; i++ {
		origin += widths[i] + gap
	}
	start := origin
	included := 0
	for i := index - 1; i >= 0 && included < 2; i-- {
		step := widths[i] + gap
		if origin+widths[index]-(start-step) > view+0.5 {
			break
		}
		start -= step
		included++
	}
	if start < 0 {
		start = 0
	}
	scroll.X = start
}

// The strip reveals the next chip. The expanded grid uses that space
// for the five regular columns, or lists long titles one per row.
func showEpisodeChoices(c *ui.Context, names []string, selected int, open bool, scroll *ui.ScrollState, revealed *int, rowWidth, inset float32, disabled bool, onPick func(int)) {
	viewWidth := rowWidth
	if !open {
		viewWidth = min(rowWidth, episodeMaxColumns*episodeChipMaxWidth+(episodeMaxColumns-1)*episodeGap)
	}
	chipRowWidth := viewWidth
	if !open && len(names) > episodeMaxColumns {
		chipRowWidth -= episodeGap + episodeNextPeek
	}
	standardWidth := equalEpisodeChipWidth(chipRowWidth)
	widths := measureEpisodeWidths(c, names, standardWidth)
	pick := func(i int, el ui.Element) {
		if el.Clicked() {
			onPick(i)
		}
	}
	if open {
		ui.Grid(c).Columns(episodeMaxColumns).Gap(episodeGap).Padding(2, inset).Width(viewWidth + 2*inset).AlignSelf(ui.Start).Children(func() {
			for i, name := range names {
				span, padX, chipWidth := 1, float32(episodeChipPadX), standardWidth
				label := episodeChipLabel(name)
				longDigits := utf8.RuneCountInString(label) > 3 && strings.Trim(label, "0123456789０１２３４５６７８９") == ""
				wideTitle := widths[i] > standardWidth && !isEpisodeNumberLabel(label)
				if longDigits || wideTitle {
					span, padX, chipWidth = episodeMaxColumns, episodeWideChipPadX, viewWidth
				}
				el := episodeChoice(c.Key(i), name, i == selected, true, widths[i] > chipWidth, 0, padX, disabled).ColumnSpan(span)
				pick(i, el)
			}
		})
		return
	}
	if scroll != nil && revealed != nil && *revealed != selected {
		*revealed = selected
		scrollEpisodeStripWidths(scroll, selected, widths, episodeGap, viewWidth)
	}
	ui.ScrollHorizontal(c).Width(viewWidth).AlignSelf(ui.Start).Height(detailChipH).Gap(episodeGap).Margin(0, inset).Clip().Scrollbars(false).TrackScroll(scroll).Children(func() {
		for i, name := range names {
			padX := float32(episodeChipPadX)
			if widths[i] > standardWidth {
				padX = episodeWideChipPadX
			}
			el := episodeChoice(c.Key(i), name, i == selected, false, false, widths[i], padX, disabled)
			pick(i, el)
		}
	})
}

func episodeChoice(c *ui.Context, name string, selected, fill, wrap bool, width, padX float32, disabled bool) ui.Element {
	bg, fg, brd := ui.RGBA(255, 255, 255, 0.07), colText, ui.RGBA(255, 255, 255, 0.08)
	if selected {
		bg, fg, brd = colAccentSft, colAccentLt, colAccentBrd
	}
	chip := ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Background(bg).
		Border(1, brd).Radius(12).Shrink(0)
	if disabled {
		chip.Disabled(true)
	}
	if wrap {
		chip.Padding(8, padX)
	} else {
		chip.Height(detailChipH).Padding(0, padX)
	}
	if fill {
		chip.FillWidth()
	} else {
		chip.Width(width)
	}
	label := episodeChipLabel(name)
	chip.Children(func() {
		text := ui.Text(c, label).FillWidth().FontSize(13).TextColor(fg).TextAlign(ui.Center)
		if selected {
			text.Bold()
		}
		if !wrap {
			text.SingleLine().MaxLines(1)
		}
	})
	return chip
}
