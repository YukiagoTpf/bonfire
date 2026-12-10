# 核心流程端到端测试

## 运行

- 在 Linux 容器里运行 `make e2e`。GitHub CI 单独运行这组用例。
- 重复五次用 `go test -race -run '^TestCoreE2E' -count=5 ./internal/daemon`。
- 每个场景独立运行 Firelink 和一到两个 daemon。只用本机回环地址和临时目录。daemon 启用无头运行时，真实 Agy ACP 适配器连接脚本化的 Go agent。

## 覆盖

- 选中非默认机器后，仅该机器创建会话，首条消息和后续消息的回复都能回到客户端。
- 忙时按顺序排队。客户端断线重连并用同一个消息 ID 重试后，每条消息只投递一次。中断后客户端回到空闲，历史仍保留已完成和中断的轮次。草稿恢复只适用于符合条件的 Claude 终端会话（[协议第 8.2 节](protocol.md#82-按键和中断)）。
- 提问和权限卡重连时都只显示一张。客户端所选答案只到达 agent 一次，回合继续。另一台客户端先答时，原客户端重连后不显示旧卡，迟到的答案收到 `already_resolved`。

## 新增场景

- 在 `internal/daemon/core_e2e_test.go` 新增 `TestCoreE2E…`。用 `newCoreScenario` 启动服务，通过 WebSocket 发送真实请求。
- 在 `core_e2e_agent_test.go` 编排 agent 的回复或暂停。用协议事件等待客户端终态，并核对 agent 收到的消息。超时时查看最后一份客户端状态。

## Android 外壳冒烟测试

- 在能运行 Android Emulator 的主机上执行 `make android-smoke`。依赖 JDK 21、Go、Python 3.9+、Node.js、FFmpeg，以及 Android SDK 的 Emulator、平台工具、构建工具、命令行工具和 API 37 Google Play 系统镜像。用 `ANDROID_HOME` 指向 SDK。可用 `ANDROID_SMOKE_IMAGE` 指定同 API、同主机架构的镜像。
- 默认由 Gradle 打包 Android 网页。如果在另一台机器上构建了网页，可用 `ANDROID_SMOKE_WEB_DIST` 指向同版本的 `dist-android/`。版本要求见 [Android 外壳第 8 节](android.md#8-构建和更新)。
- 每次创建无窗口的临时 AVD，并启动一台只监听回环地址的 Firelink。模拟器经 `10.0.2.2` 访问它。夹具用两个固定会话和不同的对话历史。脚本退出时停止两者并删除临时文件。设置 `KEEP_AVD=1` 会保留 AVD 和录屏，路径见输出。
- 用 UI Automator 读取发布版 WebView 的无障碍节点。验证真实链接配对、首页空间、两次返回键的顺序、深链和模拟通知分别打开目标历史、折叠宽度变化时保留未提交的面板。另从 Android 启动日志核对 `ready` 与首帧时间，从生命周期日志核对 Activity 是否重建。
- 冷启动关闭 AVD 的系统窗口切换动画，录到桌面让位给 App 后逐帧核对浅色和深色的边缘采样点。通知使用 `Notifier` 的 URI、组件和 `hub_id` 参数。真机折叠、推送收件和旧版升级保留配对仍按 [Android 外壳第 9 节](android.md#9-验收) 验收。
