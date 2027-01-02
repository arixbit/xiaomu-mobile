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
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/importer"
	"github.com/arixbit/xiaomu-mobile/internal/jarspider"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/pan"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// appVersion is the running version (internal/app.Version is the
// single source in Go code; mygo.json's version field mirrors it).
const appVersion = app.Version

const (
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
	panManual     bool
	panWrite      <-chan func()
	panCancel     context.CancelFunc

	configs           []configRow
	configsSeq        int
	switchingConfig   bool
	pendingSwitchID   int64
	siteCounts        map[int64]int
	liveSources       []store.LiveSource
	importURL         string
	importing         bool
	importSeq         int
	importCancel      context.CancelFunc
	localImport       *localImportState
	jarGuide          *importJarGuide
	importLiveURL     string
	importingLive     bool
	importLiveError   string
	liveNotice        string
	liveBusy          bool
	confirmLiveDelete int64
	sitesFor          int64 // expanded config id; 0 = none
	sitesSeq          int
	sites             []store.Site
	sitesLoading      bool
	siteWriting       map[int64]bool
	jarTrusted        map[string]bool
	jarTrustSeq       int
	jarTrustDirty     bool
	jarAuth           *jarAuthState
	confirmDelete     int64 // config id armed for delete; 0 = none

	pan []app.PanProviderState

	danmakuSize       float64
	danmakuDensity    float64 // 0–100 slider (stored as ""/low/high)
	danmakuProtect    bool
	quality           int
	autoNext          bool
	autoFailover      bool
	startupTimeoutSec int
	skipIntroOutro    bool
	smartAds          bool

	aboutOpen bool
	notice    string

	checkingUpdate bool
	checkFailed    bool
	update         *app.UpdateInfo // last successful check, retained when the sheet closes
	updateCtx      context.Context // identifies the active download, including queued UI callbacks
	updateProgress int             // 0–100 while downloading; negative when the size is unknown
	updateCancel   func()
}

func (s *shell) fetchConfigsWithCounts(inspect func(int64, []store.Site)) ([]store.Config, map[int64]int, error) {
	if s.svc == nil {
		return nil, map[int64]int{}, nil
	}
	configs, err := s.svc.Configs()
	counts := map[int64]int{}
	for _, cfg := range configs {
		if sites, serr := s.svc.Sites(cfg.ID); serr == nil {
			active := 0
			for _, site := range sites {
				if !site.Missing {
					active++
				}
			}
			counts[cfg.ID] = active
			if inspect != nil && cfg.Enabled {
				inspect(cfg.ID, sites)
			}
		}
	}
	return configs, counts, err
}

func (s *shell) loadSettings() {
	if s.svc == nil {
		s.settings.loading = false
		return
	}
	s.settings.loading = true
	s.settings.err = ""
	s.settings.configsSeq++
	seq := s.settings.configsSeq
	fetchFn := fetchConfigsWithCountsCall
	go logging.Guard("loadSettings", func() {
		configs, counts, err := fetchFn(s, nil)
		liveSources, _ := s.svc.LiveSources()
		protect, autoNext := false, true
		autoFailover, skipIntroOutro := true, true
		smartAds := s.svc.SmartAdsEnabled()
		startupTimeoutSec := app.DefaultStartupTimeoutSec
		size := danmakuDefaultSize
		density, quality := "", ""
		if s.svc != nil {
			_, _ = s.svc.GetSetting(app.SettingDanmakuProtectSubtitle, &protect)
			_, _ = s.svc.GetSetting(app.SettingDanmakuSize, &size)
			_, _ = s.svc.GetSetting(app.SettingDanmakuDensity, &density)
			_, _ = s.svc.GetSetting(app.SettingPlaybackQuality, &quality)
			_, _ = s.svc.GetSetting(settingAutoNext, &autoNext)
			_, _ = s.svc.GetSetting(app.SettingAutoFailover, &autoFailover)
			_, _ = s.svc.GetSetting(app.SettingStartupTimeoutSec, &startupTimeoutSec)
			_, _ = s.svc.GetSetting(app.SettingSkipIntroOutro, &skipIntroOutro)
		}
		startupTimeoutSec = app.NormalizeStartupTimeoutSec(startupTimeoutSec)
		s.update(func() {
			s.settings.loading = false
			if s.settings.configsSeq == seq {
				if err != nil {
					s.settings.err = "配置列表没读出来，稍后再试"
				} else {
					s.settings.configs = configRowsOf(configs)
					s.settings.siteCounts = counts
				}
			}
			s.settings.liveSources = liveSources
			s.settings.pan = s.svc.PanProviders()
			s.settings.danmakuProtect = protect
			s.settings.danmakuSize = size
			s.settings.danmakuDensity = densityPctFromValue(density)
			s.settings.quality = qualityIndex(quality)
			s.settings.autoNext = autoNext
			s.settings.autoFailover = autoFailover
			s.settings.startupTimeoutSec = startupTimeoutSec
			s.settings.skipIntroOutro = skipIntroOutro
			s.settings.smartAds = smartAds
		})
	})
}

func (s *shell) reloadConfigs() {
	s.reloadConfigsWithCtx(nil, nil)
}

func (s *shell) reloadConfigsWithCtx(c *ui.Context, guide *importJarGuide) {
	if s.svc == nil {
		return
	}
	s.settings.configsSeq++
	seq := s.settings.configsSeq
	previous := s.settings.configs
	fetchFn := fetchConfigsWithCountsCall
	go logging.Guard("reloadConfigs", func() {
		var inspect func(int64, []store.Site)
		pending := map[int64]bool{}
		if guide != nil {
			inspect = s.pendingJarCheck(previous, pending)
		}
		configs, counts, err := fetchFn(s, inspect)
		s.postUI(c, func() {
			if s.settings.configsSeq != seq {
				return
			}
			if err == nil {
				s.settings.err = ""
				if guide != nil && s.settings.jarGuide == guide {
					if len(pending) == 0 {
						s.settings.jarGuide = nil
					} else {
						guide.pending = pending
					}
				}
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

func (s *shell) settingsView() {
	if !s.settings.started {
		s.settings.started = true
		s.loadSettings()
		s.startUpdateCheck(false)
	}
	ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		if s.settings.aboutOpen {
			s.aboutPage()
		} else if s.settings.panOpen {
			s.panPage()
		} else {
			ui.Dynamic(s.settingsMain)
		}
		switch s.settings.sheet {
		case setSheetSources:
			s.sourcesSheet()
		case setSheetLiveSources:
			s.liveSourcesSheet()
		case setSheetImport:
			s.importSheet()
		case setSheetImportLive:
			s.importLiveSheetSettings()
		case setSheetPanLogin:
			s.panLoginSheet(mygo.Shell.OpenExternal)
		case setSheetPlayback:
			s.playbackSheet()
		case setSheetUpdate:
			s.updateSheet()
		}
		if s.media != nil {
			s.mediaSheet(s.media)
		}
	})
}

func (s *shell) settingsMain() {
	c := ui.Current()
	size := c.Size().Get()
	width, height := size.Width, size.Height
	insets := c.SafeArea().Get()
	top, right, bottom, left := insets.Top, insets.Right, insets.Bottom, insets.Left
	viewportHeight := height - top - bottom
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		if s.settings.notice != "" {
			const (
				noticeFontSize = 13
				marginX        = 16
				marginTop      = 8
				paddingX       = 12
				paddingY       = 8
			)
			textWidth := max(1, width-left-right-2*(marginX+paddingX))
			noticeHeight := c.ShapeText(s.settings.notice, style.FontSize(noticeFontSize), textWidth).Height
			viewportHeight -= noticeHeight + marginTop + 2*paddingY
			ui.Text(s.settings.notice).Style(style.FontSize(noticeFontSize), style.TextColor(colAccentLt), style.Background(colAccentSft), style.Radius(8), style.Padding(paddingY, paddingX), style.Margin(marginTop, marginX, 0, marginX))
		}
		pageScroll().TrackScroll(keepScroll(&s.settingsScroll)).Children(func() {
			// Fill the scroll viewport on tall screens while letting the footer scroll on short ones.
			ui.Column().Style(style.Width(style.Fill), style.MinHeight(max(0, viewportHeight)), style.Padding(0, 0, 78, 0)).Children(func() {
				s.brandBlock()
				if s.settings.loading && len(s.settings.configs) == 0 {
					ui.Text("加载中…").Style(style.FontSize(14), style.TextColor(colMuted), style.Padding(16, 16))
				} else {
					s.settingsMenus()
					ui.Box().Style(style.Grow(1), style.Basis(0))
					s.disclaimerBlock()
				}
			})
		})
	})
}

func (s *shell) brandBlock() {
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(30, 16, 16, 16), style.Gap(10)).Children(func() {
		if src := logoImage(); src != nil {
			ui.Image(func() ui.ImageSource { return src }).Style(style.Width(64), style.Height(64), style.Radius(14))
		}
		ui.Text("小幕").Style(style.FontSize(22), style.FontWeight(style.Bold), style.TextColor(colText))
	})
}

// menuCard is one prototype .menu group.
func menuCard(body func()) {
	ui.Column().Style(style.Margin(10, 16, 0, 16), style.Background(colFlat), style.BorderWidth(1), style.BorderColor(colLineSoft), style.Radius(20), style.Overflow(style.Clip)).Children(body)
}

// menuRow is one prototype .mi line: icon, label, optional right
// status, ›. The caller handles the tap.
func menuRow(icon iconDraw, label, right string) ui.Element {
	return menuStatusRow(icon, label, right, false)
}

func menuStatusRow(icon iconDraw, label, right string, highlight bool) ui.Element {
	row := ui.Row().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(12), style.Align(style.Center))
	row.Children(func() {
		iconBox(20, colText, icon)
		ui.Text(label).Style(style.FontSize(15), style.TextColor(colText), style.Grow(1), style.Basis(0), style.SingleLine(true), style.MaxLines(1))
		if right != "" {
			status := ui.Text(right).Style(style.FontSize(12), style.TextColor(colMuted), style.MaxWidth(style.Percent(45)), style.SingleLine(true), style.MaxLines(1), style.NoShrink(true))
			if highlight {
				status.Style(style.TextColor(colAccentLt), style.FontWeight(style.Bold), style.Background(colAccentSft), style.Radius(999), style.Padding(4, 9))
			}
		}
		ui.Text("›").Style(style.FontSize(16), style.TextColor(colFaint), style.NoShrink(true))
	})
	return row
}

func (s *shell) settingsMenus() {
	menuCard(func() {
		total := 0
		for _, n := range s.settings.siteCounts {
			total += n
		}
		right := fmt.Sprintf("%d 个配置 · %d 个源", len(s.settings.configs), total)
		menuRow(iconLayers, "影视源", right).OnClick(s.action(func() {
			s.settings.notice = ""
			s.settings.sheet = setSheetSources
			s.reloadConfigsWithCtx(ui.Current(), nil)
		}))
		divider(colLineSoft)
		enabled := 0
		for _, source := range s.settings.liveSources {
			if source.Enabled {
				enabled++
			}
		}
		menuRow(iconTV, "直播源", fmt.Sprintf("%d/%d 已启用", enabled, len(s.settings.liveSources))).OnClick(s.action(func() {
			s.settings.liveNotice = ""
			s.settings.confirmLiveDelete = 0
			s.settings.sheet = setSheetLiveSources
		}))
		divider(colLineSoft)
		menuRow(iconStackedPosters, "媒体库", "Emby / Jellyfin").OnClick(s.action(func() {
			s.openMediaSettings()
		}))
	})
	menuCard(func() {
		menuRow(iconCloud, "网盘账号", panSummaryText(s.settings.pan)).OnClick(s.action(func() {
			s.settings.panOpen = true
		}))
	})
	menuCard(func() {
		menuRow(iconSliders, "播放与弹幕设置", "").OnClick(s.action(func() {
			s.settings.sheet = setSheetPlayback
		}))
		divider(colLineSoft)
		s.updateRow()
		divider(colLineSoft)
		menuRow(iconInfo, "关于小幕", "当前 v"+appVersion).OnClick(s.action(func() {
			s.settings.notice = ""
			s.settings.aboutOpen = true
		}))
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

func (s *shell) sourcesSheet() {
	s.sheetShell("管理影视源", s.closeSourcesSheet, func() {
		if s.settings.notice != "" {
			ui.Text(s.settings.notice).Style(style.FontSize(13), style.TextColor(colAccentLt))
		}
		if s.settings.err != "" {
			s.retryBlock(s.settings.err, 0, 0, s.loadSettings)
		}
		if g := s.settings.jarGuide; g != nil && len(g.pending) > 0 {
			if g.open {
				s.importJarSites(g)
				return
			}
			s.importJarPrompt(g)
		}
		ui.Text("点播配置").Style(style.FontSize(13), style.TextColor(colMuted))
		if len(s.settings.configs) == 0 && s.settings.err == "" {
			ui.Text("还没导入配置，导入后就能搜了").Style(style.FontSize(14), style.TextColor(colMuted), style.Padding(8, 4))
		}
		for _, row := range s.settings.configs {
			s.configOptRow(row)
		}
		accentButton("＋ 导入配置").OnClick(s.action(func() {
			s.cancelJarAuth()
			s.settings.notice = ""
			s.settings.jarGuide = nil
			s.settings.sheet = setSheetImport
		}))
	})
}

func (s *shell) closeSourcesSheet() {
	s.cancelJarAuth()
	if g := s.settings.jarGuide; g != nil && g.open {
		s.closeJarGuide()
		return
	}
	s.settings.jarGuide = nil
	s.settings.sheet = setSheetNone
}

func (s *shell) liveSourcesSheet() {
	s.sheetShell("管理直播源", func() { s.settings.sheet = setSheetNone }, func() {
		if s.settings.liveNotice != "" {
			ui.Text(s.settings.liveNotice).Style(style.FontSize(13), style.TextColor(colAccentLt))
		}
		if len(s.settings.liveSources) == 0 {
			ui.Text("还没导入直播源").Style(style.FontSize(14), style.TextColor(colMuted), style.Padding(8, 4))
		}
		for _, src := range s.settings.liveSources {
			s.liveSourceRow(src)
		}
		accentButton("＋ 导入直播源").Disabled(s.settings.liveBusy).OnClick(s.action(func() {
			s.settings.importLiveError = ""
			s.settings.sheet = setSheetImportLive
		}))
	})
}

func (s *shell) liveSourceRow(src store.LiveSource) {
	name := src.Name
	if name == "" {
		name = "未命名直播源"
	}
	status, toggle := "已停用", "启用"
	if src.Enabled {
		status, toggle = "已启用", "停用"
	}
	ui.Column().Style(style.Width(style.Fill)).Children(func() {
		optRow(name, status, src.Enabled)
		if u, err := url.Parse(src.URL); err == nil {
			ui.Text(u.Host+u.EscapedPath()).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1), style.Padding(2, 4))
		}
		ui.Row().Style(style.Width(style.Fill), style.Padding(2, 4, 6, 4), style.Gap(16)).Children(func() {
			if s.settings.confirmLiveDelete == src.ID {
				chip("确认删除", true).Role(ui.RoleButton).OnClick(s.action(func() {
					s.deleteLiveSource(src.ID)
				}))
				chip("取消", false).Role(ui.RoleButton).OnClick(s.action(func() {
					s.settings.confirmLiveDelete = 0
				}))
				return
			}
			ui.Text(toggle).Style(style.FontSize(13), style.TextColor(colText), style.Padding(8, 4)).
				Role(ui.RoleButton).Disabled(s.settings.liveBusy).OnClick(s.action(func() {
				s.settings.confirmLiveDelete = 0
				s.changeLiveSources(func() error { return s.svc.SetLiveSourceEnabled(src.ID, !src.Enabled) }, "已"+toggle+"直播源")
			}))
			chip("删除", false).Role(ui.RoleButton).Disabled(s.settings.liveBusy).OnClick(s.action(func() {
				s.settings.confirmLiveDelete = src.ID
			}))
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
func (s *shell) configOptRow(row configRow) {
	ui.Column().Key(row.ID).Style(style.Width(style.Fill)).Children(func() {
		right := fmt.Sprintf("%d 个源 · 点击启用", s.settings.siteCounts[row.ID])
		if row.IsCurrent {
			right = fmt.Sprintf("%d 个源 · 已启用", s.settings.siteCounts[row.ID])
		}
		optRow(row.Name, right, row.IsCurrent).OnClick(s.action(func() {
			s.switchConfigWithCtx(ui.Current(), row.ID)
		}))
		if row.Address != "" {
			ui.Text(row.Address).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1), style.Padding(2, 4))
		}
		if row.LastError != "" {
			ui.Text("上次刷新失败："+row.LastError).Style(style.FontSize(12), style.TextColor(colAccentLt), style.MaxLines(2), style.Padding(2, 4))
		}
		ui.Row().Style(style.Width(style.Fill), style.Padding(2, 4, 6, 4), style.Gap(16)).Children(func() {
			if row.Local {
				ui.Text("本地配置").Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(4, 2))
			} else {
				ui.Text("刷新").Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(4, 2)).OnClick(s.action(func() {
					s.refreshConfig(row.ID)
				}))
			}
			deleteLabel := "删除"
			if s.settings.confirmDelete == row.ID {
				deleteLabel = "再点一次删除"
			}
			ui.Text(deleteLabel).Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(4, 2)).OnClick(s.action(func() {
				s.deleteConfig(row.ID)
			}))
			sitesLabel := "站点 ›"
			if s.settings.sitesFor == row.ID {
				sitesLabel = "站点 ⌄"
			}
			ui.Text(sitesLabel).Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(4, 2)).OnClick(s.action(func() {
				s.toggleSitesWithCtx(ui.Current(), row.ID)
			}))
		})
		if s.settings.sitesFor == row.ID {
			s.sitesList(row.ID)
		}
	})
}

func (s *shell) importSheet() {
	if local := s.settings.localImport; local != nil {
		s.localImportSheet(local)
		return
	}
	s.urlImportSheet(urlImportSheetOpts{
		title: "导入配置", label: "配置地址（粘贴链接）", placeholder: "https://…/config.json",
		dst: &s.settings.importURL, busy: s.settings.importing, showScan: true,
		errText: s.settings.notice,
		hint:    "小幕不内置、不推荐任何配置。导入谁的配置就运行谁的代码（JS/jar 蜘蛛同理），只用你信得过的。",
		onClose: s.closeImport, onSubmit: func() { s.startImportWithCtx(ui.Current()) }, onFile: s.pickLocalConfig,
	})
}

func (s *shell) importLiveSheetSettings() {
	s.urlImportSheet(urlImportSheetOpts{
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
	s.startImportWithCtx(nil)
}

func (s *shell) startImportWithCtx(c *ui.Context) {
	raw := strings.TrimSpace(s.settings.importURL)
	if raw == "" || s.settings.importing || s.settings.localImport != nil {
		return
	}
	s.cancelJarAuth()
	ctx, cancel := context.WithCancel(context.Background())
	s.settings.importSeq++
	seq := s.settings.importSeq
	s.settings.importCancel = cancel
	s.settings.importing = true
	s.settings.notice = ""
	importFn := importConfigCall
	go logging.Guard("startImport", func() {
		defer cancel()
		_, err := importFn(s.svc, ctx, raw, true)
		// The deferred cancel may run before the UI handles this result.
		canceled := errors.Is(err, context.Canceled) || ctx.Err() != nil
		s.postUI(c, func() {
			if s.settings.importSeq != seq {
				return
			}
			s.settings.importCancel = nil
			if canceled {
				s.settings.importing = false
				s.reloadConfigsWithCtx(c, nil)
				return
			}
			s.finishImport(c, err)
		})
	})
}

func (s *shell) reloadAfterImport(c *ui.Context) {
	s.cancelJarAuth()
	s.resetSearchResults()
	if s.settings.sitesFor != 0 {
		s.loadSitesWithCtx(c, s.settings.sitesFor)
	} else {
		s.settings.sitesSeq++
		s.settings.sites = nil
		s.settings.jarTrusted = nil
	}
	s.reloadConfigsWithCtx(c, s.settings.jarGuide)
	s.loadContinueWatchingWithCtx(c)
}

func (s *shell) finishImport(c *ui.Context, err error) {
	s.settings.importCancel = nil
	s.settings.importing = false
	s.reloadAfterImport(c)
	if err != nil {
		s.settings.notice = importErrorText(err)
		return
	}
	s.settings.importURL = ""
	s.settings.sheet = setSheetSources
	s.settings.notice = "导入成功，已设为当前配置"
}

func (s *shell) switchConfig(id int64) {
	s.switchConfigWithCtx(nil, id)
}

func (s *shell) switchConfigWithCtx(c *ui.Context, id int64) {
	s.cancelJarAuth()
	s.settings.configsSeq++
	if s.settings.switchingConfig {
		s.settings.pendingSwitchID = id
		return
	}
	s.settings.switchingConfig = true
	s.settings.pendingSwitchID = 0
	switchFn := switchConfigCall
	go logging.Guard("switchConfig", func() {
		err := switchFn(s.svc, id)
		s.postUI(c, func() {
			s.settings.switchingConfig = false
			if s.settings.pendingSwitchID != 0 {
				next := s.settings.pendingSwitchID
				s.settings.pendingSwitchID = 0
				s.switchConfigWithCtx(c, next)
				return
			}
			if err != nil {
				s.settings.notice = "切换没成功，稍后再试"
				s.reloadConfigsWithCtx(c, nil)
				return
			}
			s.settings.notice = "已切换当前配置"
			s.resetSearchResults()
			s.reloadConfigsWithCtx(c, nil)
			s.loadContinueWatchingWithCtx(c)
		})
	})
}

func (s *shell) refreshConfig(id int64) {
	if s.svc == nil {
		return
	}
	s.cancelJarAuth()
	s.settings.notice = "正在刷新…"
	go logging.Guard("refreshConfig", func() {
		err := s.svc.RefreshConfig(context.Background(), id)
		s.update(func() {
			if err != nil {
				s.settings.notice = "刷新没成功：" + importErrorText(err)
			} else {
				s.settings.notice = "刷新成功"
				s.resetSearchResults()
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
	if s.svc == nil {
		return
	}
	s.cancelJarAuth()
	s.settings.configsSeq++
	if s.settings.pendingSwitchID == id {
		s.settings.pendingSwitchID = 0
	}
	go logging.Guard("deleteConfig", func() {
		err := s.svc.DeleteConfig(id)
		s.update(func() {
			if err != nil {
				s.settings.notice = "删除没成功，稍后再试"
				return
			}
			s.settings.notice = "已删除配置（重新导入同一地址可恢复）"
			s.resetSearchResults()
			if g := s.settings.jarGuide; g != nil {
				delete(g.pending, id)
			}
			if s.settings.sitesFor == id {
				s.settings.sitesSeq++
				s.settings.sitesFor = 0
				s.settings.sites = nil
				s.settings.jarTrusted = nil
			}
			s.reloadConfigs()
			s.loadContinueWatching()
		})
	})
}

func (s *shell) toggleSites(configID int64) {
	s.toggleSitesWithCtx(nil, configID)
}

func (s *shell) toggleSitesWithCtx(c *ui.Context, configID int64) {
	s.cancelJarAuth()
	if s.settings.sitesFor == configID {
		s.settings.sitesSeq++
		s.settings.sitesFor = 0
		s.settings.sites = nil
		s.settings.jarTrusted = nil
		return
	}
	s.settings.sitesFor = configID
	s.loadSitesWithCtx(c, configID)
}

func (s *shell) loadSites(configID int64) {
	s.loadSitesWithCtx(nil, configID)
}

func (s *shell) loadSitesWithCtx(c *ui.Context, configID int64) {
	s.cancelJarAuth()
	s.settings.sitesSeq++
	s.settings.jarTrustSeq++
	s.settings.jarTrustDirty = false
	seq := s.settings.sitesSeq
	if s.svc == nil {
		return
	}
	s.settings.sitesLoading = true
	s.settings.sites = nil
	s.settings.jarTrusted = nil
	platform := jarPlatform()
	trustedFn := jarTrustedCheck
	go logging.Guard("loadSites", func() {
		sites, err := s.svc.Sites(configID)
		var trusted map[string]bool
		if err == nil && platform == "android" {
			trusted = s.readJarTrustWith(trustedFn, uniqueJarRefs(sites))
		}
		s.postUI(c, func() {
			if s.settings.sitesFor != configID || s.settings.sitesSeq != seq {
				return
			}
			s.settings.sitesLoading = false
			if err == nil {
				s.settings.sites = sites
				s.settings.jarTrusted = trusted
				s.settings.jarTrustSeq++
				if s.settings.jarTrustDirty {
					s.settings.jarTrustDirty = false
					s.refreshCurrentJarTrust(c)
				}
			}
		})
	})
}

type jarAuthState struct {
	configID  int64
	sitesSeq  int
	siteID    int64
	siteKey   string
	ref       string
	checkOnly bool
	preparing bool
	trusting  bool
	digest    string
	err       string
	ctx       context.Context
	cancel    context.CancelFunc
}

func (a *jarAuthState) matchesSite(site store.Site) bool {
	if a == nil || a.ref != site.Jar {
		return false
	}
	if a.siteID != 0 || site.ID != 0 {
		return a.siteID == site.ID
	}
	return a.siteKey == site.SiteKey
}

var (
	jarPlatform       = library.CurrentPlatform
	jarPrepareTimeout = 60 * time.Second
	jarTrustedCheck   = func(svc *app.Service, ref string) bool { return svc != nil && svc.JarTrusted(ref) }
	jarPrepareCall    = func(svc *app.Service, ctx context.Context, ref string) (string, error) {
		if svc == nil {
			return "", errors.New("服务尚未就绪")
		}
		return svc.PrepareJar(ctx, ref)
	}
	jarTrustCall = func(svc *app.Service, ref, digest string) error {
		if svc == nil {
			return errors.New("服务尚未就绪")
		}
		return svc.TrustJar(ref, digest)
	}
	setSiteEnabledCall = func(svc *app.Service, id int64, enabled bool) error {
		if svc == nil {
			return nil
		}
		return svc.SetSiteEnabled(id, enabled)
	}
	fetchConfigsWithCountsCall = func(s *shell, inspect func(int64, []store.Site)) ([]store.Config, map[int64]int, error) {
		return s.fetchConfigsWithCounts(inspect)
	}
	switchConfigCall = func(svc *app.Service, id int64) error {
		if svc == nil {
			return app.ErrNoStore
		}
		return svc.SwitchConfig(id)
	}
	importConfigCall = func(svc *app.Service, ctx context.Context, raw string, setCurrent bool) ([]importer.Result, error) {
		if svc == nil {
			return nil, app.ErrNoStore
		}
		return svc.ImportConfig(ctx, raw, setCurrent)
	}
)

func isJarSite(site store.Site) bool {
	return site.Kind == string(config.KindCSP)
}

func jarUnsupportedText(platform string) string {
	if platform == "ios" {
		return "iOS 不支持 JAR 源"
	}
	return "当前平台不支持 JAR 源"
}

func uniqueJarRefs(sites []store.Site) []string {
	seen := map[string]struct{}{}
	refs := make([]string, 0)
	for _, site := range sites {
		if !isJarSite(site) || strings.TrimSpace(site.Jar) == "" {
			continue
		}
		if _, ok := seen[site.Jar]; ok {
			continue
		}
		seen[site.Jar] = struct{}{}
		refs = append(refs, site.Jar)
	}
	return refs
}

func (s *shell) readJarTrustWith(check func(*app.Service, string) bool, refs []string) map[string]bool {
	trusted := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		trusted[ref] = check(s.svc, ref)
	}
	return trusted
}

// jarSourceSummary shows only safe origin info (scheme + host and optional
// .jar/.dex basename). Userinfo, query parameters, fragments, declared hashes
// and intermediate path segments are stripped so credentials never leak.
func jarSourceSummary(ref string) string {
	raw, _, _ := strings.Cut(strings.TrimSpace(ref), ";")
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "未知来源"
	}
	summary := u.Scheme + "://" + u.Host
	base := path.Base(u.Path)
	lower := strings.ToLower(base)
	if base != "" && base != "." && base != "/" && len(base) <= 64 &&
		!strings.ContainsAny(base, "?#&=@") &&
		(strings.HasSuffix(lower, ".jar") || strings.HasSuffix(lower, ".dex")) {
		summary += " · " + base
	}
	return summary
}

func formatJarDigest(digest string) string {
	d := strings.ToLower(strings.TrimSpace(digest))
	if len(d) != 64 {
		return d
	}
	return strings.Join([]string{d[0:8], d[8:16], d[16:24], d[24:32]}, " ") + "\n" +
		strings.Join([]string{d[32:40], d[40:48], d[48:56], d[56:64]}, " ")
}

func jarErrorText(err error, platform string) string {
	if err == nil || errors.Is(err, context.Canceled) {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "准备 JAR 超时，请检查网络后重试"
	}
	if errors.Is(err, jarspider.ErrUntrusted) {
		return "JAR 状态已变化，请重新准备后再确认"
	}
	if errors.Is(err, errors.ErrUnsupported) || library.Classify(err) == library.ClassPlatform {
		return jarUnsupportedText(platform)
	}
	msg := err.Error()
	switch msg {
	case "JAR 地址无效",
		"JAR MD5 格式无效",
		"JAR MD5 校验失败",
		"不是有效的 Android DEX 包",
		"该 JAR 正在刷新，请稍后重试",
		"JAR 缓存不可用，请重新准备",
		"下载 JAR 失败":
		return msg
	}
	if code, ok := strings.CutPrefix(msg, "下载 JAR 失败（HTTP "); ok {
		if code, ok := strings.CutSuffix(code, "）"); ok && isAllDigits(code) {
			return msg
		}
	}
	return "准备 JAR 失败，请检查网络或配置后重试"
}

func (s *shell) cancelJarAuth() {
	if s.settings.jarAuth == nil {
		return
	}
	if s.settings.jarAuth.cancel != nil {
		s.settings.jarAuth.cancel()
		s.settings.jarAuth.cancel = nil
	}
	s.settings.jarAuth = nil
}

func (s *shell) startJarPrepare(c *ui.Context, configID int64, site store.Site, checkOnly bool) {
	if jarPlatform() != "android" || !isJarSite(site) || strings.TrimSpace(site.Jar) == "" {
		return
	}
	if s.settings.jarAuth != nil && s.settings.jarAuth.trusting {
		return
	}
	s.cancelJarAuth()
	ctx, cancel := context.WithTimeout(context.Background(), jarPrepareTimeout)
	auth := &jarAuthState{
		configID:  configID,
		sitesSeq:  s.settings.sitesSeq,
		siteID:    site.ID,
		siteKey:   site.SiteKey,
		ref:       site.Jar,
		checkOnly: checkOnly,
		preparing: true,
		ctx:       ctx,
		cancel:    cancel,
	}
	s.settings.jarAuth = auth
	s.settings.notice = ""
	ref := site.Jar
	prepareFn := jarPrepareCall
	trustedFn := jarTrustedCheck
	go logging.Guard("prepareJar", func() {
		digest, err := prepareFn(s.svc, ctx, ref)
		refTrusted := err == nil && trustedFn(s.svc, ref)
		s.postUI(c, func() {
			s.finishJarPrepare(c, auth, ctx, digest, refTrusted, err)
		})
	})
}

func (s *shell) refreshCurrentJarTrust(c *ui.Context) {
	if jarPlatform() != "android" || s.settings.sitesFor == 0 {
		return
	}
	if s.settings.sitesLoading {
		s.settings.jarTrustDirty = true
		return
	}
	configID, sitesSeq := s.settings.sitesFor, s.settings.sitesSeq
	refs := uniqueJarRefs(s.settings.sites)
	if len(refs) == 0 {
		return
	}
	s.settings.jarTrustSeq++
	trustSeq := s.settings.jarTrustSeq
	trustedFn := jarTrustedCheck
	go logging.Guard("refreshJarTrust", func() {
		trusted := s.readJarTrustWith(trustedFn, refs)
		s.postUI(c, func() {
			if s.settings.sitesFor != configID || s.settings.sitesSeq != sitesSeq || s.settings.jarTrustSeq != trustSeq {
				return
			}
			s.settings.jarTrusted = trusted
		})
	})
}

func (s *shell) finishJarPrepare(c *ui.Context, auth *jarAuthState, ctx context.Context, digest string, refTrusted bool, err error) {
	s.refreshCurrentJarTrust(c)
	current := s.settings.jarAuth == auth && auth.ctx == ctx &&
		s.settings.sheet == setSheetSources && s.settings.sitesFor == auth.configID &&
		s.settings.sitesSeq == auth.sitesSeq
	if !current {
		return
	}
	if auth.cancel != nil {
		auth.cancel()
		auth.cancel = nil
	}
	auth.preparing = false
	if err != nil {
		if errors.Is(err, context.Canceled) {
			s.settings.jarAuth = nil
			return
		}
		auth.err = jarErrorText(err, jarPlatform())
		return
	}
	if refTrusted {
		s.settings.jarAuth = nil
		if auth.checkOnly {
			s.settings.notice = "JAR 包内容未变化，无需重新授权"
		} else {
			s.settings.notice = "该 JAR 包内容与已授权包一致，已生效"
		}
		return
	}
	auth.digest = digest
	auth.err = ""
}

func (s *shell) confirmJarTrust(c *ui.Context) {
	auth := s.settings.jarAuth
	if auth == nil || auth.preparing || auth.trusting || auth.digest == "" || auth.ref == "" ||
		s.settings.sheet != setSheetSources || s.settings.sitesFor != auth.configID ||
		s.settings.sitesSeq != auth.sitesSeq {
		return
	}
	auth.trusting = true
	auth.err = ""
	ref, digest := auth.ref, auth.digest
	trustFn := jarTrustCall
	go logging.Guard("trustJar", func() {
		err := trustFn(s.svc, ref, digest)
		s.postUI(c, func() {
			s.finishJarTrust(c, auth, err)
		})
	})
}

func (s *shell) finishJarTrust(c *ui.Context, auth *jarAuthState, err error) {
	s.refreshCurrentJarTrust(c)
	current := s.settings.jarAuth == auth &&
		s.settings.sheet == setSheetSources && s.settings.sitesFor == auth.configID &&
		s.settings.sitesSeq == auth.sitesSeq
	if !current {
		return
	}
	auth.trusting = false
	if err != nil {
		if errors.Is(err, jarspider.ErrUntrusted) {
			auth.digest = ""
		}
		auth.err = jarErrorText(err, jarPlatform())
		return
	}
	s.settings.jarAuth = nil
	s.settings.notice = "已信任该 JAR 包"
}

func jarBadge(supported bool) {
	fg, bg, brd := colMuted, colFlat2, colLine
	if supported {
		fg, bg, brd = colAccentLt, colAccentSft, colAccentBrd
	}
	ui.Text("JAR").Style(
		style.FontSize(10), style.FontWeight(style.Bold),
		style.TextColor(fg), style.Background(bg),
		style.BorderWidth(1), style.BorderColor(brd),
		style.Radius(6), style.Padding(1, 5), style.NoShrink(true),
	)
}

func (s *shell) jarAuthCard(configID int64, site store.Site, auth *jarAuthState) {
	ui.Column().Style(
		style.Width(style.Fill), style.Background(colFlat2),
		style.BorderWidth(1), style.BorderColor(colLine),
		style.Radius(14), style.Padding(12, 12), style.Margin(4, 4, 8, 4), style.Gap(8),
	).Children(func() {
		source := "来源：" + jarSourceSummary(auth.ref)
		switch {
		case auth.preparing:
			title := "正在下载并校验 JAR 包…"
			if auth.checkOnly {
				title = "正在检查 JAR 更新…"
			}
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(colText))
			ui.Text(source).Style(style.FontSize(12), style.TextColor(colMuted), style.MaxLines(2))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				chip("取消", false).Role(ui.RoleButton).OnClick(s.action(s.cancelJarAuth))
			})
		case auth.digest != "":
			title := "确认信任此 JAR 包"
			if auth.checkOnly {
				title = "JAR 包内容已更新，请重新确认信任"
			}
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(colText))
			ui.Text("该 JAR 为第三方可执行代码。确认后，使用同一包且已启用的站点才能运行。请核对来源与摘要：").
				Style(style.FontSize(12), style.TextColor(colMuted), style.LineHeight(1.4))
			ui.Text(source).Style(style.FontSize(12), style.TextColor(colText), style.MaxLines(2))
			ui.Column().Style(
				style.Width(style.Fill), style.Background(colFlat),
				style.BorderWidth(1), style.BorderColor(colLineSoft),
				style.Radius(8), style.Padding(8, 10), style.Gap(2),
			).Children(func() {
				ui.Text("SHA-256 摘要").Style(style.FontSize(11), style.TextColor(colMuted))
				ui.Text(formatJarDigest(auth.digest)).Style(style.FontSize(11), style.TextColor(colText), style.LineHeight(1.4))
			})
			if auth.err != "" {
				ui.Text(auth.err).Style(style.FontSize(12), style.TextColor(colAccentLt))
			}
			confirmLabel := "同意并信任"
			if auth.trusting {
				confirmLabel = "正在确认…"
			}
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
				chip(confirmLabel, true).Role(ui.RoleButton).Disabled(auth.trusting).OnClick(s.action(func() {
					s.confirmJarTrust(ui.Current())
				}))
				chip("取消", false).Role(ui.RoleButton).Disabled(auth.trusting).OnClick(s.action(s.cancelJarAuth))
			})
		case auth.err != "":
			ui.Text(auth.err).Style(style.FontSize(12), style.TextColor(colAccentLt))
			ui.Text(source).Style(style.FontSize(11), style.TextColor(colMuted), style.MaxLines(2))
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
				checkOnly := auth.checkOnly
				chip("重试", true).Role(ui.RoleButton).OnClick(s.action(func() {
					s.startJarPrepare(ui.Current(), configID, site, checkOnly)
				}))
				chip("关闭", false).Role(ui.RoleButton).OnClick(s.action(s.cancelJarAuth))
			})
		}
	})
}

func (s *shell) toggleSiteEnabled(c *ui.Context, configID, siteID int64) {
	if s.settings.sitesFor != configID || s.settings.siteWriting[siteID] {
		return
	}
	idx := -1
	for i := range s.settings.sites {
		if s.settings.sites[i].ID == siteID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	prev := s.settings.sites[idx].Enabled
	next := !prev
	seq := s.settings.sitesSeq
	s.settings.sites[idx].Enabled = next
	if s.settings.siteWriting == nil {
		s.settings.siteWriting = map[int64]bool{}
	}
	s.settings.siteWriting[siteID] = true
	writeFn := setSiteEnabledCall
	go logging.Guard("setSiteEnabled", func() {
		err := writeFn(s.svc, siteID, next)
		s.postUI(c, func() {
			delete(s.settings.siteWriting, siteID)
			if err != nil {
				if s.settings.sitesFor == configID && s.settings.sitesSeq == seq {
					for i := range s.settings.sites {
						if s.settings.sites[i].ID == siteID {
							s.settings.sites[i].Enabled = prev
							break
						}
					}
				}
				if s.settings.sheet == setSheetSources {
					s.settings.notice = "更新站点状态失败，请稍后重试"
				}
			} else {
				s.resetSearchResults()
			}
			if s.settings.sitesFor == configID && s.settings.sitesSeq != seq {
				s.loadSitesWithCtx(c, configID)
			}
		})
	})
}

func (s *shell) siteSwitchControl(configID int64, site store.Site) {
	switchControl(site.Enabled).Disabled(s.settings.siteWriting[site.ID]).OnClick(s.action(func() {
		s.toggleSiteEnabled(ui.Current(), configID, site.ID)
	}))
}

func (s *shell) sitesList(configID int64) {
	if s.settings.sitesLoading {
		ui.Text("加载中…").Style(style.FontSize(13), style.TextColor(colMuted), style.Padding(6, 4))
		return
	}
	if len(s.settings.sites) == 0 {
		ui.Text("这个配置里没有站点").Style(style.FontSize(13), style.TextColor(colMuted), style.Padding(6, 4))
		return
	}
	platform := jarPlatform()
	review := s.settings.jarGuide != nil && s.settings.jarGuide.open
	shown := map[string]bool{}
	for i := range s.settings.sites {
		site := s.settings.sites[i]
		if review {
			if !jarCanAuthorize(site) || shown[site.Jar] {
				continue
			}
			shown[site.Jar] = true
		}
		name := site.Name
		if name == "" {
			name = site.SiteKey
		}
		nameColor := colText
		if site.Missing {
			nameColor = colFaint
		}
		if !isJarSite(site) {
			ui.Row().Key(i).Style(style.Width(style.Fill), style.Padding(5, 4), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(name).Style(style.FontSize(14), style.TextColor(nameColor), style.SingleLine(true), style.MaxLines(1), style.Grow(1), style.Basis(0))
				if site.Missing {
					ui.Text("已消失").Style(style.FontSize(12), style.TextColor(colFaint), style.NoShrink(true))
				}
				s.siteSwitchControl(configID, site)
			})
			continue
		}
		android := platform == "android"
		trusted := android && s.settings.jarTrusted[site.Jar]
		auth := s.settings.jarAuth
		hasRef := strings.TrimSpace(site.Jar) != ""
		ui.Column().Key(i).Style(style.Width(style.Fill)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(6, 4), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text(name).Style(style.FontSize(14), style.TextColor(nameColor), style.SingleLine(true), style.MaxLines(1), style.Shrink(1), style.MinWidth(0))
						jarBadge(android)
					})
					switch {
					case !android:
						ui.Text(jarUnsupportedText(platform)).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
					case site.Missing:
					case !hasRef:
						ui.Text("缺少 JAR 地址，请先刷新配置").Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1))
					default:
						statusText, statusColor := "未授权", colAccentLt
						if trusted {
							statusText, statusColor = "已授权", colOK
						}
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(statusText).Style(style.FontSize(11), style.TextColor(statusColor), style.NoShrink(true))
							ui.Text(jarSourceSummary(site.Jar)).Style(style.FontSize(11), style.TextColor(colMuted), style.SingleLine(true), style.MaxLines(1), style.Grow(1), style.Basis(0), style.MinWidth(0))
						})
					}
				})
				if site.Missing {
					ui.Text("已消失").Style(style.FontSize(12), style.TextColor(colFaint), style.NoShrink(true))
				} else if android && hasRef {
					sameBusy := auth != nil && auth.ref == site.Jar && (auth.preparing || auth.trusting)
					anyTrusting := auth != nil && auth.trusting
					switch {
					case sameBusy && auth.trusting:
						chip("确认中…", false).Disabled(true)
					case sameBusy:
						chip("准备中…", false).Disabled(true)
					case trusted:
						chip("检查更新", false).Role(ui.RoleButton).Disabled(anyTrusting).OnClick(s.action(func() {
							s.startJarPrepare(ui.Current(), configID, site, true)
						}))
					default:
						chip("授权", true).Role(ui.RoleButton).Disabled(anyTrusting).OnClick(s.action(func() {
							s.startJarPrepare(ui.Current(), configID, site, false)
						}))
					}
				}
				if !review {
					s.siteSwitchControl(configID, site)
				}
			})
			if android && auth != nil && auth.configID == configID && auth.matchesSite(site) {
				s.jarAuthCard(configID, site, auth)
			}
		})
	}
}

// --- 网盘账号子页 ---

func (s *shell) panPage() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(10, 16, 4, 6), style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Text("‹").Style(style.FontSize(22), style.TextColor(colText), style.Padding(6, 8), style.NoShrink(true)).OnClick(s.action(func() {
				s.settings.panOpen = false
			}))
			ui.Text("网盘账号").Style(style.FontSize(17), style.FontWeight(style.Bold), style.TextColor(colText))
		})
		ui.Text("添加自己的网盘授权后，即可用于播放。").Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(2, 16, 8, 16))
		noticeBanner(s.credentialNotice, 0, 8)
		noticeBanner(s.settings.notice, 0, 8)
		pageScroll().TrackScroll(keepScroll(&s.panScroll)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 16, 0)).Children(func() {
				menuCard(func() {
					rows := panRowsOf(s.settings.pan)
					for i, row := range rows {
						if i > 0 {
							divider(colLineSoft)
						}
						state := s.settings.pan[i]
						ui.Row().Key(i).Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(12), style.Align(style.Center)).Children(func() {
							iconBox(20, colText, iconCloud)
							ui.Column().Style(style.Grow(1), style.Basis(0), style.Gap(2)).Children(func() {
								ui.Text(row.Label).Style(style.FontSize(15), style.TextColor(colText))
								ui.Text(row.StatusText).Style(style.FontSize(12), style.TextColor(colMuted))
							})
							chip(row.ActionText, false).Disabled(s.settings.panWrite != nil).OnClick(s.action(func() {
								if row.LoggedIn {
									s.writePanAuthorization(state, "")
								} else {
									s.settings.notice = ""
									s.settings.panSheetAt = i
									s.settings.sheet = setSheetPanLogin
								}
							}))
						})
					}
				})
			})
		})
	})
}

func (s *shell) panLoginSheet(openWebsite func(string) error) {
	c := ui.Current()
	if s.settings.panSheetAt < 0 || s.settings.panSheetAt >= len(s.settings.pan) {
		return
	}
	state := s.settings.pan[s.settings.panSheetAt]
	busy := s.settings.panWrite != nil
	label := "Cookie"
	if state.Provider == pan.ProviderAli {
		label = "刷新令牌（refresh_token）"
	}
	s.sheetShell("添加"+state.Label+"授权", s.closePanLogin, func() {
		if state.Provider == pan.ProviderQuark && quarkWebLogin != nil && !s.settings.panManual {
			ui.Text("在夸克官网登录并确认授权。小幕会在这台设备上保存登录状态，播放时会将所选文件临时转存到你的网盘。").
				Style(style.FontSize(13), style.TextColor(colMuted))
			noticeBanner(s.credentialNotice, 0, 0)
			action := "登录夸克"
			if busy {
				action = "正在等待或验证授权…"
			}
			accentButton(action).Disabled(busy).OnClick(s.action(func() {
				s.settings.panError = ""
				s.startQuarkLogin(context.Background(), func(message string) {
					if message != "" {
						s.settings.panError = message
						return
					}
					s.closePanLogin()
					s.settings.notice = "已添加" + state.Label + "授权"
				})
			}))
			ghostButton("手动填写 Cookie").Disabled(busy).OnClick(s.action(func() {
				s.settings.panManual, s.settings.panError = true, ""
			}))
			noticeBanner(s.settings.panError, 0, 0)
			return
		}
		ui.Text("请粘贴你已有的"+state.Label+label+"。在浏览器登录后，仍需返回小幕手动填写。").
			Style(style.FontSize(13), style.TextColor(colMuted))
		ghostButton("打开官方登录页").Disabled(busy).OnClick(s.action(func() {
			s.settings.panError = ""
			if err := openWebsite(state.LoginURL); err != nil {
				s.settings.panError = "无法打开登录页，请稍后重试"
			}
		}))
		fieldLabel(label)
		fieldInput(&s.settings.panCredential, label).Password(true).Label("授权凭证").Disabled(busy)
		ghostButton("从剪贴板粘贴").Disabled(busy).OnClick(s.action(func() {
			value := strings.TrimSpace(c.Clipboard().Text())
			if value == "" {
				s.settings.panError = "剪贴板中没有可粘贴的文字"
			} else {
				s.settings.panCredential, s.settings.panError = value, ""
			}
		}))
		noticeBanner(s.credentialNotice, 0, 0)
		save := "保存授权"
		if busy {
			save = "正在保存…"
		}
		accentButton(save).Disabled(busy).OnClick(s.action(func() {
			s.savePanCredential(state)
		}))
		noticeBanner(s.settings.panError, 0, 0)
	})
}

func (s *shell) closePanLogin() {
	if s.settings.panCancel != nil {
		s.settings.panCancel()
		s.settings.panCancel = nil
	}
	s.settings.sheet = setSheetNone
	s.settings.panManual = false
	s.settings.panCredential, s.settings.panError = "", ""
}

func (s *shell) savePanCredential(state app.PanProviderState) {
	value, msg := normalizeDriveCredential(state.Provider, s.settings.panCredential)
	if msg != "" {
		s.settings.panError = msg
		return
	}
	s.writePanAuthorization(state, value)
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
func (s *shell) writePanAuthorization(state app.PanProviderState, value string) {
	c := ui.Current()
	if s.settings.panWrite != nil {
		return
	}
	done := make(chan func(), 1)
	s.settings.panWrite = done
	s.settings.panError, s.settings.notice = "", ""
	ctx, cancel := context.WithCancel(context.Background())
	s.settings.panCancel = cancel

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
			c.Post(s.action(s.finishPanWrite))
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

func (s *shell) updateRow() {
	info := s.settings.update
	available := info != nil && info.HasUpdate && info.HasPackage
	status := ""
	switch {
	case s.settings.checkingUpdate:
		status = "检查中…"
	case available:
		status = "有新版 v" + info.LatestVersion
	case s.settings.checkFailed:
		status = "检查失败，重试"
	case info != nil && info.HasUpdate:
		status = "暂无适用安装包"
	case info != nil && info.LatestVersion == "":
		status = "暂无版本信息"
	case info != nil:
		status = "已是最新版本"
	}
	menuStatusRow(iconRefresh, "检查更新", status, available).Disabled(s.settings.checkingUpdate).OnClick(s.action(func() {
		s.settings.notice = ""
		if available {
			s.settings.sheet = setSheetUpdate
			return
		}
		s.startUpdateCheck(true)
	}))
}

// The first visit checks silently. A manual check can open details only
// if the user is still on the page that requested them.
func (s *shell) startUpdateCheck(manual bool) {
	if s.settings.checkingUpdate {
		return
	}
	s.settings.checkingUpdate = true
	about := s.settings.aboutOpen
	go func() {
		var info app.UpdateInfo
		var err error
		defer func() {
			s.update(func() { s.finishUpdateCheck(info, err, manual && about == s.settings.aboutOpen) })
		}()
		defer logging.Recover("startUpdateCheck", &err)
		info, err = s.svc.CheckUpdate(context.Background())
	}()
}

func (s *shell) finishUpdateCheck(info app.UpdateInfo, err error, showDetails bool) {
	s.settings.checkingUpdate = false
	s.settings.checkFailed = err != nil
	if err != nil {
		return
	}
	s.settings.update = &info
	if showDetails && info.HasUpdate && s.tab == tabSettings && s.settings.sheet == setSheetNone &&
		!s.settings.panOpen && s.media == nil && s.scan == nil {
		s.settings.sheet = setSheetUpdate
	}
}

func (s *shell) updateSheet() {
	info := s.settings.update
	if info == nil {
		return
	}
	inApp := canInstallInApp() && app.DirectAPK(info.DownloadURL)
	s.sheetShell("发现新版本", s.dismissUpdateSheet, func() {
		ui.Text("小幕 v"+info.LatestVersion+" 已发布（当前 v"+appVersion+"）").
			Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(colText))
		if notes := strings.TrimSpace(info.Notes); notes != "" {
			ui.Text(truncateRunes(notes, 600)).Style(style.FontSize(13), style.TextColor(colMuted), style.LineHeight(1.6))
		}
		accentButton(s.updateActionLabel(info)).OnClick(s.action(func() {
			if s.settings.updateCtx == nil {
				s.startUpdateDownload(info, inApp)
			}
		}))
		if s.settings.notice != "" {
			ui.Text(s.settings.notice).Style(style.FontSize(13), style.TextColor(colAccentLt), style.LineHeight(1.5))
		}
		ui.Text(updateHintFor(info, inApp, runtime.GOOS)).Style(style.FontSize(12), style.TextColor(colMuted), style.LineHeight(1.5))
	})
}

func updateHintFor(info *app.UpdateInfo, inApp bool, goos string) string {
	if info == nil || !info.HasPackage {
		return "这个版本暂未提供适用于本机的安装包。"
	}
	if inApp {
		return "下载完成后会打开系统安装，确认后覆盖当前版本。第一次需要允许小幕安装应用。"
	}
	if goos == "ios" {
		if app.DirectIPA(info.DownloadURL) {
			return "将在浏览器下载未签名 .ipa 文件，下载后需重新自签才能安装。"
		}
		return "请在发布页的附件中查找 .ipa 文件，下载后需重新自签才能安装。"
	}
	return "下载后按系统提示安装。"
}

func (s *shell) updateActionLabel(info *app.UpdateInfo) string {
	return s.updateActionLabelFor(info, runtime.GOOS)
}

func (s *shell) updateActionLabelFor(info *app.UpdateInfo, goos string) string {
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
	if goos == "ios" {
		if info != nil && app.DirectIPA(info.DownloadURL) {
			return "下载 IPA（需自签）"
		}
		return "查看发布页"
	}
	if info != nil && info.DownloadURL == info.ReleaseURL {
		return "查看发布页"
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

// On iOS, only a verified direct IPA link is opened directly; everything else
// (including release pages or APK links) falls back to the release page.
func externalUpdateURL(info *app.UpdateInfo, goos string) string {
	if info == nil {
		return ""
	}
	if goos == "ios" {
		if app.DirectIPA(info.DownloadURL) {
			return info.DownloadURL
		}
		return info.ReleaseURL
	}
	return info.DownloadURL
}

func (s *shell) startUpdateDownload(info *app.UpdateInfo, inApp bool) {
	if info == nil || s.settings.updateCtx != nil {
		return
	}
	if !inApp {
		s.dismissUpdateSheet()
		if err := mygo.Shell.OpenExternal(externalUpdateURL(info, runtime.GOOS)); err != nil {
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

func (s *shell) playbackSheet() {
	s.sheetShell("播放与弹幕设置", func() { s.settings.sheet = setSheetNone }, func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			fieldLabel("弹幕密度")
			value := ui.NewSignal(s.settings.danmakuDensity)
			ui.Slider(value, 0, 100).OnChange(func() {
				s.settings.danmakuDensity = value.Peek()
				s.saveSetting(app.SettingDanmakuDensity, densityValueFromPct(s.settings.danmakuDensity))
			})
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			fieldLabel("弹幕字号")
			value := ui.NewSignal(s.settings.danmakuSize)
			ui.Slider(value, 14, 36).OnChange(func() {
				s.settings.danmakuSize = value.Peek()
				s.saveSetting(app.SettingDanmakuSize, s.settings.danmakuSize)
			})
		})
		s.switchOptRow("弹幕防挡字幕", &s.settings.danmakuProtect, func(on bool) {
			s.saveSetting(app.SettingDanmakuProtectSubtitle, on)
		})
		s.switchOptRow("自动下一集", &s.settings.autoNext, func(on bool) {
			s.saveSetting(settingAutoNext, on)
		})
		s.switchOptRow("播放失败自动换源", &s.settings.autoFailover, func(on bool) {
			s.saveSetting(app.SettingAutoFailover, on)
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(8, 0, 4, 0)).Children(func() {
			fieldLabel("起播超时阈值（超时自动换源）")
			curTimeout := app.NormalizeStartupTimeoutSec(s.settings.startupTimeoutSec)
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
				for _, sec := range startupTimeoutOptions {
					sec := sec
					chip(fmt.Sprintf("%d秒", sec), curTimeout == sec).OnClick(s.action(func() {
						if s.settings.startupTimeoutSec != sec {
							s.settings.startupTimeoutSec = sec
							s.saveSetting(app.SettingStartupTimeoutSec, sec)
						}
					}))
				}
			})
		})
		s.switchOptRow("智能去广", &s.settings.smartAds, func(on bool) {
			if err := s.svc.SetSetting(app.SettingSmartAds, on); err != nil {
				s.settings.smartAds = !on
				s.settings.notice = "智能去广设置保存失败"
			}
		})
		s.switchOptRow("自动跳过片头片尾", &s.settings.skipIntroOutro, func(on bool) {
			s.saveSetting(app.SettingSkipIntroOutro, on)
		})
		// 网盘画质偏好 is an implementation addition (not in the
		// prototype sheet), kept at the end.
		ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(10, 0, 0, 0)).Children(func() {
			fieldLabel("网盘画质偏好")
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
				for i, label := range qualityLabels {
					chip(label, s.settings.quality == i).OnClick(s.action(func() {
						if s.settings.quality != i {
							s.settings.quality = i
							s.saveSetting(app.SettingPlaybackQuality, qualityValues[i])
						}
					}))
				}
			})
		})
	})
}

func (s *shell) disclaimerBlock() {
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(32, 20, 0, 20), style.Gap(12)).Children(func() {
		ui.Text("免责声明").Style(style.FontSize(20), style.FontWeight(style.Bold), style.TextColor(colText))
		ui.Text(disclaimerText).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(21), style.TextColor(colMuted), style.TextAlign(style.Center))
		ui.Text(disclaimerPrivacy).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(21), style.TextColor(colMuted), style.TextAlign(style.Center))
	})
}
