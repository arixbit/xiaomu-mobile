package main

import (
	_ "embed"
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	pictureDragThreshold = 12 // DIPs
	pictureTapSpacing    = 24 // DIPs
	pictureTapDelay      = 300 * time.Millisecond
	pictureHoldDelay     = 500 * time.Millisecond
	pictureRewindTick    = 250 * time.Millisecond
	pictureSeekSpan      = time.Minute // seek for a drag across the picture's whole width
	pictureHoldRate      = 2
)

type pictureTap struct {
	at   time.Time
	x, y float32
}

// Wait for the second release before revealing controls that could intercept it.
func (t *pictureTap) update(c *ui.Context, area ui.Element, handled bool) (single, double bool) {
	clicked := area.Clicked()
	if handled {
		*t = pictureTap{}
		return false, false
	}
	now := c.Now()
	if clicked {
		x, y, _ := area.PointerPosition()
		if !t.at.IsZero() && now.Sub(t.at) <= pictureTapDelay &&
			math.Hypot(float64(x-t.x), float64(y-t.y)) <= pictureTapSpacing {
			*t = pictureTap{}
			return false, true
		}
		single = !t.at.IsZero()
		*t = pictureTap{at: now, x: x, y: y}
	}
	if !t.at.IsZero() {
		if wait := t.at.Add(pictureTapDelay).Sub(now); wait > 0 {
			c.After(wait)
		} else {
			*t = pictureTap{}
			single = true
		}
	}
	return single, false
}

type pictureGestureMode uint8

const (
	picturePending pictureGestureMode = iota
	pictureIgnored
	pictureScrub
	pictureFastForward
	pictureRewind
	pictureBrightness
	pictureVolume
)

type pictureGesture struct {
	mode       pictureGestureMode
	started    time.Time
	x, y       float32
	right      bool
	from       time.Duration
	target     time.Duration
	next       time.Time
	startLevel float64
	level      float64
}

func (g pictureGesture) showing() bool {
	return g.mode >= pictureScrub
}

type picturePlayback interface {
	Seek(time.Duration)
	SetRate(float64)
	Pause()
}

func (p *playerState) pictureGesturesAvailable() bool {
	return p.vp.Ready && !p.locked && p.panel == panelNone
}

func (p *playerState) canSeekPicture() bool {
	return p.vp.Duration > 0 && !p.live
}

func (p *playerState) effectivePlaybackRate() float64 {
	if p.pictureInput.mode == pictureFastForward {
		return pictureHoldRate
	}
	return p.rate
}

// handlePictureGesture reports whether the gesture took the picture tap.
func (p *playerState) handlePictureGesture(c *ui.Context, area ui.Element, width, height float32, engine picturePlayback, applyLevel func(pictureGestureMode, float64)) bool {
	g := &p.pictureInput
	now := c.Now()
	dx, dy, held := area.Dragged()
	if area.PressCanceled() || !held {
		handled := g.mode != picturePending
		// MyGo touch cancellation can clear the press without a DragEnded event.
		// Commit the preview only when the toolkit reports a completed drag.
		_, _, released := area.DragEnded()
		p.finishPictureGesture(now, engine, released)
		return handled
	}
	if g.started.IsZero() {
		x, _, _ := area.PointerPosition()
		*g = pictureGesture{started: now, right: x-dx >= width/2, from: p.playbackTarget(p.estimatedMediaPosition(now))}
	}
	g.x += dx
	g.y += dy
	if g.mode == picturePending {
		if x, y := math.Abs(float64(g.x)), math.Abs(float64(g.y)); max(x, y) >= pictureDragThreshold {
			g.mode = pictureIgnored
			if x > y && p.canSeekPicture() {
				g.mode = pictureScrub
			} else if y >= x && p.levelsReady && height > 0 {
				g.mode, g.startLevel = pictureBrightness, p.levels.Brightness
				if g.right {
					g.mode, g.startLevel = pictureVolume, p.playerVolume()
					if p.levels.DeviceVolume {
						g.startLevel = p.levels.Volume
					}
				}
				g.level = g.startLevel
			}
		} else if p.canSeekPicture() && p.vp.Playing && !p.vp.Ended {
			if wait := pictureHoldDelay - now.Sub(g.started); wait > 0 {
				c.After(wait)
			} else if g.right {
				p.reanchorPlayback(now)
				g.mode = pictureFastForward
				engine.SetRate(pictureHoldRate)
			} else {
				// The plugin has no portable reverse playback. Pause and seek
				// backwards from the position at which the hold took effect.
				pos := p.playbackTarget(p.estimatedMediaPosition(now))
				g.mode, g.started, g.from, g.target = pictureRewind, now, pos, pos
				g.next = now.Add(pictureRewindTick)
				engine.Pause()
			}
		}
	}
	switch g.mode {
	case pictureScrub:
		offset := time.Duration(float64(g.x) / float64(width) * float64(pictureSeekSpan))
		g.target = p.playbackTarget(g.from + offset)
	case pictureBrightness, pictureVolume:
		minimum := 0.0
		if g.mode == pictureBrightness {
			minimum = 0.03
		}
		level := min(1, max(minimum, g.startLevel-float64(g.y/height)))
		if level != g.level {
			g.level = level
			applyLevel(g.mode, level)
		}
	case pictureRewind:
		if g.target > 0 && !now.Before(g.next) {
			g.target = p.playbackTarget(g.from - pictureHoldRate*now.Sub(g.started))
			p.seekPlayback(engine, g.target)
			g.next = now.Add(pictureRewindTick)
		}
		if g.target > 0 {
			c.After(g.next.Sub(now))
		}
	}
	return g.mode != picturePending
}

func (p *playerState) finishPictureGesture(now time.Time, engine picturePlayback, commit bool) {
	switch p.pictureInput.mode {
	case pictureScrub:
		if commit {
			p.seekPlayback(engine, p.pictureInput.target)
		}
	case pictureFastForward, pictureRewind:
		p.reanchorPlayback(now)
		if !p.vp.Ended && p.vp.Error == "" {
			// Setting a positive rate also resumes the player after rewind.
			if p.pictureInput.mode == pictureRewind && p.playRequested() {
				p.bufferAfter = now.Add(playerStartBufferDelay)
			}
			engine.SetRate(p.rate)
		}
	}
	p.pictureInput = pictureGesture{}
}

func (p *playerState) playbackTarget(pos time.Duration) time.Duration {
	if p.vp.Duration > 0 {
		pos = min(pos, p.vp.Duration)
	}
	return max(pos, 0)
}

func (p *playerState) seekPlayback(engine picturePlayback, pos time.Duration) {
	pos = p.playbackTarget(pos)
	if p.backgroundPaused {
		p.startPos = pos.Seconds()
	}
	now := time.Now()
	if p.bufferAfter.After(now) {
		p.bufferAfter = now.Add(playerStartBufferDelay)
	}
	p.seekPos = pos.Seconds()
	p.anchorPos = pos
	p.anchorAt = now
	p.clockRateAdjust = 1
	p.seeked = true
	p.resumeTarget = 0
	engine.Seek(pos)
}

func (p *playerState) showPictureGesture(c *ui.Context) {
	g := p.pictureInput
	if g.mode == pictureBrightness || g.mode == pictureVolume {
		showPictureLevel(c, g)
		return
	}
	var label string
	switch g.mode {
	case pictureScrub:
		seconds := (g.target - g.from).Round(time.Second).Seconds()
		label = fmt.Sprintf("%s · %+.0f 秒", formatClock(g.target), seconds)
	case pictureFastForward:
		label = "2× 快进"
	case pictureRewind:
		label = "2× 快退 · " + formatClock(g.target)
	}
	stageCenter(c).Children(func() {
		ui.Text(c, label).FontSize(14).Bold().TextColor(colText).
			Padding(8, 14).Radius(999).Background(ui.RGBA(13, 17, 28, 0.8)).PassThrough()
	})
}

//go:embed resources/icons/tabler/sun.svg
var pictureSunSVG []byte

//go:embed resources/icons/tabler/brightness-down.svg
var pictureLowSunSVG []byte

//go:embed resources/icons/tabler/volume.svg
var pictureSpeakerSVG []byte

//go:embed resources/icons/tabler/volume-2.svg
var pictureQuietSpeakerSVG []byte

//go:embed resources/icons/tabler/volume-off.svg
var pictureMutedSVG []byte

var (
	pictureSunIcon          = ui.MustParseSVG(pictureSunSVG)
	pictureLowSunIcon       = ui.MustParseSVG(pictureLowSunSVG)
	pictureSpeakerIcon      = ui.MustParseSVG(pictureSpeakerSVG)
	pictureQuietSpeakerIcon = ui.MustParseSVG(pictureQuietSpeakerSVG)
	pictureMutedIcon        = ui.MustParseSVG(pictureMutedSVG)
)

func showPictureLevel(c *ui.Context, g pictureGesture) {
	level := float32(g.level)
	icon, label := pictureSunIcon, "亮度"
	fill := ui.Hex("#cf9050").Mix(ui.Hex("#ffe9a4"), level)
	if g.mode == pictureBrightness {
		if level < 0.45 {
			icon = pictureLowSunIcon
		}
	} else {
		icon, label = pictureSpeakerIcon, "音量"
		fill = ui.Hex("#81bfff").Mix(ui.Hex("#b6a0ff"), level)
		if level == 0 {
			icon = pictureMutedIcon
			fill = ui.Hex("#b7bfd1")
		} else if level < 0.55 {
			icon = pictureQuietSpeakerIcon
		}
	}
	const trackWidth float32 = 108
	stageCenter(c).Children(func() {
		ui.Row(c).Height(44).Padding(0, 14).Gap(10).AlignItems(ui.Center).Radius(22).
			Background(colPlayerControl).Label(label).PassThrough().Children(func() {
			ui.Icon(c, icon).Size(20, 20).TextColor(colText).PassThrough()
			ui.Box(c).Size(trackWidth, 5).Radius(2.5).Background(ui.RGBA(255, 255, 255, 0.28)).Clip().PassThrough().Children(func() {
				if level > 0 {
					ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(trackWidth * level).
						Radius(2.5).Background(fill).PassThrough()
				}
			})
		})
	})
}
