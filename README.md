<p align="center">
  <img src="resources/icon.png" width="96" alt="小幕图标">
</p>

<h1 align="center">小幕移动版 Xiaomu&nbsp;Mobile</h1>

<p align="center">
  Android、iPhone 和 iPad 上的免费开源播放器<br>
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
  <a href="#功能预览">功能预览</a> ·
  <a href="#下载与安装">下载与安装</a> ·
  <a href="#快速上手">快速上手</a> ·
  <a href="#常见问题">常见问题</a>
</p>

<table>
  <tr><th>首页</th><th>片库</th><th>影片详情</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/home-continue.webp?raw=true"><img src="docs/screenshots/home-continue.webp" width="100%" alt="首页显示续播进度、实时热门和底栏右侧的搜索按钮"></a></td>
    <td width="33%"><a href="docs/screenshots/library-variety.webp?raw=true"><img src="docs/screenshots/library-variety.webp" width="100%" alt="片库上方是追剧进度，下方是豆瓣综艺榜单"></a></td>
    <td width="33%"><a href="docs/screenshots/detail.webp?raw=true"><img src="docs/screenshots/detail.webp" width="100%" alt="详情页展示海报、继续播放按钮、剧情简介和分集"></a></td>
  </tr>
</table>

**小幕不内置片源或默认配置。** 你可以导入自己的 TVBox 配置或 IPTV 频道表，也可以连接 Emby 或 Jellyfin 服务器。

## 功能预览

[搜片追剧](#搜片与追剧) · [播放](#横竖屏播放) · [弹幕](#多平台弹幕) · [直播与媒体库](#直播与媒体库)

截图来自 Android 测试版 v0.1.16，点图可放大。[截图与素材说明](docs/screenshots/credits.md)

### 搜片与追剧

点底栏右侧的放大镜，输入一次片名就能搜索多个站点。「按片聚合」把同名结果放在一起，方便比较来源和线路。「按源分组」可以单独看每个站点的结果。

点影片详情页的星标，把剧集加入「片库 → 我的追剧」。想接着看，点首页「继续观看」里的剧照，就能回到上次的播放位置。

<table>
  <tr><th>按片聚合</th><th>分集进度</th><th>切换片源</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/search.webp?raw=true"><img src="docs/screenshots/search.webp" alt="跨站搜索合并同名结果，标出上次可用的来源和响应时间"></a></td>
    <td width="33%"><a href="docs/screenshots/search-detail.webp?raw=true"><img src="docs/screenshots/search-detail.webp" alt="详情页高亮上次看到的第 11 集，可从该集继续播放"></a></td>
    <td width="33%"><a href="docs/screenshots/detail-sources.webp?raw=true"><img src="docs/screenshots/detail-sources.webp" alt="详情页的片源列表和当前来源可选的两条线路"></a></td>
  </tr>
</table>

片库里的豆瓣榜单可以按 [电影](docs/screenshots/library-movie.webp?raw=true) · [电视](docs/screenshots/library-tv.webp?raw=true) · [综艺](docs/screenshots/library-variety.webp?raw=true) · [动画](docs/screenshots/library-animation.webp?raw=true) · [纪录片](docs/screenshots/library-documentary.webp?raw=true) 浏览。

### 横竖屏播放

横屏时，视频和侧栏并排显示。点「选集」换集、换源，点「⋯」调倍速或弹幕，操作时也能继续看。

[![横屏播放时左侧保留画面和进度条，右侧选集面板高亮第 8 集](docs/screenshots/episodes-landscape.webp)](docs/screenshots/episodes-landscape.webp?raw=true)

竖屏时，选集、片源、设置和弹幕都在画面下方。可以为每部剧单独设置片头和片尾时长，连播时自动跳过。

<table>
  <tr><th>选集</th><th>播放设置</th><th>弹幕匹配</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/episodes-portrait.webp?raw=true"><img src="docs/screenshots/episodes-portrait.webp" alt="竖屏画面下方的分集列表，当前播放第 8 集"></a></td>
    <td width="33%"><a href="docs/screenshots/settings-portrait.webp?raw=true"><img src="docs/screenshots/settings-portrait.webp" alt="竖屏播放设置中的倍速、片头片尾时长和本剧自动跳过开关"></a></td>
    <td width="33%"><a href="docs/screenshots/danmaku-portrait.webp?raw=true"><img src="docs/screenshots/danmaku-portrait.webp" alt="按片名和集数搜索弹幕，下方可调密度、字号、不透明度和延迟"></a></td>
  </tr>
</table>

<details>
<summary>查看更多播放界面和手势</summary>

- **调整进度**　左右拖动预览目标时间，松手跳转。长按右侧临时以 2 倍速播放，长按左侧连续回退。
- **亮度和音量**　在画面左侧上下滑动调亮度，右侧上下滑动调音量。
- **横屏控制**　可快进或快退 10 秒，也可以锁定控件，避免误触。
- **画中画**　播放时切到桌面或其他应用，系统允许时会自动进入小窗。关闭小窗或无法进入时，后台播放会暂停。点返回退出播放页会停止播放。

[![横屏播放时的快进、快退、锁定、倍速和选集控件](docs/screenshots/player-landscape.webp)](docs/screenshots/player-landscape.webp?raw=true)

<table>
  <tr><th>横屏换源</th><th>横屏设置</th></tr>
  <tr>
    <td width="50%"><a href="docs/screenshots/sources-landscape.webp?raw=true"><img src="docs/screenshots/sources-landscape.webp" alt="右侧片源列表显示当前来源和响应时间"></a></td>
    <td width="50%"><a href="docs/screenshots/settings-landscape.webp?raw=true"><img src="docs/screenshots/settings-landscape.webp" alt="横屏侧栏显示播放倍速和片头片尾设置"></a></td>
  </tr>
</table>

[查看竖屏换源界面](docs/screenshots/sources-portrait.webp?raw=true)

</details>

### 多平台弹幕

除了片源自带的弹幕，小幕还能按片名和集数匹配其他平台的弹幕。下图中，《三国演义》第 1 集匹配到了腾讯视频、爱奇艺、优酷和哔哩哔哩四个来源。

[![《三国演义》第 1 集横屏实拍，左侧弹幕随画面滚动，右侧列出四个平台的弹幕数量和切换按钮](docs/screenshots/danmaku-landscape.webp)](docs/screenshots/danmaku-landscape.webp?raw=true)

- **按数量选来源**　横屏点「⋯ → 弹幕」，竖屏点画面下方的「弹幕」。比较各来源的弹幕数量，点「使用」即可切换。
- **换集自动匹配**　同一次播放中，手动换集或自动连播时，小幕会优先从选定的平台匹配对应分集。
- **调整显示与同步**　可以调密度、字号和不透明度，开启「防挡字幕」为字幕留出空间。弹幕与画面不同步时，可以调整「延迟偏移」。

### 直播与媒体库

**IPTV 直播**　按频道分组浏览或输入台名搜索，点星标收藏常看的频道。多份频道表可以在「设置 → 直播源」中分别启用或停用。

**私人媒体库（开发版）**　连接 Emby 或 Jellyfin 后，按服务器上的电影、剧集和自定义分类浏览。设备支持的格式可以直接播放，观看进度会出现在首页「继续观看」。暂不支持服务端转码。[查看早期版本的 Emby 实拍](docs/screenshots/emby-media-library.webp?raw=true)

**播放偏好**　在「设置」里可以切换影视配置、为[网盘账号](docs/screenshots/cloud.webp?raw=true)添加授权，也可以设置自动下一集、起播超时和播放失败自动换源。

<table>
  <tr><th>直播频道</th><th>设置</th><th>播放偏好</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/live.webp?raw=true"><img src="docs/screenshots/live.webp" alt="按卫视频道分组浏览台标、线路数和收藏按钮"></a></td>
    <td width="33%"><a href="docs/screenshots/settings.webp?raw=true"><img src="docs/screenshots/settings.webp" alt="管理影视源、直播源、媒体库和网盘账号的设置页"></a></td>
    <td width="33%"><a href="docs/screenshots/playback.webp?raw=true"><img src="docs/screenshots/playback.webp" alt="弹幕密度、自动下一集、起播超时、自动换源和网盘画质偏好"></a></td>
  </tr>
</table>

## 下载与安装

小幕免费提供 Android 安装包和未签名的 iOS 安装包。使用 macOS、Windows 或 Linux，请前往[小幕桌面版](https://github.com/arixbit/xiaomu-desktop)。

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

- **电影和剧集**　在「设置 → 影视源 → 导入配置」粘贴 TVBox 链接、扫码或选择本地 JSON 文件。点底栏右侧的放大镜搜片名。
- **电视直播**　在「直播 → 导入频道表」粘贴 M3U 或 TXT 地址。导入后，已启用的频道表会一起显示在「直播」页。
- **私人媒体库**　在「设置 → 媒体库 → 添加账号」登录 Emby 或 Jellyfin。底栏会出现「媒体库」，设置入口移到页面右上角。

只导入你信任的配置。部分点播规则需要运行第三方代码，Android 上的 JAR 还需在「影视源 → 站点」手动校验并授权。iOS 不支持 JAR。

<details>
<summary>查看配置导入和媒体库登录界面</summary>

<table>
  <tr><th>影视源</th><th>直播源</th><th>媒体库</th></tr>
  <tr>
    <td width="33%"><a href="docs/screenshots/import-config.webp?raw=true"><img src="docs/screenshots/import-config.webp" alt="通过剪贴板、扫码或本地文件导入点播配置"></a></td>
    <td width="33%"><a href="docs/screenshots/import-live.webp?raw=true"><img src="docs/screenshots/import-live.webp" alt="粘贴频道表地址或扫码导入直播源"></a></td>
    <td width="33%"><a href="docs/screenshots/media-login.webp?raw=true"><img src="docs/screenshots/media-login.webp" alt="添加服务器账号的空白登录表单"></a></td>
  </tr>
</table>

</details>

## 常见问题

**能看到海报，为什么不能播放？** 热门和榜单提供影片信息，播放需要自备片源。请检查「设置 → 影视源」里是否已启用配置，并确认其中有可用站点。

**支持哪些点播规则？** 支持 XML/JSON CMS、drpy2 JS、XBPQ 等规则。drpy2 的可用性取决于具体规则与宿主依赖。Android 刷新配置后，若 JAR 包内容或声明的校验值发生变化，需要重新确认授权。

**点播一直在加载？** 可以在播放页的「片源」里换线路或来源。开启「播放失败自动换源」后，起播超时时小幕会先尝试同一来源的其他线路，再尝试其他来源。实际能否播放还取决于片源和设备支持的格式。

**弹幕没显示？** 在竖屏「弹幕」里检查「显示弹幕」开关，再按片名和集数搜索。集数留空可搜索全部分集。横屏时点「⋯ → 弹幕」也能匹配。

**怎么更新？** 在[「设置 → 关于小幕」](docs/screenshots/about.webp?raw=true)查看当前版本。安卓在「设置 → 检查更新」里直接下载，再按系统提示覆盖安装。第一次可能要允许小幕安装应用。也可从 [GitHub Releases](https://github.com/arixbit/xiaomu-mobile/releases) 手动下载。

**可以播放本地文件吗？** 移动版支持导入本地配置文件，暂不支持播放本地视频、加载外挂字幕或手动切换音轨。测试版暂不提供备份恢复和日志导出入口。

**我的数据存在哪？** 配置、历史、收藏和播放偏好保存在本机。搜索、播放和弹幕匹配会访问对应服务。小幕不做遥测。

## 参与开发

欢迎通过 [Issues](https://github.com/arixbit/xiaomu-mobile/issues) 反馈问题，也欢迎提交 PR。报告问题时请写明手机型号、系统版本和复现步骤，省略配置地址、账号和其他凭证。

移动版用 Go 和 [MyGo](https://github.com/egoist/mygo) 构建界面与安装包。iOS 和 Android 优先使用 [mygo-player](https://github.com/arixbit/mygo-player)（libmpv），初始化或打开媒体失败时回退到系统播放器。两种播放器的媒体请求都经本机代理转发。JS 规则由 Goja 执行，Android 的 JAR 蜘蛛通过 Kotlin 桥在隔离服务中运行，仅支持通过宿主 `com.github.catvod.net.OkHttp` 受控访问公网 HTTP 或 HTTPS，使用独立网络栈的插件或加固包可能不兼容。私网、回环和本机地址仍然拒绝。

```sh
go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.14
mygo doctor
sh scripts/mygo-android.sh dev -platform android
sh scripts/mygo-android.sh build -platform android
sh scripts/mygo-ios.sh simulator
sh scripts/mygo-ios.sh
go test ./...
go vet ./...
```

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
