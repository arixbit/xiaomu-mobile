// 小幕移动版（Xiaomu Mobile）入口。
//
// 启动接线在 internal/app.Bootstrap：私有目录 → 日志 → 数据层 →
// 播放服务。UI 仍是占位窗口，页面按方案分期实现，见 docs/phase0.md
// 与仓库 AGENTS.md。
package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

// application holds the wired services for the UI layer (later tasks).
var application *app.App

func view(c *ui.Context) {
	ui.Column(c).Fill().Children(func() {
		ui.Text(c, "小幕移动版 · 阶段 0 验证中").FontSize(20).Bold().Padding(16, 16, 4, 16)
		ui.Text(c, "骨架占位，功能未开始。").PaddingX(16)
	})
}

func main() {
	defer logging.Crash()

	// PathUserData is the app-private data directory (created on
	// first use): on Android the host sets HOME/XDG_CONFIG_HOME to
	// the app's filesDir, on iOS it resolves inside the app
	// container. If it cannot be resolved, Bootstrap falls back to
	// a temp directory instead of failing the launch.
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		dir = ""
	}
	a, err := app.Bootstrap(dir)
	if err != nil {
		log.Fatal(err)
	}
	application = a
	// OnQuit runs after the event loop stops; Close is idempotent,
	// so the deferred call only covers exits that skip OnQuit.
	defer a.Close()
	mygo.App.OnQuit(func() { a.Close() })

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:   "小幕",
			Width:   420,
			Height:  800,
			Content: ui.View(view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
