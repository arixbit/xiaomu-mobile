package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	episodeMarqueeSpeed = 18 // DIPs per second
	episodeMarqueeHold  = 1200 * time.Millisecond
	episodeMarqueeFrame = 33 * time.Millisecond
)

// episodeLabel fills a fixed episode chip. Labels that do not fit scroll
// slowly between both ends; short numbers stay centered and still.
func episodeLabel(c *ui.Context, name string, fg ui.Color, bold bool, width float32, seed int) ui.Element {
	text := episodeChipLabel(name)
	span := ui.Span{Text: text, Size: 13}
	if bold {
		span.Weight = 700
	}
	textWidth, _ := c.MeasureText(0, span)
	viewport := ui.Box(c).FillWidth().Height(18).Clip()
	viewport.Children(func() {
		if width <= 0 || textWidth <= width {
			ui.Text(c, text).FillWidth().FontSize(13).TextColor(fg).
				TextAlign(ui.Center).SingleLine().MaxLines(1)
			return
		}
		offset := episodeMarqueeOffset(c.Now(), textWidth-width, seed)
		label := ui.Text(c, text).Width(textWidth).Shrink(0).FontSize(13).TextColor(fg).
			SingleLine().MaxLines(1).Translate(-offset, 0)
		if bold {
			label.Bold()
		}
		if !c.WindowHidden() && !c.Preferences().ReduceMotion {
			c.After(episodeMarqueeFrame)
		}
	})
	return viewport
}

func episodeMarqueeOffset(now time.Time, overflow float32, seed int) float32 {
	if overflow <= 0 {
		return 0
	}
	travel := time.Duration(float64(overflow) / episodeMarqueeSpeed * float64(time.Second))
	cycle := 2 * (episodeMarqueeHold + travel)
	if cycle <= 0 {
		return 0
	}
	at := (time.Duration(now.UnixNano()) + time.Duration(seed)*257*time.Millisecond) % cycle
	switch {
	case at < episodeMarqueeHold:
		return 0
	case at < episodeMarqueeHold+travel:
		return overflow * float32(at-episodeMarqueeHold) / float32(travel)
	case at < 2*episodeMarqueeHold+travel:
		return overflow
	default:
		return overflow * float32(cycle-at) / float32(travel)
	}
}

func episodeChipTextWidth(chipWidth, horizontalPadding float32) float32 {
	return max(float32(12), chipWidth-2*horizontalPadding-2)
}

func gridEpisodeChipWidth(c *ui.Context, columns int, gap, horizontalPadding float32) float32 {
	width, _ := c.Size()
	return max(float32(44), (width-2*horizontalPadding-float32(columns-1)*gap)/float32(columns))
}
