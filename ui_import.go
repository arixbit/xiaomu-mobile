package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/importer"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

type localImportState struct {
	doc      *config.Config
	cancel   context.CancelFunc
	progress importer.Progress
}

func (s *shell) closeImport() {
	if local := s.settings.localImport; local != nil {
		if local.cancel != nil {
			local.cancel()
			return // wait for the last committed count
		}
		s.settings.localImport = nil
	}
	if s.settings.importCancel != nil {
		s.settings.importSeq++
		s.settings.importCancel()
		s.settings.importCancel = nil
		s.settings.importing = false
	}
	s.settings.sheet = setSheetNone
}

func (s *shell) pickLocalConfig() {
	if s.settings.importing || s.settings.localImport != nil {
		return
	}
	local := &localImportState{}
	s.settings.localImport = local
	s.settings.notice = ""
	go logging.Guard("pickLocalConfig", func() {
		doc, err := chooseLocalConfig()
		s.update(func() {
			if s.settings.localImport != local {
				return
			}
			if doc == nil {
				s.settings.localImport = nil
				if err != nil {
					s.settings.notice = err.Error()
				}
				return
			}
			local.doc = doc
		})
	})
}

func chooseLocalConfig() (doc *config.Config, err error) {
	defer logging.Recover("chooseLocalConfig", &err)
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "选择影视配置",
		Filters: []mygo.FileFilter{{Name: "JSON 配置", Extensions: []string{"json"}}},
	})
	if err != nil {
		return nil, errors.New("无法打开文件，请重新选择")
	}
	if len(paths) == 0 {
		return nil, nil
	}
	return config.ReadLocal(paths[0])
}

func (s *shell) localImportSheet(local *localImportState) {
	s.sheetShell("本地文件导入", s.closeImport, func() {
		doc := local.doc
		if doc == nil {
			fieldLabel("正在打开文件…")
			return
		}
		ui.Text(doc.Line).Style(style.FontSize(15), style.TextColor(colText), style.MaxLines(2))
		if local.cancel != nil {
			p := local.progress
			fieldLabel(fmt.Sprintf("正在导入 %d / %d", p.Done(), p.Total))
			fieldLabel(importCounts(p))
			ghostButton("停止导入，保留已添加的配置").OnClick(s.action(s.closeImport))
			return
		}
		if len(doc.Lines) > 0 {
			fieldLabel(fmt.Sprintf("共 %d 条线路，将联网读取配置并跳过重复地址。", len(doc.Lines)))
		} else {
			fieldLabel(fmt.Sprintf("共 %d 个影视站点，作为一份本地配置保存。", len(doc.Sites)))
		}
		fieldLabel("配置可能运行 JS 或 JAR 代码，请只导入信任的文件。")
		accentButton("确认导入").OnClick(s.action(func() { s.startLocalImport(local) }))
		ghostButton("返回").OnClick(s.action(func() { s.settings.localImport = nil }))
	})
}

func importCounts(p importer.Progress) string {
	return fmt.Sprintf("成功 %d · 失败 %d · 重复 %d", p.Added, p.Failed, p.Duplicate)
}

func (s *shell) startLocalImport(local *localImportState) {
	if s.settings.localImport != local || local.cancel != nil {
		return
	}
	s.cancelJarAuth()
	ctx, cancel := context.WithCancel(context.Background())
	local.cancel = cancel
	local.progress.Total = max(1, len(local.doc.Lines))
	go func() {
		defer cancel()
		var p importer.Progress
		var err error
		defer func() {
			s.update(func() {
				s.settings.localImport = nil
				s.settings.sheet = setSheetSources
				if p.Added > 0 && jarPlatform() == "android" {
					s.settings.jarGuide = &importJarGuide{}
				}
				s.reloadAfterImport(nil)
				s.settings.notice = localImportResult(p, err)
			})
		}()
		defer logging.Recover("importLocalConfig", &err)
		p, err = s.svc.ImportLocalConfig(ctx, local.doc, func(progress importer.Progress) {
			p = progress
			s.update(func() { local.progress = progress })
		})
	}()
}

func localImportResult(p importer.Progress, err error) string {
	counts := importCounts(p)
	switch {
	case errors.Is(err, context.Canceled):
		return "已停止，" + counts
	case errors.Is(err, context.DeadlineExceeded):
		return "导入超时，" + counts
	case err != nil:
		return "保存配置出错，" + counts
	default:
		return counts
	}
}

// Only inspect newly imported sites during the existing background count pass.
// Opening the guide does not download a JAR or change the active config.
type importJarGuide struct {
	pending map[int64]bool
	open    bool
}

func jarCanAuthorize(site store.Site) bool {
	return isJarSite(site) && site.Enabled && !site.Missing && strings.TrimSpace(site.Jar) != ""
}

func (s *shell) pendingJarCheck(previous []configRow, pending map[int64]bool) func(int64, []store.Site) {
	existing := make(map[int64]bool, len(previous))
	for _, row := range previous {
		existing[row.ID] = true
	}
	trusted := map[string]bool{}
	return func(id int64, sites []store.Site) {
		if existing[id] {
			return
		}
		for _, site := range sites {
			if !jarCanAuthorize(site) {
				continue
			}
			if _, ok := trusted[site.Jar]; !ok {
				trusted[site.Jar] = jarTrustedCheck(s.svc, site.Jar)
			}
			if !trusted[site.Jar] {
				pending[id] = true
				return
			}
		}
	}
}

func (s *shell) importJarPrompt(g *importJarGuide) {
	ui.Text("部分影视源需要第三方 JAR 插件。可稍后授权，其他站点不受影响。").Style(style.FontSize(13), style.TextColor(colText))
	ui.Row().Style(style.Gap(12)).Children(func() {
		chip("前往授权", true).Role(ui.RoleButton).OnClick(s.action(func() {
			g.open = true
			for _, row := range s.settings.configs {
				if g.pending[row.ID] {
					s.settings.sitesFor = row.ID
					s.loadSitesWithCtx(ui.Current(), row.ID)
					break
				}
			}
		}))
		chip("暂不授权", false).Role(ui.RoleButton).OnClick(s.action(func() { s.settings.jarGuide = nil }))
	})
}

func (s *shell) importJarSites(g *importJarGuide) {
	chip("返回全部配置", false).Role(ui.RoleButton).OnClick(s.action(s.closeJarGuide))
	fieldLabel("按配置查看插件。同一插件只需授权一次，请先核对来源。")
	for _, row := range s.settings.configs {
		if !g.pending[row.ID] {
			continue
		}
		open := s.settings.sitesFor == row.ID
		label := "展开 ›"
		if open {
			label = "收起 ⌄"
		}
		optRow(row.Name, label, false).OnClick(s.action(func() {
			s.toggleSitesWithCtx(ui.Current(), row.ID)
		}))
		if open {
			s.sitesList(row.ID)
		}
	}
}

func (s *shell) closeJarGuide() {
	if id := s.settings.sitesFor; id != 0 {
		s.toggleSites(id)
	}
	s.settings.jarGuide = nil
}
