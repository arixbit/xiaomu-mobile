package main

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

// Both engines consume the same loopback URL. The page owns the playback
// intent, resume point and screen wake assertion across startup failures.
type videoEngine interface {
	picturePlayback
	Play()
	SetVolume(float64)
	Destroy()
	OnState(func(videoplayer.State))
	view() ui.Element
	resumeFrame(width, height int) []byte
}

type systemVideo struct{ *videoplayer.Player }

func openSystemVideo(win *mygo.Window, url string, autoplay bool) (*systemVideo, error) {
	player, err := videoplayer.New(win, url, videoplayer.Options{AutoPlay: autoplay})
	if err != nil {
		return nil, err
	}
	return &systemVideo{player}, nil
}

func (v *systemVideo) view() ui.Element            { return ui.WebView(v.Player) }
func (v *systemVideo) resumeFrame(w, h int) []byte { return captureResumeFrame(w, h) }

type mpvController interface {
	Play() error
	Pause() error
	Seek(time.Duration) error
	SeekFast(time.Duration) error
	SetVolume(float64) error
	SetSpeed(float64) error
	Stats() (mpv.PlaybackStats, error)
	SetPropertyString(string, string) error
	Snapshot() mpv.Snapshot
	Close() error
}

type mpvCmdKind uint8

const (
	mpvCmdPlay mpvCmdKind = iota + 1
	mpvCmdPause
	mpvCmdSeek
	mpvCmdVolume
	mpvCmdRate
	mpvCmdRebuffer
	mpvCmdSurfaceRedraw
	mpvCmdClose
)

type mpvCmd struct {
	kind  mpvCmdKind
	pos   time.Duration
	fast  bool
	value float64
	snap  mpv.Snapshot
	at    time.Time
}

// mpvCommandQueue serializes libmpv mutations and stats queries off the UI
// thread so a stalled network seek cannot freeze MyGo or trigger Android ANRs.
type mpvCommandQueue struct {
	ctrl   mpvController
	buffer *rebufferPolicy

	mu     sync.Mutex
	queue  []mpvCmd
	closed bool
	wake   chan struct{}
	done   chan struct{}
}

func newMPVCommandQueue(ctrl mpvController, buffer *rebufferPolicy) *mpvCommandQueue {
	q := &mpvCommandQueue{
		ctrl:   ctrl,
		buffer: buffer,
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	go logging.Guard("mpvCommands", q.run)
	return q
}

func (q *mpvCommandQueue) enqueue(cmd mpvCmd) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	switch cmd.kind {
	case mpvCmdClose:
		q.closed = true
		q.queue = []mpvCmd{cmd}
	case mpvCmdSeek:
		q.queue = slices.DeleteFunc(q.queue, func(c mpvCmd) bool {
			return c.kind == mpvCmdSeek || c.kind == mpvCmdRebuffer
		})
		q.queue = append(q.queue, cmd)
	case mpvCmdPlay, mpvCmdPause:
		q.queue = slices.DeleteFunc(q.queue, func(c mpvCmd) bool {
			return c.kind == mpvCmdPlay || c.kind == mpvCmdPause
		})
		q.queue = append(q.queue, cmd)
	default:
		q.queue = slices.DeleteFunc(q.queue, func(c mpvCmd) bool {
			return c.kind == cmd.kind
		})
		q.queue = append(q.queue, cmd)
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *mpvCommandQueue) run() {
	defer close(q.done)
	var pausedIntent bool
	for {
		q.mu.Lock()
		if len(q.queue) == 0 {
			q.mu.Unlock()
			<-q.wake
			continue
		}
		cmd := q.queue[0]
		q.queue = q.queue[1:]
		q.mu.Unlock()

		switch cmd.kind {
		case mpvCmdPlay:
			pausedIntent = false
			_ = q.ctrl.Play()
		case mpvCmdPause:
			pausedIntent = true
			_ = q.ctrl.Pause()
		case mpvCmdSeek:
			if q.buffer != nil {
				q.buffer.reset(q.ctrl)
			}
			if cmd.fast {
				_ = q.ctrl.SeekFast(cmd.pos)
			} else {
				_ = q.ctrl.Seek(cmd.pos)
			}
		case mpvCmdVolume:
			_ = q.ctrl.SetVolume(cmd.value)
		case mpvCmdRate:
			// The native rate control also resumes after a hold-to-rewind pause.
			if err := q.ctrl.SetSpeed(cmd.value); err == nil {
				if s := q.ctrl.Snapshot(); (s.Paused || pausedIntent) && !s.EOF {
					pausedIntent = false
					_ = q.ctrl.Play()
				}
			}
		case mpvCmdRebuffer:
			if q.buffer != nil {
				q.buffer.update(q.ctrl, cmd.snap, cmd.at)
			}
		case mpvCmdSurfaceRedraw:
			if q.ctrl.Snapshot().Paused {
				_ = q.ctrl.SetPropertyString("android-surface-size", "0x0")
			}
		case mpvCmdClose:
			_ = q.ctrl.Close()
			return
		}
	}
}

func (q *mpvCommandQueue) Play()                  { q.enqueue(mpvCmd{kind: mpvCmdPlay}) }
func (q *mpvCommandQueue) Pause()                 { q.enqueue(mpvCmd{kind: mpvCmdPause}) }
func (q *mpvCommandQueue) Seek(pos time.Duration) { q.enqueue(mpvCmd{kind: mpvCmdSeek, pos: pos}) }
func (q *mpvCommandQueue) SeekFast(pos time.Duration) {
	q.enqueue(mpvCmd{kind: mpvCmdSeek, pos: pos, fast: true})
}
func (q *mpvCommandQueue) SetVolume(vol float64) { q.enqueue(mpvCmd{kind: mpvCmdVolume, value: vol}) }
func (q *mpvCommandQueue) SetRate(rate float64)  { q.enqueue(mpvCmd{kind: mpvCmdRate, value: rate}) }
func (q *mpvCommandQueue) Rebuffer(snap mpv.Snapshot, at time.Time) {
	q.enqueue(mpvCmd{kind: mpvCmdRebuffer, snap: snap, at: at})
}
func (q *mpvCommandQueue) SurfaceRedraw() { q.enqueue(mpvCmd{kind: mpvCmdSurfaceRedraw}) }
func (q *mpvCommandQueue) Close()         { q.enqueue(mpvCmd{kind: mpvCmdClose}) }

type engineSeekStateReporter interface {
	engineSeekState() (seeking, buffering bool)
}

func engineSeekState(player videoEngine) (seeking, buffering bool) {
	if r, ok := player.(engineSeekStateReporter); ok {
		return r.engineSeekState()
	}
	return false, false
}

func mpvSeekFlags(s mpv.Snapshot) (seeking, buffering bool) {
	return s.Seeking, s.Buffering || s.State == mpv.StateBuffering
}

type mpvVideo struct {
	*mpv.Player
	cmds      *mpvCommandQueue
	destroyed atomic.Bool
	onState   func(videoplayer.State) // UI thread only
	seeking   bool                    // UI thread only
	buffering bool                    // UI thread only
	cached    *ui.Signal[[]mpv.CacheRange]
	buffer    rebufferPolicy
	pipMu     sync.Mutex // serialize overlapping PiP enter/leave transitions
}

func openVideo(win *mygo.Window, url string, autoplay, live bool) (videoEngine, error) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		opts := mpvOpenOptions(autoplay, live, mygo.Network.Status())
		if video, err := openMPV(win, url, opts, live); err == nil {
			return video, nil
		}
	}
	return openSystemVideo(win, url, autoplay)
}

// The session proxy handles credentials and forwards each request as-is.
// Only mygo-player schedules parallel ranges and HLS segment read-ahead.
func mpvOpenOptions(autoplay, live bool, network mygo.NetworkStatus) mpv.OpenOptions {
	return mpv.OpenOptions{
		Paused:              !autoplay,
		NetworkAcceleration: !live && network.Online && !network.Metered,
	}
}

func openMPV(win *mygo.Window, url string, opts mpv.OpenOptions, live bool) (*mpvVideo, error) {
	v := &mpvVideo{}
	if !live {
		v.cached = ui.NewSignalFunc([]mpv.CacheRange(nil), slices.Equal[[]mpv.CacheRange])
	}
	preventSleep := false
	// iOS reports a suspend even while PiP is visible. The shell handles
	// lock and background pauses there, independently of the GLES guard.
	pauseOnLock := runtime.GOOS != "ios"
	extra := mpvExtraOptions(live, opts.NetworkAcceleration)
	if runtime.GOOS == "ios" {
		extra["screenshot-sw"] = "yes"
	}
	player, err := mpv.New(mpv.Options{
		PreventSleep:      &preventSleep,
		PauseOnLockScreen: &pauseOnLock,
		ExtraOptions:      extra,
		OnStateChange: func() {
			if v.destroyed.Load() {
				return
			}
			// Close waits for the mpv event loop. Never make that loop wait
			// for the UI thread, even when Open reports a change inline.
			win.Update(func() {
				if v.onState != nil && !v.destroyed.Load() {
					snap := v.Snapshot()
					if v.cached != nil {
						v.cached.Set(snap.CachedRanges)
						if v.cmds != nil {
							v.cmds.Rebuffer(snap, time.Now())
						}
					}
					v.seeking, v.buffering = mpvSeekFlags(snap)
					v.onState(mpvState(snap))
				}
			})
		},
	})
	if err != nil {
		return nil, err
	}
	v.Player = player
	v.cmds = newMPVCommandQueue(player, &v.buffer)
	if err := player.Open(url, opts); err != nil {
		v.destroyed.Store(true)
		v.cmds.Close()
		<-v.cmds.done
		return nil, err
	}
	return v, nil
}

func mpvState(s mpv.Snapshot) videoplayer.State {
	st := videoplayer.State{
		Position: s.Position, Duration: s.Duration,
		Width: s.VideoWidth, Height: s.VideoHeight,
	}
	switch s.State {
	case mpv.StatePlaying, mpv.StatePaused, mpv.StateBuffering, mpv.StateEnded:
		st.Ready = true
		st.Playing = s.State == mpv.StatePlaying
		st.Ended = s.State == mpv.StateEnded
	case mpv.StateError:
		// A demuxer error may contain a source URL. Keep it out of the UI.
		st.Error = "播放失败，检查网络后重试"
	}
	return st
}

type asyncSurfacePlayer struct{ v *mpvVideo }

func (p asyncSurfacePlayer) Snapshot() mpv.Snapshot { return p.v.Snapshot() }
func (p asyncSurfacePlayer) SetPropertyString(name, value string) error {
	if p.v.cmds != nil && name == "android-surface-size" && value == "0x0" {
		p.v.cmds.SurfaceRedraw()
		return nil
	}
	return p.v.SetPropertyString(name, value)
}

func (v *mpvVideo) view() ui.Element {
	video := mpv.View(v.Player)
	if runtime.GOOS == "android" {
		watchAndroidSurface(video, asyncSurfacePlayer{v})
	}
	return video
}

// A paused SurfaceView can still hold the old buffer after rotation.
// Once Android has applied the new layout, 0x0 asks libmpv to read the
// native window size and redraw the same frame without seeking.
func watchAndroidSurface(video ui.Element, player interface {
	Snapshot() mpv.Snapshot
	SetPropertyString(string, string) error
}) {
	c := ui.Current()
	ui.Watch(video.Size().Get, func(size, _ ui.Size) {
		if size.Width <= 0 || size.Height <= 0 || !player.Snapshot().Paused {
			return
		}
		ui.OnCleanup(c.After(50*time.Millisecond, func() {
			if player.Snapshot().Paused && !c.WindowHidden().Peek() {
				_ = player.SetPropertyString("android-surface-size", "0x0")
			}
		}))
	})
}

func (v *mpvVideo) OnState(fn func(videoplayer.State)) { v.onState = fn }

func (v *mpvVideo) engineSeekState() (seeking, buffering bool) {
	return v.seeking, v.buffering
}

func (v *mpvVideo) Play() {
	if v.cmds != nil {
		v.cmds.Play()
		return
	}
	if v.Player != nil {
		_ = v.Player.Play()
	}
}

func (v *mpvVideo) Pause() {
	if v.cmds != nil {
		v.cmds.Pause()
		return
	}
	if v.Player != nil {
		_ = v.Player.Pause()
	}
}

func (v *mpvVideo) Seek(pos time.Duration) {
	if v.cmds != nil {
		v.cmds.Seek(pos)
		return
	}
	if v.Player != nil {
		v.buffer.reset(v.Player)
		_ = v.Player.Seek(pos)
	}
}

func (v *mpvVideo) SeekFast(pos time.Duration) {
	if v.cmds != nil {
		v.cmds.SeekFast(pos)
		return
	}
	if v.Player != nil {
		v.buffer.reset(v.Player)
		_ = v.Player.SeekFast(pos)
	}
}

func (v *mpvVideo) SetVolume(level float64) {
	if v.cmds != nil {
		v.cmds.SetVolume(level * 100)
		return
	}
	if v.Player != nil {
		_ = v.Player.SetVolume(level * 100)
	}
}

func (v *mpvVideo) SetRate(rate float64) {
	if v.cmds != nil {
		v.cmds.SetRate(rate)
		return
	}
	if v.Player != nil {
		// The native rate control also resumes after a hold-to-rewind pause.
		if err := v.SetSpeed(rate); err == nil {
			if s := v.Snapshot(); s.Paused && !s.EOF {
				v.Play()
			}
		}
	}
}

func (v *mpvVideo) Destroy() {
	v.onState = nil
	v.seeking, v.buffering = false, false
	v.destroyed.Store(true)
	if v.cmds != nil {
		v.cmds.Close()
		return
	}
	if v.Player != nil {
		_ = v.Close()
	}
}
