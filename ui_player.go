// The player page （播放页）.
// Portrait: a back button and a slim bar (play, progress, danmaku,
// fullscreen) sit over the 16:9 stage. Below it are the title, a danmaku
// capsule, episodes and sources. Fullscreen is landscape: play stays in
// the center, with 10-second skips beside it and the lock on the right.
// Danmaku on the stage only toggles once
// comments are loaded; matching lives on the portrait page and in
// the landscape drawer. Video goes through the official videoplayer
// plugin fed by playback.Open. Live channels
// use the same stage without episodes, sources or danmaku.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/mediaserver"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

const (
	panelNone = iota
	panelDanmaku
	panelEpisodes
	panelSpeed
	panelMore
)

type playerState struct {
	// What is playing (VOD).
	title              string
	pic                string
	detail             catalog.Detail
	sources            []detailSource
	srcIdx             int
	lineIdx            int
	epIdx              int
	epsOpen            bool
	srcOpen            bool
	lineOpen           bool
	epRevealed         int
	epScroll           ui.ScrollState
	fav                bool
	fromTab            int
	resumeLookupCancel context.CancelFunc
	closing            bool

	// Live playback (no episodes, no history, no danmaku match).
	live     bool
	liveName string
	liveURL  string
	liveHdrs map[string]string

	mediaSession  *mediaserver.Session
	mediaSeriesID string
	resumeTarget  float64

	needsSourceDetail bool // selected source has no loaded detail yet

	// Engine wiring.
	opened       *playback.Opened
	player       *videoplayer.Player
	vp           videoplayer.State
	bufferAfter  time.Time // zero when playback is not requested
	bufferSpeed  bufferDownloadSample
	opening      bool
	openErr      string
	recorder     *playback.Recorder
	startPos     float64
	seeked       bool
	rate         float64
	seekPos      float64
	episodeCtx   context.Context
	cancel       context.CancelFunc
	releaseAwake func()

	// Chrome.
	fullscreen         bool
	locked             bool
	panel              int
	controlsUntil      time.Time
	pictureTap         pictureTap
	pictureInput       pictureGesture
	levels             playbackLevels
	levelsReady        bool
	brightnessAdjusted bool
	volumeAdjusted     bool
	volume             float64
	backgroundPaused   bool

	// Danmaku.
	dmPrefs      danmakuPrefs
	dmRaw        []danmaku.Comment
	dmScreen     danmaku.Screen
	dmStatus     string
	dmSource     danmaku.Episode
	dmSuggested  *danmaku.Episode
	dmCandidates []danmaku.Episode
	dmQuery      string
	dmEp         string
	dmQueryKey   string
	dmSearching  bool
	dmPicking    bool
	dmOffset     float64 // seconds, session-only
	dmCounts     map[string]int
	dmCounting   int
	// anchorPos was vp.Position at anchorAt. Between the player's
	// few-times-a-second reports, danmaku keeps moving from this.
	anchorPos       time.Duration
	anchorAt        time.Time
	clockRateAdjust float64
	dmMeasureFn     func(string) float32
	dmMeasureSize   float32
	dmMeasureOp     uint8
	dmLayouts       map[string]*dmLayoutEntry
	dmLayoutSize    float32
	dmLayoutOp      uint8
	dmLayoutGen     uint32
}

func (s *shell) launchPlayer(p *playerState) {
	p.rate = 1
	p.controlsUntil = time.Now().Add(4 * time.Second)
	s.player = p
	s.loadDanmakuPrefs(p)
	s.openCurrentEpisode(p)
}

// openPlayerFromDetail starts playback of the detail page's
// selected line/episode, resuming when it is the saved point.
func (s *shell) openPlayerFromDetail(d *detailState) {
	if _, ok := d.currentEpisode(); !ok {
		return
	}
	startPos := 0.0
	if d.isResumeEpisode() {
		startPos = d.resume.Position
	}
	s.launchPlayer(&playerState{
		title: d.detail.Name, pic: d.detail.Pic, detail: d.detail,
		sources: d.sources, srcIdx: d.srcIdx, lineIdx: d.lineIdx, epIdx: d.epIdx,
		epRevealed: -1, fav: d.fav, fromTab: d.fromTab, startPos: startPos,
	})
}

// openLivePlayer starts one live channel in the player page.
func (s *shell) openLivePlayer(ch liveChannelRow) {
	if len(ch.Streams) == 0 {
		s.live.notice = "这个频道没有可播的地址"
		return
	}
	s.launchPlayer(&playerState{
		live: true, liveName: ch.Name, title: ch.Name,
		liveURL: ch.Streams[0].URL, liveHdrs: ch.Streams[0].Headers, fromTab: tabLive,
	})
}

func (s *shell) openMediaPlayer(session mediaserver.Session, seriesID, title string, episodes []catalog.Episode, index int) {
	s.launchPlayer(&playerState{
		title: title, mediaSession: &session, mediaSeriesID: seriesID,
		detail: catalog.Detail{Sources: []catalog.Source{{Name: session.Product.DisplayName(), Episodes: episodes}}},
		epIdx:  index, epRevealed: -1, fromTab: s.tab,
	})
}

func (p *playerState) currentSource() (detailSource, bool) {
	if p.srcIdx < 0 || p.srcIdx >= len(p.sources) {
		return detailSource{}, false
	}
	return p.sources[p.srcIdx], true
}

func (p *playerState) currentLine() (catalog.Source, bool) {
	if p.lineIdx < 0 || p.lineIdx >= len(p.detail.Sources) {
		return catalog.Source{}, false
	}
	return p.detail.Sources[p.lineIdx], true
}

func (p *playerState) currentEpisode() (catalog.Episode, bool) {
	line, ok := p.currentLine()
	if !ok || p.epIdx < 0 || p.epIdx >= len(line.Episodes) {
		return catalog.Episode{}, false
	}
	return line.Episodes[p.epIdx], true
}

func (p *playerState) beginPlayerRequest() context.Context {
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.episodeCtx = ctx
	p.cancel = cancel
	p.opening = true
	p.openErr = ""
	return ctx
}

// openCurrentEpisode resolves the current episode (or live stream)
// to a proxy URL and starts the engine.
func (s *shell) openCurrentEpisode(p *playerState) {
	s.openEpisode(p, false)
}

func (s *shell) openEpisode(p *playerState, keepStartPosition bool) {
	ctx := p.beginPlayerRequest()
	p.seeked = false
	p.resumeTarget = 0
	p.vp = videoplayer.State{}
	p.dmStatus = danmakuStatusText("", 0, nil)
	p.dmSource, p.dmSuggested, p.dmCandidates = danmaku.Episode{}, nil, nil
	p.dmSearching, p.dmPicking = false, false
	p.dmCounts, p.dmCounting = nil, 0
	s.setDanmakuComments(p, nil)
	var req playback.EpisodeRequest
	var siteVideoID string
	ep, _ := p.currentEpisode()
	if !p.live && p.mediaSession == nil {
		src, _ := p.currentSource()
		siteVideoID = src.videoID
		line, _ := p.currentLine()
		req = playback.EpisodeRequest{
			ConfigID: src.configID, Platform: library.CurrentPlatform(),
			Entry: src.entry, Line: line.Name, Episode: ep,
		}
		if src.entry.Config != nil {
			req.Parsers = src.entry.Config.Parsers
		}
	}
	startPosition := p.startPos
	go func() {
		var opened *playback.Opened
		var err error
		switch {
		case p.live:
			opened, err = s.playback.Open(ctx, catalog.Playback{URL: p.liveURL, Headers: p.liveHdrs}, nil)
		case p.mediaSession != nil:
			var savedPosition float64
			opened, savedPosition, err = s.playback.OpenMedia(ctx, *p.mediaSession, ep.ID)
			if !keepStartPosition {
				startPosition = savedPosition
			}
		default:
			opened, err = s.playback.OpenEpisode(ctx, req)
			if err == nil && !keepStartPosition && startPosition <= 0 {
				startPosition = s.playback.SiteEpisodePosition(req.ConfigID, req.Entry.Site.Key, siteVideoID, req.Line, req.Episode.Name)
			}
		}
		s.update(func() {
			if s.player != p || p.episodeCtx != ctx {
				if opened != nil {
					opened.Close()
				}
				return
			}
			p.opening = false
			if err != nil {
				if ctx.Err() == nil {
					p.openErr = playerErrorText(err)
					if errors.Is(err, mediaserver.ErrDirectPlay) || errors.Is(err, mediaserver.ErrUnauthorized) ||
						errors.Is(err, mediaserver.ErrNotVideo) {
						p.openErr = err.Error()
					}
				}
				return
			}
			p.opened = opened
			p.startPos = startPosition
			s.startEngine(p, opened)
			if p.player == nil {
				return
			}
			if p.mediaSession != nil {
				episode := ep.Name
				if episode == p.title {
					episode = ""
				}
				p.recorder = s.playback.RecordStart(playback.HistoryRef{
					ServerID: p.mediaSession.ServerID, UserID: p.mediaSession.UserID, SeriesID: p.mediaSeriesID, MediaProduct: p.mediaSession.Product,
					VideoID: ep.ID, Name: p.title, Episode: episode,
				}, p.startPos)
				s.loadDanmaku(p, opened)
			} else if !p.live {
				src, _ := p.currentSource()
				line, _ := p.currentLine()
				ep, _ := p.currentEpisode()
				p.recorder = s.playback.RecordStart(playback.HistoryRef{
					ConfigID: src.configID, Entry: src.entry, VideoID: src.videoID,
					Name: p.title, Pic: p.pic, Line: line.Name, Episode: ep.Name,
				}, p.startPos)
				s.loadDanmaku(p, opened)
			}
		})
	}()
}

// startEngine creates the videoplayer for one opened stream. On
// desktops the plugin reports ErrUnsupported — the page then shows
// the unsupported line instead of a black stage.
func (s *shell) startEngine(p *playerState, opened *playback.Opened) {
	if s.win == nil {
		p.openErr = "播放器还没准备好"
		return
	}
	autoplay := !s.playbackInactive && !p.backgroundPaused
	player, err := videoplayer.New(s.win, opened.URL, videoplayer.Options{AutoPlay: autoplay})
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			p.openErr = "这个设备上播放器还用不了，在手机上打开试试"
		} else {
			p.openErr = playerErrorText(err)
		}
		return
	}
	p.player = player
	if autoplay {
		p.bufferAfter = time.Now().Add(playerStartBufferDelay)
		if p.volumeAdjusted {
			player.SetVolume(p.playerVolume())
		}
	}
	p.updateScreenAwake(autoplay, mygo.Power.KeepAwake)
	s.loadPlaybackLevels(p)
	win := s.win
	player.OnState(func(st videoplayer.State) {
		// OnState runs on the UI thread. Invalidate coalesces status changes
		// with the frame already requested by controls or danmaku.
		if s.player != p || p.player != player || p.closing {
			return
		}
		// Android can accept Pause only after preparation, which also starts autoplay.
		if st.Playing && (!p.playRequested() || s.playbackInactive) {
			if p.backgroundPaused {
				player.SetVolume(0)
			}
			player.Pause()
		}
		if p.vp == st {
			return
		}
		// A play request made while Android was preparing could not start it.
		if !p.vp.Ready && st.Ready && !st.Playing && p.playRequested() && !s.playbackInactive {
			player.Play()
		}
		now := time.Now()
		prev := p.vp
		if st.Playing && !prev.Playing && p.playRequested() && !s.playbackInactive && p.rate > 0 && p.rate != 1 {
			player.SetRate(p.rate)
		}
		if st.Ready && !prev.Ready && !p.live {
			go prepareResumeFrame()
		}
		wasBuffering := p.playRequested() && !p.bufferAfter.IsZero() && !now.Before(p.bufferAfter)
		p.updatePlaybackProgress(st, now)
		p.updateScreenAwake(p.playRequested() && !s.playbackInactive, mygo.Power.KeepAwake)
		clockJumped := p.syncPlaybackClock(prev, st, now)
		p.seekPos = st.Position.Seconds()
		if st.Ready && !p.backgroundPaused && p.needsResumeSeek() {
			p.seekPlayback(player, time.Duration(p.startPos*float64(time.Second)))
			p.resumeTarget = p.startPos
		} else if p.resumeTarget > 0 && st.Position.Seconds() >= p.resumeTarget-min(2, p.resumeTarget/2) {
			p.resumeTarget = 0
		}
		if p.recorder != nil && p.canRecordPosition() {
			p.recorder.Progress(st.Position.Seconds(), st.Duration.Seconds(), st.Ended)
		}
		if st.Ended && !p.live && !s.playbackInactive && !p.backgroundPaused {
			s.advanceEpisode(p)
		}
		isBuffering := p.playRequested() && !p.bufferAfter.IsZero() && !now.Before(p.bufferAfter)
		if p.needsStateInvalidate(prev, st, wasBuffering, isBuffering, clockJumped, s.controlsVisible(p)) {
			win.Invalidate()
		}
	})
}

// advanceEpisode plays the next episode in the line when one ends
// (the desktop's auto-next).
func (s *shell) advanceEpisode(p *playerState) {
	line, ok := p.currentLine()
	if !ok || p.epIdx+1 >= len(line.Episodes) {
		return
	}
	s.switchPlayerEpisode(p.epIdx + 1)
}

// switchPlayerEpisode flushes the old episode before looking up the new position.
func (s *shell) switchPlayerEpisode(idx int) {
	p := s.player
	if p == nil || p.closing || p.live || p.needsSourceDetail {
		return
	}
	s.teardownEngine(p)
	p.epIdx = idx
	p.startPos = 0
	s.openCurrentEpisode(p)
}

// switchPlayerSource switches the detail source mid-playback,
// keeping the same-named/numbered episode and its position (the
// desktop rule); the detail reloads from the new source.
func (s *shell) switchPlayerSource(idx int) {
	p := s.player
	if p == nil || p.closing || p.live || idx == p.srcIdx || idx < 0 || idx >= len(p.sources) {
		return
	}
	p.srcIdx = idx
	s.loadPlayerSource(p)
}

func (s *shell) loadPlayerSource(p *playerState) {
	keepEp := ""
	if ep, ok := p.currentEpisode(); ok {
		keepEp = ep.Name
	}
	keepPos := p.vp.Position.Seconds()
	if !p.canRecordPosition() {
		keepPos = p.startPos
	}
	src := p.sources[p.srcIdx]
	ctx := p.beginPlayerRequest()
	p.needsSourceDetail = true
	s.teardownEngine(p)
	go func() {
		detail, err := s.svc.Detail(ctx, src.configID, src.entry, src.videoID)
		s.update(func() {
			if s.applyPlayerSource(p, ctx, detail, err, keepEp, keepPos) {
				s.openCurrentEpisode(p)
			}
		})
	}()
}

func (s *shell) applyPlayerSource(p *playerState, ctx context.Context, detail catalog.Detail, err error, keepEp string, keepPos float64) bool {
	if s.player != p || p.episodeCtx != ctx || ctx.Err() != nil {
		return false
	}
	if err != nil {
		p.opening = false
		p.openErr = detailErrorText(err)
		return false
	}
	p.needsSourceDetail = false
	p.detail = detail
	p.lineIdx, p.epIdx, p.startPos = 0, 0, 0
	if keepEp != "" {
		for li, line := range detail.Sources {
			if ei := episodeIndexByName(line.Episodes, keepEp); ei >= 0 {
				p.lineIdx, p.epIdx, p.startPos = li, ei, keepPos
				break
			}
		}
	}
	p.epRevealed = -1
	return true
}

func (p *playerState) canRecordPosition() bool {
	return !p.backgroundPaused && p.vp.Ready && p.resumeTarget == 0 && !p.needsResumeSeek()
}

func (p *playerState) needsResumeSeek() bool {
	return !p.seeked && p.startPos > 0 &&
		(p.vp.Duration <= 0 || p.startPos < p.vp.Duration.Seconds()-store.HistoryEndSlackSeconds)
}

// teardownEngine stops the engine, flushes history and unmounts
// the proxy session (player first, per playback.Opened's contract).
func (s *shell) teardownEngine(p *playerState) {
	s.teardownEngineWithThumbnail(p, nil)
}

func (s *shell) teardownEngineWithThumbnail(p *playerState, thumbnail []byte) {
	p.pictureTap = pictureTap{}
	p.pictureInput = pictureGesture{}
	p.bufferAfter = time.Time{}
	p.bufferSpeed = bufferDownloadSample{}
	p.updateScreenAwake(false, mygo.Power.KeepAwake)
	if p.recorder != nil {
		if p.canRecordPosition() {
			p.recorder.FinishWithThumbnail(p.vp.Position.Seconds(), p.vp.Duration.Seconds(), p.vp.Ended, thumbnail)
		}
		p.recorder = nil
	}
	if p.player != nil {
		p.player.Destroy()
		p.player = nil
	}
	if p.opened != nil {
		p.opened.Close()
		p.opened = nil
	}
}

func (p *playerState) updateScreenAwake(awake bool, keepAwake func(string, bool) func()) {
	if awake {
		if p.releaseAwake == nil {
			p.releaseAwake = keepAwake("小幕正在播放", true)
		}
	} else if p.releaseAwake != nil {
		p.releaseAwake()
		p.releaseAwake = nil
	}
}

func (s *shell) closePlayer() {
	p := s.player
	if p == nil || p.closing {
		return
	}
	p.closing = true
	if p.resumeLookupCancel != nil {
		p.resumeLookupCancel()
	}
	if p.player != nil && p.recorder != nil && p.vp.Ready && p.vp.Error == "" && p.canRecordPosition() &&
		p.vp.Position > 0 && !p.vp.Ended && mygo.Native("playbackcontrols").Available() {
		recorder := p.recorder
		width, height := p.vp.Width, p.vp.Height
		go func() {
			frame := captureResumeFrame(width, height)
			s.update(func() {
				if s.player == p {
					if p.recorder != recorder {
						frame = nil
					}
					s.finishClosePlayer(p, frame)
				}
			})
		}()
		return
	}
	s.finishClosePlayer(p, nil)
}

func (s *shell) finishClosePlayer(p *playerState, thumbnail []byte) {
	if p.cancel != nil {
		p.cancel()
	}
	s.teardownEngineWithThumbnail(p, thumbnail)
	p.restorePlaybackBrightness()
	if p.fullscreen {
		s.exitFullscreen(p)
	}
	s.player = nil
	s.loadContinueWatching()
}

// --- danmaku ---

func (s *shell) loadDanmakuPrefs(p *playerState) {
	prefs := defaultDanmakuPrefs()
	get := func(key string, out any) { _, _ = s.svc.GetSetting(key, out) }
	get(app.SettingDanmakuEnabled, &prefs.Enabled)
	get(app.SettingDanmakuSize, &prefs.Size)
	get(app.SettingDanmakuOpacity, &prefs.Opacity)
	get(app.SettingDanmakuSpeed, &prefs.Speed)
	get(app.SettingDanmakuArea, &prefs.Area)
	get(app.SettingDanmakuDensity, &prefs.Density)
	get(app.SettingDanmakuHideTop, &prefs.HideTop)
	get(app.SettingDanmakuHideBottom, &prefs.HideBottom)
	get(app.SettingDanmakuHideColor, &prefs.HideColor)
	get(app.SettingDanmakuMergeRepeat, &prefs.MergeRepeat)
	get(app.SettingDanmakuProtectSubtitle, &prefs.ProtectSubtitle)
	get(app.SettingDanmakuBlocked, &prefs.Blocked)
	p.dmPrefs = prefs.normalized()
	rows, gap := danmakuDensityParams(p.dmPrefs.Density)
	p.dmScreen.SetDensity(rows, gap)
}

// loadDanmaku runs the desktop order: the site's own danmaku
// address first, then title+episode matching.
func (s *shell) loadDanmaku(p *playerState, opened *playback.Opened) {
	if !p.dmPrefs.Enabled {
		p.dmStatus = "弹幕已关闭"
		return
	}
	ep, _ := p.currentEpisode()
	title, epName := p.title, ep.Name
	ctx := p.episodeCtx
	go func() {
		if opened.Danmaku != "" {
			if comments, err := s.svc.DanmakuLoadSource(ctx, opened.Danmaku); err == nil && len(comments) > 0 {
				s.update(func() {
					if s.player == p && p.opened == opened && len(p.dmRaw) == 0 {
						s.setDanmakuComments(p, comments)
						p.dmSource, p.dmStatus = danmaku.Episode{Anime: title, Name: epName}, ""
					}
				})
				return
			}
		}
		result, err := s.svc.DanmakuMatch(ctx, title, epName)
		s.update(func() {
			if s.player != p || p.opened != opened || len(p.dmRaw) > 0 {
				return
			}
			p.dmCandidates = result.Candidates
			p.dmSuggested = result.Episode
			p.dmStatus = danmakuStatusText(result.Status, len(result.Comments), err)
			if err == nil && result.Status == app.DanmakuMatched && len(result.Comments) > 0 {
				s.setDanmakuComments(p, result.Comments)
				p.dmSource, p.dmStatus, p.dmSuggested = *result.Episode, "", nil
				p.rememberDanmakuCount(p.dmSource.ID, len(result.Comments))
			}
		})
	}()
}

func (s *shell) setDanmakuComments(p *playerState, comments []danmaku.Comment) {
	p.dmRaw = comments
	p.dmScreen.Reset(filterDanmaku(comments, p.dmPrefs))
	p.dmLayouts = nil
}

// refilterDanmaku reapplies display filters after a prefs change.
func (s *shell) refilterDanmaku(p *playerState) {
	rows, gap := danmakuDensityParams(p.dmPrefs.Density)
	p.dmScreen.SetDensity(rows, gap)
	p.dmScreen.Reset(filterDanmaku(p.dmRaw, p.dmPrefs))
}

// --- view ---

func (s *shell) playerView(c *ui.Context) {
	p := s.player
	if p.fullscreen {
		s.playerStage(c, p, true)
		return
	}
	if s.player != p {
		return
	}
	// The page padding has already cleared the status inset, so the
	// 16:9 stage starts on the gradient rather than under the clock.
	s.playerStage(c, p, false)
	if s.player != p {
		return
	}
	// The indicator is an overlay, so a visible bar slices the
	// danmaku capsule and the section actions on the right.
	pageScroll(c).Scrollbars(false).Children(func() {
		ui.Column(c).FillWidth().Padding(0, 0, 28, 0).Children(func() {
			s.playerBelow(c, p)
		})
	})
}

// playerStage is the video area with danmaku overlay and controls.
// Portrait: 16:9 at the top of the page. Fullscreen: the landscape window.
func (s *shell) playerStage(c *ui.Context, p *playerState, fullscreen bool) {
	width, height := c.Size()
	top, right, bottom, left := c.SafeArea()
	blocked := p.opening || p.openErr != "" || p.vp.Error != ""
	split := fullscreen && !blocked && p.hasLandscapeDrawer()
	doubleTap := !blocked && !p.closing && !c.WindowHidden() &&
		p.player != nil && p.pictureGesturesAvailable()
	if !doubleTap {
		p.pictureTap = pictureTap{}
	}
	gestures := doubleTap && width > 0
	if !gestures && p.player != nil && !p.pictureInput.started.IsZero() {
		p.finishPictureGesture(c.Now(), p.player, false)
	}
	pictureWidth := width
	if split {
		pictureWidth = landscapePictureWidth(width, left, right)
	}
	stage := ui.Box(c).FillWidth().Background(colVideoBG).Clip()
	if fullscreen {
		stage.Fill()
		height -= top
	} else {
		stage.AspectRatio(16.0 / 9.0).Shrink(0)
		height = width * 9 / 16
	}
	stage.Children(func() {
		frameTop, frameBottom := float32(0), float32(0)
		if split {
			frameTop = landscapeHeaderBand
			frameBottom = landscapeFrameBottom(bottom)
		}
		picture := ui.Box(c.Key("player-picture")).Absolute().Left(0).Top(frameTop).Bottom(frameBottom).Width(pictureWidth).Clip()
		picture.Children(func() {
			if blocked {
				s.playerStageNotice(c, p)
			} else if p.player != nil {
				playerVideo(c, p, pictureWidth, max(0, height-frameTop-frameBottom))
				if p.dmPrefs.Enabled && !p.live {
					s.danmakuOverlay(c, p)
				}
			}
			playerScrims(c)
			if !blocked && !p.locked {
				tap := ui.Box(c.Key("player-picture-input")).Absolute().Left(0).Right(0).Top(0).Bottom(0)
				handled := gestures && p.handlePictureGesture(c, tap, pictureWidth, height-frameTop-frameBottom, p.player, p.applyPictureLevel)
				var single, double bool
				if doubleTap {
					single, double = p.pictureTap.update(c, tap, handled)
				} else {
					single = tap.Clicked() && !handled
				}
				if double {
					s.togglePlay(p)
				} else if single {
					if split {
						p.panel = panelNone
						p.controlsUntil = time.Now().Add(4 * time.Second)
					} else if time.Now().Before(p.controlsUntil) && p.vp.Playing {
						p.controlsUntil = time.Time{}
					} else {
						p.controlsUntil = time.Now().Add(4 * time.Second)
					}
				}
			}
			if p.pictureInput.showing() {
				p.showPictureGesture(c)
				return
			}
			buffering := !blocked && p.showBuffering(c)
			if p.locked {
				s.playerLockButton(c, p)
				return
			}
			if !blocked && !s.controlsVisible(p) {
				return
			}
			if !blocked && p.vp.Playing && p.panel == panelNone && p.controlsUntil.After(c.Now()) {
				c.After(p.controlsUntil.Sub(c.Now()))
			}
			if !split {
				s.playerTitleRow(c, p, fullscreen, right)
			}
			if p.panel == panelNone {
				s.playerQualityBadge(c, p)
			}
			if fullscreen && !blocked {
				if !buffering {
					s.playerCenterControls(c, p)
				}
				s.playerLockButton(c, p)
			}
		})
		if s.player != p || blocked || p.locked || p.pictureInput.showing() || !s.controlsVisible(p) {
			return
		}
		if split && p.hasLandscapeDrawer() {
			ui.Box(c).Absolute().Left(0).Right(0).Top(0).Height(landscapeHeaderBand).
				Background(colVideoBG).PassThrough()
			s.playerTitleRow(c, p, true, width-pictureWidth)
			s.landscapeDrawer(c, p, pictureWidth)
			if bottom > 120 {
				return // Keep the transport row clear of the drawer while typing.
			}
		}
		s.playerBottomBar(c, p, fullscreen)
		if fullscreen && p.panel == panelSpeed {
			s.fullscreenPanel(c, p)
		}
	})
}

func playerScrims(c *ui.Context) {
	ui.Box(c).Absolute().Left(0).Right(0).Top(0).Height(64).LinearGradient(topBarGradient).PassThrough()
	ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(72).LinearGradient(botBarGradient).PassThrough()
}

func playerVideo(c *ui.Context, p *playerState, width, height float32) {
	video := ui.WebView(c, p.player).PassThrough()
	// Native video is composited through its view. Keep the letterbox in the
	// painted stage so it uses the player's black background.
	rect := fitRect(ui.Rect{W: width, H: height}, p.vp.Width, p.vp.Height)
	video.Absolute().Left(rect.X).Top(rect.Y).Size(rect.W, rect.H)
}

func stageCenter(c *ui.Context) ui.Element {
	return ui.Column(c).Absolute().Left(16).Right(16).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).Gap(8).PassThrough()
}

func (s *shell) playerStageNotice(c *ui.Context, p *playerState) {
	stageCenter(c).Children(func() {
		message := p.openErr
		if p.opening {
			message = "正在打开…"
		} else if message == "" {
			message = "播放失败，检查网络后重试"
		}
		ui.Text(c, message).FontSize(15).TextColor(colText).TextAlign(ui.Center).MaxLines(2)
		if !p.opening && ui.Button(c, "重试").Clicked() {
			if p.needsSourceDetail {
				s.loadPlayerSource(p)
			} else if p.backgroundPaused {
				s.resumeInterruptedPlayback(p)
			} else {
				s.teardownEngine(p)
				s.openCurrentEpisode(p)
			}
		}
	})
}

func (s *shell) controlsVisible(p *playerState) bool {
	return p.panel != panelNone || p.backgroundPaused || !p.vp.Playing || time.Now().Before(p.controlsUntil)
}

func (s *shell) togglePlay(p *playerState) {
	if p.player == nil || p.closing {
		return
	}
	// A tap in the foreground is still usable if the active event was missed.
	s.setPlaybackInactive(false)
	p.controlsUntil = time.Now().Add(4 * time.Second)
	if p.backgroundPaused {
		s.resumeInterruptedPlayback(p)
		return
	}
	if p.playRequested() {
		p.bufferAfter = time.Time{}
		p.player.Pause()
	} else {
		p.bufferAfter = time.Now().Add(playerStartBufferDelay)
		p.player.SetVolume(p.playerVolume())
		p.player.Play()
	}
	p.updateScreenAwake(p.playRequested(), mygo.Power.KeepAwake)
	s.win.Invalidate()
}

func (s *shell) resumeInterruptedPlayback(p *playerState) {
	s.setPlaybackInactive(false)
	// Reopen the stream and audio session after an interruption.
	s.teardownEngine(p)
	p.backgroundPaused = false
	s.openEpisode(p, true)
}

func (p *playerState) displayTitle() string {
	if p.live {
		return p.liveName
	}
	if ep, ok := p.currentEpisode(); ok && ep.Name != "" && (p.mediaSession == nil || ep.Name != p.title) {
		return p.title + " · " + ep.Name
	}
	return p.title
}

const (
	landscapeHeaderTop  = 12
	landscapeHeaderSize = 34
	landscapeHeaderBand = landscapeHeaderTop + landscapeHeaderSize
	// landscapeTransportBar matches the fullscreen transport row:
	// 10px top padding, 36px controls, 12px bottom padding.
	landscapeTransportBar = 58
)

func (s *shell) playerTitleRow(c *ui.Context, p *playerState, fullscreen bool, right float32) {
	_, _, _, left := c.SafeArea()
	// The stage itself begins below the status inset, so this row
	// only keeps the notch clear on the sides.
	row := ui.Row(c).Absolute().Left(left).Right(right).Top(0).Padding(8, 14, 8, 14).
		Gap(10).AlignItems(ui.Center).PassThrough()
	if fullscreen {
		row.Top(landscapeHeaderTop).Padding(0, 14)
	}
	row.Children(func() {
		if fullscreen {
			back := playerCircleButton(c, landscapeHeaderSize, "退出全屏", func() {
				ui.Text(c, "‹").FontSize(22).TextColor(colText)
			})
			if back.Clicked() {
				s.exitFullscreen(p)
			}
		} else if backControl(c, "返回").Clicked() {
			s.closePlayer()
		}
		if fullscreen || p.live {
			ui.Text(c, p.displayTitle()).FontSize(14).Bold().TextColor(colText).
				TextShadow(0, 1, 4, colTextSh).Grow(1).Basis(0).MinWidth(0).SingleLine().MaxLines(1)
		}
	})
}

func (s *shell) playerQualityBadge(c *ui.Context, p *playerState) {
	if p.opening || p.openErr != "" || p.vp.Error != "" {
		return
	}
	label := p.qualityBadge()
	if label == "" {
		return
	}
	_, right, _, _ := c.SafeArea()
	ui.Text(c, label).FontSize(11).Bold().TextColor(colText).LetterSpacing(0.4).
		Background(ui.RGBA(13, 17, 28, 0.55)).Radius(6).Padding(3, 8).
		Absolute().Right(right + 14).Top(12)
}

// qualityBadge is the real picture class, never the mock's fixed 1080P.
// Once the player reports a frame size, that size wins. Before then, a
// source that named the rendition (4K, 原画, 高清) can stand in.
func (p *playerState) qualityBadge() string {
	if text := pixelQualityText(p.vp.Width, p.vp.Height); text != "" {
		return text
	}
	if p.opened == nil || p.opened.Stream < 0 || p.opened.Stream >= len(p.opened.Streams) {
		return ""
	}
	stream := p.opened.Streams[p.opened.Stream]
	if text := canonicalQuality(stream.Quality); text != "" {
		return text
	}
	if stream.IsOriginal {
		return "原画"
	}
	return strings.TrimSpace(stream.Label)
}

var canonicalQualities = map[string]string{
	"original": "原画", "origin": "原画", "raw": "原画",
	"4k": "4K", "uhd": "4K", "2160p": "4K",
	"2k": "2K", "qhd": "2K", "1440p": "2K",
	"fhd": "1080P", "1080p": "1080P", "1080": "1080P",
	"720p": "720P", "720": "720P",
	"480p": "480P", "480": "480P",
}

func canonicalQuality(q string) string {
	return canonicalQualities[strings.ToLower(strings.TrimSpace(q))]
}

// pixelQualityText names a frame by its short side. Only sizes that
// actually sit on a standard step use that step's name.
func pixelQualityText(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	lines := min(w, h)
	switch {
	case lines >= 2000:
		return "4K"
	case lines >= 1400 && lines < 1700:
		return "2K"
	case lines >= 1000 && lines <= 1200:
		return "1080P"
	case lines >= 700 && lines <= 780:
		return "720P"
	case lines >= 460 && lines <= 500:
		return "480P"
	default:
		return fmt.Sprintf("%dP", lines)
	}
}

// Player SVGs from Tabler Icons v3.34.1, under resources/icons/tabler/LICENSE.
//
//go:embed resources/icons/tabler/lock.svg
var playerLockedSVG []byte

//go:embed resources/icons/tabler/lock-open.svg
var playerUnlockedSVG []byte

//go:embed resources/icons/tabler/rewind-backward-10.svg
var playerRewindSVG []byte

//go:embed resources/icons/tabler/rewind-forward-10.svg
var playerForwardSVG []byte

var (
	playerLockedIcon   = ui.MustParseSVG(playerLockedSVG)
	playerUnlockedIcon = ui.MustParseSVG(playerUnlockedSVG)
	playerRewindIcon   = ui.MustParseSVG(playerRewindSVG)
	playerForwardIcon  = ui.MustParseSVG(playerForwardSVG)
)

func (s *shell) playerCenterControls(c *ui.Context, p *playerState) {
	ui.Row(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).
		Gap(28).PassThrough().Children(func() {
		if !p.live {
			s.playerNudge(c, p, false)
		}
		glyph, label := iconPlay, "播放"
		if p.playRequested() {
			glyph, label = iconPause, "暂停"
		}
		play := playerCircleButton(c, 64, label, func() { iconFill(c, 28, colText, glyph) })
		if play.Clicked() {
			s.togglePlay(p)
		}
		if !p.live {
			s.playerNudge(c, p, true)
		}
	})
}

func (s *shell) playerLockButton(c *ui.Context, p *playerState) {
	_, right, _, _ := c.SafeArea()
	icon, label := playerUnlockedIcon, "锁屏"
	if p.locked {
		icon, label = playerLockedIcon, "解锁"
	}
	ui.Column(c).Absolute().Right(16 + right).Top(0).Bottom(0).Justify(ui.Center).PassThrough().Children(func() {
		lock := playerCircleButton(c, 48, label, func() {
			ui.Icon(c, icon).Size(22, 22).TextColor(colText).PassThrough()
		})
		if lock.Clicked() {
			p.locked = !p.locked
			if p.locked {
				p.panel = panelNone
			} else {
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}
		}
	})
}

// The skip length matches the labels and the 10 drawn in the Tabler SVGs.
const playerNudgeStep = 10 * time.Second

func (s *shell) playerNudge(c *ui.Context, p *playerState, forward bool) {
	icon, label, delta := playerRewindIcon, "快退10秒", -playerNudgeStep
	if forward {
		icon, label, delta = playerForwardIcon, "快进10秒", playerNudgeStep
	}
	btn := playerCircleButton(c, 48, label, func() {
		ui.Icon(c, icon).Size(28, 28).TextColor(colText).PassThrough()
	})
	if btn.Clicked() {
		s.nudgePlayback(p, delta)
	}
}

func (s *shell) nudgePlayback(p *playerState, delta time.Duration) {
	if p.player == nil {
		return
	}
	p.seekPlayback(p.player, time.Duration(p.seekPos*float64(time.Second))+delta)
	p.controlsUntil = time.Now().Add(4 * time.Second)
}

func (s *shell) playerBottomBar(c *ui.Context, p *playerState, fullscreen bool) {
	_, right, bottom, left := c.SafeArea()
	bar := ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Padding(10, 16, 12, 16).
		Gap(14).AlignItems(ui.Center).PassThrough()
	if fullscreen {
		bar.Left(left + 14).Right(right + 14).Bottom(bottom + 12).Gap(12)
	}
	bar.Children(func() {
		if fullscreen && !p.live {
			s.playerSkip(c, p, -1)
		}
		s.playerPlayButton(c, p)
		if fullscreen && !p.live {
			s.playerSkip(c, p, 1)
		}
		s.playerSeek(c, p)
		if !p.live {
			s.playerDanmakuButton(c, p)
			if fullscreen {
				if ui.Text(c, playerRateText(p.rate)).FontSize(13).Bold().TextColor(colText).
					Padding(8, 4).Shrink(0).Role(ui.RoleButton).Label("倍速").Clicked() {
					s.cycleRate(p)
				}
				if ui.Text(c, "选集").FontSize(13).Bold().TextColor(colText).Padding(8, 4).Shrink(0).
					Role(ui.RoleButton).Clicked() {
					p.togglePanel(panelEpisodes)
				}
				if playerGlyphButton(c, "更多", iconMore, true).Clicked() {
					p.togglePanel(panelMore)
				}
			}
		}
		fsLabel := "全屏"
		if fullscreen {
			fsLabel = "退出全屏"
		}
		if playerGlyphButton(c, fsLabel, iconFullscreen, false).Clicked() {
			if fullscreen {
				s.exitFullscreen(p)
			} else {
				s.enterFullscreen(p)
			}
		}
	})
}

func (p *playerState) togglePanel(target int) {
	if p.panel == target {
		p.panel = panelNone
	} else {
		p.panel = target
	}
}

func (s *shell) playerPlayButton(c *ui.Context, p *playerState) {
	glyph, label := iconPlay, "播放"
	if p.playRequested() {
		glyph, label = iconPause, "暂停"
	}
	if playerGlyphButton(c, label, glyph, true).Clicked() {
		s.togglePlay(p)
	}
}

func (s *shell) playerSkip(c *ui.Context, p *playerState, dir int) {
	line, _ := p.currentLine()
	n := len(line.Episodes)
	label, glyph := "上一集", iconPrev
	disabled := p.epIdx <= 0
	next := p.epIdx - 1
	if dir > 0 {
		label, glyph = "下一集", iconNext
		disabled = n == 0 || p.epIdx+1 >= n
		next = p.epIdx + 1
	}
	btn := playerGlyphButton(c, label, glyph, true)
	if disabled {
		btn.Disabled(true).Opacity(0.35)
	} else if btn.Clicked() {
		s.switchPlayerEpisode(next)
	}
}

func (s *shell) playerSeek(c *ui.Context, p *playerState) {
	if p.live {
		ui.Box(c).Grow(1).Basis(0).MinWidth(0)
		return
	}
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(10).AlignItems(ui.Center).Children(func() {
		hi := max(p.vp.Duration.Seconds(), 1)
		fraction := min(max(p.seekPos/hi, 0), 1)
		seek := ui.SliderBase(c, &p.seekPos, 0, hi).Grow(1).Basis(0).MinWidth(0).
			Height(22).PaddingX(7).Label("播放进度")
		seek.Draw(func(paint *ui.Painter, r ui.Rect) {
			x0, x1 := r.X+7, r.X+r.W-7
			width := max(x1-x0, 0)
			trackY := r.Y + (r.H-4)/2
			paint.Fill(ui.Rect{X: x0, Y: trackY, W: width, H: 4}, ui.RGBA(255, 255, 255, 0.28), 2)
			fillW := width * float32(fraction)
			paint.Fill(ui.Rect{X: x0, Y: trackY, W: fillW, H: 4}, colAccent, 2)
			paint.Fill(ui.Rect{X: x0 + fillW - 6.5, Y: r.Y + (r.H-13)/2, W: 13, H: 13}, ui.RGB(255, 255, 255), 6.5)
		})
		if seek.Changed() && p.player != nil {
			p.seekPlayback(p.player, time.Duration(p.seekPos*float64(time.Second)))
			p.controlsUntil = time.Now().Add(4 * time.Second)
		}
		ui.Text(c, formatClock(p.vp.Position)+"/"+formatClock(p.vp.Duration)).FontSize(11).
			TextColor(ui.RGBA(255, 255, 255, 0.85)).Shrink(0)
	})
}

func (s *shell) playerDanmakuButton(c *ui.Context, p *playerState) {
	ready := len(p.dmRaw) > 0
	on := ready && p.dmPrefs.Enabled
	color := colText
	if on {
		color = colAccent
	}
	btn := ui.Box(c).Size(36, 36).Shrink(0).Role(ui.RoleButton).Label("弹幕")
	if !ready {
		btn.Opacity(0.45)
	}
	btn.Children(func() {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
			ui.Text(c, "弹").FontSize(14).Bold().TextColor(color)
		})
	})
	if btn.Clicked() && ready {
		s.toggleDanmaku(p)
	}
}

func playerGlyphButton(c *ui.Context, label string, draw iconDraw, filled bool) ui.Element {
	btn := ui.Column(c).Size(36, 36).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Role(ui.RoleButton).Label(label)
	btn.Children(func() {
		if filled {
			iconFill(c, 20, colText, draw)
		} else {
			iconBox(c, 21, colText, draw)
		}
	})
	return btn
}

func playerCircleButton(c *ui.Context, size float32, label string, glyph func()) ui.Element {
	btn := ui.Column(c).Size(size, size).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Background(colPlayerControl).Border(1, colGlassBrd12).Radius(size / 2).
		Role(ui.RoleButton).Label(label)
	if btn.Pressed() {
		btn.Background(colAccentBrd).BorderColor(colAccent)
	}
	btn.Children(glyph)
	return btn
}

var playerRateCycle = []float64{1, 1.25, 1.5, 2, 0.5, 0.75}

var playerRateLabels = map[float64]string{0.5: "0.5x", 0.75: "0.75x", 1: "1.0x", 1.25: "1.25x", 1.5: "1.5x", 2: "2.0x"}

func playerRateText(rate float64) string {
	if s, ok := playerRateLabels[rate]; ok {
		return s
	}
	return rateLabel(rate)
}

func (s *shell) cycleRate(p *playerState) {
	next := playerRateCycle[0]
	for i, rate := range playerRateCycle {
		if rate == p.rate {
			next = playerRateCycle[(i+1)%len(playerRateCycle)]
			break
		}
	}
	p.applyPlaybackRate(next)
	p.controlsUntil = time.Now().Add(4 * time.Second)
}

func (p *playerState) applyPlaybackRate(rate float64) {
	p.setPlaybackRate(rate)
	if p.player != nil {
		// A positive native rate resumes playback when paused.
		if !p.playRequested() && !p.vp.Ended {
			p.bufferAfter = time.Now().Add(playerStartBufferDelay)
		}
		p.player.SetRate(rate)
	}
}

func (s *shell) enterFullscreen(p *playerState) {
	p.pictureTap = pictureTap{}
	p.fullscreen = true
	p.controlsUntil = time.Now().Add(4 * time.Second)
	mygo.SystemBars.SetHidden(true)
	mygo.SetOrientations(mygo.OrientationLandscape)
}

func (s *shell) exitFullscreen(p *playerState) {
	if p.player != nil {
		p.finishPictureGesture(time.Now(), p.player, false)
	}
	p.fullscreen = false
	p.pictureTap = pictureTap{}
	p.panel = panelNone
	mygo.SystemBars.SetHidden(false)
	mygo.SetOrientations(mygo.OrientationAny)
}

func (s *shell) toggleDanmaku(p *playerState) {
	p.dmPrefs.Enabled = !p.dmPrefs.Enabled
	s.saveSetting(app.SettingDanmakuEnabled, p.dmPrefs.Enabled)
	if p.dmPrefs.Enabled && len(p.dmRaw) == 0 && p.opened != nil {
		s.loadDanmaku(p, p.opened)
	}
}

// playerBelow is the portrait page under the stage: title, the
// danmaku capsule, episodes and either sources or danmaku matching.
func (s *shell) playerBelow(c *ui.Context, p *playerState) {
	if p.live {
		ui.Text(c, "直播").FontSize(13).TextColor(colMuted).Padding(14, 16, 0, 16)
		return
	}
	ui.Row(c).FillWidth().Padding(14, 16, 2, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, p.title).FontSize(17).Bold().TextColor(colText).
			Grow(1).Basis(0).MinWidth(0).SingleLine().MaxLines(1)
		s.playerDanmakuCapsule(c, p)
	})
	s.playerEpisodes(c, p)
	if p.panel == panelDanmaku || p.panel == panelMore {
		s.portraitDanmaku(c, p)
	} else {
		s.playerSources(c, p)
	}
}

func (s *shell) playerDanmakuCapsule(c *ui.Context, p *playerState) {
	ready := len(p.dmRaw) > 0
	on := ready && p.dmPrefs.Enabled
	fg, border := colMuted, ui.RGBA(255, 255, 255, 0.16)
	if on {
		fg, border = colAccent, colAccent
	}
	chip := ui.Column(c).Size(30, 30).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Background(ui.RGBA(255, 255, 255, 0.08)).Border(1, border).Radius(15).
		Role(ui.RoleButton).Label("弹幕设置")
	if ready && !on {
		chip.Opacity(0.55)
	}
	chip.Children(func() {
		ui.Text(c, "弹").FontSize(13).Bold().TextColor(fg)
	})
	if chip.Clicked() {
		p.panel = panelDanmaku
	}
}

func (s *shell) playerEpisodes(c *ui.Context, p *playerState) {
	line, _ := p.currentLine()
	playerSection(c, "选集", p.epsOpen, func() { p.epsOpen = !p.epsOpen })
	if len(line.Episodes) == 0 {
		ui.Text(c, "这个源没有剧集").FontSize(13).TextColor(colMuted).Padding(4, 16, 0, 16)
		return
	}
	if p.epsOpen {
		chipW := gridEpisodeChipWidth(c, 5, 8, 16)
		ui.Grid(c).Columns(5).Gap(8).Padding(2, 16, 0, 16).FillWidth().Children(func() {
			for i, ep := range line.Episodes {
				s.playerEpisodeChip(c.Key(i), p, i, ep.Name, true, false, chipW)
			}
		})
		return
	}
	chipW := fiveChipWidth(c)
	if p.epRevealed != p.epIdx {
		p.epRevealed = p.epIdx
		scrollEpisodeStrip(&p.epScroll, p.epIdx, chipW)
	}
	ui.ScrollHorizontal(c).FillWidth().Gap(8).Padding(2, 16).Clip().Scrollbars(false).TrackScroll(&p.epScroll).Children(func() {
		for i, ep := range line.Episodes {
			s.playerEpisodeChip(c.Key(i), p, i, ep.Name, false, false, chipW)
		}
	})
}

func (s *shell) playerEpisodeChip(c *ui.Context, p *playerState, i int, name string, fill, closePanel bool, chipW float32) {
	bg, fg, border := ui.RGBA(255, 255, 255, 0.07), colText, ui.RGBA(255, 255, 255, 0.08)
	if i == p.epIdx {
		bg, fg, border = colAccentSft, colAccentLt, colAccentBrd
	}
	chip := ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Background(bg).
		Border(1, border).Radius(12).Padding(10, 4).Shrink(0).Disabled(p.needsSourceDetail)
	chip.Children(func() {
		episodeLabel(c, name, fg, i == p.epIdx, episodeChipTextWidth(chipW, 4), i)
	})
	if fill {
		chip.FillWidth()
	} else {
		chip.Width(chipW)
	}
	if chip.Clicked() && i != p.epIdx {
		if closePanel {
			p.panel = panelNone
		}
		s.switchPlayerEpisode(i)
	}
}

func playerSection(c *ui.Context, title string, open bool, toggle func()) {
	ui.Row(c).FillWidth().Padding(14, 16, 8, 16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(13).Bold().TextColor(colText)
		ui.Box(c).Grow(1).Basis(0)
		if ui.Text(c, toggleLabel(open)).FontSize(11).TextColor(colMuted).Clicked() {
			toggle()
		}
	})
}

func (s *shell) playerSources(c *ui.Context, p *playerState) {
	if len(p.sources) == 0 && len(p.detail.Sources) <= 1 {
		return
	}
	if len(p.sources) > 0 {
		playerSection(c, "可选源", p.srcOpen, func() { p.srcOpen = !p.srcOpen })
		expandableChipStrip(c, p.srcOpen, 0, 2, func() {
			for i, src := range p.sources {
				label := src.label
				if ms := latencyText(src.latency); ms != "" {
					label += " " + ms
				}
				if chip(c.Key(i), label, i == p.srcIdx).Clicked() && i != p.srcIdx {
					s.switchPlayerSource(i)
				}
			}
		})
	}
	if p.needsSourceDetail || len(p.detail.Sources) <= 1 {
		return
	}
	playerSection(c, "线路", p.lineOpen, func() { p.lineOpen = !p.lineOpen })
	expandableChipStrip(c, p.lineOpen, 0, 2, func() {
		for i, line := range p.detail.Sources {
			if chip(c.Key(i), line.Name, i == p.lineIdx).Clicked() && i != p.lineIdx {
				s.selectPlayerLine(p, i)
			}
		}
	})
}

func (s *shell) selectPlayerLine(p *playerState, idx int) {
	if p.closing {
		return
	}
	keep := ""
	if ep, ok := p.currentEpisode(); ok {
		keep = ep.Name
	}
	p.lineIdx = idx
	p.epIdx = 0
	if line, ok := p.currentLine(); ok {
		if ei := episodeIndexByName(line.Episodes, keep); ei >= 0 {
			p.epIdx = ei
		}
	}
	p.epRevealed = -1
	p.startPos = 0
	s.teardownEngine(p)
	s.openCurrentEpisode(p)
}

// --- panels ---

func (p *playerState) hasLandscapeDrawer() bool {
	return p.panel == panelEpisodes || p.panel == panelDanmaku || p.panel == panelMore
}

func landscapePictureWidth(width, left, right float32) float32 {
	usable := max(0, width-left-right)
	// Give the search fields and segmented settings room on compact phones.
	panel := max(usable*0.35, min(224, usable*0.45))
	return left + usable - panel
}

func landscapeFrameBottom(bottom float32) float32 {
	if bottom > 120 {
		return bottom + 8
	}
	return bottom + 12 + landscapeTransportBar
}

func (s *shell) landscapeDrawer(c *ui.Context, p *playerState, pictureWidth float32) {
	_, right, bottom, _ := c.SafeArea()
	const gutter = 8
	title := danmakuMatchTitle
	if p.panel == panelEpisodes {
		title = "选集"
	}
	ui.Row(c).Absolute().Left(pictureWidth).Right(0).Top(0).Height(landscapeHeaderBand).
		Padding(landscapeHeaderTop, gutter+right, 0, gutter).AlignItems(ui.Start).Children(func() {
		s.panelHeader(c, p, title, landscapeHeaderSize)
	})
	// The body lines up with the picture. Its black is only a light veil;
	// the header band above stays solid black with the title row.
	ui.Column(c.Key(p.panel)).Absolute().Left(pictureWidth).Right(0).
		Top(landscapeHeaderBand).Bottom(landscapeFrameBottom(bottom)).
		Padding(8, gutter+right, 4, gutter).
		Background(ui.RGBA(0, 0, 0, 0.10)).Clip().
		Role(ui.RoleGroup).Label(title).Children(func() {
		pageScroll(c).Scrollbars(false).Children(func() {
			ui.Column(c).FillWidth().Children(func() { s.panelBody(c, p) })
		})
	})
}

// fullscreenPanel keeps the standalone speed selector over the picture.
func (s *shell) fullscreenPanel(c *ui.Context, p *playerState) {
	_, right, bottom, _ := c.SafeArea()
	catch := ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0)
	if catch.Clicked() {
		p.panel = panelNone
		return
	}
	panel := ui.Column(c).Absolute().Right(right+14).Top(64).Bottom(bottom+78).
		Width(340).MaxWidthPercent(86).Padding(8, 12, 12, 12).Gap(8).Clip()
	panel.Children(func() {
		s.panelHeader(c, p, "倍速", 30)
		pageScroll(c).Scrollbars(false).Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				s.panelBody(c, p)
			})
		})
	})
}

const danmakuMatchTitle = "弹幕匹配"

// portraitDanmaku takes the sources' place below the episode list.
func (s *shell) portraitDanmaku(c *ui.Context, p *playerState) {
	_, right, _, left := c.SafeArea()
	ui.Column(c.Key("portrait-danmaku")).FillWidth().Margin(10, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(colLineSoft).
		Padding(8, 16+right, 12, 16+left).Gap(10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, danmakuMatchTitle).FontSize(14).Bold().TextColor(colText).Grow(1).Basis(0)
			close := ui.Column(c).Size(30, 30).AlignItems(ui.Center).Justify(ui.Center).
				Background(ui.RGBA(10, 14, 26, 0.56)).Border(1, colGlassBrd12).Radius(15).
				Role(ui.RoleButton).Label("关闭弹幕").Focusable()
			close.Children(func() { ui.Text(c, "✕").FontSize(13).TextColor(colMuted) })
			if close.Clicked() {
				p.panel = panelNone
			}
		})
		s.danmakuMatchBody(c, p, false)
	})
}

func (s *shell) panelHeader(c *ui.Context, p *playerState, title string, buttonSize float32) {
	ui.Row(c).FillWidth().Height(landscapeHeaderSize).Shrink(0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(14).Bold().TextColor(colText).Grow(1).Basis(0)
		close := playerCircleButton(c, buttonSize, "关闭面板", func() {
			ui.Text(c, "✕").FontSize(14).TextColor(colText)
		})
		if close.Clicked() {
			p.panel = panelNone
		}
	})
}

func (s *shell) panelBody(c *ui.Context, p *playerState) {
	switch p.panel {
	case panelDanmaku, panelMore:
		s.danmakuMatchBody(c, p, true)
	case panelEpisodes:
		line, _ := p.currentLine()
		if len(line.Episodes) == 0 {
			ui.Text(c, "这个源没有剧集").FontSize(13).TextColor(colMuted)
		} else {
			chipW := gridEpisodeChipWidth(c, 5, 6, 0)
			ui.Grid(c).Columns(5).Gap(6).FillWidth().Children(func() {
				for i, ep := range line.Episodes {
					s.playerEpisodeChip(c.Key(i), p, i, ep.Name, true, true, chipW)
				}
			})
		}
		if len(p.sources) > 1 || len(p.detail.Sources) > 1 {
			s.playerSources(c, p)
		}
	case panelSpeed:
		for i, rate := range playerRateCycle {
			rate := rate
			if optRow(c.Key(i), playerRateText(rate), "", rate == p.rate).Clicked() {
				p.applyPlaybackRate(rate)
				p.panel = panelNone
			}
		}
	}
}

func (p *playerState) syncDanmakuQuery() {
	if p.live {
		return
	}
	ep, ok := p.currentEpisode()
	key := p.title
	if ok {
		key += "\n" + ep.Name
	}
	if key == "" || key == p.dmQueryKey {
		return
	}
	p.dmQueryKey = key
	p.dmQuery = p.title
	n := p.epIdx + 1
	if ok {
		if got := episodeNumberOf(ep.Name); got > 0 {
			n = got
		}
	}
	if n < 1 {
		n = 1
	}
	p.dmEp = fmt.Sprintf("%d", n)
}

func (s *shell) danmakuMatchBody(c *ui.Context, p *playerState, landscape bool) {
	p.syncDanmakuQuery()
	loaded := len(p.dmRaw) > 0
	if loaded {
		p.danmakuCurrentCard(c.Key("danmaku-current"))
	}
	status := strings.TrimSpace(p.dmStatus)
	if status == "" && !loaded {
		status = "自动匹配中…"
	}
	suggested := p.dmSuggested != nil && !loaded
	if suggested {
		status = "已自动匹配 " + danmakuSourceLabel(*p.dmSuggested)
	}
	if status != "" && status != danmakuStatusText(app.DanmakuCandidates, 0, nil) {
		ui.Row(c.Key("danmaku-match-status")).FillWidth().AlignItems(ui.Center).Gap(8).Padding(7, 10).
			Background(ui.RGBA(255, 255, 255, 0.06)).Border(1, ui.RGBA(255, 255, 255, 0.09)).
			Radius(12).Margin(0, 0, 6, 0).Children(func() {
			iconBox(c, 22, colText, iconDanmaku)
			ui.Text(c, status).FontSize(12.5).TextColor(colText).Grow(1).Basis(0).MinWidth(0).MaxLines(2)
			if suggested && danmakuUseButton(c, "使用自动匹配", p.dmPicking).Clicked() {
				s.pickDanmakuCandidate(p, *p.dmSuggested)
			}
		})
	}
	ui.Row(c.Key("danmaku-search")).FillWidth().Gap(6).AlignItems(ui.Center).Margin(0, 0, 4, 0).Children(func() {
		title := ui.TextInput(c, &p.dmQuery).FontSize(12.5).Label("片名").
			Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch).
			Placeholder("片名").Background(ui.RGBA(255, 255, 255, 0.07)).
			Border(1, ui.RGBA(255, 255, 255, 0.12)).Radius(999).Padding(8, 14).Grow(1).Basis(0).MinWidth(0)
		episode := ui.TextInput(c, &p.dmEp).FontSize(12.5).Label("集数").Keyboard(ui.KeyboardNumber).
			Placeholder("集").Background(ui.RGBA(255, 255, 255, 0.07)).
			Border(1, ui.RGBA(255, 255, 255, 0.12)).Radius(999).Padding(8, 8).Width(52).Shrink(0).TextAlign(ui.Center)
		search := ui.Text(c, "搜索").FontSize(12.5).TextColor(colText).TextAlign(ui.Center).
			Background(ui.RGBA(255, 255, 255, 0.12)).Radius(999).Padding(8, 16).Shrink(0).
			Role(ui.RoleButton)
		if search.Clicked() || title.Submitted() || episode.Submitted() {
			s.searchDanmaku(p)
		}
	})
	if p.dmSearching {
		ui.Text(c, "搜索中…").FontSize(12.5).TextColor(colMuted)
	}
	for i, cand := range p.dmCandidates {
		plat, title := danmakuCandidateLabel(cand)
		row := ui.Row(c.Key(i)).FillWidth().AlignItems(ui.Center).Gap(8).Padding(6, 10).
			Background(ui.RGBA(255, 255, 255, 0.05)).Border(1, ui.RGBA(255, 255, 255, 0.08)).
			Radius(12).Margin(0, 0, 5, 0)
		if row.InView() {
			s.countDanmakuCandidate(p, cand.ID)
		}
		row.Children(func() {
			danmakuPlatformMark(c, plat)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				danmakuScrollingTitle(c, title)
				ui.Text(c, p.danmakuCandidateCountText(cand.ID)).FontSize(11).TextColor(colMuted).SingleLine()
			})
			if danmakuUseButton(c, "使用 "+plat+" "+title, p.dmPicking).Clicked() {
				s.pickDanmakuCandidate(p, cand)
			}
		})
	}
	if landscape {
		ui.Text(c, "弹幕设置").FontSize(12).TextColor(colMuted).Padding(8, 0, 2, 0)
	}
	s.danmakuDensityRow(c, p)
	s.danmakuSizeRow(c, p)
	if !landscape {
		danmakuValueRow(c, "不透明度", fmt.Sprintf("%d%%", int(p.dmPrefs.Opacity*100+0.5)))
		offset := clampDanmakuOffset(time.Duration(p.dmOffset * float64(time.Second)))
		danmakuValueRow(c, "延迟偏移", fmt.Sprintf("%.1fs", offset.Seconds()))
	}
	protect := "关"
	if p.dmPrefs.ProtectSubtitle {
		protect = "开"
	}
	row := danmakuValueRow(c, "防挡字幕", protect).BorderWidth(0)
	row.Role(ui.RoleCheckBox).Label("防挡字幕").Checked(p.dmPrefs.ProtectSubtitle)
	if row.Clicked() {
		p.dmPrefs.ProtectSubtitle = !p.dmPrefs.ProtectSubtitle
		s.saveSetting(app.SettingDanmakuProtectSubtitle, p.dmPrefs.ProtectSubtitle)
	}
}

func danmakuUseButton(c *ui.Context, label string, busy bool) ui.Element {
	return ui.Text(c, "使用").FontSize(12).TextColor(ui.RGB(255, 255, 255)).TextAlign(ui.Center).
		Background(colAccent).Radius(999).Padding(6, 14).Shrink(0).
		Role(ui.RoleButton).Label(label).Disabled(busy)
}

func danmakuSourceLabel(ep danmaku.Episode) string {
	plat, title := danmakuCandidateLabel(ep)
	if plat == title || plat == "弹幕" {
		return title
	}
	return plat + " · " + title
}

func danmakuCandidateLabel(ep danmaku.Episode) (plat, title string) {
	name := strings.TrimSpace(ep.Name)
	plat = "弹幕"
	if strings.HasPrefix(name, "【") {
		if end := strings.Index(name, "】"); end > len("【") {
			plat = name[len("【"):end]
			name = strings.TrimSpace(name[end+len("】"):])
		}
	}
	switch plat {
	case "腾讯":
		plat = "腾讯视频"
	case "芒果":
		plat = "芒果TV"
	}
	anime := strings.TrimSpace(ep.Anime)
	if metadata := strings.LastIndex(anime, " 【"); metadata >= 0 && strings.Contains(anime[metadata:], "】 from ") {
		anime = anime[:metadata]
	}
	title = strings.TrimSpace(anime + " " + name)
	if title == "" {
		title = plat
	}
	return plat, title
}

func danmakuValueRow(c *ui.Context, label, value string) ui.Element {
	row := ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(ui.RGBA(255, 255, 255, 0.06))
	row.Children(func() {
		ui.Text(c, label).FontSize(12.5).TextColor(colMuted)
		ui.Box(c).Grow(1).Basis(0)
		ui.Text(c, value).FontSize(12.5).TextColor(colText).Shrink(0)
	})
	return row
}

func danmakuSegmentedRow(c *ui.Context, label string, labels []string, selected int, onChange func(int)) {
	ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(ui.RGBA(255, 255, 255, 0.06)).Children(func() {
		ui.Text(c, label).FontSize(12.5).TextColor(colMuted)
		ui.Box(c).Grow(1).Basis(0)
		idx := selected
		if danmakuSegments(c, label, &idx, labels).Changed() && idx >= 0 && idx < len(labels) {
			onChange(idx)
		}
	})
}

func (s *shell) danmakuDensityRow(c *ui.Context, p *playerState) {
	values := []string{"low", "", "high"}
	idx := 1
	for i, value := range values {
		if value == p.dmPrefs.Density {
			idx = i
		}
	}
	danmakuSegmentedRow(c, "密度", []string{"稀疏", "适中", "密集"}, idx, func(i int) {
		p.dmPrefs.Density = values[i]
		s.saveSetting(app.SettingDanmakuDensity, p.dmPrefs.Density)
		s.refilterDanmaku(p)
	})
}

func (s *shell) danmakuSizeRow(c *ui.Context, p *playerState) {
	sizes := []float64{16, 22, 30}
	idx := 1
	if p.dmPrefs.Size < 19 {
		idx = 0
	} else if p.dmPrefs.Size > 26 {
		idx = 2
	}
	danmakuSegmentedRow(c, "字号", []string{"小", "中", "大"}, idx, func(i int) {
		p.dmPrefs.Size = sizes[i]
		s.saveSetting(app.SettingDanmakuSize, p.dmPrefs.Size)
	})
}

func danmakuSegments(c *ui.Context, label string, selected *int, labels []string) ui.Element {
	parts := ui.SegmentedBase(c, selected, len(labels))
	return parts.Track.Label(label).Background(ui.RGBA(255, 255, 255, 0.08)).Radius(999).Padding(2).Children(func() {
		for i, label := range labels {
			segment := parts.Segment(i).Radius(999).Padding(4, 10)
			fg := colMuted
			if i == *selected {
				segment.Background(ui.RGBA(255, 255, 255, 0.18))
				fg = ui.RGB(255, 255, 255)
			}
			segment.Children(func() { ui.Text(c, label).FontSize(11).TextColor(fg).NoWrap() })
		}
	})
}

func (s *shell) searchDanmaku(p *playerState) {
	if p.dmSearching {
		return
	}
	title := strings.TrimSpace(p.dmQuery)
	if title == "" {
		title = p.title
	}
	episode := p.dmEp
	p.dmSearching = true
	ctx := p.episodeCtx
	go func() {
		candidates, err := s.svc.DanmakuSearch(ctx, title, episode)
		s.update(func() {
			if s.player != p || p.episodeCtx != ctx {
				return
			}
			p.dmSearching = false
			p.dmSuggested = nil
			if err != nil {
				p.dmStatus = "搜索失败，检查网络后重试"
				return
			}
			p.dmCandidates = candidates
			for id, count := range p.dmCounts {
				if count == danmakuCountUnavailable {
					delete(p.dmCounts, id)
				}
			}
			if len(candidates) == 0 {
				p.dmStatus = danmakuStatusText(app.DanmakuEmpty, 0, nil)
			}
		})
	}()
}

func (s *shell) pickDanmakuCandidate(p *playerState, cand danmaku.Episode) {
	if p.dmPicking {
		return
	}
	p.dmPicking = true
	ctx := p.episodeCtx
	panel := p.panel
	go func() {
		comments, err := s.svc.DanmakuComments(ctx, cand.ID)
		s.update(func() {
			if s.player != p || p.episodeCtx != ctx {
				return
			}
			p.dmPicking = false
			p.dmSuggested = nil
			if err != nil || len(comments) == 0 {
				p.dmStatus = "弹幕没拉到，检查网络后重试"
				return
			}
			s.setDanmakuComments(p, comments)
			p.dmSource, p.dmStatus = cand, ""
			p.rememberDanmakuCount(cand.ID, len(comments))
			if !p.dmPrefs.Enabled {
				p.dmPrefs.Enabled = true
				s.saveSetting(app.SettingDanmakuEnabled, true)
			}
			if p.panel == panel {
				p.panel = panelNone
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}
		})
	}()
}

// --- danmaku overlay ---

// danmakuOverlay draws scrolling comments over the playback area, including
// letterboxing. Screen.Frame derives every position from media time.
func (s *shell) danmakuOverlay(c *ui.Context, p *playerState) {
	ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).PassThrough().Label("弹幕画面").
		Draw(func(paint *ui.Painter, r ui.Rect) {
			if !p.vp.Ready || p.vp.Error != "" {
				return
			}
			picture := fitRect(r, p.vp.Width, p.vp.Height)
			prefs := p.dmPrefs
			area := danmakuAreaRect(picture, r, float32(prefs.Area), s.controlsVisible(p), prefs.ProtectSubtitle)
			size := float32(prefs.Size)
			if area.W <= 0 || area.H < size*1.4 {
				return
			}
			position := p.estimatedMediaPosition(paint.Now()) + clampDanmakuOffset(time.Duration(p.dmOffset*float64(time.Second)))
			opacity := float32(prefs.Opacity)
			p.dmMeasureSize = size
			p.dmMeasureOp = danmakuOpacityByte(opacity)
			sprites := p.dmScreen.Frame(position, area.W, area.H, size, float32(prefs.Speed), p.measureFn())
			p.paintDanmaku(paint, area, sprites, size, opacity)
			if p.vp.Playing {
				if len(sprites) > 0 {
					paint.AnimationFrame()
				} else if next, ok := p.dmScreen.Next(); ok && next > position {
					rate := max(p.effectivePlaybackRate(), 0.1)
					paint.After(min(time.Second, time.Duration(float64(next-position)/rate)))
				}
			}
		})
}

// fitRect letterboxes a video of w×h pixels inside r.
func fitRect(r ui.Rect, w, h int) ui.Rect {
	if w <= 0 || h <= 0 {
		return r
	}
	scale := min(r.W/float32(w), r.H/float32(h))
	pw, ph := float32(w)*scale, float32(h)*scale
	return ui.Rect{X: r.X + (r.W-pw)/2, Y: r.Y + (r.H-ph)/2, W: pw, H: ph}
}

// danmakuAreaRect lays out comments within the playback bounds and keeps
// subtitle protection aligned with the bottom of the video picture.
func danmakuAreaRect(picture, bounds ui.Rect, fraction float32, avoidControls, protectSubtitle bool) ui.Rect {
	top, limit := bounds.Y+12, bounds.Y+bounds.H-12
	if avoidControls {
		top = max(top, bounds.Y+72)
		limit = min(limit, bounds.Y+bounds.H-132)
	}
	if protectSubtitle {
		band := max(float32(48), picture.H*0.14)
		limit = min(limit, picture.Y+picture.H-band)
	}
	usable := max(float32(0), limit-top)
	return ui.Rect{X: bounds.X, Y: top, W: bounds.W, H: usable * fraction}
}
