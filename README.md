<p align="center">
  <img src="resources/icon.png" width="96" alt="小幕图标">
</p>

<h1 align="center">小幕移动版 Xiaomu&nbsp;Mobile</h1>

<p align="center">
  Android、iPhone 和 iPad 上的开源播放器<br>
  搜片 · 追剧 · 多平台弹幕 · 直播 · 媒体库
</p>

<p align="center">
  <a href="https://github.com/arixbit/xiaomu-mobile/releases"><img src="https://img.shields.io/github/v/release/arixbit/xiaomu-mobile?include_prereleases" alt="最新测试版"></a>
  <img src="https://img.shields.io/badge/Android-8.0%2B%20ARM64-3DDC84?logo=android&amp;logoColor=white" alt="Android 8.0+ ARM64">
  <a href="docs/ios-sideload.md"><img src="https://img.shields.io/badge/iOS-self--signing-555555?logo=apple" alt="iOS 自签指南"></a>
  <a href="https://github.com/arixbit/xiaomu-mobile/actions/workflows/ci.yml"><img src="https://github.com/arixbit/xiaomu-mobile/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI 状态"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/arixbit/xiaomu-mobile" alt="开源协议"></a>
</p>

<p align="center">
  <a href="#下载与安装">下载与安装</a> ·
  <a href="#快速上手">快速上手</a> ·
  <a href="#更多截图">更多截图</a> ·
  <a href="https://github.com/arixbit/xiaomu-desktop">桌面版</a>
</p>

<table>
  <tr><th>首页</th><th>片库</th><th>影片详情</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/home-continue.webp?raw=true"><img src="docs/screenshots/home-continue.webp" width="100%" alt="首页显示续播进度、实时热门和底栏右侧的搜索按钮"></a></td>
    <td width="33%"><a href="docs/screenshots/library-variety.webp?raw=true"><img src="docs/screenshots/library-variety.webp" width="100%" alt="片库上方是追剧进度，下方是豆瓣综艺榜单"></a></td>
    <td width="33%"><a href="docs/screenshots/detail.webp?raw=true"><img src="docs/screenshots/detail.webp" width="100%" alt="详情页展示海报、继续播放按钮、剧情简介和分集"></a></td>
  </tr>
</table>

**小幕不内置片源或默认配置。** 导入自己的 TVBox 配置、IPTV 频道表，或连接 Emby / Jellyfin 媒体库，即可开始播放。

> **小幕桌面版** · macOS / Windows / Linux
>
> 和移动版一样，桌面版也能跨站搜片、选集和看弹幕。在电脑上还可以播放本地视频、加载外挂字幕、切换音轨，或直接浏览 SMB 和 WebDAV 共享目录。
>
> [桌面版仓库](https://github.com/arixbit/xiaomu-desktop) · [下载桌面版](https://github.com/arixbit/xiaomu-desktop/releases/latest)

## 核心功能

- **跨站搜索**　输入一次片名就能搜索多个站点。可以合并同名结果，也可以按来源分组查看。
- **追剧与续播**　从首页热门和片库榜单挑片，点星标加入「我的追剧」。下次点首页「继续观看」就能接着看。
- **播放中换源**　不退出播放器就能切换线路和来源。可设置起播超时时间，播放失败时自动尝试其他线路或来源。
- **多平台弹幕**　按片名和集数匹配，比较不同来源的弹幕数量。选定来源后，换集时自动查找对应分集。
- **IPTV 直播**　按分组浏览频道、搜台名、收藏常看的频道。多份频道表可以分别启用或停用。
- **私人媒体库（开发版）**　按 Emby 或 Jellyfin 的分类浏览电影和剧集。支持直接播放，暂不支持服务端转码。

## 横竖屏播放

竖屏时，在画面下方选集、换源或调倍速。横屏时，点「选集」打开右侧面板，视频在左侧继续播放。每部剧都可以单独设置片头和片尾时长，连播时自动跳过。

[![横屏播放时左侧保留画面和进度条，右侧选集面板高亮第 8 集](docs/screenshots/episodes-landscape.webp)](docs/screenshots/episodes-landscape.webp?raw=true)

<details>
<summary>播放手势与画中画</summary>

- **调整进度**　左右拖动预览目标时间，松手跳转。长按右侧临时以 2 倍速播放，长按左侧连续回退。
- **亮度和音量**　在画面左侧上下滑动调亮度，右侧上下滑动调音量。
- **横屏控制**　可快进或快退 10 秒，也可以锁定控件，避免误触。
- **画中画**　播放时切到桌面或其他应用，系统允许时会自动进入小窗。关闭小窗或无法进入时，后台播放会暂停。点返回退出播放页会停止播放。

</details>

## 多平台弹幕

片源没有自带弹幕时，小幕会尝试自动匹配。也可以在竖屏画面下方点「弹幕」，或在横屏点「⋯ → 弹幕」手动搜索。下图中，《三国演义》第 1 集匹配到了腾讯视频、爱奇艺、优酷和哔哩哔哩四个来源。

[![《三国演义》第 1 集横屏实拍，左侧弹幕随画面滚动，右侧列出四个平台的弹幕数量和切换按钮](docs/screenshots/danmaku-landscape.webp)](docs/screenshots/danmaku-landscape.webp?raw=true)

点「使用」就能切换来源。同一次播放中，手动换集或自动连播都会优先匹配选定的平台。弹幕太密时可以调低密度、缩小字号或降低不透明度。开启「防挡字幕」可以给画面底部留出空间，弹幕快了或慢了则可调整「延迟偏移」。

## 下载与安装

移动版免费提供 Android APK 和未签名的 iOS IPA，手机和平板都可以安装。

### Android

安卓版本需要 Android 8.0 或以上版本和 ARM64 设备。

1. 到 [GitHub Releases](https://github.com/arixbit/xiaomu-mobile/releases) 下载 APK。发布页附有 `SHA256SUMS` 校验文件。
2. 在手机上打开 APK，按系统提示安装。如果系统询问，允许当前浏览器或文件管理器安装此来源的应用。
3. 之后在「设置 → 检查更新」里下载新版本，按系统提示覆盖安装。第一次需要允许小幕安装应用。

安卓版本通过 GitHub 直发 APK。自 `v0.0.2` 起，发布包使用固定签名，以支持后续覆盖升级。

### iPhone 与 iPad

小幕不走 App Store，需要用自己的免费 Apple 账号签名安装，普通用户无需编译。推荐用 AltStore 或 SideStore 添加小幕的源地址，之后安装和更新都在里面完成，不用每次下载 IPA：

```
https://ai.arixbit.me/xiaomu/altstore.json
```

也可以到 [GitHub Releases](https://github.com/arixbit/xiaomu-mobile/releases) 展开所选版本的 **Assets（附件）**，下载 `xiaomu-<版本>.ipa`，用 Mac 或 Windows 电脑上的 Sideloadly 签名安装。如果附件加载完整后没有这个文件，该版本就没有公开的 iPhone / iPad 安装包。签名有效期为 7 天，请在到期前续签。详见 [首次安装、更新和免电脑方案的限制](docs/ios-sideload.md)。小幕真机安装、播放与续签待验证。

## 快速上手

- **电影和剧集**　在「设置 → 影视源 → 导入配置」粘贴 TVBox 链接、扫码或选择本地 JSON 文件。可保存多套配置并切换。点底栏右侧的放大镜搜片名。
- **电视直播**　在「直播 → 导入频道表」粘贴 M3U 或 TXT 地址。导入后，已启用的频道表会一起显示在「直播」页。
- **私人媒体库**　在「设置 → 媒体库 → 添加账号」登录 Emby 或 Jellyfin。底栏会出现「媒体库」，设置入口移到页面右上角。

只导入你信任的配置。部分点播规则需要运行第三方代码，Android 上的 JAR 还需在「影视源 → 站点」手动校验并授权。iOS 不支持 JAR。

## 常见问题

**能看到海报，为什么不能播放？** 热门和榜单提供影片信息，播放需要自备片源。请检查「设置 → 影视源」里是否已启用配置，并确认其中有可用站点。

**支持哪些点播规则？** 支持 XML/JSON CMS、drpy2 JS、XBPQ 等规则。drpy2 的可用性取决于具体规则与宿主依赖。Android 刷新配置后，若 JAR 包内容或声明的校验值发生变化，需要重新确认授权。

**点播一直在加载？** 可以在播放页的「片源」里换线路或来源。开启「播放失败自动换源」后，起播超时时小幕会先尝试同一来源的其他线路，再尝试其他来源。实际能否播放还取决于片源和设备支持的格式。

**弹幕没显示？** 在竖屏「弹幕」里检查「显示弹幕」开关，再按片名和集数搜索。集数留空可搜索全部分集。横屏时点「⋯ → 弹幕」也能匹配。

**怎么更新？** 在[「设置 → 关于小幕」](docs/screenshots/about.webp?raw=true)查看当前版本。安卓在「设置 → 检查更新」里直接下载，再按系统提示覆盖安装。第一次可能要允许小幕安装应用。也可从 [GitHub Releases](https://github.com/arixbit/xiaomu-mobile/releases) 手动下载。

**可以播放本地文件吗？** 移动版可以导入本地配置文件，暂不支持播放本地视频、加载外挂字幕或手动切换音轨。需要这些功能，可以使用[小幕桌面版](https://github.com/arixbit/xiaomu-desktop)。

**我的数据存在哪？** 配置、历史、收藏和播放偏好保存在本机。搜索、播放和弹幕匹配会访问对应服务。小幕不做遥测。测试版暂不提供备份恢复和日志导出入口。

## 更多截图

以下截图来自 Android 测试版 v0.1.16，点图可放大。[截图与素材说明](docs/screenshots/credits.md)

<details>
<summary>搜片、选集与切换片源</summary>

<table>
  <tr><th>按片聚合</th><th>分集进度</th><th>切换片源</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/search.webp?raw=true"><img src="docs/screenshots/search.webp" alt="跨站搜索合并同名结果，标出上次可用的来源和响应时间"></a></td>
    <td width="33%"><a href="docs/screenshots/search-detail.webp?raw=true"><img src="docs/screenshots/search-detail.webp" alt="详情页高亮上次看到的第 11 集，可从该集继续播放"></a></td>
    <td width="33%"><a href="docs/screenshots/detail-sources.webp?raw=true"><img src="docs/screenshots/detail-sources.webp" alt="详情页的片源列表和当前来源可选的两条线路"></a></td>
  </tr>
</table>

片库里的豆瓣榜单可以按 [电影](docs/screenshots/library-movie.webp?raw=true) · [电视](docs/screenshots/library-tv.webp?raw=true) · [综艺](docs/screenshots/library-variety.webp?raw=true) · [动画](docs/screenshots/library-animation.webp?raw=true) · [纪录片](docs/screenshots/library-documentary.webp?raw=true) 浏览。

</details>

<details>
<summary>竖屏播放与弹幕设置</summary>

<table>
  <tr><th>选集</th><th>播放设置</th><th>弹幕匹配</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/episodes-portrait.webp?raw=true"><img src="docs/screenshots/episodes-portrait.webp" alt="竖屏画面下方的分集列表，当前播放第 8 集"></a></td>
    <td width="33%"><a href="docs/screenshots/settings-portrait.webp?raw=true"><img src="docs/screenshots/settings-portrait.webp" alt="竖屏播放设置中的倍速、片头片尾时长和本剧自动跳过开关"></a></td>
    <td width="33%"><a href="docs/screenshots/danmaku-portrait.webp?raw=true"><img src="docs/screenshots/danmaku-portrait.webp" alt="按片名和集数搜索弹幕，下方可调密度、字号、不透明度和延迟"></a></td>
  </tr>
</table>

[查看竖屏换源界面](docs/screenshots/sources-portrait.webp?raw=true)

</details>

<details>
<summary>横屏控制、换源与倍速</summary>

[![横屏播放时的快进、快退、锁定、倍速和选集控件](docs/screenshots/player-landscape.webp)](docs/screenshots/player-landscape.webp?raw=true)

<table>
  <tr><th>横屏换源</th><th>横屏设置</th></tr>
  <tr>
    <td width="50%"><a href="docs/screenshots/sources-landscape.webp?raw=true"><img src="docs/screenshots/sources-landscape.webp" alt="右侧片源列表显示当前来源和响应时间"></a></td>
    <td width="50%"><a href="docs/screenshots/settings-landscape.webp?raw=true"><img src="docs/screenshots/settings-landscape.webp" alt="横屏侧栏显示播放倍速和片头片尾设置"></a></td>
  </tr>
</table>

</details>

<details>
<summary>直播频道、设置与播放偏好</summary>

<table>
  <tr><th>直播频道</th><th>设置</th><th>播放偏好</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/live.webp?raw=true"><img src="docs/screenshots/live.webp" alt="按卫视频道分组浏览台标、线路数和收藏按钮"></a></td>
    <td width="33%"><a href="docs/screenshots/settings.webp?raw=true"><img src="docs/screenshots/settings.webp" alt="管理影视源、直播源、媒体库和网盘账号的设置页"></a></td>
    <td width="33%"><a href="docs/screenshots/playback.webp?raw=true"><img src="docs/screenshots/playback.webp" alt="弹幕密度、自动下一集、起播超时、自动换源和网盘画质偏好"></a></td>
  </tr>
</table>

[网盘账号授权](docs/screenshots/cloud.webp?raw=true)

</details>

<details>
<summary>配置导入与媒体库登录</summary>

<table>
  <tr><th>影视源</th><th>直播源</th><th>媒体库</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/import-config.webp?raw=true"><img src="docs/screenshots/import-config.webp" alt="通过剪贴板、扫码或本地文件导入点播配置"></a></td>
    <td width="33%"><a href="docs/screenshots/import-live.webp?raw=true"><img src="docs/screenshots/import-live.webp" alt="粘贴频道表地址或扫码导入直播源"></a></td>
    <td width="33%"><a href="docs/screenshots/media-login.webp?raw=true"><img src="docs/screenshots/media-login.webp" alt="添加服务器账号的空白登录表单"></a></td>
  </tr>
</table>

[早期版本连接 Emby 后的媒体库实拍](docs/screenshots/emby-media-library.webp?raw=true)

</details>

## 参与开发

欢迎通过 [Issues](https://github.com/arixbit/xiaomu-mobile/issues) 反馈问题，也欢迎提交 PR。报告问题时请写明手机型号、系统版本和复现步骤，省略配置地址、账号和其他凭证。

移动版用 Go 和 [MyGo](https://github.com/egoist/mygo) 构建界面与安装包。iOS 和 Android 优先使用 [mygo-player](https://github.com/arixbit/mygo-player)（libmpv），初始化或打开媒体失败时回退到系统播放器。两种播放器的媒体请求都经本机代理转发。JS 规则由 Goja 执行，Android 的 JAR 蜘蛛通过 Kotlin 桥在隔离服务中运行，仅支持通过宿主 `com.github.catvod.net.OkHttp` 受控访问公网 HTTP 或 HTTPS，使用独立网络栈的插件或加固包可能不兼容。私网、回环和本机地址仍然拒绝。

```sh
go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.14
mygo doctor
sh scripts/mygo-android.sh dev -platform android
sh scripts/build-test.sh android-arm64
sh scripts/build-test.sh ios-simulator
sh scripts/build-test.sh ios-arm64
sh scripts/check-local.sh
```

日常测试包、设备安装、外置卷与归档见[本地构建规范](docs/local-build.md)。三个测试目标均需 Git 和 Python 3，成功后按返回的 JSON 取本次路径。打包不会自动安装。Android 的 dev 命令会操作设备，只在授权调试时运行。

Android 构建需要 SDK、NDK 和 JDK。仓库脚本会应用针对当前 MyGo 版本的 Android 补丁。

iOS 构建需要 macOS 与 Xcode。模拟器和真机都用 `scripts/mygo-ios.sh` 构建。脚本会给 MyGo 原生宿主应用启动底色补丁，让根视图从创建时就沿用启动画面的深蓝色（`#0B1530`）。

加 `simulator` 参数构建模拟器应用，不加参数构建未签名的真机 IPA。真机构建会加载 `scripts/ios-device.xcconfig`，确保播放器能从应用的 `Frameworks` 目录查找 Libmpv 依赖。`mygo.json` 已设置 `ios.distribution = "unsigned"`。

- [开发与提交约定](AGENTS.md)
- [移动端验证记录](docs/phase0.md)
- [维护者发包指南](docs/release.md)
- [片源接口](docs/source-interface.md)与[本机数据结构](docs/schema-v1.md)
- [CI 与移动端构建记录](https://github.com/arixbit/xiaomu-mobile/actions)

## 致谢

- [小幕桌面版](https://github.com/arixbit/xiaomu-desktop)提供了片源解析、本地代理、弹幕核心与交互参考。
- [MyGo](https://github.com/egoist/mygo)与 Egoist 提供了原生界面和移动端构建工具。
- 弹幕来源标识来自社区图标集，见[平台标识来源与许可](docs/danmaku-platform-marks.md)。

## 许可证

除另有声明的第三方材料外，小幕移动版采用 [MIT 许可证](LICENSE)。

## 免责声明

小幕只是播放器。它不提供、不收录、不分发任何影视内容。配置和规则由使用者自己提供，使用后果也由使用者自己承担。

## Star History

<a href="https://star-history.com/#arixbit/xiaomu-mobile&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=arixbit/xiaomu-mobile&amp;type=Date&amp;theme=dark">
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=arixbit/xiaomu-mobile&amp;type=Date">
    <img alt="小幕移动版 GitHub Star 历史" src="https://api.star-history.com/svg?repos=arixbit/xiaomu-mobile&amp;type=Date">
  </picture>
</a>
