package main

import (
	"math"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/egoist/mygo/ui"
)

// How far a playing clock may run ahead of the last player report.
// Reports arrive a few times a second; beyond this the picture is
// stalled and danmaku should wait with it.
const danmakuClockLead = 1500 * time.Millisecond

// dmStampCap is how many baked comments stay on the GPU. A frame
// shows a few dozen; the rest are comments that just left.
const dmStampCap = 96

// dmStampPadDIP is transparent margin around baked text so the
// 1 DIP outline is not clipped. The stamp is drawn that far up
// and left of the layout position.
const dmStampPadDIP float32 = 2

// dmStamp is one comment rasterized once. Later frames blit it.
type dmStamp struct {
	canvas *ui.Canvas
	w, h   float32
	gen    uint32
}

type dmStampKey struct {
	text    string
	color   uint32
	opacity uint8
}

// setPlaybackRate keeps the interpolated clock continuous: the
// anchor becomes "where we are now", then the new rate applies.
func (p *playerState) setPlaybackRate(rate float64) {
	p.reanchorPlayback(time.Now())
	p.rate = rate
}

func (p *playerState) reanchorPlayback(now time.Time) {
	p.anchorPos = p.estimatedMediaPosition(now)
	p.anchorAt = now
}

// estimatedMediaPosition is the video clock at now. While playing
// it advances from the last player report, so danmaku moves every
// frame instead of jumping when the next report arrives.
func (p *playerState) estimatedMediaPosition(now time.Time) time.Duration {
	if !p.vp.Playing || p.anchorAt.IsZero() {
		return p.vp.Position
	}
	rate := p.effectivePlaybackRate()
	if rate < 0.1 {
		rate = 0.1
	}
	elapsed := time.Duration(float64(now.Sub(p.anchorAt)) * rate)
	if elapsed < 0 {
		return p.anchorPos
	}
	if elapsed > danmakuClockLead {
		elapsed = danmakuClockLead
	}
	return p.anchorPos + elapsed
}

// measureDanmaku is the Screen.Frame width callback. Widths are
// cached per font size; shaping runs once per distinct comment.
func (p *playerState) measureDanmaku(text string) float32 {
	size := p.dmMeasureSize
	if p.dmWidthSize != size || p.dmWidths == nil {
		p.dmWidths = make(map[string]float32, 64)
		p.dmWidthSize = size
	}
	if w, ok := p.dmWidths[text]; ok {
		return w
	}
	w, _ := ui.ShapeText(text, ui.Font{Size: size}, 0).Size()
	if len(p.dmWidths) > 1024 {
		p.dmWidths = make(map[string]float32, 64)
	}
	p.dmWidths[text] = w
	return w
}

// paintDanmaku blits baked comment bitmaps. Each distinct comment
// is rasterized on the frame it appears, outline included, and
// every later frame is one image instead of five text draws.
func (p *playerState) paintDanmaku(paint *ui.Painter, area ui.Rect, sprites []danmaku.Sprite, size, opacity float32) {
	if len(sprites) == 0 || opacity <= 0 {
		return
	}
	scale := paint.Scale()
	if scale < 1 {
		scale = 1
	}
	if p.dmStamps == nil || p.dmStampSize != size || p.dmStampScale != scale {
		p.dmStamps = make(map[dmStampKey]*dmStamp, 32)
		p.dmStampSize = size
		p.dmStampScale = scale
	}
	p.dmStampGen++
	if p.dmStampGen == 0 {
		p.dmStampGen = 1
	}
	op := uint8(min(max(opacity, 0), 1) * 255)
	paint.Clip(area, 0, func() {
		for i := range sprites {
			sp := &sprites[i]
			stamp := p.danmakuStamp(paint, sp.Text, sp.Color, size, scale, opacity, op)
			if stamp == nil {
				continue
			}
			x := area.X + sp.X - dmStampPadDIP
			y := area.Y + sp.Y - dmStampPadDIP
			if x+stamp.w < area.X || x > area.X+area.W || y+stamp.h < area.Y || y > area.Y+area.H {
				continue
			}
			paint.ImageRegion(stamp.canvas.Bitmap(), ui.Rect{}, ui.Rect{X: x, Y: y, W: stamp.w, H: stamp.h}, ui.ImageOptions{})
		}
	})
	if len(p.dmStamps) <= dmStampCap {
		return
	}
	for k, st := range p.dmStamps {
		if st.gen != p.dmStampGen {
			delete(p.dmStamps, k)
		}
	}
}

func (p *playerState) danmakuStamp(paint *ui.Painter, text string, color uint32, size, scale, opacity float32, op uint8) *dmStamp {
	key := dmStampKey{text: text, color: color, opacity: op}
	if stamp, ok := p.dmStamps[key]; ok {
		stamp.gen = p.dmStampGen
		return stamp
	}
	layout := ui.ShapeText(text, ui.Font{Size: size * scale}, 0)
	tw, th := layout.Size()
	if tw <= 0 || th <= 0 || math.IsNaN(float64(tw)) || math.IsNaN(float64(th)) {
		return nil
	}
	pad := dmStampPadDIP * scale
	pw := int(math.Ceil(float64(tw + pad*2)))
	ph := int(math.Ceil(float64(th + pad*2)))
	// A pathological 200-rune line must not allocate a huge texture.
	if pw < 1 || ph < 1 || pw > 4096 || ph > 512 {
		return nil
	}
	cv := ui.NewCanvas(pw, ph)
	outline := ui.RGBA(0, 0, 0, opacity*0.85)
	fill := ui.RGBA(uint8(color>>16), uint8(color>>8), uint8(color), opacity)
	shift := scale // 1 DIP, in the canvas's pixels
	cv.Draw(paint, func(cp *ui.Painter) {
		cp.TextLayout(layout, pad-shift, pad, outline)
		cp.TextLayout(layout, pad+shift, pad, outline)
		cp.TextLayout(layout, pad, pad-shift, outline)
		cp.TextLayout(layout, pad, pad+shift, outline)
		cp.TextLayout(layout, pad, pad, fill)
	})
	stamp := &dmStamp{
		canvas: cv,
		w:      float32(pw) / scale,
		h:      float32(ph) / scale,
		gen:    p.dmStampGen,
	}
	p.dmStamps[key] = stamp
	return stamp
}
