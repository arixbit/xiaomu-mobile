// The settings page （设置）: brand block, three menu cards
// （影视源、直播源、网盘账号、播放与弹幕设置、检查更新、关于小幕）
// drilling into sheets and the pan subpage (prototype s-settings,
// sh-sources, sh-import, sh-import-live, sh-pan, sh-settings) —
// wired to app.Service with async loads. Drive authorizations are
// entered by the user and kept in the app's credential store. No
// backup/restore, no playback history page, no
// log export.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/pan"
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

const settingAutoNext = "playback.autoNext"

type settingsState struct {
	started bool
	loading bool
	err     string

	sheet         int
	panOpen       bool
	panSheetAt    int // provider index for the login sheet
	panCredential string
	panError      string
	panWrite      <-chan func()
	panCancel     context.CancelFunc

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

	aboutUntil time.Time
	notice     string

	checkingUpdate bool
	update         *app.UpdateInfo // latest check result with an update; nil = none
	updateCtx      context.Context // identifies the active download, including queued UI callbacks
	updateProgress int             // 0–100 while downloading; negative when the size is unknown
	updateCancel   func()
}

func (s *shell) fetchConfigsWithCounts() ([]store.Config, map[int64]int, error) {
	configs, err := s.svc.Configs()
	counts := map[int64]int{}
	for _, cfg := range configs {
		if sites, serr := s.svc.Sites(cfg.ID); serr == nil {
			counts[cfg.ID] = len(sites)
		}
	}
	return configs, counts, err
}

func (s *shell) loadSettings() {
	s.settings.loading = true
	s.settings.err = ""
	go logging.Guard("loadSettings", func() {
		configs, counts, err := s.fetchConfigsWithCounts()
		liveSources, _ := s.svc.LiveSources()
		protect, autoNext := false, true
		size := danmakuDefaultSize
		density, quality := "", ""
		if s.svc != nil {
			_, _ = s.svc.GetSetting(app.SettingDanmakuProtectSubtitle, &protect)
			_, _ = s.svc.GetSetting(app.SettingDanmakuSize, &size)
			_, _ = s.svc.GetSetting(app.SettingDanmakuDensity, &density)
			_, _ = s.svc.GetSetting(app.SettingPlaybackQuality, &quality)
			_, _ = s.svc.GetSetting(settingAutoNext, &autoNext)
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
			s.settings.pan = s.svc.PanProviders()
			s.settings.danmakuProtect = protect
			s.settings.danmakuSize = size
			s.settings.danmakuDensity = densityPctFromValue(density)
			s.settings.quality = qualityIndex(quality)
			s.settings.autoNext = autoNext
		})
	})
}

func (s *shell) reloadConfigs() {
	go logging.Guard("reloadConfigs", func() {
		configs, counts, err := s.fetchConfigsWithCounts()
		s.update(func() {
			if err == nil {
				s.settings.configs = configRowsOf(configs)
				s.settings.siteCounts = counts
			}
		})
	})
}

func (s *shell) reloadLiveSources() {
	go logging.Guard("reloadLiveSources", func() {
		sources, err := s.svc.LiveSources()
		s.update(func() {
			if err == nil {
				s.settings.liveSources = sources
			}
		})
	})
}

func (s *shell) saveSetting(key string, value any) {
	go logging.Guard("saveSetting", func() { _ = s.svc.SetSetting(key, value) })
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
	s.finishPanWrite()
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
			s.panLoginSheet(c, mygo.Shell.OpenExternal)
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

// panSummaryText summarizes locally configured authorizations.
func panSummaryText(states []app.PanProviderState) string {
	logged := []string{}
	for _, st := range states {
		if st.LoggedIn {
			logged = append(logged, st.Label)
		}
	}
	switch len(logged) {
	case 0:
		return "未添加授权"
	case 1:
		return logged[0] + "已添加授权"
	default:
		return fmt.Sprintf("已添加 %d 个授权", len(logged))
	}
}

// --- Source settings sheets ---

func (s *shell) sourcesSheet(c *ui.Context) {
	sheetShell(c, "管理影视源", func() { s.settings.sheet = setSheetNone }, func() {
		if s.settings.notice != "" {
			ui.Text(c, s.settings.notice).FontSize(13).TextColor(colAccentLt)
		}
		if s.settings.err != "" {
			retryBlock(c, s.settings.err, 0, 0, s.loadSettings)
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
	go logging.Guard("changeLiveSources", func() {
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
	})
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
	s.urlImportSheet(c, urlImportSheetOpts{
		title: "导入配置", label: "配置地址（粘贴链接）", placeholder: "https://…/config.json",
		dst: &s.settings.importURL, busy: s.settings.importing, showScan: true,
		errText: s.settings.notice,
		hint:    "小幕不内置、不推荐任何配置。导入谁的配置就运行谁的代码（JS/jar 蜘蛛同理），只用你信得过的。",
		onClose: func() { s.settings.sheet = setSheetNone }, onSubmit: s.startImport,
	})
}

func (s *shell) importLiveSheetSettings(c *ui.Context) {
	s.urlImportSheet(c, urlImportSheetOpts{
		title: "导入直播源", label: "直播源地址（M3U / TXT 频道表链接）", placeholder: "https://…/channels.m3u",
		dst: &s.settings.importLiveURL, busy: s.settings.importingLive, showScan: true, scanLive: true,
		errText: s.settings.importLiveError,
		hint:    "启用的直播源会一起显示在直播页。",
		onClose: func() { s.settings.sheet = setSheetLiveSources }, onSubmit: s.startSettingsLiveImport,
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
	go logging.Guard("startSettingsLiveImport", func() {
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
	})
}

func (s *shell) startImport() {
	raw := strings.TrimSpace(s.settings.importURL)
	if raw == "" || s.settings.importing {
		return
	}
	s.settings.importing = true
	s.settings.notice = ""
	go logging.Guard("startImport", func() {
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
	})
}

func (s *shell) switchConfig(id int64) {
	go logging.Guard("switchConfig", func() {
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
	})
}

func (s *shell) refreshConfig(id int64) {
	s.settings.notice = "正在刷新…"
	go logging.Guard("refreshConfig", func() {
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
	})
}

func (s *shell) deleteConfig(id int64) {
	if s.settings.confirmDelete != id {
		s.settings.confirmDelete = id
		return
	}
	s.settings.confirmDelete = 0
	go logging.Guard("deleteConfig", func() {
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
	})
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
	go logging.Guard("loadSites", func() {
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
	})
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
				go logging.Guard("setSiteEnabled", func() { _ = s.svc.SetSiteEnabled(id, enabled) })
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
		ui.Text(c, "添加自己的网盘授权后，即可用于播放。").FontSize(12).TextColor(colMuted).Padding(2, 16, 8, 16)
		noticeBanner(c, s.credentialNotice, 0, 8)
		noticeBanner(c, s.settings.notice, 0, 8)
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
							if chip(c, row.ActionText, false).Disabled(s.settings.panWrite != nil).Clicked() {
								if row.LoggedIn {
									s.writePanAuthorization(c, state, "")
								} else {
									s.settings.notice = ""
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

func (s *shell) panLoginSheet(c *ui.Context, openWebsite func(string) error) {
	if s.settings.panSheetAt < 0 || s.settings.panSheetAt >= len(s.settings.pan) {
		return
	}
	state := s.settings.pan[s.settings.panSheetAt]
	busy := s.settings.panWrite != nil
	label := "Cookie"
	if state.Provider == pan.ProviderAli {
		label = "刷新令牌（refresh_token）"
	}
	sheetShell(c, "添加"+state.Label+"授权", s.closePanLogin, func() {
		ui.Text(c, "请粘贴你已有的"+state.Label+label+"。在浏览器登录后，仍需返回小幕手动填写。").
			FontSize(13).TextColor(colMuted)
		if ghostButton(c, "打开官方登录页").Disabled(busy).Clicked() {
			s.settings.panError = ""
			if err := openWebsite(state.LoginURL); err != nil {
				s.settings.panError = "无法打开登录页，请稍后重试"
			}
		}
		fieldLabel(c, label)
		fieldInput(c, &s.settings.panCredential, label).Password().Label("授权凭证").Disabled(busy)
		if ghostButton(c, "从剪贴板粘贴").Disabled(busy).Clicked() {
			value := strings.TrimSpace(c.ReadClipboard())
			if value == "" {
				s.settings.panError = "剪贴板中没有可粘贴的文字"
			} else {
				s.settings.panCredential, s.settings.panError = value, ""
			}
		}
		noticeBanner(c, s.credentialNotice, 0, 0)
		save := "保存授权"
		if busy {
			save = "正在保存…"
		}
		if accentButton(c, save).Disabled(busy).Clicked() {
			s.savePanCredential(c, state)
		}
		noticeBanner(c, s.settings.panError, 0, 0)
	})
}

func (s *shell) closePanLogin() {
	if s.settings.panCancel != nil {
		s.settings.panCancel()
		s.settings.panCancel = nil
	}
	s.settings.sheet = setSheetNone
	s.settings.panCredential, s.settings.panError = "", ""
}

func (s *shell) savePanCredential(c *ui.Context, state app.PanProviderState) {
	value, msg := normalizeDriveCredential(state.Provider, s.settings.panCredential)
	if msg != "" {
		s.settings.panError = msg
		return
	}
	s.writePanAuthorization(c, state, value)
}

// normalizeDriveCredential trims a pasted credential. Cookie rows accept
// a leading "Cookie:" header and a trailing semicolon; Ali stays a single
// refresh token. The returned message is empty when value can be stored.
func normalizeDriveCredential(provider pan.Provider, raw string) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", "请先填写授权凭证"
	}
	if provider == pan.ProviderAli {
		if strings.ContainsAny(value, " \t\r\n") || strings.Contains(value, "://") {
			return "", "请只填写 refresh_token 的值"
		}
		return value, ""
	}
	const prefix = "cookie:"
	if len(value) >= len(prefix) && strings.EqualFold(value[:len(prefix)], prefix) {
		value = strings.TrimSpace(value[len(prefix):])
	}
	value = strings.TrimSpace(strings.TrimRight(value, ";"))
	if value == "" {
		return "", "请填写 Cookie 的名称和值，多个 Cookie 用分号隔开"
	}
	if _, err := http.ParseCookie(value); err != nil {
		return "", "请填写 Cookie 的名称和值，多个 Cookie 用分号隔开"
	}
	return value, ""
}

// confirmStoredPanAuth checks the credential PanSaveCredential just
// stored. confirmPanAuth is this function; tests replace the variable.
func confirmStoredPanAuth(ctx context.Context, svc *app.Service, p pan.Provider) error {
	status, err := svc.PanCheckAuth(ctx, p)
	if err != nil {
		return err
	}
	if !status.Valid {
		return errors.New("pan auth not valid")
	}
	return nil
}

var confirmPanAuth = confirmStoredPanAuth

// Only one platform write may be in flight. Leaving the login sheet
// cancels it: a credential written before the cancel is removed, and
// the result is not announced after the form is gone.
func (s *shell) writePanAuthorization(c *ui.Context, state app.PanProviderState, value string) {
	if s.settings.panWrite != nil {
		return
	}
	done := make(chan func(), 1)
	s.settings.panWrite = done
	s.settings.panError, s.settings.notice = "", ""
	ctx, cancel := context.WithCancel(context.Background())
	s.settings.panCancel = cancel
	window := c.Services()
	go logging.Guard("writePanAuthorization", func() {
		ok := false
		rejected := false
		// cancel runs after the result is queued, so a finished save
		// is not treated as cancelled.
		defer cancel()
		defer func() {
			cancelled := ctx.Err() != nil
			if !state.LoggedIn && (cancelled || !ok) {
				_ = s.svc.PanLogout(context.Background(), state.Provider)
				ok = false
			}
			done <- func() { s.panAuthorizationResult(state, ok, rejected && !cancelled) }
			window.Invalidate()
		}()
		if ctx.Err() != nil {
			return
		}
		if state.LoggedIn {
			ok = s.svc.PanLogout(ctx, state.Provider) == nil
			return
		}
		if s.svc.PanSaveCredential(ctx, state.Provider, value) != nil {
			return
		}
		if ctx.Err() != nil {
			return
		}
		if confirmPanAuth(ctx, s.svc, state.Provider) != nil {
			if ctx.Err() == nil {
				rejected = true
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		ok = true
	})
}

func (s *shell) finishPanWrite() {
	select {
	case apply := <-s.settings.panWrite:
		s.settings.panWrite = nil
		apply()
	default:
	}
}

func (s *shell) panAuthorizationResult(state app.PanProviderState, ok, rejected bool) {
	defer func() { s.settings.panCancel = nil }()
	// The sheet is already gone: drop anything this write stored and
	// stay quiet. The list still means "a credential is stored".
	if !state.LoggedIn && s.settings.sheet != setSheetPanLogin {
		_ = s.svc.PanLogout(context.Background(), state.Provider)
		s.settings.pan = s.svc.PanProviders()
		return
	}
	s.settings.pan = s.svc.PanProviders()
	if !s.settings.panOpen {
		return
	}
	if state.LoggedIn {
		if ok {
			s.settings.notice = "已移除" + state.Label + "授权"
		} else {
			s.settings.notice = "无法移除授权，请稍后重试"
		}
		return
	}
	if !ok {
		if rejected {
			s.settings.panError = "这个授权无法使用，请检查后再试"
		} else {
			s.settings.panError = "无法保存授权，请稍后重试"
		}
		return
	}
	s.closePanLogin()
	s.settings.notice = "已添加" + state.Label + "授权"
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
	go logging.Guard("startUpdateCheck", func() {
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
	})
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
		if accentButton(c, s.updateActionLabel(info)).Clicked() && s.settings.updateCtx == nil {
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
	if s.settings.updateCtx != nil {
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
	s.settings.updateCtx = nil
	s.settings.updateProgress = 0
	s.settings.sheet = setSheetNone
}

// startUpdateDownload installs a GitHub APK from inside the Android
// app. Anywhere else, and for a link that is not the APK itself, it
// opens the release in the browser as before.
func (s *shell) startUpdateDownload(info *app.UpdateInfo, inApp bool) {
	if info == nil || s.settings.updateCtx != nil {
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
	s.settings.updateCtx = ctx
	s.settings.updateProgress = 0
	s.settings.updateCancel = cancel
	s.settings.notice = ""
	go logging.Guard("startUpdateDownload", func() {
		defer cancel()
		// One directory for this download, reused across attempts.
		// A failed or cancelled transfer leaves update.apk.part there
		// so the same release can continue. The installer only receives
		// update.apk, and only after the checksum check renames it.
		dest := filepath.Join(cache, "xiaomu-update", "update.apk")
		defer os.Remove(dest)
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
				if s.settings.updateCtx == ctx {
					s.settings.updateProgress = pct
				}
			})
		})
		if err != nil {
			notice := "下载失败，稍后再试"
			if errors.Is(err, app.ErrUpdateChecksum) {
				notice = "无法验证安装包的 SHA-256 校验值，已停止安装"
			}
			s.finishUpdate(ctx, err, notice)
			return
		}
		if ctx.Err() != nil {
			return
		}
		s.update(func() {
			if s.settings.updateCtx == ctx {
				s.settings.updateProgress = 100
			}
		})
		err = installAPK(ctx, dest)
		s.finishUpdate(ctx, err, updateInstallNotice(err))
	})
}

func (s *shell) finishUpdate(ctx context.Context, err error, notice string) {
	s.update(func() {
		if s.settings.updateCtx != ctx {
			return
		}
		s.settings.updateCtx = nil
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

func (s *shell) disclaimerBlock(c *ui.Context) {
	ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(32, 20, 0, 20).Gap(12).Children(func() {
		ui.Text(c, "免责声明").FontSize(20).Bold().TextColor(colText)
		ui.Text(c, disclaimerText).FillWidth().FontSize(12).FixedLineHeight(21).TextColor(colMuted).TextAlign(ui.Center)
		ui.Text(c, disclaimerPrivacy).FillWidth().FontSize(12).FixedLineHeight(21).TextColor(colMuted).TextAlign(ui.Center)
	})
}
