// The settings page （设置）: brand block, three menu cards
// （影视源、直播源、网盘账号、播放与弹幕设置、检查更新、关于小幕）
// drilling into sheets and the pan subpage (prototype s-settings,
// sh-sources, sh-import, sh-import-live, sh-pan, sh-settings) —
// wired to app.Service with async loads. Pan login opens the
// provider's official page in the system browser for now;
// capturing the credential in an in-app WebView is a later task
// (the row states and logout are live). v1 cuts stay out: no
// backup/restore, no playback history page, no
// log export.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// appVersion is the running version (internal/app.Version is the
// single source in Go code; mygo.json's version field mirrors it).
const appVersion = app.Version

const (
	aboutMessage      = "小幕只是播放器，不提供任何内容"
	disclaimerText    = "小幕只是播放器。它不提供、不收录、不分发任何影视内容。\n配置和规则由使用者自己提供，使用后果也由使用者自己承担。"
	disclaimerPrivacy = "本软件完全开源、免费使用；\n小幕不收集数据。登录或播放时会连接你选择的服务器。"
)

// Settings sheets (prototype sh-*).
const (
	setSheetNone = iota
	setSheetSources
	setSheetLiveSources
	setSheetImport
	setSheetImportLive
	setSheetPanLogin
	setSheetPlayback
	setSheetUpdate
)

// Playback toggles persisted ahead of their engine wiring (the
// prototype sheet shows them; auto-next already happens in the
// player, background audio needs platform work).
const (
	settingAutoNext = "playback.autoNext"
	settingBGAudio  = "playback.backgroundAudio"
)

type settingsState struct {
	started bool
	loading bool
	err     string

	sheet      int
	panOpen    bool
	panSheetAt int // provider index for the login sheet

	configs           []configRow
	siteCounts        map[int64]int
	liveSources       []store.LiveSource
	importURL         string
	importing         bool
	importLiveURL     string
	importingLive     bool
	importLiveError   string
	liveNotice        string
	liveBusy          bool
	confirmLiveDelete int64
	sitesFor          int64 // expanded config id; 0 = none
	sites             []store.Site
	sitesLoading      bool
	confirmDelete     int64 // config id armed for delete; 0 = none

	pan []app.PanProviderState

	danmakuSize    float64
	danmakuDensity float64 // 0–100 slider (stored as ""/low/high)
	danmakuProtect bool
	quality        int
	autoNext       bool
	bgAudio        bool

	aboutUntil time.Time
	notice     string

	checkingUpdate bool
	update         *app.UpdateInfo // latest check result with an update; nil = none
	updating       bool
	updateProgress int // 0–100 while downloading; negative when the size is unknown
	updateCancel   func()
}

func (s *shell) loadSettings() {
	s.settings.loading = true
	s.settings.err = ""
	go func() {
		configs, err := s.svc.Configs()
		liveSources, _ := s.svc.LiveSources()
		panStates := s.svc.PanProviders()
		counts := map[int64]int{}
		for _, cfg := range configs {
			if sites, serr := s.svc.Sites(cfg.ID); serr == nil {
				counts[cfg.ID] = len(sites)
			}
		}
		var protect, autoNext, bgAudio bool
		autoNext = true
		size := danmakuDefaultSize
		density, quality := "", ""
		if s.svc != nil {
			_, _ = s.svc.GetSetting(app.SettingDanmakuProtectSubtitle, &protect)
			_, _ = s.svc.GetSetting(app.SettingDanmakuSize, &size)
			_, _ = s.svc.GetSetting(app.SettingDanmakuDensity, &density)
			_, _ = s.svc.GetSetting(app.SettingPlaybackQuality, &quality)
			_, _ = s.svc.GetSetting(settingAutoNext, &autoNext)
			_, _ = s.svc.GetSetting(settingBGAudio, &bgAudio)
		}
		s.update(func() {
			s.settings.loading = false
			if err != nil {
				s.settings.err = "配置列表没读出来，稍后再试"
			} else {
				s.settings.configs = configRowsOf(configs)
			}
			s.settings.siteCounts = counts
			s.settings.liveSources = liveSources
			s.settings.pan = panStates
			s.settings.danmakuProtect = protect
			s.settings.danmakuSize = size
			s.settings.danmakuDensity = densityPctFromValue(density)
			s.settings.quality = qualityIndex(quality)
			s.settings.autoNext = autoNext
			s.settings.bgAudio = bgAudio
		})
	}()
}

func (s *shell) reloadConfigs() {
	go func() {
		configs, err := s.svc.Configs()
		counts := map[int64]int{}
		for _, cfg := range configs {
			if sites, serr := s.svc.Sites(cfg.ID); serr == nil {
				counts[cfg.ID] = len(sites)
			}
		}
		s.update(func() {
			if err == nil {
				s.settings.configs = configRowsOf(configs)
				s.settings.siteCounts = counts
			}
		})
	}()
}

func (s *shell) reloadLiveSources() {
	go func() {
		sources, err := s.svc.LiveSources()
		s.update(func() {
			if err == nil {
				s.settings.liveSources = sources
			}
		})
	}()
}

func (s *shell) reloadPan() {
	go func() {
		states := s.svc.PanProviders()
		s.update(func() { s.settings.pan = states })
	}()
}

func (s *shell) saveSetting(key string, value any) {
	go func() { _ = s.svc.SetSetting(key, value) }()
}

// pasteInto fills a text field from the clipboard (prototype
// 从剪贴板粘贴）. Failure leaves the field as-is with a notice.
func (s *shell) pasteInto(dst *string) {
	data, err := mygo.Clipboard.ReadFormat(transfer.Text)
	if err != nil || len(data) == 0 {
		s.settings.notice = "剪贴板里没有文字，先复制地址再粘贴"
		return
	}
	*dst = strings.TrimSpace(string(data))
}

// --- view ---

func (s *shell) settingsView(c *ui.Context) {
	if !s.settings.started {
		s.settings.started = true
		s.loadSettings()
	}
	ui.Box(c).Fill().Children(func() {
		if s.settings.panOpen {
			s.panPage(c)
		} else {
			s.settingsMain(c)
		}
		switch s.settings.sheet {
		case setSheetSources:
			s.sourcesSheet(c)
		case setSheetLiveSources:
			s.liveSourcesSheet(c)
		case setSheetImport:
			s.importSheet(c)
		case setSheetImportLive:
			s.importLiveSheetSettings(c)
		case setSheetPanLogin:
			s.panLoginSheet(c)
		case setSheetPlayback:
			s.playbackSheet(c)
		case setSheetUpdate:
			s.updateSheet(c)
		}
		if s.media != nil {
			s.mediaSheet(c, s.media)
		}
	})
}

func (s *shell) settingsMain(c *ui.Context) {
	width, height := c.Size()
	top, right, bottom, left := c.SafeArea()
	viewportHeight := height - top - bottom
	ui.Column(c).Fill().Children(func() {
		if s.settings.notice != "" {
			const (
				noticeFontSize = 13
				marginX        = 16
				marginTop      = 8
				paddingX       = 12
				paddingY       = 8
			)
			textWidth := max(1, width-left-right-2*(marginX+paddingX))
			_, noticeHeight := c.MeasureText(textWidth, ui.Span{Text: s.settings.notice, Size: noticeFontSize})
			viewportHeight -= noticeHeight + marginTop + 2*paddingY
			ui.Text(c, s.settings.notice).FontSize(noticeFontSize).TextColor(colAccentLt).
				Background(colAccentSft).Radius(8).Padding(paddingY, paddingX).Margin(marginTop, marginX, 0, marginX)
		}
		pageScroll(c).Children(func() {
			// Fill the scroll viewport on tall screens while letting the footer scroll on short ones.
			ui.Column(c).FillWidth().MinHeight(max(0, viewportHeight)).Padding(0, 0, 78, 0).Children(func() {
				s.brandBlock(c)
				if s.settings.loading && len(s.settings.configs) == 0 {
					ui.Text(c, "加载中…").FontSize(14).TextColor(colMuted).Padding(16, 16)
				} else {
					s.settingsMenus(c)
					ui.Box(c).Grow(1).Basis(0)
					s.disclaimerBlock(c)
				}
			})
		})
	})
	if c.Now().Before(s.settings.aboutUntil) {
		c.After(s.settings.aboutUntil.Sub(c.Now()))
		bg, border := floatingChrome(c)
		ui.Column(c.Key("about-toast")).Absolute().Left(16).Right(16).Bottom(110).
			AlignItems(ui.Center).PassThrough().Children(func() {
			ui.Text(c, aboutMessage).FontSize(13).Bold().TextColor(colText).TextAlign(ui.Center).
				MaxWidthPercent(100).Padding(8, 16).Background(bg).Border(1, border).Radius(999).PassThrough()
		})
	}
}

func (s *shell) brandBlock(c *ui.Context) {
	ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(30, 16, 16, 16).Gap(10).Children(func() {
		if src := logoImage(); src != nil {
			ui.Image(c, src).Size(64, 64).Radius(14)
		}
		ui.Text(c, "小幕").FontSize(22).Bold().TextColor(colText)
	})
}

// menuCard is one prototype .menu group.
func menuCard(c *ui.Context, body func()) {
	ui.Column(c).Margin(10, 16, 0, 16).
		Background(colFlat).Border(1, colLineSoft).Radius(20).Clip().Children(body)
}

// menuRow is one prototype .mi line: icon, label, optional right
// status, ›. The caller handles the tap.
func menuRow(c *ui.Context, icon iconDraw, label, right string) ui.Element {
	row := ui.Row(c).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center)
	row.Children(func() {
		iconBox(c, 20, colText, icon)
		ui.Text(c, label).FontSize(15).TextColor(colText).Grow(1).Basis(0).SingleLine().MaxLines(1)
		if right != "" {
			ui.Text(c, right).FontSize(12).TextColor(colMuted).MaxWidthPercent(45).SingleLine().MaxLines(1).Shrink(0)
		}
		ui.Text(c, "›").FontSize(16).TextColor(colFaint).Shrink(0)
	})
	return row
}

func (s *shell) settingsMenus(c *ui.Context) {
	menuCard(c, func() {
		total := 0
		for _, n := range s.settings.siteCounts {
			total += n
		}
		right := fmt.Sprintf("%d 个配置 · %d 个源", len(s.settings.configs), total)
		if menuRow(c, iconLayers, "影视源", right).Clicked() {
			s.settings.notice = ""
			s.settings.sheet = setSheetSources
		}
		divider(c, colLineSoft)
		enabled := 0
		for _, source := range s.settings.liveSources {
			if source.Enabled {
				enabled++
			}
		}
		if menuRow(c, iconTV, "直播源", fmt.Sprintf("%d/%d 已启用", enabled, len(s.settings.liveSources))).Clicked() {
			s.settings.liveNotice = ""
			s.settings.confirmLiveDelete = 0
			s.settings.sheet = setSheetLiveSources
		}
		divider(c, colLineSoft)
		if menuRow(c, iconStackedPosters, "媒体库", "Emby / Jellyfin").Clicked() {
			s.openMediaSettings()
		}
	})
	menuCard(c, func() {
		if menuRow(c, iconCloud, "网盘账号", panSummaryText(s.settings.pan)).Clicked() {
			s.settings.panOpen = true
		}
	})
	menuCard(c, func() {
		if menuRow(c, iconSliders, "播放与弹幕设置", "").Clicked() {
			s.settings.sheet = setSheetPlayback
		}
		divider(c, colLineSoft)
		updateRight := ""
		if s.settings.checkingUpdate {
			updateRight = "检查中…"
		}
		if menuRow(c, iconRefresh, "检查更新", updateRight).Clicked() {
			s.startUpdateCheck()
		}
		divider(c, colLineSoft)
		if menuRow(c, iconInfo, "关于小幕", "").Clicked() {
			s.settings.aboutUntil = c.Now().Add(2500 * time.Millisecond)
			c.Announce(aboutMessage)
		}
	})
}

// panSummaryText is the menu row's right status: the first
// logged-in provider, a count, or 未登录 (prototype panSummary).
func panSummaryText(states []app.PanProviderState) string {
	logged := []string{}
	for _, st := range states {
		if st.LoggedIn {
			logged = append(logged, st.Label)
		}
	}
	switch len(logged) {
	case 0:
		return "未登录"
	case 1:
		return logged[0] + "已登录"
	default:
		return fmt.Sprintf("已登录 %d 个", len(logged))
	}
}

// --- Source settings sheets ---

func (s *shell) sourcesSheet(c *ui.Context) {
	sheetShell(c, "管理影视源", func() { s.settings.sheet = setSheetNone }, func() {
		if s.settings.notice != "" {
			ui.Text(c, s.settings.notice).FontSize(13).TextColor(colAccentLt)
		}
		if s.settings.err != "" {
			ui.Column(c).Gap(10).Children(func() {
				ui.Text(c, s.settings.err).FontSize(14).TextColor(colMuted)
				if ui.Button(c, "重试").Clicked() {
					s.loadSettings()
				}
			})
		}
		ui.Text(c, "点播配置").FontSize(13).TextColor(colMuted)
		if len(s.settings.configs) == 0 && s.settings.err == "" {
			ui.Text(c, "还没导入配置，导入后就能搜了").FontSize(14).TextColor(colMuted).Padding(8, 4)
		}
		for i, row := range s.settings.configs {
			s.configOptRow(c.Key(i), row)
		}
		if accentButton(c, "＋ 导入配置").Clicked() {
			s.settings.notice = ""
			s.settings.sheet = setSheetImport
		}
	})
}

func (s *shell) liveSourcesSheet(c *ui.Context) {
	sheetShell(c, "管理直播源", func() { s.settings.sheet = setSheetNone }, func() {
		if s.settings.liveNotice != "" {
			ui.Text(c, s.settings.liveNotice).FontSize(13).TextColor(colAccentLt)
		}
		if len(s.settings.liveSources) == 0 {
			ui.Text(c, "还没导入直播源").FontSize(14).TextColor(colMuted).Padding(8, 4)
		}
		for _, src := range s.settings.liveSources {
			s.liveSourceRow(c.Key(src.ID), src)
		}
		if accentButton(c, "＋ 导入直播源").Disabled(s.settings.liveBusy).Clicked() {
			s.settings.importLiveError = ""
			s.settings.sheet = setSheetImportLive
		}
	})
}

func (s *shell) liveSourceRow(c *ui.Context, src store.LiveSource) {
	name := src.Name
	if name == "" {
		name = "未命名直播源"
	}
	status, toggle := "已停用", "启用"
	if src.Enabled {
		status, toggle = "已启用", "停用"
	}
	ui.Column(c).FillWidth().Children(func() {
		optRow(c, name, status, src.Enabled)
		if u, err := url.Parse(src.URL); err == nil {
			ui.Text(c, u.Host+u.EscapedPath()).FontSize(11).TextColor(colMuted).SingleLine().MaxLines(1).Padding(2, 4)
		}
		ui.Row(c).FillWidth().Padding(2, 4, 6, 4).Gap(16).Children(func() {
			if s.settings.confirmLiveDelete == src.ID {
				if chip(c, "确认删除", true).Role(ui.RoleButton).Clicked() {
					s.deleteLiveSource(src.ID)
				}
				if chip(c, "取消", false).Role(ui.RoleButton).Clicked() {
					s.settings.confirmLiveDelete = 0
				}
				return
			}
			if ui.Text(c, toggle).FontSize(13).TextColor(colText).Padding(8, 4).
				Role(ui.RoleButton).Disabled(s.settings.liveBusy).Clicked() {
				s.settings.confirmLiveDelete = 0
				s.changeLiveSources(func() error { return s.svc.SetLiveSourceEnabled(src.ID, !src.Enabled) }, "已"+toggle+"直播源")
			}
			if chip(c, "删除", false).Role(ui.RoleButton).Disabled(s.settings.liveBusy).Clicked() {
				s.settings.confirmLiveDelete = src.ID
			}
		})
	})
}

func (s *shell) deleteLiveSource(id int64) {
	s.settings.confirmLiveDelete = 0
	s.changeLiveSources(func() error { return s.svc.DeleteLiveSource(id) }, "已删除直播源")
}

func (s *shell) changeLiveSources(change func() error, notice string) {
	s.settings.liveBusy = true
	s.settings.liveNotice = ""
	go func() {
		err := change()
		var sources []store.LiveSource
		if err == nil {
			sources, err = s.svc.LiveSources()
		}
		s.update(func() {
			s.settings.liveBusy = false
			if err != nil {
				s.settings.liveNotice = "更新直播源失败，稍后再试"
				return
			}
			s.settings.liveNotice = notice
			s.settings.liveSources = sources
			s.live.started = false
		})
	}()
}

// configOptRow: tap switches the current config (prototype opt
// row); refresh/delete/sites stay as a compact secondary line —
// the prototype sheet does not draw them, real use needs them.
func (s *shell) configOptRow(c *ui.Context, row configRow) {
	ui.Column(c).FillWidth().Children(func() {
		right := fmt.Sprintf("%d 个源", s.settings.siteCounts[row.ID])
		if row.IsCurrent {
			right += " · 已启用"
		}
		if optRow(c, row.Name, right, row.IsCurrent).Clicked() && !row.IsCurrent {
			s.switchConfig(row.ID)
		}
		if row.LastError != "" {
			ui.Text(c, "上次刷新失败："+row.LastError).FontSize(12).TextColor(colAccentLt).MaxLines(2).Padding(2, 4)
		}
		ui.Row(c).FillWidth().Padding(2, 4, 6, 4).Gap(16).Children(func() {
			if ui.Text(c, "刷新").FontSize(12).TextColor(colMuted).Padding(4, 2).Clicked() {
				s.refreshConfig(row.ID)
			}
			deleteLabel := "删除"
			if s.settings.confirmDelete == row.ID {
				deleteLabel = "再点一次删除"
			}
			if ui.Text(c, deleteLabel).FontSize(12).TextColor(colMuted).Padding(4, 2).Clicked() {
				s.deleteConfig(row.ID)
			}
			sitesLabel := "站点 ›"
			if s.settings.sitesFor == row.ID {
				sitesLabel = "站点 ⌄"
			}
			if ui.Text(c, sitesLabel).FontSize(12).TextColor(colMuted).Padding(4, 2).Clicked() {
				s.toggleSites(row.ID)
			}
		})
		if s.settings.sitesFor == row.ID {
			s.sitesList(c, row.ID)
		}
	})
}

func (s *shell) importSheet(c *ui.Context) {
	sheetShell(c, "导入配置", func() { s.settings.sheet = setSheetNone }, func() {
		fieldLabel(c, "配置地址（粘贴链接）")
		in := fieldInput(c, &s.settings.importURL, "https://…/config.json")
		in.Keyboard(ui.KeyboardURL).ReturnKey(ui.ReturnGo)
		if ghostButton(c, "📋 从剪贴板粘贴").Clicked() {
			s.pasteInto(&s.settings.importURL)
		}
		if ghostButton(c, "📷 扫码导入").Clicked() {
			s.openScan(false)
		}
		label := "导入"
		if s.settings.importing {
			label = "导入中…"
		}
		if accentButton(c, label).Clicked() || in.Submitted() {
			s.startImport()
		}
		if s.settings.notice != "" {
			ui.Text(c, s.settings.notice).FontSize(13).TextColor(colAccentLt)
		}
		ui.Text(c, "小幕不内置、不推荐任何配置。导入谁的配置就运行谁的代码（JS/jar 蜘蛛同理），只用你信得过的。").
			FontSize(12).TextColor(colMuted)
	})
}

func (s *shell) importLiveSheetSettings(c *ui.Context) {
	sheetShell(c, "导入直播源", func() { s.settings.sheet = setSheetLiveSources }, func() {
		fieldLabel(c, "直播源地址（M3U / TXT 频道表链接）")
		in := fieldInput(c, &s.settings.importLiveURL, "https://…/channels.m3u")
		in.Keyboard(ui.KeyboardURL).ReturnKey(ui.ReturnGo)
		if ghostButton(c, "📋 从剪贴板粘贴").Clicked() {
			s.pasteInto(&s.settings.importLiveURL)
		}
		if ghostButton(c, "📷 扫码导入").Clicked() {
			s.openScan(true)
		}
		label := "导入"
		if s.settings.importingLive {
			label = "导入中…"
		}
		if accentButton(c, label).Clicked() || in.Submitted() {
			s.startSettingsLiveImport()
		}
		if s.settings.importLiveError != "" {
			ui.Text(c, s.settings.importLiveError).FontSize(13).TextColor(colAccentLt)
		}
		ui.Text(c, "启用的直播源会一起显示在直播页。").
			FontSize(12).TextColor(colMuted)
	})
}

func (s *shell) startSettingsLiveImport() {
	raw := strings.TrimSpace(s.settings.importLiveURL)
	if raw == "" || s.settings.importingLive {
		return
	}
	s.settings.importingLive = true
	s.settings.importLiveError = ""
	s.update(func() {})
	go func() {
		err := s.svc.ImportLiveSources(context.Background(), raw)
		s.update(func() {
			s.settings.importingLive = false
			if err != nil {
				s.settings.importLiveError = importErrorText(err)
				return
			}
			s.settings.importLiveURL = ""
			if s.settings.sheet == setSheetImportLive {
				s.settings.sheet = setSheetLiveSources
			}
			s.settings.liveNotice = "直播源已保存"
			s.reloadLiveSources()
			s.live.started = false
		})
	}()
}

func (s *shell) startImport() {
	raw := strings.TrimSpace(s.settings.importURL)
	if raw == "" || s.settings.importing {
		return
	}
	s.settings.importing = true
	s.settings.notice = ""
	go func() {
		_, err := s.svc.ImportConfig(context.Background(), raw, true)
		s.update(func() {
			s.settings.importing = false
			if err != nil {
				s.settings.notice = importErrorText(err)
				return
			}
			s.settings.importURL = ""
			s.settings.sheet = setSheetSources
			s.settings.notice = "导入成功，已设为当前配置"
			s.reloadConfigs()
			s.loadContinueWatching()
		})
	}()
}

func (s *shell) switchConfig(id int64) {
	go func() {
		err := s.svc.SwitchConfig(id)
		s.update(func() {
			if err != nil {
				s.settings.notice = "切换没成功，稍后再试"
				return
			}
			s.settings.notice = "已切换当前配置"
			s.reloadConfigs()
			s.loadContinueWatching()
		})
	}()
}

func (s *shell) refreshConfig(id int64) {
	s.settings.notice = "正在刷新…"
	go func() {
		err := s.svc.RefreshConfig(context.Background(), id)
		s.update(func() {
			if err != nil {
				s.settings.notice = "刷新没成功：" + importErrorText(err)
			} else {
				s.settings.notice = "刷新成功"
			}
			s.reloadConfigs()
			s.loadContinueWatching()
			if s.settings.sitesFor == id {
				s.loadSites(id)
			}
		})
	}()
}

func (s *shell) deleteConfig(id int64) {
	if s.settings.confirmDelete != id {
		s.settings.confirmDelete = id
		return
	}
	s.settings.confirmDelete = 0
	go func() {
		err := s.svc.DeleteConfig(id)
		s.update(func() {
			if err != nil {
				s.settings.notice = "删除没成功，稍后再试"
				return
			}
			s.settings.notice = "已删除配置（重新导入同一地址可恢复）"
			if s.settings.sitesFor == id {
				s.settings.sitesFor = 0
				s.settings.sites = nil
			}
			s.reloadConfigs()
			s.loadContinueWatching()
		})
	}()
}

func (s *shell) toggleSites(configID int64) {
	if s.settings.sitesFor == configID {
		s.settings.sitesFor = 0
		s.settings.sites = nil
		return
	}
	s.settings.sitesFor = configID
	s.loadSites(configID)
}

func (s *shell) loadSites(configID int64) {
	s.settings.sitesLoading = true
	s.settings.sites = nil
	go func() {
		sites, err := s.svc.Sites(configID)
		s.update(func() {
			if s.settings.sitesFor != configID {
				return
			}
			s.settings.sitesLoading = false
			if err == nil {
				s.settings.sites = sites
			}
		})
	}()
}

func (s *shell) sitesList(c *ui.Context, configID int64) {
	if s.settings.sitesLoading {
		ui.Text(c, "加载中…").FontSize(13).TextColor(colMuted).Padding(6, 4)
		return
	}
	if len(s.settings.sites) == 0 {
		ui.Text(c, "这个配置里没有站点").FontSize(13).TextColor(colMuted).Padding(6, 4)
		return
	}
	for i := range s.settings.sites {
		site := &s.settings.sites[i]
		ui.Row(c.Key(i)).FillWidth().Padding(5, 4).Gap(8).AlignItems(ui.Center).Children(func() {
			name := site.Name
			if name == "" {
				name = site.SiteKey
			}
			nameColor := colText
			if site.Missing {
				nameColor = colFaint
			}
			ui.Text(c, name).FontSize(14).TextColor(nameColor).SingleLine().MaxLines(1).Grow(1).Basis(0)
			if site.Missing {
				ui.Text(c, "已消失").FontSize(12).TextColor(colFaint).Shrink(0)
			}
			if switchControl(c, site.Enabled) {
				site.Enabled = !site.Enabled
				id, enabled := site.ID, site.Enabled
				go func() { _ = s.svc.SetSiteEnabled(id, enabled) }()
			}
		})
	}
}

// --- 网盘账号子页 ---

func (s *shell) panPage(c *ui.Context) {
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).FillWidth().Padding(10, 16, 4, 6).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			if ui.Text(c, "‹").FontSize(22).TextColor(colText).Padding(6, 8).Shrink(0).Clicked() {
				s.settings.panOpen = false
			}
			ui.Text(c, "网盘账号").FontSize(17).Bold().TextColor(colText)
		})
		ui.Text(c, "登录后可播放对应网盘里的视频，授权只保存在本机。").FontSize(12).TextColor(colMuted).Padding(2, 16, 8, 16)
		if s.settings.notice != "" {
			ui.Text(c, s.settings.notice).FontSize(13).TextColor(colAccentLt).
				Background(colAccentSft).Radius(8).Padding(8, 12).Margin(0, 16, 8, 16)
		}
		pageScroll(c).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 16, 0).Children(func() {
				menuCard(c, func() {
					rows := panRowsOf(s.settings.pan)
					for i, row := range rows {
						if i > 0 {
							divider(c, colLineSoft)
						}
						state := s.settings.pan[i]
						ui.Row(c.Key(i)).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
							iconBox(c, 20, colText, iconCloud)
							ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
								ui.Text(c, row.Label).FontSize(15).TextColor(colText)
								ui.Text(c, row.StatusText).FontSize(12).TextColor(colMuted)
							})
							if chip(c, row.ActionText, false).Clicked() {
								if row.LoggedIn {
									s.panLogout(state)
								} else {
									s.settings.panSheetAt = i
									s.settings.sheet = setSheetPanLogin
								}
							}
						})
					}
				})
			})
		})
	})
}

func (s *shell) panLoginSheet(c *ui.Context) {
	if s.settings.panSheetAt < 0 || s.settings.panSheetAt >= len(s.settings.pan) {
		return
	}
	state := s.settings.pan[s.settings.panSheetAt]
	sheetShell(c, "登录"+state.Label, func() { s.settings.sheet = setSheetNone }, func() {
		ui.Text(c, "将打开"+state.Label+"官方登录页面。登录完成后会自动保存授权到本机。").
			FontSize(13).TextColor(colMuted).LineHeight(1.6)
		if accentButton(c, "打开官方登录页").Clicked() {
			s.settings.sheet = setSheetNone
			s.panLogin(state)
		}
		ui.Text(c, "授权只保存在本机。").FontSize(12).TextColor(colMuted)
	})
}

// panLogin opens the provider's official login page in the system
// browser. Capturing the credential back into Secrets needs the
// in-app WebView login flow (later task); the notice says so.
func (s *shell) panLogin(state app.PanProviderState) {
	if err := mygo.Shell.OpenExternal(state.LoginURL); err != nil {
		s.settings.notice = "没打开登录页，稍后再试"
		return
	}
	s.settings.notice = "已打开官方登录页；在 App 内登录并保存授权下一步接"
}

func (s *shell) panLogout(state app.PanProviderState) {
	go func() {
		err := s.svc.PanLogout(context.Background(), state.Provider)
		s.update(func() {
			if err != nil {
				s.settings.notice = "退出没成功，稍后再试"
				return
			}
			s.settings.notice = "已退出" + state.Label
			s.reloadPan()
		})
	}()
}

// --- 检查更新 ---

// startUpdateCheck asks the service for the latest release off the
// UI goroutine: an update opens the update sheet, anything else
// lands in the notice line in plain words.
func (s *shell) startUpdateCheck() {
	if s.settings.checkingUpdate {
		return
	}
	s.settings.checkingUpdate = true
	s.settings.notice = ""
	go func() {
		info, err := s.svc.CheckUpdate(context.Background())
		s.update(func() {
			s.settings.checkingUpdate = false
			if err != nil {
				s.settings.notice = "检查失败，稍后再试"
				return
			}
			if !info.HasUpdate {
				s.settings.notice = "已是最新版本（" + appVersion + "）"
				return
			}
			s.settings.update = &info
			s.settings.sheet = setSheetUpdate
		})
	}()
}

func (s *shell) updateSheet(c *ui.Context) {
	info := s.settings.update
	if info == nil {
		return
	}
	inApp := canInstallInApp() && app.DirectAPK(info.DownloadURL)
	sheetShell(c, "发现新版本", s.dismissUpdateSheet, func() {
		ui.Text(c, "小幕 v"+info.LatestVersion+" 已发布（当前 v"+appVersion+"）").
			FontSize(15).Bold().TextColor(colText)
		if notes := strings.TrimSpace(info.Notes); notes != "" {
			ui.Text(c, truncateRunes(notes, 600)).FontSize(13).TextColor(colMuted).LineHeight(1.6)
		}
		if accentButton(c, s.updateActionLabel(info)).Clicked() && !s.settings.updating {
			s.startUpdateDownload(info, inApp)
		}
		if s.settings.notice != "" {
			ui.Text(c, s.settings.notice).FontSize(13).TextColor(colAccentLt).LineHeight(1.5)
		}
		hint := "下载后按系统提示安装。"
		if inApp {
			hint = "下载完成后会打开系统安装，确认后覆盖当前版本。第一次需要允许小幕安装应用。"
		}
		ui.Text(c, hint).FontSize(12).TextColor(colMuted).LineHeight(1.5)
	})
}

func (s *shell) updateActionLabel(info *app.UpdateInfo) string {
	if s.settings.updating {
		switch {
		case s.settings.updateProgress < 0:
			return "正在下载…"
		case s.settings.updateProgress >= 100:
			return "正在打开安装…"
		default:
			return fmt.Sprintf("正在下载 %d%%", s.settings.updateProgress)
		}
	}
	if canInstallInApp() && info != nil && app.DirectAPK(info.DownloadURL) {
		return "下载并安装"
	}
	return "去下载"
}

func (s *shell) dismissUpdateSheet() {
	if s.settings.updateCancel != nil {
		s.settings.updateCancel()
		s.settings.updateCancel = nil
	}
	s.settings.updating = false
	s.settings.updateProgress = 0
	s.settings.sheet = setSheetNone
}

// startUpdateDownload installs a GitHub APK from inside the Android
// app. Anywhere else, and for a link that is not the APK itself, it
// opens the release in the browser as before.
func (s *shell) startUpdateDownload(info *app.UpdateInfo, inApp bool) {
	if info == nil || s.settings.updating {
		return
	}
	if !inApp {
		s.dismissUpdateSheet()
		if err := mygo.Shell.OpenExternal(info.DownloadURL); err != nil {
			s.settings.notice = "没打开下载链接，稍后再试"
		}
		return
	}
	cache, err := mygo.App.Path(mygo.PathCache)
	if err != nil || cache == "" {
		s.settings.notice = "下载失败，稍后再试"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.settings.updating = true
	s.settings.updateProgress = 0
	s.settings.updateCancel = cancel
	s.settings.notice = ""
	dest := filepath.Join(cache, "updates", "xiaomu-update.apk")
	go func() {
		defer cancel()
		err := app.DownloadUpdate(ctx, info.DownloadURL, dest, func(written, total int64) {
			if ctx.Err() != nil {
				return
			}
			pct := -1
			if total > 0 {
				pct = int(written * 100 / total)
				if pct > 99 {
					pct = 99
				}
			}
			s.update(func() {
				if s.settings.updating {
					s.settings.updateProgress = pct
				}
			})
		})
		if err != nil {
			s.finishUpdate(err, "下载失败，稍后再试")
			return
		}
		s.update(func() {
			if s.settings.updating {
				s.settings.updateProgress = 100
			}
		})
		err = installAPK(ctx, dest)
		_ = os.Remove(dest)
		s.finishUpdate(err, updateInstallNotice(err))
	}()
}

func (s *shell) finishUpdate(err error, notice string) {
	s.update(func() {
		s.settings.updating = false
		s.settings.updateProgress = 0
		s.settings.updateCancel = nil
		if errors.Is(err, context.Canceled) {
			return
		}
		s.settings.notice = notice
		if err == nil {
			s.settings.sheet = setSheetNone
		}
	})
}

func updateInstallNotice(err error) string {
	if err == nil {
		return "请按系统提示完成安装"
	}
	var ne *mygo.NativeError
	if errors.As(err, &ne) && ne.Code == "NeedPermission" {
		return "请允许小幕安装应用，然后回来再点一次"
	}
	return "没打开系统安装，稍后再试"
}

// truncateRunes caps s at n runes, ending with an ellipsis when cut.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// --- 播放与弹幕设置 sheet ---

func (s *shell) playbackSheet(c *ui.Context) {
	sheetShell(c, "播放与弹幕设置", func() { s.settings.sheet = setSheetNone }, func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			fieldLabel(c, "弹幕密度")
			sl := ui.Slider(c, &s.settings.danmakuDensity, 0, 100)
			if sl.Changed() {
				s.saveSetting(app.SettingDanmakuDensity, densityValueFromPct(s.settings.danmakuDensity))
			}
		})
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			fieldLabel(c, "弹幕字号")
			sl := ui.Slider(c, &s.settings.danmakuSize, 14, 36)
			if sl.Changed() {
				s.saveSetting(app.SettingDanmakuSize, s.settings.danmakuSize)
			}
		})
		switchOptRow(c, "弹幕防挡字幕", &s.settings.danmakuProtect, func(on bool) {
			s.saveSetting(app.SettingDanmakuProtectSubtitle, on)
		})
		switchOptRow(c, "自动下一集", &s.settings.autoNext, func(on bool) {
			s.saveSetting(settingAutoNext, on)
		})
		switchOptRow(c, "后台播放（只出声音）", &s.settings.bgAudio, func(on bool) {
			s.saveSetting(settingBGAudio, on)
		})
		// 网盘画质偏好 is an implementation addition (not in the
		// prototype sheet), kept at the end.
		ui.Column(c).FillWidth().Gap(6).Padding(10, 0, 0, 0).Children(func() {
			fieldLabel(c, "网盘画质偏好")
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				for i, label := range qualityLabels {
					if chip(c.Key(i), label, s.settings.quality == i).Clicked() && s.settings.quality != i {
						s.settings.quality = i
						s.saveSetting(app.SettingPlaybackQuality, qualityValues[i])
					}
				}
			})
		})
	})
}

// switchRow is the padded switch line used by the player's danmaku
// panel (kept for that panel; the settings sheet uses switchOptRow).
func (s *shell) switchRow(c *ui.Context, label string, on *bool, save func(bool)) {
	ui.Row(c).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(15).TextColor(colText).Grow(1).Basis(0)
		if switchControl(c, *on) {
			*on = !*on
			if save != nil {
				save(*on)
			}
		}
	})
}

func (s *shell) disclaimerBlock(c *ui.Context) {
	ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(32, 20, 0, 20).Gap(12).Children(func() {
		ui.Text(c, "免责声明").FontSize(20).Bold().TextColor(colText)
		ui.Text(c, disclaimerText).FillWidth().FontSize(12).FixedLineHeight(21).TextColor(colMuted).TextAlign(ui.Center)
		ui.Text(c, disclaimerPrivacy).FillWidth().FontSize(12).FixedLineHeight(21).TextColor(colMuted).TextAlign(ui.Center)
	})
}
