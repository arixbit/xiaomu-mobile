// The player page （播放页）.
// Portrait: a back button and a slim bar (play, progress, fullscreen)
// sit over the 16:9 stage. Fullscreen is landscape: play stays in
// the center, with 10-second skips beside it and the lock on the right.
// The landscape bar toggles danmaku and cycles speed in place.
// Danmaku matching lives on the portrait page and in
// the landscape drawer. Both players use playback.Open. Live channels
// use the same stage without episodes, sources or danmaku.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/mediaserver"
	"github.com/arixbit/xiaomu-mobile/internal/pan"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

const (
	panelNone = iota
	panelDanmaku
	panelEpisodes
	panelMore
)

const (
	portraitTabEpisodes = iota
	portraitTabSources
	portraitTabSettings
	portraitTabDanmaku
)

const (
	landscapeEpEpisodes = iota
	landscapeEpSources
)

const (
	landscapeMoreDanmaku = iota
	landscapeMoreSettings
)

type playerState struct {
	// What is playing (VOD).
	title                          string
	pic                            string
	detail                         catalog.Detail
	sources                        []detailSource
	srcIdx                         int
	lineIdx                        int
	epIdx                          int
	epsOpen                        bool
	srcOpen                        bool
	lineOpen                       bool
	epRevealed                     int
	portraitTab                    int
	portraitTabSet                 bool
	portraitIndInit                bool
	portraitIndTab                 int
	portraitIndKey                 string
	portraitTabCenters             map[int]float32
	landscapeEpTab                 int
	landscapeMoreTab               int
	epRangePage                    int
	epRangeSet                     bool
	scroll, drawerScroll, epScroll *ui.ScrollState
	fav                            bool
	fromTab                        int
	resumeLookupCancel             context.CancelFunc
	closing                        bool

	// Live playback (no episodes, no history, no danmaku match).
	live     bool
	liveName string
	liveURL  string
	liveHdrs map[string]string

	mediaSession  *mediaserver.Session
	mediaSeriesID string
	resumeTarget  float64
	smartAds      bool
	ads           adPlayback
	contentStart  bool // a different source supplied a playable position
	forceResume   bool

	needsSourceDetail bool // selected source has no loaded detail yet

	// Engine wiring.
	opened              *playback.Opened
	player              videoEngine
	vp                  videoplayer.State
	engineSeeking       bool
	nonClockUnconfirmed bool
	bufferAfter         time.Time // zero when playback is not requested
	bufferSpeed         bufferDownloadSample
	opening             bool
	openErr             string
	recorder            *playback.Recorder
	startPos            float64
	seeked              bool
	rate                float64
	ratePending         bool
	seekPos             float64
	seekValue           *ui.Signal[float64]
	seekDragging        bool
	refreshAfterSeek    bool
	dmLayer             ui.Element
	episodeCtx          context.Context
	cancel              context.CancelFunc
	releaseAwake        func()

	needsQuarkLogin bool

	// Chrome.
	fullscreen         bool
	locked             bool
	panel              int
	controlsUntil      time.Time
	controlsChanged    *ui.Signal[struct{}]
	pictureTap         pictureTap
	pictureInput       pictureGesture
	levels             playbackLevels
	levelsReady        bool
	brightnessAdjusted bool
	volumeAdjusted     bool
	volume             float64
	backgroundPaused   bool

	// openGeneration and engineGeneration prevent cancelled requests and old
	// native callbacks from taking ownership of the current playback.
	openGeneration    uint64
	engineGeneration  uint64
	openedReady       bool
	started           bool
	stall             playbackStall
	recoveryRequested bool

	// Auto-failover & source health.
	autoFailover     bool
	startupTimeout   time.Duration
	failoverUsed     bool
	failoverToken    uint64
	failoverTimer    *time.Timer
	failoverUndo     *failoverUndoState
	recordedReadyGen uint64
	recordedFailGen  uint64
	sourceHealth     map[string]store.SourceHealth
	sourceLatencies  map[string]time.Duration

	// Intro / outro skip (remembered per title + source).
	skipGlobalEnabled bool
	skipMarker        store.SkipMarker
	skipScopeKey      string
	skipIntroDone     bool
	skipOutroDone     bool
	skipNotice        *skipNoticeState
	skipIntroDraft    string
	skipOutroDraft    string
	skipDraftRev      uint64

	// Danmaku.
	dmPrefs      danmakuPrefs
	dmRaw        []danmaku.Comment
	dmSiteTrack  bool
	dmScreen     danmaku.Screen
	dmStatus     string
	dmSource     danmaku.Episode
	dmSuggested  *danmaku.Episode
	dmCandidates []danmaku.Episode
	dmQuery      string
	dmEp         string
	dmQueryKey   string
	dmLoading    bool
	dmSearching  bool
	dmPicking    bool
	dmOffset     float64 // seconds, session-only
	dmCounts     map[string]int
	dmCounting   int

	dmListTitle   string // query that produced the list, independent of later edits
	dmSeriesTitle string // manual choice, scoped to this player
	dmSeriesID    string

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
	p.smartAds = s.svc.SmartAdsEnabled()
	p.controlsUntil = time.Now().Add(4 * time.Second)
	s.player = p
	s.loadDanmakuPrefs(p)
	s.loadPlayerFailoverPrefs(p)
	s.loadPlayerSkipState(p)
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

func (p *playerState) ownsPlayerRequest(ctx context.Context, generation uint64) bool {
	return p.episodeCtx == ctx && p.openGeneration == generation
}

func (p *playerState) beginPlayerRequest() context.Context {
	p.openGeneration++
	p.started = false
	p.cancelPlaybackTimeout()
	p.stall = playbackStall{}
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.episodeCtx = ctx
	p.cancel = cancel
	p.opening = true
	p.openErr = ""
	p.openedReady = false
	p.recoveryRequested = false
	p.needsQuarkLogin = false
	return ctx
}

func (p *playerState) openFailed(err error) {
	provider, _ := pan.AuthRequiredProvider(err)
	p.needsQuarkLogin = provider == pan.ProviderQuark
	p.openErr = playerErrorText(err)
	if p.needsQuarkLogin && quarkWebLogin != nil {
		p.openErr = "登录夸克网盘后继续播放本集"
		if pan.DefaultCredentials().Has(provider) {
			p.openErr = "夸克网盘未接受已保存的授权，请重新登录"
		}
	}
	if errors.Is(err, mediaserver.ErrDirectPlay) || errors.Is(err, mediaserver.ErrUnauthorized) ||
		errors.Is(err, mediaserver.ErrNotVideo) {
		p.openErr = err.Error()
	}
}

// openCurrentEpisode resolves the current episode (or live stream)
// to a proxy URL and starts the engine.
func (s *shell) openCurrentEpisode(p *playerState) {
	s.openEpisode(p, false)
}

func (s *shell) episodeRequest(p *playerState, ep catalog.Episode) (playback.EpisodeRequest, string) {
	src, _ := p.currentSource()
	line, _ := p.currentLine()
	var assets string
	if s.svc != nil {
		assets = s.svc.JarAssets()
	}
	req := playback.EpisodeRequest{
		ConfigID: src.configID, Platform: library.CurrentPlatform(), DisableSmartAds: !p.smartAds,
		Entry: src.entry, Line: line.Name, Episode: ep, Assets: assets,
	}
	if src.entry.Config != nil {
		req.Parsers = src.entry.Config.Parsers
	}
	return req, src.videoID
}

func (s *shell) openEpisode(p *playerState, keepStartPosition bool) {
	ctx := p.beginPlayerRequest()
	generation := p.openGeneration
	p.ads = adPlayback{startPaused: keepStartPosition && p.ads.startPaused}
	if p.skipNotice != nil && p.skipNotice.undoKind == skipUndoAd {
		p.skipNotice = nil
	}
	p.forceResume = false
	p.seeked = false
	p.resumeTarget = 0
	p.vp = videoplayer.State{}
	p.engineSeeking = false
	p.nonClockUnconfirmed = false
	if !keepStartPosition {
		p.setSeekPosition(0)
	}
	s.resetEpisodeDanmaku(p)
	var req playback.EpisodeRequest
	var siteVideoID string
	ep, _ := p.currentEpisode()
	if !p.live && p.mediaSession == nil {
		req, siteVideoID = s.episodeRequest(p, ep)
		if !p.ads.startPaused {
			s.armStartupTimeout(p, generation)
		}
	}
	startPosition := p.startPos
	contentStart := p.contentStart
	go logging.Guard("openEpisode", func() {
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
			if err == nil && !keepStartPosition && !contentStart && startPosition <= 0 {
				startPosition = s.playback.SiteEpisodePosition(req.ConfigID, req.Entry.Site.Key, siteVideoID, req.Line, req.Episode.Name)
			}
		}
		s.update(func() {
			if s.player != p || !p.ownsPlayerRequest(ctx, generation) {
				if opened != nil {
					opened.Close()
				}
				return
			}
			p.opening = false
			if err != nil {
				if ctx.Err() == nil {
					if s.handlePlaybackFailure(p, "播放失败", false, err) {
						return
					}
					p.openFailed(err)
					if s.pip.active && s.pip.separateLayer {
						s.setPlaybackInactive(true)
					}
				}
				return
			}
			if !s.applyOpenedEpisode(p, opened, startPosition) {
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
				p.recorder = s.playback.NewRecorder(playback.HistoryRef{
					ConfigID: src.configID, Entry: src.entry, VideoID: src.videoID,
					Name: p.title, Pic: p.pic, Line: line.Name, Episode: ep.Name,
				})
				s.loadDanmaku(p, p.opened)
			}
		})
	})
}

var (
	openPlayerVideo   = openVideo
	openFallbackVideo = func(win *mygo.Window, url string, autoplay bool) (videoEngine, error) {
		return openSystemVideo(win, url, autoplay)
	}
)

func (s *shell) applyOpenedEpisode(p *playerState, opened *playback.Opened, startPosition float64) bool {
	p.opened = opened
	p.ads.pending = true
	p.startPos = startPosition
	p.syncAdPlan()
	s.startEngine(p, opened)
	if p.openErr != "" && s.restoreOriginal(p, nil, "去广播放异常，已恢复原版") {
		return p.player != nil && p.openErr == ""
	}
	if p.player == nil || p.openErr != "" {
		p.openedReady = false
		p.recoveryRequested = false
		if p.opened == opened {
			p.opened = nil
		}
		if opened != nil {
			opened.Close()
		}
		return false
	}
	p.openedReady = true
	return true
}

// iOS cannot create another GLES context in the background. While its
// sample layer is active, load the next episode into the existing player.
func (s *shell) startEngine(p *playerState, opened *playback.Opened) {
	if s.win == nil {
		p.openErr = "播放器还没准备好"
		return
	}
	autoplay := !s.playbackInactive && !p.backgroundPaused && !p.ads.startPaused
	p.ads.startPaused = false
	if video, ok := p.player.(*mpvVideo); ok {
		if err := video.Open(opened.URL, mpvOpenOptions(autoplay, p.live, mygo.Network.Status())); err != nil {
			p.openErr = playerErrorText(err)
			s.setPlaybackInactive(true)
			return
		}
		s.attachEngine(p, video, autoplay)
		return
	}
	if s.pip.separateLayer && s.pip.resigned {
		p.openErr = "回到前台后重试播放"
		return
	}
	player, err := openPlayerVideo(s.win, opened.URL, autoplay, p.live)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			p.openErr = "这个设备上播放器还用不了，在手机上打开试试"
		} else {
			p.openErr = playerErrorText(err)
		}
		return
	}
	s.attachEngine(p, player, autoplay)
}

func isSystemVideo(player videoEngine) bool {
	if _, ok := player.(*systemVideo); ok {
		return true
	}
	type systemMarker interface{ isSystemVideo() bool }
	m, ok := player.(systemMarker)
	return ok && m.isSystemVideo()
}

func (s *shell) attachEngine(p *playerState, player videoEngine, autoplay bool) {
	p.engineGeneration++
	engineGeneration := p.engineGeneration
	p.ads.clock = episodeClock{}
	p.engineSeeking = false
	p.nonClockUnconfirmed = false
	p.player = player
	p.ratePending = false
	if autoplay {
		p.bufferAfter = time.Now().Add(playerStartBufferDelay)
		if p.volumeAdjusted {
			player.SetVolume(p.playerVolume())
		}
	}
	p.updateScreenAwake(autoplay && !s.pip.resigned, mygo.Power.KeepAwake)
	s.loadPlaybackLevels(p)
	win := s.win
	if video, ok := player.(*mpvVideo); ok {
		video.onSeekError = func(id uint64, pos time.Duration) {
			s.update(func() {
				if s.player != p || p.player != video || p.engineGeneration != engineGeneration ||
					p.closing || video.seekID != id || !p.stall.seeking || p.stall.target != pos {
					return
				}
				if p.started && p.playRequested() && p.failoverTimer != nil {
					p.failoverTimer.Stop()
					p.stall.offerRetry = true
				} else if !p.backgroundPaused && p.resumeTarget == 0 {
					p.stall.seeking = false
					if p.usesEpisodeClock() {
						p.ads.clock.clearSeek()
					}
					p.engineSeeking = false
					p.setSeekPosition(p.confirmedPosition())
				}
			})
		}
	}
	player.OnState(func(st videoplayer.State) {
		// OnState is on the UI thread. Position-only updates don't rebuild the page.
		if s.player != p || p.player != player || p.engineGeneration != engineGeneration || p.closing {
			return
		}
		if p.ads.pending && st.Ready && st.Error == "" {
			p.opened.ConfirmRangePlayback()
		}
		ready := p.syncAdPlan()
		if !ready && st.Error == "" && st.Ready {
			return
		}
		mismatch := st.Ready && st.Duration > 0 && len(p.ads.plan.Cuts) > 0 && (st.Duration-p.ads.plan.Playable).Abs() > 2*time.Second
		if (st.Error != "" || mismatch) && !s.playbackInactive && s.restoreOriginal(p, nil, "去广播放异常，已恢复原版") {
			s.refresh()
			return
		}
		// A loadfile command can succeed before the demuxer opens the stream.
		// Fall back once, before playback starts, without reopening the session.
		system := isSystemVideo(player)
		if st.Error != "" && s.pip.active && s.pip.separateLayer {
			s.setPlaybackInactive(true)
		}
		backgroundEngineError := st.Error != "" && s.playbackInactive && p.backgroundPaused && p.openedReady
		if backgroundEngineError {
			// A native player can fail after the app has been hidden, even when
			// it was already Ready. Keep the proxy session for URL reuse.
			p.recoveryRequested = true
			p.engineGeneration++
			player.Destroy()
			p.player = nil
		} else if st.Error != "" && !p.vp.Ready {
			if !system && p.opened != nil && !s.playbackInactive {
				play := p.playRequested() && !s.playbackInactive && !p.backgroundPaused
				player.Destroy()
				p.player = nil
				if fallback, err := openFallbackVideo(win, p.opened.URL, play); err == nil {
					s.attachEngine(p, fallback, play)
					s.refresh()
					return
				}
				p.opened.Close()
				p.opened = nil
				p.openedReady = false
				p.recoveryRequested = false
			} else {
				player.Destroy()
				p.player = nil
				if p.opened != nil {
					p.opened.Close()
					p.opened = nil
					p.openedReady = false
					p.recoveryRequested = false
				}
			}
			if s.handlePlaybackFailure(p, "播放失败", false, nil) {
				s.refresh()
				return
			}
		}
		// Android can accept Pause only after preparation, which also starts autoplay.
		if p.player != nil && st.Playing && (!p.playRequested() || s.playbackInactive) {
			if p.backgroundPaused {
				player.SetVolume(0)
			}
			player.Pause()
		}
		useClock := p.usesEpisodeClock()
		now := time.Now()
		if useClock {
			now = p.ads.clock.now()
		}
		hadConfirmed := useClock && p.ads.clock.hasConfirmed
		wasSeeking := useClock && p.ads.clock.seekPending(now)
		wasHolding := p.ads.clock.holding
		engSeeking, engBuffering := engineSeekState(player)
		wasEngineSeeking := p.engineSeeking
		var obs clockObservation
		var displayPos float64
		if useClock {
			obs = p.ads.clock.observeState(p.vp, st, now, p.effectivePlaybackRate(), engSeeking, engBuffering)
			if !st.Ready || st.Error != "" || st.Ended {
				p.engineSeeking = false
			} else {
				p.engineSeeking = engSeeking || (obs.seeking && engBuffering)
			}
			// Never copy an unconfirmed seek target into st.Position / p.vp.Position.
			if obs.seeking {
				if obs.hasConfirmed {
					st.Position = obs.confirmed
				}
			} else if st.Ready && st.Error == "" && !st.Ended && st.Duration > 0 {
				st.Position = obs.display
			}
			displayPos = obs.display.Seconds()
		} else {
			rawPos := st.Position
			if !st.Ready || st.Error != "" || st.Ended {
				p.engineSeeking = false
				p.nonClockUnconfirmed = false
				displayPos = st.Position.Seconds()
			} else if engSeeking {
				if !p.vp.Ready {
					p.nonClockUnconfirmed = true
				}
				st.Position = p.vp.Position
				p.engineSeeking = true
				displayPos = rawPos.Seconds()
			} else {
				p.engineSeeking = false
				p.nonClockUnconfirmed = false
				displayPos = st.Position.Seconds()
			}
		}
		if p.vp == st && !p.stall.seeking && wasHolding == p.ads.clock.holding && wasSeeking == obs.seeking &&
			wasEngineSeeking == p.engineSeeking && (!(obs.seeking || p.engineSeeking) || p.seekPos == displayPos) {
			return
		}
		// A play request made while Android was preparing could not start it.
		if p.player != nil && system && !p.vp.Ready && st.Ready && !st.Playing && p.playRequested() && !s.playbackInactive {
			player.Play()
		}
		prev := p.vp
		if rate := p.effectivePlaybackRate(); st.Playing && !prev.Playing && p.playRequested() && !s.playbackInactive && rate > 0 && rate != 1 {
			player.SetRate(rate)
		}
		if system && st.Ready && !prev.Ready && !p.live {
			go logging.Guard("prepareResumeFrame", prepareResumeFrame)
		}
		retryVisible := p.stall.offerRetry
		s.playbackProgress(p, st, now, useClock && obs.seeking, useClock && obs.landed)
		wasBuffering := p.playRequested() && !p.bufferAfter.IsZero() && !now.Before(p.bufferAfter)
		p.updatePlaybackProgress(st, now)
		p.updateScreenAwake(p.playRequested() && !s.playbackInactive && !s.pip.resigned, mygo.Power.KeepAwake)
		s.syncPiP(p)
		if useClock && obs.seeking {
			p.setSeekPosition(obs.display)
		} else if p.engineSeeking && !p.stall.seeking {
			p.setSeekPosition(time.Duration(displayPos * float64(time.Second)))
		} else if !p.stall.seeking {
			p.setSeekPosition(st.Position)
		}
		var clockJumped bool
		if (useClock && obs.seeking) || p.engineSeeking || p.stall.seeking {
			p.anchorPos = time.Duration(p.seekPos * float64(time.Second))
			p.anchorAt = now
			p.clockRateAdjust = 1
		} else {
			clockJumped = p.syncPlaybackClock(prev, st, now)
		}
		if st.Ready && !p.backgroundPaused && p.needsResumeSeek() {
			target := p.resumePosition()
			p.seekPlayback(player, target)
			if useClock && !hadConfirmed {
				p.ads.clock.hasConfirmed = false
			}
			p.resumeTarget = target.Seconds()
		} else if !p.stall.seeking && p.resumeTarget > 0 && !(useClock && obs.seeking) && !p.engineSeeking &&
			((useClock && obs.landed) || st.Position.Seconds() >= p.resumeTarget-min(2, p.resumeTarget/2)) {
			p.resumeTarget = 0
		}
		skipped := p.noteAdSkip(now)
		skipped = s.maybeApplyAutoSkip(p, st, now) || skipped
		if p.player != player || p.engineGeneration != engineGeneration {
			s.refresh()
			return
		}
		if p.recorder != nil && p.canRecordPosition() {
			p.recorder.Progress(p.originalPosition(), p.originalDuration(), st.Ended)
		}
		if st.Ended && !p.live && !s.playbackInactive && !p.backgroundPaused && !s.waitForTailReplay(p, now) {
			s.advanceEpisode(p)
		}
		isBuffering := p.playRequested() && !p.bufferAfter.IsZero() && !now.Before(p.bufferAfter)
		if clockJumped || !st.Playing && prev.Position != st.Position {
			p.dmLayer.Repaint()
		}
		if skipped || playerLayoutChanged(prev, st) {
			s.refresh()
		} else if p.controlsChanged != nil && !p.seekDragging && (prev.Playing != st.Playing || wasBuffering != isBuffering || retryVisible != p.stall.offerRetry) {
			p.controlsChanged.Notify()
		}
	})
}

// The seek bar, controls and danmaku update independently of video layout.
func playerLayoutChanged(prev, st videoplayer.State) bool {
	return prev.Ready != st.Ready || prev.Ended != st.Ended ||
		prev.Width != st.Width || prev.Height != st.Height ||
		prev.Duration != st.Duration || prev.Error != st.Error
}

// advanceEpisode plays the next episode in the line when one ends
// (the desktop's auto-next).
func (s *shell) advanceEpisode(p *playerState) {
	line, ok := p.currentLine()
	if !ok || p.epIdx+1 >= len(line.Episodes) {
		if s.pip.active && s.pip.separateLayer {
			s.setPlaybackInactive(true)
		}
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
	if video, ok := p.player.(*mpvVideo); ok && s.pip.active && s.pip.separateLayer {
		p.engineGeneration++
		_ = video.Stop()
		s.finishEpisode(p, nil, true)
	} else {
		s.teardownEngine(p)
	}
	p.epIdx = idx
	p.contentStart = false
	p.startPos = 0
	p.epRangeSet = false
	p.failoverUsed = false
	p.failoverUndo = nil
	p.skipIntroDone = false
	p.skipOutroDone = false
	p.skipNotice = nil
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
	p.failoverUsed = false
	p.failoverUndo = nil
	p.skipNotice = nil
	s.loadPlayerSource(p)
}

func (s *shell) loadPlayerSource(p *playerState) {
	keepEp := ""
	if ep, ok := p.currentEpisode(); ok {
		keepEp = ep.Name
	}
	keepPos := p.sourcePosition()
	s.loadPlayerSourceKeeping(p, "", keepEp, keepPos)
}

func (s *shell) loadPlayerSourceKeeping(p *playerState, keepLine, keepEp string, keepPos float64) {
	src := p.sources[p.srcIdx]
	ctx := p.beginPlayerRequest()
	p.needsSourceDetail = true
	s.teardownEngine(p)
	go logging.Guard("loadPlayerSource", func() {
		detail, err := s.svc.Detail(ctx, src.configID, src.entry, src.videoID)
		s.update(func() {
			if s.applyPlayerSourceKeeping(p, ctx, detail, err, keepLine, keepEp, keepPos) {
				s.openCurrentEpisode(p)
			}
		})
	})
}

func (s *shell) applyPlayerSource(p *playerState, ctx context.Context, detail catalog.Detail, err error, keepEp string, keepPos float64) bool {
	return s.applyPlayerSourceKeeping(p, ctx, detail, err, "", keepEp, keepPos)
}

func (s *shell) applyPlayerSourceKeeping(p *playerState, ctx context.Context, detail catalog.Detail, err error, keepLine, keepEp string, keepPos float64) bool {
	if s.player != p || p.episodeCtx != ctx || ctx.Err() != nil {
		return false
	}
	if err != nil {
		p.opening = false
		if s.handlePlaybackFailure(p, "详情加载失败", false, err) {
			return false
		}
		p.openErr = detailErrorText(err)
		return false
	}
	li, ei, matched := findSourceEpisode(detail, keepEp)
	if !matched && keepEp != "" && p.failoverUsed {
		// Never start episode one as a substitute during automatic failover.
		if undo := p.failoverUndo; undo != nil {
			p.srcIdx, p.lineIdx, p.epIdx = undo.srcIdx, undo.lineIdx, undo.epIdx
			p.startPos, p.needsSourceDetail = undo.startPos, false
			p.failoverUndo = nil
		}
		p.opening = false
		p.openErr = "备用源没有当前集，请重试或手动换源"
		return false
	}
	p.needsSourceDetail = false
	p.detail = detail
	p.lineIdx, p.epIdx, p.startPos = 0, 0, 0
	p.contentStart = false
	if keepLine != "" {
		if li := lineIndexByName(detail, keepLine); li >= 0 {
			p.lineIdx = li
			if keepEp != "" {
				if ei := episodeIndexByName(detail.Sources[li].Episodes, keepEp); ei >= 0 {
					p.epIdx, p.startPos = ei, keepPos
					p.contentStart = true
				}
			} else {
				p.startPos = keepPos
				p.contentStart = true
			}
			p.epRevealed = -1
			s.reloadPlayerSkipMarker(p)
			return true
		}
	}
	if matched {
		p.lineIdx, p.epIdx, p.startPos = li, ei, keepPos
		p.contentStart = true
	}
	p.epRevealed = -1
	p.epRangeSet = false
	s.reloadPlayerSkipMarker(p)
	return true
}

func findSourceEpisode(detail catalog.Detail, name string) (int, int, bool) {
	if name != "" {
		for li, line := range detail.Sources {
			if ei := episodeIndexByName(line.Episodes, name); ei >= 0 {
				return li, ei, true
			}
		}
	}
	return 0, 0, false
}

func (p *playerState) canRecordPosition() bool {
	if p.backgroundPaused || p.stall.seeking || !p.vp.Ready || !p.hasConfirmedPosition() || p.engineSeeking {
		return false
	}
	if p.usesEpisodeClock() && p.ads.clock.seekPending(p.ads.clock.now()) {
		return false
	}
	return true
}

func (p *playerState) needsResumeSeek() bool {
	return !p.ads.pending && !p.seeked && p.resumePosition() > 0 && (p.forceResume || p.originalDuration() <= 0 || p.startPos < p.originalDuration()-store.HistoryEndSlackSeconds)
}

// teardownEngine stops the engine, flushes history and unmounts
// the proxy session (player first, per playback.Opened's contract).
func (s *shell) teardownEngine(p *playerState) {
	s.teardownEngineWithThumbnail(p, nil)
}

func (s *shell) teardownEngineWithThumbnail(p *playerState, thumbnail []byte) {
	s.cancelPendingPiP()
	s.stopPiPFrames()
	s.configurePiP(nil)
	if s.pip.separateLayer {
		s.pip.active = false
	}
	s.finishEpisode(p, thumbnail, false)
}

func (p *playerState) closeOpened() {
	p.cancelTailAdvance()
	if p.opened != nil {
		p.opened.Close()
		p.opened = nil
	}
	p.openedReady = false
	p.recoveryRequested = false
}

func (s *shell) finishEpisode(p *playerState, thumbnail []byte, keepEngine bool) {
	p.cancelPlaybackTimeout()
	p.pictureTap = pictureTap{}
	p.pictureInput = pictureGesture{}
	p.bufferAfter = time.Time{}
	p.bufferSpeed = bufferDownloadSample{}
	p.updateScreenAwake(false, mygo.Power.KeepAwake)
	if p.recorder != nil {
		if p.hasConfirmedPosition() {
			p.recorder.FinishWithThumbnail(p.originalPosition(), p.originalDuration(), p.vp.Ended, thumbnail)
		}
		p.recorder = nil
	}
	if p.player != nil && !keepEngine {
		p.engineGeneration++
		p.player.Destroy()
		p.player = nil
	}
	p.closeOpened()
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
	s.configurePiP(nil)
	if p.resumeLookupCancel != nil {
		p.resumeLookupCancel()
	}
	if p.player != nil && p.recorder != nil && p.vp.Ready && p.vp.Error == "" && p.canRecordPosition() &&
		p.confirmedPosition() > 0 && !p.vp.Ended {
		recorder, player := p.recorder, p.player
		width, height := p.vp.Width, p.vp.Height
		go logging.Guard("closePlayer", func() {
			var frame []byte
			defer s.update(func() {
				if s.player == p {
					if p.recorder != recorder {
						frame = nil
					}
					s.finishClosePlayer(p, frame)
				}
			})
			frame = player.resumeFrame(width, height)
		})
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
	s.pip.active = false
	s.refreshDetailResume(s.detail)
	s.loadContinueWatching()
}

// --- danmaku ---

func (s *shell) loadDanmakuPrefs(p *playerState) {
	prefs := defaultDanmakuPrefs()
	get := func(key string, out any) { _, _ = s.svc.GetSetting(key, out) }
	if pending := s.pendingDMEnabled.Load(); pending != nil {
		prefs.Enabled = *pending
	} else {
		get(app.SettingDanmakuEnabled, &prefs.Enabled)
	}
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

// Only the search title and series preference survive a change of episode.
func (s *shell) resetEpisodeDanmaku(p *playerState) {
	p.dmStatus = danmakuStatusText("", 0, nil)
	p.dmSource, p.dmSuggested, p.dmCandidates = danmaku.Episode{}, nil, nil
	p.dmListTitle, p.dmQueryKey = "", ""
	p.dmLoading, p.dmSearching, p.dmPicking = false, false, false
	p.dmCounts, p.dmCounting = nil, 0
	s.setDanmakuComments(p, nil)
}

func (s *shell) useDanmaku(p *playerState, episode danmaku.Episode, comments []danmaku.Comment, manualTitle string) {
	s.setDanmakuComments(p, comments)
	p.dmSource, p.dmStatus, p.dmSuggested = episode, "", nil
	p.dmSeriesID = episode.AnimeID
	if manualTitle != "" {
		p.dmSeriesTitle = manualTitle
	}
	p.rememberDanmakuCount(episode.ID, len(comments))
}

// An explicit choice takes priority over a site's own track on later episodes.
func (s *shell) loadDanmaku(p *playerState, opened *playback.Opened) {
	if !p.dmPrefs.Enabled {
		p.dmStatus = "弹幕已关闭"
		return
	}
	p.dmStatus = danmakuStatusText("", 0, nil)
	// Toggling visibility while a match is in flight reuses this episode's request.
	if p.dmLoading {
		return
	}
	p.dmLoading = true
	ep, _ := p.currentEpisode()
	title, epName, preferred := p.danmakuTitle(), ep.Name, p.dmSeriesID
	index := -1
	if line, ok := p.currentLine(); ok && len(line.Episodes) > 1 {
		index = p.epIdx
	}
	useSource := p.dmSeriesTitle == "" && opened.Danmaku != ""
	episodeCtx, listTitle := p.episodeCtx, p.dmListTitle
	finish := func() bool {
		if s.player != p || p.episodeCtx != episodeCtx || p.opened != opened {
			return false
		}
		p.dmLoading = false
		return len(p.dmRaw) == 0
	}
	go logging.Guard("loadDanmaku", func() {
		ctx, cancel := context.WithTimeout(episodeCtx, 60*time.Second)
		defer cancel()
		if useSource {
			if comments, err := s.svc.DanmakuLoadSource(ctx, opened.Danmaku); err == nil && len(comments) > 0 {
				s.update(func() {
					if finish() {
						s.setDanmakuComments(p, comments)
						p.dmSiteTrack = true
						p.dmSource, p.dmStatus = danmaku.Episode{Anime: title, Name: epName}, ""
					}
				})
				return
			}
		}
		result, err := s.svc.DanmakuMatchSeries(ctx, title, epName, index, preferred)
		s.update(func() {
			if !finish() || p.dmListTitle != listTitle {
				return
			}
			p.dmListTitle = title
			p.dmCandidates = result.Candidates
			p.dmSuggested = result.Episode
			p.dmStatus = danmakuStatusText(result.Status, len(result.Comments), err)
			if err == nil && result.Status == app.DanmakuMatched && len(result.Comments) > 0 {
				s.useDanmaku(p, *result.Episode, result.Comments, "")
			}
		})
	})
}

func (s *shell) setDanmakuComments(p *playerState, comments []danmaku.Comment) {
	p.dmSiteTrack = false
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

// A rotated or split window can be too short for the portrait stage and tabs.
// Only an explicit fullscreen request changes orientation and back navigation.
func (p *playerState) wideStage(c *ui.Context) bool {
	size := c.Size().Get()
	if p.fullscreen || size.Width <= size.Height {
		return p.fullscreen
	}
	in := c.SafeArea().Get()
	return size.Width*9/16+64 > size.Height-in.Top-in.Bottom
}

func (s *shell) playerView() {
	p := s.player
	if p.wideStage(ui.Current()) {
		s.playerStage(p, true)
		return
	}
	if s.player != p {
		return
	}
	// A hidden landscape drawer must not keep swallowing picture gestures.
	if p.panel == panelEpisodes || p.panel == panelMore {
		p.panel = panelNone
	}
	// The page padding has already cleared the status inset, so the
	// 16:9 stage starts on the gradient rather than under the clock.
	s.playerStage(p, false)
	if s.player != p {
		return
	}
	if p.live {
		ui.Text("直播").Style(style.FontSize(13), style.TextColor(colMuted), style.Padding(14, 18, 0, 18))
		return
	}
	tabs := p.portraitTabs()
	active := p.activePortraitTab(tabs)
	s.portraitHeader(p, tabs, active)
	// Keep the title and nav pinned below the video while only the active pane scrolls.
	pageScroll().TrackScroll(keepScroll(&p.scroll)).Scrollbars(false).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(12, 0, 28, 0)).Children(func() {
			s.portraitPane(p, active)
		})
	})
}

// playerStage is the video area with danmaku overlay and controls.
// Portrait: 16:9 at the top of the page. Fullscreen: the landscape window.
func (s *shell) playerStage(p *playerState, fullscreen bool) {
	c := ui.Current()
	size := c.Size().Peek()
	width, height := size.Width, size.Height
	insets := c.SafeArea().Peek()
	top, right, bottom, left := insets.Top, insets.Right, insets.Bottom, insets.Left
	blocked := p.opening || p.openErr != "" || p.vp.Error != ""
	split := fullscreen && !blocked && p.hasLandscapeDrawer()
	doubleTap := !blocked && !p.closing && !c.WindowHidden().Peek() &&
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
	stage := ui.Box().Style(style.Width(style.Fill), style.Background(colVideoBG), style.Overflow(style.Clip))
	if fullscreen {
		stage.Style(style.Height(style.Fill))
		height -= top
	} else {
		stage.Style(style.AspectRatio(16.0/9.0), style.NoShrink(true))
		height = width * 9 / 16
	}
	stage.Children(func() {
		// Showing or hiding controls must not replace the native video view
		// or the pointer target of an in-progress hold or seek.
		controls := ui.NewSignal(struct{}{})
		p.controlsChanged = controls
		ui.OnCleanup(func() {
			if p.controlsChanged == controls {
				p.controlsChanged = nil
			}
		})
		frameTop, frameBottom := float32(0), float32(0)
		if split {
			frameTop = landscapeHeaderBand
			frameBottom = landscapeFrameBottom(bottom)
		}
		picture := ui.Box().Key("player-picture").Style(style.Position(style.Absolute), style.Left(0), style.Top(frameTop), style.Bottom(frameBottom), style.Width(pictureWidth), style.Overflow(style.Clip))
		var gesture ui.Reader[pictureGesture]
		picture.Children(func() {
			if blocked {
				s.playerStageNotice(p)
			} else if p.player != nil {
				playerVideo(p, pictureWidth, max(0, height-frameTop-frameBottom))
				if !p.live {
					ui.Show(func() bool {
						controls.Get()
						return p.dmPrefs.Enabled
					}, p.danmakuOverlay)
				}
			}
			playerScrims()
			if !blocked && !p.locked {
				tap := ui.Box().Key("player-picture-input").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0))
				single := func() {
					if split {
						p.panel = panelNone
						p.controlsUntil = c.Now().Add(4 * time.Second)
						s.refresh()
						return
					}
					if c.Now().Before(p.controlsUntil) && p.vp.Playing {
						p.controlsUntil = time.Time{}
					} else {
						p.controlsUntil = c.Now().Add(4 * time.Second)
					}
					controls.Notify()
				}
				if gestures {
					gesture = p.bindPictureGesture(tap, pictureWidth, height-frameTop-frameBottom, p.player, p.applyPictureLevel, single, func() { s.togglePlay(p) })
				} else {
					tap.OnClick(single)
				}
			}
			tick := ui.NewSignal(struct{}{})
			ui.Dynamic(func() {
				controls.Get()
				tick.Get()
				if gesture != nil && gesture.Get().showing() {
					p.showPictureGesture()
					return
				}
				buffering := !blocked && !p.locked && p.stall.offerRetry && p.playRequested()
				if buffering {
					stageCenter().Children(func() {
						label := "缓冲较慢，重试"
						if p.stall.seeking {
							label = "跳转未完成，重试"
						}
						ui.Button(label).OnClick(s.action(func() { s.retryStalledPlayback(p) }))
					})
				} else {
					buffering = !blocked && p.showBuffering(tick.Notify)
				}
				if p.locked {
					s.playerLockButton(p)
					return
				}
				if !blocked && !p.controlsVisible(c.Now()) {
					return
				}
				if !blocked && p.vp.Playing && p.panel == panelNone && p.controlsUntil.After(c.Now()) {
					ui.OnCleanup(c.After(p.controlsUntil.Sub(c.Now()), func() {
						if !p.seekDragging {
							controls.Notify()
						}
					}))
				}
				if !split {
					s.playerTitleRow(p, fullscreen, right)
				}
				if p.panel == panelNone {
					s.playerQualityBadge(p)
				}
				if fullscreen && !blocked {
					if !buffering {
						s.playerCenterControls(p)
					}
					s.playerLockButton(p)
				}
			})
		})
		ui.Dynamic(func() {
			controls.Get()
			if s.player != p || blocked || p.locked || (gesture != nil && gesture.Get().showing()) || !p.controlsVisible(c.Now()) {
				return
			}
			if split && p.hasLandscapeDrawer() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Height(landscapeHeaderBand), style.Background(colVideoBG)).PassThrough(true)
				s.playerTitleRow(p, true, width-pictureWidth)
				s.landscapeDrawer(p, pictureWidth)
				if bottom > 120 {
					return // Keep the transport row clear of the drawer while typing.
				}
			}
			s.playerBottomBar(p, fullscreen)
		})
		if !p.locked {
			s.stageActionToast(p, fullscreen, c.Now())
		}
	})
}

func playerScrims() {
	ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Height(64), ui.GradientFill(topBarGradient)).PassThrough(true)
	ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(72), ui.GradientFill(botBarGradient)).PassThrough(true)
}

func playerVideo(p *playerState, width, height float32) {
	video := p.player.view().PassThrough(true)
	// Native video is composited through its view. Keep the letterbox in the
	// painted stage so it uses the player's black background.
	rect := fitRect(ui.Rect{W: width, H: height}, p.vp.Width, p.vp.Height)
	video.Style(style.Position(style.Absolute), style.Left(rect.X), style.Top(rect.Y), style.Width(rect.W), style.Height(rect.H))
}

func stageCenter() ui.Element {
	return ui.Column().Style(style.Position(style.Absolute), style.Left(16), style.Right(16), style.Top(0), style.Bottom(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).PassThrough(true)
}

func (s *shell) playerStageNotice(p *playerState) {
	stageCenter().Children(func() {
		if p.needsQuarkLogin && quarkWebLogin != nil {
			s.quarkLoginButton(p, func() { s.openCurrentEpisode(p) })
			return
		}
		message := p.openErr
		if p.opening {
			message = "正在打开…"
		} else if message == "" {
			message = "播放失败，检查网络后重试"
		}
		ui.Text(message).Style(style.FontSize(15), style.TextColor(colText), style.TextAlign(style.Center), style.MaxLines(2))
		if !p.opening {
			ui.Button("重试").OnClick(s.action(func() {
				p.failoverUsed = false
				p.failoverUndo = nil
				if p.needsSourceDetail {
					s.loadPlayerSource(p)
				} else if p.backgroundPaused {
					s.resumeInterruptedPlayback(p)
				} else {
					s.teardownEngine(p)
					s.openCurrentEpisode(p)
				}
			}))
		}
	})
}

func (p *playerState) controlsVisible(now time.Time) bool {
	return p.panel != panelNone || p.backgroundPaused || !p.vp.Playing || now.Before(p.controlsUntil)
}

func (s *shell) requestPlayback(p *playerState) {
	p.bufferAfter = time.Now().Add(playerStartBufferDelay)
	if p.ratePending {
		p.ratePending = false
		p.player.SetRate(p.rate)
	}
	if !p.started {
		if p.vp.Error == "" {
			s.armStartupTimeout(p, p.openGeneration)
		}
	} else {
		s.watchPlayback(p)
		target, seeking := p.confirmedPosition(), p.stall.seeking
		if p.usesEpisodeClock() && p.ads.clock.seekPending(p.ads.clock.now()) {
			target, seeking = p.ads.clock.seekTarget, true
		} else if p.stall.seeking {
			target = p.stall.target
		}
		p.trackPosition(time.Now(), target, seeking)
	}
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
		p.cancelPlaybackTimeout()
		p.player.Pause()
	} else {
		s.requestPlayback(p)
		p.player.SetVolume(p.playerVolume())
		p.player.Play()
	}
	p.updateScreenAwake(p.playRequested() && !s.pip.resigned, mygo.Power.KeepAwake)
	s.syncPiP(p)
	s.refresh()
}

func (p *playerState) playbackNeedsRecovery() bool {
	return p.recoveryRequested && p.openedReady && (p.player == nil || p.opened == nil || p.vp.Error != "")
}

// recoverInterruptedPlayback rebuilds only the native engine when the proxy
// session is still owned by this episode. Re-resolve the episode if that
// session is gone or the engine cannot consume its URL.
func (s *shell) recoverInterruptedPlayback(p *playerState) {
	p.recoveryRequested = false
	p.openErr = ""
	p.started = false
	p.stall = playbackStall{}
	p.vp = videoplayer.State{}
	p.engineSeeking = false
	p.nonClockUnconfirmed = false
	p.seeked = false
	p.resumeTarget = 0
	if p.player != nil {
		p.engineGeneration++
		p.player.Destroy()
		p.player = nil
	}
	if p.opened != nil {
		s.startEngine(p, p.opened)
		if p.player != nil && p.openErr == "" {
			return
		}
		if s.restoreOriginal(p, nil, "去广播放异常，已恢复原版") {
			return
		}
		// The session was valid, but this device/window could not rebuild
		// the native player. Keep the error visible and wait for an explicit
		// retry instead of resolving a one-shot source again.
		p.closeOpened()
		return
	}
	s.openEpisode(p, true)
}

func (s *shell) resumeInterruptedPlayback(p *playerState) {
	s.setPlaybackInactive(false)
	p.backgroundPaused = false
	if p.player != nil && p.opened != nil && p.vp.Error == "" {
		s.requestPlayback(p)
		if target := p.resumePosition(); p.vp.Ready && !p.ads.pending && target > 0 {
			if p.usesEpisodeClock() && p.ads.clock.seekPending(p.ads.clock.now()) && (p.ads.clock.seekTarget-target).Abs() <= time.Second {
				// The current engine is already seeking to this target; keep waiting without duplicating Seek.
				p.ads.clock.extendSeek(p.ads.clock.now())
			} else if (p.confirmedPosition() - target).Abs() > time.Second {
				hadConfirmed := p.hasConfirmedPosition()
				p.seekPlayback(p.player, target)
				if p.usesEpisodeClock() && !hadConfirmed {
					p.ads.clock.hasConfirmed = false
				}
				p.resumeTarget = target.Seconds()
			}
		}
		p.player.SetVolume(p.playerVolume())
		p.player.Play()
		p.updateScreenAwake(true, mygo.Power.KeepAwake)
		s.syncPiP(p)
		return
	}
	// There is no usable engine/session left, so resolve the same episode.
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
	// 6px top padding, 44px controls, 8px bottom padding.
	landscapeTransportBar = 58
)

func (s *shell) playerTitleRow(p *playerState, fullscreen bool, right float32) {
	c := ui.Current()
	left := c.SafeArea().Get().Left
	// The page handles the top inset. Keep the notch clear on the sides.
	row := ui.Row().Style(style.Position(style.Absolute), style.Left(left), style.Right(right), style.Top(0), style.Padding(6, 12, 6, 12), style.Gap(10), style.Align(style.Center)).PassThrough(true)
	if fullscreen {
		row.Style(style.Top(landscapeHeaderTop), style.Padding(0, 14))
	}
	row.Children(func() {
		if p.fullscreen {
			back := playerCircleButton(landscapeHeaderSize, "退出全屏", func() {
				ui.Text("‹").Style(style.FontSize(22), style.TextColor(colText))
			})
			back.OnClick(s.action(func() {
				s.exitFullscreen(p)
			}))
		} else {
			backControl("返回").OnClick(s.action(func() { s.closePlayer() }))
		}
		if fullscreen || p.live {
			ui.Text(p.displayTitle()).Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(colText), ui.TextShadow(0, 1, 4, colTextSh), style.Grow(1), style.Basis(0), style.MinWidth(0), style.SingleLine(true), style.MaxLines(1))
		}
	})
}

func (s *shell) playerQualityBadge(p *playerState) {
	c := ui.Current()
	if p.opening || p.openErr != "" || p.vp.Error != "" {
		return
	}
	label := p.qualityBadge()
	if label == "" {
		return
	}
	right := c.SafeArea().Get().Right
	ui.Text(label).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(colText), style.LetterSpacing(0.4), style.Background(style.RGBA(13, 17, 28, 0.55)), style.Radius(6), style.Padding(3, 8), style.Position(style.Absolute), style.Right(right+14), style.Top(12))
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

func (s *shell) playerCenterControls(p *playerState) {
	ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(28)).PassThrough(true).Children(func() {
		if !p.live {
			s.playerNudge(p, false)
		}
		glyph, label := iconPlay, "播放"
		if p.playRequested() {
			glyph, label = iconPause, "暂停"
		}
		play := playerCircleButton(64, label, func() { iconFill(28, colText, glyph) })
		play.OnClick(s.action(func() {
			s.togglePlay(p)
		}))
		if !p.live {
			s.playerNudge(p, true)
		}
	})
}

func (s *shell) playerLockButton(p *playerState) {
	c := ui.Current()
	right := c.SafeArea().Get().Right
	icon, label := playerUnlockedIcon, "锁屏"
	if p.locked {
		icon, label = playerLockedIcon, "解锁"
	}
	ui.Column().Style(style.Position(style.Absolute), style.Right(16+right), style.Top(0), style.Bottom(0), style.Justify(style.Center)).PassThrough(true).Children(func() {
		lock := playerCircleButton(48, label, func() {
			ui.Icon(icon).Style(style.Width(22), style.Height(22), style.TextColor(colText)).PassThrough(true)
		})
		lock.OnClick(s.action(func() {
			p.locked = !p.locked
			if p.locked {
				p.panel = panelNone
			} else {
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}
		}))
	})
}

// The skip length matches the labels and the 10 drawn in the Tabler SVGs.
const playerNudgeStep = 10 * time.Second

func (s *shell) playerNudge(p *playerState, forward bool) {
	icon, label, delta := playerRewindIcon, "快退10秒", -playerNudgeStep
	if forward {
		icon, label, delta = playerForwardIcon, "快进10秒", playerNudgeStep
	}
	btn := playerCircleButton(48, label, func() {
		ui.Icon(icon).Style(style.Width(28), style.Height(28), style.TextColor(colText)).PassThrough(true)
	})
	btn.OnClick(s.action(func() {
		s.nudgePlayback(p, delta)
	}))
}

func (s *shell) nudgePlayback(p *playerState, delta time.Duration) {
	if p.player == nil {
		return
	}
	base := time.Duration(p.seekPos * float64(time.Second))
	if p.usesEpisodeClock() && p.ads.clock.seekPending(p.ads.clock.now()) {
		base = p.ads.clock.seekTarget
	} else if p.stall.seeking {
		base = p.stall.target
	}
	target := p.playbackTarget(base + delta)
	p.noteManualSeek(target)
	p.seekPlayback(p.player, target)
	p.controlsUntil = time.Now().Add(4 * time.Second)
}

func (s *shell) playerBottomBar(p *playerState, fullscreen bool) {
	c := ui.Current()
	insets := c.SafeArea().Get()
	right, bottom, left := insets.Right, insets.Bottom, insets.Left
	usable := c.Size().Peek().Width - left - right
	// In narrow split windows the same actions are available in 选集 and 更多.
	showSkip := fullscreen && !p.live && usable >= 510
	bar := ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Padding(6, 12, 8, 12), style.Gap(6), style.Align(style.Center)).PassThrough(true)
	if fullscreen {
		bar.Style(style.Left(left+14), style.Right(right+14), style.Bottom(bottom+12), style.Gap(4))
		// Leave room for the seek track beside two hour-long timestamps.
		if !p.live && usable < 568 {
			bar.Style(style.Padding(6, 0, 8, 0), style.Gap(2))
		}
	} else if !p.live {
		bar.Style(style.Left(left), style.Right(right), style.Padding(6, 4, 8, 4), style.Gap(4))
	}
	bar.Children(func() {
		if showSkip {
			s.playerSkip(p, -1)
		}
		s.playerPlayButton(p)
		if showSkip {
			s.playerSkip(p, 1)
		}
		s.playerSeek(p, !fullscreen || usable >= 350)
		if fullscreen && !p.live && usable >= 420 {
			// Keep the video mounted and the current drawer in place on repeated taps.
			refreshControls := func() {
				p.controlsUntil = c.Now().Add(4 * time.Second)
				p.controlsChanged.Notify()
			}
			playerDanmakuButton(p.dmPrefs.Enabled).OnClick(func() {
				s.toggleDanmaku(p)
				refreshControls()
			})
			playerRateButton(p.rate).OnClick(func() {
				p.cycleRate()
				refreshControls()
			})
		}
		if fullscreen && !p.live {
			epFG := colText
			if p.panel == panelEpisodes {
				epFG = colAccentLt
			}
			ui.Text("选集").Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(epFG), style.Padding(8, 4), style.NoShrink(true)).
				Role(ui.RoleButton).OnClick(s.action(func() {
				if p.panel == panelEpisodes {
					p.panel = panelNone
				} else {
					p.panel = panelEpisodes
					p.landscapeEpTab = landscapeEpEpisodes
				}
			}))
			playerGlyphButton("更多", iconMore, true).OnClick(s.action(func() {
				if p.panel == panelMore && p.landscapeMoreTab == landscapeMoreDanmaku {
					p.panel = panelNone
				} else {
					p.panel = panelMore
					p.landscapeMoreTab = landscapeMoreDanmaku
				}
			}))
		}
		fsLabel := "全屏"
		if p.fullscreen {
			fsLabel = "退出全屏"
		}
		playerGlyphButton(fsLabel, iconFullscreen, false).OnClick(s.action(func() {
			if p.fullscreen {
				s.exitFullscreen(p)
			} else {
				s.enterFullscreen(p)
			}
		}))
	})
}

func (p *playerState) togglePanel(target int) {
	if p.panel == target {
		p.panel = panelNone
	} else {
		p.panel = target
	}
}

func (s *shell) playerPlayButton(p *playerState) {
	glyph, label := iconPlay, "播放"
	if p.playRequested() {
		glyph, label = iconPause, "暂停"
	}
	playerGlyphButton(label, glyph, true).OnClick(s.action(func() {
		s.togglePlay(p)
	}))
}

func (s *shell) playerSkip(p *playerState, dir int) {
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
	btn := playerGlyphButton(label, glyph, true)
	if disabled {
		btn.Disabled(true).Style(ui.LiveOpacity(0.35))
	} else {
		btn.OnClick(s.action(func() { s.switchPlayerEpisode(next) }))
	}
}

// The settings pane still shows progress when the transport controls hide.
// Share one display position, including drag previews, for the whole session.
func (p *playerState) seekSignal() *ui.Signal[float64] {
	if p.seekValue == nil {
		p.seekValue = ui.NewSignal(p.seekPos)
	}
	return p.seekValue
}

func (p *playerState) setSeekPosition(pos time.Duration) {
	p.seekPos = pos.Seconds()
	if p.seekValue != nil && !p.seekDragging {
		p.seekValue.Set(p.seekPos)
	}
}

func (s *shell) playerSeek(p *playerState, showClock bool) {
	if p.live {
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
		return
	}
	gap := float32(6)
	if p.fullscreen {
		gap = 10
	}
	ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(gap), style.Align(style.Center)).Children(func() {
		hi := max(p.vp.Duration.Seconds(), 1)
		value := p.seekSignal()
		ui.OnCleanup(func() {
			if p.seekDragging {
				p.seekDragging = false
				p.refreshAfterSeek = false
				value.Set(p.seekPos)
				p.resumeTailAdvance()
			}
		})
		seek := ui.SliderBase(value, 0, hi).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(22), style.Padding(0, 7, 0, 7)).Label("播放进度")
		cached := videoCacheRanges(p.player)
		ui.Effect(func() {
			value.Get()
			if cached != nil {
				cached.Get()
			}
			seek.Repaint()
		})
		seek.Draw(func(paint *ui.Painter, r ui.Rect) {
			fraction := min(max(value.Peek()/hi, 0), 1)
			x0, x1 := r.X+7, r.X+r.W-7
			width := max(x1-x0, 0)
			trackY := r.Y + (r.H-4)/2
			paint.Fill(ui.Rect{X: x0, Y: trackY, W: width, H: 4}, style.RGBA(255, 255, 255, 0.28), 2)
			fillW := width * float32(fraction)
			paint.Fill(ui.Rect{X: x0, Y: trackY, W: fillW, H: 4}, colAccent, 2)
			// A seek can leave several separate buffered intervals. Tint the
			// played portion too so the user can see where rewind is cached.
			if cached != nil && p.vp.Duration > 0 {
				for _, span := range cached.Peek() {
					start := min(max(span.Start.Seconds()/hi, 0), 1)
					end := min(max(span.End.Seconds()/hi, 0), 1)
					if end > start {
						paint.Fill(ui.Rect{X: x0 + width*float32(start), Y: trackY, W: width * float32(end-start), H: 4}, style.RGBA(255, 255, 255, 0.42), 2)
					}
				}
			}
			paint.Fill(ui.Rect{X: x0 + fillW - 6.5, Y: r.Y + (r.H-13)/2, W: 13, H: 13}, style.RGB(255, 255, 255), 6.5)
		})
		c := ui.Current()
		commit := func() {
			if p.player != nil {
				target := time.Duration(value.Peek() * float64(time.Second))
				p.noteManualSeek(target)
				p.seekPlayback(p.player, target)
				p.controlsUntil = c.Now().Add(4 * time.Second)
			}
		}
		// SliderBase updates the preview on every move. Only release should
		// interrupt the current download and seek to the new position.
		seek.OnPointer(func(e ui.PointerEvent) {
			if e.Button != 0 || p.seekValue != value {
				return
			}
			switch e.Kind {
			case ui.PointerPress:
				p.seekDragging = true
			case ui.PointerRelease, ui.PointerCancel:
				if !p.seekDragging {
					return
				}
				p.seekDragging = false
				if e.Kind == ui.PointerRelease {
					commit()
				} else {
					value.Set(p.seekPos)
					p.resumeTailAdvance()
				}
				if p.refreshAfterSeek {
					p.refreshAfterSeek = false
					s.refresh()
				} else if p.controlsChanged != nil {
					p.controlsChanged.Notify()
				}
			}
		})
		seek.OnChange(func() {
			if !p.seekDragging { // Keyboard and accessibility actions.
				commit()
			}
		})
		if !showClock {
			return
		}
		ui.Text(func() string {
			return formatClock(time.Duration(value.Get()*float64(time.Second))) + "/" + formatClock(p.vp.Duration)
		}).Style(style.FontSize(11), style.TextColor(style.RGBA(255, 255, 255, 0.85)), style.NoShrink(true))
	})
}

func playerBarButton(label string) ui.Element {
	return ui.Column().Style(style.Width(44), style.Height(44), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).
		Role(ui.RoleButton).Label(label)
}

func playerDanmakuButton(on bool) ui.Element {
	color := colText
	if on {
		color = colAccentLt
	}
	btn := playerBarButton("弹幕").Role(ui.RoleCheckBox).Checked(on)
	btn.Children(func() {
		ui.Text("弹").Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(color)).PassThrough(true)
	})
	return btn
}

func playerRateButton(rate float64) ui.Element {
	color := colText
	if rate > 0 && math.Abs(rate-1) >= 0.01 {
		color = colAccentLt
	}
	btn := playerBarButton("倍速")
	btn.Children(func() {
		ui.Text(playerRateText(rate)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true)).PassThrough(true)
	})
	return btn
}

func playerGlyphButton(label string, draw iconDraw, filled bool) ui.Element {
	btn := playerBarButton(label)
	btn.Children(func() {
		if filled {
			iconFill(20, colText, draw)
		} else {
			iconBox(21, colText, draw)
		}
	})
	return btn
}

func playerCircleButton(size float32, label string, glyph func()) ui.Element {
	btn := ui.Column().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Background(colPlayerControl), style.BorderWidth(1), style.BorderColor(colGlassBrd12), style.Radius(size/2)).
		Role(ui.RoleButton).Label(label)
	btn.Style(style.Pressed(style.Background(colAccentBrd), style.BorderColor(colAccent)))
	btn.Children(glyph)
	return btn
}

var playerRateCycle = []float64{0.5, 0.75, 1, 1.5, 2}

var playerRateLabels = map[float64]string{0.5: "0.5x", 0.75: "0.75x", 1: "1.0x", 1.25: "1.25x", 1.5: "1.5x", 2: "2.0x"}

func playerRateText(rate float64) string {
	if s, ok := playerRateLabels[rate]; ok {
		return s
	}
	return rateLabel(rate)
}

func (p *playerState) cycleRate() {
	// The settings grid also offers 1.25x. Advance from there to 1.5x.
	next := playerRateCycle[0]
	for _, rate := range playerRateCycle {
		if rate > p.rate {
			next = rate
			break
		}
	}
	p.applyPlaybackRate(next)
	p.dmLayer.Repaint()
}

func (p *playerState) applyPlaybackRate(rate float64) {
	p.setPlaybackRate(rate)
	if p.player != nil && !p.vp.Ended && p.vp.Error == "" {
		// System players may resume on SetRate. Apply even a return to 1x
		// on the next explicit play request, without disturbing the pause.
		p.ratePending = p.backgroundPaused || !p.playRequested() && isSystemVideo(p.player)
		if !p.ratePending {
			p.player.SetRate(rate)
		}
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
	s.saveDanmakuEnabled(p.dmPrefs.Enabled)
	if len(p.dmRaw) == 0 && p.opened != nil {
		s.loadDanmaku(p, p.opened)
	}
}

// Only the first tap starts a writer. Later taps replace its pending value
// so an older save cannot overwrite the final choice.
func (s *shell) saveDanmakuEnabled(enabled bool) {
	pending := &s.pendingDMEnabled
	if s.svc == nil || pending.Swap(&enabled) != nil {
		return
	}
	go logging.Guard("saveDanmakuEnabled", func() {
		for {
			value := pending.Load()
			if err := s.svc.SetSetting(app.SettingDanmakuEnabled, *value); err != nil {
				logging.Warn(context.Background(), "danmaku toggle write failed")
			}
			if pending.CompareAndSwap(value, nil) {
				return
			}
		}
	})
}

func (p *playerState) portraitTabs() []int {
	line, _ := p.currentLine()
	multiEp := len(line.Episodes) > 1
	hasSources := len(p.sources) > 0 || len(p.detail.Sources) > 1
	tabs := make([]int, 0, 4)
	if multiEp {
		tabs = append(tabs, portraitTabEpisodes)
	}
	if hasSources {
		tabs = append(tabs, portraitTabSources)
	}
	tabs = append(tabs, portraitTabSettings, portraitTabDanmaku)
	return tabs
}

func (p *playerState) activePortraitTab(tabs []int) int {
	if p.panel == panelDanmaku || p.panel == panelMore {
		return portraitTabDanmaku
	}
	if p.portraitTabSet && slices.Contains(tabs, p.portraitTab) {
		return p.portraitTab
	}
	if (p.openErr != "" || p.vp.Error != "") && slices.Contains(tabs, portraitTabSources) {
		return portraitTabSources
	}
	if len(tabs) > 0 {
		return tabs[0]
	}
	return portraitTabDanmaku
}

func portraitTabLabel(tab int) string {
	switch tab {
	case portraitTabEpisodes:
		return "选集"
	case portraitTabSources:
		return "片源"
	case portraitTabSettings:
		return "设置"
	case portraitTabDanmaku:
		return "弹幕"
	default:
		return ""
	}
}

func (s *shell) selectPortraitTab(p *playerState, tab int) {
	p.portraitTab = tab
	p.portraitTabSet = true
	if tab == portraitTabDanmaku {
		p.panel = panelDanmaku
	} else {
		p.panel = panelNone
	}
}

func portraitTabAccessLabel(tab int) string {
	switch tab {
	case portraitTabSettings:
		return "播放设置"
	case portraitTabDanmaku:
		return "弹幕设置"
	default:
		return portraitTabLabel(tab)
	}
}

func (s *shell) portraitHeader(p *playerState, tabs []int, active int) {
	c := ui.Current()
	ui.Column().Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
		ui.Text(p.title).Style(
			style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(colText),
			style.Padding(14, 16, 2, 16), style.SingleLine(true), style.MaxLines(1),
		)
		if len(tabs) > 1 {
			const (
				navPadX float32 = 16
				navGap  float32 = 22
				tabPadX float32 = navGap / 2
			)
			rateBadge := ""
			if p.rate > 0 && math.Abs(p.rate-1) >= 0.01 {
				rateBadge = playerRateText(p.rate)
			}
			line, _ := p.currentLine()
			hasSkipDot := len(line.Episodes) > 1 && rateBadge == "" && p.hasSkipMarkers() && p.skipActive()
			hasDmDot := len(p.dmRaw) > 0 && p.dmPrefs.Enabled

			// Measure each tab center using its rendered label style. Using
			// padding on the tabs instead of row gap keeps the same visual
			// spacing (22pt) while expanding tap targets and removing dead gaps.
			if p.portraitTabCenters == nil {
				p.portraitTabCenters = make(map[int]float32, len(tabs))
			}
			var sigBuf strings.Builder
			cursor := navPadX - tabPadX
			for _, tab := range tabs {
				label := portraitTabLabel(tab)
				txtStyle := style.Of(style.FontSize(14.5))
				if tab == active {
					txtStyle = style.Of(style.FontSize(15), style.FontWeight(style.Bold))
				}
				w := c.ShapeText(label, txtStyle, 0).Width + tabPadX*2
				if tab == portraitTabSettings && rateBadge != "" {
					bw := c.ShapeText(rateBadge, style.Of(style.FontSize(10), style.FontWeight(style.Bold)), 0).Width + 12
					w += 4 + bw
				} else if (tab == portraitTabSettings && hasSkipDot) || (tab == portraitTabDanmaku && hasDmDot) {
					w += 9
				}
				p.portraitTabCenters[tab] = cursor + w/2
				cursor += w
				fmt.Fprintf(&sigBuf, "%d|", tab)
			}
			fmt.Fprintf(&sigBuf, "r=%s|s=%v|d=%v", rateBadge, hasSkipDot, hasDmDot)
			sig := sigBuf.String()
			targetX := p.portraitTabCenters[active]
			ind := s.portraitTabInd
			if ind != nil {
				if !p.portraitIndInit || p.portraitIndKey != sig {
					p.portraitIndInit = true
					p.portraitIndKey = sig
					p.portraitIndTab = active
					ind.Jump(targetX)
				} else if p.portraitIndTab != active || abs32(ind.Target()-targetX) > 0.5 {
					p.portraitIndTab = active
					ind.Set(targetX)
				}
			}

			ui.Box().Style(style.Width(style.Fill), style.Height(44)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Height(44), style.Padding(0, navPadX-tabPadX), style.Align(style.Center)).Children(func() {
					for _, tab := range tabs {
						tab := tab
						on := tab == active
						label := portraitTabLabel(tab)
						fg := colMuted
						size := float32(14.5)
						if on {
							fg = colText
							size = 15
						}
						item := ui.Row().Style(style.Height(44), style.Padding(0, tabPadX), style.Align(style.Center), style.Gap(4), style.NoShrink(true)).
							Role(ui.RoleButton).Label(portraitTabAccessLabel(tab))
						item.Children(func() {
							txt := ui.Text(label).Style(style.FontSize(size), style.TextColor(fg), style.SingleLine(true))
							if on {
								txt.Style(style.FontWeight(style.Bold))
							}
							if tab == portraitTabSettings && rateBadge != "" {
								ui.Text(rateBadge).Style(
									style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(colAccentLt),
									style.Background(colAccentSft), style.BorderWidth(1), style.BorderColor(colAccentBrd),
									style.Radius(999), style.Padding(1, 5), style.SingleLine(true), style.NoShrink(true),
								)
							} else if (tab == portraitTabSettings && hasSkipDot) || (tab == portraitTabDanmaku && hasDmDot) {
								ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(colOK), style.Margin(0, 0, 8, 0))
							}
						})
						item.OnClick(s.action(func() {
							s.selectPortraitTab(p, tab)
						}))
					}
				})
				if ind != nil {
					ui.Box().Style(
						style.Position(style.Absolute), style.Left(-9), style.Bottom(1),
						style.Width(18), style.Height(3), style.Radius(1.5), style.Background(colAccent),
						ui.LivePose(ui.AnimatedPose{X: ind}),
					).PassThrough(true)
				} else {
					ui.Box().Style(
						style.Position(style.Absolute), style.Left(targetX-9), style.Bottom(1),
						style.Width(18), style.Height(3), style.Radius(1.5), style.Background(colAccent),
					).PassThrough(true)
				}
			})
		}
	})
}

func (s *shell) portraitPane(p *playerState, active int) {
	switch active {
	case portraitTabEpisodes:
		s.portraitEpisodesPane(p)
	case portraitTabSources:
		s.portraitSourcesPane(p)
	case portraitTabSettings:
		s.portraitSettingsPane(p)
	case portraitTabDanmaku:
		s.portraitDanmaku(p)
	}
}

const portraitEpisodeRangeSize = 50

func (s *shell) portraitEpisodesPane(p *playerState) {
	line, _ := p.currentLine()
	eps := line.Episodes
	if len(eps) == 0 {
		if p.needsSourceDetail && p.opening {
			skelEpisodeGrid(16)
			return
		}
		ui.Text("这个源没有剧集").Style(style.FontSize(13), style.TextColor(colMuted), style.Padding(4, 16, 0, 16))
		return
	}
	start, end := 0, len(eps)
	if len(eps) > portraitEpisodeRangeSize {
		pages := (len(eps) + portraitEpisodeRangeSize - 1) / portraitEpisodeRangeSize
		if !p.epRangeSet {
			p.epRangePage = p.epIdx / portraitEpisodeRangeSize
		}
		if p.epRangePage < 0 {
			p.epRangePage = 0
		}
		if p.epRangePage >= pages {
			p.epRangePage = pages - 1
		}
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Gap(18), style.Padding(0, 16, 10, 16)).Children(func() {
			for page := range pages {
				page := page
				from := page*portraitEpisodeRangeSize + 1
				to := min((page+1)*portraitEpisodeRangeSize, len(eps))
				label := fmt.Sprintf("%d–%d", from, to)
				fg := colFaint
				if page == p.epRangePage {
					fg = colAccentLt
				}
				ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(fg), style.Padding(4, 0), style.NoShrink(true)).
					Role(ui.RoleButton).OnClick(s.action(func() {
					p.epRangePage = page
					p.epRangeSet = true
				}))
			}
		})
		start = p.epRangePage * portraitEpisodeRangeSize
		end = min(start+portraitEpisodeRangeSize, len(eps))
	}
	selected := -1
	if p.epIdx >= start && p.epIdx < end {
		selected = p.epIdx - start
	}
	showEpisodeChoices(episodeNames(eps[start:end]), selected, true, nil, nil, portraitEpisodeRowWidth(), 16, p.needsSourceDetail, func(i int) {
		defer s.refresh()
		target := start + i
		if target != p.epIdx {
			s.switchPlayerEpisode(target)
		}
	})
}

func (s *shell) portraitSourcesPane(p *playerState) {
	s.sourcesAndLinesList(p, 16)
}

func (s *shell) sourcesAndLinesList(p *playerState, padX float32) {
	if len(p.sources) > 0 {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, padX)).Children(func() {
			for i, src := range p.sources {
				i, src := i, src
				selected := i == p.srcIdx
				nameColor := colText
				switch {
				case selected:
					nameColor = colAccentLt
				case src.degraded:
					nameColor = colMuted
				}
				row := ui.Row().Key(i).Style(
					style.Width(style.Fill), style.MinHeight(46),
					style.Padding(9, 2), style.Gap(10), style.Align(style.Center),
				)
				if i < len(p.sources)-1 {
					row.Style(style.BorderColor(colLineSoft), style.BorderWidth(0, 0, 1, 0))
				}
				row.Children(func() {
					ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
						nameText := ui.Text(src.label).Style(style.FontSize(14), style.TextColor(nameColor), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.MaxLines(1))
						if selected {
							nameText.Style(style.FontWeight(style.Bold))
						}
						if src.degraded {
							ui.Text("连续失败").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(colAccentLt), style.NoShrink(true))
						} else if src.preferred {
							ui.Text("上次可用").Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(colOK), style.NoShrink(true))
						}
					})
					if ms := latencyText(src.latency); ms != "" {
						msColor := colFaint
						if selected {
							msColor = colAccentLt
						}
						ui.Text(ms).Style(style.FontSize(12), style.TextColor(msColor), style.NoShrink(true))
					}
				})
				row.OnClick(s.action(func() {
					if i != p.srcIdx {
						s.switchPlayerSource(i)
					}
				}))
			}
		})
	}
	if p.needsSourceDetail {
		if p.opening {
			skelLineChips(padX, true)
		}
		return
	}
	if len(p.detail.Sources) <= 1 {
		return
	}
	topPad := float32(16)
	if len(p.sources) == 0 {
		topPad = 2
	}
	ui.Text("线路").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(colFaint), style.Padding(topPad, padX, 8, padX))
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Padding(0, padX)).Children(func() {
		for i, line := range p.detail.Sources {
			i, line := i, line
			chip(line.Name, i == p.lineIdx).OnClick(s.action(func() {
				if i != p.lineIdx {
					s.selectPlayerLine(p, i)
				}
			}))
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
	pos := p.sourcePosition()
	// Flush the old recorder before installing the destination resume point.
	s.teardownEngine(p)
	p.startPos = 0
	p.contentStart = false
	p.lineIdx = idx
	p.epIdx = 0
	if line, ok := p.currentLine(); ok {
		if ei := episodeIndexByName(line.Episodes, keep); ei >= 0 {
			p.epIdx = ei
			p.startPos = pos
			p.contentStart = true
		}
	}
	p.epRevealed = -1
	p.epRangeSet = false
	p.failoverUsed = false
	p.failoverUndo = nil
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

func (s *shell) landscapeDrawer(p *playerState, pictureWidth float32) {
	c := ui.Current()
	insets := c.SafeArea().Get()
	right, bottom := insets.Right, insets.Bottom
	const gutter = 8
	title := danmakuMatchTitle
	if p.panel == panelEpisodes {
		title = "选集"
	}
	ui.Row().Style(style.Position(style.Absolute), style.Left(pictureWidth), style.Right(0), style.Top(0), style.Height(landscapeHeaderBand), style.Padding(landscapeHeaderTop, gutter+right, 0, gutter), style.Align(style.Start)).Children(func() {
		s.landscapeDrawerHeader(p, landscapeHeaderSize)
	})
	// The body lines up with the picture. Its black is only a light veil;
	// the header band above stays solid black with the title row.
	ui.Column().Key(p.panel*10+p.landscapeEpTab*2+p.landscapeMoreTab).Style(style.Position(style.Absolute), style.Left(pictureWidth), style.Right(0), style.Top(landscapeHeaderBand), style.Bottom(landscapeFrameBottom(bottom)), style.Padding(8, gutter+right, 4, gutter), style.Background(style.RGBA(0, 0, 0, 0.10)), style.Overflow(style.Clip)).
		Role(ui.RoleGroup).Label(title).Children(func() {
		pageScroll().TrackScroll(keepScroll(&p.drawerScroll)).Scrollbars(false).Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() { s.panelBody(p) })
		})
	})
}

func (s *shell) landscapeDrawerHeader(p *playerState, buttonSize float32) {
	ui.Row().Style(style.Width(style.Fill), style.Height(landscapeHeaderSize), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Grow(1), style.Basis(0), style.Gap(16), style.Align(style.Center)).Children(func() {
			switch p.panel {
			case panelEpisodes:
				hasSources := len(p.sources) > 0 || len(p.detail.Sources) > 1
				if hasSources {
					s.landscapeHeaderTab("选集", "选集页", p.landscapeEpTab == landscapeEpEpisodes, func() {
						p.landscapeEpTab = landscapeEpEpisodes
					})
					s.landscapeHeaderTab("片源", "片源", p.landscapeEpTab == landscapeEpSources, func() {
						p.landscapeEpTab = landscapeEpSources
					})
				} else {
					ui.Text("选集").Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(colText))
				}
			default:
				s.landscapeHeaderTab("弹幕", "弹幕匹配", p.landscapeMoreTab == landscapeMoreDanmaku, func() {
					p.landscapeMoreTab = landscapeMoreDanmaku
				})
				s.landscapeHeaderTab("设置", "播放设置", p.landscapeMoreTab == landscapeMoreSettings, func() {
					p.landscapeMoreTab = landscapeMoreSettings
				})
			}
		})
		close := playerCircleButton(buttonSize, "关闭面板", func() {
			ui.Text("✕").Style(style.FontSize(14), style.TextColor(colText))
		})
		close.OnClick(s.action(func() {
			p.panel = panelNone
		}))
	})
}

func (s *shell) landscapeHeaderTab(label, accessLabel string, active bool, onTap func()) {
	fg := colMuted
	if active {
		fg = colText
	}
	tab := ui.Column().Style(style.Height(landscapeHeaderSize), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
		Role(ui.RoleButton).Label(accessLabel)
	tab.Children(func() {
		txt := ui.Text(label).Style(style.FontSize(14), style.TextColor(fg), style.SingleLine(true))
		if active {
			txt.Style(style.FontWeight(style.Bold))
		}
		ind := style.Transparent
		if active {
			ind = colAccent
		}
		ui.Box().Style(style.Width(16), style.Height(2.5), style.Radius(2), style.Margin(3, 0, 0, 0), style.Background(ind))
	})
	tab.OnClick(s.action(onTap))
}

const danmakuMatchTitle = "弹幕匹配"

// portraitDanmaku renders danmaku matching and settings in the portrait 弹幕 pane.
func (s *shell) portraitDanmaku(p *playerState) {
	c := ui.Current()
	insets := c.SafeArea().Peek()
	right, left := insets.Right, insets.Left
	ui.Column().Key("portrait-danmaku").Style(style.Width(style.Fill), style.Padding(2, 16+right, 12, 16+left), style.Gap(10)).Children(func() {
		s.danmakuMatchBody(p, false)
	})
}

func (s *shell) panelBody(p *playerState) {
	switch p.panel {
	case panelDanmaku, panelMore:
		if p.landscapeMoreTab == landscapeMoreSettings {
			s.landscapeSettingsBody(p)
			return
		}
		s.danmakuMatchBody(p, true)
	case panelEpisodes:
		if p.landscapeEpTab == landscapeEpSources && (len(p.sources) > 0 || len(p.detail.Sources) > 1) {
			s.sourcesAndLinesList(p, 0)
			return
		}
		line, _ := p.currentLine()
		if len(line.Episodes) == 0 {
			ui.Text("这个源没有剧集").Style(style.FontSize(13), style.TextColor(colMuted))
		} else {
			showEpisodeChoices(episodeNames(line.Episodes), p.epIdx, true, nil, nil, landscapeEpisodeRowWidth(), 0, p.needsSourceDetail, func(i int) {
				if i != p.epIdx {
					p.panel = panelNone
					s.switchPlayerEpisode(i)
					s.refresh()
				}
			})
		}
	}
}

func (p *playerState) danmakuTitle() string {
	if p.dmSeriesTitle != "" {
		return p.dmSeriesTitle
	}
	return p.title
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
	p.dmQuery = p.danmakuTitle()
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

func (s *shell) danmakuMatchBody(p *playerState, landscape bool) {
	p.syncDanmakuQuery()
	loaded := len(p.dmRaw) > 0
	toggleDm := s.action(func() { s.toggleDanmaku(p) })
	if loaded {
		p.danmakuCurrentCard(toggleDm)
	} else if !landscape {
		ui.Row().Key("danmaku-master-toggle").Style(style.Width(style.Fill), style.MinHeight(40), style.Align(style.Center), style.Padding(0, 2, 4, 2), style.BorderColor(style.RGBA(255, 255, 255, 0.06)), style.BorderWidth(0, 0, 1, 0), style.Margin(0, 0, 4, 0)).Children(func() {
			ui.Text("显示弹幕").Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(colText), style.Grow(1), style.Basis(0))
			switchControl(p.dmPrefs.Enabled).Role(ui.RoleCheckBox).Label("显示弹幕").Checked(p.dmPrefs.Enabled).OnClick(toggleDm)
		})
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
		ui.Row().Key("danmaku-match-status").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(7, 10), style.Background(style.RGBA(255, 255, 255, 0.06)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.09)), style.Radius(12), style.Margin(0, 0, 6, 0)).Children(func() {
			iconBox(22, colText, iconDanmaku)
			ui.Text(status).Style(style.FontSize(12.5), style.TextColor(colText), style.Grow(1), style.Basis(0), style.MinWidth(0), style.MaxLines(2))
			if suggested {
				danmakuUseButton("使用自动匹配", false, p.dmPicking).OnClick(s.action(func() {
					s.pickDanmakuCandidate(p, *p.dmSuggested)
				}))
			}
		})
	}
	var title, episode ui.Element
	fields := ui.Row().Key("danmaku-search").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Margin(0, 0, 4, 0)).Children(func() {
		submit := s.action(func() { s.searchDanmaku(p) })
		title = textInput(&p.dmQuery).OnSubmit(submit).
			Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch).
			Placeholder("片名").Style(style.FontSize(12.5), style.Background(style.RGBA(255, 255, 255, 0.07)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.12)), style.Radius(999), style.Padding(8, 14), style.Grow(1), style.Basis(0), style.MinWidth(0)).Label("片名")

		episode = textInput(&p.dmEp).OnSubmit(submit).Keyboard(ui.KeyboardNumber).
			Placeholder("集").Style(style.FontSize(12.5), style.Background(style.RGBA(255, 255, 255, 0.07)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.12)), style.Radius(999), style.Padding(8, 8), style.Width(52), style.NoShrink(true), style.TextAlign(style.Center)).Label("集数")

		search := ui.Text("搜索").Style(style.FontSize(12.5), style.TextColor(colText), style.TextAlign(style.Center), style.Background(style.RGBA(255, 255, 255, 0.12)), style.Radius(999), style.Padding(8, 16), style.NoShrink(true)).
			Role(ui.RoleButton)
		search.OnClick(submit)
	})
	c := ui.Current()
	ui.Watch(c.SafeArea().Get, func(insets, _ ui.Insets) {
		if insets.Bottom > 120 && (title.Focused() || episode.Focused()) {
			ui.OnCleanup(c.After(0, func() { fields.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center}) }))
		}
	})
	if p.dmSearching {
		ui.Text("搜索中…").Style(style.FontSize(12.5), style.TextColor(colMuted))
	}
	for i, cand := range p.dmCandidates {
		plat, title := danmakuCandidateLabel(cand)
		selected := loaded && cand.ID != "" && cand.ID == p.dmSource.ID
		bg, brd := style.RGBA(255, 255, 255, 0.05), style.RGBA(255, 255, 255, 0.08)
		if selected {
			bg, brd = style.RGBA(255, 90, 64, 0.12), colAccentBrd
		}
		row := ui.Row().Key(i).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(6, 10), style.Background(bg), style.BorderWidth(1), style.BorderColor(brd), style.Radius(12), style.Margin(0, 0, 5, 0))
		ui.Watch(row.InView(ui.InViewOptions{}).Get, func(shown, _ bool) {
			if shown {
				s.countDanmakuCandidate(p, cand.ID)
			}
		})
		row.Children(func() {
			danmakuPlatformMark(plat)
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
				danmakuScrollingTitle(title)
				ui.Text(p.danmakuCandidateCountText(cand.ID)).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true))
			})
			danmakuUseButton("使用 "+plat+" "+title, selected, p.dmPicking).OnClick(s.action(func() {
				s.pickDanmakuCandidate(p, cand)
			}))
		})
	}
	if landscape {
		ui.Text("弹幕设置").Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(8, 0, 2, 0))
	}
	s.danmakuDensityRow(p)
	s.danmakuSizeRow(p)
	s.danmakuOpacityRow(p)
	s.danmakuOffsetRow(p)
	row := ui.Row().Style(style.Width(style.Fill), style.Padding(7, 0), style.Align(style.Center)).
		Role(ui.RoleCheckBox).Label("防挡字幕").Checked(p.dmPrefs.ProtectSubtitle)
	row.Children(func() {
		ui.Text("防挡字幕").Style(style.FontSize(12.5), style.TextColor(colMuted), style.Grow(1), style.Basis(0))
		switchControl(p.dmPrefs.ProtectSubtitle).PassThrough(true)
	})
	row.OnClick(s.action(func() {
		p.dmPrefs.ProtectSubtitle = !p.dmPrefs.ProtectSubtitle
		s.saveSetting(app.SettingDanmakuProtectSubtitle, p.dmPrefs.ProtectSubtitle)
	}))
}

func danmakuUseButton(label string, used, busy bool) ui.Element {
	text := "使用"
	bg, fg := colAccent, colAccentText
	if used {
		text = "使用中"
		bg, fg = style.RGBA(255, 255, 255, 0.11), colMuted
	}
	return ui.Text(text).Style(style.FontSize(12), style.TextColor(fg), style.TextAlign(style.Center), style.Background(bg), style.Radius(999), style.Padding(6, 13), style.NoShrink(true)).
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

func (s *shell) danmakuSegmentedRow(label string, labels []string, selected int, onChange func(int)) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(6, 0), style.Align(style.Center), style.BorderColor(style.RGBA(255, 255, 255, 0.06)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(label).Style(style.FontSize(12.5), style.TextColor(colMuted))
		ui.Box().Style(style.Grow(1), style.Basis(0))
		idx := ui.NewSignal(selected)
		danmakuSegments(label, idx, labels).OnChange(s.action(func() {
			if i := idx.Peek(); i >= 0 && i < len(labels) {
				onChange(i)
			}
		}))
	})
}

func (s *shell) danmakuDensityRow(p *playerState) {
	values := []string{"low", "", "high"}
	idx := 1
	for i, value := range values {
		if value == p.dmPrefs.Density {
			idx = i
		}
	}
	s.danmakuSegmentedRow("密度", []string{"稀疏", "适中", "密集"}, idx, func(i int) {
		p.dmPrefs.Density = values[i]
		s.saveSetting(app.SettingDanmakuDensity, p.dmPrefs.Density)
		s.refilterDanmaku(p)
	})
}

func (s *shell) danmakuSizeRow(p *playerState) {
	sizes := []float64{16, 22, 30}
	idx := 1
	if p.dmPrefs.Size < 19 {
		idx = 0
	} else if p.dmPrefs.Size > 26 {
		idx = 2
	}
	s.danmakuSegmentedRow("字号", []string{"小", "中", "大"}, idx, func(i int) {
		p.dmPrefs.Size = sizes[i]
		s.saveSetting(app.SettingDanmakuSize, p.dmPrefs.Size)
	})
}

func (s *shell) danmakuOffsetRow(p *playerState) {
	offset := clampDanmakuOffset(time.Duration(p.dmOffset * float64(time.Second)))
	sec := offset.Seconds()
	valText := fmt.Sprintf("%.1fs", sec)
	valColor := colText
	if math.Abs(sec) >= 0.05 {
		valColor = colAccentLt
		if sec > 0 {
			valText = "+" + valText
		}
	}
	nudge := func(delta float64) {
		next := clampDanmakuOffset(time.Duration(math.Round((p.dmOffset+delta)*10)) * 100 * time.Millisecond)
		p.dmOffset = next.Seconds()
		p.dmLayer.Repaint()
	}
	ui.Row().Style(style.Width(style.Fill), style.Padding(6, 0), style.Align(style.Center), style.BorderColor(style.RGBA(255, 255, 255, 0.06)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text("延迟偏移").Style(style.FontSize(12.5), style.TextColor(colMuted), style.Grow(1), style.Basis(0))
		ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
			skipNudgeButton("−", "弹幕提前0.5秒", 24).OnClick(s.action(func() { nudge(-0.5) }))
			ui.Text(valText).Style(style.FontSize(12.5), style.TextColor(valColor), style.Width(42), style.TextAlign(style.Center), style.NoShrink(true))
			skipNudgeButton("+", "弹幕延后0.5秒", 24).OnClick(s.action(func() { nudge(0.5) }))
		})
	})
}

func (s *shell) danmakuOpacityRow(p *playerState) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(6, 0), style.Gap(12), style.Align(style.Center), style.BorderColor(style.RGBA(255, 255, 255, 0.06)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text("不透明度").Style(style.FontSize(12.5), style.TextColor(colMuted), style.NoShrink(true))
		percent := ui.NewSignal(p.dmPrefs.Opacity * 100)
		slider := ui.StepSlider(percent, 10, 100, 1).Label("弹幕不透明度").Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
		// Preview during a drag, persist on release, and undo canceled touches.
		saved, held := p.dmPrefs.Opacity, false
		save := func() {
			if p.dmPrefs.Opacity != saved {
				saved = p.dmPrefs.Opacity
				s.saveSetting(app.SettingDanmakuOpacity, saved)
			}
		}
		slider.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				held = true
			case ui.PointerCancel:
				held = false
				percent.Set(saved * 100)
				p.dmPrefs.Opacity = saved
				p.dmLayer.Repaint()
			case ui.PointerRelease:
				held = false
				save()
			}
		})
		slider.OnChange(func() {
			p.dmPrefs.Opacity = percent.Peek() / 100
			p.dmLayer.Repaint()
			if !held {
				save()
			}
		})
		ui.Textf("%.0f%%", percent).Style(style.FontSize(12.5), style.TextColor(colAccentLt), style.Width(38), style.NoShrink(true), style.TextAlign(style.End))
	})
}

func danmakuSegments(label string, selected *ui.Signal[int], labels []string) ui.Element {
	parts := ui.SegmentedBase(selected)
	return parts.Group.Label(label).Style(style.Background(style.RGBA(255, 255, 255, 0.05)), style.BorderWidth(1), style.BorderColor(colLine), style.Radius(999), style.Padding(2)).Children(func() {
		for i, label := range labels {
			segment := parts.Segment().Style(style.Radius(999), style.Padding(4, 10))
			fg := colMuted
			on := i == selected.Peek()
			if on {
				segment.Style(style.Background(style.RGBA(255, 90, 64, 0.22)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 90, 64, 0.52)))
				fg = colAccentLt
			}
			segment.Children(func() {
				txt := ui.Text(label).Style(style.FontSize(11.5), style.TextColor(fg), style.NoWrap(true))
				if on {
					txt.Style(style.FontWeight(style.Bold))
				}
			})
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
	go logging.Guard("searchDanmaku", func() {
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
			p.dmCandidates, p.dmListTitle = candidates, title
			for id, count := range p.dmCounts {
				if count == danmakuCountUnavailable {
					delete(p.dmCounts, id)
				}
			}
			if len(candidates) == 0 {
				p.dmStatus = danmakuStatusText(app.DanmakuEmpty, 0, nil)
			}
		})
	})
}

func (s *shell) pickDanmakuCandidate(p *playerState, cand danmaku.Episode) {
	if p.dmPicking {
		return
	}
	p.dmPicking = true
	title := p.dmListTitle
	if title == "" {
		title = p.danmakuTitle()
	}
	ctx := p.episodeCtx
	panel := p.panel
	go logging.Guard("pickDanmakuCandidate", func() {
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
			s.useDanmaku(p, cand, comments, title)
			if !p.dmPrefs.Enabled {
				p.dmPrefs.Enabled = true
				s.saveDanmakuEnabled(true)
			}
			if p.panel == panel {
				p.panel = panelNone
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}
		})
	})
}

// --- danmaku overlay ---

// danmakuOverlay draws scrolling comments over the playback area, including
// letterboxing. Screen.Frame derives every position from media time.
func (p *playerState) danmakuOverlay() {
	p.dmLayer = ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0)).PassThrough(true).Label("弹幕画面").
		Draw(func(paint *ui.Painter, r ui.Rect) {
			if !p.vp.Ready || p.vp.Error != "" {
				return
			}
			picture := fitRect(r, p.vp.Width, p.vp.Height)
			prefs := p.dmPrefs
			area := danmakuAreaRect(picture, r, float32(prefs.Area), prefs.ProtectSubtitle)
			// Scale the overlay only so saved sizes keep their preset and slider position.
			const mobileFontScale = 0.85
			size := float32(prefs.Size * mobileFontScale)
			if area.W <= 0 || area.H < size*1.4 {
				return
			}
			position, visible := p.danmakuTime(p.estimatedMediaPosition(paint.Now()))
			if !visible {
				if p.vp.Playing {
					paint.RepaintAfter(200 * time.Millisecond)
				}
				return
			}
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
					paint.RepaintAfter(min(time.Second, time.Duration(float64(next-position)/rate)))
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
func danmakuAreaRect(picture, bounds ui.Rect, fraction float32, protectSubtitle bool) ui.Rect {
	top, limit := bounds.Y+12, bounds.Y+bounds.H-12
	if protectSubtitle {
		band := max(float32(48), picture.H*0.14)
		limit = min(limit, picture.Y+picture.H-band)
	}
	usable := max(float32(0), limit-top)
	return ui.Rect{X: bounds.X, Y: top, W: bounds.W, H: usable * fraction}
}
