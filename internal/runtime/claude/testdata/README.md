# Claude Code 测试录音

这里的录音来自真实的 Claude Code 2.1.325 会话（`claude -p --input-format stream-json --output-format stream-json …`，模型 haiku 或 sonnet），经过脱敏后给 `internal/runtime/claude` 的测试回放。

## 格式

- 每行一条 `{"t","dir","line"}`，`runtimetest.LoadRecording` 读取。
- `dir`：`out` 是 Bonfire 写给 CLI 的（回放时作为屏障），`in` 是 CLI 的 stdout，`err` 是 stderr。

## 改写过的内容

| 内容 | 改成 |
| --- | --- |
| 第一个会话 id | `00000000-0000-4000-8000-000000000001` |
| 其它会话 id（`/clear`、分叉） | `…-000000001001` 起 |
| Bonfire 发的用户消息 uuid | 按写出顺序 `…-000000000002`、`…-000000000003`… |
| Bonfire 发的控制请求 id | `req-1`、`req-2`… |
| 项目目录 | `/home/me/project`（编码后 `-home-me-project`） |
| 家目录、临时目录 | `/home/me`、`/tmp/claude-1000/` |
| 网关和私有模型名 | `Gateway`，非 Claude 模型从列表里删掉 |
| 个人技能、命令、agent | 删掉 |
| 记录里的 `attachment` 条目（CLAUDE.md、技能清单、提示词快照） | 只留 `uuid`、`parentUuid` 和类型，内容删掉；回退、分叉沿 `parentUuid` 链找位置，链不能断 |

测试里的 id 源（`seqIDs`）和请求编号按同样的顺序生成，所以回放时写出的 id 和录音对得上。
另外，`input_json_delta` 碎片合并成了一条，免得路径被拆开后漏过替换。

## 文件

| 文件 | 内容 |
| --- | --- |
| `basic_turn` | 握手 + 一轮纯文本 |
| `tools_write_edit` | Write、Edit（带 `structuredPatch`） |
| `permission_bash`、`permission_write` | 权限卡片，建议写进 `localSettings` / 切 `acceptEdits` |
| `ask_question` | AskUserQuestion |
| `plan_approve`、`plan_revise` | ExitPlanMode：一次写入批准并切模式；打回重写。启动是 `--model haiku --permission-mode plan`：`system/init` 报 haiku，写计划的 assistant 消息报 `claude-opus-5-5`，批准后的执行轮回到 haiku。这是 Claude Code 的行为，不是适配器改模型 |
| `interrupt`、`crash_midturn` | 中断；工具运行中被杀 |
| `busy_steer`、`queue_parts` | 忙时不带 priority（插话）、`later`（排队）、撤回 |
| `api_error` | 网络不通：`result.subtype` 仍是 `success`，`is_error` 为真 |
| `background_wake` | 后台任务结束后 CLI 自己开一轮 |
| `subagent_background`、`workflow` | 子 agent、后台任务、工作流进度 |
| `rewind_files` | 进程内 `rewind_files`；配套的记录在 `claude-config/projects/-home-me-project/` |
| `side_question` | `/btw`（`side_question` 控制请求） |
| `slash_commands`、`clear_reset`、`controls` | 本地命令和 `/compact`；`/clear` 换 id；`set_model` 等 |
| `image`、`thinking_summary` | 图片输入；`--thinking-display summarized` |

## 重新录

CLI 升级后协议有变时：

1. 用 spike 驱动重新录（不在仓库里）；
2. 用同样的规则脱敏、换 id；
3. 跑 `go test ./internal/runtime/claude/`，`TestContractSuite` 的第 13 项会检查脱敏；
4. 再跑一次真机测试：`BONFIRE_REAL_AGENTS=claude go test -run TestRealClaude ./internal/runtime/claude/`。
