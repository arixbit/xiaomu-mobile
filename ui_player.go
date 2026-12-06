// The player page （播放页）: portrait 16:9 stage with slim controls
// over title/lines/episodes below; fullscreen rotates landscape
// with the floating glass bar (seek row on its own row above, flat
// white icon+text buttons below — YiYi's 2026-12-04 final). Video
// goes through the official videoplayer plugin (AVPlayer /
// MediaPlayer) fed with the local proxy URL from playback.Open;
// danmaku is display-only (auto-match + manual search + display
// settings, portrait bottom sheet / landscape right drawer).
// Live channels play in the same page shape; closing returns to
// the live list.
package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/library"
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
	title    string
	pic      string
	detail   catalog.Detail
	sources  []detailSource
	srcIdx   int
	lineIdx  int
	epIdx    int
	epsOpen  bool
	epScroll ui.ScrollState
	fav      bool
	fromTab  int

	// Live playback (no episodes, no history, no danmaku match).
	live     bool
	liveName string
	liveURL  string
	liveHdrs map[string]string

	// Engine wiring.
	opened   *playback.Opened
	player   *videoplayer.Player
	vp       videoplayer.State
	opening  bool
	openErr  string
	recorder *playback.Recorder
	startPos float64
	seeked   bool
	rate     float64
	seekPos  float64
	cancel   context.CancelFunc

	// Chrome.
	fullscreen    bool
	locked        bool
	panel         int
	controlsUntil time.Time

	// Danmaku.
	dmPrefs      danmakuPrefs
	dmRaw        []danmaku.Comment
	dmScreen     danmaku.Screen
	dmStatus     string
	dmCandidates []danmaku.Episode
	dmQuery      string
	dmEp         string
	dmSearching  bool
	dmOffset     float64 // seconds, session-only
	// anchorPos was vp.Position at anchorAt. Between the player's
	// few-times-a-second reports, danmaku keeps moving from this.
	anchorPos     time.Duration
	anchorAt      time.Time
	dmWidths      map[string]float32
	dmWidthSize   float32
	dmMeasureSize float32
	dmStamps      map[dmStampKey]*dmStamp
	dmStampScale  float32
	dmStampSize   float32
	dmStampGen    uint32
}

// openPlayerFromDetail starts playback of the detail page's
// selected line/episode, resuming when it is the saved point.
func (s *shell) openPlayerFromDetail(d *detailState) {
	ep, ok := d.currentEpisode()
	if !ok {
		return
	}
	startPos := 0.0
	if d.isResumeEpisode() {
		startPos = d.resume.Position
	}
	p := &playerState{
		title: d.detail.Name, pic: d.detail.Pic, detail: d.detail,
		sources: d.sources, srcIdx: d.srcIdx, lineIdx: d.lineIdx, epIdx: d.epIdx,
		fav: d.fav, fromTab: d.fromTab, startPos: startPos, rate: 1,
		controlsUntil: time.Now().Add(4 * time.Second),
	}
	s.player = p
	scrollToEpisode(&p.epScroll, p.epIdx)
	s.loadDanmakuPrefs(p)
	s.openCurrentEpisode(p)
	_ = ep
}

// openLivePlayer starts one live channel in the player page.
func (s *shell) openLivePlayer(ch liveChannelRow) {
	if len(ch.Streams) == 0 {
		s.live.notice = "这个频道没有可播的地址"
		return
	}
	p := &playerState{
		live: true, liveName: ch.Name, title: ch.Name,
		liveURL: ch.Streams[0].URL, liveHdrs: ch.Streams[0].Headers,
		fromTab: tabLive, rate: 1, controlsUntil: time.Now().Add(4 * time.Second),
	}
	s.player = p
	s.loadDanmakuPrefs(p)
	s.openCurrentEpisode(p)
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

// openCurrentEpisode resolves the current episode (or live stream)
// to a proxy URL and starts the engine. Called on open and on
// every episode/source switch.
func (s *shell) openCurrentEpisode(p *playerState) {
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.opening = true
	p.openErr = ""
	p.seeked = false
	p.vp = videoplayer.State{}
	p.dmStatus = danmakuStatusText("", 0, nil)
	go func() {
		var opened *playback.Opened
		var err error
		if p.live {
			opened, err = s.playback.Open(ctx, catalog.Playback{URL: p.liveURL, Headers: p.liveHdrs}, nil)
		} else {
			src, _ := p.currentSource()
			line, _ := p.currentLine()
			ep, _ := p.currentEpisode()
			req := playback.EpisodeRequest{
				ConfigID: src.configID, Platform: library.CurrentPlatform(),
				Entry: src.entry, Line: line.Name, Episode: ep,
			}
			if src.entry.Config != nil {
				req.Parsers = src.entry.Config.Parsers
			}
			opened, err = s.playback.OpenEpisode(ctx, req)
		}
		s.update(func() {
			if s.player != p {
				if opened != nil {
					opened.Close()
				}
				return
			}
			p.opening = false
			if err != nil {
				if ctx.Err() == nil {
					p.openErr = playerErrorText(err)
				}
				return
			}
			p.opened = opened
			s.startEngine(p, opened)
			if !p.live {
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
	player, err := videoplayer.New(s.win, opened.URL, videoplayer.Options{AutoPlay: true})
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			p.openErr = "这个设备上播放器还用不了，在手机上打开试试"
		} else {
			p.openErr = playerErrorText(err)
		}
		return
	}
	p.player = player
	win := s.win
	player.OnState(func(st videoplayer.State) {
		// OnState runs on the UI thread. Invalidate coalesces status changes
		// with the frame already requested by controls or danmaku.
		if s.player != p || p.player != player || p.vp == st {
			return
		}
		p.vp = st
		p.anchorPos = st.Position
		p.anchorAt = time.Now()
		p.seekPos = st.Position.Seconds()
		if p.recorder != nil {
			p.recorder.Progress(st.Position.Seconds(), st.Duration.Seconds(), st.Ended)
		}
		if !p.seeked && st.Ready && p.startPos > 3 && st.Duration > 0 &&
			p.startPos < st.Duration.Seconds()-5 {
			p.seeked = true
			player.Seek(time.Duration(p.startPos * float64(time.Second)))
		}
		if st.Ended && !p.live {
			s.advanceEpisode(p)
		}
		win.Invalidate()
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

// switchPlayerEpisode switches episode (or reopens the same one
// after a source switch) keeping the position only when the caller
// preserved it in p.startPos.
func (s *shell) switchPlayerEpisode(idx int) {
	p := s.player
	if p == nil || p.live {
		return
	}
	p.epIdx = idx
	p.startPos = 0
	s.teardownEngine(p)
	s.openCurrentEpisode(p)
}

// switchPlayerSource switches the detail source mid-playback,
// keeping the same-named/numbered episode and its position (the
// desktop rule); the detail reloads from the new source.
func (s *shell) switchPlayerSource(idx int) {
	p := s.player
	if p == nil || p.live || idx == p.srcIdx || idx < 0 || idx >= len(p.sources) {
		return
	}
	keepEp := ""
	if ep, ok := p.currentEpisode(); ok {
		keepEp = ep.Name
	}
	keepPos := p.vp.Position.Seconds()
	src := p.sources[idx]
	p.srcIdx = idx
	p.opening = true
	p.openErr = ""
	s.teardownEngine(p)
	go func() {
		detail, err := s.svc.Detail(context.Background(), src.configID, src.entry, src.videoID)
		s.update(func() {
			if s.player != p {
				return
			}
			p.opening = false
			if err != nil {
				p.openErr = detailErrorText(err)
				return
			}
			p.detail = detail
			p.lineIdx, p.epIdx = 0, 0
			if keepEp != "" {
				for li, line := range detail.Sources {
					if ei := episodeIndexByName(line.Episodes, keepEp); ei >= 0 {
						p.lineIdx, p.epIdx = li, ei
						p.startPos = keepPos
						break
					}
				}
			}
			scrollToEpisode(&p.epScroll, p.epIdx)
			s.openCurrentEpisode(p)
		})
	}()
}

// teardownEngine stops the engine, flushes history and unmounts
// the proxy session (player first, per playback.Opened's contract).
func (s *shell) teardownEngine(p *playerState) {
	if p.recorder != nil {
		p.recorder.Finish(p.vp.Position.Seconds(), p.vp.Duration.Seconds(), p.vp.Ended)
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

func (s *shell) closePlayer() {
	p := s.player
	if p == nil {
		return
	}
	if p.cancel != nil {
		p.cancel()
	}
	s.teardownEngine(p)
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
	go func() {
		ctx := context.Background()
		if opened.Danmaku != "" {
			if comments, err := s.svc.DanmakuLoadSource(ctx, opened.Danmaku); err == nil && len(comments) > 0 {
				s.update(func() {
					if s.player == p {
						s.setDanmakuComments(p, comments)
						p.dmStatus = danmakuStatusText(app.DanmakuMatched, len(comments), nil)
					}
				})
				return
			}
		}
		result, err := s.svc.DanmakuMatch(ctx, title, epName)
		s.update(func() {
			if s.player != p {
				return
			}
			p.dmCandidates = result.Candidates
			if err == nil && result.Status == app.DanmakuMatched {
				s.setDanmakuComments(p, result.Comments)
			}
			p.dmStatus = danmakuStatusText(result.Status, len(result.Comments), err)
		})
	}()
}

func (s *shell) setDanmakuComments(p *playerState, comments []danmaku.Comment) {
	p.dmRaw = comments
	p.dmScreen.Reset(filterDanmaku(comments, p.dmPrefs))
	p.dmStamps = nil
}

// refilterDanmaku reapplies display filters after a prefs change.
func (s *shell) refilterDanmaku(p *playerState) {
	rows, gap := danmakuDensityParams(p.dmPrefs.Density)
	p.dmScreen.SetDensity(rows, gap)
	p.dmScreen.Reset(filterDanmaku(p.dmRaw, p.dmPrefs))
}

func (s *shell) saveDanmakuSetting(key string, value any) {
	go func() { _ = s.svc.SetSetting(key, value) }()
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
	// Status bar, title and picture share one black block. The
	// title stays transparent on that black, above the picture,
	// so the system status never covers the frame.
	top, _, _, _ := c.SafeArea()
	ui.Column(c).FillWidth().Shrink(0).Background(colVideoBG).Children(func() {
		if top > 0 {
			ui.Box(c).FillWidth().Height(top).Shrink(0)
		}
		s.portraitPlayerHeader(c, p)
		if s.player != p {
			return
		}
		s.playerStage(c, p, false)
	})
	if s.player != p {
		return
	}
	pageScroll(c).Children(func() {
		ui.Column(c).FillWidth().Padding(0, 0, 28, 0).Children(func() {
			s.playerBelow(c, p)
		})
	})
	if p.panel == panelDanmaku {
		s.danmakuSheet(c, p)
	}
}

// playerStage is the video area with danmaku overlay and controls.
// Portrait: 16:9 on top. Fullscreen: fills the (landscape) window.
func (s *shell) playerStage(c *ui.Context, p *playerState, fullscreen bool) {
	stage := ui.Box(c).FillWidth().Background(colVideoBG).Clip()
	if fullscreen {
		stage.Fill()
	} else {
		// Full width, directly under the status-bar black.
		stage.AspectRatio(16.0 / 9.0).Shrink(0)
	}
	stage.Children(func() {
		if p.opening || p.openErr != "" || p.vp.Error != "" {
			s.playerStageNotice(c, p, fullscreen)
			return
		}
		if p.player != nil {
			playerVideo(c, p, fullscreen)
		}
		if p.dmPrefs.Enabled && !p.live {
			s.danmakuOverlay(c, p)
		}
		// Tap layer: toggles the control chrome.
		tap := ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0)
		if tap.Clicked() && !p.locked {
			if time.Now().Before(p.controlsUntil) && p.vp.Playing {
				p.controlsUntil = time.Time{}
			} else {
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}
		}
		if p.locked {
			_, _, _, left := c.SafeArea()
			ui.Column(c).Absolute().Top(0).Bottom(0).Left(12 + left).Justify(ui.Center).PassThrough().Children(func() {
				if playerAction(c, "解锁", false).Background(colGlassPanel).Radius(999).Clicked() {
					p.locked = false
					p.controlsUntil = time.Now().Add(4 * time.Second)
				}
			})
			return
		}
		if !s.controlsVisible(p) {
			return
		}
		if fullscreen {
			s.fullscreenTopBar(c, p)
		}
		s.playerBottomBar(c, p, fullscreen)
		if p.vp.Ready && !p.vp.Playing {
			stageCenter(c).Children(func() {
				play := ui.Row(c).Size(56, 56).AlignItems(ui.Center).Justify(ui.Center).
					Background(colBarShade).Radius(28).Role(ui.RoleButton).Label("继续播放")
				play.Children(func() { ui.Text(c, "▶").FontSize(24).TextColor(colText) })
				if play.Clicked() {
					s.togglePlay(p)
				}
			})
		}
		if fullscreen && p.panel != panelNone {
			s.fullscreenPanel(c, p)
		}
	})
}

func playerVideo(c *ui.Context, p *playerState, fullscreen bool) {
	video := ui.WebView(c, p.player).PassThrough()
	if p.vp.Width <= 0 || p.vp.Height <= 0 {
		video.Fill()
		return
	}
	// Native video is composited through its view. Keep the letterbox in the
	// painted stage so it uses the player's black background.
	// The stage is already the edge-to-edge picture. Fit the
	// native view inside it; do not inset it by the safe area again.
	width, height := c.Size()
	if !fullscreen {
		height = width * 9 / 16
	}
	ratio := float32(p.vp.Width) / float32(p.vp.Height)
	w, h := min(width, height*ratio), min(height, width/ratio)
	video.Size(w, h).Absolute().Left((width - w) / 2).Top((height - h) / 2)
}

func stageCenter(c *ui.Context) ui.Element {
	return ui.Column(c).Absolute().Left(16).Right(16).Top(0).Bottom(0).
		AlignItems(ui.Center).Justify(ui.Center).Gap(8).PassThrough()
}

func (s *shell) playerStageNotice(c *ui.Context, p *playerState, fullscreen bool) {
	stageCenter(c).Children(func() {
		message := p.openErr
		if p.opening {
			message = "正在打开…"
		} else if message == "" {
			message = "播放失败，检查网络后重试"
		}
		ui.Text(c, message).FontSize(15).TextColor(colText).TextAlign(ui.Center).MaxLines(2)
		if !p.opening && ui.Button(c, "重试").Clicked() {
			s.teardownEngine(p)
			s.openCurrentEpisode(p)
		}
	})
	if fullscreen {
		s.fullscreenTopBar(c, p)
	}
}

func (s *shell) controlsVisible(p *playerState) bool {
	return p.panel != panelNone || !p.vp.Playing || time.Now().Before(p.controlsUntil)
}

func (s *shell) togglePlay(p *playerState) {
	if p.player == nil {
		return
	}
	p.controlsUntil = time.Now().Add(4 * time.Second)
	if p.vp.Playing {
		p.player.Pause()
	} else {
		p.player.Play()
	}
}

func (p *playerState) displayTitle() string {
	if p.live {
		return p.liveName
	}
	if ep, ok := p.currentEpisode(); ok && ep.Name != "" {
		return p.title + " · " + ep.Name
	}
	return p.title
}

func (s *shell) portraitPlayerHeader(c *ui.Context, p *playerState) {
	_, right, _, left := c.SafeArea()
	ui.Row(c).FillWidth().Padding(6, 12+right, 8, 12+left).Gap(10).AlignItems(ui.Center).Children(func() {
		if backControl(c, "返回").Clicked() {
			s.closePlayer()
		}
		ui.Text(c, p.title).FontSize(17).Bold().TextColor(colText).
			Grow(1).Basis(0).MinWidth(0).SingleLine().MaxLines(1)
	})
}

func (s *shell) fullscreenTopBar(c *ui.Context, p *playerState) {
	top, right, _, left := c.SafeArea()
	ui.Row(c).Absolute().Left(left).Right(right).Top(top).Padding(8, 14, 12, 14).
		Gap(10).AlignItems(ui.Center).LinearGradient(topBarGradient).Children(func() {
		if backControl(c, "退出全屏").Clicked() {
			s.exitFullscreen(p)
		}
		ui.Text(c, p.displayTitle()).FontSize(15).Bold().TextColor(colText).
			TextShadow(0, 1, 3, colTextSh).Grow(1).Basis(0).MinWidth(0).SingleLine().MaxLines(1)
		if !p.opening && p.openErr == "" && p.vp.Error == "" {
			if playerAction(c, "锁屏", false).Background(colGlassPanel).Radius(999).Clicked() {
				p.locked = true
				p.panel = panelNone
			}
		}
	})
}

func (s *shell) playerBottomBar(c *ui.Context, p *playerState, fullscreen bool) {
	_, right, bottom, left := c.SafeArea()
	bar := ui.Column(c).Absolute().Left(0).Right(0).Bottom(0).
		LinearGradient(botBarGradient).Padding(4, 10, 6, 10).Gap(2)
	if fullscreen {
		bar.Left(left+14).Right(right+14).Bottom(bottom+8).Background(colGlassPanel).Border(1, colGlassBrd12).
			Radius(18).Padding(6, 12, 4, 12)
	}
	bar.Children(func() {
		s.seekRow(c, p)
		ui.Row(c).FillWidth().Gap(3).AlignItems(ui.Center).Children(func() {
			s.transportControls(c, p)
			ui.Box(c).Grow(1).Basis(0).MinWidth(0)
			if fullscreen {
				width, _ := c.Size()
				_, right, _, left := c.SafeArea()
				if !p.live {
					if width-left-right >= 540 {
						if playerAction(c, rateLabel(p.rate), false).Clicked() {
							p.panel = panelSpeed
						}
						if playerAction(c, "弹幕", p.dmPrefs.Enabled).Clicked() {
							s.toggleDanmaku(p)
						}
					}
					if playerAction(c, "选集", false).Clicked() {
						p.panel = panelEpisodes
					}
					if playerAction(c, "更多", false).Clicked() {
						p.panel = panelMore
					}
				}
				return
			}
			if !p.live && playerAction(c, "弹幕", p.dmPrefs.Enabled).Clicked() {
				s.toggleDanmaku(p)
			}
			if playerIconControl(c, "⛶", "全屏").Clicked() {
				s.enterFullscreen(p)
			}
		})
	})
}

func (s *shell) transportControls(c *ui.Context, p *playerState) {
	line, _ := p.currentLine()
	hasEpisodes := !p.live && len(line.Episodes) > 1
	if hasEpisodes && playerIconControl(c, "⏮", "上一集").Disabled(p.epIdx <= 0).Clicked() {
		s.switchPlayerEpisode(p.epIdx - 1)
	}
	text, label := "▶", "播放"
	if p.vp.Playing {
		text, label = "⏸", "暂停"
	}
	if playerIconControl(c, text, label).Clicked() {
		s.togglePlay(p)
	}
	if hasEpisodes && playerIconControl(c, "⏭", "下一集").Disabled(p.epIdx+1 >= len(line.Episodes)).Clicked() {
		s.switchPlayerEpisode(p.epIdx + 1)
	}
}

func (s *shell) seekRow(c *ui.Context, p *playerState) {
	if p.live {
		return
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, formatClock(p.vp.Position)).FontSize(12).TextColor(colText).Shrink(0)
		seek := ui.Slider(c, &p.seekPos, 0, max(p.vp.Duration.Seconds(), 1)).
			Grow(1).Basis(0).MinWidth(0).Label("播放进度")
		if seek.Changed() && p.player != nil {
			p.player.Seek(time.Duration(p.seekPos * float64(time.Second)))
			p.controlsUntil = time.Now().Add(4 * time.Second)
		}
		ui.Text(c, formatClock(p.vp.Duration)).FontSize(12).TextColor(colMuted).Shrink(0)
	})
}

func playerIconControl(c *ui.Context, text, label string) ui.Element {
	return ui.Text(c, text).FontSize(18).TextColor(colText).TextAlign(ui.Center).
		Size(40, 40).Padding(7, 0).Shrink(0).Role(ui.RoleButton).Label(label)
}

func playerAction(c *ui.Context, label string, on bool) ui.Element {
	fg := colText
	if on {
		fg = colAccentLt
	}
	return ui.Text(c, label).FontSize(13).TextColor(fg).
		Padding(11, 10).Shrink(0).SingleLine().Role(ui.RoleButton)
}

func (s *shell) enterFullscreen(p *playerState) {
	p.fullscreen = true
	p.controlsUntil = time.Now().Add(4 * time.Second)
	mygo.SystemBars.SetHidden(true)
	mygo.SetOrientations(mygo.OrientationLandscape)
}

func (s *shell) exitFullscreen(p *playerState) {
	p.fullscreen = false
	p.panel = panelNone
	mygo.SystemBars.SetHidden(false)
	mygo.SetOrientations(mygo.OrientationAny)
}

func (s *shell) toggleDanmaku(p *playerState) {
	p.dmPrefs.Enabled = !p.dmPrefs.Enabled
	s.saveDanmakuSetting(app.SettingDanmakuEnabled, p.dmPrefs.Enabled)
	if p.dmPrefs.Enabled && len(p.dmRaw) == 0 && p.opened != nil {
		s.loadDanmaku(p, p.opened)
	}
}

// playerBelow keeps the episode selector and playback options below the video.
func (s *shell) playerBelow(c *ui.Context, p *playerState) {
	if p.live {
		ui.Text(c, "直播").FontSize(13).TextColor(colMuted).Padding(14, 16, 0, 16)
		return
	}
	ui.Row(c).FillWidth().Padding(14, 16, 0, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			if ep, ok := p.currentEpisode(); ok {
				ui.Text(c, ep.Name).FontSize(18).Bold().TextColor(colText).SingleLine().MaxLines(1)
			}
			if line, ok := p.currentLine(); ok && line.Name != "" {
				ui.Text(c, line.Name).FontSize(12).TextColor(colMuted).SingleLine().MaxLines(1)
			}
		})
		favLabel := "＋ 追剧"
		if p.fav {
			favLabel = "已追剧"
		}
		if playerAction(c, favLabel, p.fav).Background(colGlassPanel).Border(1, colGlassBorder).Radius(12).Clicked() {
			s.togglePlayerFavorite(p)
		}
	})
	d := p.asDetail()
	s.episodesSection(c, d, p)
	s.syncFromDetail(p, d)
	s.sourcesSection(c, d)
	s.syncFromDetail(p, d)

	status := ui.Row(c).Margin(14, 16, 0, 16).Padding(12, 14).Gap(10).AlignItems(ui.Center).
		Background(colGlassPanel).Border(1, colGlassBorder).Radius(12).Role(ui.RoleButton)
	status.Children(func() {
		ui.Text(c, "弹幕设置").FontSize(14).TextColor(colText).Shrink(0)
		ui.Text(c, p.dmStatus).FontSize(13).TextColor(colMuted).Grow(1).Basis(0).SingleLine().MaxLines(1)
		ui.Text(c, "›").FontSize(15).TextColor(colFaint)
	})
	if status.Clicked() {
		p.panel = panelDanmaku
	}
}

// asDetail exposes the player's selection through the detail
// page's section renderers; syncFromDetail reads back taps.
func (p *playerState) asDetail() *detailState {
	return &detailState{
		sources: p.sources, srcIdx: p.srcIdx, detail: p.detail,
		lineIdx: p.lineIdx, epIdx: p.epIdx, epsOpen: p.epsOpen,
	}
}

func (s *shell) syncFromDetail(p *playerState, d *detailState) {
	p.epsOpen = d.epsOpen
	if d.srcIdx != p.srcIdx {
		s.switchPlayerSource(d.srcIdx)
		return
	}
	if d.lineIdx != p.lineIdx {
		keep := ""
		if ep, ok := p.currentEpisode(); ok {
			keep = ep.Name
		}
		p.lineIdx = d.lineIdx
		p.epIdx = 0
		if line, ok := p.currentLine(); ok {
			if ei := episodeIndexByName(line.Episodes, keep); ei >= 0 {
				p.epIdx = ei
			}
		}
		scrollToEpisode(&p.epScroll, p.epIdx)
		s.teardownEngine(p)
		s.openCurrentEpisode(p)
		return
	}
	p.epIdx = d.epIdx
}

func (s *shell) togglePlayerFavorite(p *playerState) {
	src, ok := p.currentSource()
	if !ok || p.title == "" {
		return
	}
	p.fav = !p.fav
	go func() {
		var err error
		if p.fav {
			err = s.svc.AddFavorite(store.Favorite{
				Name: p.title, Pic: p.pic, ConfigID: src.configID,
				SiteKey: src.entry.Site.Key, EntryKey: src.entry.Key(), VideoID: src.videoID,
			})
		} else {
			err = s.svc.RemoveFavorite(p.title)
		}
		if err != nil {
			s.update(func() { p.fav = !p.fav })
			return
		}
		s.update(func() { s.loadFavorites() })
	}()
}

// --- panels ---

// fullscreenPanel is the landscape right drawer （弹幕/换源选集/
// 倍速/更多）; tapping the mask closes it.
func (s *shell) fullscreenPanel(c *ui.Context, p *playerState) {
	mask := ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.35))
	if mask.Clicked() {
		p.panel = panelNone
	}
	top, right, bottom, _ := c.SafeArea()
	panel := ui.Column(c).Absolute().Right(right+10).Top(top+8).Bottom(bottom+8).Width(340).MaxWidthPercent(84).
		Background(colFlat).Border(1, colGlassBorder).Radius(18).Clip().
		Padding(10, 12, 12, 12).Gap(8)
	panel.Children(func() {
		s.panelHeader(c, p)
		pageScroll(c).Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				s.panelBody(c, p)
			})
		})
	})
}

// danmakuSheet is the portrait bottom sheet for danmaku settings
// (prototype .sheet form via sheetShell).
func (s *shell) danmakuSheet(c *ui.Context, p *playerState) {
	sheetShell(c, "弹幕", func() { p.panel = panelNone }, func() {
		s.danmakuPanelBody(c, p)
	})
}

func (s *shell) panelHeader(c *ui.Context, p *playerState) {
	title := map[int]string{
		panelDanmaku: "弹幕", panelEpisodes: "换源选集", panelSpeed: "倍速", panelMore: "更多",
	}[p.panel]
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(16).Bold().TextColor(colText).Grow(1).Basis(0)
		if playerIconControl(c, "✕", "关闭面板").Clicked() {
			p.panel = panelNone
		}
	})
}

func (s *shell) panelBody(c *ui.Context, p *playerState) {
	switch p.panel {
	case panelDanmaku:
		s.danmakuPanelBody(c, p)
	case panelEpisodes:
		d := p.asDetail()
		s.sourcesSection(c, d)
		s.syncFromDetail(p, d)
		s.episodesSection(c, d, p)
		s.syncFromDetail(p, d)
	case panelSpeed:
		for i, rate := range rateOptions {
			rate := rate
			if optRow(c.Key(i), rateLabel(rate), "", rate == p.rate).Clicked() {
				p.setPlaybackRate(rate)
				if p.player != nil {
					p.player.SetRate(rate)
				}
				p.panel = panelNone
			}
		}
	case panelMore:
		if optRow(c, "倍速", rateLabel(p.rate), false).Clicked() {
			p.panel = panelSpeed
		}
		if optRow(c, "弹幕开关", "", p.dmPrefs.Enabled).Clicked() {
			s.toggleDanmaku(p)
		}
		if optRow(c, "弹幕设置", "", false).Clicked() {
			p.panel = panelDanmaku
		}
	}
}

// danmakuPanelBody: match status + manual search + display
// settings （密度/字号/不透明度/延迟偏移/防挡字幕/屏蔽词）.
func (s *shell) danmakuPanelBody(c *ui.Context, p *playerState) {
	ui.Text(c, "当前匹配").FontSize(13).TextColor(colMuted)
	ui.Text(c, p.dmStatus).FontSize(15).TextColor(colText)
	ui.Row(c).Gap(8).Children(func() {
		if ui.Button(c, "重新匹配").Clicked() && p.opened != nil {
			s.loadDanmaku(p, p.opened)
		}
	})
	ui.Text(c, "手动搜索弹幕（匹配错了/没匹配到时用）").FontSize(13).TextColor(colMuted).Padding(8, 0, 0, 0)
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c, &p.dmQuery).Placeholder("输入片名搜各平台弹幕").
			Background(colGlassSearch).Radius(9).Grow(1).Basis(0)
		ui.TextInput(c, &p.dmEp).Placeholder("第几集").
			Background(colGlassSearch).Radius(9).Width(76).Shrink(0)
		if ui.Button(c, "搜索").Clicked() {
			s.searchDanmaku(p)
		}
	})
	if p.dmSearching {
		ui.Text(c, "搜索中…").FontSize(13).TextColor(colMuted)
	}
	for i, cand := range p.dmCandidates {
		cand := cand
		label := cand.Anime
		if cand.Name != "" {
			label += " · " + cand.Name
		}
		row := ui.Text(c.Key(i), label).FontSize(13).TextColor(colText).
			Background(colFlat2).Radius(8).Padding(8, 10).SingleLine().MaxLines(1)
		if row.Clicked() {
			s.pickDanmakuCandidate(p, cand)
		}
	}
	ui.Text(c, "显示设置").FontSize(13).TextColor(colMuted).Padding(10, 0, 0, 0)
	s.switchRow(c, "弹幕开关", &p.dmPrefs.Enabled, func(on bool) {
		s.saveDanmakuSetting(app.SettingDanmakuEnabled, on)
		if on && len(p.dmRaw) == 0 && p.opened != nil {
			s.loadDanmaku(p, p.opened)
		}
	})
	densityIdx := danmakuDensityIndex(p.dmPrefs.Density)
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, "弹幕密度").FontSize(14).TextColor(colText)
		seg := ui.Segmented(c, &densityIdx, danmakuDensityLabels...)
		if seg.Changed() {
			p.dmPrefs.Density = danmakuDensityValues[densityIdx]
			s.saveDanmakuSetting(app.SettingDanmakuDensity, p.dmPrefs.Density)
			s.refilterDanmaku(p)
		}
	})
	s.danmakuSlider(c, "弹幕字号", &p.dmPrefs.Size, 14, 36, func() {
		s.saveDanmakuSetting(app.SettingDanmakuSize, p.dmPrefs.Size)
	})
	s.danmakuSlider(c, "不透明度", &p.dmPrefs.Opacity, 0.1, 1, func() {
		s.saveDanmakuSetting(app.SettingDanmakuOpacity, p.dmPrefs.Opacity)
	})
	s.danmakuSlider(c, "延迟偏移 "+formatDanmakuOffset(clampDanmakuOffset(time.Duration(p.dmOffset*float64(time.Second)))), &p.dmOffset, -10, 10, nil)
	s.switchRow(c, "防挡字幕", &p.dmPrefs.ProtectSubtitle, func(on bool) {
		s.saveDanmakuSetting(app.SettingDanmakuProtectSubtitle, on)
	})
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, "屏蔽词（逗号或空格分隔）").FontSize(14).TextColor(colText)
		in := ui.TextInput(c, &p.dmPrefs.Blocked).Placeholder("如 剧透,广告").
			Background(colGlassSearch).Radius(9).FillWidth()
		if in.Changed() {
			s.saveDanmakuSetting(app.SettingDanmakuBlocked, p.dmPrefs.Blocked)
			s.refilterDanmaku(p)
		}
	})
	ui.Text(c, "弹幕只看不发：从腾讯/爱奇艺/芒果/B站公开接口按片名+集数自动匹配。").
		FontSize(11).TextColor(colFaint).Padding(8, 0)
}

func (s *shell) danmakuSlider(c *ui.Context, label string, value *float64, min, max float64, save func()) {
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, label).FontSize(14).TextColor(colText)
		sl := ui.Slider(c, value, min, max)
		if sl.Changed() && save != nil {
			save()
		}
	})
}

func (s *shell) searchDanmaku(p *playerState) {
	keyword := strings.TrimSpace(p.dmQuery)
	if keyword == "" {
		keyword = p.title
	}
	if ep := strings.TrimSpace(p.dmEp); ep != "" {
		keyword = keyword + " " + ep
	}
	p.dmSearching = true
	go func() {
		candidates, err := s.svc.DanmakuSearch(context.Background(), keyword)
		s.update(func() {
			if s.player != p {
				return
			}
			p.dmSearching = false
			if err != nil {
				p.dmStatus = "搜索失败，检查网络后重试"
				return
			}
			p.dmCandidates = candidates
			if len(candidates) == 0 {
				p.dmStatus = danmakuStatusText(app.DanmakuEmpty, 0, nil)
			}
		})
	}()
}

func (s *shell) pickDanmakuCandidate(p *playerState, cand danmaku.Episode) {
	go func() {
		comments, err := s.svc.DanmakuComments(context.Background(), cand.ID)
		s.update(func() {
			if s.player != p {
				return
			}
			if err != nil {
				p.dmStatus = "弹幕没拉到，检查网络后重试"
				return
			}
			s.setDanmakuComments(p, comments)
			p.dmStatus = danmakuStatusText(app.DanmakuMatched, len(comments), nil)
		})
	}()
}

// --- danmaku overlay ---

// danmakuOverlay draws scrolling comments over the stage, mirroring
// the desktop overlay: Screen.Frame derives every position from
// media time, so pause/seek/rate need no separate clock.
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
			p.dmMeasureSize = size
			sprites := p.dmScreen.Frame(position, area.W, area.H, size, float32(prefs.Speed), p.measureDanmaku)
			p.paintDanmaku(paint, area, sprites, size, float32(prefs.Opacity))
			if p.vp.Playing {
				if len(sprites) > 0 {
					paint.AnimationFrameRate(60)
				} else if next, ok := p.dmScreen.Next(); ok && next > position {
					rate := max(p.rate, 0.1)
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

// danmakuAreaRect mirrors the desktop danmakuArea: top margin,
// control avoidance, and the subtitle-protection band at the
// bottom (max(48, 14% of picture height)).
func danmakuAreaRect(picture, bounds ui.Rect, fraction float32, avoidControls, protectSubtitle bool) ui.Rect {
	top, limit := picture.Y+12, picture.Y+picture.H-12
	if avoidControls {
		top = max(top, bounds.Y+72)
		limit = min(limit, bounds.Y+bounds.H-132)
	}
	if protectSubtitle {
		band := max(float32(48), picture.H*0.14)
		limit = min(limit, picture.Y+picture.H-band)
	}
	usable := max(float32(0), limit-top)
	return ui.Rect{X: picture.X, Y: top, W: picture.W, H: usable * fraction}
}
