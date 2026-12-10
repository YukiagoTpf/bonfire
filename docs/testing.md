# 核心流程端到端测试

## 运行

- 在 Linux 容器里运行 `make e2e`。GitHub CI 单独运行这组用例。重复五次用 `make e2e TEST_COUNT=5`。
- 每个场景独立运行 Firelink 和一到两个 daemon。只用本机回环地址和临时目录。daemon 启用无头运行时，真实 Agy ACP 适配器连接脚本化的 Go agent。

## ACP 压力测试

- 默认运行固定种子的 Grok 乱序模拟。每个保留的种子跑完原有迭代，检查回合顺序、原生锚点、插话结果和回放一致性。交接测试保留一轮完整的 3,000 个输出片段。
- 在 NAS 上用 `BONFIRE_STRESS=1 go test -race -short=false -count=1 -timeout=40m ./internal/runtime/acp` 跑完整的种子和交接负载。在容器内设置该环境变量。仅传 `-short=false` 时使用默认规模，`-short` 始终使用默认规模。
- 完整模式可用 `ZZ_SEEDS` 和 `R11_SEEDS` 覆盖对应模拟的种子数。

## GitHub CI

- 推送和拉取请求的 CI 用无头 Chromium 运行画廊扫描和 `npm run test:flows`。
- 夜间工作流每天 19:17 UTC 调度，也可在 Actions 页面手动触发。它运行完整 ACP 压力测试、`make e2e TEST_COUNT=5` 和 `make test TEST_COUNT=2`。各组独立执行，失败日志在该次运行的 artifacts 中保留七天。

## 覆盖

- 选中非默认机器后，仅该机器创建会话，首条消息和后续消息的回复都能回到客户端。
- 忙时按顺序排队。客户端断线重连并用同一个消息 ID 重试后，每条消息只投递一次。中断后客户端回到空闲，历史仍保留已完成和中断的轮次。草稿恢复只适用于符合条件的 Claude 终端会话（[协议第 8.2 节](protocol.md#82-按键和中断)）。
- 提问和权限卡重连时都只显示一张。客户端所选答案只到达 agent 一次，回合继续。另一台客户端先答时，原客户端重连后不显示旧卡，迟到的答案收到 `already_resolved`。

## 新增场景

- 在 `internal/daemon/core_e2e_test.go` 新增 `TestCoreE2E…`。用 `newCoreScenario` 启动服务，通过 WebSocket 发送真实请求。
- 在 `core_e2e_agent_test.go` 编排 agent 的回复或暂停。用协议事件等待客户端终态，并核对 agent 收到的消息。超时时查看最后一份客户端状态。

## 现场故障回归

- `TestFirstPrompt*` 用假的 herdr 模拟启动读屏。输入框在发送前消失时继续等，写入结果不明时停止。启动等到超时后，已识别会话的纯文字首条消息交给 hub 存为草稿，已有不同草稿时由 hub 拒绝。
- `TestClearRestoredPromptWaitsForTerminalRepaint` 模拟 Claude 清理按键先返回、输入框稍后刷新。屏幕没变时等一次重读，再决定是否继续清理。
- `TestSlowRuntimeProbeDoesNotConsumeOtherLaunchersBudget` 让一个启动器等到取消，验证另一个启动器仍能在同一轮完成探测。只有读到低于要求的版本才提示升级。

## iOS 界面行为门禁

- 在装有 Xcode、XcodeGen 和 iOS 模拟器运行时的 Mac 上，分别对自己创建的 iPhone 和常规宽度 iPad 运行 `make ios-ui-test IOS_SIM='<模拟器名称>'`。用 `xcrun simctl list devices available` 查名称，建议给两个设备起唯一的名字。
- iPhone 检查首页顺序、最多三条「需要你」、项目进出、决定面板翻页和回执、派活草稿和空输入、会话草稿和答卡。iPad 横屏检查同样的侧栏分区、项目选择和系统项目深链。每台设备跳过另一类设备的用例。
- 用例启动 Debug 的 `BONFIRE_DEMO=1` 演示机群，并延长测试中的决定回执显示时间，方便 XCTest 读取。运行界面流程无需配对或连接服务。首次构建可能需要下载 SwiftProtobuf。
- `make ios-test` 单独运行 Swift 单元测试。交互调试仍可用 `BonfireUITests/Driver/testDrive`。结果包在 `apps/apple/build/Logs/Test/`。

## Android 外壳冒烟测试

- 在能运行 Android Emulator 的主机上执行 `make android-smoke`。依赖 JDK 21、Go、Python 3.9+、Node.js、FFmpeg，以及 Android SDK 的 Emulator、平台工具、构建工具、命令行工具和 API 37 Google Play 系统镜像。用 `ANDROID_HOME` 指向 SDK。可用 `ANDROID_SMOKE_IMAGE` 指定同 API、同主机架构的镜像。
- 默认由 Gradle 打包 Android 网页。如果在另一台机器上构建了网页，可用 `ANDROID_SMOKE_WEB_DIST` 指向同版本的 `dist-android/`。版本要求见 [Android 外壳第 8 节](android.md#8-构建和更新)。
- 每次创建无窗口的临时 AVD，并启动一台只监听回环地址的 Firelink。模拟器经 `10.0.2.2` 访问它。夹具用两个固定会话和不同的对话历史。脚本退出时停止两者并删除临时文件。设置 `KEEP_AVD=1` 会保留 AVD 和录屏，路径见输出。
- 用 UI Automator 读取发布版 WebView 的无障碍节点。验证真实链接配对、首页空间、两次返回键的顺序、深链和模拟通知分别打开目标历史、折叠宽度变化时保留未提交的面板。另从 Android 启动日志核对 `ready` 与首帧时间，从生命周期日志核对 Activity 是否重建。
- 冷启动关闭 AVD 的系统窗口切换动画，录到桌面让位给 App 后逐帧核对浅色和深色的边缘采样点。通知使用 `Notifier` 的 URI、组件和 `hub_id` 参数。真机折叠、推送收件和旧版升级保留配对仍按 [Android 外壳第 9 节](android.md#9-验收) 验收。

## macOS 桌面整包更新冒烟测试

- 在已登录图形桌面的 Apple Silicon Mac 上运行 `make desktop-update-smoke-mac`。需要 Node 24+、Go 和 macOS 签名工具。首次打包需要下载 Electron，也可按[桌面打包说明](desktop.md#6-打包windows-和验收)准备本地 ZIP。
- 同一源码打出相邻 build 的两个 ad-hoc 签名 ZIP。每次生成一把临时 Ed25519 发布钥匙，两个包和临时 Firelink 只认这把公钥。使用真实的 `firelink release` 和整包更新器。
- 仅测试包包含启动脚本。它给每个用例设置独立的临时 home、`Applications`、profile 和模拟钥匙串。更新助手重开应用时继续使用同一个 profile。生产包的入口和验签规则照常。
- 检查标题栏「重启更新」、普通退出时安装、退出中断后冷启动时先安装再开窗。核对新进程的 build、应用 ID 和版本、两个空间的原配对及重新连通，以及 `install.log`。另验证篡改下载和冒充更高 build 的旧包会被拒绝和清理。
- 脚本打印结果表，失败返回非零。退出时停止临时服务和应用并清理产物。设置 `KEEP=1` 可保留打包产物、安装目录、profile 和测试日志，路径见输出。临时签名私钥仍会删除。
