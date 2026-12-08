package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	pictureDragThreshold = 12 // DIPs
	pictureHoldDelay     = 500 * time.Millisecond
	pictureRewindTick    = 250 * time.Millisecond
	pictureSeekSpan      = time.Minute // seek for a drag across the picture's whole width
	pictureHoldRate      = 2
)

type pictureGestureMode uint8

const (
	picturePending pictureGestureMode = iota
	pictureIgnored
	pictureScrub
	pictureFastForward
	pictureRewind
)

type pictureGesture struct {
	mode    pictureGestureMode
	started time.Time
	x, y    float32
	right   bool
	from    time.Duration
	target  time.Duration
	next    time.Time
}

func (g pictureGesture) showing() bool {
	return g.mode == pictureScrub || g.mode == pictureFastForward || g.mode == pictureRewind
}

type picturePlayback interface {
	Seek(time.Duration)
	SetRate(float64)
	Pause()
}

func (p *playerState) pictureGesturesAvailable() bool {
	return p.vp.Ready && p.vp.Duration > 0 && !p.live && !p.locked && p.panel == panelNone
}

func (p *playerState) effectivePlaybackRate() float64 {
	if p.pictureInput.mode == pictureFastForward {
		return pictureHoldRate
	}
	return p.rate
}

// handlePictureGesture reports whether the gesture took the picture tap.
func (p *playerState) handlePictureGesture(c *ui.Context, area ui.Element, width float32, engine picturePlayback) bool {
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
			if x > y {
				g.mode = pictureScrub
			}
		} else if p.vp.Playing && !p.vp.Ended {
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
	now := time.Now()
	if p.bufferAfter.After(now) {
		p.bufferAfter = now.Add(playerStartBufferDelay)
	}
	p.seekPos = pos.Seconds()
	if p.mediaSession != nil {
		p.seeked = true
		p.mediaResumeTarget = 0
	}
	engine.Seek(pos)
}

func (p *playerState) showPictureGesture(c *ui.Context) {
	g := p.pictureInput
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
