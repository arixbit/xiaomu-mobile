// 小幕移动版（Xiaomu Mobile）骨架入口。
//
// 阶段 0 验证中：这里只有一个占位窗口，用来确认 MyGo 移动端构建链路。
// 功能按方案分期实现，见 docs/phase0.md 与仓库 AGENTS.md。
package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func view(c *ui.Context) {
	ui.Column(c).Fill().Children(func() {
		ui.Text(c, "小幕移动版 · 阶段 0 验证中").FontSize(20).Bold().Padding(16, 16, 4, 16)
		ui.Text(c, "骨架占位，功能未开始。").PaddingX(16)
	})
}

func main() {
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
