# 移动端本地构建实施与验证报告

2026-12-29 至 30 日，macOS arm64，Go 1.27.4，MyGo v1.0.0-beta.14，mygo-player v0.9.4。操作规范以 [local-build.md](local-build.md) 为准。管理脚本离线回归和 Go 全量竞态检查通过。Android 真机同版本覆盖和播放检查通过。基线包暴露的片头片尾面板进度不同步问题，已用 PR #114 的同签名 APK 复验通过。跨版本升级、本地原生构建、外置卷和 iOS 真机仍待验证。

## 移植依据和改动范围

直接读取桌面仓工作区里的 AGENTS.md、CLAUDE.md、local-build 与 development 文档、build-test、local_build、build_lock、test_local_build、check-local 和 build-release-common 脚本。桌面端把工具链打包与保留、安装占用和清理分开，校验完成后才原子发布成功索引。移动端在本仓保留同一套实现，不查找、导入或调用桌面仓。

对照移动端规则、README、阶段 0、架构及签名文档、CI、发包脚本，以及模块缓存中锁定的 MyGo build.go、android.go、ios.go、mobile_modules.go、签名、配置和校验逻辑。移动端需要独立处理 Android 固定工程、移动签名与设备身份。没有引入第三方 Python 包。

| 文件 | 改动 |
| --- | --- |
| AGENTS.md、CLAUDE.md、README.md | 统一 Agent 入口、请求含义与开发命令 |
| docs/local-build.md、docs/local-build-verification.md、docs/release.md | 增加使用规范、本次证据与可选归档步骤 |
| scripts/build-test.sh、scripts/local_build.py | 单入口、配置、目标、元数据、索引、保留、安装状态、清理和归档 |
| scripts/build_lock.py、scripts/mygo-android.sh、scripts/mygo-ios.sh | 协调工作区、隔离 Gradle、传递目标目录和对应验包路径 |
| scripts/mobile_package.py、scripts/android_install.py、scripts/install-test.sh | 校验移动产物，执行有明确授权的 Android 安装与读回 |
| scripts/test_local_build.py、scripts/check-local.sh | 模拟回归与统一检查 |

另行修复统一检查暴露的 UI 竞态：`ui_shell.go` 统一调度后台结果，媒体库和分享回调保留发起请求的视图上下文，分享卡片在 UI 线程渲染、后台编码。未改 go.mod、go.sum、工作流、签名配置、发布脚本或桌面仓。

## 构建、安装与归档

| 目标 | 命令 | 安装边界 |
| --- | --- | --- |
| Android ARM64 | `sh scripts/build-test.sh android-arm64` | 获准安装时构建加 `--hold`，用本次 ID 和标准输入凭据执行 `sh scripts/install-test.sh android-arm64 "$ID"`，可加 `--device "$SERIAL"` |
| 真机 iOS | `sh scripts/build-test.sh ios-arm64` | IPA 未签名，交付原路径，由用户按[自签说明](ios-sideload.md)处理 |
| iOS 模拟器 | `sh scripts/build-test.sh ios-simulator` | 授权后用独立 hold 和 session 预约，用 `xcrun simctl install "$UDID" "$APP"`，结束预约后单独解除保留 |
| 正式归档 | `sh scripts/build-test.sh --archive "$tested"` | 只复制[发布流程](release.md)中已确认的同次三件套，无发布动作 |

- Android 指定 android/arm64，核对 aapt 包名、版本、版本码、ABI、ELF 和播放器库，再用 apksigner 验证调试签名。多架构包会被拒绝。当前项目没有通用目标。安装只选唯一授权设备或用户指定设备，绑定连接，拒绝离线、未授权、模拟器和 ABI 不符的设备。已有安装时先读回比较签名，只覆盖安装，不卸载、清数据或启动。完成后读回设备 base.apk 比对本次 SHA-256。读回失败时实际安装状态未确认。
- iOS 的 -o 同时控制 MyGo 和后续验包目录。真机保留宿主补丁、xcconfig、框架路径、未签名和清单检查。模拟器独立检查签名、平台和架构。已签名真机应用不进入这两个测试目标。
- 正式版使用当前版本号，按两行原始 SHA256SUMS 检查平铺 APK、IPA，在 Releases/xiaomu-mobile/版本/ 下分 android-arm64 和 ios-arm64 复制，原始清单放版本根。未配置时使用 dist/archives。禁止覆盖同版本。脚本不能从三个文件反推来源和实测情况，仍须核对运行 ID、提交、发布证书指纹及设备记录。GitHub、CNB 和草稿流程照旧。

## 并发与恢复

1. 共享 build.env 的字段、默认值、APFS 身份校验和 Git common dir UUID 绑定沿用桌面逻辑。无配置在 dist/tests 下工作，外置配置有效时使用 Builds/xiaomu-mobile。每次先在 `.native/目标/.pending-ID` 生成原生输出，核验后同卷移入 `目标/.pending-ID`。
2. 同 worktree 文件锁保护语言文件和原生绑定生成，子进程继承锁，受管构建有超时。不同 worktree 的补丁副本、Gradle 工程、原生输出和 Xcode 工作区独立。安装执行锁在关联 worktree 之间共享，保守地串行所有设备。随后按主机锁、目标索引锁顺序操作。不同独立克隆不共享 Git 主机锁。
3. 开始预约先写主机、再写目标，结束时相反。独立持有摘要加随机 session 防止迟到的结束请求释放新占用。任一端残留都保护相应保留。按 --status 核查，只有原持有者能结束匹配会话。已处理的安装失败保留包，异常中断不得按时间自动释放。
4. 同卷改名后原子替换 index.json v3，最终复核通过前保留 `.publish.json` 中的旧索引和摘要。中断后先在锁内复核或回滚；原生输出、暂存目录和未登记目录只列出，不自动删除。
5. 每个目标默认保留最新两次成功提交及额外持有包。轮换只更新索引，过期项复核通过记为 `deferred`，异常记为 `blocked`。`--retry-cleanup` 按 ID 复查，不移动或删除文件，不释放磁盘空间。

## 本机空间和性能

使用 du -sk 只读测量，单位为 KiB。下表存在父子目录包含关系，不应累加。

| 目录 | 实测 KiB | 处理 |
| --- | ---: | --- |
| .mygo | 1,292,816 | 原样保留 |
| .mygo/android | 1,108,476 | 受管构建改用独立 Gradle 工程 |
| .mygo/android/app/build | 795,520 | 工程内约 777 MiB，随临时工程走 |
| .mygo/android/build/native | 290,888 | 约 284 MiB，随工程走 |
| .mygo/dev | 184,340 | 开发重启目录保持原位 |
| dist | 423,140 | 原有安装包、历史验证文件不动 |
| ~/.gradle/caches | 1,803,548 | 共享、高频随机读写，保持原位 |
| ~/.gradle/wrapper | 146,308 | 保持原位 |
| ~/Library/Developer/Xcode/DerivedData | 0 | 不调整全局 Xcode 设置 |

MyGo -o 控制最终输出，无法覆盖固定的 .mygo/android。受管构建只修改临时 CLI 的 build 路径，指向 opts.work/gradle。已配置外置卷时，MyGo 子进程临时根在 DevCache/平台/xiaomu-mobile，涵盖大文件、Android 工程、Xcode 原生模块的派生目录和 IPA 暂存。CLI 和补丁源码副本、iOS 复核解压留在系统临时区。直接包装脚本和 CI 沿用原输出。

用户提供约 118 MB/s 顺序速率，不能推导 Gradle、CMake 或 Swift 的随机读写速度。独立工程牺牲部分增量复用，外置临时目录也可能拖慢小文件操作。未测冷热构建或峰值，未释放现有空间。启用后宜对同提交同目标分别测耗时和峰值。进程被强制终止可能留下临时工作区，应人工核查，不按前缀删除。

## 验证证据

- 统一入口 `sh scripts/check-local.sh` 使用独立临时 GOCACHE、GOPROXY=off 和本地已有的 Go 1.27.4。初次沙箱阻止 httptest 监听回环端口，重跑允许本机回环。未下载依赖。
- Python 离线回归 70 项通过。新增 CI 来源和组合校验、指定 PR 当前提交与手动构建绑定、签名及暂存变更、原版防降级、凭据与覆盖安装、ADB 超时保留会话测试。临时 Git 仓库中两个真实 Shell 进程调用模拟构建工具，模拟 ADB 贯穿安装入口。覆盖并发、保留、主机与索引异常、旧 session、目录替换、Finder、外置路径、归档、包名与架构、签名冲突、多设备和断连、同版本不同内容及 iOS 未签名拒装。
- 独立复审发现登记中断和归档清单双读问题。离线复现并修复后，21 项故障注入与对照测试各跑 3 轮通过。最终核验前损坏新包并中断或模拟磁盘满，恢复后旧索引字节不变；复制时换回过期清单，不生成正式目录或回执。
- 初次全量竞态检查发现媒体库、直播、播放器和分享等 UI 测试存在并发读写。PR 检查另发现片头和片尾的异步写入可能乱序，本地 `-cpu=1,2 -count=50` 复现 35 次。改为每个剧集与来源组合串行保存和清除，切源时优先读取待写快照。原用例与连续编辑、清除用例合计 200 次通过。
- 修复后 `sh scripts/check-local.sh` 退出 0，包含 `go test ./...`、`go vet ./...` 和 `go test -race -timeout 30m ./...`。根包另跑 `go test -race -shuffle=on -count=3 .`，共 726 次测试通过。视图上下文测试覆盖回调投递顺序，未模拟原生窗口销毁。
- 使用锁定模块的临时副本应用 Android、播放器、受管 Gradle 路径和 iOS 宿主全部补丁，离线 `go build -mod=readonly ./cmd/mygo` 指定临时输出成功。只读检查已有 0.1.16 发布 APK、IPA 和另一 APK 的调试签名成功。Shell 语法和 git diff --check 通过。
- 只读 diskutil 确认目标卷同名、外置、可写、APFS。缺盘、UUID、不可写和目录路由使用临时夹具验证。没有实际绑定共享配置、在真实卷轮转或归档。未用新入口完整构建 APK、IPA 或模拟器应用。完整 Gradle、SwiftPM 和 Xcode 构建可能需要未授权下载，需另行验收。未实测模拟器文件白名单，工具链新增文件会阻止登记并留下现场。

### 2026-12-30 Android 13 真机验收

- `main` [Build mobile 52574874576](https://github.com/arixbit/xiaomu-mobile/actions/runs/52574874576)，尝试 1，提交 `d51d510cff8a5f53e0e6a496ae0d62eed5890051`，组合附件 `18165464950`。APK SHA-256 `94a1538429ee3a7d66633e68912344b5aa44e3481a35dee43a392c9f70b6f30d`，IPA SHA-256 `a2c8e17d7c0acbd846708eddaf813a644c0d6873663b28a194302f6020f74e09`。IPA 仅核对组合清单和基础包信息，未安装。
- 首次 ADB 超时时手机仍在等待确认。已取消该次安装，核实原包未变、手机会话已结束，解除本次保留。针对超时提前解除占用的问题，离线回归先失败后通过；修复后未在真机再次制造超时。
- 通过 `--ci-release` 重新登记相同 CI 原件，按本次准确 ID 用 `install-test.sh` 覆盖官方 `0.1.16`。证书与原版一致，版本码均为 116。返回 `installation=verified`，再次独立读回 APK 摘要一致。应用 UID 和首次安装时间不变，更新时间变化。没有卸载、清数据、换签或改变系统安全设置。
- 冷启动、首页和设置切换、手动检查更新（已是最新版本）正常。在本机回环媒体库夹具中播放无声 H.264 MP4 和 HLS，观察到画面变化、Range 请求和 HLS 分片请求。暂停、恢复、全屏进退和续播正常。快速交替设置片头 10 秒、片尾 15 秒，重启进程后保留；新集自动跳过片头，拖至 2:40 后约 6 秒自动切到下一集（片长 3:00）。连续编辑并清除后重启，片头片尾均未设。已移除本次临时账号和 ADB 转发，底栏恢复，首页不再显示测试条目。
- **上述真机包未通过**：竖屏播放时保持「设置 → 片头片尾跳过」打开，视频在播，面板时间和进度指示未同步。一次同时读到播放器 `0:45 / 3:00`、面板 `0:28 / 3:00`。
- **未覆盖**：跨版本升级、真实服务器和音频、iOS 自签与续签。此次同版本覆盖不满足正式发布验收条件。

### 2026-12-30 播放进度修复（Android 13 真机复验通过）

`TestSkipPanelFollowsPlaybackPosition` 在旧代码上复现了上述两个时间值。设置面板和主进度条改为共用播放位置后，本地测试核对了时间和指示点像素，确认进度更新不重挂视频、不打断输入。

- [PR #114](https://github.com/arixbit/xiaomu-mobile/pull/114) 提交 `c62cef8a935df8483e5096f3a59c12b4644f2b30`，[Build mobile 52659461755](https://github.com/arixbit/xiaomu-mobile/actions/runs/52659461755) 手动构建，尝试 1，组合附件 `18202927396`。用本地 `--ci-pr 114` 登记，按准确 ID 同签名覆盖前述 `0.1.16` 基线。安装返回 `installation=verified`，独立读回 APK SHA-256 为 `2b1649b0878c9445e8c1421e45577371ef90a824b96b476fc19514ab7a2d752e`，与组合包一致。应用 UID、首次安装时间未变。
- 用回环夹具播放 3 分钟无声 H.264。HLS 同屏截图中，播放器和面板先同时显示 `0:28`，后同时显示 `0:45`。主控件隐藏期间，约 11 秒内面板从 `0:31` 走到 `0:42`，白色指示点右移 61 像素。暂停在 `0:46` 时，间隔约 17 秒的两次采样中时间和指示点均未变。
- MP4 拖动预览 `1:14`、松手 `1:29`、恢复播放 `1:32`，两处时间一致。HLS 从 `0:46` 拖到 `2:09` 后取消，两处均回到 `0:46`；画面横滑后均为 `1:16`。拖到 `3:00` 时指示点到达轨道右边缘。输入片头时长期间，面板从 `1:31` 走到 `1:40`，焦点和未提交的 `12` 保留。
- 已移除临时账号并确认服务端收到退出请求，停止夹具、解除专用 ADB 转发和安装占用。验收期间未见本应用崩溃或 ANR 事件。本次仅复验 Android 同版本覆盖和进度修复，不替代跨版本升级或 iOS 验收。

## 回退

先停止受管构建，查清在用 hold 与 session，保留索引、旧包、归档和异常现场。可直接恢复使用原包装脚本默认命令，Android 用 `sh scripts/mygo-android.sh build -platform android`，iOS 用 `sh scripts/mygo-ios.sh` 或追加 simulator。它们仍会写既有 dist，需另用安全工作目录避免覆盖历史。若需完全撤销改造，先保存本次差异并核对后续改动，仅撤销上表本次脚本与文档变更。不删除共享配置、缓存、锁、UUID、索引或用户文件。没有数据库、签名或远程发布变更需要回滚。
