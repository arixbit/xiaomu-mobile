package main

import (
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"
)

const (
	playerStartBufferDelay = 500 * time.Millisecond
	playerStallBufferDelay = 1500 * time.Millisecond
)

func (p *playerState) playRequested() bool {
	return !p.bufferAfter.IsZero()
}

func (p *playerState) updatePlaybackProgress(st videoplayer.State, now time.Time) {
	// MyGo reports position but has no buffering flag. A stall may leave
	// Playing true or false, so keep the play request until pause or end.
	if st.Ended || st.Error != "" {
		p.bufferAfter = time.Time{}
	} else if p.playRequested() && st.Playing && st.Position != p.vp.Position {
		p.bufferAfter = now.Add(playerStallBufferDelay)
	}
	p.vp = st
}

func (p *playerState) showBuffering(c *ui.Context) bool {
	if !p.playRequested() || c.WindowHidden() {
		return false
	}
	if delay := p.bufferAfter.Sub(c.Now()); delay > 0 {
		// A stalled native player can stop issuing state callbacks.
		c.After(delay)
		return false
	}
	const label = "正在缓冲…"
	stageCenter(c).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(8, 14).Radius(999).
			Background(ui.RGBA(13, 17, 28, 0.8)).PassThrough().Children(func() {
			ui.Spinner(c).Size(18, 18).TextColor(colText).Label(label).PassThrough()
			ui.Text(c, label).FontSize(14).TextColor(colText).PassThrough()
		})
	})
	return true
}
