// The settings page （设置）: brand block, 源管理 (config import /
// switch / refresh / delete, per-site enable), 网盘账号 login rows,
// 播放与弹幕 settings, 检查更新 / 关于小幕, and the disclaimer block
// at the bottom — wired to app.Service with async loads. Pan login
// opens the provider's official page in the system browser for now;
// capturing the credential in an in-app WebView is a later task
// (the row states and logout are live). v1 cuts stay out: no
// backup/restore, no playback history page, no media library, no
// log export, no Emby entry.
package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// appVersion mirrors mygo.json's version (the build manifest is the
// source of truth; keep the two in step).
const appVersion = "0.0.1"

// disclaimerText is YiYi's finalized wording (2026-12-04), verbatim.
const disclaimerText = "小幕只是播放器。它不提供、不收录、不分发任何影视内容。配置和规则由使用者自己提供，使用后果也由使用者自己承担。"

type settingsState struct {
	started bool
	loading bool
	err     string

	configs       []configRow
	importURL     string
	importing     bool
	sitesFor      int64 // expanded config id; 0 = none
	sites         []store.Site
	sitesLoading  bool
	confirmDelete int64 // config id armed for delete; 0 = none

	pan []app.PanProviderState

	danmakuOn      bool
	danmakuSize    float64
	danmakuOpacity float64
	danmakuDensity int
	danmakuProtect bool
	quality        int

	aboutOpen bool
	notice    string
}

func (s *shell) loadSettings() {
	s.settings.loading = true
	s.settings.err = ""
	go func() {
		configs, err := s.svc.Configs()
		panStates := s.svc.PanProviders()
		var danmakuOn, protect bool
		size, opacity := danmakuDefaultSize, danmakuDefaultOpacity
		density, quality := "", ""
		if s.svc != nil {
			_, _ = s.svc.GetSetting(app.SettingDanmakuEnabled, &danmakuOn)
			_, _ = s.svc.GetSetting(app.SettingDanmakuProtectSubtitle, &protect)
			_, _ = s.svc.GetSetting(app.SettingDanmakuSize, &size)
			_, _ = s.svc.GetSetting(app.SettingDanmakuOpacity, &opacity)
			_, _ = s.svc.GetSetting(app.SettingDanmakuDensity, &density)
			_, _ = s.svc.GetSetting(app.SettingPlaybackQuality, &quality)
		}
		s.update(func() {
			s.settings.loading = false
			if err != nil {
				s.settings.err = "配置列表没读出来，稍后再试"
			} else {
				s.settings.configs = configRowsOf(configs)
			}
			s.settings.pan = panStates
			s.settings.danmakuOn = danmakuOn
			s.settings.danmakuProtect = protect
			s.settings.danmakuSize = size
			s.settings.danmakuOpacity = opacity
			s.settings.danmakuDensity = danmakuDensityIndex(density)
			s.settings.quality = qualityIndex(quality)
		})
	}()
}

func (s *shell) reloadConfigs() {
	go func() {
		configs, err := s.svc.Configs()
		s.update(func() {
			if err == nil {
				s.settings.configs = configRowsOf(configs)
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

// invalidateData refreshes the pages whose data depends on the
// current config after a settings change: home's continue-watching
// strip reloads now, the live page reloads on next visit.
func (s *shell) invalidateData() {
	s.loadContinueWatching()
	s.live.started = false
}

func (s *shell) settingsView(c *ui.Context) {
	if !s.settings.started {
		s.settings.started = true
		s.loadSettings()
	}
	top, _, _, _ := c.SafeArea()
	ui.Column(c).Fill().Children(func() {
		if s.settings.notice != "" {
			ui.Text(c, s.settings.notice).FontSize(13).TextColor(colAccentLt).
				Background(colAccentSft).Radius(8).Padding(8, 12).Margin(top+8, 16, 0, 16)
		}
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 24, 0).Children(func() {
				s.brandBlock(c, top)
				if s.settings.loading && len(s.settings.configs) == 0 {
					ui.Text(c, "加载中…").FontSize(14).TextColor(colMuted).Padding(16, 16)
				} else {
					s.sourceSection(c)
					s.panSection(c)
					s.playbackSection(c)
					s.aboutSection(c)
					s.disclaimerBlock(c)
				}
			})
		})
	})
}

func (s *shell) brandBlock(c *ui.Context, top float32) {
	ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(top+24, 16, 8, 16).Gap(8).Children(func() {
		if src := logoImage(); src != nil {
			ui.Image(c, src).Size(64, 64).Radius(14)
		}
		ui.Text(c, "小幕").FontSize(22).Bold().TextColor(colText)
	})
}

// --- 源管理 ---

func (s *shell) sourceSection(c *ui.Context) {
	sectionTitle(c, "源管理")
	if s.settings.err != "" {
		ui.Column(c).Padding(8, 16).Gap(10).Children(func() {
			ui.Text(c, s.settings.err).FontSize(14).TextColor(colMuted)
			if ui.Button(c, "重试").Clicked() {
				s.loadSettings()
			}
		})
	}
	// Import: paste a config address, submit imports and makes it
	// current (the desktop's single-config habit; other configs stay).
	ui.Row(c).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		in := ui.TextInput(c, &s.settings.importURL).Label("配置地址").
			Placeholder("粘贴配置地址…").
			Keyboard(ui.KeyboardURL).ReturnKey(ui.ReturnGo).
			Background(colGlassSearch).Radius(10).Grow(1).Basis(0)
		label := "导入"
		if s.settings.importing {
			label = "导入中…"
		}
		if ui.Button(c, label).Clicked() || in.Submitted() {
			s.startImport()
		}
	})
	if len(s.settings.configs) == 0 && s.settings.err == "" {
		ui.Text(c, "还没导入配置，粘贴地址导入后就能搜了").FontSize(14).TextColor(colMuted).Padding(8, 16)
	}
	for i, row := range s.settings.configs {
		s.configRowView(c.Key(i), row)
	}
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
			s.settings.notice = "导入成功，已设为当前配置"
			s.reloadConfigs()
			s.invalidateData()
		})
	}()
}

func (s *shell) configRowView(c *ui.Context, row configRow) {
	ui.Column(c).FillWidth().Padding(8, 16).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, row.Name).FontSize(15).TextColor(colText).SingleLine().MaxLines(1).Grow(1).Basis(0)
			if row.IsCurrent {
				ui.Text(c, "当前").FontSize(12).Bold().TextColor(colAccentLt).
					Background(colAccentSft).Radius(6).Padding(2, 8).Shrink(0)
			}
		})
		if row.LastError != "" {
			ui.Text(c, "上次刷新失败："+row.LastError).FontSize(12).TextColor(colAccentLt).MaxLines(2)
		}
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			if !row.IsCurrent {
				if ui.Button(c, "设为当前").Clicked() {
					s.switchConfig(row.ID)
				}
			}
			if ui.Button(c, "刷新").Clicked() {
				s.refreshConfig(row.ID)
			}
			deleteLabel := "删除"
			if s.settings.confirmDelete == row.ID {
				deleteLabel = "再点一次删除"
			}
			if ui.Button(c, deleteLabel).Clicked() {
				s.deleteConfig(row.ID)
			}
			sitesLabel := "站点 ›"
			if s.settings.sitesFor == row.ID {
				sitesLabel = "站点 ⌄"
			}
			if ui.Button(c, sitesLabel).Clicked() {
				s.toggleSites(row.ID)
			}
		})
		if s.settings.sitesFor == row.ID {
			s.sitesList(c, row.ID)
		}
	})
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
			s.invalidateData()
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
			s.invalidateData()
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
			s.invalidateData()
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
			sw := mobile.Switch(c, &site.Enabled)
			if sw.Changed() {
				id, enabled := site.ID, site.Enabled
				go func() { _ = s.svc.SetSiteEnabled(id, enabled) }()
			}
		})
	}
}

// --- 网盘账号 ---

func (s *shell) panSection(c *ui.Context) {
	sectionTitle(c, "网盘账号")
	ui.Text(c, "登录后可播放对应网盘里的视频，授权只保存在本机。").FontSize(12).TextColor(colMuted).Padding(0, 16, 4, 16)
	rows := panRowsOf(s.settings.pan)
	for i, row := range rows {
		state := s.settings.pan[i]
		ui.Row(c.Key(i)).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Text(c, row.Label).FontSize(15).TextColor(colText)
				ui.Text(c, row.StatusText).FontSize(12).TextColor(colMuted)
			})
			if ui.Button(c, row.ActionText).Clicked() {
				if row.LoggedIn {
					s.panLogout(state)
				} else {
					s.panLogin(state)
				}
			}
		})
	}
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

// --- 播放与弹幕 ---

func (s *shell) playbackSection(c *ui.Context) {
	sectionTitle(c, "播放与弹幕")

	s.switchRow(c, "弹幕", &s.settings.danmakuOn, func(on bool) {
		s.saveSetting(app.SettingDanmakuEnabled, on)
	})
	s.switchRow(c, "弹幕防挡字幕", &s.settings.danmakuProtect, func(on bool) {
		s.saveSetting(app.SettingDanmakuProtectSubtitle, on)
	})

	ui.Column(c).FillWidth().Padding(8, 16).Gap(6).Children(func() {
		ui.Text(c, "弹幕密度").FontSize(14).TextColor(colText)
		seg := ui.Segmented(c, &s.settings.danmakuDensity, danmakuDensityLabels...)
		if seg.Changed() {
			s.saveSetting(app.SettingDanmakuDensity, danmakuDensityValues[s.settings.danmakuDensity])
		}
	})
	ui.Column(c).FillWidth().Padding(8, 16).Gap(6).Children(func() {
		ui.Text(c, "弹幕字号").FontSize(14).TextColor(colText)
		sl := ui.Slider(c, &s.settings.danmakuSize, 14, 36)
		if sl.Changed() {
			s.saveSetting(app.SettingDanmakuSize, s.settings.danmakuSize)
		}
	})
	ui.Column(c).FillWidth().Padding(8, 16).Gap(6).Children(func() {
		ui.Text(c, "弹幕不透明度").FontSize(14).TextColor(colText)
		sl := ui.Slider(c, &s.settings.danmakuOpacity, 0.1, 1)
		if sl.Changed() {
			s.saveSetting(app.SettingDanmakuOpacity, s.settings.danmakuOpacity)
		}
	})
	ui.Column(c).FillWidth().Padding(8, 16).Gap(6).Children(func() {
		ui.Text(c, "网盘画质偏好").FontSize(14).TextColor(colText)
		seg := ui.Segmented(c, &s.settings.quality, qualityLabels...)
		if seg.Changed() {
			s.saveSetting(app.SettingPlaybackQuality, qualityValues[s.settings.quality])
		}
	})
}

func (s *shell) switchRow(c *ui.Context, label string, on *bool, save func(bool)) {
	ui.Row(c).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(15).TextColor(colText).Grow(1).Basis(0)
		sw := mobile.Switch(c, on)
		if sw.Changed() {
			save(*on)
		}
	})
}

// --- 检查更新 / 关于 / 免责声明 ---

func (s *shell) aboutSection(c *ui.Context) {
	sectionTitle(c, "其他")
	if row := menuRow(c, "检查更新"); row.Clicked() {
		s.settings.notice = "检查更新还没接，下一步接"
	}
	if row := menuRow(c, "关于小幕"); row.Clicked() {
		s.settings.aboutOpen = !s.settings.aboutOpen
	}
	if s.settings.aboutOpen {
		ui.Column(c).FillWidth().Padding(8, 16).Gap(6).Children(func() {
			ui.Text(c, "小幕 v"+appVersion).FontSize(15).Bold().TextColor(colText)
			ui.Text(c, "开源免费的手机播放器，数据只存在这台手机上。").FontSize(13).TextColor(colMuted)
		})
	}
}

func menuRow(c *ui.Context, label string) ui.Element {
	row := ui.Row(c).FillWidth().Padding(10, 16).AlignItems(ui.Center)
	row.Children(func() {
		ui.Text(c, label).FontSize(15).TextColor(colText).Grow(1).Basis(0)
		ui.Text(c, "›").FontSize(16).TextColor(colFaint).Shrink(0)
	})
	return row
}

func (s *shell) disclaimerBlock(c *ui.Context) {
	ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(28, 20, 8, 20).Gap(10).Children(func() {
		ui.Text(c, "免责声明").FontSize(18).Bold().TextColor(colText)
		ui.Text(c, disclaimerText).FontSize(12).TextColor(colMuted)
	})
}
