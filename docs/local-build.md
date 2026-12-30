# 小幕移动版本地构建规范

Codex、Claude Code、Cindy 和其他 Agent 都按本页执行。在项目根目录使用 POSIX sh、Python 3 标准库、Git 和 go.mod 锁定的工具链。本仓库自包含。保留未提交改动，不改全局设置、不安装工具。构建可能触发 Go、Gradle、SwiftPM 或播放器依赖下载，执行前核实依赖和联网授权。常规离线检查见文末。

## 按需求选入口

| 请求 | 执行 |
| --- | --- |
| 给我打一个 Android 测试包 | `sh scripts/build-test.sh android-arm64`，交付 APK，禁止安装、启动 |
| 修复这个 Bug，然后安装到我连接的手机 | 先复现、修复、回归。确认平台后按下文使用 Android 的保留、设备确认、安装和读回流程。iPhone 走用户自签 |
| 再重新打一个包 | 在已确认目标上重新运行构建，产生新 ID。只在本次要求包含安装时安装 |
| 在已安装发布版的 Android 真机验收 CI 组合包 | 按下文用 `--ci-release` 保留指定运行的发布 APK，再凭本次 ID 通过 `install-test.sh` 同签名覆盖。不是重打、归档或发布授权 |
| 给我生成 iOS 测试包 | `sh scripts/build-test.sh ios-arm64` 生成未签名 IPA |
| 要模拟器应用 | `sh scripts/build-test.sh ios-simulator` 生成模拟器专用 Xiaomu.app |
| 打一个正式版本 | 按[发包指南](release.md)确认版本、来源和签名。仅准备获授权的步骤，不自动触发远程工作流、上传、创建草稿或发布 |

Android 使用现有 SDK、NDK、JDK 17+、build-tools 的 aapt 和 apksigner。iOS 需要完整 Xcode，必要时对单条命令设置 `DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer`，不切换系统选择。调试仍可用 `sh scripts/mygo-android.sh dev -platform android`，这会安装和运行应用，须有设备操作授权。测试包与正式版可能共用标识及数据，签名冲突即停。

## 本机存储

只读 `~/.config/xiaomu/build.env`，由使用者在仓库外管理。下面是占位示例，两个项目共享同一文件。

```ini
XIAOMU_STORAGE_ROOT=/Volumes/ExampleDisk
XIAOMU_TEST_KEEP=2
```

UTF-8 字面赋值，允许空行和整行 # 注释。禁止重复字段、未知字段、export、引号、变量展开和命令。卷根必填，保留数为正整数，省略取 2。文件不存在才用本地目录。配置存在时要求真实挂载、同名、可写、外置的 APFS 卷，首次使用前人工确认磁盘。Git common dir 的 xiaomu-storage.uuid 锁定首次 UUID，关联 worktree 共用。换盘先停止全部任务，由用户核对、备份并手动重新绑定。缺盘或身份异常停止，不创建挂载点，不切换存储。

| 内容 | 外置卷相对路径 | 未配置时 |
| --- | --- | --- |
| 测试 | Builds/xiaomu-mobile/目标/ID/ | dist/tests/目标/ID/ |
| 归档 | Releases/xiaomu-mobile/版本/目标/ | dist/archives/版本/目标/ |
| 正式原始 SHA256SUMS | 归档版本目录 | 归档版本目录 |
| 测试 MyGo 临时工作区 | DevCache/android/xiaomu-mobile/ 或 DevCache/ios/xiaomu-mobile/ | 系统临时目录 |

测试构建把绝对 `-o` 指向测试根目录下同卷的私有工作目录 `.native/目标/.pending-ID`。脚本固定目录描述符，相对该目录改名、创建清单和构建记录，核验后再整目录移入 `目标/.pending-ID`。原生工具仍按路径写入，构建期间不要移动这些目录。Android 沿用原有四项补丁，在临时 CLI 中另将 build 的 Gradle 工程改到本次 MyGo 工作区，包含 app/build、原生模块、CMake 暂存、APK/AAB 中间产物。指定 android/arm64，原生输出 android/ 在暂存区内改名为 android-arm64/。核实包名、版本名及版本码、调试签名、唯一 ABI 及 ELF 头，拒绝混合架构。AAB 随包保留时也进快照，安装只用 APK。

iOS 沿用宿主补丁。真机使用原 xcconfig，按同一输出目录解包校验标识、版本、启动资源、未签名状态、entitlements、框架架构、rpath 和原始 SHA256SUMS。模拟器检查签名、平台和主程序架构，仅用于模拟器。外置配置仅在运行临时 MyGo CLI 时设置子进程 TMPDIR，覆盖其随机工作目录、原生模块的 -derivedDataPath 和 IPA 打包工作。补丁源码副本和真机验包解压仍使用系统临时目录。原始 dev、CI 和直接包装脚本不读取共享配置。保留原有 GOCACHE、GOMODCACHE、Gradle 用户缓存、Xcode、签名和历史产物，禁止自行搬迁。

## 取用本次构建

检查退出码。成功时 stdout 只有一行 JSON，日志走 stderr。保存本次 id、target、paths 和 artifacts，记录分支、提交、dirty、工作区摘要和 UTC 时间。paths 是绝对路径。单文件返回字节数和 SHA-256，模拟器目录返回文件总大小及相对路径排序的清单摘要。每个 ID 有 build-info.json 和 SHA256SUMS，可在 ID 目录执行 `shasum -a 256 -c SHA256SUMS`。不要扫描目录或根据 latest、文件名、修改时间挑包。

`--hold` 从提交时保留，`--pin ID` 为指定构建新增一份独立保留。只有用户明确指定使用已有构建时才按 ID 取用。推荐按下文使用 `--token-stdin`，由调用方在提交前为每次操作生成独立随机凭据。该模式不回显凭据，索引仅保存摘要。凭据只放在受保护的会话内存中，禁止打印、导出到环境、写日志、入库或通过参数、聊天传递。不要为另一位 Agent 解除保留。

### Android 明确授权安装

在同一个关闭跟踪的 Shell 中分步执行。下面的 TOKEN 必须是本轮新建、未导出的变量，不要覆盖尚未解除的凭据。构建成功后从结果提取 ID。

```sh
set +x
TOKEN=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
RESULT=$(printf '%s\n' "$TOKEN" | sh scripts/build-test.sh android-arm64 --hold --token-stdin)
# 已明确指定现有构建时可将上行换成
# RESULT=$(printf '%s\n' "$TOKEN" | sh scripts/build-test.sh android-arm64 --pin "$ID" --token-stdin)
# 仅在上一条命令成功时继续
ID=$(printf '%s' "$RESULT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
unset RESULT
```

命令失败、进程中断或输出丢失时停止安装。保留原 Shell 和 TOKEN，确认原进程已退出，在原工作区和同一目标按凭据对账。此命令只查索引中该凭据对应的保留，不会重新构建或安装。

```sh
printf '%s\n' "$TOKEN" | sh scripts/build-test.sh android-arm64 --status --token-stdin
```

若 held 为 true，记录返回的准确 ID，再用普通 --status 核查该 ID、目录和会话。对账不能替代产物验收。若 held 为 false，先确认目录和原索引无异常，不要猜测 ID 或凭据。旧调用未加 --token-stdin 时，凭据只在成功响应的 hold_token 返回一次。若该响应或原凭据丢失，新 pin 不能解除原保留。停止操作，保留现场交给用户核查。

核对目标、ID 和路径。下面两条安装命令只选一条。多设备时由用户明确指定目标，设备标识只在本机用于选择，不抄到日志或报告。

```sh
printf '%s\n' "$TOKEN" | sh scripts/install-test.sh android-arm64 "$ID"
# printf '%s\n' "$TOKEN" | sh scripts/install-test.sh android-arm64 "$ID" --device "$SERIAL"
```

脚本自动开始会话，重新核验内容和签名，检查 adb devices -l 的唯一授权设备或指定设备，绑定 transport_id，核对序列号、模拟器特征和 ARM64 支持。设备已有同包名应用时读回 base.apk 比对签名。将指定 ID 的 APK 读入内存并核对 SHA-256，在私有临时副本上核验包名、版本、ABI 和证书。用 `adb -t <transport> shell -T pm install -r -S <字节数>` 从标准输入发送同一份内存字节，额外内存约为一个 APK 大小。不支持该命令时停止，不回退到按路径安装。安装后再次读回 base.apk 并比对 SHA-256。只有返回 installation=verified 才能报告本次包安装核验通过。断连、无法读取、签名冲突、摘要不同都停止，安装有可能已经发生，先查设备状态。禁止卸载、降级、清数据、换签或自动启动。

正常返回或已处理的安装失败均保留包。发送 APK 时若 ADB 超时，手机可能仍停在系统确认页，因此保留安装占用。与进程中断一样，须先确认本次手机安装已完成或取消、核对实际包和本次会话，再按「并发、保留与恢复」由原持有者结束会话。修复设备或连接问题后用原凭据和 ID 重试。确认无需保留时才执行下面的命令。released=true 表示已解除自己的保留，held 表示是否仍有人持有。重复或错误凭据返回 released=false。确认解除后清除本地变量。

```sh
printf '%s\n' "$TOKEN" | sh scripts/build-test.sh android-arm64 --unpin "$ID"
# 确认 released=true 后
unset TOKEN
```

### Android 发布签名包覆盖验收

仅当已获真机验收授权，且手机已有正式签名的小幕时使用。按[发包规范](release.md)核实 Build mobile 整次成功、完整提交 SHA、最新尝试的 **xiaomu-release** 组合附件 ID（不是单平台附件）。工作区 `mygo.json` 版本须匹配。默认只接受 `main`。在上节同一 Shell 中，**用下面一行替换本地 `--hold` 构建命令**，不要两种都跑：

```sh
RESULT=$(printf '%s\n' "$TOKEN" | sh scripts/build-test.sh android-arm64 --hold --token-stdin --ci-release "$RUN_ID" "$COMMIT_SHA" "$ARTIFACT_ID")
```

合并前验收时，先核实本仓库 PR 的分支、完整提交和构建代码可信，获授权后才在该分支手动触发 Build mobile。上面命令在 `"$ARTIFACT_ID"` 后追加 `--ci-pr "$PR_NUMBER"`。登记时核对 PR 仍开放、非草稿、目标为 `main`、来自同一仓库，且手动构建的分支与提交匹配 PR 当前头部。`ci` 额外记录 `pr` 和 `branch`。安装前再核对 PR 提交未变；提交变化须重新构建和验收。不要用 PR 包替代正式发布验收。

仅此入口需要已授权的 `gh` 读取指定 GitHub Actions 运行、附件和可选的 PR 信息。检查 ZIP 摘要、平铺三件套、原始 SHA256SUMS、未签名 IPA 基本信息、Android 包名、版本、架构和历史发布证书。只将 APK 原字节登记为 `type=ci-release`，不构建、不重签、不安装。`ci` 字段记录来源运行、尝试、提交、附件和摘要；顶层分支与提交表示执行脚本的本地工作区。核对返回的 `ci`、本次 ID 和路径后，仍按上节 `install-test.sh`、凭据、读回和解除保留流程执行。

安装前复验发布证书和摘要，拒绝无原版、签名不符、调试版、版本名或版本码降低。相同版本仅算覆盖验证，不算跨版本升级。普通测试构建仍只接受调试签名。此流程不替代 iOS 验收、完整归档或发布审批。

### iOS 与手动预约

未签名 IPA 返回 self-sign-required，拒绝直接安装和安装预约。交付 paths 中的 IPA 与[免费账号自签说明](ios-sideload.md)，需要等待用户取走时先 --hold。已合法签名的真机包需另行核实签名、设备及授权，本入口不代签、不操作 Apple ID、钥匙串或描述文件。

模拟器安装须另获授权。将上面取凭据命令中的目标换为 ios-simulator，再按下列流程手动安装。Android 的自动入口已经管理会话，不要重复预约。

```sh
BOOKING=$(printf '%s\n' "$TOKEN" | sh scripts/build-test.sh ios-simulator --begin-install "$ID") || exit 1
SESSION=$(printf '%s' "$BOOKING" | python3 -c 'import json,sys; print(json.load(sys.stdin)["session"])') || exit 1
APP=$(printf '%s' "$BOOKING" | python3 -c 'import json,sys; print(json.load(sys.stdin)["paths"][0])') || exit 1
# 确认目标是用户指定且已启动的模拟器
xcrun simctl install "$UDID" "$APP"
# 核实结果，确认安装进程结束
printf '%s\n' "$TOKEN" | sh scripts/build-test.sh ios-simulator --end-install "$ID" --session "$SESSION"
```

结束预约不自动解除保留。确认不再需要时按同一目标 --unpin。

## 并发、保留与恢复

本地两个包装脚本共用 worktree 的 Git 目录锁，防止生成目录、语言文件与原生绑定互相覆盖。受管构建继承锁描述符，30 分钟超时后终止本次进程组。不同 worktree 可独立构建。不要并行切分支、编辑正在编译的源码或绕过包装脚本。锁由内核在最后持有者退出时释放，禁止删除锁文件。

安装入口先取 Git common dir 的执行锁，忙时拒绝，然后按主机预约锁、目标索引锁的顺序读写。所有关联 worktree 同时只允许一次安装，其他设备也需等待。独立克隆、不同主机或外部安装工具需人工保证独占。开始先写 xiaomu-install.json，再写索引，失败时确认未提交才回滚。结束先清索引再解除主机预约。任一记录仍在时保护对应持有者。没有按时间自动解锁。

```sh
sh scripts/build-test.sh android-arm64 --status
# 仅在核实本轮会话归属、确认进程已结束后，由原持有者执行
printf '%s\n' "$TOKEN" | sh scripts/build-test.sh android-arm64 --end-install "$ID" --session "$SESSION"
# 按准确 ID 复查已登记的过期记录，保留目录和文件
sh scripts/build-test.sh android-arm64 --retry-cleanup "$ID"
```

- 先核对 host_install、matched、installing、session、hold_count 和目标。若只剩本轮主机预约，原持有者可用原 token 和本轮 session 重试结束。开始中断而未收到 session 时，必须独立确认状态中该会话确属本轮。禁止拿后来的会话替代。仅剩索引、凭据遗失或归属不明时停止，保留现场，待用户核查。旧格式 legacy 保留及缺少目录身份的记录不得自动解除或清理。
- 持有主机锁与目标锁后，分别在改名前后、索引临时文件刷盘后、替换 index.json v3 后复核新包。每次计算全树摘要后，再逐目录核对成员和先前读取的文件身份、大小、修改与状态变更时间。只允许精确名为 `.DS_Store` 的同卷单链接普通文件例外。
- 目标目录中的 `.publish.json` 保存未完成的登记、旧索引字节和新旧摘要。替换索引后，先将空闲日志临时文件刷盘，再复核构建目录、索引和原日志。将日志原子替换为空闲状态才算提交。提交前核验失败时恢复旧索引，首次登记失败时恢复为空索引。登记未完成就中断时，下一次管理命令先在锁内复核，确认新包有效才承认登记，失效则回滚。目录、锁、日志或索引归属不符时停止并保留现场，禁止手动清空或强行覆盖。用 `native_pending`、`pending`、`unindexed` 分别核对原生工作目录、待登记目录和已改名但未登记的 ID。
- latest、previous 指向成功记录，默认保留最近两次和更早仍受保护的包。全部解除保留后，在下次成功提交时轮换。**轮换只更新索引，不回收磁盘空间。** 过期包退出成功列表，完整的标为 `deferred`，异常的标为 `blocked`。用 `cleanup_pending` 和 `--status` 核查。自动轮换和 `--retry-cleanup` 都不会移动或删除旧包。按 ID 复查只更新状态，原目录与已登记的隔离目录都不存在时才结清记录。
- 用 quarantine 和 quarantines 核对旧版隔离目录。部分删除、身份不明和额外文件均保留现场。定期检查剩余空间，人工处置须另获授权，禁止按前缀批删。文件锁只协调遵守协议的进程，无法防止同账户进程在最后一次复核后继续改写文件。

## 归档与检查

`sh scripts/build-test.sh --archive "$tested"` 只接受[发包规范](release.md)中同一次已验证的平铺三件套。当前 mygo.json 版本须匹配。按发布顺序核对原始 SHA256SUMS 和精确文件集，用核对通过的同一份清单字节计算摘要。检查发布 APK 签名类型和架构，使用 macOS 的 Xcode 工具核验 IPA 启动资源、主程序和两个框架的真机架构、未签名状态及播放器 rpath。改名前后分别核对原始三件套的摘要与精确文件集，归档目录不允许额外的 Finder 文件。成功后在版本目录旁创建 `.verified-版本.json`，返回 receipt 路径。交付时应核实成功结果、登记的目录身份和三件套摘要。仅有版本目录、回执不完整或校验失败时保留现场，禁止交付或覆盖该版本。保留原始清单，按目标子目录取文件复核，不能直接在版本根执行平铺清单。来源、历史发布证书指纹和两端实测由维护者确认，脚本无法从文件本身证明。禁止覆盖、拼装、重签、重打或上传。

`sh scripts/check-local.sh` 依次运行离线打包回归、go test ./...、go vet ./... 和 go test -race -timeout 30m ./...。仅复测管理脚本用 `python3 -B -m unittest discover -s scripts -p 'test_local_build.py'`。回归使用临时目录、临时 Git 仓库和模拟工具，不需要连接设备。离线 Go 检查需要已缓存的工具链和依赖，可在子进程中设置 GOPROXY=off。真机安装、播放和签名另验。
