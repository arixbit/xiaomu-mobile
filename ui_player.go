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
	"strconv"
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
	title      string
	pic        string
	detail     catalog.Detail
	sources    []detailSource
	srcIdx     int
	lineIdx    int
	epIdx      int
	epsOpen    bool
	srcOpen    bool
	lineOpen   bool
	epRevealed int
	epScroll   ui.ScrollState
	fav        bool
	fromTab    int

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
	layouts      map[string]*ui.TextLayout
	layoutSize   float32
	layoutFrame  uint64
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
	player.OnState(func(st videoplayer.State) {
		s.update(func() {
			if s.player != p || p.player != player {
				return
			}
			p.vp = st
			p.seekPos = st.Position.Seconds()
			if p.recorder != nil {
				p.recorder.Progress(st.Position.Seconds(), st.Duration.Seconds(), st.Ended)
			}
			if !p.seeked && st.Ready && p.startPos > 3 && st.Duration > 0 &&
				p.startPos < st.Duration.Seconds()-5 {
				player.Seek(time.Duration(p.startPos * float64(time.Second)))
				p.seeked = true
			}
			if st.Ended && !p.live {
				s.advanceEpisode(p)
			}
		})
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
	if p.fullscreen && p.panel == panelEpisodes {
		p.panel = panelNone
	}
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
	ui.Column(c).Fill().Children(func() {
		s.playerStage(c, p, false)
		pageScroll(c).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 28, 0).Children(func() {
				s.playerBelow(c, p)
			})
		})
	})
	if p.panel == panelDanmaku {
		s.danmakuSheet(c, p)
	}
}

// playerStage is the video area with danmaku overlay and controls.
// Portrait: 16:9 on top. Fullscreen: fills the (landscape) window.
func (s *shell) playerStage(c *ui.Context, p *playerState, fullscreen bool) {
	stage := ui.Box(c).FillWidth().Background(ui.RGB(0, 0, 0)).Clip()
	if fullscreen {
		stage.Fill()
	} else {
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
		ui.Box(c).Absolute().Left(0).Right(0).Top(0).Height(64).LinearGradient(topBarGradient).PassThrough()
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
			unlock := ui.Text(c, "🔒").FontSize(20).TextColor(colText).
				Background(colGlassPanel).Radius(26).Padding(12, 14).
				Absolute().Left(18).Top(120)
			if unlock.Clicked() {
				p.locked = false
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}
			return
		}
		if !s.controlsVisible(p) {
			return
		}
		s.playerTopBar(c, p, fullscreen)
		s.playerBottomBar(c, p, fullscreen)
		if fullscreen {
			stageCenter(c).Children(func() {
				ui.Row(c).Gap(28).AlignItems(ui.Center).Children(func() {
					mark := "▶"
					if p.vp.Playing {
						mark = "⏸"
					}
					play := ui.Row(c).Size(64, 64).AlignItems(ui.Center).Justify(ui.Center).
						Background(colBarShade).Radius(32).Role(ui.RoleButton).Label("播放")
					play.Children(func() { ui.Text(c, mark).FontSize(26).TextColor(colText) })
					if play.Clicked() {
						s.togglePlay(p)
					}
					lock := ui.Row(c).Size(44, 44).AlignItems(ui.Center).Justify(ui.Center).
						Background(colGlassPanel).Border(1, colGlassBrd12).Radius(22).Role(ui.RoleButton).Label("锁屏")
					lock.Children(func() { ui.Text(c, "锁").FontSize(14).TextColor(colText) })
					if lock.Clicked() {
						p.locked = true
						p.panel = panelNone
					}
				})
			})
		} else if p.vp.Ready && !p.vp.Playing {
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
	width, height := c.Size()
	top, right, bottom, left := c.SafeArea()
	width, height = width-left-right, height-top-bottom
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
	s.playerTopBar(c, p, fullscreen)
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

// playerTopBar: portrait is a gradient scrim over the stage
// (prototype .stage .p-top); fullscreen is two floating glass
// capsules (prototype .fs-cap). 投屏 is a phase-2 placeholder in
// the prototype — rendered, tap is a no-op for now.
func (s *shell) playerTopBar(c *ui.Context, p *playerState, fullscreen bool) {
	if fullscreen {
		ui.Row(c).Absolute().Left(54).Right(54).Top(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Basis(0).MinWidth(0).Children(func() {
				if ui.Text(c, "‹").FontSize(24).TextColor(colText).Padding(0, 2).Shrink(0).Clicked() {
					s.exitFullscreen(p)
				}
				ui.Text(c, p.displayTitle()).FontSize(15).FontWeight(600).TextColor(colText).
					TextShadow(0, 1, 3, ui.RGBA(0, 0, 0, 0.6)).
					SingleLine().MaxLines(1).MinWidth(0)
			})
			s.qualityBadge(c, p)
		})
		return
	}
	ui.Row(c).Absolute().Left(0).Right(0).Top(0).Padding(8, 12).Gap(8).
		AlignItems(ui.Center).Children(func() {
		back := ui.Text(c, "‹").FontSize(20).TextColor(colText).Padding(2, 6).Shrink(0)
		if back.Clicked() {
			s.closePlayer()
		}
		ui.Text(c, p.displayTitle()).FontSize(15).FontWeight(600).TextColor(colText).
			TextShadow(0, 1, 3, ui.RGBA(0, 0, 0, 0.6)).
			SingleLine().MaxLines(1).Grow(1).Basis(0)
		s.qualityBadge(c, p)
	})
}

// playerBottomBar: portrait is a gradient scrim with icon-only
// buttons (prototype .stage .p-bot); fullscreen is the YiYi-final
// floating glass bar — seek row on its own row above, flat white
// buttons spread below, no solid fills.
func (s *shell) playerBottomBar(c *ui.Context, p *playerState, fullscreen bool) {
	if fullscreen {
		ui.Row(c).Absolute().Left(54).Right(54).Bottom(8).Gap(6).AlignItems(ui.Center).Children(func() {
			if !p.live {
				if s.fsBtn(c, "上一集", false).Clicked() && p.epIdx > 0 {
					s.switchPlayerEpisode(p.epIdx - 1)
				}
			}
			playLabel := "▶"
			if p.vp.Playing {
				playLabel = "⏸"
			}
			if s.fsPlayBtn(c, playLabel).Clicked() {
				s.togglePlay(p)
			}
			if !p.live {
				line, _ := p.currentLine()
				if s.fsBtn(c, "下一集", false).Clicked() && p.epIdx+1 < len(line.Episodes) {
					s.switchPlayerEpisode(p.epIdx + 1)
				}
				s.landscapeSeek(c, p)
				s.danmakuToggle(c, p, true)
				if s.fsBtn(c, rateButtonLabel(p.rate), false).Clicked() {
					p.rate = nextPlaybackRate(p.rate)
					if p.player != nil {
						p.player.SetRate(p.rate)
					}
				}
				if s.fsBtn(c, "选集", p.panel == panelEpisodes).Clicked() {
					if p.panel == panelEpisodes {
						p.panel = panelNone
					} else {
						p.panel = panelEpisodes
					}
				}
			}
			if s.fsBtn(c, "···", p.panel == panelMore).Clicked() {
				if p.panel == panelMore {
					p.panel = panelNone
				} else {
					s.openDanmakuMatch(p)
					p.panel = panelMore
				}
			}
			if s.fsBtn(c, "退出", false).Clicked() {
				s.exitFullscreen(p)
			}
		})
		return
	}
	ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).
		LinearGradient(botBarGradient).Padding(8, 8, 8, 8).Gap(4).AlignItems(ui.Center).Children(func() {
		playLabel := "▶"
		if p.vp.Playing {
			playLabel = "⏸"
		}
		if s.pBtn(c, playLabel, false).Clicked() {
			s.togglePlay(p)
		}
		if !p.live {
			seek := ui.Slider(c, &p.seekPos, 0, max(p.vp.Duration.Seconds(), 1)).Grow(1).Basis(0)
			if seek.Changed() && p.player != nil {
				p.player.Seek(time.Duration(p.seekPos * float64(time.Second)))
				p.controlsUntil = time.Now().Add(4 * time.Second)
			}
			s.danmakuToggle(c, p, false)
		} else {
			ui.Box(c).Grow(1).Basis(0)
		}
		if s.pBtn(c, "⛶", false).Clicked() {
			s.enterFullscreen(p)
		}
	})
}

// seekRow is the time + slider line shared by both bars (live has
// no seek). Fullscreen times are centered in a 36px slot.
func (s *shell) seekRow(c *ui.Context, p *playerState, fullscreen bool) {
	if p.live {
		return
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		cur := ui.Text(c, formatClock(p.vp.Position)).FontSize(12).TextColor(colText).Shrink(0)
		dur := ui.Text(c, formatClock(p.vp.Duration)).FontSize(12).TextColor(colText).Shrink(0)
		if fullscreen {
			cur.MinWidth(36).TextAlign(ui.Center)
			dur.MinWidth(36).TextAlign(ui.Center)
		}
		seek := ui.Slider(c, &p.seekPos, 0, max(p.vp.Duration.Seconds(), 1)).Grow(1).Basis(0)
		if seek.Changed() && p.player != nil {
			p.player.Seek(time.Duration(p.seekPos * float64(time.Second)))
			p.controlsUntil = time.Now().Add(4 * time.Second)
		}
	})
}

// pBtn is a portrait control button (prototype .pbtn.sm: 12px,
// padding 3/9, no fill; on = accent-light semibold).
func (s *shell) pBtn(c *ui.Context, text string, on bool) ui.Element {
	el := ui.Text(c, text).FontSize(12).TextColor(colText).Padding(3, 9).Shrink(0)
	if on {
		el.TextColor(colAccentLt).FontWeight(600)
	}
	return el
}

// fsBtn is a fullscreen control button (prototype .fs .pbtn: 13px,
// height 38, padding 0/9, no fill; on = accent-light semibold).
func (s *shell) fsBtn(c *ui.Context, text string, on bool) ui.Element {
	el := ui.Text(c, text).FontSize(13).TextColor(colText).Height(38).Padding(10, 9).Shrink(0)
	if on {
		el.TextColor(colAccentLt).FontWeight(600)
	}
	return el
}

// fsPlayBtn is the fullscreen play/pause button (44×44, 22px).
func (s *shell) fsPlayBtn(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(22).TextColor(colText).
		Size(44, 44).TextAlign(ui.Center).Padding(8, 0).Shrink(0)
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

func (p *playerState) danmakuMatched() bool {
	return len(p.dmRaw) > 0
}

func (s *shell) toggleDanmaku(p *playerState) {
	if !p.danmakuMatched() {
		return
	}
	p.dmPrefs.Enabled = !p.dmPrefs.Enabled
	s.saveDanmakuSetting(app.SettingDanmakuEnabled, p.dmPrefs.Enabled)
	if p.dmPrefs.Enabled && len(p.dmRaw) == 0 && p.opened != nil {
		s.loadDanmaku(p, p.opened)
	}
}

// playerBelow is the portrait area under the stage: title, the
// danmaku-match button, then the same episode and source sections
// as the detail page.
func (s *shell) playerBelow(c *ui.Context, p *playerState) {
	ui.Row(c).FillWidth().Padding(14, 16, 0, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, p.title).FontSize(17).Bold().TextColor(colText).SingleLine().MaxLines(1).Grow(1).Basis(0)
		if p.live {
			return
		}
		colr := colMuted
		if p.danmakuMatched() && p.dmPrefs.Enabled {
			colr = colAccent
		} else if p.danmakuMatched() {
			colr = colFaint
		}
		btn := ui.Text(c, "弹").FontSize(15).Bold().TextColor(colr).TextAlign(ui.Center).
			Size(36, 36).Radius(18).Background(colGlassPanel).Border(1, colGlassBrd12).Shrink(0).
			Role(ui.RoleButton).Label("弹幕匹配")
		if btn.Clicked() {
			s.openDanmakuMatch(p)
			p.panel = panelDanmaku
		}
	})
	if p.live {
		return
	}
	d := p.asDetail()
	s.episodesSection(c, d, true)
	s.syncFromDetail(p, d)
	s.sourcesSection(c, d)
	s.syncFromDetail(p, d)
}

func (s *shell) openDanmakuMatch(p *playerState) {
	if strings.TrimSpace(p.dmQuery) == "" {
		p.dmQuery = p.title
	}
	if strings.TrimSpace(p.dmEp) == "" {
		if ep, ok := p.currentEpisode(); ok {
			if n := episodeNumberOf(ep.Name); n > 0 {
				p.dmEp = strconv.Itoa(n)
			}
		}
	}
}

func (s *shell) qualityBadge(c *ui.Context, p *playerState) {
	label := qualityBadgeText(p.vp.Width, p.vp.Height)
	if label == "" {
		return
	}
	ui.Text(c, label).FontSize(11).TextColor(colText).Shrink(0).
		Background(colBadgeBG).Border(1, colGlassBrd12).Radius(6).Padding(3, 6)
}

func (s *shell) landscapeSeek(c *ui.Context, p *playerState) {
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, formatClockPair(p.vp.Position, p.vp.Duration)).FontSize(12).TextColor(colText).Shrink(0)
		seek := ui.Slider(c, &p.seekPos, 0, max(p.vp.Duration.Seconds(), 1)).Grow(1).Basis(0).MinWidth(0)
		if seek.Changed() && p.player != nil {
			p.player.Seek(time.Duration(p.seekPos * float64(time.Second)))
			p.controlsUntil = time.Now().Add(4 * time.Second)
		}
	})
}

func (s *shell) danmakuToggle(c *ui.Context, p *playerState, fullscreen bool) {
	el := ui.Text(c, "弹幕").Shrink(0).Role(ui.RoleButton)
	if fullscreen {
		el.FontSize(13).Height(38).Padding(10, 6)
	} else {
		el.FontSize(12).Padding(3, 6)
	}
	switch {
	case !p.danmakuMatched():
		el.TextColor(colFaint)
	case p.dmPrefs.Enabled:
		el.TextColor(colAccentLt).FontWeight(600)
	default:
		el.TextColor(colMuted)
	}
	if el.Clicked() {
		s.toggleDanmaku(p)
	}
}

// asDetail exposes the player's selection through the detail
// page's section renderers; syncFromDetail reads back taps.
func (p *playerState) asDetail() *detailState {
	return &detailState{
		sources: p.sources, srcIdx: p.srcIdx, detail: p.detail,
		lineIdx: p.lineIdx, epIdx: p.epIdx, epsOpen: p.epsOpen,
		srcOpen: p.srcOpen, lineOpen: p.lineOpen, epRevealed: p.epRevealed, epScroll: p.epScroll,
	}
}

func (s *shell) syncFromDetail(p *playerState, d *detailState) {
	p.epsOpen = d.epsOpen
	p.srcOpen = d.srcOpen
	p.lineOpen = d.lineOpen
	p.epRevealed = d.epRevealed
	p.epScroll = d.epScroll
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
		s.teardownEngine(p)
		s.openCurrentEpisode(p)
		return
	}
	p.epIdx = d.epIdx
}

// --- panels ---

// fullscreenPanel sits under the landscape title row and above
// the bottom bar. Episodes are a bare grid; 更多 keeps a glass
// fill so the danmaku form stays readable. Tapping outside closes.
func (s *shell) fullscreenPanel(c *ui.Context, p *playerState) {
	mask := ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0)
	if mask.Clicked() {
		p.panel = panelNone
	}
	panel := ui.Column(c).Absolute().Left(54).Right(54).Top(52).Bottom(52).Gap(8)
	if p.panel == panelMore {
		panel.Background(colGlassPanel).Border(1, colGlassBrd12).Radius(16).Padding(12, 14)
	}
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
	title := "更多"
	if p.panel == panelEpisodes {
		title = "选集"
	} else if p.panel == panelDanmaku {
		title = "弹幕"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(16).Bold().TextColor(colText).Grow(1).Basis(0)
		if ui.Text(c, "✕").FontSize(16).TextColor(colText).TextAlign(ui.Center).
			Size(36, 36).Radius(18).Background(colBackBtnBG).Border(1, colBackBtnBd).Shrink(0).Clicked() {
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
		s.episodeGrid(c, d, true, 32)
		s.syncFromDetail(p, d)
	case panelMore:
		if !p.live {
			s.danmakuPanelBody(c, p)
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
			position := p.vp.Position + clampDanmakuOffset(time.Duration(p.dmOffset*float64(time.Second)))
			p.layoutFrame++
			sprites := p.dmScreen.Frame(position, area.W, area.H, size, float32(prefs.Speed), func(text string) float32 {
				w, _ := p.layoutFor(text, size).Size()
				return w
			})
			outline := ui.RGBA(0, 0, 0, float32(prefs.Opacity)*0.85)
			paint.Clip(area, 0, func() {
				for _, sprite := range sprites {
					layout := p.layoutFor(sprite.Text, size)
					color := ui.RGBA(uint8(sprite.Color>>16), uint8(sprite.Color>>8), uint8(sprite.Color), float32(prefs.Opacity))
					x, y := area.X+sprite.X, area.Y+sprite.Y
					paint.TextLayout(layout, x-1, y, outline)
					paint.TextLayout(layout, x+1, y, outline)
					paint.TextLayout(layout, x, y-1, outline)
					paint.TextLayout(layout, x, y+1, outline)
					paint.TextLayout(layout, x, y, color)
				}
			})
			p.pruneLayouts(len(sprites))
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

func (p *playerState) layoutFor(text string, size float32) *ui.TextLayout {
	if p.layoutSize != size {
		p.layouts = nil
		p.layoutSize = size
	}
	if p.layouts == nil {
		p.layouts = make(map[string]*ui.TextLayout)
	}
	if layout, ok := p.layouts[text]; ok {
		return layout
	}
	layout := ui.ShapeText(text, ui.Font{Size: size}, 0)
	p.layouts[text] = layout
	return layout
}

// pruneLayouts bounds the layout cache (the desktop prunes by
// frame age; a coarse size cap is enough for the minimal overlay).
func (p *playerState) pruneLayouts(visible int) {
	if len(p.layouts) > 512 {
		p.layouts = make(map[string]*ui.TextLayout)
	}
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
