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
