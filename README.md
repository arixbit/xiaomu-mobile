# 小幕移动版（Xiaomu Mobile）

小幕的手机版，用 [MyGo](https://mygo.run) 移动端写，和桌面版
[xiaomu-desktop](https://github.com/arixbit/xiaomu-desktop) 是姊妹项目：
核心逻辑（源解析、本地代理、弹幕等）从桌面版移植，手机界面按已定稿的
交互原型新写。两个仓库独立演进、各自发版。

小幕只是播放器。它不提供、不收录、不分发任何影视内容。配置和规则由
使用者自己提供，使用后果也由使用者自己承担。

## 分发口径

不上任何应用商店，不交 Apple 开发者年费：

- **Android**：GitHub Releases 直发 APK，用户自己装。
- **iOS**：发未签名 IPA，用户用自己的免费 Apple ID 自签安装
  （SideStore / AltStore / Sideloadly，免费签名 7 天过期）。

## 当前状态

Android 测试版支持导入自备配置、搜索与播放、选集、续播和弹幕。
安装需要支持 ARM64 的 Android 8.0 或以上设备。到 [GitHub Releases](https://github.com/arixbit/xiaomu-mobile/releases)
下载 APK，打开后按系统提示安装。后续可在「设置 → 检查更新」找到新包。
本轮测试从 `v0.0.2` 起使用固定签名。
iOS 安装请等待真机自签包，当前进度见 [验证记录](docs/phase0.md)。

已定方向（细节见 AGENTS.md）：

- Android 版必须支持 jar 蜘蛛（Kotlin DexClassLoader 桥），iOS 物理上
  跑不了 dex，明确不支持。
- JS 蜘蛛（drpy2）引擎尽力而为，开发时验证。
- 第一版不做 Emby、不做备份/恢复入口、不做导出日志入口
  （数据格式与本地日志保留）。

## 构建（开发用）

需要 Go 与 mygo CLI：

```sh
go install github.com/egoist/mygo/cmd/mygo@latest
mygo doctor            # 查本机构建环境
sh scripts/mygo-android.sh dev -platform android   # 安卓真机/模拟器（需 Android SDK）
mygo dev -platform ios       # iOS 模拟器（需 Mac + Xcode）
sh scripts/mygo-android.sh build -platform android # 出 APK/AAB 到 dist/
mygo build -platform ios     # 出 IPA 到 dist/（需 Mac + Xcode）
```

Android 构建入口给固定版本的 MyGo 应用本地补丁，包含播放代理的 HTTP 放行、原生窗口背景色，以及降低滚动卡顿的 OpenGL ES 着色路径。

桌面 GOOS 下 `go build ./...` 可做编译检查。

## 许可证

MIT，见 [LICENSE](LICENSE)。
