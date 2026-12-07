package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"
)

func TestPlayerBuffering(t *testing.T) {
	for _, layout := range []struct {
		name          string
		width, height int
		fullscreen    bool
		panel         int
		live          bool
	}{
		{name: "portrait", width: 320, height: 700},
		{name: "fullscreen live", width: 844, height: 390, fullscreen: true, live: true},
		{name: "fullscreen with episodes", width: 844, height: 390, fullscreen: true, panel: panelEpisodes},
	} {
		t.Run(layout.name, func(t *testing.T) {
			const label = "正在缓冲…"
			s := fakeShell()
			p := &playerState{fullscreen: layout.fullscreen, panel: layout.panel, live: layout.live}
			s.player = p
			tt := ui.NewTester(s.view, layout.width, layout.height)
			p.bufferAfter = tt.Now().Add(playerStartBufferDelay)
			tt.Frame()
			tt.Advance(playerStartBufferDelay - time.Millisecond)
			if tt.HasText(label) {
				t.Fatal("short startup waits should stay clear")
			}
			tt.Advance(time.Millisecond)
			bounds, ok := tt.Find(label)
			if !ok {
				t.Fatal("the startup hint must appear without a native state callback")
			}
			if layout.panel != panelNone && bounds.X+bounds.W > landscapePictureWidth(float32(layout.width), 0, 0) {
				t.Fatalf("the hint must stay inside the picture with the drawer open: %+v", bounds)
			}
			if layout.fullscreen && !tt.HasText("暂停") {
				t.Fatal("the transport should still offer pause while waiting with no Playing report")
			}

			st := videoplayer.State{Ready: true, Playing: true, Position: time.Second}
			p.updatePlaybackProgress(st, tt.Now())
			tt.Frame()
			if tt.HasText(label) {
				t.Fatal("advancing playback should clear the hint immediately")
			}
			tt.Advance(playerStallBufferDelay - time.Millisecond)
			if tt.HasText(label) {
				t.Fatal("a short interruption during playback should stay clear")
			}
			tt.Advance(time.Millisecond)
			if !tt.HasText(label) {
				t.Fatal("a frozen position should show buffering even if Playing is true")
			}
			st.Playing = false
			p.updatePlaybackProgress(st, tt.Now())
			tt.Frame()
			if !tt.HasText(label) {
				t.Fatal("the engine can report Playing false while playback is still requested")
			}
			p.bufferAfter = time.Time{}
			tt.Advance(playerStallBufferDelay)
			tt.Frame()
			if tt.HasText(label) {
				t.Fatal("a user pause should clear buffering")
			}
			p.bufferAfter = tt.Now()
			st.Ended = true
			p.updatePlaybackProgress(st, tt.Now())
			tt.Frame()
			if tt.HasText(label) || p.playRequested() {
				t.Fatal("normal completion should clear buffering")
			}
			p.bufferAfter = tt.Now()
			st.Ended = false
			st.Error = "media error"
			p.updatePlaybackProgress(st, tt.Now())
			tt.Frame()
			if tt.HasText(label) || p.playRequested() || !tt.HasText("重试") {
				t.Fatal("a playback error should clear buffering and display retry")
			}
		})
	}
}
