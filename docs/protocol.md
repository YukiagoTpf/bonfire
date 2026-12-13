# Bonfire 协议

状态：2026-10-30 第一版定稿，之后按第 2.3 节只增不改；内容对到 2026-11-06 的代码（含队伍和简报第 5.7 节、电脑就绪第 5.8 节、添加电脑第 9.7 节、插件看板第 11.11 节）。整体设计见 `architecture.md`，名词也以那里为准。实现时以 `proto/` 里的定义为准，改动要同步回本文档。

## 1. 范围

Bonfire 里有五种连接：

| 连接 | 两端 | 载体 | 本文 |
| --- | --- | --- | --- |
| 客户端连接 | App ↔ firelink（hub） | WSS | 第 3–10 节 |
| 机器连接 | bonfire（daemon）↔ firelink | WSS，daemon 主动连出 | 第 11 节 |
| hub 串联 | 汇聚 hub ↔ 远端 hub | WSS（可跑在 tailcat 隧道上），汇聚 hub 主动连出 | 第 11.7 节 |
| 环境连接 | Windows 上的 daemon ↔ WSL 里的 daemon | `wsl.exe` 的 stdin / stdout | 第 11.4 节 |
| 本机连接 | hook 进程、`bonfire` 命令 ↔ 本机 daemon | 本机 socket | 第 12 节 |

Telegram bot 跑在 hub 进程里，直接调 hub 的内部接口，不走客户端连接。

## 2. 定义、编码和兼容

### 2.1 一份定义，生成三种语言

- 消息用 Protocol Buffers（proto3）定义，放在 `proto/bonfire/v1/`。时间一律是 Unix 毫秒（`*_ms`），第 13.5 节的实时活动例外。用 `buf generate` 生成代码：
  - Go：`protobuf-go`；
  - Swift：`swift-protobuf`；
  - Kotlin：Square Wire（纯 Kotlin，适合 Android）。

| 文件 | 内容 |
| --- | --- |
| `envelope.proto` | 信封 |
| `types.proto` | 共用的类型：机器、环境（含看板、就绪检查）、会话摘要（含简报、队伍）、条目、轮次、交互、错误 |
| `client.proto` | 客户端连接（第 3–8 节）、首页和队伍（第 5.7 节）、看板（第 11.11 节）、邀请（第 9.7 节）、推送登记（第 13.1 节） |
| `ledger.proto` | 项目、任务和账本（第 5.9 节）、Fire Keeper 的转交 |
| `daemon.proto` | 机器连接（第 11 节），含队伍请求（第 11.12 节） |
| `terminal.proto` | 终端（第 9.1–9.3 节、第 11.5 节） |
| `tunnel.proto` | 端口转发（第 9.6 节） |
| `hublink.proto` | hub 串联（第 11.7 节） |
| `live_activity.proto` | iPhone 的实时活动（第 13.5 节） |

- WebSocket 上传**二进制帧**，一帧一个 `Envelope`。
- 调试：日志级别用环境变量 `BONFIRE_LOG=debug`、`FIRELINK_LOG=debug`。把帧用 protojson 打成 JSON 的 `--trace` 开关还没做。

为什么不用 JSON + JSON Schema：

- 三种语言里，protobuf 的代码生成最成熟，`oneof` 正好表达「多种消息里的一种」。用 JSON Schema 生成的话，联合类型在 Swift 和 Kotlin 里都要手写。
- 终端帧是二进制字节，用 JSON 就得 base64，体积多三分之一。
- 字段编号天然要求「只增不改」，和第 2.3 节的兼容规则一致。

本机连接（第 12 节）例外，用每行一个 JSON：两端是同一个二进制，而且 hook 的输入输出本来就是 JSON。

### 2.2 信封

示意如下，准确定义以 `.proto` 为准：

```proto
message Envelope {
  uint32 v = 1;          // 协议大版本，现在是 1；只有不兼容的改动才加
  uint64 id = 2;         // 请求编号，发送方自己递增，从 1 开始；事件为 0
  uint64 reply_to = 3;   // 应答填被应答请求的 id
  Error error = 4;       // 应答失败时填
  oneof body {           // 每种请求、应答、事件各一个消息类型
    ClientHello client_hello = 100;
    ...
  }
}

message Error {
  string code = 1;       // 机器读，见第 10 节
  string message = 2;    // 给人看
  bool in_flight = 3;    // true：请求可能已经生效了，不要自动重试
  oneof detail {         // 和 code 对应的结构化详情
    SendRefusal refusal = 10;
    AlreadyResolved already_resolved = 11;
  }
}
```

- 请求和应答靠 `id` / `reply_to` 配对，两个方向都能发请求。
- 应答没有内容的请求回 `Ok`。
- 一条 WebSocket 连接上的帧是有序的。需要保序的操作（终端按键）发成事件，不发成请求：接收方可以并发处理请求，但事件按到达顺序处理。

`body` 的编号按用途分段：

| 编号 | 用途 |
| --- | --- |
| 100–199 | 握手和通用应答（`ClientHello` 100、`Welcome` 101、`DaemonHello` 102、`DaemonWelcome` 103、`Ok` 110） |
| 200–399 | 客户端连接：订阅和推送 200–206，分页 220–225，会话操作 240–279，首页和队伍 280–287，邀请 288–289，看板 `MoveCard` 290，Firelink 有新版 `HubUpdate` 291（第 3.6 节），完成会话或任务 295–296（第 5.12 节） |
| 400–599 | 机器连接：daemon 报的 400–407，hub 发给 daemon 的请求 420–429，队伍请求 `TeamRequest` 430、`TeamReply` 431（第 11.12 节），草稿恢复 `RestoreDraft` 432、`RestoreDraftResult` 433（第 8.4 节）。后两组由 daemon 发给 hub |
| 600–699 | 终端：客户端的 600–606，hub 发给 daemon 的 620–622；端口转发 640–644 |
| 700–719 | 登录请求（第 9.8 节）：`GetPairRequest` 700、`PairRequest` 701、`AnswerPairRequest` 702、`PairRequestsUpdate` 703（事件）、机器连接上的 `RequestLocalPairing` 704 和应答 `LocalPairingTicket` 705。和 950 段一样同时走客户端和机器连接 |
| 720–739 | hub 串联 720–723（`LinkAttention` 723） |
| 740–749 | 实时活动登记：现在只有 `RegisterLiveActivity` 740 |
| 760–779 | 电脑前有没有人：`InputIdleRequest` 760、`InputIdle` 761 |
| 780–799 | agent 的动作：现在只有停掉后台任务 `StopBackgroundTask` 780 |
| 800–849 | 无界面运行时（能力 `runtime`）：`ForkSession` 800（应答 `SessionSummary` 241）、`ListImportableSessions` 802、`ImportableSessionList` 803、`SideQuestion` 804、`SideQuestionReply` 805、`ReleaseSession` 806（应答 `Ok` 110）；`MoveToHeadless` 807 只在客户端和 hub 之间（能力 `headless_move`，第 5.11 节） |
| 850–899 | 项目、任务、账本与 Fire Keeper（第 5.9 节）。目录请求为 `BrowseFolders` 869、`FolderList` 870、`AddProject` 871、`CheckFolder` 872、`FolderCheck` 873，移除项目 `RemoveProject` 874 |
| 900–949 | 预留：信箱与队伍 v2 |
| 950–969 | 机器插件管理（第 11.13 节）。单独分段，因为它同时走客户端和机器连接，且与环境自己的 400 段请求分开协商 |
| 970–989 | Firelink 插件进程合同、agent 工具调用和 owner 审批（第 11.14 节） |

消息里后加的字段也有跳号的，比如 `Machine.hub_id` 50、`PushPrefs.summary` 70、`SessionSummary.turn_started_at_ms` 70、`AgentInfo.actions` 90、`AgentInfo.caps` 91、`Env.board` 30。

### 2.3 兼容规则

- 字段和消息只增不删；字段编号永不复用；删掉的字段标 `reserved`。
- 枚举值只增。老的一端读到不认识的枚举值时，按「未知」处理，不能当成默认值。
- **能力（capability）**：握手时双方各报一组字符串，比如 `terminal`、`tunnel`（全部见第 2.4 节）。
  - 能力只增不减。
  - 一端只在对方声明了某项能力之后，才发和这项能力有关的新消息或新枚举值。原因是老的一端会把不认识的 `oneof` 当成空消息。
- 收到不认识的 `oneof`：
  - 是事件，就忽略；
  - 是请求，就回 `unsupported`。

### 2.4 能力一览

定义在 `internal/protocol/caps.go`。

| 能力 | 谁报 | 意思 |
| --- | --- | --- |
| `effect_ids` | daemon（`DaemonHello`） | 启动和发消息按 hub 发来的 `effect_id` 落盘去重。见第 2.5 节。 |
| `terminal` | 客户端（网页、桌面、iOS、Android `ClientHello`）、hub（`Welcome`）、daemon（`DaemonHello`）、串联的两个 hub | 终端流（第 9 节） |
| `update` | daemon | 会自己更新，接 `UpdateDaemon`（第 9.5 节） |
| `tunnel` | daemon、串联的两个 hub | 端口转发（第 9.6 节） |
| `summary_push` | hub，配了 FCM 时 | 摘要推送（第 13.4 节） |
| `desktop_notify` | owner 桌面（`ClientHello`）、接受该能力的 hub（`Welcome`） | 在线桌面状态与通知投递（第 13.6 节） |
| `live_activity` | hub，配了 APNs 时 | iPhone 的实时活动，接 `RegisterLiveActivity`（第 13.5 节） |
| `avatars` | hub | 会话头像：接 `SetSessionEmoji`（第 5.2 节），有人设图的 HTTP 接口（第 5.3 节） |
| `titles` | hub | 会话名字：接 `SetSessionTitle`（第 5.5 节） |
| `invites` | hub，配置里写了 `url` 时 | App 里添加电脑和设备：接 `CreateInvite`（第 9.7 节），有一键装的 HTTP 接口（第 3.4 节） |
| `pair_requests` | hub（`Welcome` 只回报了此项的 owner；`DaemonWelcome` 都回）、iOS、Android、网页、桌面（`ClientHello`） | 登录请求：hub 接 `POST /v1/pair/requests`、`RequestLocalPairing`；owner 客户端收 `PairRequestsUpdate`，能发 `GetPairRequest`、`AnswerPairRequest`（第 9.8 节） |
| `hub_update` | iOS、Android（`ClientHello`） | Firelink 有新版时，hub 给它推 `HubUpdate` 事件（第 3.6 节） |
| `briefs` | hub | 简报和首页：会话摘要带 `brief`、`attention`，轮次带 `digest`；接 `SetSessionMuted`、`ArchiveSession`、`GetAttentionRules`、`AttentionRules`（第 5.7 节） |
| `teams` | hub（`Welcome` 和 `DaemonWelcome` 都报） | 队伍：App 能发 `StopTeam`、`AskKeeper`、`TakeOver`（第 5.7 节）；daemon 能发 `TeamRequest`（第 11.12 节） |
| `restore_draft` | hub（`DaemonWelcome`） | 接收 daemon 从终端取回的草稿（第 8.4 节） |
| `stall` | daemon（`DaemonHello`） | 报卡住：`DaemonSession.stalled_since_ms`、`stall_step`（第 5.10 节） |
| `trouble` | hub（`Welcome`） | 卡住和中断：会话摘要带 `trouble`，任务有 `interrupted`；接 `NudgeSession`、`ResolveTrouble`（第 5.10 节）。没有这一项时客户端不显示这几个按钮 |
| `board` | 插件（`DaemonHello`） | 插件报看板，接 `MoveCard`（第 11.11 节）。只在插件和 daemon 之间，daemon 自己不报 |
| `runtime` | daemon（`DaemonHello`）、hub（两种 Welcome）、网页与桌面（`ClientHello`） | 无界面运行时：结构化 `AgentCaps`、`INTERACTION_VIA_RUNTIME`、表单交互 `FormRequest` 和 800–849 号段请求（第 7.1、8.5、11.1 节） |
| `fleet_resume` | 网页、桌面、Android、iOS（`ClientHello`），hub 在 `Welcome` 中回给声明此能力的客户端 | 按 `changes.seq` 有界续传、缺口重订（第 5 节） |
| `ledger` | hub（两种 Welcome）、daemon（`DaemonHello`）、网页、桌面、iOS（`ClientHello`） | 项目和任务的 fleet 字段、账本请求和订阅。hub 的 `DaemonWelcome` 接受 `repo_key`；daemon 的 `DaemonHello` 支持在运行时直接启动 Fire Keeper（第 5.9 节） |
| `add_project` | 客户端和 daemon 握手时声明 | hub 支持 `ledger` 时在 `Welcome` 中回给声明此能力的 owner。支持的环境在 `EnvInfo.caps` 中列出 `folders`（第 5.9 节） |
| `remove_project` | 客户端握手时声明 | hub 支持 `ledger` 时在 `Welcome` 中回给声明此能力的 owner。没有这一项时客户端不显示「移除项目」（第 5.9 节） |
| `folders` | herdr 和运行时环境，含在线 WSL | 此环境接受 `BrowseFolders`、`CheckFolder`。插件环境省略此项 |
| `user_leaders` | 网页、桌面、iOS、Android（`ClientHello`）、hub（仅对报了此项的 owner 回 `Welcome`） | 用户开的 Leader 和客户端开会话时的 worktree：`StartSession.role = LEADER`、`StartSession.worktree`、`SessionSummary.user_driven`、`.worktree`，接 `ResolveWorktree`（第 5.12 节）。没有这一项时客户端不显示「Leader」和「新开 worktree」 |
| `task_groups` | Web、Apple 的 `ClientHello`，hub 仅对报了此项的 owner 回 `Welcome` | 加入已有任务、完成会话或任务（第 5.12 节） |
| `user_workers` | Web、Apple 的 `ClientHello`，hub 仅对报了此项的 owner 回 `Welcome` | 指定 Leader 开 Worker（第 5.12 节），`StartSession.parent_session_id` 和 `SessionSummary.user_driven` |
| `worktrees` | 运行时环境（`EnvInfo.caps`） | 此环境接受 `StartSession.worktree` 和 `RemoveWorktree`（第 5.12 节）。没有这一项时客户端不显示「新开 worktree」，hub 也不转 |
| `ledger_sync` | daemon（`DaemonHello`）、hub（`DaemonWelcome`） | 仓库根目录、项目上下文和 Git 提交流水（第 5.9 节） |
| `fire_keeper_swap` | 网页、桌面、iOS、Android（`ClientHello`）、hub（仅对报了此项的 owner 回 `Welcome`）、daemon（运行时的 `EnvInfo.caps`） | 更换 Fire Keeper 的启动配置和查看进度（第 5.9 节） |
| `headless_move` | 网页、桌面、iOS、Android（`ClientHello`）、hub（仅对报了此项的 owner 回 `Welcome`）、daemon（运行时的 `EnvInfo.caps`） | 把终端会话切到无头运行时：`MoveToHeadless` 和 `SessionSummary.headless_move`（第 5.11 节） |
| `plugins` | daemon（`DaemonHello`）、hub（`DaemonWelcome`；`Welcome` 仅对报了此项的 owner 回）、网页、桌面、iOS、命令行（`ClientHello`） | 机器插件目录、管理请求和审计（第 11.13 节） |
| `hub_plugins` | daemon（`DaemonHello`）、hub（`DaemonWelcome`；`Welcome` 仅在开了插件宿主且 owner 客户端报了此项时回）、网页、桌面、iOS、命令行（`ClientHello`） | Firelink 插件目标、agent 工具和 owner 审批（第 11.14 节） |
| `spaces` | hub（`Welcome`）、iOS、Android、桌面（`ClientHello`） | 空间中转：`FleetUpdate.spaces`（`LinkedSpace`）、链路事件 `LinkAttention`（第 11.7 节，`spaces.md`） |

- 串联时两个 hub 只报、只认 `terminal` 和 `tunnel`（第 11.7 节）。`LinkAttention` 是事件，老的一端忽略。
- 某种 agent 在某台电脑上能做什么（排队、回退、停后台任务）不是能力，是 `AgentInfo.actions`（第 11.1 节）。
- 插件的环境能做什么也不是能力，是 `EnvInfo.caps`（第 11.11 节）。

### 2.5 命令回执和待办

一项操作生成一个随机编号。重试原操作沿用编号，换内容或另开一次要换编号。`Envelope.id` 只用于本次连接上的请求应答。连接断开后可以用新的信封重试原命令。

| 请求 | 字符串字段 | hub 在哪个范围内去重 |
| --- | --- | --- |
| `StartSession` | `request_id = 30` | 请求设备和操作 |
| `AskKeeper` | `request_id = 8` | 请求设备和操作 |
| `TeamRequest` 的 `spawn`、`send`、`escalate` | `request_id = 3` | daemon 认证的调用会话和操作 |
| `SendMessage` | 沿用 `client_msg_id = 4` | 目标会话 |

- 编号最长 512 字节。CLI 的 `start`、`keeper` 和上面三个 `team` 命令可传 `--request-id`。需要跨进程重试时，第一次就传入并保存。Web 和 iOS 在构造请求时生成编号。
- 老客户端没传或传空时，hub 每次生成新编号。可恢复已受理的操作，但认不出客户端重新发起的另一次请求。老 hub 会忽略新增字段，无法保证重试去重。
- hub 按范围和编号找回执。正在执行则等同一份结果。完成后回原应答或原错误，包括 `KeeperReply.started`。只有普通消息明确未写入的拒绝允许沿用 `client_msg_id` 再尝试。`in_flight` 或 `delivery=unknown` 不会自动重打。
- hub 把状态、回执、递增的 `changes.seq` 和待办一起写入 SQLite。提交后再推送。每个会话按待办顺序执行。发送限 15 秒，启动限 30 秒，建工作树限 120 秒。结果命令的编号为 `result/<待办 id>`。结果和下一条待办同一次提交。
- hub 启动时和此后每小时清理一次。保留最近 10,000 条变更，删除保存超过七天的完成和可重试回执。待处理的命令和仍有关联待办的命令一直保留。待办随结果提交删除。回执过期后再用同一编号可能重新执行。
- 对端 `DaemonHello` 声明 `effect_ids` 时，hub 派发 `StartSession.effect_id = 31` 或 `SendMessage.effect_id = 10`。只有 hub 能赋值。重复投递沿用原待办编号。连接丢失或超时，支持该能力的直连 daemon 最多尝试三次。对已尝试投递的待办，从本次待办入库起满 24 小时或能力消失，按不确定处理。尚未尝试的待办继续等目标上线。
- 旧 daemon 和串联连接继续使用原 RPC。若已经尝试投递但结果丢失，hub 不再自动投递。老版本无法根据待办编号找回结果。
- daemon 用编号的哈希作文件名。先写执行中标记，再用原子替换保存应答。Unix 系统重命名后还要同步所在目录。完成的回执通常保留七天，按小时在访问时清理。每个回执目录上限为 32,768 条、128 MiB，单条 2 MiB。容量不足时，按执行开始时间从早到晚淘汰超过 24 小时的已完成回执。执行中标记和恢复窗口内的回执受保护。没有足够的可淘汰回执时拒绝新操作。重启只找到执行中标记，或无法保存最终结果时，返回 `in_flight`，先到会话核对。外部程序的执行和落盘之间仍有这个窗口。

## 3. 客户端连接

### 3.1 建立连接

- 地址是 `wss://<hub>/v1/client`，端口由部署决定。
- 认证放在升级请求的头里：`Authorization: Bonfire <token>`。故意不用 `Bearer`，避免被通用中间件误处理。
- 浏览器设不了这个头，改用 cookie，见第 3.7 节。
- 桌面用原生设备 token，由主进程给 WebSocket、附件和头像请求加认证头。配对和握手的 `platform` 都是 `desktop`。一台桌面可独立连接多个 Firelink，握手时核对每个空间的 `hub_id`。见 [桌面端](desktop.md)。
- Android 的 WebView 经原生桥复用当前空间的一条连接。原生保存设备 token 并加认证头，页面处理协议。配对和握手的 `platform` 都是 `android`。见 [Android 外壳](android.md)。
- 连接建立后 15 秒内必须收到 `ClientHello`，否则断开（4401）：

| 字段 | 说明 |
| --- | --- |
| `protocol_version` | 1 |
| `app_version`、`platform` | `ios`、`ipados`、`android`、`cli`、`desktop`、`web`（浏览器，第 3.7 节）…… |
| `device_id` | 配对时 hub 分配的 |
| `capabilities` | `ClientHello.capabilities` 按端报。网页：`runtime`、`terminal`、`ledger`、`plugins`、`hub_plugins`、`fire_keeper_swap`；桌面在此之上加 `spaces`、`desktop_notify`；Android 外壳在网页能力上加 `spaces`；iOS：`terminal`、`hub_update`、`ledger`、`plugins`、`hub_plugins`、`spaces`；命令行：`plugins`、`hub_plugins`（见第 2.3、2.4 节） |
| `drops` | 上次连上以后，这个 App 的连接都是怎么断的，最多 10 条，见第 3.5 节。可以不填 |

- hub 回 `Welcome`：

| 字段 | 说明 |
| --- | --- |
| `hub_id`、`hub_name` | 见 `architecture.md`「多 hub」 |
| `server_version`、`capabilities` | `capabilities` 固定带 `terminal`、`avatars`（第 5.2、5.3 节）、`titles`（第 5.5 节）、`teams`、`briefs`（第 5.7 节）、`runtime`、`ledger`（第 5.9 节）、`spaces`（第 11.7 节）；配置里写了 `url` 加 `invites`（第 9.7 节）；配了推送加 `summary_push`（第 13.4 节）/ `live_activity`（第 13.5 节）；owner 桌面报了 `desktop_notify` 才回这一项（第 13.6 节）；owner 且客户端报了才回 `plugins`（第 11.13 节），hub 开了插件宿主且客户端报了才再回 `hub_plugins`（第 11.14 节） |
| `role` | 这个 token 的角色，见 `architecture.md`「配对和认证」 |
| `device_id` | 这台设备在 hub 上的 id |
| `update` | 有比这台 hub 新的 firelink 时：`HubUpdate{version, build}`。只给 owner 设备，没有时不设。见第 3.6 节 |

- 已经握过手再发 `ClientHello` 回 `invalid`；没握手就发别的请求回 `unauthenticated`。

### 3.2 保活和重连

数值沿用 cindy device-link 的经验值（Apache-2.0）：

- 客户端每 20 秒发一次 WebSocket ping，连续 3 次没回 pong 就当连接已断。收到任何帧都重新计数。
  - 网页（`web`）、桌面（`desktop`）和 Android WebView（`android`）的共享连接用应用层探测：安静 20 秒就发一个 `GetAttentionRules{}`（hub 从内存回，任何角色都能发），60 秒什么帧都没收到就当已断。回到前台时同样发它，3 秒没有任何帧就重连（`web-ui.md` 第 8.2 节）。
- hub 给 App 每 15 秒发一次 ping，20 秒没有 pong 就断开；给机器每 30 秒一次，60 秒没有就断开。App 的连接死了 hub 还不知道时，它仍算「在前台」：hub 不给这台设备推送，这时做完的一轮也会被记成看过（`architecture.md` 第 6.4 节），所以 App 的要查得快。
- 同一台设备的 App 握手成功时，hub 关掉这台设备之前的连接（1001）：App 一个 hub 只开一条，旧的就是已经死了、hub 还没发现的。命令行（`platform` 以 `cli` 开头）可以同时开几条，不受影响；浏览器（`web`）的几个标签页共用一个 cookie，也可以同时开着。
- 重连间隔：从 1 秒起翻倍，最长 30 秒，每次乘一个 0.7–1.0 的随机系数。连接稳定 10 秒后，间隔重置。
  - 收到 1013（hub 过载）时，下一次至少等 5 秒。
- 断线不到 5 秒时，界面上不提示「连不上」。
- iOS 回到前台、下拉刷新时，先 ping 一下现有的连接。3 秒没有 pong 就当它已断，马上重连。
- Android 外壳进后台 60 秒后由原生挂起拨号，回前台时由页面触发探测或重连（`android.md` 第 5.3 节）。
- iOS 进后台 20 秒后 App 自己关掉连接（推送接手）。回前台时取消这个计时；到点时看 App 现在在不在后台，不看计时开始时的状态（`ui-polish.md` F14）。
- 这样在后台关掉的连接只是挂起：回前台时重连；前台里来了请求（发消息、回答卡片……）也先重连，按下面「先等连接，最多 10 秒」。移除 hub、重新配对、被 hub 拒绝的连接永远不再拨。断线记录里两种都记成 `stopped`（第 3.5 节）。
- iOS 回到前台、或者上一条连接没握手成功时，下一次拨号前先清掉系统缓存的连接（`URLSession.flush`）：后台时系统留着的那条可能已经死了，每次拨号都立刻失败（`ui-polish.md` F14）。
- iOS 的 WebSocket 一条消息默认最多收 1 MB，超了就断。App 把上限调到 4 MB（hub 一帧最多 2 MB，第 10 节）。
- 重连期间发的请求先等连接，最多 10 秒。连接没能写出去的请求，重连后再发一次；写出去了、没等到回复的不重发（可能已经执行）。
- hub 给每个客户端一个发送队列（1024 条）：
  - 队列满了就断开它（1013），客户端重连后从 `since` 补；
  - 一条消息 45 秒还没写出去也断开（日志里是 `hub: write failed`，第 3.5 节）。慢的蜂窝网络上一页轮次要写一会儿，所以给得宽；对方还在不在由 ping 管。

### 3.3 关闭码

| 码 | 含义 | 客户端怎么办 |
| --- | --- | --- |
| 4400 | 协议版本不兼容 | 提示升级，不再重连 |
| 4401 | 没有认证、token 无效，或握手超时 | 提示重新配对，不再重连 |
| 4409 | 同一台机器开了新连接，旧的被挤掉（机器连接，第 11.1 节；App 的旧连接收 1001，第 3.2 节） | 不重连 |
| 4410 | 设备已被撤销 | 删掉本地凭据，不再重连 |
| 4429 | 连接数超限 | 按退避重连 |
| 1013 | hub 过载 | 按退避重连，至少等 5 秒 |

### 3.4 HTTP 接口

除了下面这些，其它都走 WSS：

| 方法和路径 | 认证 | 说明 |
| --- | --- | --- |
| `GET /v1/health` | 不需要 | `{"ok":true}`；数据库连不上回 503 `{"ok":false}`。不返回版本号和 hub id，原因见 `architecture.md` 第 13.5 节。版本号在握手的 `Welcome` 里给 |
| `POST /v1/pair` | 配对码 | 见 `architecture.md`「配对和认证」；同源或 `[web] allowed_origins` 白名单内的网页端见第 3.7 节 |
| `POST /v1/pair/requests` | 不需要 | 登录请求（第 9.8 节）。请求体 `{"name","platform","os"}`，`platform` 现在只收 `desktop`。回 201 `{"request_id","secret","match_code","expires_at_ms"}`，`Cache-Control: no-store`。同一地址 10 分钟最多 5 个、全 hub 最多 20 个待批，多了回 429。旧 hub 未实现该端点，可能因网页的 `GET /` 路由回 405，或者回 404 |
| `POST /v1/pair/requests/{id}/wait` | 请求体里的 `secret` | 等批准，最长挂 25 秒。回 200 `{"state":"pending"}`、`{"state":"denied"}`，或者批准后的 `{"state":"approved","token","device_id","role","hub_id","hub_name"}`。token 只给一次，给完请求就删掉。`secret` 不对回 401，计入配对失败限频；过期、不存在回 404 |
| `POST /v1/ws-ticket` | `Authorization: Bonfire <token>`（owner 或 limited 的 `web` 设备） | 换一张供跨域浏览器升级 `/v1/client?ticket=` 使用的一次性随机票据：`{"ticket", "expires_at_ms"}`，`Cache-Control: no-store`。必须带本 hub 同源或 `[web] allowed_origins` 白名单内的 `Origin`（缺失或不符回 403）；30 秒有效、仅用一次、严格绑定设备与签发时的 `Origin`，不接受 cookie、机器、hublink 或非 `web` 平台 token。见第 3.7 节 |
| `POST /v1/web/logout` | 浏览器的 cookie | 浏览器退出：吊销这台设备、清掉 cookie，回 204。见第 3.7 节 |
| `POST /v1/uploads?session=<机器>/<环境>/<会话>&name=<文件名>` | owner、limited 设备的 token，或浏览器的 cookie（第 3.7 节，下同） | 发给 agent 的文件（`features.md` 第 4.2 节）。请求体就是文件，`Content-Type` 写类型。hub 存好后马上分块交给那台机器（第 11.8 节），机器收齐了才回 201：`{"blob_id","name","mime","size"}`。图片超过 20 MB、视频超过 500 MB、其它超过 100 MB 回 413；hub 放不下回 507；机器离线回 503；交给机器时出别的错回 502；会话不存在回 404；hub 关掉了文件区回 404。文件名会被清理：去掉目录，空白换成 `_`，去掉 Windows 不认的字符，最长 120 字节。<br>新建会话的首条消息带的文件，会话还没有：用 `env=<机器>/<环境>` 代替 `session`（2026-11-04），只有 owner 能用（不是回 403），环境不在线回 503，`env` 写错回 400。daemon 先放在暂存目录，`StartSession{attachments}` 时交给新会话（第 8.3 节） |
| `GET /v1/blobs/{id}?session=<机器>/<环境>/<会话>` | 客户端设备的 token 或 cookie | 文件：发过的附件、对话记录里的图。`id` 是内容 SHA-256 的前 32 位十六进制。hub 没有时按 `session` 去那台机器取一次（第 11.8 节），之后存着；机器离线回 503，机器上也没有回 404，超过 512 MB 回 413，hub 放不下回 507，取的时候出别的错回 502；机器的 token 回 403。支持 `Range`；`ETag` 是 `"<id>"`，内容不会变，`Cache-Control: private, max-age=31536000, immutable`。带 `Content-Security-Policy: sandbox`，不会被当成网页执行 |
| `PUT /v1/personas/{family}` | owner 设备的 token 或 cookie | 导入或换掉一个模型家族的人设图（第 5.3 节）。请求体就是图：PNG、JPEG 或 WebP，按文件头认，`Content-Type` 不管；最大 512 KB。成功回 200：`{"family","image_id","mime","size","updated_at_ms"}`。不是 owner 回 403；家族名不对回 400；不是这三种图回 415；太大回 413；已经有 64 个、又是新的家族回 409 |
| `DELETE /v1/personas/{family}` | owner 设备的 token 或 cookie | 删掉这个家族的图，回 204；没有回 404 |
| `GET /v1/personas/{family}` | 客户端设备的 token 或 cookie | 这个家族的图。`ETag` 是 `"<image_id>"`，`Cache-Control: private, no-cache`，带 `If-None-Match` 回 304；没有回 404。带 `Content-Security-Policy: sandbox` |
| `GET /v1/app/latest?platform=android` | token（任何角色） | 最新版本。`platform`、`build`（递增整数）、`version`、`commit`、`notes`、`size`、`sha256`（小写十六进制）、`published_at_ms`。平台是 `android`、`ios`、`bonfire-<系统>-<架构>`、`holder-<系统>-<架构>`、`desktop-darwin-arm64`、`desktop-windows-amd64`。bonfire 和 holder 支持 `darwin-arm64`、`darwin-amd64`、`linux-amd64`、`linux-arm64`、`windows-amd64`。后三类还带 `sums`、`sums_sig`（`SHA256SUMS` 原文及 Ed25519 签名，都是 base64）。桌面另带 `dist_manifest`（`dist.json` 原文的 base64），由 `SHA256SUMS` 覆盖，用来验证 build、桌面版本名和提交号。旧 hub 或 `firelink release -unsigned` 发布的 bonfire、holder 可能没有签名。未知平台回 400。无版本或未配发版目录回 404 |
| `GET /v1/app/{platform}/{build}/package` | token（任何角色） | 安装包。桌面文件名为 `desktop-darwin-arm64.zip` 和 `desktop-windows-amd64.exe`。支持 `Range` 续传，`ETag` 是 `"<sha256>"`，可以配 `If-Range`。已经被清掉的版本回 404 |
| `POST /v1/app/releases` | owner 设备的 token | 发版。`multipart/form-data`，先 `meta`（JSON，含 `platform`、`build`、`version`、`commit`、`notes`），后 `package`。bonfire、holder、桌面须提交 `sums`、`sums_sig`，桌面还须提交 `dist_manifest`（同 `latest`）。签名、安装包或桌面元数据校验失败回 400。非 owner 回 403。bonfire、holder、桌面还须打开 `releases.bonfire_uploads`，默认只允许在 hub 本机运行 `firelink release`。build 未增加回 409。包超过 512 MB 回 413。成功回 201，大小、哈希和发布时间由 hub 写入 |
| `GET /v1/app/ios/{build}/manifest.plist?t=` | 票 | iOS 的安装清单，给 `itms-services://` 用。系统下载时不带 token，所以用票：App 先用 token 换一张（下一行）。清单里安装包的地址也带这张票：`/v1/app/ios/{build}/package?t=`。票不对、过期、不是这一版的回 401，计入失败限频 |
| `POST /v1/app/ios/{build}/ticket?bundle_id=` | token（任何角色） | 换上一行用的票：`{"ticket", "expires_at_ms"}`。只对这一版有效，10 分钟内可以用几次（清单一次，安装包可能分段续传）。`bundle_id` 是 App 自己的，写进清单。`bundle_id` 没给或不对回 400；没有这一版回 404。票放在内存里，hub 重启就失效 |
| `GET /v1/install/{code}` | 一次性码（在路径里） | 一键装电脑的 sh 脚本（macOS、Linux），第 9.7 节。`code` 要是没用过、没过期的**机器**码；下载脚本**不用掉**码，脚本里的 `bonfire kindle` 才用掉。码不对、过期、用过或不是机器码都回 401，计入失败限频；hub 配置里没写 `url` 回 404。`Content-Type: text/plain; charset=utf-8`，`Cache-Control: no-store` |
| `GET /v1/install/{code}.ps1` | 同上 | 同上，Windows PowerShell 的脚本 |
| `GET /v1/install/{code}/bonfire/{platform}` | 同上 | 脚本下载的程序：这个平台最新的 bonfire（`bonfire-<系统>-<架构>`，同 `/v1/app/latest`）。不用掉码。没有这个平台的版本回 404。支持 `Range`，`ETag` 是 `"<sha256>"` |
| `CONNECT <host>:<port>` | 本 hub 的 owner / limited 设备，`Proxy-Authorization` | 中转到 `[[links]]` 里 `relay = true` 的空间（第 11.7 节）。标准 HTTPS 代理。目标是空间自己的 `host:port`（缺省端口 443），也认 `<hub_id>:443`。认证：`Basic` base64(`<device_id>:<token>`)，也认 `Bonfire <token>`。`CONNECT` 没有 401：缺代理认证头、机器或 hublink 回 407（只计入该地址失败次数）；token 无效或 `device_id` 对不上回 407（计入该地址与全局）；已吊销回 407（不计入），统一带 `Proxy-Authenticate: Basic realm="bonfire-relay"`，失败超限回 429 `too many attempts`；已认证但目标无 `relay = true` 链路或该链路已关闭、drop、revoke 回 403 `space not configured`；拨不回去或解析地址被拒（回环、链路本地、未指定、多播；tailcat 本机转发除外）回 502 `space unreachable`；查库失败或监听不能劫持连接回 500；并发超限回 429 `too many relays` |

这几个接口的错误体都是 `{"error": "..."}`（`CONNECT` 是纯文本）；token 不对回 401，和 WebSocket 认证一起计入失败限频。「token（任何角色）」不含 `hublink`：串联的 token 调 HTTP 接口一律 401（第 11.7 节）。`CONNECT` 只认 `Proxy-Authorization`，不认 `Authorization`。个人 hub 的凭据只放在代理认证头里，不放进隧道内的请求头。

hub 上的文件 7 天没人取就删；总量满了（默认 2 GB，配置 `files_max_mb`）先删最久没人取的。

App 的更新流程见 `architecture.md` 第 14.3 节。

`POST /v1/pair` 用 JSON：

- 请求：`{"code": "<一次性码>", "platform": "darwin"}`。
- 成功（200）：`{"hub_id", "hub_name", "device_id", "role", "token"}`。`role` 是 `machine`、`owner`、`limited` 或 `hublink`（hub 串联，第 11.7 节）。`Cache-Control: no-store`。
- `platform` 是 `web`（浏览器）时：只收 owner、limited 的码；同源 `Origin` 时体里没有 `token`（放在 `HttpOnly` cookie 里）；来源在 `[web] allowed_origins` 白名单内且跨域时，不写 cookie，把 `token` 放在 JSON 体里供网页本地存为额外空间凭据。见第 3.7 节。
- `platform` 是 `desktop` 时同样只收 owner、limited 的码。成功在响应体返回 token。用机器码或串联码回 403，原码仍可用。
- 失败：401（码不对、过期或已用过）、400（请求格式不对）、403（请求带了既非本 hub 同源也不在白名单内的 `Origin`，不限 `platform` 且不查码不消耗码；或允许跨域来源提交了非 `web` 平台；或浏览器和桌面提交了非设备码）、429（失败太多）。错误体是 `{"error": "..."}`。
- 同一个地址 10 分钟内失败 10 次后，这个地址的配对和 WebSocket 认证都回 429，直到这 10 分钟过去。地址是对方的 IP；hub 在代理后面（`tls.mode = "proxy"`）时，是代理放在头里的客户端地址，只认本机来的连接（`architecture.md` 第 13.1 节）。一个地址的失败不会把别的地址锁掉。
- 另有一道针对猜凭证的总闸：10 分钟内，出示了但配对不上的码或 token（除一键装脚本入口按格式检查外不要求形状合法）以及未识别的 cookie 合计 100 次，之后再猜（没带上有效凭证）回 429。空请求、没带 token 的，只算进这个地址自己的 10 次，不算总闸。带了**有效**凭证的请求（配对码、设备 token、cookie、安装票、中转 `Proxy-Authorization`）一律放行，总闸锁不住机主。已吊销的 token 仍不算猜；浏览器过期 cookie 同一窗口里同一个值只算一次（第 3.7 节）。

WebSocket 认证失败时，hub 先完成升级，再用关闭码告诉对方原因（第 3.3 节），这样客户端和 daemon 知道不要再重连。hub 怎么 ping 见第 3.2 节。

### 3.5 断线记录

为了查 App 为什么老断（`ui-polish.md` F14），两边都记下每条连接是怎么断的。只进日志，不影响行为。

hub 在每条连接（App 和机器都算）结束时记一行 `link closed`：

| 字段 | 说明 |
| --- | --- |
| `kind`、`ip`、`lasted` | 哪种连接、对方地址（App 经代理时是代理出口；hub 在 `proxy` 模式时取代理给的客户端地址，第 3.4 节）、连了多久 |
| `why` | 谁断的、怎么断的：`hub: ` 开头的是 hub 断的，比如 `hub: ping timeout`、`hub: too slow (1013)`、`hub: write failed`、`hub: replaced by a newer connection (1001)`、`hub: no hello (4401)`、`hub: protocol version (4400)`；`peer closed <码> "<原因>"` 是对方正常关的；其它是读的时候出的错（比如连接被重置） |
| `quiet` | 多久没收到对方的消息（ping、pong 不算） |
| `pong_ago`、`rtt`、`max_rtt` | hub 的 ping 最后一次收到 pong 是多久前，最近和最慢的往返时间 |
| `in`、`out`、`out_bytes`、`max_out` | 收发了几条消息、发了多少字节、发过最大的一条多大 |
| `platform`、`app`、`foreground` | App 才有：平台、版本，断的时候在不在前台 |

另外：

- 发出去的一条超过 1 MB 时记一行 `big frame`（大小、消息种类）。iOS 的 WebSocket 默认一条最多收 1 MB，超了就断。
- ping 的往返超过 5 秒时记一行 `slow pong`。

App 在下一次 `ClientHello` 里带上自己看到的（`drops`，`LinkDrop`），hub 每条记一行 `app drop`：

| 字段 | 说明 |
| --- | --- |
| `conn` | App 启动以来的第几条连接 |
| `opened_at`、`closed_at` | 毫秒时间戳。日志里换算成 `ago`（多久前断的）和 `lasted`（连了多久） |
| `reason` | App 这边看到的原因：`receive failed: <系统给的错误>`、`no pong`（20 秒一次的 ping 连着 60 秒没回）、`foreground check`（回前台时 3 秒没回 pong）、`send failed: <错误>`、`hello failed: <错误>`、`stopped`（App 自己关的，比如进后台） |
| `close_code` | hub 发来的关闭码，没有是 0。日志里这一项叫 `code` |
| `network` | 连上和断开时的网络：`wifi`、`cellular`、`wired`、`none`，开着 VPN（比如 Clash）加 `+vpn`；中途变了写成 `wifi->cellular` |
| `foreground`、`welcomed` | 断的时候在不在前台；这条连接有没有握手成功 |

目前只有 iOS 发 `drops`。文字最长记 200 字节。

### 3.6 Firelink 有新版

hub 不自己换程序，只告诉 owner 设备，由人在服务器上 `sudo firelink update`（`architecture.md` 第 14.1 节，`deploy.md` 第 1.4 节）。

**hub 怎么查**：

- 启动后 3–5 分钟查一次，以后每天一次，再加 0–2 小时的随机数（`internal/hub/hub_update.go`）。
- 地址是配置里的 `[update] url`，默认是项目的 GitHub Release。`[update] check = false` 就不查。
- 下载 `SHA256SUMS`、`SHA256SUMS.sig`、`dist.json`（`internal/hubupdate`）：签名要对上编进程序的公钥，`dist.json` 要对上 `SHA256SUMS`，`build` 要比自己的大，才算有新版。
- 没签名、签名对不上、404（仓库还没公开时就是这样）、连不上，都只记 debug 日志。
- 本地编译、没有 build 号的 hub 不查。
- 找到新版时日志记一行 `a newer firelink is out`。结果只在内存里，重启后重新查。

**怎么告诉 App**：

| 消息 | 什么时候 | 给谁 |
| --- | --- | --- |
| `Welcome.update` | 握手时已经知道的新版：`HubUpdate{version, build}`；没有时不设 | owner 设备 |
| `HubUpdate` 事件 | 查的结果变了。`build` 是 0 表示没有了（比如 hub 已经换成这一版） | 已连着、报了 `hub_update` 的 owner 设备 |

- limited 设备都收不到。
- 没报 `hub_update` 的（老 App、命令行客户端）只在握手时拿到。
- iOS 在当前空间的「管理」里显示「Firelink 有新版」，点开是要在服务器上运行的命令（`layout.md` 第 12.3 节）。

### 3.7 浏览器

网页客户端（`apps/web`）在浏览器里跑。浏览器给 WebSocket 升级请求设不了 `Authorization` 头，所以浏览器用 cookie 认证（2026-11-28，`internal/hub/web.go`）。

**配对**：

- `POST /v1/pair`，`"platform": "web"`：
  - 同源配对：必须带同源 `Origin`（下面「同源」），只收 owner、limited 的码，成功后回 200，token 只在 `__Host-bonfire` cookie 里、响应体不带 token；
  - `[web] allowed_origins` 里的跨域来源：同样只接受 `platform: "web"` 的 owner、limited 码，不设 cookie，响应体返回 `token`（见下面「多空间跨域」）；
  - 其它来源和机器码、hublink 码均回 403（码不用掉，还能拿去正常配）。
- cookie（同源成功时发出）：

```
Set-Cookie: __Host-bonfire=<token>; Path=/; Max-Age=34560000; HttpOnly; Secure; SameSite=Strict
```

- `Max-Age` 是 400 天，浏览器的上限。
- `HttpOnly`：页面的脚本读不到 token。`__Host-`：浏览器只在 `Secure`、`Path=/`、不带 `Domain` 时收它，别的子域名设不了、也盖不掉。
- 设备在 hub 上记成 `platform = web`。`firelink devices`、`firelink revoke` 照常用。
- 浏览器已经带着一个有效的 cookie 又配对：新的配好以后，吊销 cookie 原来那台设备（它开着的连接 4410）。不然旧 token 没人拿着、却一直有效。配对失败时不动旧的。

**哪里认 cookie**：

| 接口 | `Origin` |
| --- | --- |
| `GET /v1/client`（WebSocket） | 必须带，必须同源 |
| `POST /v1/uploads`、`PUT /v1/personas/{family}`、`DELETE /v1/personas/{family}`、`POST /v1/web/logout` | 必须带，必须同源 |
| `GET /v1/blobs/{id}`、`GET /v1/personas/{family}` | 可以不带（`<img>` 不带）；带了就必须同源 |

- 请求带了 `Authorization` 头就只看头，不看 cookie。
- 只认 `platform = web` 的设备的 token：App、命令行的 token 放进 cookie 不认，机器、hublink 的更不认。
- 别的接口（`/v1/daemon`、`/v1/hublink`、App 更新、发版）不认 cookie。
- 浏览器带了 `Sec-Fetch-Site` 时，只收 `same-origin`、`none`。`same-site` 也拒：同一个主域名下别的子域名的页面，cookie 照样会带上（SameSite 只看主域名），但不能拿 hub 的图。
- `Origin` 不对回 403；WebSocket 在升级前就回。cookie 里的 token 不对：HTTP 回 401；WebSocket 先升级再用关闭码（4401，吊销了是 4410，第 3.3 节）。
- 403 计入第 3.4 节的失败限频；401 怎么算见下面。
- cookie 里的 token 不对、已吊销时，回应里同时清掉 cookie（`Max-Age=0`，WebSocket 在 101 的回应里），浏览器就不再带它。
- 失败限频（第 3.4 节）：
  - 已吊销的 token 不算失败：它不是猜的；
  - 不认识的 token（比如 hub 的数据库换回了旧的）同一个 10 分钟里只算一次：一页上的十几张图会同时带着它来；
  - 每次换一个值来猜的，照样每次都算。
  - App 用的 `Authorization` 头不变：吊销的、不对的都照旧每次算一次。
- 连上以后和 App 一样，`ClientHello` 的 `platform` 写 `web`。几个标签页可以同时连着，不互相挤掉（第 3.2 节）。看的是配对时记下的 `platform = web`，不是 `ClientHello` 里写的。

**同源**：`Origin` 的协议、主机、端口（默认端口不算）等于下面任意一个，才算同源：

- 客户端连 hub 用的协议，加请求的 `Host`。协议：hub 自己做 TLS 时是 https；`tls.mode = "proxy"` 也是 https（代理做的 TLS）；`off` 是 http。
- 配置里的 `url`。

代理后面（`proxy`）：

- 代理照原样转 `Host` 时（cloudflared 默认这样；nginx 要 `proxy_set_header Host $host`，`deploy.md` 第 1.5 节），和 `Host` 比；
- 不转时和 `url` 比，所以 `url` 要写外面看到的地址。

`Origin: null`、带路径的、别的协议，都不算同源。

**退出**：`POST /v1/web/logout`

- 只认 cookie，要同源的 `Origin`。
- 吊销这台设备（和 `firelink revoke` 一样）、清掉 cookie（`Max-Age=0`），回 204。
- 204 带 `Clear-Site-Data: "cache", "storage"`：文件是 `private, immutable` 缓存的，退出后不该留在浏览器里；网页存的东西也一起清掉。
- 这台设备开着的 WebSocket 马上以 4410 关掉，不等 30 秒一次的扫描。恰好同时在握手的连接，下一次扫描时关。
- 已经吊销的 cookie 也回 204，照样清掉 cookie 和缓存。没有 cookie、不是浏览器的 token 回 401。

**网页本身**：hub 配置里写了 `[web] dir` 时，`/v1` 以外的路径由 hub 发这个目录里的文件（`deploy.md` 第 1.6 节）。这样网页和 hub 同源，cookie 才用得上。

- 有这个文件就发它。
- 没有这个文件、路径最后一段又没有扩展名（像是网页里的路由，比如 `/session/…`）：发 `index.html`，刷新深链接也能打开。
- 别的回 404。`/v1/` 下没有的路径回 JSON 的 404。
- 以 `.` 开头的文件和目录不发；路径里带 `~` 的也不发（Windows 的短文件名，比如 `ENV~1`，可能就是 `.env`）；目录以外的文件拿不到，经符号链接也不行（`os.Root`）。
- 只有 GET、HEAD。
- 每个回应都带：
  - `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; media-src 'self' blob:; connect-src 'self' https: wss:; frame-src blob:; worker-src 'none'; manifest-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`；
  - `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`。
- 这份 CSP 和 `index.html` 里 meta 的那份（`apps/web/vite.config.ts`）同时生效，浏览器只放行两份都允许的：
  - `style-src 'unsafe-inline'` 是页面要的，`frame-src blob:` 给沙盒里的 agent HTML；
  - `connect-src` 放行 `'self' https: wss:`，允许浏览器直连用户在网页端配对的其它 HTTPS hub（额外空间）；
  - `frame-ancestors` 在 meta 里不生效，只能放在头里；
  - 网页不用 worker，`worker-src 'none'`；
  - 头里和 meta 均放行 `blob:` 的图片与音视频，跨域空间拉回的文件和头像转成本地 `blob:` URL 展示。
- 缓存：`assets/` 下的文件名带内容哈希，`Cache-Control: public, max-age=31536000, immutable`；`index.html` 和别的文件 `no-cache`。
- 没写 `dir` 时和以前一样，`/` 回 404。

**多空间跨域（`[web] allowed_origins`）**：当这台 hub 作为另一个网页客户端的额外空间时（`spaces.md` 第 2.3 节），在配置里写 `[web] allowed_origins = ["https://hub.example.com:8443"]`（最多 64 条）：

- 白名单只接受精确的 `https://host[:port]`（本机开发例外仅限 `http://localhost` 和 `http://127.0.0.1` 的任意端口；默认端口与主机名大小写归一化，拒绝非回环 `http://`、通配符 `*`、路径、查询、片段、用户信息和 `null`）。为空时保持原有行为（不返回 CORS 头，`OPTIONS` 回 405）。
- **CORS 仅对白名单内来源开放，且仅限四个接口**（不设置 `Access-Control-Allow-Credentials`，跨域不用 cookie，客户端一律带 `Authorization: Bonfire <token>`）：
  - `POST /v1/pair`（`OPTIONS` 放行 `POST`、`Content-Type`）：只允许 `"platform": "web"` 与 owner/limited 码（规则同同源配对）；成功后不设 cookie，在 `Cache-Control: no-store` 响应体中返回 `token`。
  - `POST /v1/ws-ticket`（`OPTIONS` 放行 `POST`、`Authorization, Content-Type`）：只接受 `Authorization: Bonfire <token>` 且设备为 `platform = web` 的 owner/limited（不认 cookie、机器、hublink、原生 App token），**必须**携带本 hub 同源或 `allowed_origins` 白名单内的 `Origin`（缺头或不在白名单回 403），签发 32 字节随机 base64url 一次性票据（`{"ticket", "expires_at_ms"}`，`Cache-Control: no-store`，有效期 30 秒，严格绑定设备 ID 与签发 `Origin`；待用票据每设备上限 16 张、全局上限 1024 张，满了回 503 `too many pending tickets`）。
  - `GET /v1/blobs/{id}`（`OPTIONS` 放行 `GET`、`Authorization`、`If-None-Match`、`Range`，暴露 `ETag`）与 `GET /v1/personas/{family}`（`OPTIONS` 放行 `GET`、`Authorization`、`If-None-Match`，没有 `Range`，暴露 `ETag`）。
  - 其它接口（`/v1/health`、`/v1/web/logout`、`/v1/uploads`、`/v1/app/*` 等）永不输出 CORS 头。
- **WebSocket 票据升级（`GET /v1/client?ticket=<票据>`）**：
  - 设备 token 绝不放进 URL；浏览器先调 `POST /v1/ws-ticket`，再以 `?ticket=` 发起 WebSocket 升级。
  - 升级前校验 `Origin`：必须是本 hub 同源，或位于 `allowed_origins` 且与签发票据时的 `Origin` 一致；升级时 `Origin` 与签发时不一致直接回 403，并且**不核销**这张票据。Cookie 认证仍严格仅限同源，不放宽到白名单来源。
  - 票据仅能消费一次（消费即原子删除）、30 秒过期，仅限 `/v1/client`；消费时实时查库校验设备未被吊销（已吊销回关闭码 `4410`）、仍是 `platform = web` 的 owner/limited；若同时携带了 `Authorization` 头或 `ClientHello.device_id` 与票据绑定设备不符，拒绝并以 `4401` 关闭。
  - **日志脱敏**：HTTP 入口在进入任何路由或日志前提取并就地将 `r.URL.RawQuery` 和 `r.RequestURI` 中的 `ticket` 参数值替换为 `REDACTED`（HTTP→HTTPS 重定向亦脱敏），hub 自身日志与外层访问日志均绝不记录票据原文。

**本机开发**：

- `__Host-` 的 cookie 必须 `Secure`。`http://localhost` 上：Firefox 收；Chrome 收 `Secure`、不收 `__Host-`；Safari 都不收（2023 年的实测，未验证现在的版本）。所以开发时也要 https。
- 做法：Vite 开发服务器开 https（比如 mkcert 的证书），把 `/v1` 代理到本机的 hub，WebSocket 也代理（`ws: true`），不改 `Host`（`changeOrigin: false`）。
- hub 当成在代理后面：`tls.mode = "proxy"`、`listen = "127.0.0.1:<端口>"`、`url = "https://localhost:5173"`。页面和 hub 就同源了。
- 局域网地址的 http 页面拿不到这个 cookie。

## 4. 主题和订阅

客户端用 `Subscribe` 订阅，用 `Unsubscribe{topic}` 退订，都回 `Ok`。订阅数据作为事件推过来。以收到并应用数据为准，不能把 `Ok` 当成已补齐。

| 主题 | 内容 | 谁订阅 |
| --- | --- | --- |
| `fleet` | 机器、环境、会话摘要、待处理的交互 | 连上就订阅，一直开着 |
| `session/<机器>/<环境>/<会话>` | 会话的轮次、条目、实时输出 | 打开会话页时 |
| `terminal/<机器>/<环境>/<会话>` | 终端帧和接管状态 | 打开终端时 |
| `ledger/<项目 id>` | 新流水、沉淀改动和项目合并通知 | 打开账本时，先订阅再取页面 |

- 主题格式不对回 `invalid`，不认识的主题回 `unsupported`，会话不存在回 `not_found`。
- App 进后台时发 `ClientState{false}`（第 13.1 节），连接再留一会儿（iOS 约 20 秒，Android 60 秒）就整个断开，之后靠推送。回到前台重连，重新订阅。

## 5. `fleet`：变更流

hub 维护一个持久化的全局版本号 `rev`（uint64，只增）。每个对象都记着自己最后一次变化时的 `rev`。对象有这几种：

- `Machine`、`Env`（`Env` 带就绪检查 `setup`，第 5.8 节；它共用的文件系统 `files_env_id`，第 11.1 节；插件的看板 `board`，第 11.11 节）；
- `SessionSummary`；
- `Interaction`；
- `Persona`：人设图（第 5.3 节），在 `FleetUpdate.personas`；
- `Project`、`Task`：项目、任务（第 5.9 节），在 `FleetUpdate.projects` 和 `tasks`；
- `LinkedSpace`：这个 hub 中转的空间（能力 `spaces`，第 11.7 节），在 `FleetUpdate.spaces`。全量快照列出全部。增量里有非空列表或 `replace_spaces=true` 就整表替换，其余情况保持原样。没有会话、条目或卡片内容。

**双方协商了 `fleet_resume`**

1. 订阅 `fleet` 时把上次成功应用的 `FleetCursor{seq, epoch}` 放在 `Subscribe.fleet_cursor`（字段 6），`since` 留零。第一次、没有完整缓存或缓存来自不同构建时省略游标。序号 0 也可以是有效位置。
2. hub 在同一个读事务里核对起点、读取到当前序号的所有记录。最多 **256 行、256 KiB**，命令回执也计入行数。先限制原始对象总字节数，再检查过滤后的整个 protobuf 信封大小。满足条件就推一条 `FleetUpdate`，随后接上实时流。
3. 增量的 `after_cursor`（13）是起点，`cursor`（12）是终点。`replay`（14）按提交顺序列出各个 `rev` 的对象和删除记录，不再嵌套。每批先按键覆盖，再删除。最后应用外层字段，整条消息成功后才保存终点。没有变化也回一条。比如同一会话先删除再新建，后一批的新摘要应当保留。归档项目时，任务留在对象表里，变更日志记下任务的删除。恢复项目时再发任务。
4. 缺游标、游标超前或身份不符、日志已裁掉或中间缺行、超过任一上限、遇到未知类型或损坏记录时，从当前对象表发 `full=true` 和 `cursor`。客户端替换整个 fleet，允许版本和序号变小。不会先发一段不完整的增量。
5. 实时推送沿用外层对象、删除记录和起止游标。每条增量的起点都要等于缓存游标。对不上时先丢弃，从最后成功位置重订。一次提交可写多行，`pending`、`done`、`retryable` 命令回执只推进位置。不能要求每次只增加 1。
6. 同时协商 `spaces` 时，每次订阅都附上当前的中转空间。补发和单独的空间更新带 `replace_spaces=true`（15），空列表也能清空。空间状态不写入日志，单独推送时起止游标相同。

`seq` 是 `changes` 的行号，按最新 1 万行保留。`epoch` 是不透明标识，绑定 hub、该行的随机标识和当前能看的字段。标识和行一起提交，正常重启后仍能核对。假设客户端读到 100，hub 恢复了 80 的备份又写到 110，新旧 100 的标识不同，必须换快照。会话对话仍用第 6.2 节的 `history` 和条目序号。

**未协商时**

沿用 `Subscribe.since` 传最后应用的 `rev`。hub 从对象表取此后每个键的最新值和删除记录。首次、换构建、`since=0`、版本超前或低于墓碑下界（保留最近 10 万个修订）时发全量。桌面和 Android 连接支持 `spaces` 的旧 hub 时仍传 0 刷新空间。后续按 `rev` 推送。

删除记录是 `Deleted{kind, key}`：

| `kind` | `key` |
| --- | --- |
| `machine` | 机器 id |
| `env` | `<机器>/<环境>` |
| `session` | `<机器>/<环境>/<会话>` |
| `interaction` | 交互 id |
| `persona` | 家族 |
| `project`、`task` | 项目 id、任务 id |

`fleet` 推的是**算好的结果**，客户端直接画：

- 会话的统一状态（`needs_you` / `working` / …）；
- 正在跑的这一轮从什么时候开始：`turn_started_at_ms`（`Turn.started_at_ms`；不知道、没在跑是 0）。工作中的会话按它排，不随每次更新跳（`architecture.md` 第 6.3 节）；摘要推送、实时活动拿它显示「已经跑了 4 分钟」（第 13.4、13.5 节）；
- 最后一句回答的前 200 字（`last_text`）；
- agent 正在做什么：`activity_kind`（工具种类，没在跑工具时不设）、`activity`（命令、路径、搜索词……）、`activity_since_ms`。来自它正在跑的那一轮（第 6.1 节），这一轮结束就清掉；
- 看过没有、等什么：`pending_interactions`（待处理卡片数）、`seen_at_ms`（最后一次被哪一端看过）、`last_turn_ended_at_ms`、`last_turn_duration_ms`、`waiting`（空着但还会有输出，比如定时唤醒、后台任务）、`continued_by`（接手这个窗格的会话）；
- 会话的设置和用量（下面第 5.1 节）；
- 排队的消息（`queued`，第 6.5 节）、后台任务（`background`，第 6.7 节）；
- 某台设备上没发出去的草稿（`draft`，第 8.4 节）；
- 任务 emoji（`emoji`，第 5.2 节）；
- 仓库和仓库头像（`repo`、`repo_avatar`，第 5.4 节）；
- 用户起的名字（`title_by_user`、`agent_title`，第 5.5 节）；
- 项目里的分组（`group`、`subgroup`）和看板上的列（`board_column`），插件报的（第 11.11 节）；
- 待办、改动和最近几件事（`todos`、`edited_files`、`lines_added`、`lines_removed`、`recent`，第 5.6 节）；
- 简报、首页放哪、归档和静音、队伍（`brief`、`attention`、`archived_at_ms`、`muted`、`role`、`parent`、`team`……，第 5.7 节）；
- 待处理交互的卡片内容。

**标为看过**：`MarkSeen{session}`，应答 `Ok`。App 打开着会话页、在首页上点「已看」时发。hub 记下 `seen_at_ms`，「完成未看」就不算了（`architecture.md` 第 6.4 节）。串联来的会话，hub 也转给远端 hub（第 11.7 节）。

### 5.1 设置、用量和额度

原生环境从对话记录读取这些设置（`features.md` 第 3.10 节）。无界面运行时从 agent 协议和会话状态读取。

| 字段 | 在哪 | 说明 |
| --- | --- | --- |
| `model`、`effort` | 会话摘要 | agent 自己的叫法：`claude-opus-5-5[1m]`、`xhigh`。客户端负责翻成人话。Claude 的 plan 模式写计划时会用 Opus，即使启动参数是 Haiku；批准计划后回到会话模型。摘要跟 assistant 消息里的 `model`，所以批准前会显示 opus |
| `efforts` | 会话摘要 | 这个模型能选的强度，agent 自己的叫法。Codex 从它的模型缓存查，Pi 从它的模型库查。原生 Claude 由客户端提供列表，无界面 Claude 用 agent 握手时给的列表。每次报都整份替换 |
| `permission_mode` | 会话摘要 | Claude 是 `default`、`acceptEdits`、`plan`、`auto`、`bypassPermissions`；Codex 是 `<approval_policy>:<sandbox>`，比如 `on-request:workspace-write`（0.166 起审批策略可能是对象，取它的键名，比如 `granular:workspace-write`）；Agy 是 `accept-edits`、`auto`、`plan`；Pi 没有 |
| `context_tokens`、`context_window` | 会话摘要 | 最近一次回答后上下文里的 token 数、窗口大小（0 是不知道）。压缩以后先用压缩后的数 |
| `compactions` | 会话摘要 | hub 数 `compacted` 通知条目 |
| `cost_usd` | 会话摘要 | 这个会话花了多少钱，只有 Pi 报 |
| `usage` | `Machine` | 每个 agent 的账号和额度（`AgentUsage`），同一台机器上的会话共用。见下面「账号和额度」 |
| `daemon_build` | `Machine` | daemon 的 build 号，0 是本地编译的。老的 daemon 不报，hub 按 `daemon_version` 在自己存的 bonfire 里查 |
| `latest_build`、`latest_at_ms` | `Machine` | hub 上这台电脑那个平台最新的 bonfire build 和发布时间，没有是 0。`firelink release` 从别的进程加，hub 每 30 秒重读一次 |
| `updates_itself` | `Machine` | daemon 会自己更新（开着自动更新、跑的是装好的程序），能接 `UpdateMachine`（第 9.5 节） |
| `account_id` | 会话摘要 | 这个会话正在用哪个账号（`Account.id`），只有网关会说 |
| `busy_default`、`sleeping` | 会话摘要 | 无界面运行时用：`busy_default` 统一为 `after_turn`（由 daemon 运行时维护本地队列，支持 `steer` 的 agent 另可中途补充或「立即发送」）；`sleeping` 为真表示空闲已释放进程，下次发话自动恢复（仅 `AgentCaps.idle_release` 为真时启用；无法可靠判断定时/后台任务的适配器声明为假） |
| `sandbox_mode`、`mcp_servers`、`compacting`、`status_uncertain` | 会话摘要、`SessionMeta` | 独立于审批模式的沙箱轴（Codex）、会话里各 MCP 服务器的连接状态（`McpServerStatus`）、是否正在压缩上下文、静默看门狗触发后的不确定态。`SessionMeta` 里用 `has_compacting` / `has_status_uncertain` 区分未报与置假 |

怎么传：

- 原生环境读对话记录时，把这批记录带的设置放进同一个 `ItemsReport` 的 `SessionMeta`（第 11.2 节）。`cost_usd` 是这一批的花费，hub 累加。daemon 重启后首次从 hub 游标接着读时，往回读最多 2 MB 补设置。
- 无界面 Claude 启动时用 `get_settings` 读取生效的强度。取不到时使用显式启动参数。
- 运行时重连或重同步条目时，随 `ItemsReport` 补报已知的模型、强度、权限和沙箱模式。游标相同时可单独报设置，费用增量只随实时报告发送。
- 对话记录被改写时，hub 把 `compactions`、`cost_usd` 清零，重新数。
- 压缩的通知条目和它所在的步骤带 `Compaction`：手动还是自动、压缩前后的 token 数、耗时，失败时带 `error`（Claude 都有；Pi 只有压缩前的数；Codex 都没有）。
- Claude 的 `/effort`、`/model` 会在对话记录里写一句「Set effort level to …」「Set model to …」，daemon 也读成设置。

账号和额度：

- `AgentUsage{agent, accounts[], today_cost_usd, week_cost_usd}`；每个 `Account` 有 id、来源（`claude`、`kiro`……）、套餐、状态（`available`、`restricted`（到 `available_at` 恢复）、`unavailable`（带原因））和几个窗口（`Quota`：窗口长度（分钟，300 是 5 小时，10080 是一周）、只算某个模型时的模型名、用了百分之几、重置时间）。
- **Codex**：自己的账号（id 为空），额度来自对话记录里的 `token_count`，随 `ItemsReport` 上报；hub 按「窗口 + 模型」留最新的一份。
- **网关**：Claude 的请求走网关时（用户设置里的 `ANTHROPIC_BASE_URL`），一把 key 后面可能有好几个账号。daemon 每分钟用同一把 key 问一次网关的 `GET /me/usage`，把全部账号报成 `UsageReport`（第 11.2 节），hub 整份替换这个 agent 原来的。请求带 `X-Claude-Code-Session-Id` 时网关会标出这个会话用的是哪个号：daemon 只为有人打开着的会话这样问，结果放在 `UsageReport.session_accounts`。网关回 404 就是没有这个接口，什么都不报。key 只发给这个网关。
- 没有网关的 Claude 订阅用户，额度只在官方给状态栏的数据里（`features.md` 第 3.10 节），还没接。

### 5.2 任务 emoji

会话头像上的 emoji（`layout.md` 第 5 节）：在干什么、紧不紧张，比如紧急排查 🚨、改错别字 ☕。

会话摘要里：

| 字段 | 说明 |
| --- | --- |
| `emoji` | 要显示的那个：用户选过就是用户的，否则是 agent 挑的；空：还没有 |
| `emoji_by_user` | `emoji` 是用户选的，agent 再挑也不换 |
| `agent_emoji` | agent 最近挑的。用户选过时也留着，还回去马上就有；App 可以把它显示在「让 agent 挑」那一项上 |

「一个 emoji」：一个字形，可以带肤色、用 ZWJ 连起来（👩‍💻）、旗帜、键帽（#️⃣），最长 64 字节。两个 emoji、带字的都不算（`protocol.ValidEmoji`）。

**agent 挑**（daemon）：

- 会话有了 agent 自己的标题（Claude 的 AI 标题、Codex 的第一句话、Pi 的会话名或第一句话）以后，daemon 用那台电脑上的 Claude Code 问一次：`claude -p --no-session-persistence --model haiku --tools "" --settings <只写了 disableAllHooks 的文件>`。问题从标准输入给：标题（最多 200 字），加上用户的第一句话（从头读对话记录时才知道，最多 300 字；以标题开头的就不加）。一次最多等 90 秒。2026-11-03 实测一次约 5 秒。
- 标题变了再问。新标题要过 10 秒还在才问，改来改去的中间标题不问；同一个标题只问一次。
- 回答要正好是一个 emoji，不是就扔掉，这个标题一小时内不再问。
- 每个环境（原生、每个 WSL）各自一次只问一个，一小时最多 20 次。调用失败（没登录、没额度）就全部停 10 分钟，这个标题一小时内也不再问。2 分钟没再报的标题就不等了。
- 挑过的按标题存在 `~/.bonfire/emoji.json`（最多 500 个），daemon 重启不重问。
- 在 Bonfire 自己的目录 `~/.bonfire/run/emoji` 里运行：Claude 会给每个运行过的目录在 `~/.claude/projects/` 下留一个空的记忆目录，不能留到用户的项目上。用户的 hook 都关掉（`disableAllHooks`），免得每问一次就弹一次通知、或者告诉 herdr 一个不存在的会话。
- 找不到 `claude` 就不挑：先找 PATH，再找 `~/.local/bin`、`~/.claude/local`，macOS、Linux 还有 `/opt/homebrew/bin`、`/usr/local/bin`、`/usr/bin`，Windows 还有 `%APPDATA%\npm`。本机配置 `[avatars] pick_emoji = false` 也关掉（`deploy.md` 第 2.4 节）。WSL 环境用发行版里的 Claude 和发行版里的配置。
- daemon 在 `SessionsReport` 每个会话的 `emoji` 里报它的标题挑到的；空：还没有。

**hub**：

- daemon 报的存进 `agent_emoji`，用户没选过就也是 `emoji`；报空的不动原来的，不是一个 emoji 的不收。和会话摘要一起存，重启不丢，随 `fleet` 推。
- 会话换了 id（`renamed_from`，第 11.2 节）时，emoji 带到新 id 上。

**用户换**：

- 请求 `SetSessionEmoji{session, emoji}`，应答 `Ok`。owner、limited 能发；hub 声明了 `avatars` 才发（第 2.4 节）。
- `emoji` 是一个 emoji：成了用户的，`emoji_by_user` 为真；空：还给 agent，`emoji` 换回 `agent_emoji`。
- 不是一个 emoji 回 `invalid`；会话不存在回 `not_found`。
- 串联来的会话：hub 先转给远端 hub，远端存好了自己才改（远端的为准，之后它的 `SessionsReport` 也带着，第 11.7 节）。链路断着回 `env_offline`；远端 hub 太旧回 `unsupported`。

### 5.3 人设图

每个模型家族一张图（`layout.md` 第 5 节）：owner 在设置里导入，存在 hub 上，几台设备看到的一样。仓库里不带任何图。

- `fleet` 里的 `Persona{family, image_id, mime, size, updated_at_ms, rev}`，每个家族一个；删掉的是 `Deleted{kind: "persona", key: <家族>}`。所有角色的设备都收到。
- 图本身走 HTTP（第 3.4 节）：
  - 导入、换掉：`PUT /v1/personas/{family}`，只有 owner。PNG、JPEG、WebP，最大 512 KB。App 先缩到 512×512 左右再传。
  - 删掉：`DELETE /v1/personas/{family}`，只有 owner。
  - 取：`GET /v1/personas/{family}`，任何客户端设备。`image_id` 是图内容 SHA-256 的前 32 位十六进制，换了图就变。App 按 `image_id` 缓存，`fleet` 里的变了再取。
- 家族名：小写字母或数字开头，后面还可以有 `.`、`_`、`-`，最长 32。名字随便起，App 用下面的表把会话对上。一个 hub 最多 64 个。
- 存在 hub 的数据库里（`persona_images` 表），不进第 3.4 节那个会过期的文件区。
- 串联不传，每个 hub 各有各的。App 连着几个 hub 时：会话所在的 hub 有这个家族的图就用它的，没有再用别的 hub 的。

**模型家族**：App 按会话的 `model`（agent 自己的叫法，第 5.1 节）认。先变小写，去掉末尾的 `[…]`（`claude-opus-5-5[1m]`），`/` 前面的服务商（Pi 的 `deepseek/deepseek-v4-pro`、OpenRouter 的 `openai/gpt-5`）先拿掉；再从上往下匹配，第一条对上的算：

| 模型名开头 | 家族 |
| --- | --- |
| `claude`、`opus`、`sonnet`、`haiku` | `claude` |
| `gpt`、`chatgpt`、`codex`，`o` 加数字（`o3`、`o4-mini`） | `gpt` |
| `deepseek` | `deepseek` |
| `gemini`、`gemma` | `gemini` |
| `kimi`、`moonshot` | `kimi` |
| `qwen`、`qwq` | `qwen` |
| `glm`、`chatglm`、`codegeex` | `glm` |
| `grok` | `grok` |
| `mistral`、`codestral`、`devstral`、`magistral`、`ministral`、`pixtral` | `mistral` |
| `llama`、`codellama` | `llama` |
| `minimax`、`abab` | `minimax` |
| `doubao`、`seed`，火山引擎的接入点 `ep-` 加数字 | `doubao` |

- 对不上时，拿 `/` 前面的服务商名按同一张表再认一次（`moonshot/k2` → `kimi`），服务商叫 `anthropic` 的算 `claude`、`openai` 的算 `gpt`、`google` 的算 `gemini`。
- 有几段 `/` 时（`openrouter/anthropic/…`），模型名取最后一段，服务商从离模型名近的一段往前认。
- 还对不上，在整个名字里找厂商的词（Bedrock 的 `us.anthropic.claude-…` 这种用点隔开的就靠这一步）：`claude`、`anthropic` → `claude`；`gpt`、`openai` → `gpt`；`deepseek`；`gemini`；`kimi`、`moonshot` → `kimi`；`qwen`；`glm`、`zhipu` → `glm`；`grok`；`minimax`；`mistral`；`llama`；`doubao` → 各自的家族。
- 还对不上：家族是 `other`（2026-11-03 改）。Claude Code 只是个外壳，经网关什么模型都可能跑，认不出的模型不当成 Claude。
- `model` 是空的（会话刚开、还没报），或者是 agent 自己的别名 `default`：按 agent，`claude` → `claude`，`codex` → `gpt`，`pi` → `other`。
- hub 上没有这个家族的图时，App 画家族的首字圆标；`other` 也可以导入一张图，给所有认不出的模型用。
- 家族的显示名（Claude、GPT、DeepSeek……）由 App 给。
- 只有 App 用这张表，hub 不用。表改了两端一起改。

### 5.4 仓库头像

项目的头像（`layout.md` 第 5 节）：会话所在仓库的图标，或者托管平台上的头像。由电脑上的 daemon 找：它读得到工作区，也连得上托管平台（比如公司内网的 GitLab）。手机不自己连托管平台。

会话摘要里：

| 字段 | 说明 |
| --- | --- |
| `repo` | 仓库在哪托管，从远端地址来：`github.com/owner/name`、`gitlab.example.com/group/sub/name`。不带账号、密码、端口。空：不在 git 仓库里，或者没有远端 |
| `repo_avatar` | 图的 blob id。空：没找到 |

- 取图：`GET /v1/blobs/{repo_avatar}?session=<这个会话>`（第 3.4 节）。hub 没有时去那台电脑取（第 11.8 节），之后存着；内容不变，App 按 id 缓存。
- 串联来的会话照样带着，经串联取图（第 11.7 节）。

**daemon 怎么找**：

- 会话目录：`git rev-parse --show-toplevel` 找到工作区的根；远端用 `origin`，没有就用名字排第一的那个。
- 按这个顺序，第一个找到的算：
  1. 工作区里的图标（不用联网）：
     - `.idea/icon.png`（JetBrains 的项目图标）；
     - App 的图标：往下最多 6 层、最多 3000 个目录里找 Xcode 的 `AppIcon.appiconset`（取最大的浅色图，名字带 `dark`、`tinted` 的不要），再找 Android 的 `res/mipmap-xxxhdpi`、`mipmap-xxhdpi` 里的 `ic_launcher`、`ic_launcher_round`（PNG 或 WebP）。`node_modules`、`vendor`、`Pods`、`build`、`dist`、`target`、`DerivedData`、`third_party` 这类目录和隐藏目录不进（`repoface.go` 的 `walkSkip`）；
     - 固定位置：`src-tauri/icons/icon.png`、`build/icon.png`、Next.js 的 `app/icon.png`、`public/apple-touch-icon.png`、`public/icon.png`、`public/logo.png`、根目录的 `icon.png`、`logo.png`、`.github/`、`assets/`、`docs/` 里的 `icon.png`、`logo.png` 等（`internal/daemon/repoface.go` 里的表）。
     - 只认 PNG（Android 的 WebP 原样用，256 KB 以内，不看尺寸），边长至少 32 像素，宽高比在 0.8 到 1.25 之间：带字的横幅 logo 不要。
  2. 托管平台上项目自己的头像：GitLab（`GET /api/v4/projects/<路径>` 的 `avatar_url`）、Gitea 和 Forgejo（`GET /api/v1/repos/<owner>/<name>` 的 `avatar_url`）。托管平台上的图 PNG、JPEG、GIF 都收，不看宽高比（第 3 步也一样）。
  3. 主人的头像：GitHub `https://github.com/<owner>.png`；GitLab 项目所在的群组（`namespace.avatar_url`，私有项目再问 `/api/v4/groups/<群组>`、`/api/v4/users?username=`）；Gitea 的 `owner.avatar_url`（再问 `/api/v1/users/`、`/orgs/`）。
- 认托管平台：`github.com`；`gitlab.com` 和名字里带 `gitlab` 的；`codeberg.org` 和名字里带 `gitea`、`forgejo` 的。别的地址先按 GitLab 问，再按 Gitea 问。都是不带登录的请求，要登录才看得到的拿不到，就没有头像。
- 图缩到长边 256 像素存成 PNG（本来就小的 PNG、JPEG 原样），放进 daemon 的图片缓存（第 11.8 节的 `~/.bonfire/blobs/`）。
- 找到的按目录记在 `~/.bonfire/repo-faces.json`（最多 300 个），重启不重找。一天找一次；托管平台连不上时一小时后再找，这期间还用上次的图。每次找都把图的修改时间更新，7 天的清理不会删掉还在用的。
- daemon 在 `SessionsReport` 每个会话的 `repo`、`repo_avatar` 里报，hub 原样存进会话摘要。会话结束以后还留着，项目页的「已结束」也有图。
- 本机配置 `[avatars] repo_avatars = false` 关掉（`deploy.md` 第 2.4 节）：不跑 git，不联网。

### 5.5 会话名字

agent 自己起的标题有时不对：比如 Claude 按第一条消息起名，那条消息撤回了，标题也不改。用户可以在 Bonfire 里给会话起个名字，只存在 hub 上，不碰 agent。

会话摘要里：

| 字段 | 说明 |
| --- | --- |
| `title` | 要显示的名字：用户起过就是用户的，否则是 agent 的标题 |
| `title_by_user` | `title` 是用户起的，agent 的标题再变也不换 |
| `agent_title` | agent 最近的标题。用户起过名时也留着，还回去马上就有 |

- 请求 `SetSessionTitle{session, title}`，应答 `Ok`。owner、limited 能发；hub 声明了 `titles` 才发（第 2.4 节）。
- hub 把换行这类控制字符换成空格、去掉两头的空格，最多 100 个字，长了回 `invalid`；会话不存在回 `not_found`。
- 去掉空格后是空的：还给 agent，`title` 换回 `agent_title`。
- 和会话摘要一起存，重启不丢。推送、实时活动、Telegram 都用 `title`，老的 App 也直接显示用户起的名字。
- 会话换了 id（`renamed_from`）时，名字带到新 id 上。`/clear` 以后接手窗格的是另一个会话，不带。
- 串联来的会话：和 emoji 一样先转给远端 hub，远端存好了自己才改；远端在 `DaemonSession.user_title` 里报用户起的名字，`title` 报 agent 的。链路断着回 `env_offline`；远端 hub 太旧回 `unsupported`。

### 5.6 待办、改动和最近几件事

2026-11-05 加，原来给指挥台的瓦片墙、看板和会话页的仪表（`layout.md` 第 10 节）。2026-11-06 两个 App 换成 Keeper、Leader 和简报的首页（第 5.7 节），瓦片墙、看板和仪表连同代码拿掉了（iOS 8e30944、Android 6307b21），现在 App 不显示这几个字段。hub 照旧算、照旧随 `fleet` 推。

都在会话摘要里，hub 折叠条目时顺手算，跟着摘要变，不读屏、不另外订阅。

| 字段 | 说明 |
| --- | --- |
| `todos` | agent 最近一次写的待办清单，照它的顺序：`text`、`status`（待做 / 在做 / 做完）、`id`（agent 或适配器给的编号，没有时为空）。agent 没有清单时是空的 |
| `edited_files`、`lines_added`、`lines_removed` | 这个会话到现在的改动：各轮 `Turn.edits` 加起来，文件按路径去重 |
| `recent` | 最近做的几件事，旧的在前，最多 3 条，每条一行 |

`ItemsReport.todos_set` 为真时，hub 用 `todos[]` 整份替换待办清单，空列表会清空。只更新清单的报告可以沿用当前条目游标。其余报告由 hub 按工具名读条目，后写的算数。

| agent | 工具 | 怎么读 |
| --- | --- | --- |
| Claude | `TodoWrite` | 输入里的 `todos[]`（`content`、`status`），整份换掉 |
| Claude | `TaskCreate` | 先按 `subject` 加一条待做；结果「Task #N created successfully: …」给它编号 N。结果是错误就撤掉 |
| Claude | `TaskUpdate` | 按 `taskId` 改 `status`、`subject`；`deleted` 删掉；不认识的编号（hub 接手前建的）补一条 |
| Claude | `TaskList` | 结果每行「#N [status] subject」，整份换掉；认识的编号保留原来的字 |
| Codex | `update_plan` | `plan[]`（`step`、`status`），整份换掉。Codex 不为它写完成的条目，daemon 从模型那份记录（`response_item`）里读：普通的函数调用，或者 code mode 的 exec 里 `tools.update_plan({…})`，报成一个 `update_plan` 工具调用，输入是 JSON |
| Pi | — | 没有自带的清单工具（只有示例扩展），不报 |

- 状态：`pending` 待做、`in_progress` 在做、`completed` 做完；别的当待做。
- 最多 50 条，每条最多 200 个字。待办工具的输入 daemon 不截到 4 KB，到 32 KB 才截（第 6.1 节）；截过的、读不出的输入不改清单。
- 原生 Claude 适配器跳过子 agent 的条目。
- 无界面 Claude 的 `TodoWrite` 工具条目和结构化清单可能分两批送达。hub 给两份清单使用相同的编号，内容相同只更新一次。

**改动怎么累计**：

- 只算 hub 手里的轮次。hub 存着整份对话记录，所以就是整个会话。
- 被拒绝的改动不算（`Turn.edits` 本来就不算）；回退以后丢下的轮次（`abandoned`）不算。
- hub 重启：数目存在摘要里，照旧。重启后这个会话第一次来新条目时，hub 从库里读一遍各轮的 `edits` 重算，之后按变了的轮次更新。升级前就有的会话，也是到那时才补上。
- 对话记录被改写（`rewritten`）：从零重算，跟着重读的条目长回来。
- 会话换了 id（`renamed_from`）：跟着新 id 自己的对话记录算，不从旧 id 带（换 id 的都是第一轮以前的临时 id，没有改动）。

**`recent` 怎么取**：

- 工具调用：工具名加它说的事（`tool_summary`），会话目录下的路径写成相对路径：`Edit internal/hub/wall.go`、`Bash make test`。待办工具不算（清单自己会显示）。
- agent 的一段话：去掉 Markdown 记号和代码块以后的最后一行。
- 用户的话、思考、提示不算；和上一条一样的不重复记。每条最多 120 个字，超了以「…」结尾。
- 存在摘要里，重启照旧；对话记录被改写时清空，跟着重读的条目长回来。

**推送频率**：一批报告引起的变更合成一次摘要更新。没有新条目的待办报告也可以更新摘要。锁屏、通知、实时活动的推送看的是它们自己的摘要（第 13 节）。

- 老的 hub 不报，是空的。
- 旧式串联的汇聚 hub 自己折叠远端转来的条目（第 11.7 节）。结构化待办清单只在直接接收报告的 hub 上更新。

### 5.7 简报、首页和队伍

2026-11-05 加（`layout.md` 第 11 节，`architecture.md` 第 5.8 节）。hub 声明 `briefs`、`teams` 两个能力。

会话摘要里：

| 字段 | 说明 |
| --- | --- |
| `brief` | 简报：`goal` 目标（一行）、`now` 现在、`outcome` 结果、`ask` 要用户定的、`kind` 类型（开发 / 排查 / 运维 / 调研 / 闲聊 / 测试）、`source` 谁写的 |
| `attention` | 首页放哪：等你 / 新进展 / 工作中 / 安静 / 归档 / 队伍里（Worker，不上首页）。hub 算，两端、推送、Telegram 用同一份 |
| `archived_at_ms`、`muted` | 归档（不是结束）、静音（只有等你时才出来） |
| `role`、`parent`、`team` | 队伍：角色、上级、Keeper 和 Leader 上的下级数目。归属待确认的下级不计数 |
| `done_at_ms` | Leader 熄火的时间 |
| `waiting_for_workers`（86） | Leader 已空闲，仍有在工作的 Worker。旧客户端仍按原来的 `state` 显示 |
| `escalation` | 求助：问题、谁先问的、转上来的卡片、带的文件（`attachments`，在 `files_from` 那个会话的电脑上，用 `GET /v1/blobs/{id}?session=<files_from>` 取，第 3.4 节） |
| `taken_over` | 用户接管了这个 Worker |

轮次里的 `Turn.digest`：这一轮一行。

- 用户开的轮：「<用户要的> → <结果>」，比如「把 #20 也修了 → 改了 4 个文件，已发 0.10.2」。
- 不是用户开的轮（定时唤醒、后台任务做完、prompt 为空）：只写结果，没有「→」，比如「CI 通过，38 个测试全过」。
- 2026-11-06 以前写成「你：… → …」，自动轮也这样；两端去掉开头的「你：」再拆。

**简报从哪来**：

- agent 自己写的（`bonfire team brief`，`source = agent`）优先，小模型的不盖掉它。
- 其余的：每轮结束，daemon 用那台电脑上的小模型写一次（和挑 emoji 一样：`claude -p --no-session-persistence --model haiku --tools ""`，在 `~/.bonfire/run/digest` 里跑，关掉用户的 hook，第 5.2 节）。给它：这一轮用户的话（或者这一轮是谁开的：定时唤醒、后台任务，带上通知）、最后的回答、改动的文件、上一版简报，一共不超过 4000 个字；要它回 JSON：`digest`、`goal`、`now`、`outcome`、`ask`、`kind`。不确定的留空，不编；结果写具体的数字、文件、版本、结论，不写「已完成」「待命中」。
  - 目标：不是用户开的轮，daemon 沿用上一版的 `goal`，不用模型写的；用户开的轮，提示词要它沿用上一版，除非用户明显换了一件事。
  - 只有斜杠命令（一行、以 `/` 开头）、没有回答的轮不写。`/clear`、`/new`、`/reset` 之后的第一轮不给上一版简报，从头写。
  - daemon 收拾模型写的那一行：去掉开头的「你：」；不是用户开的轮只留「→」后面的。
  - 一个 daemon 一次只跑一个，一小时最多 60 次，失败停 10 分钟；本机配置 `[digest] enabled = false` 关掉。没有 Claude 的电脑不写，App 退回标题和 `last_text`。
  - daemon 在 `SessionsReport` 里报（`DaemonSession.digest_brief`、`turn_digest`、`turn_digest_seq`），hub 存进摘要和那一轮。每个会话只报最近写的一份，存在 `~/.bonfire/digest.json`（最多 500 个会话），daemon 重启不重写；同一轮（同一个 seq、同一句话）只写一次，回答不是合格的 JSON 就扔掉、这一轮不再写。
  - 每轮都写：结束的轮在每个会话的小队列里排着（最多 5 个，满了丢最老的），同一个会话按 seq 从老到新写；会话之间轮流，上限还是整台电脑算。
  - 每条都要报到 hub：一个会话写好一条以后，等带着它的 `SessionsReport` 发出去，才写这个会话的下一条；最多等 10 分钟（连不上 hub、herdr 不通时），过了就接着写，中间那条就到不了 hub。
  - 从头读对话记录（第一次读、记录被改写）读到的好几轮是历史，只写最后一轮。不是用户开的轮也写。
  - `turn_digest_seq` 是这一轮第一条条目的 seq（`Turn.seq_from`）。seq 是 hub 分的，daemon 从 `ItemCursor.next_seq`、`ItemsAck.next_seq`（下一条条目的 seq）接着数。老 hub 不给（0）时 daemon 报 0：hub 只收简报，不往轮次上写。

**attention 怎么算**（hub，按顺序，先中先算）：

1. 有给用户的卡片（不是 `handled_by` 别人的）、有 `escalation`、这一轮失败了、有轮到用户的 `trouble`（第 5.10 节）→ 等你。
2. `finished_at_ms` 和 `archived_at_ms` 都有值 → 归档。其他没被接管的 Worker 留在队伍里。
3. `archived_at_ms` 或 `done_at_ms` 有值 → 归档。
4. 工作中 → 工作中。
5. 上次看以后有一轮做完 → 新进展。
6. 其余 → 安静。
7. 静音的：工作中、新进展算安静（等你照常出来；队伍里、归档的不变）。

- 「等你」细一点：没结束、机器也在线的会话里，给用户的卡片、herdr 报 blocked 而没有一张 `handled_by` 别人的卡片、最近一轮以 API 报错结束；有 `escalation` 的、有轮到用户的 `trouble` 的，不管结束没结束、机器在不在线都算。
- 「新进展」：`last_turn_ended_at_ms` 比 `seen_at_ms` 新，会话结束了也算。
- hub 每次发出摘要前重算一遍；卡片变了，它的会话跟着重算；另外每 30 秒按时间规则扫一遍。
- 推送：队伍里的会话不推「做完了」，`handled_by` 有值的卡片、队伍里会话的卡片不推；静音的、插件看板上的（第 11.11 节）只在等你时推「做完了」，卡片照推。

- 自动归档：安静或新进展（没看过的也算，2026-11-06：几天前的会话一直挂在首页）超过 `archive_idle_hours`（默认 24，从 `updated_at_ms`、`last_turn_ended_at_ms` 里晚的那个算）；`archive_tests`（默认开）时，类型是测试、闲聊的，结束就归档。有新的一轮就回来。
  - 用户用 `ArchiveSession{archived = false}` 拿回来的，在有新动静（状态变化、一轮结束）之前自动规则不再归档它（hub 记在 `meta` 表里，最多 1000 个）。
  - 规则存在 hub 的 `meta` 表里，没改过就是默认值（`escalate_after_minutes` 默认 10）；改成 0 就是「不归档」「不转上来」。
- 简报：daemon 报的 `digest_brief` 存成摘要的 `brief`（`source = digest`）；已经是 `source = agent` 的不换。`turn_digest` 存到 `seq_from = turn_digest_seq` 的那一轮（存储里那一轮、正在折叠的那一轮都改，订阅着的收到 `TurnUpdate`）；那一轮还没到就等下一次报告。串联来的会话照抄远端 hub 的 `brief`，轮次上的一行不跟过来。
- `SetSessionMuted`、`ArchiveSession` 只改这个 hub 上的摘要，串联来的会话也不转给远端 hub。
- Keeper 的 `team.leaders`、`team.leaders_working`；Leader 的 `team.workers` 等，hub 按会话树算。

**请求**：

| 请求 | 应答 | 说明 |
| --- | --- | --- |
| `SetSessionMuted{session, muted}` | `Ok` | owner、limited |
| `ArchiveSession{session, archived}` | `Ok` | owner、limited |
| `StopTeam{leader}` | `Ok` | 解散队伍：结束 Worker 和 Leader、关页签。owner |
| `AskKeeper{project, machine_id, env_id, cwd, text, attachments, project_id, request_id}` | `KeeperReply{keeper, started}` | 仅 owner。`project_id`（字段 7）有值时，支持 `ledger` 的 hub 只按此 ID 找 Keeper，忽略 `project` 名字。ID 未知回 `not_found`。旧客户端省略字段 7 时按名字和位置匹配。目录尚未添加时回 `invalid`，提示先把目录添加为项目。 |
| `TakeOver{session}` | `Ok` | 接管 Worker。owner |
| `GetAttentionRules{}` | `AttentionRules` | |
| `AttentionRules{archive_idle_hours, archive_tests, escalate_after_minutes}` | `Ok` | 改规则，存在 hub 上，马上按新规则扫一遍。`archive_idle_hours` 最多一年（8760），`escalate_after_minutes` 最多一周（10080），超了回 `invalid`。owner |

### 5.8 电脑就绪情况

`Env.setup`（`SetupCheck`）：`bonfire doctor` 在这台电脑上查到的东西。App 在电脑页、添加电脑以后显示成清单。

| 字段 | 说明 |
| --- | --- |
| `herdr_version` | 找到的 herdr 的版本；没找到是空 |
| `herdr_ok` | herdr 找到了、不低于 0.9.2，且已在运行或允许 daemon 自动启动 |
| `agents[]` | `AgentSetup{name, found, version, hooks_ok}`：`claude`、`codex`、`pi`、`agy` 各一条。`found` 是 PATH 里找得到；`hooks_ok` 是 herdr 给它的集成（`herdr integration status` 里是 `current`）装好了、是新的。Agy 的集成名是 `antigravity-cli` |
| `notes[]` | 有问题的项和修法，一项一行，英文（同 `bonfire doctor` 的输出） |
| `checked_at_ms` | 查的时间 |

- daemon 启动时查一次，之后每小时一次，查完放进原生环境的 `EnvInfo.setup` 随 `EnvUpdate` 报（第 11.2 节）。WSL 和插件的环境不带。
- hub 放在内存里，随 `fleet` 推；`EnvInfo` 里没带 `setup` 时 hub 保留上一次的。旧 daemon 不报，App 就不显示清单。

### 5.9 项目、任务、账本和 Fire Keeper

- owner 通过 `BrowseFolders{machine_id, env_id, path, query, limit}` 取建议或补全路径。hub 转给目标环境，在返回的 `FolderList` 中给已添加的目录填上 `project_id`。只匹配同一台电脑、同一文件系统中的确切目录。
- owner 发 `AddProject{machine_id, env_id, dir}`。hub 用 `CheckFolder` 核实目录，将 daemon 返回的 `dir` 作为项目根，记在文件系统环境上（第 11.1 节的 `files_env_id`）。在共用文件系统的环境里重复添加同一个目录回同一个 `Project`（860）。新项目随 fleet 发布，即使还没有会话。
- owner 发 `RemoveProject{project_id}`（874），回 `Ok`。hub 把项目归档（不在 fleet 里，对它发墓碑），运行中和已结束的会话按剩下的项目根重新归属，没有就留空。任务、流水、沉淀和转交留在归档的项目上。之后再 `AddProject` 同一个目录，回原来的 id，归档的数据跟着回来（`ledger.md` 第 2.8 节）。项目不存在或已归档回 `not_found`。
- 身份为 `dir:<machine_id>:<文件系统环境>:<根目录>`，文件系统环境见第 11.1 节的 `files_env_id`。默认名取目录名。Git 检出根和分支只供显示，规范化远端放在 `Project.remote`。用户分别添加的检出即使远端相同，也各有项目。
- 会话归入同一电脑、文件系统中包含其工作目录的最深项目根。Windows 路径忽略大小写，两种分隔符等价。添加目录时立即更新运行中和已结束会话的归属。没有匹配目录时 `project_id` 留空，Fire Keeper 始终独立。
- daemon 可继续上报 `repo_key` 和 `repo_root`。省略 `repo_key` 保留已有仓库信息，空串表示当前没有仓库。项目和任务共用 fleet 修订号。旧客户端和串联不收账本字段。
- `LedgerPage{project_id, before_id, limit, since_id}` → `LedgerPageReply`。返回结果不含游标对应的条目，游标须属于请求的项目。目录迁移保留流水 ID 和顺序。旧项目保留时用原 ID 续读，归并后用接收项目 ID 和原游标续读。默认 20 条，最多 100 条，新条目在前。之后合并项目时游标也随条目迁入目标项目。
- `LedgerNotes{project_id}` → `LedgerNotesReply`，返回未删除的沉淀。订阅 `ledger/<project_id>` 推 `LedgerUpdate`，无回放，重连时重新取页面和沉淀。合并向源项目推 `merged_into` 后结束订阅，向目标项目推 `refetch`。
- `AddLedgerEntry` 写一条用户流水。 `SaveLedgerNote` 空 id 新建，带 id 时必须给当前 `rev`，写入旧版本历史后才递增，版本不对回 `conflict`。带 `deleted` 记删除标记。设备能置 `reviewed`，Keeper 的写入会清掉它。项目最多 500 条未删除沉淀。
- `RenameProject`、`MergeProjects` 只有 owner 能发，都回 `Project`。合并保留目标 id，保留目标目录，迁入会话、任务、流水和沉淀，对源项目发 fleet 墓碑；源 id 留作别名。
- 被归并的项目 id（合并或启动时的文件系统归并，`ledger.md` 第 2.10 节）是别名：按 id 的请求（`LedgerPage`、`LedgerNotes`、`AddLedgerEntry`、`SaveLedgerNote`、`RenameProject`、`MergeProjects`、`RemoveProject`、`AskKeeper`、订阅 `ledger/<项目 id>`）都解析到接收的项目。
- owner 用 `StartSession{role: FIRE_KEEPER}` 在本 hub 的运行时环境开 Fire Keeper。hub 保证只有一个活着的 Fire Keeper，在会话摘要里记录身份。报了 `ledger` 的 daemon 收到该角色，在 `cwd` 省略时使用权限为 `0700` 的 Fire Keeper 记忆目录。旧 daemon 收到普通运行时启动，请求需带允许的工作目录；hub 保存角色。
- Fire Keeper 用会话 token 发 `DraftHandoff` 只起草。会话摘要带最近的 `Handoff`。owner 明确发 `ConfirmHandoff` 才写用户流水和投递给目标项目的 Keeper，没有就开一个。重复确认同一个 id 回已有状态；hub 重启后不补发结果不明的转交。
- owner 客户端与 hub 协商 `fire_keeper_swap`。旧会话和目标都需在本 hub 在线、支持 `fire_keeper_swap` 的运行时环境。客户端发 `SwapFireKeeper{previous, machine_id, env_id, launcher, handoff}`（867）；`previous` 是打开面板时的会话，模式必填（`WAIT`、`INTERRUPT`、`SKIP`）。旧会话已换或另一次换 agent 在进行时回 `conflict`。hub 先持久化再回 `Ok`；已发但未收到回复时查看进度。
- 订阅 `fire_keeper_swap` 得到最新 `FireKeeperSwapStatus`（868），此后按阶段推送，重连重新订阅。hub 先向目标发 `StartSession{validate_fire_keeper_swap: true}` 检查策略、目录和启动配置。交接消息用 `now_if_idle`，运行时有待答卡片或排队消息时拒绝该消息。hub 从对话确认交接轮结束，再发 `EndSession`。收到结束应答后还要看到旧会话已经停止，才能发启动请求。
- 启动成功后由 hub 在新会话摘要记录 `fire_keeper_replaces` 和 `fire_keeper_replaced_agent`（80、81）。hub 重启后把中途停止的操作标为失败或结果不明，由目标环境上报的活会话核对已发的启动，结果不明时不再发启动。
- 双方报 `ledger_sync` 后，本 hub 的已认证 daemon 可以用 `ProjectContextRequest`（864）按环境（换算成文件系统环境）和会话工作目录 `dir`（字段 5）要一份简报，匹配最深项目根。旧 daemon 省略 `dir` 时，只有本机该文件系统恰好一个项目带这个远端才返回上下文。带 `delta` 时按 `since_id` 取接下来的最多 30 条流水。省略游标或游标已经失效时取最近 30 条，结果按写入顺序排列。`ProjectContextReply`（865）带简报或流水及游标。没有匹配的项目时回空。
- `ReportGitCommits`（866）最多报 50 个提交，包含 id、提交时间、主题行和作者名。hub 取同一台电脑、同一文件系统下根目录等于或位于该检出里的所有项目，逐项目按提交 id 去重。项目合并保留已有条目和游标，之后的提交上报按合并后的项目去重。完成整批持久化才回 `Ok`。

### 5.10 卡住和中断

2026-12-06 加。hub 声明 `trouble`，daemon 声明 `stall`。目的：出了问题用户一定知道，不再一直显示「工作中」或把崩溃记成「已完成」。

会话摘要的 `trouble`（`SessionTrouble`，字段 82）：

| 字段 | 说明 |
| --- | --- |
| `kind` | `stalled` 卡住（工作中，很久没有进展）；`interrupted` 中断（一轮还在跑时 agent 没了） |
| `since_ms` | 卡住：最后一次有进展的时间，App 写「12 分钟没有进展」；中断：agent 没了的时间 |
| `step` | 卡住：过了几道等待（默认 12、30、60 分钟），从 1 起 |
| `parent_told` | 已经告诉它的 Leader / Keeper，暂时由上级处理，还不是用户的事 |
| `nudged_at_ms` | hub 自动按过一次 Esc 并发了「继续」（只对 Keeper） |
| `batch_id`、`batch_size` | 一次中断了好几个（herdr 重启）：同一个 id，一共几个 |

**卡住怎么判断**（daemon，`stall`）：

- 只看工作中的会话（herdr 报 `working`，运行时有一轮在跑）。有进展：对话记录有新条目；屏幕变了（去掉转圈和计时那一行、去掉所有数字后取哈希，没进展时每分钟读一次屏）；运行时来了任何事件；宿主状态变了。
- 会话等待用户或 Leader 答卡时暂停计时。权限、提问或表单卡片打开时清除已有的卡住标记。最后一张卡回答、撤销或到期后，从关闭时重新计时，沿用本轮的退避档位。
- 没有进展满 12 分钟报 `stall_step = 1`，`stalled_since_ms` 是最后一次进展的时间；还没有进展，满 30 分钟报 2，满 60 分钟报 3。
- 同一轮里退避：卡住以后又有了进展，`trouble` 清掉，这一轮下一次要满 30 分钟才算卡住，再下一次 60 分钟。新的一轮从 12 分钟重新算。
- 有了进展或这一轮结束，daemon 报 0，hub 清掉 `trouble`。
- daemon 本机配置 `[stall] minutes = 12`（第一道等待；后面两道按 2.5 倍、5 倍算），0 关掉。
- 只标记「拿不准」，不结束、不杀任何进程。用户自己的会话里 daemon 和 hub 都不自己按键。
- 老 hub 不认这两个字段，照旧显示「工作中」。

**卡住以后谁管**（hub）：

| 会话 | `step` 1 | `step` ≥ 2 |
| --- | --- | --- |
| Worker、Leader（上级在跑） | 告诉上级：`TeamWait` 多一行「<名字> 12 分钟没有进展」，上级空闲时打进它的输入框一次；`parent_told`，首页位置不变 | 等你 |
| Keeper | hub 自动打断并继续一次（同 `NudgeSession`，发的话是「继续（Bonfire：12 分钟没有进展，已自动打断）」，记在对话里），`nudged_at_ms` | 等你 |
| 其它（用户自己的会话，或上级不在跑） | 等你 | 等你 |

- 等你的卡片上：「12 分钟没有进展」，按钮「打断并继续」（`NudgeSession`）、「结束」（`EndSession`）、「看终端」（终端，第 9 节；运行时会话打开会话页）。
- 推送：每次卡住只推一次（同一个 `since_ms` 不重推），进了等你才推，见第 13.2 节。

**中断**（hub）：

- 会话变成 `not_running`（daemon 报的，或者从报告里消失），之前它在一轮里：宿主报 `working` / `blocked`，或者这一轮还没结束，或者有待答的卡片。这时：
  - 不是 Worker 的会话：`trouble = interrupted`，进等你，机器离线也算；卡片上「恢复会话」（`StartSession.resume_agent_session_id`，第 8.3 节）、「知道了」（`ResolveTrouble`）。
  - Leader 有任务、任务还没定（不是 `done` / `failed`）：任务进 `interrupted`，流水写「中断：<目标>」；卡片上「恢复会话」「标为完成」（`ResolveTrouble{task_state: DONE}`）、「放弃」（`ResolveTrouble{task_state: FAILED}`）。
  - Worker：`trouble` 也记上、`parent_told`，告诉它的 Leader（`TeamWait`「<名字> 在工作中中断了」），不进用户的等你。
- 一轮做完（宿主报 `idle` / `done`，这一轮已结束）以后退出、或者 Leader 熄火（`done_at_ms`）的，照旧算完成：任务没定就进 `done`。
- 默认模式 Codex 的归属待确认会话消失时静默结束。线程 ID 页脚模式下，仍有开放轮次或待答卡片的会话消失时，照常提醒。原窗格续接到新会话时仍清掉旧会话的中断提醒。
- daemon 从快照连接的对端 PID 和进程创建时间生成 `herdr_instance_id`。同一环境的实例 ID 变化才确认重启。事件流结束会促使 daemon 重新取快照。快照超时、机器断线或实例 ID 为空均不足以确认重启。
- 重启前已运行的会话，在恢复后 10 秒内中断时共用一个 `batch_id`。hub 因重连暂缓旧会话时，记住它的上一次宿主状态，确认重启后照此判定中断。默认模式 Codex 在重启前已绑定窗格、重启后没有可靠认领时，也按重启前的状态判定。确认前 5 秒内已报出的同环境独立中断也加入这批。同一会话只计一次。其它中断各自提醒，`batch_id` 留空，`batch_size` 为 0。
- 合批后还有会话等用户处理，就推一条通知。单个会话写「工作中中断了」，多个写「N 个会话中断」。只有 Worker 中断时由上级处理。
- 恢复以后（会话又在宿主里跑起来，或者它的续接会话报上来）`trouble` 清掉；`interrupted` 的任务回到 `working`，流水写「继续：<目标>」。

**请求**：

| 请求 | 应答 | 说明 |
| --- | --- | --- |
| `NudgeSession{session}`（293） | `Ok` | hub 发 `Interrupt`，从发出起最多等 15 秒，确认停下后以用户身份发「继续」。超时回 `internal`，会话未运行回 `invalid`。owner |
| `ResolveTrouble{session, task_state}`（294） | `Ok` | 清掉 `trouble`。`task_state` 是 `DONE` / `FAILED` 时把这个会话的 `interrupted` 任务定成它（流水「已完成：」/「放弃：」）。其余非零值回 `invalid`。请求有效且没有 `trouble` 时回 `Ok`。owner |

省略 `task_state` 只确认提醒，中断的任务仍可在恢复时继续。hub 保留七天的确认、自动打断、通知和分批记录。期间重报同一个 `since_ms` 会沿用确认结果。超过七天的旧故障仍可手动处理，hub 会跳过旧通知和自动输入。

Keeper 每次卡住最多自动打断一次。手动和自动打断都要等会话可以接收输入才发「继续」。正在等答卡片时保留输入框。如果 daemon 回 `delivery=unknown`，「继续」可能已经送达，hub 记日志并向客户端回 `Ok`，同一次请求只发一遍（第 8.1 节）。

### 5.11 终端会话切到无头

2026-12-08 加，能力 `headless_move`。1469 起从 Bonfire 开的会话都在运行时环境里跑；更早开的、用户在终端里自己开的还在 herdr 窗格里，靠钩子和读屏。owner 一键把这样的会话换到同一台电脑、同一文件系统的运行时环境，身份不变。

**谁能切**：hub 在会话摘要的 `headless_move.target_env_id` 里写出要去的运行时环境，客户端只在它非空、且 `Welcome` 里有 `headless_move` 时给 owner 显示按钮。条件：

- 会话在跑，宿主是 herdr（`host_kind` 是 `herdr` 或空），所在电脑直接连本 hub（不经串联）；
- 不是 Fire Keeper（它有自己的换 agent，第 5.9 节），没有 `continued_by`；
- 同一台电脑、同一文件系统上有在线的运行时环境，`EnvInfo.caps` 列了 `headless_move`；
- 没有正在进行的切换。

hub 在会话报告、环境更新（同一台电脑的所有环境）和 daemon 断开时重算。`offer_method` 是预计的方法：agent 是 Claude 或 Codex、会话有原生 id 时 `RESUME`，否则 `HANDOFF`。

**请求**：`MoveToHeadless{session, interrupt, cancel}`（807）→ `Ok`。只有 owner，且双方报了 `headless_move`。hub 先把 `phase = WAITING` 记进摘要再回 `Ok`。不满足上面条件回 `invalid`，已在切回 `conflict`。

- `interrupt`：会话在干活时先中断这一轮，不等。等待中再发一次带 `interrupt` 的，立刻中断。
- `cancel`：还在 `WAITING` 时取消，`phase` 清空；之后的阶段回 `conflict`。

**步骤**（`HeadlessMove.phase`，客户端照着显示进度）：

| 阶段 | hub 做什么 | 失败时（`FAILED`，`problem`） |
| --- | --- | --- |
| `WAITING` | 向运行时发 `StartSession{validate_headless_move: true}` 预检（策略、目录、启动配置、选项；带 `resume_agent_session_id` 时还查 agent 自己的记录里有没有这段对话）。预检回 `not_found` 改用 `HANDOFF` 再检一次。然后等这一轮结束：空闲、没有待答卡片、没有排队、不在压缩；`interrupt` 时先发 `Interrupt`。最多等 5 分钟 | 预检失败 `target_unavailable`（`detail` 是电脑的原话）；等超时 `old_busy`；会话自己没了 `old_changed`。旧会话都照旧在跑 |
| `HANDOFF` | 只有 `HANDOFF`：用 `now_if_idle` 请旧 agent 在工作目录写 `handoff.md`。hub 等这轮结束并在回答中找到「交接写好了」，最多 5 分钟 | `handoff_failed`，旧会话照旧在跑 |
| `ENDING` | 发 `EndSession{close_pane: true}`（不强制：agent 自己退出，记录写完），等会话报 `not_running`，最多 30 秒 | `end_failed`、`end_unconfirmed`；`old_running` 说旧的还在不在 |
| `STARTING` | 确认旧的停了才向运行时发 `StartSession`：同目录，同 agent（`launcher` 是原来的名字，那边没有时按 `agent` 取第一个），同模型、强度、权限模式，队伍角色和任务名。`RESUME` 带 `resume_agent_session_id`。`HANDOFF` 的首条消息提供 `handoff.md` 的位置和读取方式 | 明确失败：hub 用原来的启动配置在原来的 herdr 环境里恢复旧对话，成功则 `old_running`；`start_failed`，`detail` 是原话。应答丢了：`UNKNOWN`（`start_unknown`），不再发第二次启动 |
| `SUCCEEDED` | 新会话接过身份（下面），旧会话的 `replacement` 指向它，新会话的 `moved_from` 指向旧的 | |

- 同一段对话不会两边同时跑：先看到旧会话 `not_running`，才发启动。
- `UNKNOWN` 时 hub 按运行时上报的会话核对：`RESUME` 认同一个原生 id 的会话，`HANDOFF` 认这次切换开始后在同一目录、同一 agent 起来的会话，核对上了改 `SUCCEEDED`。
- hub 重启：`WAITING`、`HANDOFF`、`ENDING` 改成 `FAILED`（`hub_restarted`），`STARTING` 改成 `UNKNOWN`。
- 失败后旧会话还在跑，就又有 `target_env_id`，可以再点。

**身份**（`SUCCEEDED` 时 hub 搬过去）：项目（按目录归属，自然相同）；队伍角色、上级（Leader 的 Keeper）、`taken_over`；下级（Keeper 的 Leader、Leader 的 Worker）的上级改成新会话；它在处理的卡片；Leader 的任务；用户起的名字、任务 emoji、静音。旧会话留着，已结束，能看。

**客户端**：

- 会话页正在看旧会话、看到它变成 `SUCCEEDED`：跳到 `replacement`。以后打开旧会话，显示「已切到无头 ›」，点了打开新会话。
- 进度：`WAITING` 等这一轮结束；`HANDOFF` 写交接；`ENDING` 结束旧的；`STARTING` 启动新的；`SUCCEEDED` 完成；`FAILED` 没切成和原因；`UNKNOWN` 结果不明。
- 老客户端不认 `headless_move`，看到的是旧会话结束、新会话出现。

### 5.12 用户开的 Leader 和 worktree

2026-12-09 加，hub 能力 `user_leaders`，运行时环境能力 `worktrees`。用户在开始页（`layout.md` 第 12.11 节）直接在项目上开 Leader，自己指挥；客户端开会话（Leader 或普通会话）时可以让 daemon 先建一个 git worktree。

**任务分组和完成**

- 协商 `task_groups` 和 `user_leaders` 的 owner 开新 Leader 可以传 `StartSession.task_id`（34）。Keeper 的 `TeamSpawn.task_id`（10）作用相同。只接受同一个未归档项目的开放任务。恢复、其他角色或跨项目不能指定。省略时每个新 Leader 建自己的任务。旧 hub 没有协商能力时，客户端禁止发加入请求。
- `Task.leader_session_ids`（12）按加入顺序列完整会话键，第一项也写旧字段 `leader_session_id`。读取旧记录时从旧字段补单成员列表。续接替换对应的一项。成员和下属 Worker 的 `SessionSummary.task_id`（87）相同。上级关系和权限保持独立。
- `Finish`（295）只给协商了 `task_groups` 的 owner。必填 `request_id`，在 `session`（Leader 或 Worker）和 `task_id` 中选一个。会话包含它的下属，任务包含全部 Leader 和 Worker。默认预检未结束的轮次、主机忙碌、压缩、待答卡片、排队输入、草稿和迁移。有一项忙就返回 `FinishResult`（296）的 `running` 会话引用，整组不动。确认用新 ID 和 `confirm=true`，重试同一请求沿用原 ID。
- 从子会话开始逐个发 `EndSession{close_pane:true}`，只有确认过才能强制停止。终端请求 agent 退出并关窗格，无头会话由运行时停止。未确认和自动完成都带 `EndSession.only_if_idle`（4）。新运行时在发送锁内复核轮次、队列和卡片，旧运行时只能依靠 hub 的检查。收到成功应答或确认已经结束后写 `SessionSummary.finished_at_ms`（88）和 `archived_at_ms`，保留对话和 worktree。部分失败保留已经确认的会话，整组成功才置任务为 `DONE`。成功返回空的 `running`。
- 支持恢复的会话仍用 `StartSession.resume_agent_session_id`，无需带任务 ID。恢复后清除该会话的完成、归档和熄火时间，已结束任务回到 `WORKING`，不重启其余成员。不能恢复的 agent 仍受原来的限制。
- 启动与完成操作互相冲突，或准备关闭时发现会话重新忙碌、自动完成条件已变化，回 `refused`，详情为 `REFUSAL_BUSY` 和 `DELIVERY_NONE`。这与预检发现忙碌成员时正常返回名单的情况分开处理。
- 原有结束命令保留自己的语义。熄火写 `done_at_ms`，沿用 `endWhenIdle` 延迟等空闲。主动完成遇忙返回名单。自动完成只针对 Worker。直接上级读到最后一份完整成功结果的 5 分钟后，hub 检查同一结果、空闲、子会话和接管状态。还有输入、待答卡片或新工作时不关。用户接管后永不自动关。只收到长结果的摘要不算读完。

**开 Leader**：`StartSession{role: LEADER, task_title, worktree, prompt, …}`。

- 只有 owner，且双方报了 `user_leaders`。不满足时 hub 照旧清掉 `role`；客户端只在 `Welcome` 有这一项时显示「Leader」。指定上级开 Worker 的规则见下文。
- `task_title` 可空，hub 用首条消息第一行，截到 12 个字。
- 上级：这个项目在同一台电脑、同一文件系统上在跑的 Keeper（第 5.9 节）；没有就没有上级，以后开的 Keeper 也不接管它。
- 项目按 cwd 归（`ledger.md` 第 2.3 节）。worktree 在仓库里，归到同一个项目。hub 用项目名作工作区名。
- 摘要带 `user_driven = true`。未指定 `task_id` 时，hub 建任务并记一条流水，`Task.branch` 取实际的 worktree 分支。加入已有任务时保留原分支和目标。
- 首条消息是用户的话，照常显示，不算队伍的话（不静音）。
- 和别的 Leader 一样能 `bonfire team spawn` 开 Worker。

**指定 Leader 开 Worker**

- 只有双方协商 `user_workers` 的 owner 能发。用 `machine_id`、`env_id` 和 `parent_session_id`（32）指定当前 Leader，带 `role = WORKER`。不能同时恢复对话。空 id、角色错误、已结束、已 `done` 或窗格未确认回 `invalid`，找不到回 `not_found`，上级环境离线回 `env_offline`。串联 hub 不支持。
- hub 沿用 Leader 的工作区、默认目录和启动配置，忽略客户端的 `parent_pane_id`。目标运行时须在 `EnvInfo.caps` 报 `team_limits`，否则回 `unsupported`。本机启动权限、目录限制、`[team]` 开关、Worker 总数、每个 Leader 的配额和每日配额与 `spawn` 相同。并发启动也占名额。启动可能在队列里等候，hub 首次投递前会再核对 Leader 和运行时能力。
- 启动命令按 `request_id` 去重。hub 登记 Worker 后才发首条消息。带附件时，hub 发 `defer_first_message = true`（33），让运行时先接收文件，等后续 `SendMessage` 再一起发送。客户端不能设置这个字段。
- 这个 Worker 的摘要带 `user_driven = true`，首条消息算用户的话。`team status` 标明来源。Leader 对它的权限、卡片处理和求助路径与自己开的 Worker 相同。下表的指挥权规则只适用于 Leader。

**谁指挥 Leader**（`user_driven`）

| 事 | Keeper 开的 Leader | 用户开的 Leader |
| --- | --- | --- |
| 它的 `bonfire team escalate` | 给 Keeper | 直接给用户 |
| Worker 的卡，Leader 超时没答 | 再给 Keeper | 直接给用户 |
| 卡住的第一步（第 5.10 节） | 告诉 Keeper | 直接算用户的 |
| Keeper 的 `team status` | 列出 | 列出，标明用户在指挥 |
| Keeper 的 `team wait` | 它的卡片、轮次结束会叫醒 Keeper | 不叫醒 |
| Keeper 对它 `send`、`answer`、`stop` | 可以 | 回 `forbidden` |

Leader 自己的卡片本来就直接给用户，不变。

**建 worktree**：`StartSession.worktree{branch, base}`，带不带 `role` 都行。

- 只转给 `EnvInfo.caps` 列了 `worktrees` 的环境；否则 hub 回 `unsupported`，不在主目录里开。
- daemon 在启动 agent 之前按顺序做，任一步失败就回错误、不留半成品、不在主目录里开：
  1. cwd 要在 git 仓库里（`git rev-parse --show-toplevel`），否则 `invalid`。
  2. `.bonfire/worktrees/` 要被忽略：`git check-ignore` 不认时，往 `<git common dir>/info/exclude` 加一行 `/.bonfire/worktrees/`。不改 `.gitignore`。
  3. 分支名：空就起 `leader-<MMDD>-<4 位十六进制>`（普通会话用 `session-`）；`git check-ref-format --branch` 不过回 `invalid`；同名分支或目录已有时加 `-2`、`-3`。目录名是分支名把 `/` 换成 `-`。
  4. `base` 空时用当前分支（游离 HEAD 时用它的提交）；`git rev-parse --verify <base>^{commit}` 不过回 `invalid`。
  5. `git worktree add -b <branch> <repo>/.bonfire/worktrees/<name> <base>`。
  6. agent 的 cwd 是 worktree 里和原 cwd 一样的相对位置。
- daemon 在会话报告里带 `worktree{dir, branch, base, repo_root, state: ACTIVE}`，重启后仍记得。hub 照抄进摘要。
- 所有 git 命令都不弹窗口（Windows 上 `HideWindow`）。

**结束以后**：

- 会话报 `not_running`（Leader 也包括 `bonfire team done` 后结束），worktree 还是 `ACTIVE`：hub 改成 `ASK`。`ASK` 算「需要你」，不推送。会话恢复后回到 `ACTIVE`。
- 客户端在这个会话上显示一张卡：「worktree 留着还是删掉？」，写分支名和路径，按钮「留着」「删掉」。
- `ResolveWorktree{session, action, force}` → `WorktreeResult`。只有 owner，且双方报了 `user_leaders`；会话还在跑回 `busy`。
  - `KEEP`：hub 改成 `KEPT`，回 `done`。之后会话页仍有「删掉 worktree」。
  - `DELETE`：hub 发 `RemoveWorktree{env_id, dir, branch, base, force}` 给那台电脑（离线回 `env_offline`），应答原样回给客户端。
- daemon 删之前先数：未提交的文件（`git status --porcelain` 的行数）、`base` 没有的提交（`git rev-list --count <base>..<branch>`）。有一个不为 0 且没带 `force`：什么都不动，回 `done = false` 和这两个数。
- 客户端照这两个数问一次，比如「有 3 个文件没提交、2 个提交没合进 main，删掉就没了」，用户确认后才带 `force` 再发。不自动带 `force`。
- 删：`git worktree remove`（`force` 时加 `--force`）；分支已合进 `base` 时 `git branch -d`，`force` 时 `git branch -D`；没合进又没 `force` 时分支留着，`branch_kept = true`。worktree 目录已经不在了算删成。
- daemon 只删自己建的、记录里有的、在 `.bonfire/worktrees/` 下的 worktree，别的回 `forbidden`。删完报 `REMOVED`。
- 老客户端不认这些字段：Leader 显示成普通 Leader，worktree 卡不出现。

## 6. `session/<id>`：轮次和条目

### 6.1 三种数据

运行时把对话转换成 `Item` 时，实时和历史记录都从用户文字开头去掉 daemon 附加的工具手册、项目流水和项目简报。重读原生历史时也识别旧版角色指南。队列交付核对仍使用实际送给 agent 的文字。

| 类型 | 说明 | 存在哪 |
| --- | --- | --- |
| `Item` 条目 | 对话记录规范化以后的一条：一段文字、一次思考、一次工具调用、一个工具结果、一张图、一条通知 | hub 存一份，daemon 是源头 |
| `Turn` 轮次 | hub 折叠出来的一轮：从用户说的一句话开始，到下一句为止 | hub 计算并存储 |
| `LiveTail` 实时输出 | agent 正在生成、还没写进对话记录的内容 | 不存，只保留最新一份 |

`Item` 的主要字段：

| 字段 | 说明 |
| --- | --- |
| `seq` | 在这个会话里从 1 开始连续编号，由 hub 分配 |
| `kind` | `text`、`thinking`、`tool_use`、`tool_result`、`image`、`notice`；还有客户端不显示的 `marker`：一轮的开始、结束，或者 agent 输入队列的变化（第 6.5 节） |
| `notice_kind` | `notice` 是什么事，客户端按它显示：`interrupted`、`compacted`（第 5.1 节）、`task_notification`（第 6.7 节）、`api_error`（第 6.8 节）、`local_command`（Claude 的本地命令和输出）、`unchanged`（什么都没改的命令，不显示，第 8.3 节）、`away_summary`（Claude 写的「离开期间」回顾）、`wakeup`（定时唤醒，第 6.5 节）、`branch`（Pi 的分支总结）、`extension`（Pi 扩展的消息）。`marker` 的：`queue_add`、`queue_take`（第 6.5 节）、`branch`（第 6.6 节）、`background_start`、`task_notification`（第 6.7 节） |
| `turn_start`、`turn_end`、`queued` | agent 适配器标的：这句用户的话开始新一轮；这一轮在这里结束；这句话是干活时排进去的（第 6.5 节） |
| `role` | `user`、`assistant`、`system` |
| `text` | 正文。daemon 上报时截断过的话，带 `full_size`（全文字节数），全文另取 |
| `tool_use_id`、`tool_name`、`tool_input` | 工具调用和结果靠 `tool_use_id` 配对 |
| `tool_kind`、`tool_summary`、`file_path`、`lines_added`、`lines_removed` | 工具调用是干什么的，由 agent 适配器认出来：种类（读文件、改文件、跑命令、搜代码、上网、子 agent、待办、其它），一句话说明（命令、路径、搜索词），读或改的文件，改动加减的行数 |
| `diff` | 改文件的工具调用改了什么，由 agent 适配器算好，App 直接画成红绿行：每行一个记号，`+` 加的、`-` 删的、空格是前后没改的（只留改动前后各 3 行）；`@@` 开头的一行表示中间省掉了没改的行（Codex 的补丁会带原来的位置，如 `@@ -12,7 +12,8 @@`）。Claude 的 Edit、MultiEdit、Write，Codex 的补丁，Pi 的 edit、write 都有。新建的文件整个算加的。最多 24 KB，截断时最后一行是 `@@` |
| `ts_ms` | 时间 |
| `is_error` | 工具结果是出错的；后台任务的通知失败了（第 6.7 节） |
| `compaction` | 压缩的通知条目上：手动还是自动、压缩前后的 token 数、耗时（第 5.1 节） |
| `api_error` | `api_error` 提示上的结构化原因（第 6.8 节） |
| `source` | 在 agent 对话记录里的位置，排查问题用 |
| `image` | `kind` 是 `image` 时：类型、大小、尺寸、`blob_id`。daemon 读得到图的内容时才有 `blob_id`，用 `GET /v1/blobs/{id}` 取（第 3.4 节） |
| `attachments` | 用户的话带的文件（第 8.1 节）：`blob_id`、文件名、类型、大小。窗格会话收到文件路径、类型和大小，daemon 识别后从 `text` 去掉这段元数据。工具结果上的附件来自 `bonfire share` 的 `bonfire-share:<blob id>/<文件名>` 标记（`features.md` 第 4.4 节） |
| `parent_tool_use_id`、`child_session_id` | 子 agent 产出的条目归属：启动它的上级工具调用 id，以及子 agent 自己的会话/线程 id（agent 暴露时） |
| `raw_type`、`raw_json` | 无界面运行时透传未识别事件时的原始事件类型与 JSON 负载。`notice_kind` 填 `raw:<type>`，`text` 填事件摘要，可以为空 |
| `client_msg_id` | 回显发消息时的 `SendMessage.client_msg_id`，方便客户端去重 |
| `task_id`、`task_ended` | 后台任务通知（第 6.7 节）：Claude 的原生任务 id；`task_ended` 为真时这条通知结束该任务（有 `<status>`，或 Monitor 到期）。中间的 Monitor 事件带 `task_id`、`task_ended` 为假，不结束 |

同一轮里，带同一个非空 `tool_use_id` 的 `tool_use` 条目表示一次调用。第一条定位置和开始时间；结果之前的后续条目按 `seq` 更新名称、输入、种类、摘要和路径。空字符串和未指定的种类保留旧值。带 `diff` 或任一非零行数时，差异和两个行数一起替换，另一项可以归零。`tool_result` 也可带最终路径、差异和行数。没有 id 的调用各算一次。

实时和历史用同一套合并规则。daemon 只上报有新内容的工具更新；hub 用合并后的调用算步骤、正在做什么、改动和最近活动。原始条目的序号照常用于续传。沿用现有条目格式，新客户端也能合并旧 daemon 留下的更新；旧客户端仍可读这些条目，可能各画一次。

ACP 的运行中帧可同时带输出和工具更新，两者都处理。ACP 重读历史时直接补齐第一条工具调用，保留原来按事件位置记录的历史游标。

Agy 命令结束时读取原始输出里的退出码和合并输出。退出码非零时工具条目标为失败。

ACP 工具取消时保留输出并结束工具条目。Agy 用 `_meta.antigravity.swarm` 标记的原生 worker 启动归入子代理工具。

Agy 的 `update_steps` 工具更新转成待办列表。只上报工具标题时也能识别，步骤按工具给出的顺序显示。

ACP 的 `refusal`、`max_tokens`、`max_turn_requests` 结束原因为失败，并记录原因。

无界面运行时的压缩轮次用 `/compact` 用户条目开头，适配器用单独的 `compacted` 条目报告完成。自动续跑用系统提示开轮，`notice_kind` 留空。

`Turn` 的主要字段：

| 字段 | 说明 |
| --- | --- |
| `turn_id`、`rev` | `rev` 每次更新都变。无界面运行时中在线 `turn_id` 只要求会话内跨进程唯一，不要求与原生历史重读 id 一致；原生锚点可在开轮时或轮结束时晚绑定，外部终端续写若无稳定锚点则触发 `rewritten: true` 整段重取 |
| `state_seq` | 这一轮的状态在没有新条目时变了（卡住的一轮被标成 `interrupted`），记下当时下一个条目的 `seq`。老客户端忽略。见第 6.2 节 |
| `prompt` | 用户的那句话 |
| `answer` | 最后一段回答文字（全文） |
| `steps` | 按顺序的每一步：一段话一步；连续的工具调用合成一步，连续的思考也是。每步带种类、数量、条目范围、开始和结束时间（从上一步结束算起）。文字步骤带这段话（`text`，截到 4 KB，截过的话 `text_full_size` 是全文字节数，全文在条目里）；工具步骤带按种类的计数（`tools`）；提示步骤（`notice`）的 `label` 是 `notice_kind`，`text` 同样截到 4 KB，压缩的带 `compaction`，模型报错的带 `api_error`（第 6.8 节） |
| `edits` | 这一轮改过的文件，按第一次改的先后：路径、加减的行数。工具结果说成功了才算（被拒绝的不算），最多 200 个 |
| `activity_kind`、`activity`、`activity_since_ms` | 这一轮还在跑时，agent 正在做什么：最近一个还没出结果的工具调用；没有的话是在想或在写（`activity_kind` 不设），从上一条条目算起 |
| `stats` | 工具和思考的次数、总耗时 |
| `state` | `running`、`done`、`interrupted`。会话变为 `not_running` 或从宿主报告里消失时，hub 立即把还开着的轮次记为 `interrupted`，写入结束时间，并向订阅者发 `TurnUpdate`。宿主只报空闲或做完时，等 5 秒仍无新条目才中断（例如 Claude 在回答前被 Esc 打断）。之后同一轮再写入条目就重新打开（`internal/hub/stalled.go`，`ui-polish.md` 的 F27）。会话有待答的卡片时不算停住（agy 等提问、等权限时宿主报做完），卡片没了再从头等 5 秒；卡片交回电脑的，等到 agent 再写条目或再工作 |
| `seq_from`、`seq_to` | 这一轮的条目范围 |
| `interjections` | agent 干活时用户发的、它在这一轮中途收下的消息（第 6.5 节） |
| `interjection_seqs` | 每条 `interjections` 随哪一条条目进来，顺序相同。App 把气泡放在这个位置，它引出的过程和回答接在下面。hub 在这里切开过程：插话前后的工具调用是两段 |
| `interjection_attachments` | 插话带的图片、文件，每个的 `seq` 是它那条插话的（2026-11-04）。daemon 把它们放在插话条目的 `attachments` 上，不另报图片条目，所以不算过程里的图 |
| `prompt_attachments` | 用户这句话带的文件和图 |
| `images` | 这一轮里出现的图（agent 截的屏、读过的图），最多 20 张。App 把它们显示在各自那一步里，不另外列出 |
| `shared` | 这一轮 agent 用 `bonfire share` 添加的会话附件，最多 20 个。每个带工具结果的 `seq`，客户端据此把附件显示在对应过程后面 |
| `started_at_ms`、`ended_at_ms` | 这一轮开始、结束的时间 |
| `abandoned` | 对话回到了这一轮之前，它不再算进对话，客户端不显示（第 6.6 节）。`source_from` 是 hub 自己用的：这一轮从对话记录哪里开始 |
| `digest` | 这一轮一行的简报，小模型写的（第 5.7 节）；还没有是空的 |

截断上限沿用常见做法：工具输出 4 KB，其它文字 24 KB；待办工具（`tool_kind` 是待办）的输入到 32 KB，hub 要从里面读清单（第 5.6 节）。全文用请求 `ItemFullRequest{session, seq}` 取，应答是那条 `Item`。hub 没有存全文时，按条目的 `source` 向 daemon 要（`SourceItemFull{session, source}`，应答 `Item`），最多 1 MB。

### 6.2 订阅和续传

- 订阅：`Subscribe{topic: "session/<机器>/<环境>/<会话>", since, history, lazy_images}`。
  - `history`：这份对话记录的身份。
  - `since`：本地从头连续拿到的最后一个 `seq`（下文叫 since_seq）。
  - `lazy_images`：App 都带 true。图片本来就只给 `blob_id`、另外取（第 3.4 节），hub 不看这个字段。
- hub 回 `Ok`，然后按顺序推：
  1. 快照 `SessionSnapshot{session, history, rewritten, turns, to_seq}`：最近 20 轮，`to_seq` 是 hub 上最后一个 `seq`；
  2. 补发的条目：几批 `SessionItems`，带 `backlog: true`；
  3. 手里有实时输出的话，当前那份 `LiveTail`（第 6.4 节）；
  4. 之后实时推。
- hub 的处理：
  - 带了 `history`，而它和 hub 的不一致（对话记录被改写了，比如 rewind），或者 since_seq 比 hub 上最后一个 `seq` 还大：快照带 `rewritten: true`，客户端丢掉这个会话的本地缓存。不带 `history` 的不算改写。
  - 补发 `seq > since_seq` 的条目，每批最多 500 条、1 MB，最多 8 批。还没补完时最后一批带 `more_after: true`，客户端改用分页接口取，或者直接跳到最新一页。
  - 快照里的轮次：带了 since_seq 和 `history`、又没被改写时，只放 `seq_to > since_seq` 的轮次，加上被放弃的（第 6.6 节），加上 `state_seq > since_seq` 的（状态变了但没有新条目，比如卡住的一轮被标成 `interrupted`）。
  - 不带 since_seq 的订阅（第一次打开会话页），和被改写的：快照照旧给最近 20 轮，条目从最新那一轮的第一条补起。带 since_seq、不带 `history` 的：快照给最近 20 轮，条目从 since_seq 后面补。
  - App 断线重连后按这个续：since_seq 是本地轮次里最大的 `seq_to`，`history` 是上次快照的。原来每次都从零订阅，hub 每次重发 20 轮，慢的蜂窝网络上一次几百 KB 发不完、连接被断、重连再发（`ui-polish.md` F14）。
- 会话已有订阅、hub 首次存下非空的 `history` 时，若本批未改写对话，hub 会先补发一份快照。它不带轮次，`to_seq` 是本批之前的最后一个序号。随后照常推新条目和轮次，并重发仍有效的 `LiveTail`。
- 实时推的每一批都是 `SessionItems{session, history, from_seq, to_seq, items}`：
  - `from_seq` 等于本地的最后一个 `seq` 加 1：直接接上。
  - 大于：说明中间缺了，用 `after_seq` 补拉（第 6.3 节）。
  - 小于：是重复的，按 `seq` 去重。
- 轮次用 `TurnUpdate{session, turns[]}` 推，按 `turn_id` 覆盖。

### 6.3 分页

| 请求 | 应答 | 说明 |
| --- | --- | --- |
| `TurnsPageRequest{session, before_turn_id, limit}` | `TurnsPage{history, turns, has_more}` | 会话页往上翻。只给轮次，不给条目。`before_turn_id` 为空是最新一页；`limit` 不填或超过 100 按 20 |
| `ItemsRequest{session, seq_from, seq_to}` | `ItemsPage{history, items, to_seq, more_after}` | 展开一轮时取它的条目 |
| `ItemsRequest{session, after_seq, limit}` | 同上 | 补缺口 |

- 一页条目最多 500 条、1 MB，没取完 `more_after` 为真。
- 会话不存在回 `not_found`。

### 6.4 实时输出

agent 正在写、还没写进对话记录的那段话（三家都是一段写完才写进记录）。

| agent | 屏上怎么认出正在写的那段 |
| --- | --- |
| Claude | 输入框上面最后一个「⏺」开头的块，下面只有转圈那行；工具调用、这一轮结束、用户的话都不算 |
| Codex | 输入框上面最后一个「•」开头的块：圆点是灰的，后面是普通的字。工具调用的圆点或动词是粗体（「• Ran …」「• Searched the web …」）；Codex 自己的提示（「• Model changed …」「• Permission selection requested …」）按字认出来；「Worked for」「└ Tip」表示这一轮结束了 |
| Pi | 编辑框（上沿那条线干活时写「⠼ Working」）上面、用户的话（带底色）下面的普通字，缩进一格；工具框带底色，思考是斜体，碰到就停 |

比屏幕还长的一段，开头已经滚出屏幕：剩下的部分接在上一次读到的后面。

- `LiveTail{session, turn_id, text, ts_ms, suggestion, thinking, tool_use_id, tool_output}`，每次推整段，后一份覆盖前一份。`turn_id` 是正在跑的那一轮；无界面运行时可同时带流式思考（`thinking`）与运行中工具输出（`tool_use_id`、`tool_output`），老客户端自动忽略。
  - Pi 的部分结果放进运行中工具输出；agent 改写整段时，新内容覆盖前一段。
- 最多 8 KB，太长只留结尾（正在写的是结尾）。
- daemon 只在有人订阅了这个会话时读屏；agent 正在工作时才产生这份数据。
- agent 停下来等人时，同一份 `LiveTail` 带上 `suggestion`：Claude 在空输入框里给出的灰色建议（下一句可以发什么），App 显示在输入框上方，点了直接发。新会话里「Try "…"」那种示例不算；输入框里有字、有对话框时没有。建议变了、没了都推一次，`text` 是空的。hub 把建议截到 500 字。
- 同一次读屏顺带看屏上的权限模式（Claude 的底栏「⏸ manual mode on」，Codex 最后一行「Permission selection requested: …」），和上次读到的不一样就随下一次 `ItemsReport` 的 `meta` 报上去：电脑上切了模式，手机不用等下一条消息就知道。

开关：

| 谁 | 做什么 |
| --- | --- |
| hub | 会话有了第一个订阅者，给它的机器发 `WatchLive{session, on: true}`；之后每 20 秒续一次，机器重连时马上续。最后一个订阅者走了，发 `on: false`，丢掉手里那份 |
| daemon | 每秒读一次屏（只读可见部分），变了才推。75 秒没续就停 |

hub 推空的 `LiveTail`、客户端把它收起来的时候：

- 新条目里有 agent 的文字：这段写进记录了。空的推在条目后面，客户端先拿到正式的那段，不会空一下；
- 这一轮结束、对话记录被改写、会话结束、机器断线。

daemon 读到屏上的字没了，先等 3 秒再推空的：agent 的状态往往比对话记录先变。这期间对话记录报上了 agent 的文字，hub 已经随条目清掉了，就不推。

客户端：

- 这一轮结束前一直显示，收到空的才收起。不看会话状态，因为状态会比条目先到。
- 收到快照时先清掉自己手里的，新订阅的客户端在快照之后收到当前这份。

其它：

- daemon 不重复推已经写进记录的那段：每报一条 agent 的文字记一次数；读屏时发现数变了，就把这时屏上那段当成写完的，之后读到一样的不推。刚开始看时屏上那段也先当成写完的，变了再推。
- 读屏的办法每种 agent 不同（上表）。以 Claude 为例：输入框上面、和输入框之间只隔着转圈那一行的最后一段 `⏺` 文字。中间隔着工具调用、这一轮的结束行或别的提示，就是没在写。终端折的行要拼回去：Claude Code 只在空格处折行，一个词比一行还长才硬切。
- 回答比一屏还高时，开头会滚出屏幕。Claude Code 写的时候整个对话只在屏上，回滚区里没有，写完才印回去。这时屏上剩下的接在上一次读到的后面：在上一次的文字里找屏上这部分开头的 24 个字，从那里接上；找不到就当没在写。

### 6.5 排队的消息

agent 干活时发的消息（不管从电脑上还是 App 里）先进 agent 自己的输入队列，之后两种去向：这一轮中途就被收下，或者等这一轮结束，作为下一轮的开头。这段时间里它们不在对话里，要单独显示出来。

| 谁 | 做什么 |
| --- | --- |
| daemon | 从对话记录里认出队列的变化，报成 `marker` 条目：`notice_kind` 是 `queue_add`（进队，`text` 是消息）或 `queue_take`（被收下或被撤回）。中途收下的消息另报一条用户文字，带 `queued`、不带 `turn_start` |
| hub | 按 `marker` 维护会话摘要的 `queued`（还在排队的消息，最多 20 条，每条最多 500 字）；中途收下的记进这一轮的 `interjections`。会话结束、对话记录被改写时清空；agent 停下来（`host_status` 变成 `idle` 或 `done`）时也清空：停下来的 agent 已经把排队的都收下了，剩下的是没认出来的（`ui-polish.md` F15） |
| 客户端 | 会话页底部按 `queued` 显示「排队中」的气泡；`interjections` 显示在那一轮里它被收下的位置（`interjection_seqs`），标「中途补充」 |

- 「收下」认不上（比如对话记录读到一半才开始跟）时，`queue_take` 找不到对应的消息就不管，不会出错；会话结束时队列清空。
- Claude Code 把排队写进对话记录（`queue-operation` 记录和 `queued_command` 附件）。后台任务的通知也走这个队列，不算。
  - 带图的消息：排队时正文里是 `[Image #1]`，daemon 换成「[图片]」（`queue_add`、`queue_take` 一样换，才对得上）；中途收下时 `queued_command` 的 `prompt` 里有图片块，daemon 去掉 `[Image #N]`，图挂在插话条目上（2026-11-04，`ui-polish.md` F23）。
- Codex 不记排队。干活时按回车的话（「引导」）在被收下时记成同一轮里的又一条用户消息，没有标记。daemon 跟着 `task_started`、`task_complete` 数：一轮里第二条起的用户消息带 `queued`，hub 就记进 `interjections`。Codex 提问后用户的回答（`<send_user_message_question_reply>` 加 JSON，第 7.3 节）也这样报，正文改成「「问题」+ 换行 + 回答」。
- Codex、Pi 的排队看不到：App 在 agent 干活时发出一条消息后，自己在底部先显示一个「排队中」气泡，等它出现在某一轮里（成了中途补充，或者下一轮的提问）就去掉；agent 停下 15 秒后还没出现也去掉。
- Claude 的排队记录（2.1.308 实测）：
  - `enqueue`：进队；
  - `remove`：中途收下（后面跟 `queued_command` 附件），或者被撤掉；
  - `dequeue`：一轮结束后取走第一条（不带内容，后面跟那条用户消息）；
  - `popAll`：电脑上在空输入框里按上键，排队的全部拉回输入框，每条一个记录。daemon 也报成 `queue_take`。
  - 定时唤醒（`/loop`、`ScheduleWakeup`）：唤醒的提示先 `enqueue`、马上 `dequeue`，再记一条 `system` `scheduled_task_fire` 和一条 `isMeta` 的用户消息（`turnOrigin: scheduled`，内容就是提示）。daemon 把这条用户消息报成 `queue_take` 和一条开始新一轮的 `notice`（`notice_kind: wakeup`，`text` 是提示）。两端把它显示成一行「定时唤醒」加提示，不当成用户的气泡。

**立即发送、撤回、清空**（Claude 2026-11-02，Codex、Pi 2026-11-03；无界面运行时新增 `message_id` 与 `QUEUE_ACTION_KIND_CLEAR`）：`QueueAction{session, action, index, text, message_id}`，应答 `QueueActionResult{text, texts[]}`。`QUEUE_ACTION_KIND_CLEAR` 一次清空全部排队消息并在 `texts` 按序返回；`message_id` 供无界面运行时按原生 id 精确撤回单条。hub 和这个会话的 `SendMessage` 用同一把锁，一个一个转给 daemon。Claude 这样做：

| `action` | daemon 做什么 |
| --- | --- |
| `QUEUE_ACTION_KIND_SEND_NOW` | 按 Ctrl+X Ctrl+S（Claude 的 `chat:sendNow`，同 Ctrl+Enter）：前台在跑的命令挪到后台，排队的消息马上交给模型，算这一轮的中途补充 |
| `QUEUE_ACTION_KIND_WITHDRAW` | 撤回 `queued` 里的第 `index` 条（`text` 是 hub 显示的那段，用来核对）。Claude 只能整队拉回，所以：<br>1. 从对话记录算出完整的排队（hub 只存前 500 字）；<br>2. 屏幕上输入框空着、有「Press up to edit queued messages」才继续，输入框里有字回 `refused`（`input_draft`），已经没有排队回 `not_found`；<br>3. 按上键，全部拉回输入框；<br>4. 一次按一下 Ctrl+U，每次读屏，删空就停。空输入框里的 Ctrl+U 是往上翻半页，不能多按；<br>5. 剩下的按原来的顺序重新排进去；<br>6. 撤回的那条整段回给 App，App 接在输入框已有的字后面 |

Codex、Pi（0.166、1.4 实测）：

| | Codex | Pi |
| --- | --- | --- |
| 手机发的消息 | 回车是「引导」：马上交给 Codex，模型下一个工具调用后读到。屏上列在「Messages to be submitted after next tool call」下面 | 回车是「Steering:」，等这一轮的工具调用结束（Alt+Enter 是「Follow-up:」）。屏上只显示每条的第一行，太长截成「...」 |
| `QUEUE_ACTION_KIND_SEND_NOW` | 屏上有等着的引导才按 Esc（「press esc to interrupt and send immediately」）：打断这一轮，引导的消息作为新一轮马上发出。没有就回 `not_found`，什么都不按（这时 Esc 只会停下这一轮） | 屏上有排队才做；编辑框里有字回 `refused`（`input_draft`）。按 Esc：停下这一轮，排队的回到编辑框（`\n\n` 隔开）；等它停下、编辑框有字，回车发出。Pi 没有不打断就交出去的键 |
| `QUEUE_ACTION_KIND_WITHDRAW` | 不支持（`unsupported`）：引导的已经交给 Codex。Tab 排的（「Queued follow-up inputs」）能用 Shift+Left 拉回最后一条，但会顶掉输入框里的字，手机发的也不是这种 | 和 Claude 一样整队拉回（Alt+Up；Windows、WSL 上 Pi 绑的是 Alt+Q）、清空、其余排回去。完整的文字：daemon 记着最近 30 分钟往这个窗格打过的字（最多 20 条），和屏上每条的第一行对上。对不上的（电脑上打的、Follow-up）回 `invalid`，什么都不按：排回去会弄丢它 |

- Codex、Pi 的「排队中」是 App 自己显示的（发出后、还没出现在哪一轮里）。撤回时 `index` 是它在 App 自己那几条里的位置，`text` 是发出的原文。
- 哪些能用，daemon 在 `AgentInfo.actions` 里说（第 11.1 节），App 按它显示菜单：`queue.send_now`、`queue.withdraw`。老的 daemon 不报，App 当作只有 Claude 能用这两项。
- **无界面运行时，`queue_add`/`queue_take` 怎么报**（老 App 照旧显示）：
  - 条目的 `client_msg_id` 是这条排队消息的 id，新 App 撤回、立即发送时填进 `QueueAction.message_id`；老 App 照旧按 `index` 和 `text` 撤回。
  - 队里还有要发的消息时，会话报 `WORKING`：hub 在 `idle`、`done` 时清空 `queued`，这样不会提前清掉。
  - 队头发送失败时会话回到 `done`，daemon 随后把整个队列重报一遍（每条先 `queue_take` 再 `queue_add`），对话里另有一条提示。
  - 没声明 `runtime` 能力的老 App 会把发给忙着的 Codex、Pi 的话自己显示成「排队中」（见上）。hub 发给它的 `SessionSummary` 里，无界面运行时下 Claude 以外的会话在 `working` 时不带 `queued`、`team_queued`，免得一条显示两次；不在 `working` 时（比如队头发送失败、等用户处理）照常带，好让用户撤回或立即发送；Claude 的照旧带。声明了 `runtime` 的 App 看到全部。
    - 这样做已知的现象（老 App 不改，先这样）：
      - 会话忙时，只有发消息的那台设备看得到「排队中」（App 自己记的）；别的老设备看不到这条排队。
      - App 自己记的那条，等哪一轮的开头出现这句话时消失；在别的设备上撤回、清空的，这台设备上要等会话不忙了才消失。
      - 会话停下、队列还在（比如队头失败）时，App 自己记的「排队中」已经消失，改由 hub 下发的 `queued` 显示；会话再忙起来，又换回 App 自己记的。
- **无界面运行时（`runtime` 能力）**：`after_turn` 排队统一由 daemon 运行时本地落盘维护（不再交给各 agent 原生队列），对所有 agent 均开放 `queue_after_turn`、`withdraw_queued`、`clear_queue` 且默认忙时投递为 `after_turn`；当前轮结束（`TurnEndedEvent`）后按顺序发 `now_if_idle`，若 agent 在两轮之间自主启动了唤醒轮则先等其结束再发下一条。`QUEUE_ACTION_KIND_WITHDRAW` 与 `QUEUE_ACTION_KIND_CLEAR` 均为 daemon 本地操作；`QUEUE_ACTION_KIND_SEND_NOW` 将排队消息转为 `steer` 发出（`AgentCaps.steer` 为假时该项不可用）。适配器的队列事件仅跟踪中途 `steer` 的生命周期。

### 6.6 回到之前某一句

Claude 的对话记录是一棵树：每条记录写着父记录（`parentUuid`）。回到之前某一句（`/rewind`、Esc Esc）以后，下一条记录的父记录在那句话之前，中间那段还留在文件里，只是不再算进对话。发出去马上中断、还没回答的那句话，Claude 也是这样收回输入框的。

| 谁 | 做什么 |
| --- | --- |
| daemon | 读对话记录时跟着这棵树：一条记录的父记录在最近一次提问之前，就在它前面报一个 `marker` 条目，`notice_kind` 是 `branch`，`text` 是「被撤掉的第一行的位置 这一行的位置」（两个字节偏移）。并行的工具调用也会指回前面，但不会跨过这一轮的提问，不算。压缩（`compact_boundary`）没有父记录，也不算。从游标接着读时，先把游标之前的记录过一遍，回退到那之前的位置也认得出 |
| hub | 每一轮记下它从对话记录哪里开始（`Turn.source_from`）。收到 `branch`，把开始位置落在那一段里的轮标成 `abandoned`（本次报告里的和存着的都看），推 `TurnUpdate`。被撤掉的轮的回答不算「最后一句」 |
| 客户端 | 不显示 `abandoned` 的轮，看图时也不翻它们的图 |

**从这里重来**（Claude 2026-11-02，Codex、Pi 2026-11-03）：长按自己说的话 →「从这里重来」→「回退对话和代码」或「只回退对话」（Codex、Pi 只有「从这里重来」一项）。`Rewind{session, prompt, skip, restore_code, turn_id, target_seq, anchor, dry_run}`，应答 `Rewound{code_restored, continued_by, files_changed[], insertions, deletions}`（无界面运行时只按原生锚点 `anchor`（或本身即锚点的 `turn_id`）精确回退，`dry_run` 只预览不改盘，换新会话 id 时填 `continued_by`；老客户端发来的 `prompt+skip` 由 daemon 运行时按「`turn_id -> 锚点`」表翻译，查不到锚点直接回 `not_found`，适配器绝不靠提示词猜）。hub 和这个会话的 `SendMessage` 用同一把锁，最多等 90 秒；成功后马上把 `turn_id` 那一轮和之后的标成 `abandoned`，不等 Claude 写下一条记录。

1. 和发消息一样先查：agent 空闲、没有对话框、输入框是空的，否则拒绝（`busy`、`dialog_open`、`input_draft`）。
2. 打 `/rewind`，出来一列说过的话，最新的在下面，选中的是最底下的「(current)」。
3. 一次按一下上键，每次读屏，看选中的是不是这句话（比第一行，屏幕上被截断的用「…」前面的部分比）。`skip` 是后面有几轮说的是同一句话，跳过这么多个才算。到顶还没找到，按 Esc 关掉列表，回 `not_found`。
4. 回车，出来确认页。没有代码改动时是「Restore conversation / Summarize from here / Summarize up to here / Never mind」；有改动时前面多「Restore code and conversation」「Restore code」。按 `restore_code` 选「Restore code and conversation」，或者「Restore conversation」；没有前者就只回退对话，`code_restored` 为假。
5. Claude 把那句话放回输入框，daemon 一次一个 Ctrl+U 清掉（同第 6.5 节），App 把它放进自己的输入框，改了再发。
6. 之后 Claude 写下一条记录时，daemon 报 `branch`，hub 把那句话和之后的轮标成 `abandoned`。

- Claude 只能回退用 Edit、Write 这类工具改的文件，用 Bash 或手动改的不管（确认页上也这么写）。
- App 按 `AgentInfo.actions` 显示：有 `rewind` 才有这一项，有 `rewind.code` 才分两项。老的 daemon 不报，App 当作只有 Claude 能用。

Codex、Pi 不回退代码，`code_restored` 总是假。前后的检查、清空输入框同 Claude。

Codex（0.166 实测）：

1. 按 Esc，等屏上出现「esc again to edit previous message」；再按 Esc，开始浏览：「Browsing transcript · … ←→/hl prompts · … ↵ rewind · esc back」，最新的一句反白。
2. 一次按一下左键，每次读屏，看反白的是不是这句话（折行拼起来比）。到最早一句左键不动了，就按 Esc 退出浏览，回 `not_found`。**不在浏览时不能按左键**：空输入框里左键会打开 Codex 的 agent 列表。引导的消息也在这一列里，但 Codex 不让回到它前面。
3. 回车：屏上「Conversation reverted to this point. File changes are unchanged.」，那句话回到输入框。
4. 之后 Codex 在**新的对话记录文件**里接着写：`rollout-<时间>-<会话 id>_<文件 id>.jsonl`，第一行 `session_meta` 带 `history_base{thread_id, end_byte_offset}`：接在哪个文件（会话 id 指第一个文件，否则是 `_` 后面的文件 id）的哪个字节之前。daemon 把这一串文件拼成一份读：前面的文件读到那个字节，新文件跳过第一行；回退几次就串几个。每换一个文件，这一份的 `history` 就变，hub 整份重读（第 6.2 节的 `rewritten`），撤掉的几轮自然没了。电脑上回退的也一样。

Pi（1.4 实测）：

1. 打 `/tree`，出来整棵树；按 Ctrl+U 只列用户的话（计数行带 `[user]`）。当前分支上的标「•」，选中的是「›」。
2. 一次按一下上键，每次读屏，只认当前分支上的（别的分支是以前回退留下的），比法同上（Pi 把换行变成空格，太长截断）。计数到 1 还没找到，按 Esc 关掉，回 `not_found`。
3. 回车，Pi 问「Summarize branch?」，选第一项「No summary」（最接近只回退对话），屏上「Navigated to selected point」，那句话回到编辑框。
4. Pi 这时什么都不写。下一条消息挂在那句话之前，成了新分支；daemon 读到就从头重读当前分支，报 `rewritten`，hub 整份重读（第 6.2 节）。

### 6.7 后台任务

会话摘要的 `background` 列出后台命令、子 agent、工作流和 Monitor，保留最近 20 个，先丢已经结束的。无界面运行时通过条目的 `background_task` 传送结构化更新，可带 `task_id`（原生任务 id）、`workflow_progress[]`（工作流各阶段 `WorkflowStep{id, name, status, detail}`）和 `child_session_id`（子 agent 会话 id）。

- 子 agent 还可带 `agent_type`、`agent_name`、`agent_path`、最新的 `progress`、累计的 `tool_uses` 和 `total_tokens`。状态用 `state`，上游另有原生状态时保留在 `native_state`。耗时用 `started_at_ms` 和 `ended_at_ms`。
- 前台子 agent 从工具调用开始就有一条记录，带 `foreground = true`。`report` 是最终报告的预览，取第一段，最多 600 个 Unicode 字符。超过上限时优先在行尾或句尾截断。`summary` 存任务状态通知。报告正文走 `TOOL_RESULT`，运行时按工具输出的 256 KiB 上限保留，daemon 在条目中最多传 24 KiB。
- Claude 的后台 Agent 启动回执建立任务关联。任务结束且收到报告后，正文作为原调用的 `TOOL_RESULT`，重复通知按 `task_id` 合并。CLI 为子 agent 的报告开启新轮时，`wakeup` 条目的 `task_id` 指向该任务，正文用任务描述。
- Codex 用子线程 id 区分任务。同一次协作调用可对应多个任务。`collabAgentToolCall` 的条目保留接收者和原生状态，每个子线程的报告各有一个 `TOOL_RESULT`，可用 `child_session_id` 关联。

| 谁 | 做什么 |
| --- | --- |
| daemon | Claude 的任务通知（`<task-notification>`）报成 `task_notification` 条目，正文是它的 `<summary>`，`tool_use_id` 是启动它的那次工具调用（有的话），`task_id` 是 `<task-id>`。失败时带 `is_error`。有 `<status>`，或 `<event>` 以 `[Monitor expired` 开头，则 `task_ended` 为真；Monitor 的中间事件没有 status、只有普通 `<event>`，`task_ended` 为假。一轮结束后才收下的报成 `notice`（对话里显示「后台任务」）；干活中途收下的（`queued_command` 附件）报成 `marker`，不显示 |
| hub | 工具结果里出现下面这些话，就算这次调用启动了后台任务，说明取调用的 `description`，没有就用命令，并从结果里读出原生 `task_id`：<br>- `Command running in background with ID:`（`run_in_background`）；<br>- `moved to the background (ID:`（Ctrl+B，或者第 6.5 节的立即发送）；<br>- `Monitor started (task`；<br>- `Async agent launched successfully`（后台子 agent）。<br>结束一条在跑的任务：结束通知点名它的 `tool_use_id` 或 `task_id`（`task_ended`，或者旧 daemon 只带了 `tool_use_id`）；`TaskStop` / `KillShell` / `KillBash` 的工具结果按 `task_id`（或 shell id）对上。状态：`failed`（`is_error` 或 status failed）、`stopped`（TaskStop/Kill，或总结里有 killed、stopped）、`completed`（含 Monitor 到期）。Monitor 中间事件不结束。对话记录被改写时清空并重折 |
| 客户端 | 只在有在跑的（会话还在运行，`host_status != NOT_RUNNING`）时露出入口；最后一个结束后再留 5 秒「刚结束」再收起。全部记录（在跑的在前，已结束的按结束时间、缺失时按开始时间倒序，最近 20 个，多的写「还有 N 个更早的没列出」）放进会话的「检视」：说明、种类、跑了多久或用了多久、结束时的总结 |
| Web 客户端 | 时间线下方的「后台任务 · N 个在跑」条，能停单个任务；混合时「N 个在跑，M 个刚结束」。指针或焦点在条里时不删行、不重排，至多扣 30 秒。布局 I 的检视底部停靠默认收起的「后台任务 · N」，布局 H 的检视面板在原内容下方列出 |
| iOS 客户端 | 控制条上的「后台 N」；最后一个结束后显示「后台 · 刚结束」5 秒，面板打开时保留入口至关闭。「检视」里结束行显示耗时和距今时间 |

- 2026-11-02 实测的说法（Claude Code 2.1.308）。hub 开始跟这个会话之前就在跑的任务，看不到开始，也就不列。
- **Codex**（0.166 实测）：命令跑在「后台终端」里，工具调用先返回（`yield_time_ms` 到了），模型再去轮询；底栏写着「1 background terminal running · /ps to view · /stop to close」。daemon 从对话记录里认：
  - 开始：代码模式的 `exec`（`tools.exec_command({cmd:"…"})`）或者普通的 `exec_command` 调用，输出里有 `session_id`、没有 `exit_code`（或者「Process running with session ID N」），就是还在跑；
  - 结束：`process_id` 是那个号的 `CommandExecution`，什么时候都可能来（`/stop` 停掉的退出码是 -1）；
  - 这一轮结束（`task_complete`、`turn_aborted`）时还在跑的才算后台任务：daemon 在结束标记前报一个 `marker` 条目，`notice_kind` 是 `background_start`，`tool_use_id` 是 `proc-<号>`，`tool_name` 是 `shell`，正文是命令。它结束时报 `task_notification` 的 `marker`（失败带 `is_error`，停掉的写「was stopped」）。一轮里开始又结束的是普通命令，不报；
  - hub 收到 `background_start` 就加一个任务，不算这一轮的步骤。
- Pi 没有后台任务。

**在手机上停掉**（2026-11-03）：在跑的任务旁边有「停掉」。`StopBackgroundTask{session, tool_use_id, all}`，应答 `Ok`。只有 owner、limited 设备能发；hub 和这个会话的 `SendMessage` 用同一把锁。daemon 像打字一样先查：没有对话框、输入框是空的；agent 可以在干活。

| agent | `AgentInfo.actions` | 怎么停 |
| --- | --- | --- |
| Claude（2.1.308 实测） | `background.stop` | 打 `/tasks`（干活时也能开）。只有一个任务时直接是详情（「Shell details」「Command: …」），否则是列表（最新的在上面，「❯」是选中的，底下「↑/↓ to select · Enter to view · x to stop · Esc to close」）。从对话记录里找到启动它的那次调用，拿命令和说明去对；一次按一下上下键挪到那一行，按 x。详情页按完就关了；列表还开着、少了一行，daemon 按 Esc 关掉（只在列表还在屏上时按：别处的 Esc 会打断这一轮）。对不上回 `not_found`。Claude 随后排进一条 `<task-notification>`（`killed`，「was stopped by the user」），hub 把它标成 `stopped` |
| Codex（0.166 实测） | `background.stop_all` | 只能 `/stop` 全部停掉（屏上「Stopping all background terminals.」）。App 发 `all: true`，按钮是「全部停掉」 |
| Pi | 无 | |

### 6.8 模型 API 出错

模型 API 出错的提示是 `api_error` 条目，带结构化的 `api_error`（`ApiError`）：

| 字段 | 说明 |
| --- | --- |
| `kind` | `auth`（登录过期、密钥不对）、`billing`（余额、额度）、`rate_limit`（限流、用量到顶）、`overloaded`（529、overloaded）、`server`（其它 5xx）、`network`（超时、连不上）、`context`（上下文太长）、`request`（其它 4xx）、`other` |
| `status` | HTTP 状态码，不知道是 0 |
| `temporary` | 多半会自己好：限流、过载、5xx、网络 |
| `gave_up` | agent 已经放弃这一轮；为假时它还在自己重试 |

- daemon 按报错原文分类（`agent.ClassifyAPIError`）。Claude 的来源有两种：重试时的 `system` `api_error` 记录（只报第一次和最后一次，最后一次 `gave_up`）；放弃以后写的那条回答（`isApiErrorMessage`），以前当成回答显示（一大段 JSON），现在报成 `api_error` 提示。
- hub 把一轮里连着的几次报错合成一步：`count` 是次数，`api_error` 和正文是最后一次的。
- 客户端显示成卡片：一句白话原因，「临时故障」或「要处理」，一句怎么办；原文点开才看。最新一轮的最后一步是这张卡、agent 已经放弃、而且是临时故障时，给「重试」：发一句「继续」。
- Pi 的报错（`stopReason: error`）也报成 `api_error` 提示，但不带结构化的 `api_error`：分不了类，没有「重试」。Codex 的报错还是普通提示。
- 无界面运行时的一轮失败时，有结构化 API 错误才报 `api_error`。普通失败用 `error` 提示，带 `turn_end` 和 `is_error`。

## 7. 交互

需要人处理的事统称交互（`Interaction`）。不管它来自 hook 还是读屏，客户端看到的都是同一种结构。

### 7.1 结构

| 字段 | 说明 |
| --- | --- |
| `id` | 由 daemon 确定性地生成：同一件事重报多次，id 也相同 |
| `session` | `SessionRef` |
| `content` | 种类，是个 `oneof`：`question`（提问）、`plan`（计划审批）、`permission`（权限）、`dialog`（终端或扩展对话框）、`form`（通用 JSON Schema 表单，`FormRequest`，能力 `runtime`）。下文说的「`kind`」就是它 |
| `via` | `hook`、`screen`、`transcript`（等在对话记录里的提问，第 7.3 节）或 `runtime`（无界面运行时协议交互）；枚举里还有 `extension`，现在没有谁报。客户端不按它分支；hub 按它分：只有 `hook` 的卡片会在没人能答时交回终端（第 11.3 节）、被「回到电脑」交回（第 9.4 节），`runtime` 无终端可交回、永不自动 `hand_back` |
| `state` | `pending`、`resolved`、`expired`、`cancelled`、`handed_back`（交回终端了） |
| `created_at_ms`、`expires_at_ms` | |
| `title` | 一行摘要，列表和通知用 |
| `resolved_by` | 设备 id、设备名、时间。在电脑上答的，设备 id 是 `local` |
| `resolution` | 最后生效的那个回答 |
| `handled_by` | Worker 的卡片先交给它的 Leader：这时是 Leader 的会话；空：等用户（第 11.12 节） |
| `rev` | `fleet` 的版本号 |

按 `kind` 不同，还带下面的内容：

| `kind` | 内容 |
| --- | --- |
| `question` | `questions[]`，每题有 `id`（agent 按 id 键回答时填）、`header`、`question`、`multi_select`、`allow_custom`、`is_secret`（敏感输入，遮蔽且不记日志）、`options[]`（`value`、`label`、`description`、`preview`）。`preview` 是选了它是什么样子，agent 自己画的等宽文字（比如 ASCII 线框图），按原样显示、不折行；没有是空的（2026-11-03） |
| `plan` | `plan_markdown`；无界面运行时还带 `plan_file_path`、`allow_mode_switch`（批准时是否可切换权限模式）和 `allowed_modes[]` |
| `permission` | `tool_name`、`summary`（一行，比如 `rm -rf build`）、`input`（JSON 文本，或者对话框上显示的内容）、`reason`（agent 说的为什么要问，没说是空的）、`scopes`（agent 支持的允许范围）、`grants`（`once` 以外的每种允许方式：`scope`、`note`、`agent_label`、`option_id`）。`allow_reject_message` 表示卡片可在拒绝时附上理由。无界面运行时同时带 agent 原样给出的动态选项列表 `options[]`（`PermissionOption{id, label, kind, scope_note, destructive}`）；老字段 `scopes`/`grants` 仍填供旧端兼容。`destructive`、`destructive_reason`：允许了就改不回来，和一句中文的原因，见下面「改不回来的权限」 |
| `dialog` | `header`、`question`、`detail`、`options[]`（`key`、`label`、`detail`、`kind`：空，或者 `type_something`，选了要打字）、`rev`（问题和选项的哈希，不含光标和转圈动画）、`secret`（是密码提示）；无界面扩展弹窗另带 `dialog_kind`（`select`/`confirm`/`input`/`editor`）、`prefill`、`placeholder` |
| `form` | `FormRequest{title, message, schema_json}`：agent 通过协议发起的通用 JSON Schema 表单（能力 `runtime`） |

Agy 的目录信任使用 `dialog`。目录路径参与 `rev` 计算，回答前重新读屏核对。

**改不回来的权限**（`PermissionRequest.destructive`、`destructive_reason`，2026-11-29）：

- daemon 填，三个来源都填：hook（Claude）、读屏（Codex 的审批）、无界面运行时（Claude、Codex、ACP）。判断在 `internal/danger`，只读命令，不执行。
  - 卡上的 `input` 可能被截短（ACP 4 KB、Codex 重启后留的卡）：适配器在截之前按完整的输入判断（`runtime.PermissionReq.destructive`）。
  - hub 收到没带这个标的卡（老 daemon），自己再判断一次。
- `destructive_reason` 点名算数的那条命令或那个文件：「「rm -rf out」会递归或强制删除文件」。一行里几条命令、几行的脚本，点的是真正危险的那条，不一定是 `summary` 那一行。
- 看什么：
  - 跑命令的工具（Claude `Bash`/`PowerShell`、Codex `exec`/`commandExecution`、Pi `bash`、ACP 的 `execute` 类）：命令按 `&&`、`||`、`;`、`|`、换行拆开，去掉 `sudo`、`env`（含 `-S`）、`time`、`nohup`、`xargs`、`wsl` 这些前缀；`sh -c`、`su -c`、`ssh`、`eval`、`cmd /c`、`powershell`（`-Command`、`-EncodedCommand`、直接跟命令）、`$(...)`、PowerShell 的 `(...)`、函数体、喂给 shell 的 heredoc 和 `echo '…' | sh` 里的也看。
  - 有反斜杠、反引号的命令再按 PowerShell、cmd 的规则读一遍（`C:\dir\"`、反引号续行）。
  - 输入是 `{"command": "rm", "args": [...]}` 的，命令和参数连起来看。
  - 改文件的工具：写 `/etc`、`~/.ssh`（也认 `C:\Users\me\.ssh`、`$env:USERPROFILE\.ssh`）、Windows 系统目录才算；删文件的工具（ACP 的 `delete` 类、补丁里删文件、Codex `fileChange` 里 `kind` 是 `delete` 的）算。
  - 超过 64 KB 的命令、套了 4 层以上的命令不看，直接算改不回来（原因写「命令太长」「套得太深」）。
- 算：`rm -r`、删整个目录、按通配符删（`rm *.ts`）、`rm -f` 删几个文件、`find -delete`、`xargs rm`、管道喂给删除（`gci | Remove-Item`）、`rd /s`、`del /s`（开关可以连写 `/s/q`）、`rimraf`、`python -c` 里的 `shutil.rmtree`、`node -e` 里的 `fs.rmSync` 和递归删；`git push --force`/删远端分支、`reset --hard`、`clean -f`、`checkout -- .`、`restore`、`branch -D`、`stash drop/clear`、`worktree remove --force`、`update-ref -d`；`dd of=/dev/…`、`mkfs`、`shred`、`truncate -s 0`；大范围的 `chmod -R`/`chown -R`；`kill -1`、`kill 0`、关机重启；SQL 客户端里的 `DROP`/`TRUNCATE`/不带条件的 `DELETE`；`docker system prune`、删卷、`kubectl delete`、`terraform destroy`；`curl … | sh`、`iex (irm …)`；写 `/etc`、`~/.ssh`、磁盘设备。
- 不算：`rm a.txt`、`rm -f a.txt`（一个普通文件）、`git push`、`git checkout main`、`git restore --staged`、`pkill`、`killall`、`kill <pid>`、`taskkill /PID`（进程能再起）、`dd` 写普通文件、引号里、注释里、heredoc 正文里的字（`git commit -m "rm -rf …"`）。重定向截断项目里的文件也不算。
- agent 自己把某个选项标成 `destructive`（ACP Agy 的安全警告）时，整张卡也是 `destructive`。
- 客户端按「`destructive` 或任一选项 `destructive`」判断：只给「允许这一次」，没有「这个会话里都允许」「以后都允许」；行上、首页卡上、通知上都不给一下就允许，会话页上允许前再确认一次（`ui-guidelines.md` 6.4）；卡上写「这一步改不回来：<destructive_reason>」。
- 只能允许一次：回答带 `session`/`always` 范围、或选了 `allow_session`/`allow_always` 选项的，hub 和 daemon 都回 `invalid`「这一步改不回来，只能允许这一次」。原因：Claude 的 hook 按会话允许时会退成整个工具都放行，之后同样的命令不再出卡片。
- 队伍里（第 11.12 节）：这种卡片不交给 Leader、Keeper，直接给用户；agent 用 `bonfire team answer` 允许它，hub 回 `forbidden`，卡片留给用户；拒绝可以。

### 7.2 回答

`ResolveInteraction{interaction_id, resolution, request_id}`。`resolution` 是下面的一种：

| 种类 | 内容 |
| --- | --- |
| `answers` | 每题一个 `Answer`，按 `question_id` 或 `question`（问题原文）对上：选中的 `value`/label（`selected`，多选可以选多个），和自己填的文字（`text`，可以和选项一起给） |
| `plan` | `approve` 与三态 `action`（`approve`/`revise`/`abandon`，空时退回读 `approve`）；批准且允许切换模式时带 `mode`；打回时带 `feedback` |
| `permission` | `option_id`（新客户端直接回传选中的 `PermissionOption.id`）；老客户端填 `allow` + `scope`（`once`/`session`/`always`）；允许附言时可带 `message`。<br>只有 `scope` 时，daemon 按这个范围找选项，没有就找更窄的（`always` → `session` → `once`），再没有就回 `invalid`，**不会换成更宽的**：只有「永久允许」的卡上点「允许这一次」不会变成永久规则。拒绝时依次找 `deny_once`、`cancel`，最后才是会留下规则的 `deny_always` |
| `dialog` | `option_key`、`text`、`rev`；扩展弹窗另支持 `confirmed`/`has_confirmed`（确认框）与 `cancelled`（显式取消） |
| `form` | `FormDecision{action, content_json}`：`action` 为 `accept`/`decline`/`cancel`，`accept` 时 `content_json` 为表单字段值的 JSON 对象 |
| `hand_back` | 交回电脑上的终端处理（`via == runtime` 的无界面交互不支持，回 `unsupported`） |

`resolution.cancel`（无界面运行时用，和上面几种并列，可以单独发）：用户关掉卡片、不回答。哪类卡片能关掉由适配器决定，daemon 按适配器的答复回：

- 提问、对话框：daemon 交给 agent 自己的取消。
- agent 没有取消：回 `unsupported`「这个 agent 不能直接关掉提问，请选一个回答」。
- 权限卡片：agent 有原生「取消」的（ACP）照常关掉；没有的回 `invalid`「这类卡片不能关掉，请允许或拒绝」。
- 表单、计划用自己的 `cancel`/`abandon`，带 `cancel` 回 `invalid`「这类卡片不能直接关掉，请用卡片上的按钮回复」。
- `cancel` 不能和回答一起发：回 `invalid`「关掉卡片时不能同时回答」，什么都不交给 agent。
- 空回答（`answers` 里没选也没填）不算关掉：Claude 照旧当成拒绝回答。两端 App 现在不会发空回答：提交要每题都选了或填了字，关掉卡片只收起界面，什么都不发。

Agy 的 ACP `ask_question` 表单按 `qN` 数字顺序转成提问卡。选项回传原始值，多选用数组。自定义文字写入 `qN_other`，多选可同时回传选项和文字。取消回 `action: "cancel"`。其它 schema 走表单卡。

Agy 的 `interaction_*` 单选在 ACP 权限请求里传送。所有选项都是 `allow_once` 且没有安全警告时，转成单选提问卡。回答回传原始 `optionId`，关闭卡片或打断回 `cancelled`。普通审批走权限卡。

结果：

- 成功：hub 把交互标为 `resolved`，通过 `fleet` 推给所有端。其它端收到以后立刻收起卡片，显示「已在 某设备 上回答：允许」。
- `already_resolved`：别的端先答了。`detail` 里带 `resolved_by` 和 `resolution`。
- `prompt_changed`：`dialog` 的 `rev` 和 daemon 按键前重读屏幕算出来的不一致，什么都没按。hub 按当前屏幕再建一张新卡。
- `expired` 表示交互已经结束。卡片可能已过期、已交回终端或已取消。hook 接管时也会让原来的读屏卡过期。
- `not_found`：没有这张卡片；`env_offline`：那台机器不在线。
- 已处理的回答用同一个 `request_id` 再发时，复用原结果。异步回答送达不明时，即使问题再次出现，用原 ID 也只会收到原来的错误。
- daemon 回 `prompt_changed`、`expired`、`not_found` 时，hub 把卡片标成 `expired`，新卡片由 daemon 再报。异步回答的送达结果为 `unknown` 时按第 7.3 节收起。其余拒绝或无效回答会让卡片回到 `pending`，清掉 `resolved_by`、`resolution`，可以再答。

**谁先答算谁的**：hub 按交互 id 做一次比较并交换（compare-and-swap），只有第一个回答生效，并转给 daemon。daemon 那边同一个交互也只执行一次。

### 7.3 Codex 的卡片

2026-11-03 起（Codex 0.166 实测）。Codex 不注入 hook（`architecture.md` 第 5.3 节），卡片从屏幕和对话记录来：

| 来源 | 怎么认 | 卡片 | 怎么答 |
| --- | --- | --- | --- |
| 审批（跑命令、改文件、联网、授权、MCP） | 读屏：底部带底色的面板，问题是 Codex 固定的几句，如「Would you like to run the following command?」 | `permission` | 按键 |
| Plan 模式的提问（`request_user_input`） | 读屏：「Question 1/2」开头的面板 | `question`，一题一张 | 按键 |
| 异步提问（`request_user_input_async`） | 对话记录 | `question`，一次问的几题一张 | 发一条消息，用 Codex 自己的回复格式 |
| 其它（「Implement this plan?」、选择器……） | 读屏 | `dialog`，选项带右边那列说明（`detail`） | 按键 |

**审批**：每个选项对上一种回答。

| Codex 的选项 | 卡片 |
| --- | --- |
| Yes, proceed；Yes, just this once；Yes, grant these permissions for this turn；Yes, provide the requested info | `once` |
| Yes, and don't ask again for this command in this session；…allow this host for this conversation；…don't ask again for these files；…these permissions for this session | `session`，`note` 写明范围，如「本会话里改这些文件不再问」 |
| Yes, and don't ask again for commands that start with `前缀`；Yes, and allow this host in the future | `always`，`note` 写明前缀或主机。Codex 记成规则，以后的会话也算 |
| No, continue without running it；No, continue without permissions；No, but continue without it | 拒绝，agent 接着干 |
| No, and tell Codex what to do differently | 拒绝，这一轮停下 |

- 拒绝不带理由：有「接着干」的拒绝就选它，没有就选「tell Codex」。
- 带理由：优先选「tell Codex」。对话框关掉、输入框回来以后，理由作为下一条消息发出；只有「接着干」的拒绝时，理由成了中途补充。理由发不出去（又弹了对话框）只记日志，拒绝照样生效。
- `summary` 是命令（`$ ` 那行）、改的文件（`Destination:`）或主机；`reason` 是 `Reason:` 那行。改文件的审批，面板上方那段改动（「• Added 路径 (+1 -0)」和红绿行）也放进 `input`。
- 永久拒绝某个主机、更严的自动审查这类选项不上卡片，留给电脑。

**Plan 模式的提问**：

- `header` 只取「Question 1/2」：后面的「(2 unanswered)」和倒计时会变。
- 选项右边那列是 `description`。「None of the above」不上卡片：自己写的答案填进它的备注。
- 按键：
  - 选一项：方向键移过去，回车；
  - 选一项再加几句：移过去，Tab 打开备注，粘贴，回车；
  - 只写自己的话：移到「None of the above」，Tab，粘贴，回车；
  - 只收文字的题（没有选项）：粘贴，回车。
- 备注栏开着、空着：先按 Tab 关掉。电脑上有人正在备注里打字：什么都不按，回 `refused`（`input_draft`）。
- 答完一题 Codex 换到下一题，屏幕变了，下一张卡跟着出来；最后一题答完一起提交。

**异步提问**：Codex 问了不停下，接着干。

- 认出来：对话记录里 `item_completed` 的 `AgentMessage` 带 `delivery: "async"` 和 `questions`（每题 `title`，可选的 `options`）。Codex 的界面在输入框上方显示「? 1 question」，herdr 把这个窗格当成 blocked。
- 问题 id：`["request_user_input_async","<消息 id>",<第几题>]` 这段 JSON 文本。
- 回答是一条用户消息。daemon 发的是一行：

  ```
  <send_user_message_question_reply>[{"answer":"blue","question":"Pick a color","questionItemId":"[\"request_user_input_async\",\"call_1\",0]"}]</send_user_message_question_reply>
  ```

  - `question` 截到 512 字节，换行换成空格，和 Codex 一样。
  - Codex 认得它：界面上显示「↪ Re: 问题」，收起那道题；模型读到的就是回答。
  - 答案里词首的 `@`、`$` 写成 `@`、`$`：直接打进 Codex 的输入框会弹出文件、技能的选择器，回车就选了它，消息发不出去。
- 发送：和发消息一样先看输入框，有对话框、有草稿就拒绝。herdr 不给 blocked 的 agent 发 prompt（`agent_blocked`），这时改成粘贴，再单独按回车。
- 按回车后按第 8.1 节核对送达，对话记录里按 Codex 显示的题目和答案核对。打字途中出错或送达不明（`unknown`、`in_flight`）时，hub 把错误回给答题的人并收起卡片。问题稍后又出现时，等人重新作答。
- 卡片什么时候收起：
  - 对话记录里出现回答它的消息，不管在哪答的；
  - 这一轮结束以后，用户又说了别的话（换话题了）。Codex 自己的界面在一轮结束时就收起提问，Bonfire 留着：模型什么时候收到这种回复都当回答。
- 一次问的几题一张卡。电脑上答了其中几题，剩下的换一张新卡。手机上答了以后、对话记录里还没出现之前不再显示，2 分钟还没出现就当没发成，卡片回来。交回电脑的不再显示。
- daemon 每秒读一次对话记录新写的部分；刚开始跟一个会话时只看最后 4 MB。

### 7.4 终端提问表单

#### Claude

Claude 在终端显示 `AskUserQuestion` 表单时，每题一个标签页，一次显示一题。表单布局取自 Claude Code 2.1.308 和 2.1.325 的实屏。

**卡片**：一次提问一张，几道题一起答。

- 会话有 hook 等待回答时，只显示 hook 卡。若已有读屏卡，daemon 先以 `expired` 收起旧卡，再发 hook 卡。
- 读屏卡从主对话记录里仍在等待的 `tool_use` 取全部题目、标签、选项说明、预览和多选标志。卡片 id 由会话和工具调用 id 算出，`via` 是 `screen`。在电脑上切题、勾选、进入确认页，都沿用同一张卡。
- 没有 hook 等待时，daemon 按调用检查屏幕，不依赖 herdr 的工作状态。认出这次调用的表单就立即显示整张卡。只读到调用时先等 3 秒。届时 hook 仍未接管，屏幕也没有回到普通输入框，才按调用出卡。普通输入框回来就收卡。
- hook 已回答、已交回电脑或已退出，同一个 `tool_use_id` 不再出卡，即使 `tool_result` 还没写入。hook 等满 30 分钟后，只有读到这次调用的表单才出卡。
- 匹配的 `tool_result`（包括拒绝）到达，调用就结束。主对话里随后出现另一个 `message.id` 的助手消息，或用户消息里有工具结果以外的内容，也表示已经翻篇。旁支记录和其他工具的结果不结束这次调用。
- 在电脑上结束调用时，以 `answered_locally` 收起读屏卡，即便上一帧仍是表单。比如在电脑上选 `Chat about this`，拒绝结果一写入就收卡，随后 Claude 回复的项目符号和编号列表照常显示为正文。
- 已知对话记录路径但暂时没有调用时，给记录 3 秒写入。仍然没有调用，或无法取得记录路径，就用屏幕上能读到的当前题出卡。确认页用通用对话框卡片。
- 多选题沿用选项说明、复选框和自由文字。Claude 的多选布局忽略 `preview`，两种来源的卡片也忽略它。

**读屏**。先按终端显示列找右侧面板。大多数行的 `│` 对齐时，裁去这些行的右侧文字和样式，保留下面全宽的输入框。中文宽字符占两列。普通选择器须有光标和紧邻选项的操作页脚。无编号选项每项占一行，最多十项。

| 屏幕上 | 意思 |
| --- | --- |
| 实线下面一行 `←  ☒ 骨架  ☐ 项目  ✔ Submit  →` | 标签栏：每题一个，有底色的是正显示的，☒ 是答过的 |
| 实线下面一行 ` ☐ 入口` | 只有一道单选题：没有确认页，回车就交了 |
| `❯ 1. 按 git 仓库`，下面缩进的行 | 首行是标签，下面的折行合并为同一条说明。中文连续处不加空格。`❯` 是光标，选项后的 `✔` 是之前选的 |
| 最后一个编号选项 `Type something.` | 打字的答案。多选题里没有句号 |
| 选项行右边的框 | 光标所在选项的预览（单选题才画）。左列的缩进折行接回选项标签，中文连续处不加空格。这时没有说明，也没有 `Type something.` |
| `Notes: press n to add notes` | 带预览的题：按 n 给选的选项写备注 |
| `[ ]`、`[✔]`，选项下面不编号的 `Submit` | 多选题：回车勾上或取消，`Submit` 交这一题 |
| 实线下面的 `Chat about this` | 不答了，改成聊天：整个提问作废。不上卡片 |
| `Review your answers`，每题 `●` 问题、`→` 答案，`❯ 1. Submit answers  2. Cancel` | 确认页。没答完的会多一行 `⚠ You have not answered all questions` |

**回答**：`answers` 每题一个，像真人在键盘上答一样一步步按。

1. 先核对：每题都要有回答；选的要是这题的选项；单选只能选一个；带预览的单选题不收只有文字的回答（它没有 `Type something.`）。不对回 `invalid`，什么都不按。
2. 一题一题来：左右方向键到这题的标签页，核对问题和选项。上下键移到选项，再核对题目、选项和光标，确认后回车。末尾带 `…` 的标签须能从前缀认出唯一对应的选项。
3. 多选题：和回答不一样的选项各回车一次，再移到 `Submit` 回车。
4. 文字：
   - 有 `Type something.` 的题：移过去，粘贴，回车。同时选了选项的，打成「选项, 文字」，和 hook 交回去的一样；
   - 带预览的题：文字是选的那个选项的备注。先从相邻的选项移过来（光标没动过就按 n 写备注，Claude 记成「没选选项」），按 n，粘贴，回车。
5. 最后到确认页，核对列出的每题答案和手机上的一样，再选 `Submit answers`。
6. 每按一个键都重读屏幕，等它变成该有的样子（最多 3 秒）。对不上就停止提交，回 `refused`（`not_confirmed`）和原因。卡片留着，等用户重新作答。
7. 电脑上有人正在表单里打字（备注栏开着；光标在 `Type something.` 那行，里面有字）：什么都不按，回 `refused`（`input_draft`）。
8. 备注写入失败时，只清理本次打开、仍能核对题目、选项和已粘贴文字的备注栏。确认这个备注栏仍开着且为空后，用 Esc 关掉备注栏。其余情况不按 Esc，也不选 `Cancel` 或 `Chat about this`。

- 电脑上已经答了几题：以手机上的回答为准，每题重新选一遍；确认页核对的也是手机上的回答。电脑上已经在 `Type something.` 里写了别的字的题，回 `not_confirmed`：清掉别人写的字不安全。
- 交回电脑：卡片收起，表单留在终端里，不再出卡片。
- 读屏得来的单题卡片答的是那一题，不碰别的题，也不交表单。

**Hook 回答**。等待中的 hook 优先处理，通过 `PreToolUse` 的 `updatedInput` 交回答案。带预览的单选题在 `answers` 里写选项标签，按题目在 `annotations` 里写所选项的 `preview` 和用户的 `notes`。Claude 用它们生成工具结果里的 `selected preview:` 和 `notes:`。多选题继续用普通 `answers`。

#### Agy

- 从屏幕底部查找输入框边框和光标，或提问、审批、目录信任的按键提示。下边框或按键提示之后最多三行可作为状态栏，文字和颜色由用户自定。输入框有折行草稿、下方出现选择器或帮助菜单、状态栏任一行显示 `initializing` 时，输入框不可用。
- Agy 1.5.26 的 `ask_question` 写在 `transcript_full.jsonl` 的 `PLANNER_RESPONSE` 里。整份表单一张卡，调用 id 和时间线相同。`GENERIC` 按工具调用顺序配对。对应结果、下一条用户输入或下一条 `PLANNER_RESPONSE` 到达后收卡。
- 屏幕上用 `Question i/N` 对应当前题。没有调用记录时只显示当前题。多题表单的末题会提交整份表单，只有单题读屏卡时留给终端处理。
- 先核对每题的题目和全部选项。左右键切题，上下键移到选项，单选按回车。多选按空格调整勾选，逐项核对，再按回车。`Write-in...` 用回车打开，填入一行文字，确认屏幕上显示了原文才按回车。单选同时选项和写字时，写成「选项, 文字」。
- 已答的选项带 `✓`。和手机答案不同就停下。终端里已有文字时回 `input_draft`。每按一键都核对屏幕，末题后连续两次看到输入框回来才确认。答题期间禁止按 Esc，Agy 会跳题，末题还会提交。

#### Agy 终端审批

- 跑命令、创建文件、编辑文件各有权限卡。卡片显示真实命令或文件路径和差异。主体看不全或光标不明时留给终端处理。
- 方向键选择，回车确认。允许本次对应 `once`。命令也可能提供本会话前缀规则，以及写入 `settings.json` 的永久前缀规则。两个范围在卡上分别显示。
- 命令卡支持附理由拒绝。核对命令，逐键移到拒绝选项并确认光标，再按 Tab。确认附言输入框为空才填理由，核对文字后回车，并确认审批已关闭。Agy 把理由写成拒绝结果后的下一条用户消息。
- Tab 等待超时且始终显示原命令的拒绝选项时，重新核对后按回车拒绝，等普通输入框回来再发理由。遇到不同的审批、无法确认的画面或已有草稿时停下。整个过程不按 Esc。终端已经打开附言输入框时，卡片让出键盘。

## 8. 发消息和按键

### 8.1 发消息

请求：`SendMessage{session, text, attachments[], client_msg_id, clear_draft, delivery, retry_of, send_anyway}`。

- `delivery`（无界面运行时用）：指定干活时的投递方式——`now_if_idle`（仅空闲开新轮，忙时拒）、`steer`（中途插话，需 `AgentCaps.steer`）、`after_turn`（进 daemon 本地队列，等本轮结束后开新轮）。忙时留空（含老客户端）对所有 agent 统一默认按 `after_turn` 处理；空闲时留空或 `now_if_idle` 立即开新轮。

- `attachments`：先用 `POST /v1/uploads` 传上去的文件（第 3.4 节），传完它们就已经在那台机器上了。有附件时 `text` 可以为空。daemon 怎么交给 agent 见 `features.md` 第 4.2 节。文件不在机器上（比如过了 7 天被清掉）回 `not_found`，什么都不打。
- `images[]`（字节直接放在消息里）不再用，daemon 回 `unsupported`。

- `client_msg_id`：客户端给每条待发消息生成一个 UUID。重试同一请求时沿用。用户点「重发」时生成新 ID，并用 `retry_of` 指向原消息。
  - hub 和支持 `effect_ids` 的 daemon 都持久保存回执，见第 2.5 节。
  - 已经送达的重发，直接回成功。
  - 明确什么都没打的拒绝允许再发。
  - `unknown`（打字途中出错，或按回车后没有确认送达）会随回执保存。回执保留期内，hub 重启后用同一个 `client_msg_id` 仍回原来的错。
- 同一个会话的消息，hub 按到达顺序原样交给 daemon。
- 客户端先把消息显示出来，标成「发送中」，等应答。

应答：成功是 `SendResult{delivery: yes}`；没成功回错误 `refused`，`detail` 里的 `SendRefusal` 带 `delivery`、`refusal`。`delivery` 的值：

| 值 | 含义 |
| --- | --- |
| `yes` | 已经打进去并按了回车；终端里的 agent 还核对过它收下了（下面「送达核对」） |
| `none` | 什么都没打，原因见 `refusal` |
| `unknown` | 可能已经到了，错误带 `in_flight`。同一个 `client_msg_id` 再发也只回同样的错误，不会打第二遍 |

电脑上的本机配置关掉了发消息（`[policy] disable_send`，`deploy.md` 第 2.4 节）时回 `forbidden`；会话不存在回 `not_found`；没有字也没有附件回 `invalid`。

`disable_send` 管的是所有往终端里打字的请求，都回 `forbidden`：发消息、`SendKeys`、排队操作（第 6.5 节）、从这里重来（第 6.6 节）、停后台任务（第 6.7 节）、回答异步提问（第 7.3 节）、改设置、读会话的模型列表、压缩、结束会话（第 8.3 节）；插件的环境还有 `MoveCard`（第 11.11 节）。`Interrupt` 不管。

`refusal`（拒绝原因）：

| 值 | 什么时候 | 附带 |
| --- | --- | --- |
| `dialog_open` | 有对话框或待回答的卡片，或终端画面里既没识别到对话框，也没识别到输入框 | 只有无法识别画面且没有已知交互挡住时，带 `screen_unrecognized: true`，`delivery` 为 `none` |
| `input_draft` | 输入框里有电脑上没发出去的字 | `draft`（草稿内容）；`clearable`：草稿只有一行、可以安全清掉时才有 |
| `pane_changed` | 窗格里换了程序，或者换了会话 | |
| `session_offline` | agent 不在运行 | 客户端可以提示「恢复会话再发」 |
| `env_offline` | 那台机器的环境不在线 | |
| `busy` | agent 正在工作（只有第 8.3 节的请求会回） | |
| `not_confirmed` | 按了键，屏上没看到该有的变化（第 8.3 节）；发消息时看不出有没有送达（下面「送达核对」） | |
| `pinned` | 这个设置被电脑上定死了，改了也不生效：Claude 的强度被环境变量 `CLAUDE_CODE_EFFORT_LEVEL` 定住（第 8.3 节） | `Error.message` 里写是哪个变量、什么值 |
| `open_elsewhere` | 要恢复的会话已经在好几个窗格里开着，或者开着却要换启动参数恢复（第 8.3 节） | |
| `not_submitted` | 送达核对结束时，发出的消息或异步回答仍在输入框里。错误带 `delivery: unknown` 和 `in_flight` | `draft`（输入框里的字） |

#### 送达核对

终端里的 agent 有时没收下：回车被吃掉（带图的消息，agent 还在收图），第一个字打开了面板，agent 太慢。daemon 打完字不马上回 `yes`，先核对，最多约 5 秒：

1. 每 200 毫秒看一次，下面任一条成立就算送达，回 `yes`：
   - 对话记录里出现了这条用户消息（打字之后出现的，按文字比，不管折行和图片标记）；
   - agent 从空闲变成了工作中（发之前就在工作的不算）；
   - 输入框还在、没有对话框，框里已经不是这段字（空了，或者是别的字：电脑上有人在打）。忙时 agent 把消息收进自己的队列，输入框也会空。
2. 输入框里还是这段字（去掉「[Image #1]」这样的标记，长文本显示成「[Pasted text #N +K lines]」也认，不管怎么折行）：等 1.5 秒（带图的 2 秒）再按一次回车。只补一次。补之前再看一遍对话记录；这期间被中断过（`Interrupt`）就不补。
3. 到时间还没送达：
   - 还在输入框里：回 `refused`、`in_flight`、`delivery: unknown`、`not_submitted`，`draft` 是框里的字。
   - 看不出来（出了对话框或面板、输入框不见了、读不了屏）：回 `refused`、`in_flight`、`delivery: unknown`、`not_confirmed`。
   - 都不清掉框里的字，不再按别的键。
4. 结果照第 2.5 节按 `client_msg_id` 保存。
5. 对话记录里出现这条用户消息时，daemon 给那个条目填上 `Item.client_msg_id`（原来那条的；重发成功的也填原来那条），App 用它把自己先画的气泡换成对话记录里的，不重复显示。认不出的（电脑上打的、过了 10 分钟）不填，App 按文字对。

在无法识别的画面上「仍然发送」时，只用对话记录或 agent 从空闲转为工作中确认送达。超时回 `not_confirmed`、`delivery: unknown` 和 `in_flight`。核对期间不补回车。

App 收到 `not_submitted`、`not_confirmed` 时，在气泡下写「可能没发出去」，给「重发」和「看终端」。只有 `unknown` 没有原因的（老 daemon、打到一半出错）只给「看终端」。

重发：新的 `client_msg_id`，`retry_of` 填原来那条的。daemon 先看，不会打第二遍已经到了的消息：

| 现在的样子 | daemon 做什么 |
| --- | --- |
| 对话记录里已经有（原来那条打字之后），或者 agent 已经在工作、输入框空 | 什么都不按，回 `yes` |
| 输入框里还是这段字 | 只按回车，再照上面核对 |
| 输入框空、agent 空闲、对话记录里没有 | 重新打一遍，再核对 |
| 识别到对话框 | 什么都不按，回 `dialog_open` |
| 画面无法识别 | 回 `dialog_open`，符合条件时带 `screen_unrecognized`。用户确认仍然发送后，对话记录能查全、agent 空闲且没有送达证据才重打 |
| 输入框里是别的字 | 照常回 `input_draft` |

- daemon 没有 `retry_of` 的终端输入位置时，核对最近 10 分钟的用户消息。这个窗口只管对话记录匹配，回执另存。
- 对话记录读不全、又没有其他送达证据时，回 `not_confirmed`。只剩折叠粘贴或图片编号时，必须能和原请求留下的草稿对上才按回车。
- 老 daemon 不认 `retry_of`，但老 daemon 也不回 `not_submitted`、`not_confirmed`，App 不会给它「重发」。
- 无界面运行时（第 6 节）忽略 `send_anyway`，在运行时接管请求后回 `yes`。立即发送按适配器的应答或 holder 接管输入确认，`after_turn` 在本地队列落盘后确认。依赖 holder 接管输入的适配器遇到不支持 `input_result` 的旧 holder 时，只能确认写入了连接。
- 队伍里的转达（`bonfire team send`、求助的回答、Keeper 的第一条消息、转交卡）走同一条发送，同样核对。Keeper 的第一条消息没送达只记日志。

`clear_draft`：用户在 App 里看到草稿以后选「清空并发送」，就带上刚才收到的 `clearable` 重发同一条。daemon 只在输入框里**还是这段字**时才清掉，清完再读一次屏幕，确认空了才发。

`send_anyway` 用于终端会话的 `SendMessage`。收到 `screen_unrecognized: true` 后，App 提供「仍然发送」和「看终端」。用户选「仍然发送」时，App 把同一段话加上 `send_anyway: true` 再发：用新的 `client_msg_id`（被拒的那条什么都没打，沿用也可以）；从气泡上重发的照常带原来的 `retry_of`。这次又被拒时只显示原因，不再给「仍然发送」，要再试由用户重新点发送。

- daemon 重读屏幕。若已识别到输入框，按普通发送流程处理草稿。若画面仍无法识别，且没有已知交互挡住，就按空输入框发送，不清草稿。
- 识别到对话框、herdr 报 `agent_blocked` 或 daemon 已知该会话有待回答的卡片时，仍回普通 `dialog_open`。
- daemon 在本机日志里记 agent、窗格和画面末尾最多 8 个非空行，每行最多 160 个字符。同一窗格的相同拒绝画面一分钟内只记一次。实际按未知画面发送时另记一条 `sending anyway`。
- 老 daemon 忽略 `send_anyway`。画面仍无法识别时，它再次拒绝且不带 `screen_unrecognized`。App 只显示普通拒绝信息，不再提供「仍然发送」，也不自动重试。

Claude 把 Bonfire 刚发的消息退回终端输入框时，daemon 能识别它。下次发送前，daemon 逐步清掉这段草稿，确认输入框已空才发。原消息仍在 Claude 的对话记录里。电脑上输入或改过、匹配不上的草稿仍按 `input_draft` 和 `clear_draft` 处理。无界面运行时没有终端输入框，也没有 `input_draft` 拒绝。

### 8.1.1 看电脑上的文件

`FetchFile{session, path}`：回答里提到的图片、视频、PDF（`features.md` 第 4.4 节）。图片在回答出现在屏幕上时取，视频和 PDF 在用户点了「查看」时取；App 记住取到的结果，同一个路径不重复问。hub 转给 daemon；应答是 `Attachment`，再用 `GET /v1/blobs/{id}` 取。owner、limited 设备能用。

- `path` 照回答里写的给：绝对路径，`~/` 开头，或者相对会话目录。
- daemon 只认对话记录里原样出现过的路径（Windows 路径按 JSON 里转义过的样子也找一遍），只认图片、视频、PDF。路径没出现过、不是这几种回 `forbidden`；超过 500 MB、不是普通文件、`path` 是空的回 `invalid`；文件不在了回 `not_found`。

### 8.2 按键和中断

- `SendKeys{session, keys[], text}`：键名用统一的写法，比如 `esc`、`enter`、`up`、`ctrl+c`。
- `Interrupt{session}`：Claude、Codex、Pi 和 Agy 都发 Esc。有的对话框和提问也会被 Esc 取消。有提问卡片时，App 先让用户确认（`ui-polish.md` F17）。

这两种都不检查草稿，只做窗格身份校验（`architecture.md` 第 8.5 节的第 1 项），发出按键就回 `Ok`。`[policy] disable_send` 时 `SendKeys` 回 `forbidden`，`Interrupt` 照常。

Claude 在还没输出时被中断，会把刚收到的消息退回终端输入框（Codex、Pi、Agy 不会，2026-12-02 实测）。对 Claude，daemon 按 Esc 前先读一次屏：输入框可见、没有对话框、没有草稿时，回 `Ok` 的同时开始后台读屏，最长约 2 秒；读屏失败或有对话框时照样按 Esc，只是不看。只有输入框可见、没有对话框、草稿匹配 Bonfire 最近发过的消息时，才请 hub 存到会话草稿里（第 8.4 节）。屏幕折行不影响匹配，长文本显示成一个 `[Pasted text #N +K lines]` 时用行数找回原文。hub 确认接收后，daemon 逐步按 Ctrl+E、Ctrl+U，每步读屏核对。hub 拒绝、不支持恢复、离线或出错时，终端草稿保留。禁用发送时也保留。

读屏：`ReadScreen{session, lines, recent, ansi}`，应答 `Screen{text, host_status}`。读一次窗格的屏幕：`recent` 连回滚区一起，`ansi` 带颜色。命令行 `bonfire screen` 用；App 看终端走第 9 节的终端流。agent 不在运行回 `refused`（`session_offline`）。

### 8.3 会话设置和压缩

| 请求 | 应答 | 说明 |
| --- | --- | --- |
| `SetSessionOptions{session, effort, model, permission_mode, sandbox_mode}` | `Ok` | 只改这个会话，填了哪个改哪个。`model` 是 `ListModels` 给的名字；`permission_mode`、`sandbox_mode` 用 agent 自己的叫法（和会话摘要里的一样；`sandbox_mode` 给区分审批与沙箱双轴的 agent，如 Codex） |
| `ListFiles{session, query}` | `FileList{paths[]}` | 输入框里「@」的文件补全（`ui-polish.md` U7）：会话目录里路径含有 `query` 的文件，相对会话目录，最匹配的在前，最多 30 个 |
| `ListChanges{session}` | `ChangeList{note, files[], more}` | 「改动」页（`features.md` 第 3.6 节）：会话目录和上次提交比改了什么，加上 git 还没跟踪的新文件。每个文件：路径（相对仓库根）、状态（`modified`、`added`、`deleted`、`renamed`、`untracked`）、增删行数、`diff`（格式同 `Item.diff`）、是不是二进制。最多 100 个文件，diff 合计 1 MB，新文件 64 KB 以内才整个显示。不是 git 仓库、没装 git 时只有 `note` |
| `ListCommands{session}` | `CommandList{commands[]}` | 命令面板要列的斜杠命令（`features.md` 第 3.7 节）：名字（不带斜杠）、一句说明、种类（`builtin`、`custom`、`skill`）。daemon 每次现读文件，最多 200 个 |
| `ListModels{session}` | `ModelList{models[]}` | agent 自己列出的模型：名字、说明、是不是当前的。Claude 的选择器会翻到底读全。Claude 启动时没开网关发现的，后面再列网关上它看不到的模型，带 `relaunch`：要结束会话、带 `--model` 恢复才能换（App 用 `EndSession{close_pane}` 加 `StartSession{resume_agent_session_id, model, permission_mode}`） |
| `ListLaunchers{machine_id, env_id}` | `LauncherList{launchers[], takes_files}` | 那台电脑配好的启动配置（名字、agent、说明），新建会话时选（`deploy.md` 第 2.4 节）。只列这台 daemon 认得那种 agent 的。`takes_files`：首条消息能带文件（`StartSession{attachments}`，2026-11-04 起的 daemon）；旧 daemon 不认这个字段、会把文件丢掉，App 看到 false 就不显示欢迎页的「+」 |
| `ListModels{machine_id, env_id, launcher}` | `ModelList{models[]}` | 不带 `session`：新会话能用的模型（欢迎页），每个 `ModelOption` 带它支持的强度 `efforts`、是否支持图片 `supports_image` 与上下文窗口 `context_window`（agent 说得出时）。Claude 有网关时问网关的 `GET /v1/models`（按系列排，新版本在前，说明是上下文大小），没有就给 `opus`、`sonnet`、`haiku` 三个别名；Codex 读模型缓存；Pi 读模型库；Agy 用 `agy models` |
| `Compact{session, instructions}` | `Ok` | 请求压缩上下文，可以附一句要保留什么。herdr、Claude 和 ACP 在投递后应答。Codex 等 `thread/compact/start` 确认接收。Pi 的原生应答同时返回压缩结果或错误 |
| `NewConversation{session}` | — | 不用了（2026-11-01）：新对话从欢迎页开，新开标签页（`StartSession`）。字段号保留不复用 |
| `Finish{session, task_id, confirm, request_id}` | `FinishResult{running}` | 完成会话或任务，权限和确认流程见第 5.12 节 |
| `EndSession{session, close_pane, force, only_if_idle}` | `Ok` | 让 agent 自己退出（Claude、Agy `/exit`，Codex、Pi `/quit`），先把对话记录写完；`close_pane` 为真时等 agent 走了再关掉它的窗格（herdr `pane.close`）。之后会话报 `not_running`，可以恢复。agent 在干活、有对话框或草稿时回 `refused`；带 `force` 时改成直接关窗格（hub 结束队伍成员时用，第 11.12 节）。只有 owner 能发 |

- 新建会话：`StartSession{machine_id, env_id, cwd, launcher, prompt, workspace, resume_agent_session_id, model, effort, permission_mode, sandbox_mode, attachments, role, parent_pane_id, task_title, worktree, request_id, parent_session_id, task_id}`，应答是会话摘要。只有 owner 能发；电脑上的本机配置 `[policy] disable_start_session` 打开时回 `forbidden`；`cwd` 要是绝对路径、本机配置允许的目录，否则回 `forbidden`。客户端可按第 5.12 节协商 `user_leaders` 或 `user_workers` 来指定角色、短名和上级。hub 决定发给 daemon 的启动参数。恢复按已有关系启动（第 11.12 节）。`worktree` 见第 5.12 节。`model`、`effort`、`permission_mode`、`sandbox_mode` 是可选的启动参数，只作用于这个进程，不改用户的默认设置（`features.md` 第 3.9、3.11 节）：
  - Claude：`--model`、`--effort`、`--permission-mode`（`default` 换成 `manual`）。有网关时，Bonfire 启动的 Claude 环境里加 `CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1`，它的 `/model` 选择器里就有网关上的模型。
  - Codex：`-m`；权限写成 `<approval>:<sandbox>`，拆成 `-a`、`-s`；强度没有启动参数，起来后 daemon 先打 `/model --reasoning=<强度>`，再发首条消息。
  - Pi：`--model <provider>/<模型>`、`--thinking`。
  - Agy：`--model`、`--effort`、`--mode`。会话内切换返回 `unsupported`。
  - 三个值都只能是 120 字节以内、不带空格和 ASCII 控制字符的词，否则回 `invalid`。
- 首条消息带文件（2026-11-04）：`StartSession{attachments}`，文件先用 `POST /v1/uploads?env=…` 传上去（第 3.4 节）。daemon 把它们放在收件箱的暂存目录 `inbox/new/<blob id>/`；agent 就绪、要发首条消息时挪进这个会话的收件箱，再和 `prompt` 一起照 `SendMessage{attachments}` 发（`features.md` 第 4.2 节）。`blob_id` 不对回 `invalid`。暂存目录里没用上的文件和收件箱一样 7 天后删。
- 恢复已结束的会话：也用 `StartSession`。用户在电脑上自己开的会话没有启动配置，`launcher` 留空时 daemon 按会话 id 前面的 agent 用它的第一个启动配置；带上 `resume_agent_session_id`（给会话 ref 即可，daemon 去掉 `<agent>:` 前缀）、原来的 `cwd`、`launcher`、`workspace`。daemon 用 `claude --resume`、`codex resume`、`pi --session-id` 或 `agy --conversation` 在新窗格恢复原来的会话 id。
  - 恢复之前 daemon 先现看一遍 herdr（`ui-research.md` R18）：这个会话已经在一个窗格里开着（比如刚在电脑上开的），就不再开第二份，直接回那个会话的摘要，App 接着往那里发；开在好几个窗格里、或者要带别的模型、强度、权限恢复，回 `refused`、`open_elsewhere`。两份 agent 写同一个对话记录会互相盖掉。
- hub 把客户端的 `StartSession` 转到与所点名环境共用文件系统的运行时环境（第 11.1 节的 `files_env_id`，`ledger.md` 第 2.9 节）；那台电脑没有运行时环境时回 `unsupported` 和一句中文说明，不转到 herdr。`ListLaunchers` 和不带 `session` 的 `ListModels` 同样按运行时环境回答。要恢复的会话在另一个共用文件系统的环境里还开着时，hub 直接回那个会话的摘要。
- hub 会把 `StartSession` 转给处于 `HOST_DOWN` 或 `HOST_STARTING` 的环境。daemon 最多等约 15 秒让 herdr 就绪，然后开窗格。等不到就回 `host_unavailable`，hub 原样转发。
- 这两个状态仍可查启动配置、新会话模型、已知会话的文件和历史，也可上传附件和转发端口。需要活动窗格的请求回 `env_offline`。
- 都像发消息一样往输入框里打字，所以先过第 8.1 节的检查（对话框、草稿），另外 agent 正在工作时拒绝：`busy`。
- 同一个会话的这些请求和发消息一个接一个做，不会往打开着的选择器里打字。
- 客户端可以在 `Compact` 应答前显示进度。压缩结果由 `compacted` 条目或步骤报告（第 5.1 节）；旧记录也可用上下文用量或压缩轮次的结束判断。Firelink 等 daemon 应答超时时，压缩仍可能在执行。
- Claude 的做法：打开 `/effort`（滑杆）或 `/model`（列表），每按一次方向键读一次屏，确认到了目标再按 `s`，只用于这个会话（回车会存成用户的默认，不用）。选择器关掉、屏上出现「Set … (this session only)」才算成功，否则按 Esc 退出，回 `not_confirmed`。`ListModels` 读完列表就按 Esc。
- Claude 的强度被环境变量 `CLAUDE_CODE_EFFORT_LEVEL` 定住时，`/effort` 照样说改好了，其实不生效。daemon 先看这个变量：进程的环境（macOS、Linux 能读到时），再看设置文件的 `env`（项目的 `.claude/settings.local.json`、`.claude/settings.json`，用户的 `settings.json`）。设了就不打 `/effort`，回 `refused`、`pinned`，App 如实告诉用户（`ui-research.md` R18）。
- Claude 的权限模式：按一次 Shift+Tab 读一次底栏（「⏵⏵ accept edits on」「⏸ manual mode on」），到目标为止。这个会话能用的模式才在循环里，转一圈没有就回 `invalid`，这时正好回到原来的模式。Claude 要到下一条消息才把新模式写进对话记录，所以切成功后 daemon 在下一次 `ItemsReport` 的 `meta` 里直接报新模式。
- Codex：带参数的 `/model <模型 id>`、`/model --reasoning=<强度>`，只改这个会话（不带参数打开的选择器会存成默认，不用）。Codex 回一行「• Model changed to gpt-6-luna medium for this session only」或「■ Reasoning level … is unavailable … Available: …」。换模型时 Codex 会把强度换成那个模型的默认值。模型列表读它的模型缓存（`models_cache.json`）。
- Pi：`/model <provider>/<模型>`、`/thinking <级别>`，只改这个会话（选择器里按 Ctrl+S 才存成默认）。看底栏「deepseek-flash • high」确认；级别不支持时 Pi 报出能用的级别；模型名不对时 Pi 停在搜索框里，daemon 按 Esc 退出。模型列表读它的模型库（`models-store.json`），只有自己配过的服务商。
- Codex、Pi 的对话记录要到下一条消息才写新设置，所以 daemon 把屏幕上看到的结果（模型、强度、能选的强度）放进下一次 `ItemsReport` 的 `meta`。
- Codex 的权限：打开 `/permissions`（四个预设，方向键会绕回），移到目标上按回车，屏幕上出现「• Permission selection requested: <预设>」才算成功；Codex 的配置文件不变（2026-11-01 实测）。模式写成 `<approval>:<sandbox>`，Codex 自己审批时（Approve for me，对话记录里 `approvals_reviewer: auto_review`）后面加 `:auto_review`。能切的是 Ask for approval（`on-request:workspace-write`）、Approve for me（`on-request:workspace-write:auto_review`）、Read Only（`on-request:read-only`）；Full Access 会再弹一次确认，和 Claude 的 bypass 一样只在启动时选（`--approve-for-me`、`-a never -s danger-full-access`）。
- Pi 没有权限模式，回 `unsupported`；压缩、结束会话三家都能用。
- 读模型列表、没选成就退出，Claude 都会在对话记录里留一条命令和一句「Kept model as …」「Cancelled」。daemon 把这句读成通知 `unchanged`，hub 照样用它结束这一轮，App 不显示这种什么都没改的轮次。

### 8.4 草稿

换一台设备接着写（`architecture.md` 第 8.6 节）。

- 请求 `SaveDraft{session, text, edited_at_ms}`，应答 `Ok`。owner、limited 能发。
  - `edited_at_ms`：这台设备上最后一次改的时间，用它自己的钟。
  - `text` 为空：发出去了，或者删光了。最长 64 KB，超了回 `invalid`。
- hub 把它放进会话摘要的 `draft`（`text`、`edited_at_ms`、`device_id`、`device_name`），随 `fleet` 推给所有端，写进库里，重启不丢。daemon 报的会话列表不动它。
- **最后改的算数**：`SaveDraft.edited_at_ms` 不比 hub 上的新，hub 不理。所以清空以后，空草稿连同时间留着，别的设备上更早的旧字不会再冒出来。hub 上还没有草稿时，空的直接不理。
- App 的做法：
  - 打字停 1 秒再发，发出去或删光时马上发。
  - 收到会话摘要时比时间。hub 上的新就换成它，会话页正开着也换。自己的新（断线时改的）就再发一次。
  - 连上 hub 后，把断线时改的补发。
  - 首页会话行上标「草稿」。
- 只有文字，附件不跟着走。

机器也可以还回 Claude 中断后退回的草稿（第 8.2 节）。

| 信封号 | daemon 发给 hub | 应答 |
| --- | --- | --- |
| 432 / 433 | `RestoreDraft{env_id, session_id, text}` | `RestoreDraftResult{taken}` |

- daemon 只在 `DaemonWelcome` 声明 `restore_draft` 后发送。hub 按已登录的机器查会话。查不到回 `not_found`，串联的机器连接回 `unsupported`。
- hub 原草稿为空、没有草稿或文字相同时才接收。当前有其他字，或还回的文字超过 64 KB，就回 `taken: false`。
- 收到时用较大的时间，取 hub 当前时间和上一版 `edited_at_ms + 1`。`device_id`、`device_name` 用机器的 id 和名字。写入并随 `fleet` 推送后回 `taken: true`。

### 8.5 无界面运行时操作（能力 `runtime`，800–849 号段）

仅在对方声明 `runtime` 能力后发送；不支持某项能力的适配器由 daemon 直接回 `unsupported`。

| 信封号 | 请求 | 应答 | 说明 |
| --- | --- | --- | --- |
| 800 | `ForkSession{session, turn_id, anchor}` | `SessionSummary`（241） | 从当前位置或指定轮（只认原生锚点 `anchor` 或作为锚点的 `turn_id`，查不到回 `not_found`）分叉出新会话 |
| 802 / 803 | `ListImportableSessions{machine_id, env_id, agent, cwd, limit}` | `ImportableSessionList{sessions[]}` | 列出电脑上 agent 原生存储里已有会话供导入（每项 `ImportableSession{agent, native_id, title, cwd, updated_at_ms, model}`） |
| 804 / 805 | `SideQuestion{session, question, history[]}` | `SideQuestionReply{answer, synthetic}` | 旁路提问（如 `/btw`，仅 `AgentCaps.side_question` 为真时开放），不污染主对话 |
| 806 | `ReleaseSession{session}` | `Ok`（110） | 显式释放空闲会话的底层进程（保持 `IDLE` 且 `sleeping: true`，需 `AgentCaps.idle_release` 为真），方便在终端接手不撞锁 |
| 807 | `MoveToHeadless{session, interrupt, cancel}` | `Ok`（110） | 客户端到 hub，把终端会话切到无头运行时（能力 `headless_move`，第 5.11 节） |

## 9. 终端

只在双方都声明了 `terminal` 能力时才用（第 2.4 节）。daemon 没声明时，hub 回 `unsupported`。

### 9.1 帧

daemon 转发 herdr 的终端流（`herdr terminal session observe` 或 `control`）。每帧是一段 VT 字节，是 herdr 把窗格的格子重新画出来的结果，不是程序的原始输出：

| 字段 | 说明 |
| --- | --- |
| `epoch` | 一条流的编号。daemon 每次（重新）开流都换一个，第一帧一定是整帧 |
| `seq` | 同一个 `epoch` 里从 1 连续递增 |
| `full` | 整帧（清屏加整屏内容），或者只重画变了的格子 |
| `cols`、`rows` | 网格尺寸 |
| `data` | VT 字节 |

- daemon 把相隔不到 30 毫秒的帧合成一帧。整帧后面接着的增量合进去，仍然是整帧。
- 整帧之后的增量累计超过 256 KB 时，daemon 要一个新的整帧：观察流就重开一条（换 `epoch`），接管流就按原尺寸再设一次尺寸。
- 镜像时，观察流按窗格在电脑上的尺寸开（herdr 的 `pane.layout`）。daemon 每 2 秒看一次，尺寸变了就重开。
- hub 给每条被看着的流留「最近一个整帧，加上之后的增量」，最多 4 MB，超过就清空，等下一个整帧。
- 订阅：`Subscribe{topic: "terminal/<机器>/<环境>/<会话>", since: 最后一个 seq, terminal: {epoch, control, force}}`。
  - `epoch` 和 hub 手里的一样、`since` 还在缓冲里：hub 只补后面的帧；
  - 否则从整帧开始重放。
  - hub 先推一个 `TerminalState`，再推重放的帧，之后实时推。
- 客户端收到的 `seq` 不连续，或者 `epoch` 变了但这一帧不是整帧：丢掉本地网格，不带 `epoch` 重新订阅。
- Web 断线后用最后的 `epoch` 和 `seq` 续读，重新连接时先镜像。接管要再点一次，免得抢走断线期间在别处取得的接管。

### 9.2 镜像和接管

- **镜像**是默认模式：网格等于电脑上窗格的尺寸，手机怎么显示（折行或左右滑）只影响手机自己。
- **接管**：订阅时带 `control{cols, rows}`，或者已经订阅以后发请求 `TerminalControl{session, size, force}`，应答是 `TerminalState`。
  - 只有 `owner` 角色能接管。
  - 窗格里的程序看到的尺寸变成手机算出来的列数和行数。
  - 按键用 `TerminalInput{session, data}` 事件，改尺寸用 `TerminalResize{session, size}`，翻滚动区用 `TerminalScroll{session, lines}`（负数往上）。只有当前驾驶的那台设备发的才会被转给 daemon。
  - 已经有设备在驾驶时，后来的设备直接抢到；前一个收到 `taken`（`reason: device`），退回镜像。
  - 电脑上有程序占着接管位时，回 `busy`。带 `force` 再试就抢过来。

`TerminalState` 推送下面这些状态，是这台设备看到的样子：

| 状态 | 含义 |
| --- | --- |
| `mirror` | 只看。有别的设备在驾驶时，带 `driver_device_id`、`driver_name` |
| `control` | 自己在驾驶，带 `cols`、`rows` |
| `busy` | 电脑上别的程序占着接管位。App 先镜像着，问用户要不要强行接管 |
| `taken` | 被别的设备（`reason: device`）或电脑上的程序（`reason: program`）抢走了，退回镜像 |
| `unsupported` | 这台机器不支持终端流，只能定时读屏 |
| `ended` | 流结束了：`session_gone`（会话不在了）、`env_offline`（机器离线）、`lease_expired`、`error`。要看就重新订阅 |

### 9.3 放手

规则在 `architecture.md`「交接规则」，协议上是这样：

- App 离开终端页：发 `TerminalRelease{session}` 事件，再退订。驾驶者不发 `TerminalRelease` 直接退订，也立即放手。
  - Web 桌面关闭或换走终端所在的格时，同样放手再退订。
- App 进后台：发 `TerminalRelease{session, after_seconds: 25}`。25 秒内重新接管（订阅时带 `control`，或者 `TerminalControl`），hub 就取消这次放手。
- 连接断了：hub 等 25 秒的宽限期再放手。
- 没人看了，hub 发 `TerminalClose` 让 daemon 关流。
- daemon 那边另有租约：hub 每 20 秒发一次 `TerminalKeepalive{sessions}`，列出还要的流；daemon 75 秒没收到就自己关掉（接管的先放手），报 `ended`（`lease_expired`）。

### 9.4 回到电脑

`ReturnToComputer{session, focus}`，应答 `ReturnedToComputer{released, handed_back, focused}`。只有 owner 能发。按顺序做三件事（`architecture.md` 第 8.6 节）：

1. 有设备在驾驶这个会话的终端，就放手（同第 9.3 节，那台设备收到 `mirror`）。`released` 为真。
2. 这个会话里来自 hook、还在等的卡片，都按 `hand_back` 交回终端（同第 7.2 节，`resolved_by` 是发请求的设备）。`handed_back` 是交回了几张。读屏来的卡片本来就在终端里，不动。
3. `focus` 为真时，hub 向 daemon 发请求 `FocusSession{session}`（应答 `Ok`）。daemon 先校验窗格身份（`architecture.md` 第 8.5 节的第 1 项），再调 herdr 的 `pane.focus`：herdr 切到窗格所在的工作区和标签页，把那个标签页记成看过。成功后 `focused` 为真；daemon 失败时，整个请求回那个错误，前两步照样做了。

机器离线时回 `env_offline`，什么都不做。

另外 hub 给发请求的设备记 30 分钟的「在电脑前」：这期间不给它推「做完了」（第 13.2 节），也不给它开实时活动（第 13.5 节）。过了 1 分钟以后 App 再回到前台，就提前结束。

### 9.5 让电脑现在更新

`UpdateMachine{machine_id}`，应答 `UpdateStarted{build, message}`。只有 owner 能发（`architecture.md` 第 14.2 节）。

- hub 向 daemon 发请求 `UpdateDaemon{}`，daemon 问 hub 有没有更新的 build，马上回 `UpdateStarted`：
  - 有：`build` 是要换的 build，daemon 接着在后台下载、核对、替换、重启，和定时检查一样；
  - 没有：`build` 为 0，`message` 写「up to date (build N)」。
- 只有声明了 `update` 能力的 daemon 接这个请求（开着自动更新、跑的是装好的程序）。没声明的回 `unsupported`：`auto_update = false` 的电脑只能在电脑上 `bonfire update`，hub 叫不动。
- 无界面运行时下，daemon 自动更新与主动重启前先等待所有会话都没有正在运行的轮、没有待答卡片、没有还要发的排队消息（后台任务留在 holder 里继续运行，不阻塞更新），最长等待有上限（默认 30 分钟），超时照常重启。`UpdateDaemon` 的应答照旧马上回，等待在后台。在电脑上手动 `bonfire update` 不等。
- 机器离线回 `env_offline`。

### 9.6 端口转发

agent 在电脑上起了网页（比如 `localhost:5173`），手机在 App 里打开它，热更新照常（`ui-research.md` R13）。消息在 `tunnel.proto`。

- 手机在本机回环地址（127.0.0.1 和 ::1）上听一个端口：先试同一个端口号（页面里写死了自己地址的也能用），被占了就随便换一个。网页的每条 TCP 连接各开一条隧道。
  - iOS 模拟器、Mac 上跑的 iPad 版和电脑共用回环地址，只用随机端口：同一个端口号会让 daemon 连回手机自己的监听，一圈圈开下去。
- 开隧道：客户端发请求 `TunnelOpen{machine_id, env_id, port, tunnel_id}`，应答 `TunnelOpened{tunnel_id}`。
  - `tunnel_id` 由客户端取，在这条连接上不重复。hub 另取一个自己的 id 发给 daemon，两头各用各的。
  - hub 转给 daemon 同样的请求。daemon 连本机的 `127.0.0.1:<port>`，不通再试 `[::1]:<port>`，连上才回。
  - 只有 owner 能发（`forbidden`）；daemon 没声明 `tunnel` 能力回 `unsupported`；环境离线回 `env_offline`；没有程序在听回 `not_found`。
  - daemon 本机配置 `[policy] disable_port_forward = true` 时一律回 `forbidden`，hub 改不了（`architecture.md` 第 13.5 节）。
- 数据：两个方向都是事件 `TunnelData{tunnel_id, data}`，按顺序，一次最多 32 KB。hub 发给 daemon 时填上 `env_id`。
- 流量控制：手机每写给网页一段，就回 `TunnelAck{tunnel_id, received}`（到现在一共收了多少字节）。daemon 最多有 256 KB 没被确认，到了就停下等。所以 hub 替慢手机攒的不超过这么多：hub 发给一台客户端的队列满了会断开它（1013，第 3.3 节），没有流量控制的话，一个大文件就能把手机挤掉线。
- 关闭：任一端发 `TunnelClose{tunnel_id, reason}`。
  - 网页或电脑上的程序关了连接，那一端发。
  - 手机断开，hub 替它关掉它所有的隧道；电脑断开，hub 告诉手机（`machine gone`）。
  - 手机连 hub 断了，自己关掉所有本地连接，网页重新加载时再开。
- 手机发往电脑的方向没有确认：daemon 替本机程序最多攒 64 段，攒满就关掉这条隧道。网页的上传一般很小。
- 入口：回答里提到 `localhost:<端口>`、`127.0.0.1:<端口>` 时，下面出一枚「:5173 · 页面标题」（标题是经隧道取的首页 `<title>`，取不到写「没在运行」）。点开是 App 里的浏览器。iOS 上回答里指向这些地址的链接也走这里。

### 9.7 添加电脑和设备

`CreateInvite{kind, name, limited}`，应答 `Invite{code, expires_at_ms, link, install_sh, install_ps1, cli}`。只有 owner 能发，hub 有 `invites` 能力时才发（第 2.4 节）。

- `kind`：`INVITE_KIND_MACHINE`（电脑）或 `INVITE_KIND_DEVICE`（手机、平板、命令行客户端）。`limited` 只对设备有用（`architecture.md` 第 13.2 节）。
- `name` 要有，最长 64 字节，否则回 `invalid`。
- 码和 `firelink kindle` 打的一样：10 分钟、只能用一次、hub 只存哈希（`architecture.md` 第 13.3 节）。一台 owner 设备 10 分钟内最多建 20 个，多了回 `rate_limited`。
- hub 配置里没写 `url` 回 `unsupported`（不知道告诉新电脑去哪连）。

各字段：

| 字段 | 电脑 | 设备 |
| --- | --- | --- |
| `link` | 空 | `bonfire://kindle?hub=<地址>&code=<码>[&pin=<指纹>]`，给 App 显示成二维码 |
| `install_sh` | macOS、Linux 上贴进终端的一行，见下 | 空 |
| `install_ps1` | Windows 上贴进 PowerShell 的一行，见下 | 空 |
| `cli` | `bonfire kindle [-pin …] <地址> <码>`，给已经有 bonfire 的电脑 | `bonfire kindle -device [-pin …] <地址> <码>` |

一键装（`install_sh`）：

```sh
curl -fsSL https://hub.example.com:8443/v1/install/<码> | sh
```

- 自签证书的 hub 多两个参数：`curl -fsSL -k --pinnedpubkey 'sha256//<公钥哈希>' …`。`-k` 不看证书链，`--pinnedpubkey` 只认 hub 证书的公钥（SubjectPublicKeyInfo 的 SHA-256，base64），对不上 curl 直接断开。脚本里后面的下载用同样的参数。
- 脚本按 `uname` 认系统和架构，从 `GET /v1/install/<码>/bonfire/<平台>` 下载 hub 上最新的 bonfire，核对 sha256（写在脚本里），放在临时目录，再依次运行 `bonfire kindle [-pin …] <地址> <码>`、`bonfire install`（把自己装到 `~/.bonfire/bin/`）、`bonfire doctor`。
- hub 上没有这个平台的版本时，脚本说清楚缺哪个平台、该在 hub 上 `firelink release`，然后退出，码不会用掉。
- 要 `curl`，以及 `shasum` 或 `sha256sum`。

Windows（`install_ps1`），贴进 PowerShell（cmd 里先输入 `powershell`）：

```powershell
[Net.ServicePointManager]::SecurityProtocol='Tls12'; iex ((New-Object Net.WebClient).DownloadString('https://hub.example.com:8443/v1/install/<码>.ps1'))
```

- 自签证书的 hub：前面多一段 `ServerCertificateValidationCallback`，只认证书 DER 的 SHA-256 等于指纹的（见 `architecture.md` 第 13.1 节的 `pin`）。脚本里的下载也在这个会话里，用同一个回调。
- 限制：这个回调是 PowerShell 脚本块，只在 Windows 自带的 Windows PowerShell 5.1（`powershell`）里可靠；PowerShell 7（`pwsh`）可能在没有 runspace 的线程上调它而失败（没测过），连自签 hub 用 `powershell`。
- 脚本下载 `bonfire-windows-amd64`、用 `Get-FileHash` 核对，再运行同样三条命令。WSL 要另外 `bonfire wsl install <发行版>`（`deploy.md` 第 2.1 节），一键装不管。

### 9.8 登录请求（能力 `pair_requests`）

新设备不再输码：它先向 hub 申请，owner 在手机上批准。现在只给桌面端用。

**两种来源**

| 来源 | 谁发起 | owner 怎么知道 |
| --- | --- | --- |
| 网络（`NETWORK`） | 桌面端直接 `POST /v1/pair/requests`。要先知道 hub 地址：用户填，或从本机 daemon 读 | 桌面端显示二维码 `bonfire://approve?hub=<地址>&req=<request_id>&code=<四位数>[&pin=<指纹>]`，用手机 App 扫 |
| 机器（`MACHINE`） | 本机 daemon 经机器连接发 `RequestLocalPairing`，把 `LocalPairingTicket` 经本机 IPC 交给桌面端 | hub 推送 `pair_request` 给 owner 手机；连着的 owner 客户端收到 `PairRequestsUpdate` |

机器来源的请求桌面端也显示同样的二维码，推送没到时可以扫。

**流程**

1. 申请：hub 记下名字、平台、系统、来源 IP，机器来源还记下机器。给出 `request_id`、`secret`、四位 `match_code`，5 分钟有效。两种来源共用限频，每个来源地址 10 分钟最多创建 5 个，全 hub 最多同时有 20 个待批。请求只放在内存里，hub 重启就作废。
2. 等：桌面端用 `secret` 反复调 `wait`。`secret` 只在桌面端，二维码和推送里都没有。
3. 批准：owner 扫码后发 `GetPairRequest`，或者直接看 `PairRequestsUpdate` 里的请求，再发 `AnswerPairRequest{approve, limited}`。只有 owner 能批；limited 设备和串联 token 回 `forbidden`。
4. 拿 token：批准后 hub 像 `POST /v1/pair` 那样新建设备（平台 `desktop`，名字用请求里的，`limited` 按批准时选的）。批准、拒绝或过期都会从待批列表移除，并给 owner 客户端推新的 `PairRequestsUpdate`。批准或拒绝的结果留到一次有效的 `wait` 取走，最多留到请求过期。

**批准界面要显示的**

- 设备名、系统；机器来源写「来自已连接的电脑 <机器名>」，网络来源写「来自 <IP>」并提醒「只批准你面前这台电脑上的请求」。
- 四位 `match_code`，让用户和桌面上显示的对一下。
- 「允许」「拒绝」，以及「受限设备」开关（默认关，桌面端要 owner 才能管电脑）。

**为什么一定要手机批**

- 桌面端拿到的是 owner 权限。机器的 token 权限低，不能让它自己换出 owner：一台电脑被攻破就等于整个 hub 被拿下。所以机器来源也只是「发起」，批准仍在 owner 设备上。
- 网络来源谁都能发起。防的是有人拿自己电脑上的码骗你扫：界面显示 IP 和四位数，限频防刷。

**推送**：`kind` 是 `pair_request`，带 `request_id`、`name`、`os`、`machine`（机器名）、`match_code`、`hub`、`hub_name`。只推机器来源的。collapse key `p:<request_id>`，有效期 5 分钟。批准、拒绝或过期后推 `dismiss`（`ix` 填 `p:<request_id>`）撤掉通知。

## 10. 错误码

| code | 含义 |
| --- | --- |
| `unauthenticated` | 还没握手（第 3.1 节） |
| `forbidden` | 角色不允许这个操作；或者那台电脑的本机配置关掉了它（`[policy]`：`disable_start_session`、`disable_send`、`disable_port_forward`，`deploy.md` 第 2.4 节） |
| `unsupported` | 对方不认识这个请求，或者没声明对应的能力（第 2.4 节） |
| `invalid` | 请求本身不对：格式、取值、长度，或者和当前状态对不上（比如撤回的那条和屏上的对不上，第 6.5 节） |
| `not_found` | 机器、会话、交互、文件不存在，或者要找的东西不在了 |
| `env_offline` | 那台机器的环境不在线 |
| `host_unavailable` | herdr 无法启动，见 `Error.host_problem` |
| `already_resolved`、`prompt_changed`、`expired` | 见第 7.2 节 |
| `refused` | 发送、改设置、排队、回退等操作被拒，或任务启动和完成操作冲突。原因见 `detail` 里的 `refusal`（第 5.12、8.1 节） |
| `attach_busy` | 终端接管位被占 |
| `too_large` | 帧超过 2 MB：发的一方自己不发，报这个错 |
| `rate_limited` | 按频率限制暂时拒绝请求，例如 `CreateInvite`（第 9.7 节）和 `RequestLocalPairing`（第 9.8 节） |
| `disconnected` | 等应答时连接断了，带 `in_flight`（可能已经执行）。hub 转给机器的请求遇到机器断线，客户端收到的也是它 |
| `internal` | 其它，包括 hub 等机器的应答超时（第 11.10 节） |

`Error.detail` 的 `host_problem`（字段 12）带 `kind`、`version`、`min_version` 和可选的简短 `detail`。原因包括 `MISSING`（找不到）、`TOO_OLD`（版本旧或未知）、`START_FAILED`（启动失败或超时）、`AUTOSTART_OFF`（已关闭自动启动）。`Error.message` 给出英文处理方法。

`FireKeeperSwapStatus.problem` 对应 `herdr_missing`、`herdr_too_old`、`herdr_down`，最后一项涵盖启动失败和自动启动已关闭。

大小上限：

- 一帧最多 2 MB。发的一方不发超过的帧，自己得到 `too_large`，连接不断。
- WebSocket 读的硬上限是 4 MB，超了连接断开。

## 11. 机器连接（daemon ↔ hub）

### 11.1 握手

- daemon 连 `wss://<hub>/v1/daemon`，带机器 token。
- 发 `DaemonHello`：

| 字段 | 说明 |
| --- | --- |
| `protocol_version` | 1。不对时 hub 回 `unsupported` 并关闭（4400） |
| `daemon_version` | |
| `daemon_build` | build 号，本地编译的是 0 |
| `hostname` | 配对时没起名字的话，hub 用它当机器名 |
| `capabilities` | `DaemonHello.capabilities`：环境自己的（herdr 有终端和端口转发时带 `terminal`、`tunnel`；开了账本带 `ledger`、`ledger_sync`；无界面运行时带 `runtime`、`ledger`、`ledger_sync`，见第 8.5、9、9.6 节），会自更新时加 `update`（第 9.5 节），配了插件存储加 `plugins`（第 11.13 节），并且总是加 `hub_plugins`（第 11.14 节） |
| `envs[]` | 每个环境（`EnvInfo`）的 `env_id`、名字、状态、操作系统、CPU 架构，以及宿主（`host_kind`、`host_version`）、`agents[]`（种类、版本、结构化能力 `caps`（`AgentCaps`，由适配器 `runtime.Caps` 与 daemon 运行时统一提供的 5 项本地排队字段 `queue_after_turn`/`withdraw_queued`/`clear_queue`/`queue_send_now`/`busy_default` 合成）以及兼容旧端的 `actions`：`queue.send_now`、`queue.withdraw`、`rewind`、`rewind.code`、`background.stop`、`background.stop_all`，见第 6.5–6.7 节）；插件的环境另有 `caps`（第 11.11 节）。`files_env_id`（字段 13）是与它共用文件系统的环境的 id，空表示它自己的文件系统：无界面运行时填它旁边的 herdr 环境 id（项目按文件系统归并，第 5.9 节）。旧 daemon 不报这个字段 |

- `machine_id` 从 token 得出，daemon 自己报的不算数。
- hub 回 `DaemonWelcome`，其中 `capabilities` 固定带 `teams`、`runtime`、`ledger`、`ledger_sync`、`restore_draft`。daemon 报了 `add_project`、`plugins` 时，分别回报对应能力。hub 开了插件宿主且 daemon 报了 `hub_plugins` 时再加 `hub_plugins`。应答还带每个会话的 `ItemCursor`，daemon 从这些位置接着报条目。
- 同一台机器的新连接会挤掉旧连接（4409）。

### 11.2 daemon 推给 hub 的

daemon 推给 hub 的都是事件，每个都带 `env_id`：

| 事件 | 说明 |
| --- | --- |
| `EnvUpdate{env}` | 环境（`EnvInfo`）变了：上线、出错、herdr 没在跑（`host_down`）、daemon 正在启动 herdr（`ENV_STATUS_HOST_STARTING = 6`）、WSL 在睡（`sleeping`）、就绪检查的结果（`setup`，第 5.8 节）。`offline` 是 hub 在机器断线时自己标的 |
| `SessionsReport{env_id, sessions[]}` | 这个环境里在跑的会话的全量列表（`DaemonSession`）：宿主状态、窗格位置、agent 会话 id、标题、目录、启动配置、工作区和标签页、是不是 Bonfire 开的、挂没挂 hook、`waiting`、`sleeping`、`busy_default`、`history`、任务 emoji（`emoji`，第 5.2 节）、仓库和仓库头像（`repo`、`repo_avatar`，第 5.4 节）、简报（`digest_brief`、`turn_digest`、`turn_digest_seq`，第 5.7 节）；插件还报 `group`、`subgroup`、`board_column` 和 `forget`（第 11.11 节）。列表一变就推，另外每 10 秒兜底推一次 |
| `ItemsReport` | 新条目，和这批行说的设置、用量（`meta`，第 5.1 节）以及结构化待办列表（`todos[]`、`todos_set`）。带 `history` 和两个游标：`prev_cursor`（这批接在哪之后）、`cursor`（这批读到哪）。游标是 daemon 自己定的不透明字符串，hub 只比较是否相等：`prev_cursor` 等于 hub 手里的游标才追加，hub 写进库里以后回 `ItemsAck{cursor}`；对不上时回 `ItemsAck{cursor: hub 手里的, resync: true}`，daemon 从那里重报。`rewritten` 为真：对话记录被改写了，hub 扔掉手里那份从头来 |
| `InteractionOpened`、`InteractionClosed` | 见第 11.3 节 |
| `LiveTail` | 同第 6.4 节 |
| `UsageReport` | 网关报的账号和额度，和打开着的会话各用哪个号（第 5.1 节）。每分钟一次 |
| `PaneSeen` | 窗格在电脑上的 herdr 里被看过（`done` 变成 `idle`，而 Bonfire 没碰过它），见 `architecture.md` 第 8.1 节 |
| `TerminalFrame` | 同第 9.1 节 |
| `TerminalState` | 流自己变了：电脑上的程序抢走了接管位（`taken`，`reason: program`，daemon 接着开观察流）；流结束了（`ended`，带原因）。`pane_unverified` 表示已无法确认窗格归属，`terminal_input_failed` 表示终端输入超过队列上限或队列持续无法写出 |

`SessionsReport` 的列表里：

- 带 `renamed_from` 的会话，是同一个会话换了 id（比如 Codex 第一轮开始前用的临时 id）。hub 删掉旧 id 的会话。
- 带 `continued_by` 的，是这个窗格里换了一个会话接着干，hub 记进会话摘要。
- `default_codex_pane_attribution` 表示本次 herdr 报告的 Codex 使用默认归属模式。确认 herdr 重启后，这种模式不按复用的窗格 ID 判为续接。线程 ID 页脚模式仍按窗格记录续接。
- Codex 默认模式下，同目录多个窗格认领同一个 ID，或快照缺少其中一个窗格的身份时，daemon 以 `pane_unverified`（7）上报归属待确认的会话。保留历史，窗格、工作区和标签页留空。客户端只在机器页计数。目录归属稳定后，未出现且距最后一次看到满两分钟的 ID 静默结束。即使冲突持续，缺席满六分钟也静默结束。
- 已知 ID 只剩一个同目录 Codex 窗格唯一认领时，立即恢复。还有多个窗格时，须连续 45 秒由同一个窗格唯一认领。daemon 启动并首次向 hub 上报时，多窗格目录也走这项检查。目录过去两分钟内有过冲突时，首次以唯一认领出现的新 ID 同样要通过检查。待确认期间远程写入回 `REFUSAL_PANE_UNVERIFIED`（82），`delivery = NONE`。
- `unverified_codex_folders` 报默认模式下归属待确认的目录。daemon 重连后，hub 暂缓首份报告中这些目录里缺席的旧 Codex 会话。空的实例 ID 不足以确认重启，此时照常暂缓。目录归属确认，或 hub 暂缓满六分钟后，仍缺席的旧 ID 静默结束。有新报告时立即检查上限，定期清理也会检查。期限内确认的实例变化按重启处理。
- `quiet_end_session_ids` 重报两分钟内的默认模式 Codex 静默退出。包括归属待确认后消失的会话，以及原窗格仍开着但已换到另一个 Codex 会话的旧 ID。hub 据此跳过中断提醒。
- 启用线程 ID 页脚的 Codex 会话归属无法确认时，daemon 仍报告该会话，`host_status = pane_unverified`（7），窗格、工作区和标签页留空，已确认的队伍身份仍会上报。hub 保留对话和开放的轮次，清掉实时窗格片段。客户端提示归属待确认并暂停远程操作。daemon 拒绝向该会话写入或重复恢复，回 `REFUSAL_PANE_UNVERIFIED`（82），`delivery = NONE`。
- 消失的会话，hub 标成 `not_running`。一条条目都没有的独行会话干净退出时删除，在工作中中断时保留提醒（第 5.10 节）。队伍成员保留位置。插件明确报 `forget` 时按第 11.11 节删除，Leader 的任务先按退出情况写流水。

会话在跑的时候，daemon 一直把条目推给 hub，不管有没有人订阅。这样 hub 才能算状态、折叠轮次、决定推送，机器离线时也能在手机上看到历史。工具输出和图片照第 6.1 节截断或延迟加载。

### 11.3 交互怎么在机器和 hub 之间走

不用一个一直挂着的请求来等回答，原因是：挂着的请求在连接断开以后很难接回来。

1. daemon 发现需要人处理的事，推 `InteractionOpened{interaction}`。
   - 来源可能是 hook、读屏对话框、对话记录里的异步提问（Codex，第 7.3 节），或无界面运行时协议（`via: runtime`）。Claude 和 Agy 的提问表单从对话记录取题和判断调用是否结束，开卡与按键时读屏（第 7.4 节）。
   - 来自 hook 的，如果这时没有任何一端能回答（`architecture.md` 第 8.2 节），hub 立刻回 `hand_back`，不建卡片。`via: runtime` 无终端可交回，永不自动 `hand_back`，保持 `pending` 等待客户端上线。
   - `id` 是确定性的。hook 用会话、事件、工具名和 tool_use_id（或 hook 进程编号）算哈希。读屏卡片用会话和对话框 `rev`，整张提问卡用会话和工具调用 id。无界面运行时用 `session_id | holder_id | native_key` 算哈希，既保证重报去重，又避免重启新进程后递增请求号撞上旧卡。
2. 有回答以后，hub 向 daemon 发**请求** `ResolveInteraction{id, resolution}`。
3. daemon 把回答交给等着的 hook，或者核对完屏幕以后按键，或者把回答作为一条消息发给 agent，然后应答 hub。
4. 交互结束时，daemon 推 `InteractionClosed{id, reason}`。回答生效用 `resolved`，在电脑上答了用 `answered_locally`，交回电脑用 `handed_back`。hook 进程退出用 `hook_exited`，会话结束用 `session_gone`。hook 等待超时或读屏卡被 hook 接管都用 `expired`。
   - Claude 无界面会话在 `bypassPermissions` 模式下，主会话的 Bash 任务开始执行时，按相同的 `tool_use_id` 关闭还开着的权限卡，原因用 `answered_locally`。从检查点恢复时，已经在执行的 Bash 任务也会关闭同一个调用的旧权限卡。
5. 重连以后：
   - daemon 把还开着的交互重新推一遍。同一个 id 不会产生新卡片，也不会重复推送。
   - hub 把已经有回答、但还没收到 daemon 应答的交互重新发一遍。
   - 重连后 30 秒内没有重新推的交互，hub 标成过期。机器一直没连回来的，3 分钟后过期。
   - 已经结束的交互在 `fleet` 里再留 10 分钟，方便各端显示是谁答的，然后删除。

### 11.4 WSL 环境

- Windows 上的 daemon 用 `wsl.exe -d <发行版> -e sh -lc '... bonfire env --stdio --id wsl:<发行版>'` 拉起 WSL 里的 daemon（环境 daemon）。
- stdin / stdout 上传和第 11 节一样的 `Envelope`。因为管道上没有天然的消息边界，每帧前面加 4 字节的大端长度。stderr 是日志，Windows 上的 daemon 收进自己的日志。
- WSL 里的 daemon 管这个发行版里的环境：herdr 环境，以及 `[runtime]` 开启时（默认开启）它旁边的无界面运行时环境。运行时环境的 id 是 `<环境 id>:<运行时环境 id>`（如 `wsl:Ubuntu:runtime`），`files_env_id` 是 herdr 环境的 id（第 11.1 节）；两个环境共用发行版的文件系统。它不自己连 hub，也没有自己的 token。
- 握手：环境 daemon 发 `DaemonHello`（`envs` 里是它的环境，一个或两个）；Windows 上的 daemon 回 `DaemonWelcome`，带这个环境的游标和 hub 分配的机器 id，并转告账本和草稿恢复能力。WSL 里的仓库根目录照 Linux 路径上报。
- 转发：
  - hub 发来的请求和事件，按消息里的 `env_id` 或会话的 `env_id` 转给对应的环境（运行时环境的请求转给同一个环境 daemon，由它分给运行时环境）；`TerminalKeepalive` 按环境拆开。
  - `ResolveInteraction` 只有卡片 id：转给开这张卡片的环境（Windows 上的 daemon 记着每个环境的 `InteractionOpened`）。
  - 环境 daemon 上报的事件原样转给 hub；`env_id` 不是它自己的环境（herdr 环境或它的运行时环境）的，丢掉。
  - 环境在睡：请求回 `env_offline`。
- 环境 daemon 只在 Windows 上的 daemon 连着 hub 时运行，断线就结束，重连后再拉起。
- 环境 daemon 收到 `StartSession` 时可启动 herdr。
- Windows 上的 daemon 每 30 秒看一次哪些发行版在运行，只跟着在运行的。环境 daemon 里 herdr 没在跑、也没有会话（运行时环境里没结束、没休眠的会话也算）满 10 分钟，就自己退出，好让发行版能停下。退出后至少过 1 分钟才再拉起，自己退出的等 2 分钟。
- 环境 daemon 也能往上发 `TeamRequest`（第 11.12 节）、账本同步请求（第 5.9 节）和 `RestoreDraft`（第 8.4 节）。Windows 上的 daemon 只转 `env_id` 是这个环境自己的（herdr 环境或它的运行时环境），其他环境或插件发的一律回 `forbidden`。
- 环境 daemon 结束时，Windows 上的 daemon 替它的每个环境告诉 hub：`EnvUpdate{status: sleeping}`、空的 `SessionsReport`、它还开着的卡片发 `InteractionClosed{reason: session_gone}`。

### 11.5 终端流

daemon 在握手时声明 `terminal` 能力。hub 发给 daemon 的：

| 消息 | 种类 | 说明 |
| --- | --- | --- |
| `TerminalOpen{session, control, force}` | 请求 | 让这个会话的流处在某种模式：不带 `control` 是观察；带了就按这个尺寸接管，已经在接管就只改尺寸。应答 `TerminalState`：`mirror`、`control`、`busy`、`unsupported`，或者会话不在时 `ended` |
| `TerminalInput`、`TerminalResize`、`TerminalScroll` | 事件 | 驾驶者的输入，原样转发，保持顺序 |
| `TerminalClose{session}` | 事件 | 没人看了，关流（接管的先放手） |
| `TerminalKeepalive{sessions}` | 事件 | 每 20 秒一次，见第 9.3 节 |

### 11.6 实时输出

hub 发给 daemon 的 `WatchLive{session, on}`（事件）：开始、续上或停止读这个会话的屏，见第 6.4 节。daemon 回的是第 11.2 节的 `LiveTail`。

- daemon 一个会话只开一条流：要么观察流，要么接管流。接管成功后关掉观察流，所有观看者看的都是接管流的帧。
- 接管失败（herdr 说已经有别的客户端接着）时，daemon 回 `busy`，接着开观察流。
- herdr 的终端流只能通过命令行用（`architecture.md` 第 5.2 节）。daemon 按 PATH、常见安装位置找 `herdr`，也可以在配置里写 `herdr_path`。找不到时回 `unsupported`。

### 11.7 hub 串联（hub ↔ hub）

2026-11-29 起新部署用空间中转（`spaces.md`）：链路只做 CONNECT 和代推提醒，不搬 fleet。下面「把远端环境并进汇聚 hub」的范围（`-env` / `-all`）过时，协议仍能用。

一个 hub 把另一个 hub 的环境接过来，呈现给自己的客户端（`architecture.md` 第 11.2 节）。链路复用第 11.1–11.6、11.8 节机器连接的那套信封和流程：远端 hub 对汇聚 hub 来说就是一个一次暴露好几台机器的「超级 daemon」。消息在 `hublink.proto`，加的字段都在 50–59 号。

**token 和连接**：

- 远端 hub 签发：`firelink link token` 建一个一次性码，角色 `hublink`，范围（`LinkScope`，JSON）跟着码存。汇聚 hub 用 `POST /v1/pair` 换 token（第 3.4 节），回的 `role` 是 `hublink`，设备 id 以 `l` 开头。
- 汇聚 hub 连 `wss://<远端 hub>/v1/hublink`，带 `Authorization: Bonfire <token>`。不是 `hublink` 的 token 被拒（4401）；`hublink` 的 token 连 `/v1/client`、`/v1/daemon` 或调 HTTP 接口也被拒。
- 双方每 30 秒 ping 一次，60 秒没有 pong 就断开。断了汇聚 hub 按第 3.2 节的退避重连。
- 吊销后远端 hub 关掉连接（4410）。汇聚 hub 删掉这个 hub 的机器，不再拿这个 token 重连。

**握手**（方向和机器连接反过来：连的一方是「hub」，被连的一方是「daemon」）：

1. 远端 hub 发请求 `LinkHello{protocol_version, hub_id, hub_name, server_version, capabilities, machines[]}`。
   - `capabilities`：它能转的，`terminal`、`tunnel`。
   - `machines[]` 是 `LinkMachine{machine, envs[], gone}`：范围里它自己的机器（`Machine`，用它自己的 id）和范围里的环境（`EnvInfo`）。
2. 汇聚 hub 回 `DaemonWelcome{hub_id, server_version, capabilities, cursors[]}`：`cursors` 是它手里每个串联会话的游标，`ItemCursor` 带 `machine_id`。
3. 汇聚 hub 接着发 `LinkState{can_answer}`，之后变了再发。

`hub_id` 不能和汇聚 hub 自己的一样。同一个 `[[links]]` 连到了另一个 `hub_id`，汇聚 hub 先删掉原来那个 hub 的机器。

**id**：

- 链路上的 id 都是远端 hub 自己的。机器连接的消息本来只带 `env_id`，在链路上另带 `machine_id`：`EnvUpdate`、`SessionsReport`、`ItemsReport`、`ItemsAck`、`ItemCursor`、`InteractionClosed`。带 `SessionRef` 的（`InteractionOpened` 里的交互、`LiveTail`、终端帧）看它的 `machine_id`。
- 汇聚 hub 给客户端的机器 id 是 `<远端 hub_id>:<远端的机器 id>`，`Machine.hub_id`、`hub_name` 是远端 hub 的。环境、会话、交互的 id 不变。
- 汇聚 hub 往链路上发的消息，把所有 `machine_id` 字段去掉前缀；收到的回复加上前缀。
- 只传远端 hub 自己的机器：`Machine.hub_id` 不为空的（它自己串联来的）不传，汇聚 hub 收到也不收。

**远端 hub 报的**（事件）：

| 事件 | 什么时候 | 说明 |
| --- | --- | --- |
| `LinkMachine` | 机器变了（上下线、名字、build、用量），或进出范围 | 汇聚 hub 照抄名字、在线、版本、build、系统、`usage`、`latest_build`、`updates_itself`。`gone` 为真：删掉这台机器连同它的环境、会话、条目、交互 |
| `EnvUpdate{machine_id, env}` | 环境变了 | 同第 11.2 节 |
| `SessionsReport{machine_id, env_id, sessions[]}` | 这个环境的会话有变化，只在列表和上次发的不一样时发 | 列出远端 hub 上这个环境的**全部**会话，已结束的也在，`host_status` 是 `not_running`。不在列表里的，汇聚 hub 当成没了（第 11.2 节的规则）。`DaemonSession` 另带 `settings`（`SessionMeta`：模型、强度、权限模式、能选的强度、上下文、窗口，`cost_usd` 是总数）、`seen_at_ms`、`account_id`，汇聚 hub 照抄；已读时间取两边较晚的。任务 emoji 也照抄：`emoji` 是远端的 `agent_emoji`，`user_emoji` 是远端用户选的（没选是空，第 5.2 节）；名字同样：`title` 是远端的 `agent_title`，`user_title` 是远端用户起的（第 5.5 节）。简报照抄：`digest_brief` 是远端的 `brief`（第 5.7 节）。`group`、`subgroup`、`board_column` 照转 |
| `ItemsReport{machine_id, …}` | 远端 hub 存下新条目以后 | 见下面「条目」。不带 `meta` |
| `InteractionOpened` | 卡片变成待处理 | 同第 11.3 节。汇聚 hub 不替它交回终端（远端 hub 已经按 `LinkState` 判断过） |
| `InteractionClosed{machine_id, interaction_id, reason, resolved_by, resolution}` | 卡片不再待处理 | `reason` 按远端的状态：已回答 `resolved`（电脑上答的是 `answered_locally`）、`handed_back`、`expired`，其它 `session_gone`。汇聚 hub 上还待处理的，照抄 `resolved_by`、`resolution` |
| `LiveTail` | 汇聚 hub 要了这个会话的实时输出 | 同第 6.4 节 |
| `TerminalFrame`、`TerminalState` | 汇聚 hub 开了这个会话的终端流 | 帧照转。状态只转 `taken`（远端 hub 的别的设备抢走了接管）和 `ended` |
| `TunnelData`、`TunnelClose` | 汇聚 hub 开的隧道 | 按汇聚 hub 的隧道 id |

远端 hub 不发 `PaneSeen`、`UsageReport`：已读、用量、账号已经在会话列表和 `LinkMachine` 里了。

远端还在 `DaemonSession.trouble`（58）里传完整的卡住或中断信息，清空也跟着报告。Keeper 的 `team_role` 让汇聚 hub 能识别由 Keeper 自己处理的第一道等待。分批、给上级发话、自动打断都由来源 hub 执行。

**条目**：远端 hub 从它存的那份里发，游标是 `seq`（十进制字符串，0 写成空串）。

- 每个会话同时只有一批在路上：汇聚 hub 回了 `ItemsAck{machine_id, …}` 才发下一批，一批最多 500 条、1 MB（第 6.2 节的分页）。30 秒没回就重发。
- `prev_cursor` 是汇聚 hub 已有的最后一个 `seq`，`cursor` 是这批的最后一个。汇聚 hub 自己重新编 `seq`，从 1 开始连续，所以两边一样。
- 汇聚 hub 的 `history` 和远端的不一样，或者它的 `seq` 比远端的还大：从头发，`rewritten` 为真。远端的对话记录被改写了也一样。
- 握手后远端 hub 把范围里每个会话都从 `DaemonWelcome` 的游标接着发一遍；之后存下新条目就发。

**汇聚 hub 发的**：

- 请求：客户端对串联机器发的请求，原样转过去（去掉 id 前缀）。远端 hub 像自己的 App 发来的一样处理：发消息按 `client_msg_id` 去重、一个会话一条条来；排队操作和从这里重来用同一把锁；`ResolveInteraction` 再比较并交换一次，回 `already_resolved` 时带着远端那边的回答。都先查范围，范围外的回 `forbidden`。
  - 发消息、按键、中断、会话设置、压缩、列命令/文件/改动/模型/启动配置、读屏、看电脑上的文件、`SourceItemFull`、`MoveCard`（不分链路的范围）：交给那台机器。
  - `StopBackgroundTask` 现在不经过链路，远端 hub 回 `unsupported`。
  - 新建会话、结束会话、`FocusSession`、`TunnelOpen`、`UpdateMachine`、终端接管：只有 owner 范围的链路能发（`-limited` 的回 `forbidden`）。`UpdateMachine` 代替 `UpdateDaemon`（那个不带机器 id）。
  - `MarkSeen`：汇聚 hub 上标为已看时也转过去。
  - `NudgeSession`、`ResolveTrouble` 由来源 hub 执行。两端都要求 owner 权限，确认中断时更新来源 hub 的任务和账本。
  - `SetSessionEmoji`、`SetSessionTitle`：汇聚 hub 先转过去，远端存好了再改自己的（第 5.2、5.5 节）。人设图不经过链路，各 hub 各有各的（第 5.3 节）。
  - `TerminalOpen`：远端 hub 把链路当成一个终端订阅者。不带 `control` 是看（链路在驾驶就先放手），带了就接管。回 `TerminalState`：`mirror`、`control`、`busy`、`unsupported`、`ended`。
  - `PutFile`：每一块直接转给那台机器，远端 hub 不存。`ReadBlob`：远端 hub 有这个文件就从自己那里读，没有就转给那台机器。
- 事件：`ItemsAck`、`LinkState`、`WatchLive`（远端 hub 把链路当成会话页的订阅者，开始或停止实时输出）、`TerminalInput`/`Resize`/`Scroll`（链路在驾驶时转给机器）、`TerminalClose`（链路退订）、`TunnelData`/`TunnelAck`/`TunnelClose`。`TerminalKeepalive` 远端不用：链路断了它自己放掉链路的流。

**能不能回答**：远端 hub 判断「至少有一端能回答」（`architecture.md` 第 8.2 节）时，把 `can_answer` 为真的链路也算上。汇聚 hub 只算自己的 App 和推送设备，不算串联它的 hub。

**传输**：`wss://…/v1/hublink` 可以直连，也可以跑在 tailcat 隧道转发出来的本地端口上（`architecture.md` 第 11.2 节）：汇聚 hub 运行 `tailcat forward <地址> 0:<端口>`，从它 stderr 的 `# forwarding 127.0.0.1:<本地端口> -> remote …` 读出端口，连 `wss://127.0.0.1:<本地端口>/v1/hublink`，按 `pin` 认证书。隧道只是载体，这套信封协议本身不变。

**relay 范围**（新部署，`spaces.md`）：

- 远端 hub：`firelink link token <name> -relay`。token 的 `LinkScope.relay` 为真。这条链路不导出环境、会话、条目；对它的请求一律 `forbidden`（`this link is relay-only`）。
- 个人 hub：`[[links]]` 写 `relay = true`。只中转到这些条目，别的 `CONNECT` 目标一律拒绝。
- 传输仍是直连 WSS 或 tailcat（上面「传输」），个人 hub 经这条链路的 TCP 地址拨远端 hub 的 TLS 端口。

**中转 CONNECT**（个人 hub 的 TLS 监听上，标准 HTTPS 代理；先对个人 hub 做 TLS，再在里面发 CONNECT，不明文）：

目标（请求行的 authority）：

- 优先：该空间自己的地址 `host:port`，和客户端直连时用的一样（例如 `work.example.com:8443`）。和某条 `[[links]] relay = true` 的 `url` 的 host:port 相同才收下（host 不区分大小写，`https` 没写端口按 443）。
- 也认：`<hub_id>:443`。
- 别的一律 403（不是开放代理）。没写端口按 443。

认证（`Proxy-Authorization`，仅限 owner 或 limited，计入第 3.4 节失败限频）：

| 方案 | 头 | 说明 |
| --- | --- | --- |
| Basic（给系统代理 API） | `Basic` base64(`<device_id>:<token>`) | `device_id` 必须是这个 token 的设备。URLSession `applyCredential`、OkHttp `proxyAuthenticator`、Electron `login` 走这条 |
| Bonfire | `Bonfire <token>` | 继续认 |

缺代理认证头、机器或 hublink：407，只计入该地址的失败次数；token 无效或 `device_id` 对不上：407，计入该地址和全局；已吊销：407，不计入。均回 `Proxy-Authenticate: Basic realm="bonfire-relay"`（`CONNECT` 没有 401）。超过认证失败次数回 429 `too many attempts`。已认证但目标没有 `relay = true` 的链路，或该链路已关闭、drop、revoke：403 `space not configured`。链路在但拨不回去，或解析地址被拒绝（回环、链路本地、未指定、多播；tailcat 的本机转发除外）：502 `space unreachable`。查库失败或监听不能劫持连接：500。并发超限：429 `too many relays`。

流程：

1. 客户端对个人 hub 的普通 TLS 口做 CONNECT（同上）。
2. 个人 hub 按目标找到那条 relay 链路，拨它的 TCP 地址（直连用 `url` 的 host:port，tailcat 用本地转发端口）。
3. 回 `HTTP/1.1 200 Connection Established`，之后双向拷贝，不看字节。
4. 客户端在隧道里对**目标空间的地址**做 TLS（主机名和 pin 都按那个地址），用那个空间自己的设备 token 登 `/v1/client`。个人 hub 的凭据不进隧道。
5. 每设备最多 4 条、每空间最多 8 条、全局最多 64 条并发；合计约 2 MB/s；空闲 60 秒断开。结束时记一行日志（device、space、duration、bytes），不记内容。

客户端用个人 hub fleet 里的 `LinkedSpace{hub_id, relay}` 对上自己配对过的空间，把该空间存的地址当作 CONNECT 目标。

**LinkAttention**（远端 → 个人 hub，事件，信封 723）：

| 字段 | 说明 |
| --- | --- |
| `hub_id`、`hub_name` | 远端空间 |
| `waiting` | 等用户的会话数：待处理且没交给别的会话的卡片，并上 `attention = waiting_on_you` 的会话，按会话去重。归属待确认的会话及其卡片不计数，包括转给用户的求助 |

远端在数目变化时发（防抖约 500 ms），包括变成 0。个人 hub：

- 放进 fleet：`LinkedSpace{hub_id, name, waiting, reachable, relay}`（能力 `spaces`）。`reachable` 是链路是否握着。
- `waiting` 上升时给 **owner** 设备推一条不带内容的通知：`kind=space_waiting`，标题是空间名，正文「有 N 件事要你回答」，`collapse` 按空间（`space:<hub_id>`），深链 `bonfire://space/<hub_id>`（客户端先切到这个空间）。遵守 `mute_needs_you` 和前台不推。limited 设备不发。

**LinkedSpace**（`FleetUpdate.spaces`，字段 11）：

| 字段 | 说明 |
| --- | --- |
| `hub_id`、`name` | 远端空间 |
| `waiting` | 同上，没有正文 |
| `reachable` | 链路连着 |
| `relay` | 这条链路提供 CONNECT |

客户端要在 `ClientHello` 里报 `spaces` 才收得到。全量快照列出全部 relay 空间。增量的空列表是否替换见第 5 节的 `replace_spaces`。

只增不改：新端点 `/v1/hublink`、新 token 角色 `DEVICE_ROLE_HUBLINK = 50`、四个消息（信封 720–723）、上面列的字段（50–54 号：各消息的 `machine_id` 50，`InteractionClosed` 的 `resolved_by`、`resolution` 51、52，`DaemonSession` 的 `settings`、`seen_at_ms`、`account_id`、`user_emoji`、`user_title` 50–54；`Machine.hub_id`、`hub_name` 50、51）。`DaemonSession` 的 55–57 是简报（第 5.7 节），不只用在链路上。`FleetUpdate.spaces` 11、`LinkedSpace`、能力 `spaces`。

### 11.8 文件

手机和 agent 之间的文件（`features.md` 第 4 节）走机器连接，分块传，每块最多 1 MB。不让 daemon 自己用 HTTP 找 hub 取：WSL 环境没有自己的 token，它的请求都由 Windows 上的 daemon 转（第 11.4 节）；走连接就和别的请求一样转过去。

hub 发给 daemon 的请求：

| 消息 | 应答 | 说明 |
| --- | --- | --- |
| `PutFile{session, file, offset, data, last}` | `FileState{have}` | 手机传上来的文件，按顺序一块块给。daemon 放进 inbox：`~/.bonfire/inbox/<agent>-<会话 id 前 8 位>/<blob id>/<文件名>`。第一块到时机器上已经有完整的这个文件，就回 `have`，hub 不再传 |
| `ReadBlob{session, blob_id, offset, limit}` | `BlobPart{data, size, mime, name}` | hub 按 blob id 取机器上的文件。可取对话记录的图及仓库头像（`~/.bonfire/blobs/`）、用户附件（`inbox/`）和 `bonfire share` 或 `FetchFile` 提供的会话文件（`~/.bonfire/shared/`）。只读取这三处 |

daemon 上的 inbox、图片缓存和 `shared/` 7 天后删。

### 11.9 电脑前有没有人

hub 推「做完了」之前问一下那台电脑（`architecture.md` 第 9.1 节）：

| 消息 | 应答 | 说明 |
| --- | --- | --- |
| `InputIdleRequest{}` | `InputIdle{known, idle_ms}` | 键盘、鼠标多久没动了。是机器的，不是环境的：不带 `env_id`，Windows 上的 daemon 自己答，不转给 WSL 环境 |

- macOS：IOKit 的 `HIDIdleTime`（`ioreg -c IOHIDSystem`）。
- Windows：`GetLastInputInfo`，daemon 作为计划任务跑在用户的登录会话里。
- Linux：不知道，回 `known: false`（服务器没人坐；桌面要会话自己配合）。
- 旧的 daemon 回 `unsupported`，hub 当作不知道。

### 11.10 hub 转给 daemon 的请求

客户端对会话、机器的操作（第 6–9 节），hub 查过角色以后原样转给那台机器，应答原样回给客户端。

| 请求 | hub 等多久 |
| --- | --- |
| `StartSession` | 30 秒；带 `worktree` 时 120 秒（大仓库检出慢，第 5.12 节） |
| `RemoveWorktree` | 60 秒 |
| `Rewind` | 90 秒（一次一个键地找那句话，第 6.6 节） |
| `BrowseFolders`、`CheckFolder` | 15 秒。目标环境须在线并声明 `folders`，daemon 须声明 `add_project`。环境离线回 `env_offline`，缺能力回 `unsupported` |
| 其它（发消息、按键、设置、各种列表、排队操作、停后台任务……） | 15 秒 |

- 机器没连着、环境不在线：马上回 `env_offline`。
- 超时回 `internal`；等的时候机器断了回 `disconnected`（`in_flight`，第 10 节）。
- 往终端里打字的请求（发消息、排队操作、回退、停后台任务）同一个会话一次一个（第 6.5 节）。

hub 自己发给 daemon 的请求，别的见第 9.4 节（`FocusSession`）、第 9.5 节（`UpdateDaemon`）、第 11.5 节（终端）、第 11.8 节（文件）、第 11.9 节（`InputIdleRequest`）。下表还列出目录检查和对话记录读取。

| 请求 | 应答 | 说明 |
| --- | --- | --- |
| `CheckFolder{env_id, dir}` | `FolderCheck{dir, repo_root, repo_key, branch}` | 环境展开 `~`，检查绝对路径、可读性和 `allowed_dirs`。目录不存在回 `not_found`，超出许可回 `forbidden`，文件或不可读目录回 `invalid`。hub 将错误传给请求设备 |
| `SourceItemFull{session, source}` | `Item` | 按 `Item.source` 从对话记录里读一条的全文，最多 1 MB（第 6.1 节） |
| `SourceItemsRequest{session, history, after_cursor, limit}` | `SourceItemsPage{history, items, cursor, more}` | 直接从对话记录读一页条目（默认 500 条，最多 2000），给 hub 没存的会话用。daemon 接，hub 现在不发 |

### 11.11 插件

插件给机器多报一个环境（`architecture.md` 第 5.7 节）。它对 daemon 说的就是第 11.4 节 WSL 环境 daemon 那套，下面只写插件要做的和不一样的地方。示例见 `examples/echo-plugin`。

**拉起**：

- daemon 直接运行命令。旧插件用本机配置的 `command` 和 `~/.bonfire/plugins/<名字>/`。清单插件用 `run`，默认在已安装版本的目录运行。
- 多两个环境变量：`BONFIRE_ENV_ID`（环境 id，`plugin:<名字>`）、`BONFIRE_PLUGIN_DIR`（持久数据目录）。配置里的 `env` 改不了这两个。
- stdin、stdout 上传信封，每帧前 4 字节大端长度（第 11.4 节）。旧插件的 stderr 收进 daemon 日志。清单插件的 stderr 可能含密钥，daemon 丢弃。

**握手**：

1. 插件发请求 `DaemonHello{protocol_version: 1, daemon_version, envs, capabilities}`：`daemon_version` 写插件自己的名字和版本，`envs` 里只有它的环境。版本不对时 daemon 回 `unsupported`。
2. daemon 回 `DaemonWelcome{cursors}`：hub 手里这个环境每个会话的游标。插件从这些位置接着报条目（第 11.2 节）；不认识的会话不用管，不出现在会话列表里就算结束了。
3. 插件接着推 `EnvUpdate{env}`：`status` 是 `online`，`host_kind` 写它接的系统，`caps` 写它能做什么，可以带 `agents`、`launchers`。再推 `SessionsReport`。

**上报**（事件，第 11.2 节）：

- `EnvUpdate`、`SessionsReport`、`ItemsReport`、`InteractionOpened`、`InteractionClosed`、`LiveTail`、`UsageReport`。
- 每个都要带它自己的环境 id。别的环境的、不带环境的，daemon 丢掉。
- `ItemsReport` 照第 11.2 节等 `ItemsAck`：`resync` 时从 hub 给的游标重报。
- 会话 id 在它的环境里唯一、不变，习惯写成 `<agent>:<id>`。没有窗格，`pane_id` 留空。
- 跟着平台上一个窗口走的插件（最近几天的、用户自己的），窗口外的会话写进 `SessionsReport.forget`：hub 连同对话记录删掉，App 里也没了，不留成「已结束」。没写进 `forget`、只是不再列出的，照常算结束。
- 项目照常按 `workspace_name` 认。项目里还要再分的（比如按哪个 bot、是不是 issue），写 `group`；App 的项目页按它折叠（`layout.md` 第 3.3 节）。`tab_name` 是 herdr 的标签页，插件一般不填。
- `agent` 写真正干活的 agent（`claude`、`codex`……），App 的头像、模型家族照常认；写插件自己的名字也行。

**卡片**：`via` 按来源那边是不是也能答来填。

- 来源那边也能答（比如平台自己的网页）：`INTERACTION_VIA_TRANSCRIPT`。没有一端能回答时 hub 也不交回。在别处答了，插件推 `InteractionClosed{reason: answered_locally}`。
- 只有 Bonfire 能答、agent 在等：`INTERACTION_VIA_HOOK`。没有一端能回答时 hub 立刻回 `hand_back`（第 11.3 节），插件把它交回来源那边。
- 回答以 `ResolveInteraction` 请求到达。插件交给来源、应答 daemon，再推 `InteractionClosed{reason: resolved}`。

**请求**：hub 转来的请求（第 11.10 节）原样转给插件。

- 做不了的回 `unsupported`。
- 本机 `[policy]` 不允许的，daemon 直接回 `forbidden`，到不了插件（`architecture.md` 第 5.7 节）。
- `ListLaunchers` 的应答给 App 的欢迎页用。`StartSession` 应答 `SessionSummary`，至少带 `ref`。

**`EnvInfo.caps`**：插件环境的 `host_kind` 不是 `herdr`，App 只做 `caps` 里有的。定义在 `internal/protocol/caps.go`：

| 值 | 对应的请求 |
| --- | --- |
| `start` | `StartSession`（新建、恢复会话）、`ListLaunchers` |
| `send` | `SendMessage`、`PutFile` |
| `interrupt` | `Interrupt` |
| `end` | `EndSession` |
| `terminal` | `TerminalOpen`、`SendKeys`、`ReadScreen` |
| `options` | `SetSessionOptions`、`ListModels`、`Compact` |
| `files` | `ListFiles`、`FetchFile`、`ListChanges` |
| `commands` | `ListCommands` |
| `focus` | `FocusSession` |
| `board` | `MoveCard`（看板，见下面） |
| `ledger` | `StartSession` 带 `SESSION_ROLE_FIRE_KEEPER` 时可以不给 `cwd`，daemon 用它的 Fire Keeper 记忆目录（`ledger.md` 第 6 节）。只有运行时环境报 |
| `fire_keeper_swap` | 运行时支持 Fire Keeper 换 agent 的启动预检和交接（第 5.9 节） |
| `headless_move` | 运行时接受 `StartSession.validate_headless_move` 预检和 `StartSession.agent`，终端会话能切过来（第 5.11 节） |

- 回答卡片不在里面：有卡片就能答。
- `host_kind` 是 `herdr` 或空（老版本）时不看 `caps`，什么都能做。插件的环境 `caps` 为空表示只能看。
- 插件没运行时，daemon 替它报休眠的环境：`host_kind` 是 `plugin`，`caps` 为空。

**生命周期**：同第 11.4 节。连着 hub 才运行，断线时被直接结束；自己退出了，daemon 替它报休眠、空的会话列表，关掉它的卡片。

**能力**：插件在 `DaemonHello.capabilities` 里声明它额外提供的东西。现在只有 `board`。

**看板**（能力 `board`，2026-11-06，`architecture.md` 第 5.7 节）：给会话很多的平台用。看板上的卡片就是会话，每个会话在一列里。

- 插件要做三件事：
  1. `DaemonHello.capabilities` 带 `board`；
  2. `EnvUpdate` 的环境 `caps` 带 `board`，`board` 里报列（`Board{columns}`，从左到右）；
  3. `SessionsReport` 里每个会话报 `board_column`（列的 `id`），变了照常重报。
- 没声明 `board` 的插件，daemon 把它报的列、`caps` 里的 `board`、会话的 `board_column` 都去掉，`MoveCard` 直接回 `unsupported`。
- 列 `BoardColumn`：

| 字段 | 意思 |
| --- | --- |
| `id` | 这个环境里不变，会话和 `MoveCard` 用它 |
| `name` | App 显示的名字（「进行中」） |
| `terminal` | 终点列（完成、关闭） |
| `droppable` | 能把卡片拖进来 |
| `confirm` | 拖进来之前 App 先问一句 |

- hub 照转、存：`Env.board`、`SessionSummary.board_column`，随 fleet 推；串联照转（第 11.7 节）。
- 拖卡片：

| 请求 | 应答 | 谁能发 |
| --- | --- | --- |
| `MoveCard{session, column}` | `Ok` | owner、limited |

  - hub 先查：会话不在回 `not_found`；环境 `caps` 没有 `board` 回 `unsupported`；环境没报列、列不存在、列不是 `droppable` 回 `invalid`。
  - 查过了照第 11.10 节转给 daemon，等 15 秒；daemon 先按本机 `[policy]` 查（算「发消息」那一类），再转给插件。
  - 插件去改来源那边的状态，应答 `Ok`，再重报 `SessionsReport`：卡片换列以重报为准，hub 不自己改。
- 首页、推送：
  - 带看板的环境里的会话，App 不在首页列（iOS 的做法见 `layout.md` 第 6 节）；hub 照常算 `attention`。
  - 推送只推等你：卡片照推；「做完了」只在 `attention` 是等你时推，不是每一轮都推（同静音，第 5.7 节）。
- 示例见 `examples/echo-plugin`：待处理、进行中、待审、完成四列。新会话在待处理，发消息到进行中，回答了到待审；进行中不能拖进去，完成要先确认。

### 11.12 队伍请求

agent 运行 `bonfire team …`（`architecture.md` 第 5.8 节），daemon 认出它是哪个会话，发 `TeamRequest{env_id, session_id, request_id, op}` 给 hub，应答 `TeamReply{members, message, timed_out}`。hub 在 `DaemonWelcome.capabilities` 里带 `teams`，没有时 daemon 不发。

- `bonfire project`、`bonfire task`、`bonfire handoff` 复用这个通道的 `ledger` 操作与回复。daemon 必须先验证会话 token，hub 用 daemon 的机器 id 和已验的环境、会话 id 定权限。普通会话只能读写自己项目的流水；agent 新写的条目来源为 `session`，`ref` 是完整会话标识。只有 Keeper 能写沉淀，只有 Leader 能编辑自己的任务。Fire Keeper 能读本 hub 各项目和起草转交。它的 `bonfire fleet` 走同一通道，回 `ledger_fleet` 快照。收到 hub 的 `forbidden` 时，`fleet` 改用配对设备身份。
- daemon 为运行时获取项目上下文和汇报 Git 提交时用第 5.9 节的独立请求，权限取自机器连接。

- hub 先查权限：调用者只能管自己的后代，`spawn` 的角色只能比自己低一级（Keeper → Leader → Worker；独行的会话能开 Worker）。Worker 也能要 Worker（在它自己的窗格里分屏），hub 放行，由那台电脑的 `[team] allow_worker_spawn` 决定，没开回 `forbidden`。不行回 `forbidden`，错误信息写原因给 agent 看。hub 还不认识的调用者回 `not_found`。
- 会话的写法：id、id 前缀（可以省掉 `claude:` 这种前缀）或标题，只在调用者的后代里找；对上几个时回 `invalid`。
- `send` 和 `stop` 若匹配到已结束的会话，会沿 `continued_by` 找同一环境中还在运行的承接会话。每个承接会话都须是调用者有权控制的后代。`status` 和 `wait` 仍可按旧 id 查询原会话。
- `spawn`：hub 在目标电脑上 `StartSession{role, parent_pane_id, task_title, workspace, …}`，记下 `parent`。没给的取调用者的：电脑和环境、目录、启动配置、工作区（项目）；环境换算成与它共用文件系统的运行时环境，没有运行时环境回 `unsupported` 和一句中文说明（`ledger.md` 第 2.9 节）。`task_title` 是 `title`，没给时取任务第一行，都截到 12 个字。Worker 的 `parent_pane_id` 是 Leader 的窗格。daemon 按 `role` 摆 herdr 布局：Keeper 在项目工作区的第 1 个页签；Leader 新开页签；Worker 在 `parent_pane_id` 那个页签里分屏。本机 `[team]` 的上限由开它的 daemon 查，超了回 `forbidden`。
- `result`（20，字符串）：`bonfire team result <会话> [结果 id]`。限直属上级。完整结果放在 `TeamReply.message`，读取时记为已读。未指定 id 时取该 Worker 最近一次未作废的事件。
- `wait`：hub 挂着这个请求，等到条件满足或超时（默认 300 秒，最长 600 秒，agent 再调一次接着等）。`done`：做完一轮或结束了；`needs`：开了卡片；`any`（默认）：都算。每一轮、每张卡片对一个调用者只报一次；还没报过的，`wait` 马上返回（hub 重启后沿用调用者的持久游标）。daemon 和 hub 之间的请求超时按 `timeout_s` 放宽。
- `send`、`answer`、`stop`：和 App 的 `SendMessage`、`ResolveInteraction`、`EndSession{close_pane}` 一样走，只是身份是调用者；`stop` 带 `force`（见下面「结束队伍成员」）。`answer` 的 `resolved_by` 是 `team` 设备，名字是「Leader <名字>」这样。改不回来的权限（第 7.1 节）`answer` 只能拒绝，允许回 `forbidden`，卡片留给用户。`stop` 连它的后代一起结束。
- `brief`：写进调用者自己的 `brief`，`source = agent`；只盖掉给了的字段。
- `escalate`：交给上一级。调用者的上级还在运行（Leader 的 Keeper）：带卡片时卡片的 `handled_by` 改成上级，不带时 hub 往上级的输入框送一句「Leader <名字> 求助：…（回答用 bonfire team send <id> …）」。没有上级（Keeper、没有 Keeper 的 Leader）：写调用者的 `escalation`，卡片的 `handled_by` 清掉，出现在首页「等你」。
  - 带文件：`TeamEscalate.attachments`（命令行 `--file`，像 `bonfire share` 那样先拷进 shared），加上调用者当前这一轮（还在跑，或结束不到 1 分钟）`Turn.shared` 里的，按 `blob_id` 去重。写进 `escalation` 时 `files_from` 是调用者。
  - 交给上级时：送的那句后面加「附件：a.png、b.html，转给用户时会自动带上。」，hub 在上级名下记下这一条（只在内存里，同一个调用者只留最新的）。上级下一次求助（不带卡片，或者带的是这个调用者的、它 Worker 的卡片）带上最近一条还在运行的下级的：`attachments` 是那些文件（同一台电脑、同一环境时再合上上级自己的），`files_from` 是那个下级；不带卡片时 `from` 也写成那个下级。上级用 `send` 给那个下级发了话、或 `answer` 了它那边的卡片，这一条就去掉。
  - `escalation` 什么时候去掉：带卡片的，卡片关了；不带的，用户（App 的 `SendMessage`、`AskKeeper`）或上级（`send`）给它发了话。
- `done`：只有 Leader。结束它的 Worker（关窗格，带 `force`）、写 `done_at_ms` 和 `brief.outcome`、去掉 `escalation`，应答发出后，等 Leader 这一轮结束再结束它、关掉页签（它是在一轮里调的 `done`，daemon 不结束正在工作的 agent；每 2 秒看一次，最多等 10 分钟）。
- 串联来的会话、串联来的电脑：先不支持队伍（回 `unsupported`）。

**Worker 的卡片**（hub 管）：

- hub 受理启动时就记下角色和上级，收到会话 id 后绑定 Worker，再用 `SendMessage` 发送首条任务。已开且尚未交给用户的普通卡片随绑定一起交给上级。
- Worker（没被接管）开卡片时，它的 Leader 还在运行，`handled_by` 设成 Leader；这种卡片没有 App 在线也不交回终端。
- 交给直属上级的卡片随 Worker 唤醒送达。交给 Keeper 的提醒仍等它空闲。
- 交给一级以后超过 `escalate_after_minutes`（默认 10 分钟）没人答，或者那一级结束了，往上一级转：Leader → Keeper → 用户，规则同 `escalate`。
- 每次转交把新处理者和截止时间一并提交到 outbox。同一处理者的重复报告保留原时间和提醒记录。提醒也走发送待办。卡片关闭或接管时撤销转交。
- 从旧 hub 首次升级时，已交给上级的卡片只有创建时间可用。用它估算转交截止时间，避免重复发出提醒。已标记 `done` 且仍在运行的 Leader 按原完成时间补建结束待办。
- `wait` 按调用者持久记录已经返回的子会话轮次、会话结束、卡片和异常。重启后只返回新事件。`done` 与结束 Leader 的待办一起提交。先等 500 毫秒，仍在工作时每 2 秒检查一次，最多等 10 分钟，不强制打断。离线时保留待办，重连后重新核对。
- `handled_by` 有值的卡片不推送；Worker（没被接管）做完一轮也不推送。
- `TakeOver`：`taken_over = true`，清掉它开着的卡片的 `handled_by`，往 Leader 的输入框送一句「用户接管了 Worker <名字>…」。
- `StopTeam`：先结束 Worker，再结束 Leader，都关窗格，带 `force`；不写 `done_at_ms`。

**队伍里的位置**（`role`、`parent`、`taken_over`，hub 存，重启不丢；2026-11-06，Worker 掉出队伍、卡片直接到「等你」）：

- `spawn` 或用户启动成员时，`team_relations` 用启动待办 id 指代新成员，角色和上级随回执、待办一起提交。应答提供会话 id。会话摘要和引用一起提交。首次完整报告看见该会话后，摘要继续保存关系，临时行删除。此前旧快照漏报不会结束会话，重启后也一样。明确的 `forget` 仍生效。
- 有角色的会话结束了，即使一条对话记录都没有，也只标成没在运行，不删。
- 同一个窗格换了新会话（`/clear`，旧的 `continued_by` 是新的）：新会话接过旧的角色、上级、`taken_over`；旧的下级、旧的在管的卡片（`handled_by`）改指向新的。旧的留着，已结束，角色不变。
- 旧 daemon 上报的 `DaemonSession.team_role`、`team_parent_pane` 不能设置角色或上级。无界面运行时用 `DaemonSession.parent_session_id`（68）上报保存的上级，hub 对不一致记日志。终端的 `team.json` 只保存本机调用身份、布局和限额。
- 会话尚未出现、该环境有待绑定的 Worker 或 Worker 的上级暂不可用时，卡片推送等 60 秒再定。到时仍归用户才推。卡片已交给上级或已关闭就取消。卡片的两种等待和回合结束推送都用 `outbox.available_at` 记截止时间，重启不重算。
- `resume_agent_session_id` 只选择同一文件系统上的既有会话。hub 依据已有成员配置生成启动参数，恢复本身不写新的队伍关系。
  | 角色 | `task_title` | `parent_pane_id` |
  | --- | --- | --- |
  | Keeper | `Keeper` | 空 |
  | Leader | 上次报的页签名，没有就用会话标题，截到 12 个字 | 空；上级 Keeper 不在了也照常，它的卡片照第 5.7 节往上转 |
  | Worker | 会话标题，截到 12 个字 | `team_limits` 运行时用上级会话 id 作为本机计数键。旧 daemon 用上级当前的窗格，不在运行时留空 |
  - `parent` 照 hub 原来的记录不动。
  - daemon 那边：恢复不算 `max_spawns_per_day`，也不受 `max_workers`、`max_workers_per_leader` 管（是接回原来的成员）；`[team] disable` 时当普通会话恢复，不报错。Codex、Pi 恢复时不再把队伍说明当首条消息发，Claude 照旧经 `--append-system-prompt` 带。
  - 旧 daemon 收到上级不在的 Worker（`parent_pane_id` 空）会回 `invalid`，要先发 daemon。
  - 别的路不丢角色：从某一句重来、`/clear` 都在原来的进程里，权限不变；`/clear` 和会话改 id（`renamed_from`）由 hub 把位置转给新 id；换模型重开走的是上面的恢复。App 的「新对话」开的是新会话，不算队伍成员。
- 只有 `TakeOver` 改 `taken_over`。用户在 App 里给队伍成员发话（`SendMessage`）不动它的位置。

**队伍自己的话**（2026-11-06，用户：「你们内部通信就行了，不要给我看到」）：

- hub 往成员输入框送的话都算：上面的「Worker … 问」「… 求助」「用户接管了…」、`send`、`spawn` 给 Leader、Worker 的任务（第一条消息）。用户经 App、`AskKeeper` 发的不算。
**Worker 唤醒（第 3 步）**

- `Turn.launched_workers`（28）列出在这一轮启动的 Worker 的 `SessionRef`。唤醒轮的 `Turn.worker_notices`（29）每条有 `worker`、`outcome`（`DONE`、`FAILED`、`NEEDS_YOU`、`STOPPED`）、`at_ms`、`launch_turn_id`。没有对应启动轮时最后一项留空。客户端按引用和轮次关联，未知类别保留为未知。
- hub 在记录结果、卡片或求助的事务里写事件和 `wake` 待办，启动时重扫待送事件。一次合并同一上级至多 128 条，消息保留每条前 800 字，截断时附全文读取命令。待办固定消息 id，按第 2.5 节的规则重投。运行时用 `after_turn`，空闲立即开始，忙则排队。有待答卡片时先等。终端等到空闲。
- 投递从 `pending` 到 `sent`。hub 用提问条目的 `client_msg_id` 关联唤醒，缺失时按上级和完整文字摘要匹配。短结果出现在上级对话时进入 `read`，长结果等工具读取。撤销、上级结束或停止使待送结果进入 `void`。重写历史不再次唤醒。
- 拒绝且明确 `DELIVERY_NONE`、未标记 `in_flight` 时，解除批次关联，结果留在 `pending`。按上级分别重试，依次等 1、2、4、8、16、32、60 秒，之后每次等 60 秒。送达后重新从 1 秒开始。等待期间新到的结果一起组批。投递未知或请求仍在途时按 `sent` 等待回显，不自动重发。用户接管的 Worker，或上级已停止、熄火、完成的 Worker，求助时得到明确错误。
- `Interrupt` 直接转发，离线回 `env_offline`，不落待办。Leader 确认打断或明确已无活动轮次后才作废待送结果。只打断仍在工作或阻塞中的 Worker。下属已空闲、已消失或离线时跳过。其他错误在尝试完其余成员后返回。新一轮用户或 Keeper 指令恢复唤醒。
- `StopTeam`、`team stop` 和熄火时结束下属都按由深到浅的顺序保存剩余目标。直接 `EndSession` 一个 Leader，先转发原请求，成功后作废待送结果并级联结束 Worker。

**队伍的普通消息**

- hub 送的时候在这个会话名下记下这句话（只在内存里，10 分钟后丢掉）。折轮次时（`internal/hub/fold.go`），提问和记下的某句对上（去掉首尾空白后相等，或以它开头、结尾。消息可能带工具手册前缀或附件路径。排队消息截到 500 字，截过的也算），这一轮 `Turn.from_team = true`，那句就不再记着。插话对上的下标进 `Turn.team_interjections`，还在排队的进 `SessionSummary.team_queued`。`spawn` 开的会话，第一轮总算。
- 标记跟着轮次存，hub 重启不丢；重启前送进去、还没折成轮的，算成用户的。对话记录被改写（`ItemsReport.rewritten`）、重新折轮时，hub 先把旧轮次里队伍的话重新记上，新轮次照样标出来。
- `from_team` 的轮：做完不推送，不算新进展（`attention` 不因它变成 `NEW`，`seen` 照旧：之前看过，`seen_at_ms` 跟到这一轮结束；之前有没看的，仍是 `NEW`）。`last_turn_ended_at_ms` 照常往前走，`TeamWait` 靠它。例外：Leader 调了 `done` 的那一轮照常推、算新进展，那是这件事的结果。
- 用户要定的事还是走 `escalate`，到首页「等你」。
- 结束队伍成员（`StopTeam`、`stop`、`done` 结束的 Worker）：hub 发 `EndSession{close_pane, force}`。agent 空着时照常让它自己退出；在干活、开着对话框或有草稿时，daemon 直接关它的窗格。`done` 之后结束 Leader 自己不带 `force`（等它这一轮结束）。旧 daemon 不认 `force`，忙着的成员会留下来。
- `AskKeeper.project_id` 有值时，hub 按该 ID 找运行中的 Keeper，同一环境的同名项目各收自己的消息。需要新开 Keeper 时，省略 `machine_id` 或 `cwd` 就用项目登记的电脑、文件系统和目录，在旁边的运行时环境里启动。两者都给出且工作目录归属该项目时，在该目录启动。启动配置沿用项目里最近的会话，第一条消息随启动请求发送。

### 11.13 机器插件管理

客户端和 daemon 在各自的 Hello 里报 `plugins`，hub 在相应的 Welcome 里确认。客户端一侧只有 owner 能协商和使用。非 owner 发管理请求、订阅或读审计，回 `forbidden`。连着旧 daemon、或电脑来自串联 hub 时，管理请求回 `unsupported`。已知电脑离线时回 `env_offline`。

| 编号 | 消息 | 方向和内容 |
| --- | --- | --- |
| 950 | `PluginState` | daemon → hub 上报完整目录；hub → owner 客户端推送，或应答查询 |
| 951 | `PluginRequest` | 客户端 → hub。指定 `machine_id`，查询目录和可用插件，或安装、升级、移除、改设置和密钥、加删来源 |
| 952 | `PluginMachineRequest` | hub → 直连 daemon。hub 从认证连接填 `requester_id`，客户端直接发这个消息不受理 |
| 953 | `PluginReply` | daemon → hub → 客户端。可用清单、变更预览、密钥是否已设置，或空消息表示成功 |
| 954–955 | `PluginAudit`、`PluginAuditPage` | owner 向 hub 翻阅审计；按行 ID 倒序，`before_id` 为不含该行的游标，0 从最新开始，默认每页 50 行、最多 100 行 |

- daemon 连接后和插件存储变更后上报。目录包括来源、去掉用户信息和查询参数的 URL、已安装清单、MCP 服务和角色、配置定义和非密钥值、密钥是否已设置，以及 `doctor` 问题。每台电脑的目录最多 1 MiB。
- hub 在内存按电脑保留当前目录。客户端可以 `Subscribe{topic: "plugins"}` 收现有目录和后续全量替换，或用 `PluginRequest.state` 查单台电脑。目录可能较大，且含 owner 才能看的设置，因此单独订阅。hub 设置机器 ID 和递增 `revision`；客户端遇到同台电脑较旧的快照可丢弃。连接替换或断开时旧目录失效，订阅者收到状态更新。重连 hub 后重新订阅。
- 安装或扩大权限的升级先发不带令牌的请求。daemon 返回前后清单、来源提交、清单和暂存包的 SHA-256，以及两分钟有效的令牌。owner 确认后重发同一请求并带令牌。daemon 校验 owner 设备、动作、插件、来源、之前安装的版本记录和信任配置，并重新从来源校验 pin 和暂存包。令牌只用一次，daemon 重启后失效。过期或用过回 `expired`，不匹配回 `prompt_changed`。未扩大权限的升级可以直接完成。
- `set_secret` 的值经认证的两段 WSS 传递。代理模式下，hub 只认来自本机代理且由代理覆盖为 `https` 的 `X-Forwarded-Proto`。hub 只转发值，答复和目录只带是否已设置。日志、fleet、数据库和审计都没有密钥值。
- hub 为每次已认证的 `PluginRequest` 追加一条审计。行只含时间、设备、已知的电脑、插件 ID、动作和结果，预览记为 `confirmation_required`。读审计本身不追加行。收到 `in_flight` 时先看目录或审计，避免重复操作。

### 11.14 Firelink 插件与工具

- Owner 客户端同时协商 `plugins` 和 `hub_plugins`，即可用 `PluginRequest.hub = true` 管理 Firelink 自己的插件，`machine_id` 留空。目录、审计用 `hub` 标记来源。hub 目标的设置密钥请求要求客户端 WSS。安装、扩大权限、增加可调用工具的角色，以及已有工具把 `write` 从 true 改成 false（去掉每次调用前的 owner 确认，记入授权 `tool-without-confirmation:…`）都沿用第 11.13 节的两步确认。
- `HubPluginHello`（970）是进程在 stdio 上发的首个请求。帧格式见第 11.4 节。版本匹配后，Firelink 回 `HubPluginWelcome`（971），含插件 ID、授权词表、进程令牌和解析后的非密钥配置。密钥只经环境传入。进程退出或重启时，旧令牌失效。Firelink 每 30 秒发 `HubPluginPing`（972），插件回 `Ok`。连续三次无响应会重启。
- `HubPluginEvent`（973）只从 Firelink 推给已运行且有 `fleet.read` 的插件。包括提交后的 fleet 增量、卡片打开和关闭、轮次结束。摘要晚到时最多等待约 10 秒；仍没到时摘要留空。队列每进程 64 条，满了丢新来的事件并计数，重连不补发。
- `HubPluginNotify`（974）携带进程令牌、标题、正文、级别和唯一会话或项目目标。Firelink 每插件每分钟最多接六条。提醒级别走「等你」偏好，普通级别走完成时总是推送的偏好。推送沿用前台和回到电脑的筛选规则。通知打开目标，没有操作按钮。
- `HubPluginAgentCall`（975）从已认证的直连 daemon 到 Firelink，包含根据本机会话令牌确定的环境和会话。Firelink 补机器 ID，按当前会话角色检查清单。授权后，hub 给同一个插件进程发 `HubPluginInvoke`（976），等待 `HubPluginToolResult`（977），最多 30 秒。
- 写调用先放进内存审批表。Owner 可以发 `HubPluginApprovals`（978）收 `HubPluginApprovalPage`（979），也可订阅 `plugin_approvals` 接 `HubPluginToolApproval`（980）。`HubPluginDecide`（981）回答这条调用。首次及时的 owner 答复生效。参数与调用绑定，审批不进入 fleet、推送和数据库。拒绝、超时、会话角色改变或旧进程退出会结束请求。插件调用途中丢回复时，可能已经执行。

## 12. 本机连接（hook、命令行 ↔ daemon）

`bonfire status --json` 可在同一套本机 IPC 上发 `{"kind":"status"}`。新 daemon 返回 `version`、`build`，配对后还返回 `hub_id`、`machine_id`，有 HTTPS 配对地址时返回 `hub_url` 和可选的 `pin`。`agents` 是可用的进程内环境计数（`working`、`waiting`），不含 WSL 等外部进程。响应不带机器 token。旧 daemon 可能回空对象，仍可确认 IPC 有响应。

桌面经 `bonfire desktop-pairing request <name>` 发 `{"kind":"request_pairing","name":"desktop","os":"darwin"}`。daemon 用已握手的机器连接发 `RequestLocalPairing`，在本机回 `{"ticket":{…},"hub_url":"…","pin":"…"}`。失败回 `{"error":"<协议错误码>"}`。票据里的 `secret` 只交给桌面主进程。

### 12.1 socket 路径

| 系统 | 路径 |
| --- | --- |
| macOS、Linux | `~/.bonfire/run/daemon.sock`，权限 0600 |
| Windows | 命名管道 `\\.\pipe\bonfire-<用户名>`，只允许同一个账号连。和 herdr 在 Windows 上的做法一致 |

每次连接一问一答，各一行 JSON。

### 12.2 hook

daemon 启动 agent 时：

- 生成一个 `launch_token`，放进那个进程的环境变量 `BONFIRE_LAUNCH`；
- 生成一份只给这个进程用的 hook 配置，让 agent 调 `bonfire hook --agent <种类> --event <事件>`。

一次 hook 调用的请求和应答：

```jsonc
// 请求
{"kind":"hook","agent":"claude","event":"PermissionRequest",
 "launch":"<BONFIRE_LAUNCH>","pane":"<HERDR_PANE_ID>","attempt":"<hook 进程自己生成的 id>","resume":false,
 "input":{ /* agent 传给 hook 的原始 stdin */ }}

// 应答：output 原样打到 stdout，然后按 exit_code 退出
{"output":{ /* … */ },"exit_code":0}

// 或者：daemon 正在退出，请重连再问
{"retry":true}
```

规则：

- **连不上就放行**：连不上 daemon、daemon 连不上 hub，或者当前没有任何一端能回答时，hook 立刻以 0 退出、什么都不输出。agent 照常显示自己的终端对话框，就像没装 Bonfire。
- **重启不丢**：已经连上 daemon、还在等回答时 daemon 断了，hook 每秒重连一次，带同一个 `attempt` 重发（`resume: true`），最多重试 2 分钟。
- `launch_token` 缺了或对不上（不是这台 daemon 启动的进程）：daemon 直接回空输出、以 0 退出，不开卡片，agent 照常显示自己的终端对话框。
  - daemon 认的 token 记在 `~/.bonfire/team.json` 的 `launches`（token → 窗格），每次启动 agent 都记，daemon 重启不丢；窗格关了才删。
  - 只认 token，不比对 `pane`：hook 带来的窗格 id 只用来找会话。
  - 兼容：记 `launches` 之前的 daemon 启动的、还在跑的 agent，token 不在表里，从这一版起它们的对话框只在电脑上答，手机上不出卡片。在 Bonfire 里结束这个会话再恢复（daemon 会给新进程一个记下来的 token）就好了。

### 12.3 命令行

`bonfire warp`、`bonfire update`、`bonfire team` 也走这个 socket，`kind` 是对应的命令名（daemon 认 `hook`、`update`、`warp`、`team` 四种）。具体命令见 `architecture.md`。

不走 socket 的：`bonfire doctor` 自己在本机查（第 5.8 节）；`bonfire share` 把文件放进 `~/.bonfire/shared/`、打一行标记（第 11.8 节）；`bonfire keeper` 像 App 一样连 hub 发 `AskKeeper`（第 5.7 节）。

`bonfire update`（`architecture.md` 第 14.2 节）：请求 `{"kind":"update"}`，应答 `{"message":"…","error":"…"}`。daemon 马上向 hub 查一次、有新的就换上，`message` 说结果；没配对 hub 时 `error` 是「not paired with a hub」。

`bonfire warp [会话]`（`architecture.md` 第 8.6 节）：

```jsonc
// 请求：target 可以为空
{"kind":"warp","target":"login"}

// 应答：列表、切过去的会话、或者错误（这时 sessions 是候选）
{"sessions":[{"id":"claude:…","title":"…","workspace":"…","pane":"w1:p2","remote_at_ms":0}],
 "focused":{ /* 同上 */ },"error":"…"}
```

- 不带 `target`：列出这个环境里最近被别的设备操作过的会话（发消息、按键、回答卡片、接管终端），最近的在前，最多 9 个。daemon 只在内存里记，重启就清空。
- 带 `target`，按顺序认：
  - 纯数字：上面列表里的序号；
  - 会话 id、窗格 id，或者 agent 会话 id 的开头；
  - 标题、工作区名里的字，不分大小写。
- 认出一个，就像第 9.4 节的第 3 步那样切过去，回 `focused`；认出好几个，回 `error` 和候选。

### 12.4 `bonfire team`

`{"kind":"team","launch":"<BONFIRE_LAUNCH>","pane":"<HERDR_PANE_ID>","op":{ /* TeamRequest 的 op，protojson */ }}`，成功回 `{"reply":{ /* TeamReply，protojson */ }}`。失败回 `{"error":"…"}`，hub 返回的错误另带 `error_code`。

- daemon 用 `launch` 认 Bonfire 启动的会话，没有时按 `pane` 找那个窗格里的会话；都认不出回 `error`。本机配置 `[team] disable` 时直接回 `error`，不发给 hub。
- 命令行把应答打成 JSON（`--json`）或几行字（默认），给 agent 读。
- `answer` 要先知道卡片是哪种才能把回答的字变成 `Resolution`：命令行先发一次 `status`，在 `members[].open` 里按 id 或 id 开头找到卡片，再发 `answer`。
- 等的时间：`wait` 的应答最多等 `timeout_s`（不填或超过 600 按 600）再加 15 秒；别的请求 15 秒。

## 13. 推送

决策规则见 `architecture.md` 第 9 节。

### 13.1 注册和前后台

| 消息 | 说明 |
| --- | --- |
| `RegisterPush{platform, token, prefs, app_id, sandbox}` | 请求，应答 `Ok`。一台设备一个 token，重新注册就覆盖。同一个 token 只属于一台设备：App 重新配对后，旧设备的登记被删掉。APNs 要带 `app_id`（Bundle ID，也就是推送的 topic）；`sandbox` 说明 token 来自苹果的测试环境（开发版 App），否则是正式环境（Ad Hoc、TestFlight） |
| `UnregisterPush{}` | 请求，应答 `Ok` |
| `ClientState{foreground}` | 事件。App 进后台时发 `false`，回到前台发 `true`。新连接算在前台 |
| `ClientState{desktop_notify}` | 事件。只更新该连接的桌面通知状态，见第 13.6 节 |
| `RegisterLiveActivity{…}` | 请求，应答 `Ok`。iPhone 实时活动的 token，见第 13.5 节 |

- 有前台连接的设备不推，它从连接上就能看到变化。
- 偏好 `PushPrefs`：
  - `turn_done`：一轮做完推不推。`always`、`long`（默认，只推耗时 `long_turn_seconds` 以上的，默认 120 秒）、`never`；
  - `mute_needs_you`：卡片不推；
  - `summary`：要摘要推送（第 13.4 节）。
  - `push_at_computer`：电脑前有人时也推「做完了」。默认不推（`architecture.md` 第 9.1 节）。
- 登记了推送、没静音卡片的设备，算「能回答」：hook 卡片不交回终端（`architecture.md` 第 8.2 节）。所以系统里关了 App 的通知时，App 要发 `UnregisterPush`。
- App 每次连上都重新登记一次（token 会变、偏好会改）。连上时如果在后台，先发 `ClientState{false}`。
- hub 配了 FCM 凭据才推 Android，配了 APNs 密钥才推 iOS。FCM 或 APNs 说 token 已失效时，hub 删掉这个登记。

### 13.2 什么时候推

会话归属待确认（`host_status = pane_unverified`）时，hub 暂停该会话及其卡片的通知。已经推到手机的待答通知用原卡片 id 发 `dismiss`，卡片仍保持待处理。归属恢复后，只有尚未发过通知的待答卡片重新走通知判断。仍在等答的卡片和会话恢复显示时，按普通优先级更新摘要和实时活动。

| `kind` | 什么时候 |
| --- | --- |
| `needs_you` | 卡片变成待处理时立即推。一个会话在手机上只挂一条：这个会话已经有一条推出去、还没撤的，新卡片不再推。<br>有一台能回答的设备正在前台开着这个会话的页面时先不推：人已经看到了。没人开着这一页满 60 秒、卡片还在等，再推（`ui-research.md` R5）。<br>hub 还定不了谁管的卡片（队伍里的，第 11.12 节）等 60 秒再定 |
| `dismiss` | 会话没有待处理的卡片了，撤掉它那一条（`ix` 是当初推的那张卡片）。在电脑上答掉的，等 3 秒再撤：读屏来的对话框一变（换到下一题、多打一个字）就是一张新卡片，3 秒内同一个会话又有新卡片，就当作同一件事，通知留着、不重推。会话里还有别的卡片时，挂着通知的那张在手机或别的设备上答掉了，撤掉它、给下一张推一条 |
| `turn_done` | 一轮结束后等 60 秒。这期间有人看过（`seen_at` 不早于结束时间）、又开始干活、或者又结束了一轮，就不推。<br>推之前问那台电脑键盘鼠标多久没动（第 11.9 节）：2 分钟内动过、而且是这一轮开始 15 秒以后动的，算电脑前有人，不推；设备偏好开了 `push_at_computer` 的照推；点过「回到电脑」、还在 30 分钟静音期的设备不推（第 9.4 节）。<br>按首页规则也不推：队伍里的会话；静音的、插件看板上的只在等你时推（第 5.7 节） |
| `pair_request` | 机器来源的登录请求建好时立即推给 owner 设备，见第 9.8 节 |
| `trouble` | 会话的 `trouble` 轮到用户（进了等你）时推一次，见第 5.10 节。卡住时同一个 `since_ms` 只推一次。中断时同一批只推一条。`batch_size` 为 0 或 1 时 `text` 写「工作中中断了」，大于 1 时写「N 个会话中断」。附带 `trouble_kind`（`stalled` / `interrupted`）、`since_ms`、`batch_size`。单个会话用 collapse key `t:<会话>`，多个会话共用 `b:<batch_id>`。老版 iOS 仍显示通知，老版 Android 跳过此类通知 |

### 13.3 推送内容

FCM 高优先级的 data 消息，值都是字符串。App 自己生成通知，文案由 App 决定，hub 只给数据：

| 字段 | 说明 |
| --- | --- |
| `v` | `1` |
| `kind` | 见上表 |
| `hub`、`hub_name` | |
| `session` | `<机器>/<环境>/<会话>` |
| `title` | 会话标题，没有就用目录名 |
| `machine`、`agent` | 机器名、agent 种类 |
| `ts` | 毫秒 |
| `ix`、`ix_kind` | 卡片 id 和种类：`question`、`plan`、`permission`、`permission_destructive`（改不回来的权限，第 7.1 节：通知上没有「允许」，只有「拒绝」）、`permission_open`（不能只允许这一次的权限：无界面运行时的卡片选项里没有 `allow_once`、没有选项，或者 `scopes` 里没有 `once`；daemon 不收「只这一次」，通知上一个按钮都不给，在 App 里答。两条都占时按这条）、`dialog`。老 App 不认后两种，一个按钮都不给 |
| `text` | 卡片：问题、计划开头、权限的工具和命令、对话框的问题；一轮做完：最后一句回答。最多 200 字 |
| `options` | JSON 数组 `[{"key","label"}]`，最多 4 个：对话框的选项（要打字的那种除外），或者只有一个单选问题时它的选项（选项带预览的不给：要在 App 里看了预览再选）。App 拿来做通知上的按钮 |
| `rev` | 对话框卡片：回答时要带上 |
| `state`、`by` | `dismiss`：卡片的新状态；谁答的（设备名；电脑上答的是 `local`） |
| `duration_ms` | `turn_done`：这一轮用了多久 |

- 一个会话在手机上只留最新的一条：「需要你」到了，App 撤掉同一个会话还挂着的「做完了」。
- collapse key：卡片和收起都是 `i:<卡片 id>`，所以手机离线时，收起会替换掉还没送到的卡片推送；一轮做完是 `t:<会话>`。
- 有效期：卡片 30 分钟，一轮做完 1 小时。
- 推送里的文字先把看起来像密钥的值换成 •••。

**APNs**（iOS）上的样子。iOS 不让 App 在后台自己弹通知，所以卡片和一轮做完都是看得见的通知：

| | 卡片、一轮做完 | 收起 |
| --- | --- | --- |
| 类型 | `alert`，优先级 10 | `background`（`content-available`），优先级 5 |
| `aps` | `alert`：标题是会话标题，副标题「机器 · agent」，正文是 `text`；`mutable-content: 1`；`thread-id` 是 `<hub>/<会话>`；`category` 是卡片种类或 `turn_done` | 只有 `content-available` |
| 其余字段 | 放在 `bonfire` 下，同上表，去掉已经在 `alert` 里的 `title`、`text`；选项文字最多 60 字 | 同左 |
| 苹果保留多久 | 同上面的有效期 | 不保留 |

- App 的通知扩展收到后改成 App 自己的说法（副标题「Claude 请求授权 · 机器」「做完了，用了 4 分 17 秒 · 机器」），并给卡片加按钮：授权固定是「允许」「拒绝」，改不回来的授权（`permission_destructive`）只有「拒绝」，不能只允许一次的（`permission_open`）没有按钮；对话框和单选问题的按钮按这张卡片的选项现做一个 category（`ix:<卡片 id>`），按钮的 id 是 `o:<选项 key>`。按按钮要先解锁。
- 收起不保留：手机关机时苹果只留最后一条推送，收起不能顶掉还没送到的卡片。收不到的收起，由 App 打开后按 fleet 补上：不再待处理的卡片、看过的会话，它们的通知都撤掉。
- collapse id 最多 64 字节，超长的换成 `h:<哈希>`。

### 13.4 摘要推送

给 Android 的常驻通知、小组件、快捷设置磁贴用（`m4.md`）：App 没连着 hub 时，也知道各会话现在怎么样。

- App 在 `PushPrefs.summary` 里要。hub 配了 FCM 才发，握手时在 `Welcome` 里报能力 `summary_push`。只发 FCM。
- 内容是整个 hub 的摘要（`FleetSummary`，`internal/hub/summary.go`）：
  - 归属待确认的会话及其卡片不进计数和列表。
  - 三个数：需要你、工作中、完成未看；
  - 最急的最多 5 个会话：需要你（等得最久的在前）→ 工作中（跑得最久的在前）→ 完成未看（最新的在前）。和首页的排序不同：这里跟的是正在发生的事。
  - iPhone 的实时活动用的是另一份（`Glance`，`internal/hub/glance.go`，第 13.5 节）。
- 什么时候发：
  - fleet 每变一次都重算，和上次发的一样就不发。agent 正在做什么不进摘要（变得太勤）。
  - 有会话新变成「需要你」：马上发，高优先级（叫醒手机）。
  - 其它变化：等 2.5 秒，攒到一起发，普通优先级（手机醒着时马上到，打盹时等它醒）。
  - 限频：一个桶，最多攒 20 次，每 30 秒补 1 次，空了就等。「需要你」不等。
  - App 在前台的设备不发，它自己从 fleet 算。
- collapse key 都是 `summary`，手机离线时只留最新的一条；有效期 30 分钟。

FCM data 消息的字段，值都是字符串：

| 字段 | 说明 |
| --- | --- |
| `v`、`kind` | `1`、`summary` |
| `hub`、`hub_name`、`ts` | 同第 13.3 节 |
| `rev` | 算摘要时 fleet 的 `rev`。App 丢掉比手上的旧的（App 在前台时也从 fleet 算，两边可能交错） |
| `needs_you`、`working`、`unread` | 三个数 |
| `top` | JSON 数组，每项见下表。整个超过 3000 字节就从后面去掉几项（FCM 一条最多 4 KB） |

| `top` 每项 | 说明 |
| --- | --- |
| `session` | `<机器>/<环境>/<会话>` |
| `title`、`machine`、`agent` | 会话标题（没有就用目录名，最多 40 字）、机器名、agent 种类 |
| `state` | `needs_you`、`working`、`unread` |
| `since` | 毫秒。需要你：最早那张待处理卡片的时间；工作中：这一轮开始的时间（`turn_started_at_ms`，不知道就不带）；完成未看：这一轮结束的时间 |
| `text` | 需要你：卡片问什么；完成未看：最后一句回答。最多 60 字。工作中不带 |

### 13.5 iPhone 的实时活动

锁屏和灵动岛上的实时活动（Live Activity），2026-11-03 加（`m4.md`）。

- **整台手机一个活动**，不是每个会话一个（`ui-research.md` R22）。内容是三种状态各有几个会话，加上最急的几个会话。
- 归属待确认的会话及其卡片不进计数和列表，也不触发紧急更新。
- App 在前台时自己更新，内容来自所有 hub 的 fleet。App 在后台时由 hub 用 APNs 推。
- 只有能推 APNs 的 hub 才做：握手时 `Welcome.capabilities` 里带 `live_activity`。

**登记**

| 消息 | 说明 |
| --- | --- |
| `RegisterLiveActivity{app_id, sandbox, start_token, update_token, running}` | 请求，应答 `Ok`，整份替换。<br>- `start_token`：push-to-start 的 token，hub 用它开活动；<br>- `update_token`：正在跑的那个活动的 token；<br>- `running`：手机上有活动在跑。它的 token 还没拿到时，hub 等着，不另开一个；<br>- 两个 token 都空：hub 忘掉这台设备 |

- App 每次连上都登记一次，token 变了、活动开了或结束了也登记。
- 只有 owner、limited 设备能登记（`forbidden`）；hub 没配 APNs 回 `unsupported`；token 超过 4 KB、有 token 却没有 `app_id` 回 `invalid`。
- 一个 token 只属于一台设备：App 重新配对后，旧设备的登记被删掉（同 `RegisterPush`）。
- **多 hub**：一个活动只有一份内容，两个 hub 都推会互相覆盖。所以 App 只把 token 交给一个 hub（「主 hub」），给别的 hub 发空的。
  - 主 hub：第一个连上、带 `live_activity` 的 hub。之后不换，除非它被移除，或者不再带这个能力。
  - App 在后台时，活动里只有主 hub 的会话。

**内容**（`content-state`，JSON）

| 字段 | 说明 |
| --- | --- |
| `needs_you`、`working`、`unseen` | 「需要你」「工作中」「完成未看」的会话数 |
| `sessions` | 最急的 3 个会话。先「需要你」，等得最久的在前；再「工作中」，干得最久的在前；再「完成未看」，最近做完的在前 |

每个会话：

| 字段 | 说明 |
| --- | --- |
| `hub`、`session` | hub id，`<机器>/<环境>/<会话>`。点一下打开它 |
| `title`、`machine`、`agent` | 标题（最多 60 字）、机器名、agent 种类 |
| `state` | `needs_you`、`working`、`unseen` |
| `card` | 「需要你」：卡片种类，`question`、`plan`、`permission`、`dialog`；宿主报卡住、没有卡片时为空 |
| `tool` | 「工作中」：正在跑的工具种类（`read`、`edit`、`run`……，同 `ToolKind`）；在想、在写时为空 |
| `text` | 卡片的问题、工具的命令或路径、最后一句回答，最多 80 字 |
| `since` | 卡片来的时间、这一轮开始的时间、这一轮做完的时间 |

- 时间一律是 **Unix 秒**（R22），不是毫秒。
- 字段都会带上，`sessions` 没有时是 `[]`。App 解不开的字段按空值处理。

**什么时候推**

| 情况 | 推什么 |
| --- | --- |
| 新的「需要你」：新卡片，或者会话变成需要你 | 马上推 `update`，优先级 10 |
| 别的变化 | 攒 2.5 秒再推 `update`，优先级 5。内容没变不推 |
| 有活在干或需要你，手机上没有活动，有 `start_token` | `start`，优先级 10，带一条不响的提醒（标题和正文是最急的那个会话）。点过「回到电脑」、还在静音期的设备不开（`architecture.md` 第 9.1 节） |
| 没活在干、也没人需要你，满 5 分钟 | `end`，优先级 5，马上收起；hub 丢掉 `update_token` |
| 活动在跑、还有活在干或需要你，15 分钟没推过 | 原样再推一次，续上过期时间 |

- App 在前台的设备不推，App 自己更新。App 回到后台后，hub 在下一次检查时（15 秒内）推一次自己算的内容。
- 每台设备的推送一条一条按顺序发，`timestamp` 严格递增：苹果会丢掉比上一条旧的。
- APNs 说 token 失效时丢掉它：`start_token` 失效就不再开；`update_token` 失效就当活动没了，之后可以再开。别的原因没推成的 `start`，5 分钟后再试。
- hub 开的活动，要等 App 在后台被叫醒、把它的 `update_token` 报上来，才能更新。报上来之前不更新也不重开；过了 8 小时（iOS 的上限）当它没了。

**APNs 上的样子**

| | 说明 |
| --- | --- |
| 头 | `apns-push-type: liveactivity`；`apns-topic: <app_id>.push-type.liveactivity`；苹果保留 30 分钟 |
| `aps` | `event`（`start`、`update`、`end`）、`timestamp`、`content-state`。<br>- `start` 另带 `attributes-type: BonfireActivityAttributes`、`attributes: {}`、`input-push-token: 1`、`alert`；<br>- `start`、`update` 带 `stale-date`（30 分钟后，过了显示为可能过时）；<br>- `end` 带 `dismissal-date`（现在） |

### 13.6 桌面通知

- owner 用 `desktop` 平台配对，并在 `ClientHello` 报 `desktop_notify`。`Welcome` 也带这项能力时，桌面发 `ClientState{desktop_notify: {unlocked, ready, foreground}}`。每条连接初始都未就绪。桌面在握手后和状态变动时报告。这个事件只更新通知状态，原来的 `ClientState{foreground}` 继续用于会话可见判断。
- 每个空间默认走手机。owner 打开托盘内的「优先桌面通知」后，桌面窗口可见、未最小化且可以弹系统通知时报告就绪。锁屏、休眠、关窗时撤回就绪并断开。桌面在前台时显示待答徽标。
- hub 按第 13.2 节决定事件是否该推。已登记的手机中至少一台的偏好允许该事件时，才可选桌面。没有手机登记时用默认偏好。有多台符合条件的桌面时，hub 只选择一台。
- 入队前核对连接、解锁、就绪和前台状态。已关闭的连接或满队列不能接单，继续按旧规则推手机。桌面事件入队后即完成本次渠道选择，只有本次连接收到，重连不补发。日志只写种类和渠道。
- `DesktopNotification{kind, session, title, text}` 是 hub 事件，`kind` 为 `needs_you` 或 `turn_done`。标题和正文采用第 13.3 节的脱敏和长度限制。桌面加本空间名前缀，点通知打开 `session`。桌面投递产生的待答撤销不发给手机。
- 中转的桌面状态和通知在目标 Firelink 的内层连接中传输。个人 Firelink 的 `space_waiting` 汇总推送照旧。
