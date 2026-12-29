# 移动端本地构建实施与验证报告

2026-12-29，macOS arm64，Go 1.27.4，MyGo v1.0.0-beta.14，mygo-player v0.9.4。操作规范以 [local-build.md](local-build.md) 为准。结论是管理脚本离线回归通过，可以独立审查。全量竞态检查仍失败，未完成新移动包和真机验收。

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

工作区原有未跟踪 docs/hls-ad-filter.md 保留。未改 Go 业务代码、go.mod、go.sum、工作流、签名配置、发布脚本或桌面仓。未创建共享配置、迁移旧文件、清空缓存、安装工具、操作设备、提交或对外发布。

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

1. 共享 build.env 的字段、默认值、APFS 身份校验和 Git common dir UUID 绑定沿用桌面逻辑。无配置在 dist/tests 下工作。外置配置有效时直接用 Builds/xiaomu-mobile/目标/.pending-ID。每次都有独立的 UUID、日志返回路径和构建信息。
2. 同 worktree 文件锁保护语言文件和原生绑定生成，子进程继承锁，受管构建有超时。不同 worktree 的补丁副本、Gradle 工程、原生输出和 Xcode 工作区独立。安装执行锁在关联 worktree 之间共享，保守地串行所有设备。随后按主机锁、目标索引锁顺序操作。不同独立克隆不共享 Git 主机锁。
3. 开始预约先写主机、再写目标，结束时相反。独立持有摘要加随机 session 防止迟到的结束请求释放新占用。任一端残留都保护相应保留。按 --status 核查，只有原持有者能结束匹配会话。已处理的安装失败保留包，异常中断不得按时间自动释放。
4. 检查完成后同卷改名，再原子替换 index.json v3。两次操作之间崩溃可能留下 unindexed，失败或在建留下 pending。均只列出、不自动删除。每个目标默认留最新两次成功提交及额外持有包。只处理已登记、未保留的过期项。复核原始目录、全树快照、链接数、设备、归属和精确 .DS_Store 类型，转入私有隔离目录复核，逐文件认领再移除。异常记录 queued 或 blocked，仅按授权对具体 ID 重试。不能抵御同一账户恶意修改索引或隔离区。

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
- Python 离线回归输出 `Ran 47 tests in 4.155s`、`OK`。覆盖桌面 36 项对应场景及移动端用例。临时 Git 仓库中两个真实 Shell 进程调用模拟构建工具，模拟 ADB 贯穿安装入口。覆盖并发、保留、主机与索引异常、旧 session、目录替换、Finder、隔离中断、外置路径、归档冲突、包名与架构、签名冲突、多设备和断连、同版本不同内容及 iOS 未签名拒装。
- `go test ./...` 和 `go vet ./...` 均退出 0。额外 `go test -race -timeout 30m ./...` 两次报告数据竞争，统一入口最终退出 1。一次堆栈指向 ui_media.go:63 的 loadMediaServers 写入和 ui_dock.go:101 的 dockTabs 读取。末次根包有 10 个失败测试，包括 TestLiveSourceDeleteViaSettings、TestAutoFailoverOnceAndRevertRestoresHealth、TestDetailAndPlayerShareModalFlow 和 TestDetailTabIndicatorSlidesAfterRefresh。这些 Go 文件未改动，未逐项判定根因或修复。
- 使用锁定模块的临时副本应用 Android、播放器、受管 Gradle 路径和 iOS 宿主全部补丁，离线 `go build -mod=readonly ./cmd/mygo` 指定临时输出成功。只读检查已有 0.1.16 发布 APK、IPA 和另一 APK 的调试签名成功。Shell 语法和 git diff --check 通过。
- 只读 diskutil 确认目标卷同名、外置、可写、APFS。缺盘、UUID、不可写和目录路由使用临时夹具验证。没有实际绑定共享配置、在真实卷轮转或归档。未用新入口完整构建 APK、IPA 或模拟器应用。完整 Gradle、SwiftPM 和 Xcode 构建可能需要未授权下载，需另行验收。未实测模拟器文件白名单，工具链新增文件会阻止登记并留下现场。
- **待设备验证**。未真实连接、安装、卸载、启动、播放、测试覆盖升级、签名冲突、免费账号自签或续签。未运行远程 CI、GitHub 或 CNB 流程。

## 回退

先停止受管构建，查清在用 hold 与 session，保留索引、旧包、归档和异常现场。可直接恢复使用原包装脚本默认命令，Android 用 `sh scripts/mygo-android.sh build -platform android`，iOS 用 `sh scripts/mygo-ios.sh` 或追加 simulator。它们仍会写既有 dist，需另用安全工作目录避免覆盖历史。若需完全撤销改造，先保存本次差异并核对后续改动，仅撤销上表本次脚本与文档变更。不删除共享配置、缓存、锁、UUID、索引或用户文件。没有数据库、签名或远程发布变更需要回滚。
