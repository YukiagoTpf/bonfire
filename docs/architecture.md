# Bonfire 架构设计

状态：第一版定稿（2026-10-30）。按当时的代码整体核对过两遍：2026-11-03（e9d94f3）、2026-11-06（98800eb）。改设计时同步更新本文档。协议细节见 `protocol.md`。

2026-11-24 定了重设计的方向：agent 不再经过终端和 herdr，见 `redesign.md`。本文档写的仍是现在在跑的代码，实现跟上以后再改。

## 1. 要做什么

在手机、平板和 Telegram 上，查看和指挥你各台电脑上 herdr 里跑着的 coding agent；换到哪台设备都能接着同一个会话往下做。

典型场景：

- 人不在电脑前，agent 卡在一个权限确认上：手机收到推送，点一下就放行。
- 躺着用折叠屏看 agent 这一轮做了什么，补一句话让它继续。
- 在手机上给另一台机器新开一个会话，回到电脑前用 herdr 接着做。
- 好几台机器（Mac、Linux VPS、Windows 原生和 WSL）都在同一个列表里。

### 1.1 目标

- **客户端**：
  - iOS / iPadOS（SwiftUI）；
  - Android（原生 WebView 外壳，包括折叠屏）；
  - Telegram bot。
- **主机**：macOS、Linux、Windows 原生、WSL。
- **agent**：第一版做 Claude Code、Codex、Pi，以后都要能加。
- **多个网络**：协议和客户端从一开始就支持多个 hub。第一版原本不接别的网络里的机器，后来做了：各网络里分开放 hub（2026-11-02），把两个 hub 串联起来（2026-11-03），见第 11 节。
- **可靠**：断网、App 被杀、hub 重启、daemon 升级，都不能丢交互，也不能卡住电脑上的终端。

### 1.2 不做

- 不在后台无头驱动 agent，也就是不用 SDK、`claude -p`、`codex app-server` 这类方式。
  - 插件接进来的平台（第 5.7 节）自己怎么跑 agent 是它的事，Bonfire 对它也只当镜像和遥控器。
- 不改用户的全局配置。
- 不做端到端加密，理由见第 13.4 节。
- 第一版不做 Web 端和 Telegram Mini App。

## 2. 原则

1. **herdr 里的会话是唯一真身。**
   - agent 是 herdr 窗格里一个普通的交互式进程，所有客户端都只是它的镜像和遥控器。
   - 回到电脑前，herdr 里就是同一个会话，直接接着用。
   - 插件的环境（第 5.7 节）里，真身在插件接的那个系统里，道理一样。
2. **不接管。**
   - 只给 Bonfire 自己启动的 agent 注入 hook，而且只作用于那一个进程。
   - 用户自己开的 agent 也能看、能发消息、能回答对话框，但不改它的焦点、尺寸和配置。
   - 往窗格里写入前，先核对会话身份，检查对话框和草稿。终端画面无法识别时，「仍然发送」须由用户确认，见第 8.5 节。重发消息时核对原文，见第 7.3 节。
3. **出问题就退回终端。** Bonfire 的任何部分挂了或连不上，agent 在终端里的表现都要和没装 Bonfire 时一样。
4. **机器主动连出。**
   - 每台机器上的 daemon 主动连 hub，hub 不 SSH 进机器。
   - 这样 NAT 后面的机器、Windows、新加的 VPS 都只需要一条出站连接。
5. **hub 可信、有状态，算好再下发。**
   - 状态计算、对话折叠、推送决策都放在 hub，客户端只负责画。
   - 双原生本来就是两份工作量，客户端越薄越好。
   - Telegram 也直接用 hub 算好的结果。
6. **每层可替换。** herdr 接入和每种 agent 都做成适配器。以后接 herdr-core（`hc`）或别的宿主，只需要换适配器。不在 herdr 里的会话由插件接进来（第 5.7 节），Bonfire 不为它们写专门的代码。

## 3. 名词

| 名词 | 代码里 | 界面和命令里 | 说明 |
| --- | --- | --- | --- |
| hub | `hub` | 命令 `firelink`，界面上叫 Firelink（传火祭祀场） | 跑在一台常开的服务器上，所有端都连它。界面上显示 hub 自己配置的名字 |
| daemon | `daemon` | bonfire（篝火） | 每台机器上一个。命令也叫 `bonfire` |
| 机器 | `Machine` | 机器 | 一台物理电脑或 VPS |
| 环境 | `Env` | 环境 | 机器上一个独立的 herdr。Windows 的原生和 WSL 是同一台机器的两个环境，其它机器只有一个 |
| 宿主 | `Host` | — | 托管 agent 的终端复用器，现在只有 herdr |
| 窗格 | `Pane` | — | herdr 里的一个终端 |
| agent | `Agent` | Agent | Claude Code、Codex、Pi…… |
| 会话 | `Session` | 会话 | agent 的一次对话，有自己的会话 id 和对话记录。在跑的时候对应一个窗格 |
| 条目 | `Item` | — | 对话记录里的一条：一段文字、一次工具调用…… |
| 轮 | `Turn` | — | 从用户的一句话开始，到下一句为止 |
| 交互 | `Interaction` | 卡片、等你 | 需要人处理的事：提问、计划审批、权限确认、终端对话框 |
| 客户端 | `Client` | 设备 | App 或 Telegram |
| 配对 | `pairing` | kindle（点燃篝火） | 把一台机器或一台设备加入 hub |
| 交接 | `handoff` | warp（传送） | 把会话带到另一台设备上接着做，见第 8.6 节 |
| hub 串联 | `hublink` | 传火（`firelink link`） | 让一个 hub 的客户端看到、操纵另一个 hub 的电脑，见第 11.2 节 |
| 插件 | `Plugin` | 插件 | 本机配置里登记的外部程序，给这台机器多报一个环境，见第 5.7 节 |
| 看板 | `Board` | 看板 | 插件环境里的列，会话就是卡片，见第 5.7 节 |
| 队伍 | `team`、`SessionRole` | Keeper、Leader、Worker | agent 开 agent：Keeper 开 Leader，Leader 开 Worker，见第 5.8 节 |
| 简报 | `Brief` | 简报 | 一件事的目标、现在、结果、要你定的，见第 5.8 节 |
| 首页位置 | `Attention` | 等你、新进展…… | hub 算的「这个会话该放首页哪」，见第 6.3 节 |

## 4. 整体结构

```
 iPhone / iPad          Android（Z Fold）          Telegram
 SwiftUI                WebView                    （bot 跑在 hub 里）
     │ WSS                  │ WSS                       │ 长轮询，不开入站端口
     └──────────┬───────────┘                           │
                ▼                                       ▼
   ┌──────────────────────────── firelink（hub）───────────────────────────┐
   │ 配对和 token │ 会话索引、统一状态 │ 对话折叠 │ 交互队列（先答者生效） │
   │ 推送决策：FCM / APNs / Telegram │ SQLite                               │
   └──────────────────────────────┬────────────────────────────────────────┘
                                  │ WSS（daemon 主动连出）
       ┌──────────────────────────┼──────────────────────────┐
 [macOS: bonfire]          [Linux VPS: bonfire]       [Windows: bonfire] ── wsl.exe stdio ── [WSL: bonfire env]
   ├ herdr 适配器：本机 socket
   ├ agent 适配器：Claude / Codex / Pi / Agy
   │   ├ 启动：只给这个进程注入 hook
   │   ├ 对话记录：增量读取，规范化成条目
   │   └ 读屏：对话框、草稿、正在写的回答
   └ 本机 socket ◄── bonfire hook（agent 调用的 hook 进程）
```

- Telegram 那一路是 M3 的设计，还没做（第 10 节）。
- 图上没画的：两个 hub 可以串联，汇聚 hub 主动连远端 hub 的 `/v1/hublink`，远端 hub 的电脑出现在汇聚 hub 的客户端里（第 11.2 节）。
- 也没画插件：daemon 拉起本机配置里的插件，插件像 WSL 的环境 daemon 一样在 stdio 上报一个环境（第 5.7 节）。

## 5. 分层

| 层 | 在哪 | 负责 | 不负责 |
| --- | --- | --- | --- |
| 连接层 | 各处 | 信封、握手、能力协商、订阅、续传、保活（`protocol.md`） | 业务含义 |
| 宿主层 | daemon | 窗格列表和事件、读屏、写入、终端流、开新窗格；插件的环境转给插件（第 5.7 节） | agent 的语义 |
| Agent 层 | daemon | 启动参数和 hook 注入、认出会话、读对话记录、解析屏幕；把回答变成 hook 输出或按键 | 跨机器的事 |
| 状态层 | hub | 统一状态、首页位置和归档、简报、轮次折叠、交互队列（含队伍里谁先答）、推送、多端已读、配对、看板的列 | 读屏、按键 |
| 客户端层 | App、Telegram | 画界面、本地缓存、注册推送 | 业务逻辑 |

### 5.1 宿主层

接口示意，不是最终代码。真的接口是 `internal/daemon/host.go` 的 `Host`（队伍用的布局操作另在 `layout.go` 的 `LayoutHost`），终端流是 `internal/host/herdr/terminal.go` 起的子进程：

```go
type Host interface {
    Info(ctx context.Context) (HostInfo, error)            // kind, version, capabilities
    Snapshot(ctx context.Context) (HostSnapshot, error)    // workspaces, tabs, panes, detected agents
    Events(ctx context.Context) (<-chan HostEvent, error)  // pane / agent / layout / focus changes
    Read(ctx context.Context, p PaneRef, o ReadOpts) (Screen, error) // visible|recent, text|ansi
    Send(ctx context.Context, p PaneRef, in Input) error   // text and keys
    Launch(ctx context.Context, s LaunchSpec) (PaneRef, error) // argv, cwd, env, workspace
    Close(ctx context.Context, p PaneRef) error
    Observe(ctx context.Context, p PaneRef) (FrameStream, error)  // mirror, never resizes
    Control(ctx context.Context, p PaneRef, size Size, takeover bool) (ControlStream, error)
    Process(ctx context.Context, p PaneRef) (ProcInfo, error)     // pid etc., for identity checks
}
```

herdr 适配器的具体做法见第 5.2 节。

### 5.2 herdr 适配器

以 herdr 0.9.5（API 协议 22）为准。macOS 上的用法已经实测过；Windows 上的 0.9.4-preview 也实测过（2026-10-30），用法相同，差别见第 12.1 节。

| 能力 | herdr 的做法 |
| --- | --- |
| 连接 | macOS、Linux：本机 socket `~/.config/herdr/herdr.sock`（有 `XDG_CONFIG_HOME` 或 `HERDR_SOCKET_PATH` 时以它们为准）。<br>Windows：命名管道，名字是 `\\.\pipe\` 加上 socket 文件的完整路径，比如 `\\.\pipe\C:\Users\me\AppData\Roaming\herdr\herdr.sock`；命名 session 的路径里多一层 `sessions\<名字>`。那个文件本身只是标记。<br>每行一个 JSON。除了订阅和等待，一个连接只发一个请求。没有认证，只靠文件或管道的权限 |
| 版本 | `ping` 返回版本号、协议号和能力列表 |
| 快照 | `session.snapshot` 一次拿到 workspace、tab、窗格和 agent |
| 事件 | `events.subscribe`。<br>生命周期事件可以全局订阅；agent 状态变化要按窗格逐个订阅，窗格集合变了就要重新订阅。<br>事件没有序号，不能续传；跟不上时 herdr 发 `events_lost` 然后断开 |
| agent 状态 | `idle`、`working`、`blocked`、`done`、`unknown`。<br>herdr 靠读屏判断，规则每 30 分钟从官网更新一次。Pi 这类有集成的 agent 由集成直接报状态 |
| agent 会话 id | 窗格信息里的 `agent_session`。需要用户装了 herdr 对这个 agent 的集成；各适配器查找会话的办法见第 5.3 节 |
| 读屏 | `pane.read`：`visible` 或 `recent`，`text` 或 `ansi`，最多 1000 行，不给光标位置 |
| 写入 | 发消息用 `agent.prompt`：自带括号粘贴和回车，agent 处于 blocked 时会拒绝。<br>按键用 `pane.send_keys`，其它文本用 `pane.send_input`。<br>`pane.send_input` 不会自动按回车，要显式带 `keys: ["Enter"]`；命令行的 `herdr pane run` 才会自动加 |
| 开新会话 | 1. 取快照，按名字找 workspace（名字是 `StartSession.workspace`，空就用目录名）。找到就在里面 `tab.create`，找不到就 `workspace.create`，都带 `focus: false`、`cwd`、`env`；<br>2. 等 300 毫秒，让 shell 准备好；<br>3. `pane.send_input` 输入启动命令（启动配置里写的那条），带回车键；<br>4. 每隔一会儿读屏，看到空的输入框才算 agent 就绪，最多等 30 分钟（`Actions.firstPrompt`）。不用 `agent.wait`。<br>队伍的 Keeper、Leader、Worker 另开页签或分屏（第 5.8 节）。<br>agent 退出后窗格回到 shell，和用户自己在 herdr 里开的一样 |
| 终端流 | 只有命令行能用：`herdr terminal session observe` / `control`。每个被看的窗格起一个子进程，输出每行一个 JSON 帧 |
| 进程信息 | `pane.process_info` 返回进程号等，用来做身份检查 |

**事件的用法**：

1. 先订阅，再取快照；
2. 事件只当作「该重新读了」的信号；
3. 另外每 10 秒兜底取一次快照。

daemon 按会话记录最后一次进展。herdr 的宿主状态改变或读到新对话条目时更新计时。工作中的窗格安静满一分钟后，每分钟最多读一次可见屏幕，过滤转圈和计数后比较内容。无界面运行时在一轮里收到 runner 事件就更新计时。等待用户或 Leader 答卡期间暂停计时，最后一张卡关闭时重新起算。停滞档位改变时随会话状态上报，阈值和退避见 `protocol.md` 第 5.10 节。

原生 daemon 启动时在后台检查 herdr。原生和 WSL 环境新建或恢复会话时也检查。herdr 没响应时，同一环境的请求共用一次启动，最多等约 15 秒。实际启动失败才退避，安装或版本问题会在下一次请求时重查。之后仅在快照里发现 herdr 停了时，上报状态。

daemon 启动 `herdr server` 后，终端里的 herdr 可以接入同一个服务。服务和 daemon 的生命周期独立。各平台的启动方式和关闭自动启动的配置见 `deploy.md` 第 2.4 节。

**终端流的注意事项**：

- 观察流要按窗格的实际尺寸开，窗格尺寸变了就重开。
- 子进程的输出要及时读走，herdr 30 秒写不出去就会断开这个观察者。
- 接管（`control`）会把窗格改成接管方的尺寸，并且锁住电脑上的调整。放开、关掉 stdin 或者进程退出都会结束接管，但窗格要等有 herdr 客户端连着、重新画屏时才恢复原来的尺寸（Windows 上实测）。
- 接管时回车要发 `\r`；`\n` 在 shell 里只是换行续写。
- 接管被占着时，第二个接管者收到 `terminal.closed`（原因是「already has an attached client」）后以 0 退出。所以成败要看 `terminal.closed` 里的原因，不能看退出码。
- 窗格没有变化时，观察流不会再写东西，读的一方关掉管道它也发现不了。所以不要的观察者要主动杀掉。

**其它注意事项**：

- **一律显式带窗格 id**：可选参数里的窗格 id 不填时，herdr 会默认用当前聚焦的窗格；不认识的参数也会被静默忽略。所以每个请求都要显式带窗格 id，并用测试守住参数名。
- **不移动电脑上的焦点**：不调 `pane.focus`、`agent.focus`。例外只有用户自己要的两种：App 里点了「回到电脑」，电脑上运行 `bonfire warp`（第 8.6 节）。
- **herdr 冷重启会丢掉 hook**：
  - herdr 进程整个退出再启动后（比如升级 herdr、重启电脑），会自动把原来窗格里的 agent 恢复起来。
  - 按 herdr 源码，恢复 Claude 的命令固定是 `claude --resume <会话 id>`，原来的启动参数都不会带上：既没有我们的 `--settings`，也没有 `--dangerously-skip-permissions`。
  - 所以这类会话从此按「收编」处理：没有 hook，交互靠读屏和按键。daemon 在会话摘要里报 `hooks_attached = false`；App 里的提示还没做。
  - herdr 允许 agent 上报自己的恢复命令，但前提是由上报方接管这个窗格的生命周期，herdr 也就不再读屏判断它的状态。代价太大，不用。
  - 补救办法（还没做）：App 里给这类会话一个「重新挂上」按钮。用户点了以后，daemon 等会话空闲，先退出 agent，再在同一个窗格里用原来的启动配置加上恢复参数（Claude 是 `--resume <会话 id>`）重新启动。对话不会丢，hook 和原来的启动参数都回来了。只在用户点了以后做，不自动做。
  - 也可以给 herdr 上游提需求：恢复时保留原来的启动参数。
- **最低支持 0.9.2**：0.8.x 订阅时会把历史事件全部重放一遍，也没有 `events_lost`。
- **连上立刻写请求**：连接建立后隔 1 毫秒以上才写请求，会多等约 100 毫秒（上游的已知问题，macOS 和 Windows 都有）。请求先序列化好，连上就写。
- **对着 shell 只发文本和回车**：agent 开过 kitty 键盘协议、退出以后，herdr 还会按这个协议编码按键。这时往 shell 发 `ctrl+l` 之类带修饰键的按键，会变成乱码字符打进命令行（Codex 退出后实测）。

### 5.3 Agent 层

接口示意。真的接口是 `internal/agent/agent.go` 的 `Adapter`，各家多出来的能力（排队、重来、后台任务、设置……）是另外的可选接口：

```go
type Adapter interface {
    Kind() Kind
    Caps() Caps
    Detect(p PaneProc) bool
    // Build argv/env for a Bonfire-launched process, including per-process hook config.
    Launch(r LaunchReq) (LaunchSpec, error)
    // Map a live pane to the agent's own session id; must verify the pane identity.
    Identify(ctx context.Context, p PaneProc) (SessionRef, error)
    // Incremental, position-based transcript reader producing normalized Items.
    Transcript(ref SessionRef) TranscriptReader
    // Hook bridge. passthrough=true means print nothing and let the TUI decide.
    DecodeHook(raw []byte) (HookEvent, error)
    EncodeResolution(ev HookEvent, r Resolution) (out []byte, passthrough bool, err error)
    // Screen: idle | working | dialog{options, rev} | draft{text}
    ParseScreen(s Screen) ScreenState
    DialogKeys(s ScreenState, optionKey string) ([]Key, error)
    PromptKeys(text string) []Key
    InterruptKeys() []Key
}
```

三种 agent 的差别。Claude Code 2.1.308、Codex 0.165.0、Pi 1.4.0 在 2026-10-30 实测过，标「待验证」的还没有实测：

| | Claude Code | Codex | Pi |
| --- | --- | --- | --- |
| 只给一个进程注入 hook | `--settings <文件或 JSON>`，直接传 JSON 也行，会和用户自己的 hook 合并 | **第一版不注入**，原因见下面的要点 | 可以用 `-e <扩展文件>`（不要用 `-ne`，会关掉用户自己的扩展）。**第一版不加载**，原因见下面的要点 |
| 启动时指定会话 id | `--session-id` | 不能。有 hook 的话从 SessionStart 拿；第一版没有 hook，先用临时 id，对话记录出现后改名（第 6.1 节） | `--session-id` |
| 权限：允许、拒绝 | PermissionRequest hook | 读屏和按键 | Pi 本身没有权限确认；用户装的拦截扩展弹的框，靠读屏和按键答 |
| 权限：本会话总是允许 | 能（`updatedPermissions` 里加规则） | 按对话框里对应的选项 | — |
| 回答提问 | 能（PreToolUse 匹配 AskUserQuestion，用 `updatedInput.answers` 作答，预览和备注放在 `updatedInput.annotations`） | 不能，靠按键 | 没有内置的提问工具 |
| 计划审批 | 能（ExitPlanMode 走 PermissionRequest，批准时带 `setMode`） | 不能，靠按键 | — |
| 远程等回答时，终端对话框还在不在 | 权限和计划审批：**在**，两边同时等，先答者生效。<br>提问：**不在**，终端只显示「running PreToolUse hook」 | 没有 hook，对话框一直在终端里 | 第一版没有扩展，对话框一直在终端里。以后加扩展的话，扩展能弹原生对话框的同时等远程回答（实测可行），远程先答时用 `AbortSignal` 收起对话框 |
| 一轮结束的标志 | `system/turn_duration`、`stop_reason: end_turn` | `event_msg` 的 `task_complete` | 对话记录里 assistant 消息的 `stopReason` 不是 `toolUse`。被打断记成 `error`，错误信息带 "aborted"（1.4.0） |
| 对话记录 | `~/.claude/projects/<目录>/<会话 id>.jsonl`，子 agent 在同名目录下 | `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`，轮次明确 | `~/.pi/agent/sessions/--<目录>--/<时间>_<会话 id>.jsonl`，第一条消息时才创建。树形结构：只报当前分支（最后一条往上到根），用户切换分支时从头重报 |
| 谁答的 | 对话记录里的 `permissionDecision.source`：`hook` 是 hook 答的，`user_temporary` 是电脑上答的 | | |
| 认出用户自己开的会话 | 窗格的进程号对应 `~/.claude/sessions/<pid>.json`，里面有会话 id，`/clear` 后会更新 | 默认按 herdr 提示、启动参数、目录里的最新记录识别。配置线程 ID 页脚后，只用页脚核实归属（见下文） | herdr 的 Pi 集成报的会话，目录对得上才用；否则找窗格目录里、进程启动后写过的最新会话文件，跳过 Bonfire 在别的窗格里启动的会话（它们的 id 记在 `~/.bonfire/launched-panes.json`，daemon 重启也不丢）；第一条消息前用临时 id。Pi 会改掉进程名，命令行参数看不到 |

Antigravity CLI（`agy`）通过 herdr 的 `antigravity-cli` 集成报告状态和会话。无界面 `agy acp` 的路径见第 5.9 节。

| | Antigravity CLI 1.5.20 |
| --- | --- |
| 会话身份 | 核对窗格的前台 agy 进程和 `herdr:antigravity_cli` 报的会话 UUID。上报前用窗格临时 id。没有集成时也不按目录猜历史。 |
| 对话记录 | `~/.gemini/antigravity-cli/brain/<id>/.system_generated/logs/transcript_full.jsonl`。按行增量读用户消息、回答、思考、工具调用和结果。普通回答写完算一轮结束。中断的实测记录只有用户消息，实时状态由 herdr 报告。 |
| 启动和恢复 | 新会话让 agy 分配 id。恢复用 `agy --conversation <id>`。模型、强度和模式通过启动参数指定。 |
| 终端操作 | 用上下边框和光标颜色确认单行输入框。按面板标题和按键提示识别提问及审批，目录信任走通用对话框卡片。默认和自定义状态栏都按位置识别。遇到选择器、帮助菜单或无法确认输入框时拒绝发送；没认出画面时用户可按第 8.5 节确认「仍然发送」。Esc 中断，`/exit` 退出。 |

单条 Agy 对话记录超过 8 MiB 时，读到换行后用一条「有一条对话记录超过大小上限，已跳过。」替代，随后继续读取。提示的 `source` 用该行起始字节位置生成。按 `source` 重读时返回同一条提示。

Agy 的原生对话记录用 `GENERIC` 条目记工具结果，没有调用编号。适配器为调用生成编号，按顺序把紧随其后的结果挂到这些调用上。

几个要点：

- **Claude Code 的信任对话框**：目录还没被信任时，Claude 不会运行任何设置文件里的 hook。所以 Bonfire 启动的 Claude 碰到信任对话框，要先把它作为一个 `dialog` 交互交给用户，答完 hook 才生效。
- **Claude Code 的 hook 不会被收回**：权限或计划在电脑上答了以后，Claude 照常往下走，但**不会结束**还在等的 hook 进程。daemon 要自己发现「已经在电脑上答了」，再让 hook 不带输出退出。判断依据（任一即可）：
  - 对话记录里出现这次工具调用的结果；
  - herdr 报的状态离开 `blocked`；
  - 读屏发现对话框没了。

  在电脑上按 Esc 时，Claude 会给 hook 发 SIGTERM，daemon 看到 hook 的连接断了就撤销卡片。
- **Codex 第一版不注入 hook**：
  - 只给一个进程加 hook 的办法有两个：`-c` 参数，或者 `-p` 加载单独的 profile 文件。这两个都会让 Codex 放弃共享的后台服务，改成「嵌入模式」。
  - 在 Codex 0.165.0 上，嵌入模式下它的命令工具一直超时（`timed out negotiating with the code-mode host`），什么命令都跑不了。不带这些参数的普通 Codex 一切正常。
  - 另外，注入的 hook 第一次要用户在 Codex 里点信任：`-c` 的信任记在用户的全局配置里，profile 的信任记在 profile 文件里；之后只要 hook 的命令不变就不用再点。
  - 所以第一版 Codex 和收编的会话一样：读对话记录看内容，读屏和按键回答对话框。Codex 修好嵌入模式以后，再改用 profile 注入 hook。0.166 在开发机上还是一样（2026-11-01，第 17 节第 11 条）；长期也可以改走 Codex 的 app-server（`ui-research.md` R12）。
  - 反正 Codex 的 hook 本来也只能答「允许 / 拒绝」，提问和计划都答不了，第一版少的东西不多。
  - 读屏认出来的审批、Plan 模式的提问做成权限卡、提问卡；Codex 问了接着干的异步提问从对话记录认，回答作为一条消息发（2026-11-03，`protocol.md` 第 7.3 节）。
- **Codex 默认模式**下，共享 app-server 可能让同目录多个窗格反复报告不同 ID。daemon 保留有归属冲突的对话，暂停写入，并等待唯一归属稳定。消失的 ID 按第 11.2 节的宽限规则保留。也可开启线程 ID 页脚核验归属。
- **Codex 页脚模式**在 `[tui]` 设置 `status_line = ["thread-id"]`。修改后请重启已打开的 Codex。只认实时页脚的完整 ID，失配时暂停写入。滚动时读实时尾部，已核实的窗格仍可回答同一个审批。
- **Codex 的对话记录**：`event_msg` 里的 `task_started`、`task_complete`、`turn_aborted` 标出每一轮，`item_completed` 是界面上显示的内容（用户消息、回答、命令、MCP 调用、网页搜索、看图）。`response_item` 是模型层的重复内容，不读。对话记录放在会话开始那天的目录里，会话可能连着跑好几天。
  - 不能用 `-c notify=…`：它会替换掉用户自己的 notify 配置。
- **hook 出错时不要拒绝**：Claude 的 PermissionRequest hook 不要设 `onFailure: block`，否则 hook 一失败就变成「拒绝」，违反原则 3。
- **Pi 第一版不加载 Bonfire 扩展**（2026-10-31 定）：Pi 自己没有权限确认和提问工具，对话框都是用户装的其它扩展弹的，Bonfire 的扩展拦不到它们。所以和 Codex 一样，靠读屏和按键回答。
  - 扩展弹对话框时，herdr 报的状态还是 `idle` 或 `done`，不会变成 `blocked`。所以 Pi 的窗格不管什么状态都要读屏找对话框（每秒一次）。
  - Pi 会把进程名改成 `pi`，命令行参数看不到，`--session-id` 读不出来。Bonfire 启动的会话由 daemon 记住「哪个窗格是用哪个 id 启动的」，会话文件出现前就用这个 id。这份记录存在 `~/.bonfire/launched-panes.json`，daemon 重启也不丢（2026-11-01 起）；没有记录的窗格先用临时 id，第一条消息后改名。
  - 以后要加扩展，原则不变：只做观察和对话框代答，不注册新工具，也不往用户的对话记录里写东西。
- **bypass 模式**：用 `--dangerously-skip-permissions` 启动时，普通工具不会触发权限确认，需要人处理的主要是提问（AskUserQuestion）和计划审批（ExitPlanMode）。所以这两种交互是第一优先，权限确认照样支持。

### 5.4 hub 内部

- **存储**：SQLite（WAL 模式），用纯 Go 驱动，方便交叉编译。表有（`internal/hub/store.go`）：
  - `meta`：键值对，放 `hub_id`、hub 的名字、全局 `rev`、首页规则（`attention_rules`）这些；
  - 设备和 token（只存哈希）、一次性配对码。hublink 的 token 和码另带授权范围（`scope`）；
  - fleet 对象：机器、环境、会话、交互、人设图的说明，每个带最后一次变化的 `rev`；删掉的留墓碑，给还在追赶的客户端；
  - `changes` 与对象在同一事务写入，按序号保留最近 1 万行。`fleet_marks` 记录各位置的随机标识，连同最老一行之前的起点一起保留。恢复备份后即使复用序号也能识别分叉。
  - 项目、目录 key 和任务有各自的表。项目和任务与 fleet 对象同一事务写入。流水和沉淀单独查询，沉淀保留旧版本。转交在 hub 里持久化（`ledger.md` 第 4、6 节）；
  - 旧库启动时先用 `VACUUM INTO` 备份。每个旧项目保留一个根。已按位置拆分的库先撤回第一版，再选根。两步在同一事务中完成。原身份、数据归属和 fleet 修订一起提交（`ledger.md` 第 2.6 节）。
  - 撤回时先停掉使用这个数据目录的 `firelink serve`，再用同一份配置运行 `firelink projects unsplit`。命令和服务共用数据目录锁。第二版撤回后，重启会保留撤回状态和备份。
  - 条目、轮，和每个会话的副本读到对话记录的哪里；
  - 推送设备和偏好、iPhone 实时活动的 token；
  - 人设图本身，每个模型家族一张（`persona_images`，`protocol.md` 第 5.3 节）；
  - 串联的链路和它们的状态（第 11.2 节）。
  - 已读时间存在会话摘要里（`seen_at_ms`），不单独建表。审计表还没做。
- **文件**：发给 agent 的图、对话里的图和仓库头像的副本，放在数据目录的 `blobs/` 下。默认上限 2 GB，7 天没人取就删。
- **条目副本**：hub 存一份条目，机器离线时手机上也能看历史。这就是「存档点」。
  - 计划是保留最近 30 天有更新的会话，更早的只留摘要，条目要看时再找 daemon 取。还没做：现在条目一直留着。
  - 例外：daemon（多是插件）在会话列表里报 `forget`，说这个会话彻底没了，hub 连同它的条目一起删掉（`internal/hub/daemons.go` 的 `forgetLocked`）。
  - 源头永远是机器上的对话记录。hub 的副本坏了，可以从 daemon 重建。
- **内部事件总线**：App 的连接、串联来的链路（远端 hub 那头）都是总线的订阅者，看到的是同一份状态。M3 的 Telegram 也会是。
- **首页位置和归档**（`internal/hub/attention.go`）：hub 给每个会话算 `attention`（第 6.3 节），按首页规则自动归档：看过、空闲满 24 小时的（默认），简报里算测试、闲聊的结束了就归档。有新的一轮就回来。规则存在 `meta` 里，owner 在 App 的「首页规则」里改（`AttentionRules`）。
- **简报**：每个会话一份（`SessionSummary.brief`，`protocol.md` 第 5.7 节）。Keeper、Leader 用 `bonfire team brief` 自己写；没写的，daemon 每轮结束用电脑上的 Claude 写一句（`internal/daemon/digest.go`，每小时最多 60 次；电脑上找不到 Claude、或本机配置 `[digest] enabled = false` 时不写），hub 放到这一轮上（`Turn.digest`），也拿来填简报。agent 自己写的不会被盖掉。

### 5.5 客户端

桌面端复用 Web 界面，按 Firelink 分空间。Electron 外壳、凭据和本机服务的设计见 [桌面端设计](desktop.md)。

Android 外壳也复用 Web 界面。Kotlin 保管凭据、代理当前空间的连接，并负责推送、常驻通知、更新、媒体和系统操作。
端口预览在独立的原生 WebView 打开，隧道共用当前空间的连接。
React 提供布局 H、配对和设置。见 [Android 外壳](android.md)。

- **缓存和重连**。Web 在页面内存中保留 fleet，Apple 把游标和快照一起存盘。协商 `fleet_resume` 后按变更序号补发，超过 256 行或 256 KiB 就用快照替换。缺帧时从上次成功位置重订。对话按各自的历史和条目序号续传（`protocol.md` 第 5、6.2 节）。
- **终端**：herdr 的观察流只用到少数几种 VT 序列：光标定位、清屏、SGR、光标显隐、同步输出、OSC 8 超链接。两端各写一个小的网格解析器就够了，不需要完整的终端仿真器。
- **输入**：
  - 用原生输入框，中文组字完成后整串发送。
  - 终端快捷键栏里的修饰键：单击按住一次，双击锁定。
- **宽屏**：折叠屏按窗口宽度自己决定分几栏（第 5.6 节）；iPad 在常规宽度用布局 H 的侧栏和 `NavigationSplitView`，紧凑宽度用手机横带（`layout.md` 第 12.3 节）。
- **颜色**：统一状态的颜色固定，不跟主题变（第 6.3 节）。
- **界面语言**：各端保持共同的核心体验。iOS 沿用 SwiftUI，Android 外壳共享 React 界面并接入 Android 系统交互。

**两边一样的（核心体验）：**

- 项目按当前 hub 的 `project_id` 分组。项目页先是 Keeper，再是在跑的 Leader、独行的会话，最后折起的「已完成 N 个」（熄火的 Leader、归档的、结束的）。
- 当前空间的电脑详情和管理区放运维的东西：电脑的就绪清单（`SetupCheck`）、「添加电脑」「添加设备」（`CreateInvite`）、插件环境的看板。hub 在界面上叫 Firelink，显示它自己配置的名字。
- 会话页是轮次，下面是输入框；卡片在会话页里能完整回答。Leader 的会话页多一块「队伍」。
- 第一次打开、还没配对时是一页引导（iOS `Onboarding.swift`，Android 外壳共享 `PairForm`）。
- 会话能改名（`SetSessionTitle`）、静音、归档、换头像；iOS「管理」里有「Agents 规则」（`AttentionRules`）。
- 插件环境做不了的按钮按环境的 `caps` 藏掉（第 5.7 节）。
- 状态：红、琥珀、绿、灰只表示状态，别的含义不借用它们。每种状态三个颜色：点、小字（在白底上够清楚）、浅底。界面上的字是「等你、工作中、新进展、已看、未运行」（iOS `Format.swift` 的 `stateLabel`）。
- 列表：会话行左边是头像（`layout.md` 第 5 节），项目的头像是仓库的图（`protocol.md` 第 5.4 节），没有就是文件夹。
- 对话：你的话是气泡，agent 的回答不加框；中间一行灰字「工具 5 · 思考 1 · 4 分 17 秒 ›」，点开列出步骤。
- 输入：发送键没字时变淡；agent 在干活、输入框是空的时变成红色的停止键。
- 动效的原则：只有「需要你」的点会自己动；列表重新排序时行平滑移动，数字变化时滚动；回答、发送成功时轻震一下，失败时换一种震动。
- 火光橙只用在 App 自己的标志上。

**原 Android Compose 界面（迁移前）：**

- 颜色：暖灰的页面，白色圆角卡片；能点的东西用墨黑（深色模式里是近白）。
- 尺寸：间距走 4 dp 网格；圆角五档：标签 6、控件 10、卡片 14、气泡 20、面板 22。
- 字：层次主要靠字重和灰度。分组标题比行标题小，粗、灰；代码、路径、id 用等宽字。
- 列表：一组一张卡片（「现在」按上面那几组、「项目」按置顶 / 最近 / 全部、「电脑」按 hub），标题在卡片外面；行的左边是头像（`layout.md` 第 5 节），行与行之间的细线从文字那一列开始。正文最宽 760 dp。
- 导航（2026-11-03，`layout.md` 第 8 节）：窄屏底部 `NavigationBar`；展开的内屏 `NavigationRail`，下面是置顶的项目；更宽时常驻侧栏。
- 动效：
  - 两种节奏：状态变化快（250 ms），布局变化缓（300 ms）。
  - 「需要你」的点每秒向外扩一圈，渐隐；「工作中」的点带一圈静止的光环。
  - 手机上进出会话左右滑，展开时右栏换会话淡入淡出。
  - 不给列表里的行加入场动画（滚动时会反复播放）。

**iOS / iPadOS（SwiftUI，iOS 26 起）：**

- 系统的导航栏和大标题；工具栏按钮、输入框用 Liquid Glass。
- 调试版和发行版都用布局 H：iPhone 使用「侧栏 | Fire Keeper | Agents」横带和导航栈，iPad 常规宽度使用侧栏与详情（`layout.md` 第 12.3 节）。
- 列表用系统的分组列表；会话行右滑「标为看过」，左滑归档、静音，长按出菜单（`SessionActions.swift`）；下拉刷新重连。
- 配对、通知设置用弹层（sheet），里面是系统的表单。欢迎页（`features.md` 第 3.11 节）是一个全高的弹层，下拉关掉就是取消；「跟 Keeper 说」也是弹层（`KeeperSheet.swift`）。
- 颜色用系统的语义色，深色模式、高对比度跟系统走；只有状态色是自己的。
- 动效用系统的：弹簧动画、SF Symbols 的效果（「需要你」的点用 breathe，发送键和停止键用 replace 切换）、数字滚动、`sensoryFeedback` 震动。

### 5.6 折叠屏（Android）

Android 外壳按 WebView 宽度切换布局，外屏和 816 px 的展开内屏都走布局 H。窗口变化时保留导航状态。下文记录迁移前的 Compose 布局。

M1 做完后按用户的反馈收窄了（2026-10-31）：展开时只看会话，终端要看时再点开。折叠屏有三种形态：

| 形态 | 用法 | 界面 |
| --- | --- | --- |
| 合上，用外屏 | **遥控器**：快速处理「等你」 | 外屏就是一块普通手机屏幕，用单栏布局，底部是三个标签。打开 App 先看到「现在」（第 5.5 节：Keeper、等你、在跑的 Leader、新进展、独行）；电脑的状态在「电脑」标签里。按钮做大，单手就能允许、拒绝、选选项、批准计划 |
| 展开，用内屏 | **大屏** | 竖着横着都一样：最左边一条窄栏是三个标签和置顶的项目；「现在」换成项目树（项目 → Keeper → 在跑的 Leader），别的标签是列表（项目页、电脑页也在这一栏里往里推）；右边是选中的会话，够宽（640 dp 起）时会话右边再放简报和队伍（`layout.md` 第 11.5 节）。不自动摆出终端；会话页上点「终端」，终端在会话那一栏里打开 |
| 半折，像小笔记本那样立着 | **迷你终端** | 只在已经打开了终端时生效：终端挪到上半屏（接管时尺寸按上半屏算），下半屏是输入框和快捷键栏（Esc、Tab、方向键、Ctrl、Shift+Tab 切换模式……） |

另外两个想法：

- **监控墙**：展开时切到宫格视图，每格一个正在跑的 agent。2026-11-05 做成了指挥台的瓦片墙（`layout.md` 第 10 节），用户看了不要，2026-11-06 两个 App 都拿掉了（`layout.md` 第 11 节），改成上面的简报卡。不再做。
- **形态之间无缝衔接**（M1 做了，`m1.md` 第 6 步）：
  - 在外屏点开一张卡片，再展开手机，内屏直接停在那个会话、那张卡片上。
  - 合上时，外屏回到「现在」。
  - 打开着终端时半折，终端挪到上半屏；放平后回到原来的样子。

做法：

- 用 Jetpack WindowManager 的 `FoldingFeature` 判断铰链状态（展开或半折）和方向，用窗口宽度决定分几栏，不写死机型。
- 半折时，内容要避开铰链所在的区域。
- 外屏和内屏是同一个 App，只是窗口宽度不同，靠同一套宽度分档切换布局。

### 5.7 插件

2026-11-04 定，同一天做了第一步（环境）。用户的话：「Bonfire 尽量简单，收束，开放，插件逻辑就放在插件上」。

- **是什么**：电脑从本机配置的 Git 或目录源安装插件。清单声明扩展点。P1a 接好环境和给无界面 agent 的 MCP 工具，见 `plugins.md`。
  - 第一个用处：把一个 agent 平台的对话接进来。这类插件放在各自的仓库里，不进这个仓库。
  - 仓库里的示例：`examples/echo-plugin`。会话把你说的话原样说回来；以问号结尾的话会弹一张提问卡；还带一块看板。
- **怎么说话**：和 WSL 的环境 daemon 一样（第 12.2 节）。
  - 环境插件在 stdin、stdout 上传信封，每帧前加 4 字节长度。旧配置的 stderr 收进 daemon 日志，清单插件的 stderr 丢弃，避免带入凭据。
  - 握手、上报、请求都和机器连接一样。插件要遵守的见 `protocol.md` 第 11.11 节。
  - 别的仓库里的插件 import 不了这个仓库的 `internal` 包，要从 `proto/bonfire/v1` 自己生成代码。
- **安装**：`[[plugin_sources]]` 只在电脑配置。Git 用本机凭据，缓存放在 `~/.bonfire/plugin-sources/<源>`。安装需要确认。升级只从原来的源取，新增权限或扩大 MCP 角色时重新确认。已批准的版本和清单哈希记在 `~/.bonfire/plugins/<id>/installed.json`，切换时一次替换记录。
- **远程管理**：owner 通过 hub 请求直连 daemon 管理这些来源、安装和设置。hub 保存审计，按电脑在内存保留目录。daemon 校验来源、包和确认令牌后才切换版本。密钥由 daemon 存在本机。协议见 `protocol.md` 第 11.13 节。
- **旧环境插件配置**（`~/.bonfire/config.toml`，仍支持）：

  ```toml
  [[plugins]]
  name = "echo"                           # 小写字母、数字、横线，最多 32 个字；环境是 plugin:echo
  title = "Echo"                          # 没运行时显示的名字，可省
  command = ["/home/me/bin/echo-plugin"]  # 程序和参数，不经过 shell
  env = { ECHO_GREETING = "hi" }          # 加给它的环境变量，可省
  ```

  - 只能在本机配置里加，hub 加不了、改不了，和启动配置一样（第 7.1 节）。改了要重启 daemon。
  - 名字不合规矩、重名、没写命令的，跳过并记日志，不影响别的。
- **生命周期**：照 WSL 的规矩。
  - 连着 hub 才运行；断线时 daemon 直接结束它，不等它收尾，重连后再拉起。插件不用存游标，握手时 hub 给。
  - 它自己退出了：环境标成休眠，会话标成未运行，它的卡片关掉。正常退出等 2 分钟、出错等 1 分钟再拉起。
  - 旧插件的工作目录是 `~/.bonfire/plugins/<名字>/`。清单插件默认在已安装版本的目录运行，持久数据放在 `data/`。daemon 给两者设置 `BONFIRE_ENV_ID`、`BONFIRE_PLUGIN_DIR`，其中后者指向各自的持久目录。配置里的 `env` 盖不掉这两个值。
  - 等多久再拉起是下限：daemon 每 30 秒查一次（`remoteCheckEvery`），所以实际可能晚到 30 秒。
- **Bonfire 把关**（插件不可信）：
  - 插件只能报自己的环境。报别的环境的、不带环境的，一律丢掉。
  - 本机 `[policy]` 在转发前先查，规则和本机环境一样：关了新建会话、关了发消息（也管按键、排队、回退、停后台任务、换设置、压缩、结束会话、拖看板卡片；不管中断和回答卡片）、限定目录（新建会话带了目录才查）、关了端口转发。
  - hub 照常查设备角色（第 13.2 节）。
- **插件管**：数据从哪来、怎么翻译成会话和条目、操作怎么落地、它自己的登录凭据。
- **在 App 里**：这台电脑下多一个环境，会话按 hub 给的 `project_id` 分组（`layout.md` 第 3.2 节）。
  - 环境的 `caps` 说它能做什么：新建、发消息、中断、结束、终端（含按键、读屏）、设置、文件、命令、回到电脑、看板（`internal/protocol/caps.go`，`protocol.md` 第 11.11 节）。herdr 的环境不填，什么都能做。
  - 客户端按环境能力藏掉做不了的按钮：插件环境的 `caps` 空着就是只读；回答卡片不看 `caps`。真点到做不了的，插件回 `unsupported`。
- **不做**（收束）：
  - 插件不画自己的界面，不下发网页、脚本。App 只画 Bonfire 定义过的数据形状。
  - 不做插件市场、签名、自动更新。
- **Firelink 插件**：hub 根据本机存储启动 `host = "hub"` 的版本。每个进程使用受限文件权限和独立的 stdio 连接。生命周期独立于客户端请求；慢插件的事件队列满了就丢。通知走通用推送通道。agent 工具从本地会话令牌开始鉴权，写入前由 owner 确认。见 `plugins.md` 第 4 节、`protocol.md` 第 11.14 节。
- **MCP 工具**：无界面运行时新建或唤醒会话时按保存的角色挑选服务。Claude 读会话私有的配置文件，Codex 收到单个服务的覆盖项，Agy 和 Grok 用 ACP 的 `mcpServers`。本机启动器根据私有描述文件启动 MCP 子进程，密钥在启动子进程时从插件数据目录读取，只放进它的环境变量。缺配置或密钥的服务跳过。P1a 的 Pi 和 herdr 会话跳过 MCP 注入。
- **以后加能力**：插件在握手的 `capabilities` 里声明，Bonfire 定义新的数据形状、在两个 App 里画，插件往里填。

**看板**（能力名 `board`）：2026-11-04 预留，2026-11-06 定了形状，同一天做了后端（hub、daemon、`examples/echo-plugin`）和当时的两个 App。

- 给会话很多的 agent 平台用（一个 issue 一个会话）。用户 2026-11-04 说别的东西不太需要 issue 来管，所以只做这一种形状。
- 卡片就是会话，不另起一套数据：
  - 环境报列：`id`、名字、从左到右的顺序、是不是终点列、能不能拖进来、拖进来要不要先确认；
  - 每个会话报自己在哪一列（`board_column`）。标题、项目、分组、状态都用会话本来的。
- 操作只有一种：把卡片拖到另一列（`MoveCard`）。hub 查列、插件去改来源那边的状态，再重报会话。打开会话是 App 自己的事。
- 走同一条插件管道：插件在握手里声明 `board`，hub 存下来、随 fleet 推、串联照转。本机 `[policy]` 关了发消息时，拖卡片也不让。
- 首页和推送：带看板的环境里的会话不在首页列，iOS 在当前空间的「管理」列出看板；hub 照常算 `attention`。推送：卡片照推，「做完了」只在等你时推（`pushesTurnDone`）。
- iOS 在当前空间的「管理」和电脑详情的环境下提供看板入口。手机一列一页、左右滑，长按卡片「移到…」；iPad、展开的折叠屏多列并排（`layout.md` 第 6 节）。会话页标题下写列名，点了回看板。
- 刻意做窄：不做自定义字段、列内排序、在手机上编辑卡片、优先级和负责人这些卡片字段。宽了就成了用 JSON 重写界面。
- 细节见 `protocol.md` 第 11.11 节。

### 5.8 Agent 队伍

- owner 可用 `Finish` 完成单个 Worker、一个 Leader 的队伍或整个任务。先列出仍在工作的成员供确认。子会话先关，逐个保存应答和剩余名单。会话保留历史和 worktree，恢复时按原关系重开。
- Worker 的最后一份成功结果被直接上级读完 5 分钟后，hub 再检查空闲、输入、卡片和子会话。用户接管的 Worker 不自动关闭。具体约定见 [协议 5.12](protocol.md#512-用户开的-leader-和-worktree)。

2026-11-05 定。[编排](orchestration.md)第 1、2 步已合入，第 3 步在 `wt/orch-3` 实现。用户的话：「给 agent 去操作 Bonfire 对话的能力……我只需要关注管家 agent 和 leader agent，leader 下面的我就不管了，但是保留我进去看的能力。」「充分利用 herdr 的能力，让 agent 自己派发其他 agent，不要老是用 subagent。」

**命令和执行顺序**（[协议 2.5](protocol.md#25-命令回执和待办)）

- hub 在 `hub.db` 存命令回执、当前对象、变更和待办。已有库升级前先做完整备份。每次状态变更只提交一个事务。提交成功才通知订阅者。
- 每个会话只执行队首，其他会话可同时进行。执行器在事务外调用 daemon。重启时恢复启动中的占位，等相应电脑上线再处理。结果用 `result/<待办 id>` 回写，同一事务删除该待办。
- hub 在启动时和此后每小时清理一次，变更留最近 10,000 条，完成的回执留七天。待处理命令和未完成的待办不按年龄清理。daemon 满额时只淘汰超过 24 小时的已完成回执，hub 对已尝试的待办也只在这 24 小时内重投。
- 例如 Leader 开 Worker。第一笔事务记下启动请求。第二笔登记 Worker 和上级，同时放入首条任务。第三笔处理发送结果。重试原请求会拿到同一个 Worker。
- 客户端、队伍和 daemon 各自的请求编号作用域见协议。外部程序已经动过而回执没写完时，daemon 保留不确定结果，防止重打。

**三种角色**（`SessionSummary.role`）：

| 角色 | 界面上 | 一个项目里 | 干什么 |
| --- | --- | --- | --- |
| `keeper` | 「<项目名> Keeper」 | 通常 1 个常驻，目录迁移后可有多个 | 用户跟它说要做什么；它拆成事、开 Leader、汇总、回答 Leader 拿不准的 |
| `leader` | Leader | 每个任务 1–N 个 | 定计划、开 Worker、验收合并、写简报；做完「熄火」 |
| `worker` | Worker | 每个 Leader 0–N 个 | 干具体的活。是真的 agent 进程，不是 subagent |
| 空 | 独行 | 任意 | 用户开的普通会话 |

- 每个项目对应一台电脑、一个文件系统里的一个目录（同一文件系统上的环境算同一个地方，`ledger.md` 第 2.1.1 节）。`AskKeeper` 按项目 id 找 Keeper。两个同名项目各有自己的 Keeper。
- 队伍成员（Keeper、Leader、Worker）都在无界面运行时环境里跑（2026-12-07 用户定，`ledger.md` 第 2.9 节）：从终端里的 Keeper 派出的 Leader 也一样。没有运行时环境的电脑启动失败并说明怎么开。
- 同一个任务可以有多个 Leader。每个 Leader 管自己的 Worker。任务归属和队伍上下级分开记录，加入任务不会获得指挥其他 Leader 的权限。用户只看 Keeper 和 Leader；Worker 不上首页、不推送（卡片转到用户、或被用户接管以后例外），能从 Leader 的「队伍」点进去看、接管。
- owner 可以从开始页开 Leader，首条消息按用户消息显示。hub 把同一项目、同一电脑和文件系统上在跑的 Keeper 记为上级。没有 Keeper 时留空，以后开的 Keeper 也不接管。
- 用户直接指挥自己开的 Leader。它的求助、Worker 超时未答的卡片和第一档卡住都给用户。Keeper 的 `status` 标出这类 Leader，`wait` 不等它，`send`、`answer`、`stop` 由用户操作。
- 新开 Leader 或普通会话时可以请支持 `worktrees` 的运行时先建 worktree。会话结束后首页请用户选择保留或删除，不发推送（`protocol.md` 第 5.12 节）。
- 叫法：命令和协议用英文直白的词；界面用「等你」「求助」「队伍」「解散队伍」「独行」「熄火」（`layout.md` 第 11 节）。

**herdr 布局**（daemon 维护）：

| herdr | 对应 |
| --- | --- |
| 工作区 | 一个项目，名字就是项目名 |
| 页签 1 | Keeper，页签名「Keeper」 |
| 页签 2… | 每个 Leader 一个，页签名是事的短名（`task_title`，12 个字以内），按开的先后 |
| 页签里 | Leader 占左半；它的 Worker 在同一个页签里分屏，右边上下排，超过 4 个排两列；窗格标题是 Worker 的任务 |
| 熄火 | Worker 先结束；Leader 这一轮结束后 hub 再结束它（0.5 秒后先试一次，之后每 2 秒看一次，最多等 10 分钟，还在干活就不动它，`internal/hub/team_timers.go` 的 `end-idle`），Leader 的页签整个关掉；会话记录还在，App 里能看、能恢复 |

- 用 herdr 的 `tab.create`、`tab.move`（Keeper 保持在第 1 个）、`pane.split`、`pane.rename`、`layout.export` 和 `layout.set_split_ratio`（调比例）、`tab.close`。
- 不用 `layout.apply`：它是新建一个页签再关掉旧的，页签里正在跑的进程会没了。
- Worker 怎么摆（`internal/daemon/layout.go`）：
  - 第 1 个：Leader 窗格向右分；
  - 第 2–4 个：最后一个 Worker 向下分；
  - 再多：最大的那个 Worker（一样大取最早的）宽就向右分、窄就向下分，于是排成两列；
  - 每开一个、每结束一个（`EndSession` 带 `close_pane`）都重调一次比例：Leader 占一半，Worker 均分剩下的。
- 项目工作区按名字找（`StartSession.workspace`，空就用目录名），没有就新建；新建的工作区第 1 个页签直接改名。已经有工作区时，Keeper 新开页签「Keeper」再挪到第 1 个，Leader 的页签挪到 Keeper 和别的 Leader 后面。
- daemon 在 `~/.bonfire/team.json` 保存 `BONFIRE_LAUNCH` 与窗格的对应关系、页签布局、分屏锚点和每日启动次数。旧文件的角色和上级窗格仅用于读入布局，再写入时去掉旧字段。
  - hub 负责成员身份。无界面运行时上报 `DaemonSession.parent_session_id` 供核对。旧 daemon 的 `team_role`、`team_parent_pane` 不能授予角色或修改上级。
  - 窗格关了才删；`/clear`、原地恢复的窗格留着。刚开、取快照时还没有的窗格不删。
- 用户自己在这个工作区开的页签不动，排在 Leader 后面。
- 用户在电脑上切到那个页签、在窗格里打字就是接手；App 里那个会话显示电脑上有人在用（第 9.1 节）。

**agent 用的命令**：`bonfire team <子命令>`，走本机 socket 到 daemon（`protocol.md` 第 12.4 节），daemon 转成 `TeamRequest` 发给 hub（`protocol.md` 第 11.12 节），hub 做。

| 命令 | 做什么 |
| --- | --- |
| `spawn [--role leader\|worker] [--agent <启动配置>] [--machine <电脑>] [--dir <目录>] [--title <短名>] [--model …] [--effort …] [--mode <权限模式>] "<任务>"` | 开一个下级，返回会话 id。不写时：角色是自己的下一级，启动配置、目录跟自己一样，短名取任务第一行的前 12 个字 |
| `send <会话> "<话>"` | 给下级发话 |
| `status [会话…]` | 下级的简报、状态、开着的卡片。不带参数列直接的下级 |
| `wait [会话…] [--until done\|needs\|any] [--timeout 秒]` | 一直等到某个下级做完一轮或开了卡片，像等 subagent。默认 `any`、600 秒，最多 600 秒；超时回 `timed_out` |
| `result <会话> [结果 id]` | 读取直属 Worker 的完整结果并记为已读。省略结果 id 时取最近一次 |
| `answer <卡片> <回答…>` | 回答下级的卡片，回答的写法同 `bonfire answer` |
| `brief [--goal …] [--now …] [--ask …] [--outcome …]` | 写自己的简报 |
| `escalate "<问题>"`、`escalate --card <卡片>`，可加 `--file <文件>` | 求助交给上级。用户开的 Leader 和 Keeper 直接问用户。这一轮 `bonfire share` 和 `--file` 的文件跟着问题走，经 Keeper 转发时也带着 |
| `done ["<结果>"]` | Leader 熄火 |
| `stop <会话>` | 结束一个下级，连同它下面还在跑的 |

- 会话可以写 id、id 的开头或标题。默认打几行字，加 `--json` 打 hub 的原始回复。
- 队伍不经 hub 串联：开在串联来的电脑上、或者调用者在串联来的电脑上，hub 回 `unsupported`（`internal/hub/team_ops.go`）。

**用户用的命令**：`bonfire keeper [--machine <电脑>[/<环境>]] [--dir <目录>] <项目> "<话>"`（命令行客户端），和 App 里的「跟 Keeper 说」一样发 `AskKeeper`：

- 项目里有在跑的 Keeper，就把话发给它；带了电脑、环境时只认这台电脑、这个环境上的（App 总是带，`layout.md` 第 11.2 节）；
- 没有就用项目登记的电脑、环境和目录启动。项目有会话时沿用最近的启动配置（`internal/hub/team_requests.go` 的 `askKeeper`）；
- 没有启动配置时，daemon 用 Claude 的第一个，没有 Claude 就用列表里第一个（`Actions.StartSession`）。

**身份和权限**：

- 调用者是谁由 daemon 认：Bonfire 启动的进程带 `BONFIRE_LAUNCH`；用户在电脑上自己开的，按调用进程所在的 herdr 窗格（`HERDR_PANE_ID`）认。认不出的不能用 `team`。
- 只能管自己的后代。Keeper 开 Leader，Leader 开 Worker，Worker 不能再开（本机配置能放开一层）。
- 本机配置 `[team]`（`internal/daemon/team.go` 的 `TeamConfig`）：`max_workers`（同时最多几个 Worker，默认 6）、`max_workers_per_leader`（默认 4）、`max_spawns_per_day`（一天最多开几个 Leader 和 Worker；默认 0，不限。用户随开随关，一天开多少都行；防跑飞靠同时在跑的两个上限就够了，2026-11-06 起）、`allow_worker_spawn`（Worker 能不能再开 Worker，默认不能；hub 放行 Worker 的 `spawn`，由这里决定）、`disable = true` 整个关掉。Keeper 只受 `disable` 管。
- 队伍的会话不问权限（2026-11-06，用户：「Leader 读个文件都开权限卡片」）：daemon 开 Keeper、Leader、Worker 时（`StartSession.role` 有值），不管带来的、继承来的是什么权限模式，都换成这个 agent 不问的那种：
  | agent | 用的模式 |
  | --- | --- |
  | Claude | `--permission-mode bypassPermissions` |
  | Codex | `-a never -s danger-full-access` |
  | Pi | 本来就不问权限，照旧 |
  - 理由：卡片要经 Leader、Keeper 一级级往上转，权限卡多了队伍就停着等；Worker 各在自己的 worktree 里干活，合并前 Leader 还要看一遍。
  - 本机配置 `[team] ask_permissions = true` 改回去：照带来的模式开（继承上级、项目上一个会话的）。
  - 只管开的那一下。之后在 App 里改模式照常，普通会话（`role` 空）不受影响。
  - 恢复和迁移时，启动命令沿用 hub 保存的成员配置，让 daemon 继续选择相应的手册、权限和布局。客户端不能借恢复改变成员身份。
  - 必须写在启动参数里：Claude 只有带 `--permission-mode bypassPermissions`（或 `--dangerously-skip-permissions`、`--allow-dangerously-skip-permissions`）启动的，才能进 bypass，开起来以后 `SetPermissionMode` 切不过去。启动配置自己的命令里带了 `--permission-mode`（比如 `auto`），或 Codex 的 `-a`、`-s`，有要的模式时先去掉，命令行上只留一个。
  - Claude 第一次用 bypass 启动会弹「Bypass Permissions mode」确认框，选之前 agent 停在那里（2.1.308 查过：用户设置、本地设置、`--settings`、托管设置里有 `skipDangerousModePermissionPrompt: true` 就不弹）。daemon 给这种会话换一份 hook 设置 `claude-hooks-bypass.json`（hook 一样，多这一个键），经 `--settings` 只给这个进程，不写用户的 `~/.claude`。
- hub 在一笔事务里写入命令回执、角色与上级、启动待办。启动结果把会话引用挂到关系上，同时发布摘要。daemon 先报会话也不会自行赋予它队伍权限。
- owner 协商 `user_leaders` 后可以直接开 Leader。协商 `user_workers` 后可以选择同一台本地电脑上仍在运行的 Leader 开 Worker。目标运行时要支持 `team_limits`。两种开 Worker 的方式共用限额和上级，用户开的 Worker 仍向 Leader 求助。用户首条消息照常显示。Leader 的工具手册和 `status` 说明来源。
  - 队伍开的会话照样走新建会话的检查，所以 `[policy]` 的 `disable_start_session`、`allowed_dirs` 也管它们。hub 放宽不了本机的限制。`--machine` 开到别的电脑时，按那台电脑的配置。

**Worker 的卡片**（hub 管）：

- 改不回来的权限（`PermissionRequest.destructive`，`protocol.md` 第 7.1 节）不交给 Leader、Keeper，直接给用户、照常推送；Leader 用 `bonfire team answer` 允许它，hub 回 `forbidden`（「only the user can allow this」），拒绝可以。agent 不替人放行改不回来的事（2026-11-29）。
- Worker 开了别的卡片，hub 先交给它的 Leader（`Interaction.handled_by`）：hub 把卡片和同批 Worker 结果一起送给 Leader。`wait` 仍可查到。
- hub 先登记新 Worker 的上级，再发送首条任务。无界面运行时可以在收到任务后立刻开卡，第一张卡也按同样的规则交给 Leader。
- Leader 答了就结束。Leader 求助或超过 `escalate_after_minutes`（默认 10 分钟）没人答，转给开它的人。转到用户时出现在首页「等你」，带「Leader 求助」。
  - `escalate_after_minutes` 是 hub 存的首页规则（`AttentionRules`），在 App 的「首页规则」里改，0 是不转；不是本机配置。每一级各算一次时间。
  - 管它的那一级已经不在运行了，卡片马上往上转（`internal/hub/team_cards.go`）。
  - 转到用户的卡片、用户接管了的 Worker 的卡片照常推送。
- 用户在 App 里随时能直接答，也能「接管」Worker（`TakeOver`），之后它的卡片直接给用户。
- 第一次报告前，hub 持久保存待确认的会话引用。第一次报告后按正常规则处理失联和结束。`/clear`、改名时转移 hub 保存的关系。卡片归属未定时等 60 秒再推送。
- 卡片转交、空闲提醒、`done` 后结束 Leader，以及卡片和回合通知的等待都随对应状态写进 outbox。重启沿用原截止时间。每次 `wait` 在回复前提交本次看到的轮次、结束、卡片和异常。

**唤醒和停止**

- Worker 的回合结束、求助、失败和交给上级的卡片各有独立事件。hub 把事件和叫醒上级的待办一起提交。执行时按上级合并。运行时空闲直接开一轮，忙就排到本轮之后，不插话。卡住的第一档提醒仍等上级空闲。
- 例：Leader 同一轮开了两个 Worker，先结束自己的回答。摘要的 `waiting_for_workers` 表示还在等 Worker。两个结果若在同次调度前到达，上级只收到一条消息。原轮的 `launched_workers` 和新轮的 `worker_notices` 让客户端把结果对回原轮。
- daemon 明确拒绝且确认没有输入时，结果退回待送。每个上级单独重试，间隔从 1 秒逐次翻倍，最多 60 秒，送达后重置。投递结果未知时保留关联，等待回显。Worker 被接管或上级已停止、熄火、完成时，求助命令返回错误。
- 打断只针对当前轮，直接转发，离线立即报错。Leader 打断成功或已无活动轮次后，hub 作废待送结果，逐个打断仍忙碌的 Worker。单个 Worker 出错不会阻断其他成员。用户或 Keeper 派新任务后恢复唤醒。
- 解散队伍和 `team stop` 从最深的成员开始结束。直接结束 Leader 时先转发原操作，得到确认后才作废待送结果并结束下属。每一步都把剩下的成员交给下一条待办，重启可接着执行。

**工具手册**

- Bonfire 注入给会话 agent 的说明只描述工具的用途、参数、返回值、副作用和结果显示的位置。用户原话「不要乱加提示词影响模型效果，只准备工具和使用说明书」。
- `integrations/team/` 内嵌 Keeper、Leader 和 Fire Keeper 的工具手册，涵盖队伍、账本、任务和转交命令。角色手册说明了 `done` 结束 Worker、`brief` 更新首页简报、`handoff` 创建待确认的转交草稿等副作用。
- 无头会话提供 `bonfire share` 手册，适用的角色也带角色手册。daemon 按适配器能力追加系统提示，或放在第一条普通消息前。运行时从实时和历史记录的用户文字中去掉这些前缀，旧版角色指南也识别。
- 项目启动简报和流水增量标为参考资料。切换会话时，旧会话的交接确认用固定回执，新会话收到交接文件的位置和读取方式。

**简报**（`SessionSummary.brief`，`protocol.md` 第 5.7 节）：目标、现在、结果、要你定的，App 的简报卡就画这几行。Keeper、Leader 自己用 `bonfire team brief` 写；没写的，daemon 每轮结束后让电脑上的 Claude 写（第 5.4 节）。

**跑飞了怎么办**：Leader 的简报上显示开了几个 agent、跑了多久；App 里「解散队伍」（`StopTeam`）一键结束 Leader 和它的 Worker，忙着的也结束（直接关窗格）；到了本机上限，`spawn` 报错，Leader 自己求助。

**项目与任务**（`ledger.md`）：owner 添加目录后，hub 按电脑、文件系统和所选目录保存项目。会话按工作目录归到最深的项目根。worktree 内的目录按原检出里的相对位置归项目。Git 远端只供显示。Keeper 或用户开 Leader 时默认创建任务，也可以加入同项目的开放任务。首个 Leader 决定任务的 worktree 分支。最后一个 Leader 退出时收尾，显式失败保留，在一轮中间退出时记「中断」（`protocol.md` 第 5.10 节）。续接同一个 Leader 的会话时任务随它走。项目身份有了以后，轮次摘要和任务事件写入流水，重复上报按事件去重。项目添加流水、沉淀和任务验收用 `bonfire project` 和 `bonfire task`，同 `team` 走本机 socket，由 daemon 验会话 token。

agent 手动记的流水带会话名和会话标识，和轮次摘要用同一来源。

**Fire Keeper**：owner 可在运行时环境开一个，hub 和支持 `ledger` 的 daemon 都保留它的角色。省略工作目录时运行时创建权限为 `0700` 的 `~/.bonfire/fire-keeper/`。它读取本 hub 的项目账本，用 `bonfire handoff` 起草。直到客户端确认才写流水并给目标 Keeper 发话。没有 Keeper 时，hub 在项目登记的电脑、文件系统和目录里、用旁边的运行时环境启动一个。

换 agent 由 hub 执行和记录（`ledger.md` 第 6 节），进度独立于客户端连接。正在换 agent 时互斥普通开启和另一项换 agent。运行时确认旧会话已停止后才启动目标，会话历史仍按原标识读取。记忆目录随运行时位置，hub 不传输里面的文件。

### 5.9 无界面运行时环境（`runtimeenv`）

`internal/daemon/runtimeenv` 实现 `daemon.Environment`，通过 `internal/runtime` 适配器直接驱动无界面 coding agent，与 herdr 环境（`native`）在同一 daemon 的 `HubLink` 上并存。

- **项目账本**：herdr 和运行时的会话报告携带仓库身份和根目录，daemon 按 Git 检出位置扫描主干并保存游标。hub 按会话所在电脑、环境和工作目录匹配项目上下文。新运行时会话通过适配器获得项目简报，Keeper 开新一轮前读流水增量，交付后将游标写进会话记录。daemon 清理上报给客户端的用户文字，保留用于交付核对的原始轮次记录。Git 扫描和运行时的读取限制见 `ledger.md` 第 5 节。
- **配置开关与默认行为**：在 `~/.bonfire/config.toml` 的 `[runtime]` 表配置，**默认开启**（2026-12-07 起）；写明 `enabled = false` 的既有配置照旧关闭。开启后注册为独立环境（默认 `env_id = "runtime"`，禁止复用 `"native"`），`host_kind = "runtime"`。它和同一 daemon 的 herdr 环境共用一个文件系统，`EnvInfo.files_env_id` 报出那个环境的 id（本机 daemon 是 `native`）；项目和会话按文件系统归并，见 `ledger.md` 第 2 节。客户端和队伍启动的会话都转到这里（`ledger.md` 第 2.9 节）。
- **默认启动配置**：内置五家无界面默认 launcher，用户可在 `[[runtime.launchers]]` 覆盖命令行与环境变量：

| 名称 | Agent | 默认命令 |
| --- | --- | --- |
| `claude` | `claude` | `claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --replay-user-messages --permission-prompt-tool=stdio`。用户自己的命令行已经带了这些开关、但值不对（比如 `--input-format text`、`--permission-prompt-tool mcp__x`）时，适配器改成上面这些值，否则 stream-json 和权限卡会失效 |
| `codex` | `codex` | `codex app-server --listen stdio://` |
| `pi` | `pi` | `pi --mode rpc` |
| `agy` | `agy` | `agy acp` |
| `grok` | `grok` | `grok agent --no-leader stdio`（附 `GROK_DISABLE_AUTOUPDATER=1`） |

- **Grok 未指定权限模式时**沿用自身的配置，包括 `[ui] permission_mode`。为运行中的会话指定 `default` 或 `auto` 时，daemon 带启动参数恢复同一个会话。Grok 1.0.77 的 ACP 权限模式是只读的，`live_permission_switch` 为 false。
- **Agy ACP 恢复会话时**优先用 `session/resume`，避免重放历史工具调用。未声明或明确拒绝该方法时，使用支持的 `session/load`。读取历史仍用 `session/load`。
- **Agy ACP 模型列表**优先读取 `configOptions` 中的模型选项，展开分组并随配置通知刷新。旧会话仍可用 `models` 列表。
- **Grok 上报项目内的编辑路径时**，实时事件和历史重放都用解析过符号链接的工作目录。同一个文件的多次编辑按同一路径汇总。
- **健康检查**：`bonfire doctor` 通过各适配器的 `Adapter.Probe` 被动检查安装情况与最低版本要求，不启动 holder、不触发登录或 hook；运行时环境的探测结果独立上报到自身的 `SetupCheck` 与 `AgentInfo.version`，不混入 herdr 环境的 `SetupCheck`。
- **终端切到无头**：运行时环境声明 `headless_move`（`protocol.md` 第 5.11 节）。预检通过启动和发送策略、工作目录和选项，再按所选启动配置查 agent 的本地记录。Claude 查工作目录对应的对话记录，Codex 按原生 id 查 rollout 文件。预检只读文件，不启动进程。恢复 Keeper 或 Leader 时，和新开队伍会话一样提供角色工具手册与项目简报。
- 开始页通过运行时环境的 `worktrees` 能力建 worktree（`protocol.md` 第 5.12 节）。daemon 在主检出下建 worktree，agent 从新检出中的对应子目录启动，默认工作区名取自主检出。会话记录保存工作树归属，结束后保留一份精简记录，供重启后恢复或删除。删除前校验 Git 登记与归属标记，检查未提交文件和未合入基准的提交。基准已消失时，统计其他本地分支与远端跟踪分支都没有的提交。已记录的目录名保留给原会话，避免迟到的删除重试命中新工作树。
- **事件映射与顺序**：规范 `runtime.Event` 映射为现有 `bonfire.v1` 消息（`ItemsReport`、`SessionsReport`、`LiveTail`、`InteractionOpened`/`InteractionClosed`）。一轮结束时严格**先发 `ItemsReport`（带 `turn_end`）再发 `SessionsReport` 切状态**，防止 hub 误判卡死。可见的原始事件用 `raw:<type>` 提示，正文取事件摘要，JSON 放在 `raw_json`。
- **消息来源和子 agent**：Claude 和 Codex 在运行时区分用户输入与 agent 间消息，实时读取和原生历史采用同一来源规则。子 agent 的启动、进度和结果通过条目上报，hub 按调用和任务 id 汇总到会话摘要。Claude 的交接报告关联到原 Agent 调用。CLI 为它开启新轮时，唤醒说明取任务描述（`protocol.md` 第 6.7 节）。
- **兼容老 App**：`EnvInfo.caps` 不声明 `terminal` 与 `focus`；`DaemonSession.workspace_name` 填仓库根名或目录名；`AgentInfo` 同时填结构化 `caps`（`AgentCaps`）与老 `actions`；权限交互同时填动态 `options` 与老 `scopes`/`grants` 并在 `runtimeenv` 维护反查表；交互统一标 `INTERACTION_VIA_RUNTIME`，拒绝 `HandBack`。
- **进程持有与检查点持久化**：生产路径通过 `ProcessHolderManager` 对接 `bonfire-holder` 与 `internal/holder/client`。适配器不调用 `Transport.Ack`，每帧或连续批次事件发出后发射 `CheckpointEvent`；`runtimeenv` 仅在消费 `CheckpointEvent`、处理完其前所有事件并原子落盘（临时文件 `fsync` + `rename`）**之后**才向 holder 发送 `Ack`（轮边界、交互变化与关闭立刻落盘，流式增量按周期节流并在 `ItemsAck` 后裁剪已确认缓冲）。daemon 退出或更新时先 `Detach()`（绝不关闭 stdin 或杀子进程），排空 `Events()` 至 `CloseDetached` 后落盘最后一个检查点；重启 `Attach` 时丢弃 `Seq <= LastSeq` 重放帧并恢复挂起交互卡片；会话正常退出或崩溃时先 `Ack` 终态序号再 `Detach` 与删记录；启动时自动导入 `completed_unacked` spool 并清理无记录的残留 holder。
  - holder 按接受连接的顺序判断新旧。较新的连接完成握手后，较旧连接迟到的 `hello` 不会推进确认位置，也不会替换新连接。
- **并发、幂等与空闲释放**：
  - 运行时环境内，同一 `<agent>:<native_id>` 会话强制单写互斥，并发打开返 `REFUSAL_OPEN_ELSEWHERE`。终端切到无头时，hub 等 herdr 报旧会话已停再启动运行时会话；
  - 交互维护 `pending -> resolving -> closed` 状态机防重答，支持 `ExpiresAt` 按时间收卡；
  - `SendMessage.client_msg_id` 对应持久回执。明确没有写入的拒绝可重试。遇到 `DispositionNotThisTurn` 自动改用 `WhenNowIfIdle` 重试一次。
  - 默认空闲 30 分钟且 `Runner.CanIdleRelease()` 为真时优雅关闭进程（超时后强制关闭防卡死），会话仍留在 `SessionsReport` 报 `IDLE`（`sleeping: true`），下次发话自动透明恢复。有排队消息的会话不释放。
- **排队（合同 v4）**：agent 忙时发的话进 `runtimeenv` 自己的队列，不交给 agent。
  - Agy ACP 有待答提问时拒绝写入插话。插话留在 daemon 队列里，等当前轮结束再发。
  - 每个会话一份 `<sessionKey>.queue`，每次改动原子写；每条记 `client_msg_id`、文字、附件、状态（`queued`/`sending`/`failed`）、加入时间。
  - 本轮结束、没有开着的卡片、agent 没在跑自己开的轮时，按顺序用 `now_if_idle` 发队头；先把队头落盘成 `sending` 再发。
  - agent 回 `ErrTurnBusy` 不算失败，留在队头，等下一次轮结束、卡片答完，或 agent 报 `SessionMetaEvent.Idle`（它自己排的活没跑就走了）再试；别的错误把这条标失败、在对话里说明，后面的等用户撤回或立即发送。送没送到说不准的，单独提示「可能已经发出」。
  - 每发出一条就重报一次会话状态（agent 自己处理掉、不开轮的那种也是）。holder 在一轮中途死掉、会话转成休眠或故障时也推一次队列：休眠的唤醒后发队头。
  - 发队头时 daemon 被停掉、或者 holder 连接断了：不算失败，队头留在 `sending`。断掉的连接不会再尝试发这条消息。下次启动或重连上 holder 后按下一条处理（重连后也先等 3 秒让重放说话，再推一次队列）。
  - 重启时队头还是 `sending`：`turns.jsonl` 里有带它 `client_msg_id` 的轮就出队；agent 的轮不带 `client_msg_id` 的，看标成 `sending` 之后记下的轮里有没有同样的话（不算重放的旧轮）；接回活着的 holder 时先等 3 秒，让 holder 重放的帧说话。恢复核对结束前，回放的轮结束事件也不能提前重发队头。确认没送到才回到 `queued`，之后可以再发。
  - 中途补充 agent 没接住（`QueueDiscarded`、`QueueRefused`，或 `NotThisTurn` 重试仍忙）、斜杠命令忙时被拒：放回队头并说明（排在已经在队头等着的插话后面、按交还的先后，`queue` 文件里标 `steer`）；只认 runtimeenv 自己发出的插话（按 `client_msg_id`，没带的发之前补一个），agent 或扩展自己排的条目只记日志、不当成用户的话重发。发出的插话连 id 带原文存在会话记录里（最多 256 条、原文合计 1 MiB），重启后才交还的、交还时没带原文的也认得、能放回；交还过的立刻从记录里删掉，holder 重放同一条交还不会再排一次；agent 表示已经读到的（`QueueStarted`、`QueueCompleted`、带这个 `client_msg_id` 的插话消息或 `TurnStarted`）也删掉；那一轮结束时还留着的只留 id、不留原文（之后才交还的用 agent 带回的原文）。Pi 可能先交还（`QueueDiscarded`）、后来又报已经读到（`QueueStarted`）：以后到的为准，放回队头的那条拿掉（还在等着处理的交还直接作废），对话里说一声，不再发；正在发的那条由它自己的发送结果决定。`QueueCancelled` 是用户自己取消的（打断、清空）：不再发，对话里说一声。
  - Grok ACP 补跑插话时，如果输出先到，适配器先开一轮续跑。`queue/changed` 后到时，用原生 `promptId` 和提示文字核对补跑开始前发出的插话。轮还在跑就报一条插话，轮已结束就报 `QueueCompleted`。确认过的插话从发送记录里删掉。
  - 撤回、清空只改本地队列；立即发送：agent 在忙按中途补充发（不支持的回 `unsupported`），空闲直接开新轮。按中途补充发的，适配器收下以后才出队；全部立即发送碰到一条没收下的就停，后面的留在它后面。结束会话时队里的标取消并说明。
  - 队里还有要发的，会话对 hub 一直报 `WORKING`，hub 不会清掉「排队中」，也不会先推「做完了」。
- **轮次和锚点**：`turns.jsonl` 每轮记 `turn_id`、原生锚点、开头那句话（超 4 KiB 存前缀加全文 hash）和 `client_msg_id`。锚点轮结束才知道的，追加一条 `anchor` 记录。回退、分叉只按锚点交给适配器；老客户端的 `prompt + skip` 在这里翻成锚点，没有锚点回 `not_found`。
- **对话记录**：导入已有会话时读一遍 agent 自己的记录（`ReadHistory`，一页一页读到底：ACP 一页 200 条），报成条目，轮次记成 `h:<锚点>`，可以回退、分叉。空闲释放后记下读到哪；唤醒前从那里往后读（期间有人在终端里接着聊），没有稳定锚点（`UnstableAnchors`）或适配器重置时整段重报（`rewritten`）。适配器报整段改写（`HistoryRewrittenEvent{FullRewrite}`，比如 Codex 回退以后）时，实时流上不再回放历史：daemon 从头 `ReadHistory` 读到底，整段重报，`turns.jsonl` 连锚点一起重建；读回来的轮结束不算实时的轮结束，不触发排队发送。重载时已经从记录里读到的轮，排在后面的实时事件不再报一遍；正在跑、记录里还没有的那一轮保留。重载期间 daemon 照常把 runner 的事件读走、按顺序暂存，重载完再处理，适配器的事件缓冲不会因此写满（Codex 的重载答复和打断答复走同一条流）；暂存最多 8192 个，超过就提前结束重载，按「只读到一部分」处理。整个重载有总时限；用户点中断、中断成功（或 200 毫秒还没答复）时立刻结束，随后再短读一次；中断很快被拒的，重载照常读完。被打断（再读也没读完）或超时的，对话和 `turns.jsonl` 保持原样，提示用户「重新读取被打断」或「超时」；只读到一部分的，显示读到的并提示可能不全；读失败的清空并提示。会话都照常可用。
  - hub 续传遇到条目缓冲缺口时，daemon 可以从 agent 自己的记录重报。重报和首次导入一样保留轮次的开始和结束，并去掉重复的用户消息回显。
  - Claude 按原生轮次编号和结束记录识别新一轮，同一轮的补充消息和队列插话归入当前轮。会话发现、回退和分叉使用开轮消息。游标停在半轮时先恢复该轮和未完成的工具调用，再上报新条目。旧版游标从头读取。若文件结束时根据回答推定轮次已结束，之后读到完整的新记录时重新核对整段历史。
- **更新等空闲**：自动更新和 hub 发来的更新在新包装好、重启之前等所有会话空闲（没有在跑的轮、没有待答卡片、没有要发的排队；后台任务不算），最多 30 分钟。在电脑上手动 `bonfire update` 不等；碰上正在进行的更新（还在下载、试运行，或者已经在等空闲），就让它不等空闲、装好马上重启。等的时候 daemon 或无界面运行时被停掉，就不再安排重启，新包留到下次启动。
- **终端会话切到无头**（2026-12-08，`protocol.md` 第 5.11 节）：1469 以前开的、用户在终端里开的会话还在 herdr 窗格里，靠钩子和读屏。hub 给同一台电脑、同一文件系统有运行时环境的会话一个按钮，owner 点了以后由 hub 一步步做：
  - 先向运行时预检（`StartSession.validate_headless_move`，不启动）：启动配置、目录、选项；Claude、Codex 还查 agent 自己的记录里有没有这段对话。
  - 等这一轮结束（或按用户选的先中断），最多 5 分钟；等不到就不动它。
  - 能恢复的：结束终端里的会话（agent 自己退出、记录写完、窗格关掉），确认它停了，再在运行时里 `resume` 同一个原生 id，上下文都在。同一段对话从不两边同时跑。
  - 不能恢复的：先请空闲的 agent 在工作目录写 `handoff.md`（5 分钟），确认写好再结束它。运行时里开新会话，复用目录、agent、模型、强度和权限模式。第一条消息提供 `handoff.md` 的位置和读取方式，照常提供工具手册和适用的项目简报。
  - 新会话接过身份：项目、队伍角色、上级、下级、在处理的卡片、Leader 的任务、用户起的名字和 emoji。旧会话留着、已结束，指向新会话。
  - 任何一步失败，旧会话照旧在跑；运行时启动明确失败时，hub 在原来的 herdr 环境里恢复旧对话。
  - Fire Keeper 不走这个，它有自己的换 agent（`ledger.md` 第 6 节）。
- **启动与 hub 连接**：daemon 在后台跑 `Start` 恢复会话，不挡 herdr 和 hub 连接。
  - 恢复完之前，hub 的 `Attach` 只记下连接和游标、马上返回，不发 `SessionsReport`：它是全量列表，缺了的会话 hub 会当成没了。hub 连接不会被慢的恢复卡住。
  - 恢复中途 daemon 要停（更新、重启）：还没轮到的会话记录原样留着，不当成「holder 已经没了」，下次启动接着接。
  - 这期间的请求一律回 `env_offline`「这台电脑上的 bonfire 正在启动，请稍后再试」。
  - 恢复完后，`Start` 向最后一次 `Attach` 的连接完整上报一次。读不出会话记录时什么都不报，请求回「没能读出会话记录」。
- **崩溃熔断**：同一会话连续两次在接上 holder 时让 daemon 崩溃（没到检查点），下次启动把它隔离成出错状态。用户再发消息会重试接上；接上后消息照常发，盘上的熔断标记要等第一个越过接上位置的检查点落盘才清掉。
- **停掉 holder 和 agent**：宁可留下进程并报错，也不杀错。
  - holder 在 `holder.json` 里记下自己和 agent 的启动身份（启动时间；Linux 另有 `/proc` 里的启动 tick）。daemon 清理挂掉或卡死的 holder 时，只给身份对得上的进程发信号。
  - 老 holder 写的 `holder.json` 没有 agent 的身份：只有这次核实过 holder 还活着、马上要杀它、而且它正是那个进程的父进程时，才认这个进程是 agent；否则不发信号，也不因它挡住清理。
  - 进程属于别的用户（`EPERM`）：身份对得上才报没有权限，对不上就当已经不在。
  - agent 已经退出、只剩它进程组里的后台进程（比如开发服务器）：不杀，也不挡清理，和 agent 正常退出时一样。
  - 结束一个没接上 holder 的会话（出错或连不上）要先停掉 holder，卡死的要十来秒：`EndSession` 最多等 2 秒就回复，之后在后台收尾；停不掉时会话留着，对话里出一条提示说明原因。每一步都看调用方的 `ctx`，中途放弃时保留目录，下次再收尾。
- **环境隔离与进程身份**：`DaemonHost` 只剥离 12 项嵌套会话/终端环境变量（`HERDR_*`、`CLAUDECODE`、`CLAUDE_PID`、`CLAUDE_EFFORT`、`CLAUDE_CODE_ENTRYPOINT`、`CLAUDE_CODE_SESSION_ID`、`CLAUDE_CODE_CHILD_SESSION`、`CLAUDE_CODE_MESSAGING_*`、`CLAUDE_CODE_SESSION_ATTENDED`、`CLAUDE_CODE_EXECPATH`、`CLAUDE_CODE_SSE_PORT`、`PI_SESSION_*`），保留网关与模型配置；短命只读命令走 `RunOnce`、短命双向查询走 `Exec`（取消 `ctx` 或 `Close` 时杀整组子进程、持续排空 stderr），所有短命子进程统一调用 `sysproc.HideWindow`。收件箱按不可变的 `sessionKey` 建目录，避免临时 ID 改名后附件越界。启动时注入 `BONFIRE_ENV_ID`、`BONFIRE_SESSION_ID`、`BONFIRE_HOME`、`BONFIRE_SOCKET` 与每会话随机 `BONFIRE_SESSION_TOKEN`（该会话凭证在整个会话存活期间有效，空闲释放后仍在运行的子孙进程在会话记录删除前仍可能持有该凭证）；`bonfire team` 凭凭证经本地 socket 鉴权，老 herdr 的 `HERDR_PANE_ID` / `BONFIRE_LAUNCH` 路径保持不变。Spawn 还会把当前 bonfire 可执行文件所在目录放到 PATH 最前（Windows 上沿用已有的 `Path` 键），这样从 shell 启动、没有把 `~/.bonfire/bin` 写进服务 PATH 的 daemon，Keeper 也能找到 `bonfire team`。

## 6. 数据模型

- 工具调用的实时条目和历史回放走同一套合并规则（`protocol.md` 第 6.1 节）。hub 按每轮第一次见到的调用位置归入步骤，随更新修正种类计数，收到成功结果才累计文件改动。订阅者仍收到按序编号的原始条目。

### 6.1 ID

| 对象 | ID | 说明 |
| --- | --- | --- |
| hub | `hub_id` | `firelink init` 时随机生成，10 位 base32。名字另外存，可以改 |
| 机器 | `machine_id` | 配对时由 hub 随机生成。名字可以改 |
| 环境 | `env_id` | `native`、`wsl:<发行版>`，或插件的 `plugin:<名字>`（第 5.7 节） |
| 会话 | `session_id` | `<agent>:<agent 自己的会话 id>`，比如 `claude:3f2a…` |

- 跨 hub 时，完整引用是 `hub_id/machine_id/env_id/session_id`。客户端里所有缓存都按这个键存。
  - 串联来的机器挂在汇聚 hub 下，`machine_id` 写成 `<远端 hub_id>:<远端的机器 id>`，所以键的格式不变（第 11.2 节）。
- agent 的会话 id 还不知道时（比如 Codex 刚启动，还没写对话记录），先用临时 id `pane-<窗格 id>`。知道以后 daemon 报一次改名（`renamed_from`），hub 删掉临时的那条。Bonfire 启动的 Claude 和 Pi 会预先指定会话 id，一般不会出现临时 id。
- 同一个窗格里开了新对话（比如 Claude 的 `/clear`）：算新会话。旧会话记一个 `continued_by` 指向新会话，App 在旧会话页底部显示「窗格里开了新对话 →」。App 里的「新对话」不在原窗格里开，而是进欢迎页、新开标签页（`features.md` 第 3.11 节）。

### 6.2 会话

会话摘要（`fleet` 里推的那份）的主要字段：

| 字段 | 说明 |
| --- | --- |
| `title`、`title_by_user`、`agent_title` | 用户在 Bonfire 里起的名字（`SetSessionTitle`）；没起过是 agent 生成的标题，再没有用目录名（`protocol.md` 第 5.5 节） |
| `cwd` | 工作目录 |
| agent 和启动配置 | |
| 位置 | herdr 的 workspace、tab 名字（给人看）和窗格引用 |
| `host_status` | 宿主报的原始状态 |
| `state` | hub 算出来的统一状态，见第 6.3 节 |
| `launched_by_bonfire` | 是不是 Bonfire 启动的 |
| `hooks_attached` | 有没有挂着 Bonfire 的 hook（收编的、herdr 冷重启后恢复的没有，第 5.2 节） |
| `waiting` | 已经空闲，但之后还会有新消息（第 6.3 节的「待唤醒」） |
| `last_text` | 最后一句回答的前 200 字 |
| `queued` | agent 忙时打的、还在它队列里等着的消息（`protocol.md` 第 6.5 节） |
| 正在做什么 | `activity`、`activity_kind`、`activity_since_ms`：在跑的工具和从什么时候开始 |
| 设置和用量 | 模型、强度、权限模式、上下文、压缩次数、花费、账号（`protocol.md` 第 5.1 节） |
| `draft` | 没发出去的草稿，跟着人换设备（第 8.6 节） |
| `emoji`、`emoji_by_user`、`agent_emoji` | 任务 emoji：agent 挑的，或者用户自己选的（`protocol.md` 第 5.2 节） |
| `background` | 后台任务（`protocol.md` 第 6.7 节） |
| `repo`、`repo_avatar` | 仓库和它的头像（`protocol.md` 第 5.4 节） |
| `group`、`subgroup` | 宿主报的分组，项目页按它折叠（插件用） |
| `todos`、`edited_files`、`lines_added`、`lines_removed`、`recent` | agent 的待办、改了几个文件几行、最近做的几件事（`protocol.md` 第 5.6 节） |
| `role`、`parent`、`team` | 队伍里的角色、谁开的它、手下的数目（第 5.8 节） |
| `brief`、`escalation`、`taken_over`、`done_at_ms` | 简报、求助、被用户接管、熄火的时间（第 5.8 节） |
| `attention`、`archived_at_ms`、`muted` | 首页放哪（第 6.3 节）、归档时间、静音 |
| `board_column` | 在看板的哪一列（第 5.7 节） |
| `pending_interactions` | 待处理交互数 |
| `continued_by` | 同一个窗格里接着开的新会话（第 6.1 节） |
| `seen_at_ms`、`last_turn_ended_at_ms`、`last_turn_duration_ms` | 最后一次被看、最近一轮结束的时间和它用了多久，算「完成未看」用（第 6.4 节） |
| `turn_started_at_ms` | 这一轮开始的时间，排序和计时用 |
| `updated_at_ms`、`rev` | |

### 6.3 统一状态

App、Telegram、推送都只认这一套状态，由 hub 计算（`internal/hub/fold.go` 的 `state`）。首页按另一个由它算出来的 `attention` 分组，见本节最后。

| 状态 | 含义 | 怎么算 | 颜色 |
| --- | --- | --- | --- |
| `needs_you` 需要你（界面上「等你」） | 卡在需要人处理的地方 | 有待处理的交互；或者宿主报 `blocked` | 红，呼吸 |
| `working` 工作中 | 正在跑 | 宿主报 `working`，并且没有待处理的交互 | 琥珀，呼吸 |
| `unread` 完成未看（界面上「新进展」） | 一轮做完了，结果还没看 | 宿主报 `done`，并且这一轮结束后哪一端都没看过 | 绿 |
| `idle` 已看 | 做完且看过，在等输入 | 其它空闲情况 | 灰 |
| `offline` 未运行 | 不在宿主里，只有对话记录 | 宿主报 `not_running`，或者它所在的环境离线。会话页上点「恢复会话」，用 agent 自己的恢复参数在新标签页里重开，会话 id 不变（2026-11-01，`protocol.md` 第 8.3 节） | 浅灰 |
| `unknown` 未知 | 宿主认出了 agent，但判断不了状态 | | 灰 |

- 工作中很久没有进展的，状态还是工作中，另带 `trouble = stalled`（「卡住了」）；一轮中间没了的，状态是未运行，另带 `trouble = interrupted`（「中断」）。轮到用户时都进等你（`protocol.md` 第 5.10 节）。

- **排序**：需要你 → 完成未看 → 工作中 → 待唤醒 → 已看 → 未知 → 未运行。同一状态内按最后更新时间排；工作中的按这一轮开始的时间（`turn_started_at_ms`）排，新开始的在上，干活时不随每次更新换位（`ui-research.md` R8）。
- **待唤醒**：状态是已看，但之后还会有新消息（会话摘要的 `waiting`）。比如有定时任务没到点，或者后台命令、子 agent 还在跑。

**首页位置**（`attention`，2026-11-05，`internal/hub/attention.go` 的 `attentionLocked`，`protocol.md` 第 5.7 节）：两个 App 的「现在」按它分组，推送也看它。从上往下判断，先对上的算：

| 值 | 界面上 | 什么时候 |
| --- | --- | --- |
| `waiting_on_you` | 等你 | 有给用户的卡片、有求助（`escalation`），或者最近一轮出错了；或者卡住、中断轮到了用户（`trouble`，`protocol.md` 第 5.10 节），机器离线也算 |
| `team` | — | Leader 管着的 Worker，不上首页 |
| `archived` | 已完成 | 归档了（手动或按首页规则，第 5.4 节），或者熄火的 Leader |
| `running` | 工作中 | 在跑 |
| `new` | 新进展 | 看过以后又做完一轮 |
| `quiet` | 安静 | 其它；静音的会话不等你时也算这里 |

### 6.4 已读

- **哪些操作算看过**：
  - 在 App 里打开会话页；
  - 在会话页里看着它做完；
  - 在 iOS 的列表里右滑或长按「标为看过」（Android 的列表上现在没有这一项）；
  - 在 Telegram 里点了这一轮的消息（能知道的话；M3 还没做）；
  - 在电脑上的 herdr 里聚焦了这个窗格。
- hub 记每个会话最后一次被看的时间。看过之后它又做完一轮，就重新变成「完成未看」。
- 「看着它做完」由 hub 判断：一轮结束时，有在前台的 App 订阅着这个会话，就把结束时间同时记成看过的时间。不靠 App 收到状态变化再回一个 `MarkSeen`：herdr 报「完成」常常比对话记录里这一轮的结束先到，App 回的那一下会被后到的结束时间盖掉。
  - 「在前台」靠连接活着：App 的连接 hub 查得更勤，同一台设备新连上就关掉旧的（`protocol.md` 第 3.2 节）。死连接被当成在前台时，这一轮会被误记成看过，也不推送。
- App 只在自己在前台时发 `MarkSeen`：打开会话页，或回到前台时会话页正开着。退到后台以后，会话页和连接还会留一会儿（iOS 20 秒），这时做完的一轮不算看过，它的通知也不撤（`ui-polish.md` F11）。
- 不会为了标已读去改 herdr 的焦点，所以手机上看过以后，电脑上 herdr 侧边栏的提示点还在。这是有意的。

## 7. 关键流程

### 7.1 新建会话

1. App 的欢迎页（`features.md` 第 3.11 节）：底部选机器和环境、项目（最近用过的目录，或者自己输入）、agent（启动配置），可选模型、思考强度、权限，输入首条消息，按发送才开始。
   - 按了发送马上关掉欢迎页，进这个会话的页面（2026-11-02，`ui-research.md` R10）：首条消息是普通气泡，输入框上方「正在启动 Claude…」；启动期间打的字先显示成「排队中」，会话起来以后按顺序发出去。会话起来了就换成真正的会话页（这期间打开了别的会话就不抢）；没起来就写原因，可以关掉。
2. hub 把请求交给对应的 daemon。
3. daemon 准备启动：
   - 启动配置只能从**这台机器本地配置的列表**里选（比如「Claude 默认」「Claude 走某个网关」「Codex」），hub 不能让 daemon 执行任意命令。
   - agent 适配器生成命令行、环境变量、只给这个进程用的 hook 配置，还有预先指定的会话 id。
   - 选了模型、强度、权限的，变成启动参数，只作用于这个进程（`protocol.md` 第 8.3 节）；daemon 只认不带空白的短词。
   - Keeper、Leader 带上角色工具手册（第 5.8 节）。没指定启动配置时用 Claude 的第一个。
4. 用 herdr 新开一个 tab（`Actions.openTab`）：
   - 按名字找 workspace：名字是 App 指定的 workspace，没指定就用目录名。找到就放进去，没有就新建一个。所以两个同名目录会进同一个 workspace。
   - 队伍的会话不走这一步，按第 5.8 节开页签、分屏。
5. 等 agent 准备好，最多 30 分钟（读屏看到空的输入框，第 5.2 节）。碰到信任目录之类的对话框，就作为 `dialog` 交互交给用户。等不到就不发首条消息，只记日志。daemon 停了（环境不再跟着 herdr）也不再等。
6. 启动参数管不到的设置（Codex 的强度）先打成命令，再发首条消息，连同欢迎页里选的图和文件（2026-11-04），开始增量读对话记录。

恢复会话时，这个会话已经在某个窗格里开着，就不再开一份（`Actions.openAlready`）。

### 7.2 收编用户自己开的会话

- daemon 跟着 herdr 的事件和快照走，看到有 agent 的窗格，就用 agent 适配器认出它的会话 id，开始读对话记录。
- 这类会话在 App 里和 Bonfire 启动的一样能看、能发消息、能中断、能看终端。它们没有 hook。终端对话框靠读屏和按键，Claude 的表单还从对话记录取整组题目，Codex 的异步提问按第 7.4 节处理。
- 什么都不改：不注入 hook、不改焦点、不改尺寸、不写配置。

### 7.3 发消息

- 详见 `protocol.md` 第 8 节。
- 要点：
  - 每条消息带 `client_msg_id`，重试沿用原编号。结果不确定时先查对话。
  - 打字前读屏，检查对话框和草稿。画面无法识别时，用户可选「仍然发送」或「看终端」。
  - 按回车后继续持有会话的打字锁，最多核对约 5 秒。对话记录出现原话、agent 开始工作，或输入框可见且原话已离开，才回送达。按未知画面发送时只采信前两项。重发先查记录，原话还在框里就只按回车。
  - agent 在忙时照样能发，由 agent 自己排队（三种 agent 都支持）。
  - 排着队的消息要看得见（`protocol.md` 第 6.5 节）：会话页底部显示「排队中」的气泡；agent 中途收下的，显示在那一轮里，标「中途补充」；等到这一轮结束才发出的，成为下一轮的开头。
  - 排着队的消息可以「立即发送」「撤回」（Claude 2026-11-02，Codex、Pi 2026-11-03）。各家能做的不一样，daemon 在 `AgentInfo.actions` 里报，App 按它显示菜单。
- 判断草稿要用带颜色的读屏：agent 输入框里灰色的建议文字不算草稿，纯文本里分不出来。规则参考 Ovis 的 `claude-input.ts`（MIT）。

### 7.4 回答交互

三种来源，客户端看到的是同一种卡片：

| 来源 | 什么时候 | 回答怎么交回去 |
| --- | --- | --- |
| hook | Bonfire 启动的 Claude，并且 hook 在等远程的回答（第 8.2 节） | 结构化地交回：hook 输出 JSON，agent 继续 |
| 读屏 | 没有 hook 等待回答时出现的终端对话框或 Claude 提问表单（第 8.2 节） | 通用对话框重读屏幕、核对 `rev` 后按键。Claude 表单核对当前题和选项，每按一键都重读 |
| 对话记录 | Codex 问了接着干的异步提问（`INTERACTION_VIA_TRANSCRIPT`，`internal/daemon/asks.go`） | 回答作为一条消息发过去 |

队伍里 Worker 的卡片先交给它的 Leader（第 5.8 节）。

### 7.5 看终端

- 默认是镜像：转发 herdr 的观察流，不改窗格尺寸。
- 手机可以选择接管，接管后尺寸跟着手机。规则见第 8.4 节。

### 7.6 会话里的其它操作

往窗格里写的，都由 App 发请求、hub 转给 daemon、daemon 读屏核对后按键或打命令，写入前照样检查（第 8.5 节）。改名、静音、归档、换 emoji 只改 hub 上的摘要（`internal/hub/titles.go` 这些），不碰窗格。分发都在 `internal/hub/clients.go`。细节在 `protocol.md`：

| 操作 | 做了 | 见 |
| --- | --- | --- |
| 换模型、强度、权限模式，压缩 | 2026-11-01 | `protocol.md` 第 8.3 节 |
| 结束会话、恢复会话 | 2026-11-01 | `protocol.md` 第 8.3 节、`features.md` 第 5 节 |
| 发图、视频、文件；看对话里的图和 agent 发来的文件 | 2026-11-01 | `protocol.md` 第 8.1、8.1.1 节，`features.md` 第 4 节 |
| 从某一句重来 | Claude 2026-11-02，Codex、Pi 2026-11-03 | `protocol.md` 第 6.6 节 |
| 后台任务：列出、停掉 | 列出 Claude 2026-11-02、Codex 2026-11-03；停掉 2026-11-03。Pi 没有后台任务 | `protocol.md` 第 6.7 节 |
| 改动页（git 看目录里改了什么）、`@` 补全文件路径 | 2026-11-02 | `protocol.md` 第 8.3 节 |
| 端口转发：在 App 里打开 agent 在电脑上起的网页 | 2026-11-02 | `protocol.md` 第 9.6 节，限制见第 13.5 节 |
| 改名（`SetSessionTitle`）、静音、归档 | 2026-11-04、11-05 | `protocol.md` 第 5.5、5.7 节 |
| agent 干活时插话也能带图（`Turn.interjection_attachments`） | 2026-11-04 | `protocol.md` 第 6.1 节 |
| 跟 Keeper 说（`AskKeeper`）、解散队伍（`StopTeam`）、接管 Worker（`TakeOver`） | 2026-11-05 | 第 5.8 节，`protocol.md` 第 5.7 节 |
| 看板上拖卡片（`MoveCard`） | 2026-11-06 | 第 5.7 节，`protocol.md` 第 11.11 节 |

- 只有 owner 设备能新建、结束会话，接管终端，转发端口，回到电脑，更新电脑，加电脑和设备（`CreateInvite`），改首页规则，跟 Keeper 说、解散队伍、接管 Worker（第 13.2 节）。

## 8. 交接规则

市场上的同类产品都没把这件事定清楚，这是 Bonfire 的重点。

### 8.1 人在不在电脑前

第一版**不判断**人在不在电脑前，原因有三个：

- herdr 不提供「有没有客户端连着、有没有人在打字」的接口（上游的 issue 已经关闭为不做）。只能靠进程列表、系统空闲时间这类间接信号去猜，猜错的代价是卡住电脑，或者漏掉推送。
- 用 bypass 模式（`--dangerously-skip-permissions`）时，权限确认基本不出现。需要拦截的只剩提问和计划审批，次数少，而且本来就是要人拿主意的时候。
- 电脑前的人随时能把交互收回来（第 8.2 节）。

第一版只用一个可靠的信号：**在 herdr 里看过**。判断方法是窗格从 `done` 变成 `idle`，而 Bonfire 没碰过它。这个信号用来决定「一轮做完」要不要推送（第 9.1 节）。

后来加了两个（2026-11-02、11-03，`ui-research.md` R16），也只用来决定推不推「做完了」，不用来拦交互：

- 在手机上点了「回到电脑」；
- **系统空闲时间**：键盘鼠标最近动过，算电脑前有人。hub 推之前问那台电脑（`protocol.md` 第 11.9 节）。macOS、Windows 能知道；WSL 环境用它所在的 Windows 的；Linux 不知道，当作没人。

以后还可以再加：

- 焦点在哪个窗格；
- 有没有 herdr 客户端进程；
- 终端的最后输入时间。

### 8.2 交互：两边同时等，还是拦截

2026-10-30 在 Claude Code 2.1.308 上实测，结果分两类：

- **权限确认和计划审批**（PermissionRequest hook）：hook 在等的时候，终端里的对话框**照常显示**。两边同时等，谁先答算谁的：
  - hook 先答（手机或 Telegram）：终端里的对话框自己收起，显示「Allowed by PermissionRequest hook」。
  - 电脑上先答：Claude 照常往下走。daemon 发现以后让 hook 退出，并撤销各端的卡片（第 5.3 节）。
- **提问**（AskUserQuestion，走 PreToolUse hook）：hook 在等的时候，终端里**只有**「running PreToolUse hook」的转圈，不显示问题。所以只能二选一：
  - **拦截**：hook 等远程的回答，答案结构化地交回 agent。
  - **旁听**：hook 不等，终端照常显示问题。手机上也能答，答法是先核对屏幕，再按键。

规则如下：

| 情况 | 做法 |
| --- | --- |
| 权限确认、计划审批 | 两边同时等，先答者生效。hook 一直等到有回答，或者电脑上答了 |
| 提问，Bonfire 启动的会话，并且至少有一端能回答（有在线的 App 或命令行客户端、有推送设备，或者串联它的汇聚 hub 那边有这样的端；M3 以后还有绑了的 Telegram）；或者是一个 Worker，它的卡片有 Leader 来答（第 5.8 节） | 拦截 |
| 提问，电脑前的人想自己处理 | 在终端里按 Esc。Claude 打断这一轮，并给 hook 发 SIGTERM，daemon 发现后撤销卡片。然后在终端里接着说 |
| 提问，用户在 App 里点「交给电脑」 | hook 放行，这次提问留在终端里回答 |
| 提问，拦截超过上限（默认 30 分钟） | hook 卡过期。daemon 读到这次提问的终端表单后，可以发读屏卡 |
| 没有任何一端能回答 | 不拦截，终端照常弹框 |
| daemon 或 hub 连不上 | 不拦截（原则 3） |
| 用户自己开的会话（没有 hook）；herdr 冷重启后恢复的会话（第 5.2 节）；Codex（第一版不注入 hook） | 旁听 |
| Pi | 旁听：读屏发现对话框，用按键回答（第一版不加载扩展，见第 5.3 节） |

- 旁听下也能在手机上回答，只是靠按键，多选题、自己填的回答、打回计划时写的意见没那么顺。
- Claude 提问的 hook 接管时，先让已有读屏卡过期。旁听时从仍在等待的调用取整组题目。读屏先裁掉右侧面板，认出匹配的表单就立即出卡。只看到调用时先等 3 秒，给 hook 时间接管。调用结束或普通输入框回来就收卡。读屏回退和逐键核对见 `protocol.md` 第 7.4 节。
- 可以考虑：拦截提问时在 herdr 里弹一条通知，告诉电脑前的人「这个问题已经发到手机上，按 Esc 可以收回」。

### 8.3 先答者生效

- hub 对每个交互做比较并交换（compare-and-swap），只有第一个回答生效。
- 其它端立刻收起卡片，显示「已在 某设备 上回答：允许」。Telegram 里那条消息也会被改成这样。
- 用户在电脑上自己处理了旁听卡片，daemon 看到对话框消失，或看到 Claude 的提问调用已经结束，就报 `InteractionClosed{reason: answered_locally}`。各端显示「已在电脑上处理」。
- 晚到的回答收到 `already_resolved`，里面带着是谁、答了什么。

### 8.4 终端：镜像、接管、放手

Web 和两个 App 都从 herdr 会话页打开终端。Web 用 xterm.js 画远端网格，桌面布局把终端放在会话格里，离开时先放手再退订。无界面运行时会话没有这个入口。

| 规则 | 说明 |
| --- | --- |
| 默认镜像 | 不改窗格尺寸，可以有很多端同时看 |
| 接管要用户点 | 接管后窗格变成手机的尺寸，agent 按手机宽度重新排版。接管期间，电脑上这个窗格的尺寸被锁住 |
| 只有一个驾驶者 | 后接管的设备抢到，前一个退回镜像，显示「被 某设备 接管」 |
| 被电脑上的程序占着 | 先镜像，问用户要不要强行接管 |
| 离开就放手 | 离开终端页立即放手。App 进后台 25 秒后放手；25 秒内回来就不放 |
| 断线兜底 | 连接断了，hub 等 25 秒宽限期再放手；daemon 75 秒没收到保活，也自己放手 |
| 放手后 | 窗格回到电脑上的尺寸，agent 重新按电脑宽度排版。herdr 要等电脑上有客户端连着、重新画屏时才恢复尺寸；电脑上没开 herdr 时，窗格先保持手机的尺寸，等下次打开 herdr 时恢复 |

其他 agent 的控制流跟随原窗格和终端，切换会话或一次识别失败时继续转发。第二台设备接管同一个终端时只更新尺寸。Codex 默认模式发现归属待确认时结束已有控制流。Codex 页脚模式每次接管都重新核验归属，失败时拒绝接管，后续快照确认归属丢失时结束已有控制流。一次宿主快照读取失败时保留上次的绑定。

daemon 按入队顺序转发输入、调整尺寸及滚动。队列按需分配，上限是 32,768 条命令和 2 MiB 输入，可容纳 1 MB 粘贴。积压至少 64 条且连续 2 秒没有写入进展，或新命令会超过任一上限时，daemon 记录原因，并以 `terminal_input_failed` 结束该控制流。

控制进程退出时，会话仍在线就退回镜像。客户端关闭时，daemon 先请 herdr 交还控制权，最多等 2 秒。

### 8.5 写入前检查

每次往窗格里写之前，daemon 按顺序检查。任何一项不过，就什么都不写，返回原因：

1. **窗格身份**：窗格还在，里面还是同一个进程，agent 会话 id 没变。Agy 写入前重新调用 `pane.get` 核对 herdr 当前上报的 id，并核对进程号。
2. **对话框**：没有对话框占着键盘。回答通用对话框时核对 `rev`，回答 Claude 表单时逐键核对题目、选项和终端状态。
3. **草稿**：输入框里没有电脑上没发出去的字。发消息时，能确认是 Claude 退回的 Bonfire 消息，就先逐步清空，再发新的。

发消息时，若没有识别到对话框或输入框，用户可确认「仍然发送」。daemon 再核对屏幕和会话，只有 herdr 未报阻塞、且没有已知待回答的卡片时，才按空输入框发送。

发消息或打字回答异步提问后，再按 `protocol.md` 第 8.1 节核对送达。原文仍在框里时，1.5 秒后可补一次回车，粘过图片则等 2 秒。出现面板或收到中断就停手。核对超时会保留终端里的草稿，并把结果按消息 ID 记住。

### 8.6 warp：换设备接着做

「无缝衔接」靠下面几件事：

- **进度在 hub 上**：每个会话看到哪了、有哪些待处理的交互、终端是镜像还是接管，都存在 hub。换一台设备打开，就停在同样的位置。
- **草稿跟着走**（2026-11-02 做了）：
  - 在一台设备上没发出去的字，打字停 1 秒存到 hub，放在会话摘要里，随 `fleet` 推给所有设备；在另一台设备上打开同一个会话就接着写，会话页正开着也会换成别处后改的。
  - 按设备自己的钟比，最后改的算数。发出去、删光以后留一个空草稿和它的时间，别处更早的旧字不会再回来。
  - Bonfire 中断 Claude 时，Claude 可能把原消息退回终端输入框。daemon 能确认是自己刚发的字时，请 hub 收到同步草稿里。hub 原来的草稿为空或文字相同才接收。接收后 daemon 才清终端输入框。
  - 首页会话行上标「草稿」。
  - 只同步文字，附件不跟着走。协议见 `protocol.md` 第 8.4 节。
- **推送和 Telegram 里的链接直达会话**：`bonfire://warp/<hub_id>/<machine_id>/<env_id>/<session_id>`，停在第一条没看过的位置。
- **「回到电脑」**（2026-11-02 做了）：会话页菜单里点一下，就做三件事：
  - 放开终端接管，不管是哪台设备在驾驶；
  - 把这个会话里正在拦截的交互（来自 hook 的卡片）交回终端。读屏来的卡片本来就在终端里，不动；
  - 让 herdr 切到这个窗格，连同它的工作区和标签页。协议上这一步可以不做，App 里总是做。

  做完 App 提示一句，比如「电脑上已切到这个会话 · 1 个问题交回终端」。这是 Bonfire 唯一会主动改 herdr 焦点的操作，而且必须由用户点。协议见 `protocol.md` 第 9.4 节。
- **命令行**：在电脑上运行 `bonfire warp [会话]`，把本机 herdr 切到那个会话。
  - 不带参数时，列出最近被别的设备操作过的会话（发消息、按键、回答卡片、接管终端），带序号。
  - 参数可以是序号、会话 id、窗格 id、agent 会话 id 的开头，或者标题、工作区名里的字。
  - 只管运行它的那个环境：Windows 上 WSL 里的会话，要在 WSL 里运行。

## 9. 推送

### 9.1 什么时候推

决策在 hub：

归属待确认的会话及其卡片暂停通知，也不计入后台摘要。已有的手机待答通知按 `protocol.md` 第 13.2 节撤回。

| 事件 | 规则 |
| --- | --- |
| 需要你 | 立即推。拦截下来的交互在终端里不显示，人在电脑前也答不了，所以不等。一个会话只挂一条，读屏来的对话框在电脑上一题题答、打字，不会每变一下就推一次（2026-11-02 用户手机连震十几下后改的，`protocol.md` 第 13.2 节）。<br>卡片出来时，有一台能回答的设备正在前台开着这个会话的页面，就不推：人看着呢（2026-11-03，`ui-research.md` R5）。这一页没人开着满 60 秒、卡片还在等，再推，免得放下 iPad 走开以后没人知道。<br>每台设备能关掉「需要你」的推送（`PushPrefs.mute_needs_you`） |
| 一轮做完 | 等 60 秒。这期间在任何一端看过（包括在 herdr 里看过）就不推；到时候状态已经不是「完成未看」（又开了卡片、又在干活、agent 退出了）也不推（`internal/hub/push.go`）。设备偏好里可以选「不推」「只推耗时长的」（默认，2 分钟以上，每台设备能改：`PushPrefs.long_turn_seconds`）「总是推」。<br>在一台设备上点了「回到电脑」，之后 30 分钟这台设备不推「做完了」（人在电脑前，`ui-research.md` R16）；App 再回到前台（离点的时候超过 1 分钟）就恢复。「需要你」照推。<br>**电脑前有人**也不推（2026-11-03）：推之前问会话所在的那台电脑，键盘鼠标 2 分钟内动过、而且是这一轮开始 15 秒以后动的，就算有人（第 8.1 节）。2 分钟加上等的 60 秒，正好是结束前 1 分钟以内还在用；开这一轮时按的回车不算。每台设备的通知设置里可以关掉这一条（打开「电脑前有人时也通知」） |
| 静音的会话（`SetSessionMuted`，只能按会话静音） | 卡片照推；「做完了」只在它等你时推。首页上不等你时算「安静」（`internal/hub/attention.go` 的 `pushesTurnDone`、`pushesCard`） |
| 看板上的会话（第 5.7 节） | 同静音：卡片照推，「做完了」只在等你时推 |
| 队伍 | Leader 管着的 Worker 不推：它的卡片先给 Leader（`handled_by`），「做完了」也不推。卡片转到用户、或者用户接管了它以后照推（第 5.8 节） |

### 9.2 推送渠道

| 渠道 | 说明 |
| --- | --- |
| Android | FCM 高优先级的数据消息，由 App 自己生成通知，通知上可以直接带「允许 / 拒绝」按钮。按了按钮，App 在后台临时连上 hub 把回答发出去。国内网络下（手机开着代理），推送的长连接（`mtalk.google.com`）直连就通，但申请推送 token 要连 `*.googleapis.com`，代理规则里要让它走代理（2026-10-31 真机实测，第 17 节第 10 条）。另有摘要推送，给常驻通知、小组件、快捷设置磁贴用（`protocol.md` 第 13.4 节、`m4.md`） |
| iOS | APNs，需要付费的 Apple 开发者账号。hub 用 `.p8` 密钥签 JWT，经 HTTP/2 推送（`internal/push/apns`）。通知由 App 的通知扩展改写、加按钮，按钮在后台临时连上 hub 回答，和 Android 一样（`protocol.md` 第 13.3 节）。hub 没配 APNs 密钥时，iOS 设备收不到 App 推送（M3 做了以后改发 Telegram，绑了的话） |
| Telegram | 本身就是一个推送渠道（第 10 节，M3 还没做） |
| App 在前台时 | 直接走 WSS，不另外推。App 进后台时告诉 hub（`protocol.md` 第 13.1 节） |
| 桌面 | owner 可按空间打开「优先桌面通知」。对「要你回答」和「新进展」，hub 在偏好允许且有在线、解锁、就绪的后台桌面时，只向其中一台送事件。未选中桌面时照旧推手机。见 `protocol.md` 第 13.6 节 |

- 一个人有好几个渠道时，按设备偏好决定。默认：有能用的 App 推送就不再发 Telegram；没有就发 Telegram（M3 做了以后）。
- 一个会话在手机上只留最新的一条：「需要你」来了，App 撤掉同一个会话还挂着的「做完了」（`ui-research.md` R5）。
- iPhone 锁屏和灵动岛上的实时活动也走 APNs，和通知分开：整台手机一个，App 在后台时由一个 hub 更新、开、结束（`protocol.md` 第 13.5 节，`m4.md`）。
- 推送正文只写必要的内容（会话名和一句话），细节在 App 里看。
- 推送凭据（FCM 服务账号、APNs 密钥）放在 hub 的配置里。开源以后，自己部署的人用自己编译的 App 和自己的凭据。要不要做一个公共的推送中转，以后再说。

## 10. Telegram

**还没做**（M3）。2026-11-03 用户定往后放（`features.md` 第 5 节），仓库里还没有 Telegram 的代码。下面是设计；Bot API 的私聊话题、按钮、流式草稿 2026-10-30 实测过（第 17 节第 6 条）。

- 用长轮询，不需要入站端口。
- **绑定**：
  - `firelink telegram link` 生成一个 `/start <一次性码>` 的链接，打开后把你的 Telegram 账号绑到 hub。
  - bot 只接受已绑定账号的消息，其他人发的一律忽略。
- **布局**：一个会话一个话题，用和 bot 的私聊话题（已实测）。另有一个总览话题，汇总所有「需要你」。
  - bot 要先在 BotFather 里打开话题模式。打开后 `getMe` 返回 `has_topics_enabled: true`，`createForumTopic` 可以直接对私聊建话题。
  - 话题名可以随时改（`editForumTopic`），状态就写在话题名开头，比如「🔴 需要你 · 项目名」「🟢 完成 · 项目名」。话题图标的颜色只能从 6 种固定颜色里选，建话题时定下以后改不了，所以不拿它表示状态。
  - 话题里发的消息带 `message_thread_id`，hub 靠它找到对应的会话。
- **一轮一条消息**，原地更新：
  - 开头是用户的那句话；
  - 中间折叠成一行，形如「工具 5 · 思考 1 · 4 分 17 秒」；
  - 最后是回答。
  - 太长的截断，附一个打开 App 的链接。
- **交互**：
  - 用内联按钮回答。按钮里带交互 id，所以旧消息上的按钮不会误答新的交互。
  - 在别处答了，就把那条消息改成「已在 某设备 上回答」。
  - 同一个按钮可能被连点几次。第二次起回「已经回答过了」，不要再改消息（内容没变时 Telegram 会报错）。
- **实时输出**：用流式草稿 `sendMessageDraft`（已实测，私聊话题里能用）。
  - 草稿只是 30 秒的临时预览，一轮结束后要再发一条正常消息才会留下来。
  - 同一个 `draft_id` 的更新有动画，换了 id 就直接替换。
  - 带 `can_stop: true` 时，草稿下面有一个「停止」按钮。用户按了以后 bot 会收到 `stopped_message_generation`，hub 把它当成「中断这个会话」。
- **发消息**：在话题里直接回复文字，就是发给那个会话。被拒绝时（有草稿、有对话框）回复原因。
- **命令**：`/new`（新建会话）、`/list`、`/stop`（中断）、`/screen`（当前屏幕，以等宽文本显示）。
- **每个 hub 自己决定开不开 Telegram**。公司的 hub 不开，不然公司数据会经过 Telegram。

## 11. 多 hub

> 2026-11-29 起按「空间」做：一个 hub 一个空间，互不并表；不在公司网络时经个人 hub 中转。见 `spaces.md`。下面第 11.2 节「把远端 fleet 并进来」的做法过时，新部署不用。

### 11.1 客户端连多个 hub（现状）

- **客户端里存一组 hub**：每个有地址、token、名字，可选证书指纹。
  - 同时连所有 hub，连得上哪个就显示哪个。
  - 连不上的显示为灰色，带最后一次缓存的数据：
    - 「电脑」页里 hub 的标题上有个点，绿是连着、黄是在重连、灰是连不上、红是被拒绝；下面一行说明，比如「连不上，显示的是 14:15 的缓存」，旁边可以马上重连。「现在」顶上一行「work 连不上，那边 2 台电脑的会话没算进来 ›」（2026-11-03 布局重构以前，这些在首页电脑标题旁的 hub 标签上，`layout.md` 第 3.4 节）；
    - 不挂常驻的提示条（人在外面时，公司的 hub 本来就连不上）；被拒绝的（要重新配对、要升级）还是挂提示条；
    - 它的电脑不算进「在线」，会话不显示「工作中」「需要你」这些实时状态，也不算进「现在」；它的卡片不显示（答不了）。
  - 不用判断自己是在内网还是外网。
- **所有 id 都带上 `hub_id` 前缀**，见第 6.1 节。
- **一台机器只属于一个 hub。**
- **推送和 Telegram 都由各个 hub 自己发。** App 给每个 hub 分别注册推送。串联来的机器由汇聚 hub 推（第 11.2 节）。
- **分开放的部署**：
  - 一个网络里单独放一个 hub，那个网络里机器上的 daemon 连它。
  - 手机只在那个网络里能看到它。
  - 这个 hub 的数据不经过别的 hub。
  - 要让别的网络也能看到它，用下面的 hub 串联。
- **公司 hub（2026-11-02 定，第一版）**：
  - 公司内网的一台 Linux 服务器上单独跑一个 firelink，用自签证书（第 13.1 节），地址是内网 IP。
  - 公司的 macOS、Linux、Windows（含 WSL）电脑上的 daemon 都连它。代码和对话记录只留在公司的 hub 上，不经过个人 VPS 上的 hub。
  - 手机、平板在公司网络里，或者开着公司 VPN 时，直接连公司 hub。App 本来就能同时连好几个 hub，「电脑」页按 hub 分组列出电脑。
  - 第一版不推送：公司服务器上不放推送密钥，在 App 里看。
  - 不在公司、又没开 VPN 时看不到公司的电脑。用 hub 串联补上（第 11.2 节，2026-11-03 做了），走 tailcat。
  - 部署步骤见 `deploy.md` 第 6 节。

### 11.2 hub 串联（传火）

把两个 hub 接起来，让一个 hub 的客户端也能看到、操纵另一个 hub 上的环境。命令 `firelink link`（界面叫「传火」，承 firelink 传火祭祀场的彩蛋），代码里叫 `hublink`。2026-11-03 做了，协议见 `protocol.md` 第 11.7 节，部署见 `deploy.md` 第 7 节。

- **两个角色**：
  - **汇聚 hub**：客户端连的那个 hub。它主动连出到远端 hub，把远端的 fleet 并进自己给客户端看。链路握在它手里，随时能断。
  - **远端 hub**：被串联的那个 hub，提供自己的环境。它签发一个 link token 给汇聚 hub，决定对方能看到哪些环境，随时能吊销。
- **复用机器连接的协议**：远端 hub 对汇聚 hub 来说就是一个「超级 daemon」，一次暴露好几台机器。
  - 远端 hub 像 App 一样跟着自己的 fleet，把看到的变化按 daemon 的样子报上去：环境、会话列表、条目、交互、实时输出、终端流。条目从它自己存的那份里按页发，汇聚 hub 按游标续传。
  - 汇聚 hub 给每台远端机器一个自己的机器连接对象，都走这一条链路。其它代码按机器转发，不用知道它在别的 hub 上。
  - 和 Windows 上的 daemon 替 WSL 环境转发（第 12.2 节）是同一个套路，只是搬到两个 hub 之间、走网络。

**在客户端那边怎么出现**（2026-11-03 定）：

- 远端 hub 的机器出现在汇聚 hub 的 fleet 里，和汇聚 hub 自己的机器并列。机器 id 写成 `<远端 hub_id>:<远端的机器 id>`，环境、会话 id 不变。
- 所以客户端还是按汇聚 hub 的 `hub_id` 存，键的格式不变（第 6.1 节）。推送、`bonfire://warp/…` 链接也都指向汇聚 hub。
- `Machine.hub_id`、`hub_name` 标出它其实属于哪个 hub：App 在电脑标题旁标远端 hub 的名字，带一个链接记号，点开写「经 某 hub 传火」。点的颜色是汇聚 hub 那条连接的。
- 原来的设想是「串联来的环境在客户端那边仍挂远端 hub 的 `hub_id`」。改成上面这样，是因为一条连接上只有一个 `hub_id`，客户端按 hub 存的结构、会话页、推送都不用改。
- App 同时配对了两个 hub 时（人在公司），同一台电脑会来两份：远端 hub 连得上就只显示直连的那份；连不上就显示串联来的那份。卡片、筛选的数字、欢迎页的电脑也按这个去重。

**存、算、推**：

| 什么 | 怎么做 |
| --- | --- |
| 条目、轮次 | 汇聚 hub 也存一份，和自己的机器一样（第 5.4 节），链路断了也能看历史。轮次用同一套代码折叠，结果一样。远端 hub 的那份是源头 |
| 统一状态 | 汇聚 hub 自己算。远端的已读时间随会话列表带过来，取较晚的；在汇聚 hub 上标为已看，也转给远端 hub |
| 设置和用量 | 模型、强度、权限模式、上下文、花费、账号随会话列表原样带过来；机器的 `usage` 随机器带过来 |
| 交互 | 汇聚 hub 先比较并交换，再转给远端 hub；远端 hub 再比较并交换一次，由它说了算。远端那边的设备先答了，汇聚 hub 收到 `already_resolved`，改成显示那台设备 |
| 推送 | 汇聚 hub 发，规则和自己的机器一样（第 9 节）：远端上报的条目和交互就是「该推了」的信号。手机的推送注册只在汇聚 hub 上，远端 hub 不放推送密钥 |
| 能不能回答 | 汇聚 hub 把自己有没有能回答的端（在线的 App、推送设备）告诉远端 hub（`LinkState`）。远端 hub 把它算进第 8.2 节的「至少有一端能回答」：只有汇聚 hub 那边有人时，提问照样拦截，不交回终端 |
| 草稿 | 只在汇聚 hub 上同步，不转给远端 hub |
| Telegram | 由汇聚 hub 的 bot 发（它有全部状态，M3 还没做）。远端 hub 不开 Telegram（第 10 节） |
| 更新电脑 | 「电脑」页的「更新到 build N」经链路交给远端 hub，用的是远端 hub 上发布的 build |

- 远端 hub 自己也配了推送、手机又直接配对了它时，同一件事会推两次。所以远端 hub 不配推送。
- 不想让公司的对话记录存到个人 hub 上，就不要串联，或者只授权需要的环境。断开（drop）或吊销以后，汇聚 hub 把这些机器连同条目一起删掉。

**授权范围**：

- 远端 hub 上 `firelink link token <名字> -env <机器>[/<环境>]…`：机器写名字或 id，签发时换成 id，改名不影响。
  - `-all`：全部机器，以后配对的也算。
  - `-limited`：链路当 limited 设备用，能看、答卡片、发消息，不能新建、结束会话，接管终端，转发端口，回到电脑，更新电脑（第 13.2 节，`linkPeer.HandleRequest`）。不加就是 owner。
- 只授权远端 hub 自己的机器。它自己串联来的别的 hub 的机器不往下传，不做多级串联。
- 范围存在 token 上。要改范围就重新签一个，再吊销旧的。
- hublink token 只能连 `/v1/hublink`：拿它连 `/v1/client`、`/v1/daemon` 或调 HTTP 接口都被拒。

**配置和命令**：

| 在哪 | 做什么 |
| --- | --- |
| 远端 hub | `firelink link token …` 打出一个一次性码（10 分钟）和要填进汇聚 hub 配置的 `url`、`pin`。`firelink devices` 列出每个 hublink 能到哪；`firelink revoke <设备 id>` 吊销，运行中的 hub 30 秒内断开链路（4410） |
| 汇聚 hub | `config.toml` 里一段 `[[links]]`：`name`、`url`、自签证书的 `pin`，可选 `token_file`（默认 `<data_dir>/links/<名字>.token`）。走 tailcat 时 `transport = "tailcat"`（默认 `direct`），加上 `tailcat_address_file`，可选 `tailcat_port`（默认 8443）、`tailcat_bin`（默认 PATH 里的 `tailcat`）。加完重启 firelink（`cmd/firelink/config.go` 的 `LinkConfig`） |
| 汇聚 hub | `firelink link add <名字> <一次性码>`：换到 token，存进 `<data_dir>/links/<名字>.token`（0600）。token 不打印、不进配置文件 |
| 汇聚 hub | `firelink link list` 看每条链路连没连上、连的是哪个 hub；`firelink link drop <名字>` 断开并删掉它的机器，`firelink link up <名字>` 恢复。运行中的 hub 几秒内跟上 |

- 链路的状态和最近的错误记在汇聚 hub 的库里。吊销后汇聚 hub 不再拿旧 token 重连，等新的。
- 远端 hub 是自签证书时，汇聚 hub 按指纹认它（第 13.1 节），和 daemon 一样。

**两种传输**：

| 传输 | 什么时候用 | 怎么连 |
| --- | --- | --- |
| 直连 WSS | 远端 hub 有能连到的地址 | 汇聚 hub 连 `wss://<远端 hub>/v1/hublink`，带 link token，和 daemon 连 hub 一样 |
| tailcat | 远端 hub 在 NAT 后面、没有公网 IP | 两个 hub 之间先用 tailcat 打一条用户态隧道（WireGuard 数据面，DERP 打洞兜底，不要账号、root 或 TUN），WSS 的 hublink 跑在隧道转发出来的本地端口上 |

- tailcat 是 `tailscale/tailcat`（BSD-3-Clause），作为单独的程序运行，firelink 里没有它的代码：
  - 远端 hub 那台机器上，用 `tailcat genkey` 存一把固定的钥匙，`tailcat serve <hub 的端口>` 常驻（自己写一个 systemd 服务），拿到一个固定的 `tc…` 地址；
  - 汇聚 hub 按 `[[links]]` 自己起 `tailcat forward <地址> 0:<端口>`，读出它听的本地端口，再连上去；隧道断了就重起。
- **`tc…` 地址里含密钥，是机密**：放在汇聚 hub 上一个单独的文件里（`tailcat_address_file`），不打印、不记日志（日志里出现的 `tc…` 都会被遮住）、不发给 App。tailcat 只认命令行参数里的地址，所以同一台机器上的其他用户用 `ps` 看得到它：汇聚 hub 那台机器上不要有不信任的用户。
- 2026-11-03 只用一个假的 tailcat（测试程序自己转发 TCP）测过这条路；真的 tailcat 还没在两台机器之间跑过。

**随时断掉**：链路由汇聚 hub 发起、持有。`firelink link drop <名字>` 立刻关掉这条连接，远端 fleet 从客户端消失，远端 hub 退回只服务自己的客户端。

**信任和同意**：串联一个 hub，等于汇聚 hub（连同它的客户端）被远端 hub 信任到所授权的范围——远端 hub 不再单独认证终端客户端，而是信任汇聚 hub 这个中继。所以两边的 hub 各自同意：远端 hub 签 token、定范围、能吊销；汇聚 hub 决定连不连、连谁。**只串联你自己运维、或已获对方授权串联的 hub。**

- 远端 hub 上显示「已在 某设备 上回答」时，设备是这条链路（签 token 时起的名字），不是汇聚 hub 那边具体哪台手机。

**公司 hub**（2026-11-02 用户定）：个人 VPS 上的 hub 当汇聚 hub，公司 hub 当远端 hub，两者之间走 **tailcat**，不走直连 WSS。公司 hub 在内网、没有公网地址，tailcat 打洞不用在公司防火墙上开端口，也不用账号、root 或 TUN。

- hublink 跑在隧道转发出来的本地端口上，照样是 TLS：汇聚 hub 按指纹认公司 hub 的自签证书。
- 公司 hub 签的 `hublink` token 只给它愿意露出去的环境，随时能吊销；汇聚 hub 随时能断。
- 推送由个人 hub 发，公司服务器上仍不放推送密钥。

**以后再做**：

- App 里 owner 的开关（断开、恢复一条链路）：要把链路列进 fleet、加一个请求，两个 App 各做一个开关。现在用命令。
- 多级串联（远端 hub 再把它串联来的机器往下传）。
- 队伍（第 5.8 节）：现在不经过链路，开在串联来的电脑上的、从那边来的 `bonfire team` 都回 `unsupported`。

## 12. Windows 和 WSL

### 12.1 Windows 原生

- daemon 是 Windows 版的 `bonfire.exe`。
- **在用户登录时启动**（任务计划程序），不做成 Windows 服务。原因：herdr 和 agent 都跑在用户的登录会话里，Windows 服务在另一个会话里，够不着。
  - 任务用当前用户、普通权限（不提权）运行，去掉默认的 72 小时上限，失败了 1 分钟后重启。
  - 任务运行的是 `bonfirew.exe`：安装时把 `bonfire.exe` 复制一份，改掉 PE 头里的子系统标记（控制台改成图形界面），这样登录时不弹黑框。它没有控制台，日志写到 `daemon.log`。
  - hook 用的还是控制台版的 `bonfire.exe`。hook 命令里的路径用正斜杠，Git Bash、cmd、PowerShell 都认。
- **连 herdr**：herdr 在 Windows 上用的是命名管道（第 5.2 节），Go 用 `go-winio` 连，已实测。
  - 只有同一个账号能连。
  - 如果 herdr 是以管理员身份运行的，普通进程连不上，报 `Access is denied`。这时 daemon 要提示用户：用普通权限运行 herdr，或者给 herdr 加 `--allow-unelevated-clients`。
  - 注意：SSH 登录进来的会话默认是管理员权限，从 SSH 里启动的 herdr 也就是管理员权限。
- **hook**：hook 也是 `bonfire.exe hook`，同样用命名管道连本机 daemon（`protocol.md` 第 12.1 节）。
- **窗格身份检查**：Windows 上读不到别的进程的环境变量，改用「进程号 + 进程启动时间 + agent 会话 id」。herdr 的进程信息里没有启动时间，daemon 自己用 `GetProcessTimes` 取。
- **子进程**：观察流、接管这些 herdr 子进程用 `CREATE_NO_WINDOW` 启动，不弹黑框。
- **不能从 SSH 里拉起常驻进程**：SSH 会话断开时，从它启动的进程会被一起杀掉。daemon 只从任务计划程序启动；远程运维时要用 WMI 创建进程。
- **herdr 在 Windows 上的已知限制**：
  - herdr 自己的跨机器转发（`--machine`）在 Windows 上坏了（上游 issue #5128）。不影响 Bonfire，因为 daemon 在本机直接连。
  - 官方文档说 Windows 上不支持 `terminal attach`，但观察流和接管在 Windows 上实测都能用（0.9.4-preview，2026-10-30）：从 SSH 或 Go 的子进程里都能起，帧格式和 Unix 一样。
  - herdr 的 Claude、Codex、Pi 集成在 Windows 上都能用。
- **Pi 的会话文件**：在 `%USERPROFILE%\.pi\agent\sessions\` 下，目录名是工作目录把 `:` 和 `\` 换成 `-`、两头加 `--`，比如 `--C--Users-me--`。

### 12.2 WSL

- **启动**：Windows 上的 daemon 用 `wsl.exe -d <发行版> -e sh -lc 'exec $HOME/.bonfire/bin/bonfire env --stdio --id $0' wsl:<发行版>` 拉起 WSL 里的 Linux 版 daemon（`spawnWSL`）。走登录 shell，所以用的是用户自己的 PATH；`--id` 必须带。协议见 `protocol.md` 第 11.4 节。
  - WSL 里的 daemon 不自己连网，也没有自己的 token。
  - 拉起、转发、休眠这一套和插件共用一份代码（`internal/daemon/remotes.go`，第 5.7 节）。
  - App 里显示成同一台机器下的另一个环境。
  - `[runtime]` 开启时（默认开启），环境 daemon 还管一个无界面运行时环境（`wsl:<发行版>:runtime`），和 herdr 环境共用发行版的文件系统：在这个发行版里从客户端开的会话和队伍成员都跑在它里面（`ledger.md` 第 2.9 节）。
- **安装**：在 Windows 上运行 `bonfire wsl install <发行版>`：
  - 把 Linux 版的二进制（默认是 `bonfire.exe` 旁边的 `bonfire-linux` 或 `bonfire-linux-amd64`，`-bin` 能指定）经 stdin 拷到发行版里的 `~/.bonfire/bin/bonfire`，不用转换路径；
  - 以后每次拉起前，daemon 比一下发行版里那份和 `~/.bonfire/bin/bonfire-linux` 的校验和，不一样就拷进去（`syncLinux`，第 14.2 节）；
  - 把发行版记进 `~/.bonfire/wsl.json`（`bonfire wsl list`、`bonfire wsl remove` 管理）。daemon 每次看都重读，不用重启。
  - WSL 里的 agent 由 Bonfire 启动时，hook 调的是 WSL 里的这个 bonfire，连它自己的本机 socket。
- **用「跟随」模式**，不常驻，也不完全按需：
  - Windows 上的 daemon 每 30 秒看一次发行版有没有在运行（`wsl.exe --list --running --quiet`）。在运行就拉起环境 daemon；没运行就不碰它。
  - 只在连着 hub 时运行，和插件一样（第 5.7 节）：断线时结束它，重连后马上拉起，不等。
  - 环境 daemon 只在收到新建或恢复会话的 `StartSession` 时按需启动 herdr。启动时只跟随已经运行的 herdr。
  - 环境 daemon 发现 herdr 没在跑、而且 10 分钟里没有会话（运行时环境里没结束、没休眠的会话也算），就自己退出，让 WSL 能正常休眠。
  - 环境 daemon 结束以后，等一会儿再拉起：自己退出的等 2 分钟（让发行版有时间停下来），别的原因等 1 分钟。
  - App 里在环境旁标「休眠」。点「唤醒」（启动发行版和 herdr）还没做。

## 13. 配对、认证和安全

### 13.1 传输

- **一律用 TLS**，只有本机开发时例外（`tls.mode = "off"`）。TLS 由同一台机器上的代理做（`proxy`）也算。
- **证书从哪来**（`tls.mode`；怎么选、怎么配见 `deploy.md` 第 1.5 节）：

| `tls.mode` | 证书 | 要什么 | 适合 |
| --- | --- | --- | --- |
| `acme`（默认） | Let's Encrypt，hub 自己签、自己续 | 域名：Cloudflare token（DNS-01）；IP 地址：80 或 443 签发时能用 | 有公网 IP 的服务器 |
| `files` | 自己给的文件，变了自动重新加载 | 证书文件 | 已经有别的签发工具 |
| `self` | 自签，客户端按指纹认（下面） | 不要 | 内网；80、443 都用不了 |
| `proxy` | 前面代理的证书 | 本机上一个做 TLS 的代理 | Cloudflare Tunnel、反向代理 |
| `off` | 没有 | — | 只给本机开发 |

- **ACME，域名**：用 DNS-01 验证（Cloudflare 的 API token）。443 端口被占了也能签，也能签通配符。
- **ACME，IP 地址**（2026-11-06 做了）：
  - Let's Encrypt 2026-01-15 起正式签 IP 证书：只有 `shortlived` profile（160 小时，约 6 天），只能用 http-01（80）或 tls-alpn-01（443），不能用 DNS-01。每个 IP（IPv6 是每个 /64）每 7 天 50 张。
  - `domains` 里有 IP 时：默认 http-01、`shortlived`，不要 Cloudflare token；写 dns-01 或别的 profile，配置检查就报错。证书里没有 CN。IPv4、IPv6 都行。
  - 验证用的端口只在签发、续期时开（lego 的 http-01、tls-alpn-01 服务），签完就关；hub 自己照旧听 8443 之类的端口。
  - hub 自己听 443 时不能用 tls-alpn-01：续期时 443 被自己占着。配置检查直接报错，让改用 http-01。验证端口和 `listen` 撞上的，都这样报错。
  - 端口低于 1024 要 `CAP_NET_BIND_SERVICE`（`deploy.md` 第 1.5 节）。
  - 用 lego v4.35.2：它认 IP 标识（RFC 8738）和 profile，不用换库。
- **续期**（`internal/certs`）：
  - 剩下不到 1/3 寿命就续，寿命 10 天以内的剩一半就续，和 Certbot 4.0 起一样。90 天的证书照旧提前 30 天；6 天的提前 80 小时，约 3 天一次。
  - 最多 12 小时查一次；快到期时按到期的时间查。
  - 失败 1 小时后重试。短期证书连着失败就翻倍，最长 6 小时：免得签出来却存不下时一直重签，用光 50 张的额度。
  - 没用 ARI（RFC 9773）。
- **proxy**（2026-11-06 做了）：
  - hub 只说明文 HTTP，`listen` 默认 `127.0.0.1:8443`。配成别的地址时启动打警告：绕过代理的连接没有 TLS。
  - `url` 写外面看到的地址（`https://hub.example.com`），必须是 https。hub 给出的链接（iOS 的安装清单）也一律 https。
  - 客户端的地址：连接来自回环地址时，读 `[tls] client_ip_header`（默认 `CF-Connecting-IP`；nginx 用 `X-Real-IP`，`X-Forwarded-For` 取最后一个）；别处来的连接不认这个头（谁都能伪造），照旧用对方地址。配对限频、认证失败限频、日志都用它。
  - 不这样的话，经代理的连接全是 `127.0.0.1`：每个地址 10 次的限频就成了全局 10 次，别人乱试 10 次码，自己 10 分钟内也配不上。
  - 和 `off` 分开：`off` 只给本机开发，不读这个头。
- **自签名**（2026-11-02 做了，给内网里的 hub）：
  - hub 的 `tls.mode = "self"`：第一次启动时生成一张自签证书（ECDSA P-256，20 年），存在数据目录里，以后一直用这张。不要域名，不要 Cloudflare token，地址可以是内网 IP。
  - 指纹是整张证书（DER）的 SHA-256，写成 `sha256:<64 位十六进制>`。`firelink kindle` 打出来的命令带 `-pin <指纹>`，二维码链接带 `&pin=<指纹>`。
  - daemon、命令行、两个 App 把指纹和 token 存在一起，连这个 hub 时只认这张证书：不看系统的根证书，也不看证书上的名字和日期。指纹对不上就断开。
  - 证书换了（删掉数据目录里的 `tls/`）就要全部重新配对。
  - 系统权限：Android 17 起，连内网地址要「附近的设备」里的本地网络权限（`ACCESS_LOCAL_NETWORK`），App 在配对内网 hub 前、以及启动时发现有内网 hub 时请求；iOS 第一次连内网时系统会问「本地网络」。

### 13.2 token

- **生成和存储**：32 字节随机数。hub 只存 SHA-256。
- **请求头**：`Authorization: Bonfire <token>`。
- **浏览器**（网页客户端）设不了这个头：配对时 `platform = web`，token 放进 HttpOnly 的 cookie `__Host-bonfire`，页面的脚本读不到。只在 `/v1/client`、文件、人设图这几个接口上认，而且要带这个 hub 自己的 `Origin`（防跨站请求伪造）；`POST /v1/web/logout` 吊销。规则见 `protocol.md` 第 3.7 节。
- **角色**：

| 角色 | 给谁 | 能做什么 |
| --- | --- | --- |
| `machine` | daemon | 机器连接 |
| `owner` | 自己的手机、平板 | 全部 |
| `limited` | 不完全信任的设备 | 看、回答交互、发消息和按键、中断、换设置、压缩、重来、排队消息的操作、停后台任务、存草稿、取文件、改名、静音、归档、换会话的 emoji、拖看板卡片。<br>不能：新建（包括给新会话传文件）或结束会话，接管终端，转发端口，回到电脑，更新电脑，加电脑和设备（`CreateInvite`），改首页规则，跟 Keeper 说，解散队伍，接管 Worker，发版，导入人设图（`internal/hub/clients.go`）。<br>`firelink kindle device <名字> -limited` 或 App 里「添加设备」选 limited 签发 |
| `hublink` | 汇聚 hub（由远端 hub 签发） | hub 串联（第 11.2 节）：只能连 `/v1/hublink`，替汇聚 hub 的客户端操作 token 范围里的环境，权限同 owner（签 `-limited` 的同 limited）。范围由远端 hub 定，可吊销 |

- **撤销**：在 hub 上 `firelink revoke <设备 id>`（id 用 `firelink devices` 查）。库里马上标上，运行中的 hub 每 30 秒扫一次，关掉这些连接（4410，`Hub.closeRevoked`）。原来设想在 App 的「设置 › 设备」里撤销，还没做。

### 13.3 kindle：配对

**加机器：**

1. 拿一个机器码，两种办法：
   - App 里（owner）「添加电脑」：发 `CreateInvite{kind: machine}`（`protocol.md` 第 9.7 节），hub 要配了 `url`；
   - 在 hub 上运行 `firelink kindle machine <名字>`。
2. 拿到的是一键装的命令（macOS、Linux 一行 `curl … | sh`，Windows 一行 PowerShell），和原来的 `bonfire kindle [-pin <证书指纹>] https://<hub 地址> <一次性码>`。自签名的 hub 带 `-pin`（第 13.1 节），一键装的命令里带公钥哈希或指纹。
3. 在那台机器上运行一键装的命令：从 hub 下载这个平台最新的 bonfire（`firelink release` 发上去的那些，第 14.2 节）、核对 sha256、`bonfire kindle`、`bonfire install`、`bonfire doctor`。已经有 bonfire 的机器直接运行 `bonfire kindle`。
4. daemon 拿到机器 token，存进 `~/.bonfire/credentials.json`（权限 0600）。Windows 上用 DPAPI 加密保存。
5. daemon 启动时和每小时查一次 herdr、agent、hook 有没有就绪（`SetupCheck`，`protocol.md` 第 5.8 节），报给 hub，App 显示成清单。

一键装的脚本：

- `GET /v1/install/<码>`（sh）、`GET /v1/install/<码>.ps1`，脚本再从 `GET /v1/install/<码>/bonfire/<平台>` 下载程序。都不要 token，码就是凭证（`internal/hub/machine_install.go`）。
- **下载脚本和程序不用掉码**，脚本里的 `bonfire kindle` 才用掉。码 10 分钟后照样失效；码不对计入配对的失败限频。
- 脚本和程序只给机器码，设备码拿不到。
- 下载链路的信任和配对一样：正式证书的 hub 靠系统根证书；自签的靠钉住的公钥（curl `--pinnedpubkey`）或证书指纹（PowerShell 的校验回调）。程序再按脚本里的 sha256 核对。

**加设备：**

1. 在已配对的 App（owner）里点「添加设备」（`CreateInvite{kind: device, limited}`，`protocol.md` 第 9.7 节），或者在 hub 上运行 `firelink kindle device <名字> [-limited]`，得到一个二维码：`bonfire://kindle?hub=<地址>&code=<一次性码>[&pin=<证书指纹>]`，还有给命令行客户端的 `bonfire kindle -device …`。
2. 新设备的 App 扫码，调 `POST /v1/pair` 换到自己的 token，存进系统的钥匙串（iOS Keychain、Android Keystore）。带 `pin` 的，连同指纹一起存（第 13.1 节）。

**加桌面（登录请求，2026-11-30）**：电脑没有摄像头，反过来让手机扫。

1. 桌面端申请登录：已连上 Firelink 的电脑经本机 daemon 申请，手机收到推送；新电脑填 hub 地址，桌面端直接申请并显示二维码。
2. owner 在手机上核对设备名、来源和四位数，点「允许」。
3. 桌面端拿到自己的 token。手填码的老办法保留。
4. 批准永远在 owner 设备上：机器的 token 只能发起，不能自己换出 owner（`protocol.md` 第 9.8 节）。

**一次性码**：

- 256 位随机数，hub 只存哈希；
- 10 分钟有效，只能用一次；
- 有频率限制：没带凭证的请求 10 分钟内每个地址最多 10 次，只锁这个地址；出示了但对不上的码或 token（除一键装脚本入口按格式检查外不要求形状合法）10 分钟内全局合计 100 次，满了以后没带有效凭证的地址才被总闸锁住，这一窗里已经认证成功或带有效凭证的地址放行（`internal/hub/server.go`，`protocol.md` 第 3.4 节）。App 里建码每台 owner 设备 10 分钟最多 20 个。

### 13.4 为什么不做端到端加密

- hub 要看到明文，才能算状态、折叠对话、决定推送、跑 Telegram bot。
- hub 是自己的服务器，有 TLS 和 token 就够了。
- 以后需要的话，可以只给推送正文加密。

### 13.5 威胁模型

**hub 被攻破，就等于能往所有机器的终端里打字，也就拿到了这些机器的 shell。** 下面这些措施用来缩小影响：

- **daemon 本地的策略**：写在 `~/.bonfire/config.toml` 的 `[policy]` 里，hub 改不了。每个环境读自己的配置（WSL 环境读发行版里的那份）。现在能：
  - 关掉新建会话（`disable_start_session`）；
  - 关掉发消息、按键这类往窗格里写的操作（`disable_send`）；
  - 新会话只允许某些目录（`allowed_dirs`）；
  - 关掉端口转发（`disable_port_forward`）。端口转发让 owner 设备连到电脑上只听本机的端口（`protocol.md` 第 9.6 节）：开发服务器以外，数据库、管理后台这些也在其中，hub 被攻破就都能连。
  - 原来设想的「关掉终端接管」还没做。现在只有 hub 那边的限制：只有 owner 设备能接管。
  - 另有 `[team]`：队伍能开多少 agent，或者整个关掉（第 5.8 节）。hub 同样改不了。
  - 注意：开着自动更新时，hub 能直接换掉程序，这些策略就挡不住了。要靠它们防 hub，同时得写 `auto_update = false`（见下面「自动更新」）。
- **启动配置只能从本机的列表里选**（`config.toml` 的 `[[launchers]]`，默认有 Claude Code、Codex、Pi 和 Agy），hub 不能让 daemon 执行任意命令。
- **daemon 本地审计**（还没做）：每次远程写入（哪台设备、哪个会话、什么操作）都记一行。密码提示里输入的内容不记。
- **hub 自身**：
  - 只开一个端口；
  - token 只存哈希；
  - 数据库文件权限 0600。
- **hub 会被全网扫描**：证书的签发记录是公开的（Certificate Transparency），新域名一出现就会被扫描器盯上。实测证书签下来不到 2 分钟，就有扫描器来访问这个端口。所以：
  - 不需要 token 的接口只留健康检查、配对、一键装（凭一次性码，第 13.3 节）和 iOS 的安装清单、安装包（凭 10 分钟的票，第 14.3 节）；配了 `[web] dir` 时还有网页的静态文件（没有数据，`protocol.md` 第 3.7 节）；
  - 浏览器的 cookie：`HttpOnly`、`SameSite=Strict`、`__Host-`；改东西的请求和 WebSocket 都要同源的 `Origin`；网页带严格的 CSP、不能被别的页面嵌进框里。网页上有 XSS，脚本还是能借 cookie 操作，只是拿不走 token；
  - 健康检查不返回版本号，免得被拿去对照已知漏洞；
  - 配对接口和认证失败都要限频；
  - 可以改用通配符证书（比如 `*.example.com`，DNS-01 能签），这样公开的签发记录里看不到 hub 的具体域名。
- **hub 串联**（第 11.2 节）：串联把远端 hub 的 fleet 暴露给汇聚 hub 的客户端，等于把两个 hub 的威胁面连到了一起——汇聚 hub 被攻破，就能打到远端 hub 授权范围内的机器。所以：
  - 远端 hub 只授权需要的环境（`hublink` token 带范围），随时能吊销，立刻断连；不需要新建会话、接管终端、转发端口时，签 `-limited` 的；
  - hublink token 只能连 `/v1/hublink`，拿不去当 App 或机器用；
  - token 和 tailcat 地址当机密保管（只在汇聚 hub 自己的文件里，不打印、不记日志、不发给 App）；
  - 汇聚 hub 存着串联来的会话条目：它被攻破，这些对话记录也就泄露了；
  - 链路由汇聚 hub 持有，随时能断；
  - 只串联自己运维、或已获对方授权串联的 hub。
  - 远端 hub 开着自动更新时，汇聚 hub 的 owner 设备也能让远端的电脑现在更新（只能换成远端 hub 上已经发布的 build）。
- **自动更新**（第 14.2 节）：hub 能给它的电脑换程序，被攻破时不用打字也能直接拿到这些电脑，本地策略也拦不住。缓解：
  - 默认只有 hub 那台机器上的 `firelink release` 能发布 bonfire、holder 和桌面包。hub 配置里打开 `releases.bonfire_uploads` 后，owner 设备也能经网络发布。手机配对出来默认也是 owner，所以这个开关默认关；
  - daemon 只接受比自己新的 build，核对大小和哈希，试运行后才换；
  - **发布签名**（2026-11-06 做了，`deploy.md` 第 8 节）：每次发版的 `SHA256SUMS` 带一个 ed25519 签名（`SHA256SUMS.sig`）。项目的公钥编进 firelink 和 bonfire：
    - hub 发布 bonfire 时验签，没有或不对就拒绝（`firelink release -unsigned` 例外，开发用；经网络发布的没有例外）；
    - daemon 自己更新时验签，还要下载的程序和签过名的 `SHA256SUMS` 里这个平台那一行对得上，不然不换。所以 hub 被攻破也只能发项目签过的程序，不能换成自己的；
    - 挡不住的：把旧的、签过名的版本当新版发（daemon 只看 hub 说的 build 号）；一键装电脑的脚本只核 hub 给的 sha256，信任的是 hub（第 13.3 节）；
    - 私钥丢了就等于没有签名：要换钥匙、发新版，旧的程序只认旧钥匙；
  - 电脑可以在本机配置里关掉自动更新（`auto_update = false`），hub 改不了。要让本地策略真正防住 hub，必须同时关掉它。

## 14. 部署

### 14.1 firelink

- **形式**：Linux 上一个二进制，用 systemd 跑，用专门的系统用户。
- **安装**（2026-11-06）：一行 `curl … install.sh | sh` 下载、验签，再运行 `firelink setup`：问 hub 的名字、有没有 Cloudflare 上的域名（有：直连或 Tunnel，用 API 建 DNS 记录、tunnel；没有：公网 IP 先试 IP 证书、不行自签，或只在局域网），写配置、发布随带的 bonfire、启动、打第一台设备的二维码。外部动作都走可注入的接口，测试不连真的 Cloudflare 和 systemd（`cmd/firelink/setup*.go`、`internal/cloudflare`，`deploy.md` 第 1.1、1.2 节）。
- **文件位置**：配置在 `/etc/firelink/config.toml`，数据在 `/var/lib/firelink/`。
- **端口**：可配置。443 被别的服务占了就用别的端口，比如 8443。以后也可以让占着 443 的服务按 SNI 转过来。
  - IP 证书签发、续期时还要临时用 80 或 443，systemd 里要给 `CAP_NET_BIND_SERVICE`（`deploy.md` 第 1.5 节）。
  - `proxy` 模式只听本机，不开入站端口（Cloudflare Tunnel）或只开代理的端口。
- **证书**（第 13.1 节）：有域名用 DNS-01 签 Let's Encrypt 证书，不需要 80 和 443 端口（实测一次约 15 秒）；没域名签 IP 证书（6 天，自动续），80、443 都用不了就自签；在 Cloudflare Tunnel、反向代理后面用 `proxy`。
- **同一个端口上收到明文 HTTP 时**，回一个跳转到 https 的 301（`proxy`、`off` 本来就是明文，不跳）。实测有人在浏览器里只输入 `域名:端口`，浏览器会默认用 http。
- **手机上的代理分流**：手机连 hub 是直连还是走代理，取决于手机上代理软件的分流规则，不同设备可能不一样（实测一台走代理、一台直连）。跨境直连可能不稳，建议给 hub 的域名加一条明确的规则。
- **资源**：1 核 2 GB 内存的 VPS 就够。
- **更新**（2026-11-06）：hub 只提示有新版，不自己换。
  - hub 每天查一次发布地址（默认是项目的 GitHub Release），有签过名、比自己新的 build 时，告诉 owner 设备。iOS 的「管理」里显示「Firelink 有新版」（`protocol.md` 第 3.6 节）。
  - 换由人在服务器上运行 `sudo firelink update`（`deploy.md` 第 1.4 节）：
    1. 下载这个架构的 firelink 和整个 dist；
    2. 核对签名和 SHA-256，没签名或对不上就不换；
    3. 试运行新程序；
    4. 以 firelink 用户 `firelink release` 发布 dist 里的 bonfire、holder 和可选的桌面包；
    5. 换掉 `/usr/local/bin/firelink`，旧的留成 `.old`；
    6. `systemctl restart firelink`。
  - 为什么不自己换：
    - hub 一重启，所有手机和电脑都断一下。什么时候换（agent 正在干活、卡片等着答的时候别换）该由人定。
    - 换坏了起不来，手机上就什么都看不到了，只能登服务器修。人在场时换，坏了马上能退回 `.old`。
    - 服务用低权限的 firelink 用户跑（`ProtectSystem=strict`、`NoNewPrivileges`）。自己换程序、重启服务要 root，给了服务这个权限，hub 被攻破就能改服务器上的系统文件。
    - daemon 会自己更新（第 14.2 节），因为电脑多、一台换坏只影响它自己；hub 只有一个，大家都靠它。

### 14.2 bonfire

- **后台运行方式**：

| 系统 | 方式 |
| --- | --- |
| macOS | LaunchAgent |
| Linux | `systemd --user`。VPS 上要开 linger，否则用户退出登录后会被停掉 |
| Windows | 任务计划程序，登录时启动 |

- **安装**：`bonfire install` 会写好上面这些。服务启动时的 PATH 很短，找不到 `herdr`，所以安装时把当前的 PATH 一起写进服务的环境变量。
  - 每次运行都按当前 shell 重写服务配置：PATH、`HTTPS_PROXY`、`NO_PROXY` 等都取当时的值，没设的就没了。手动重装前先把环境设好；装完会列出写进去的变量名。
  - 自动更新只换程序，不动服务配置。
  - 无界面运行时拉起的 agent 另外会把正在跑的 bonfire 所在目录放到 PATH 最前，不依赖这次安装有没有写 PATH。
- **文件位置**：

| 内容 | 路径 |
| --- | --- |
| 配置（启动配置、本地策略、`[team]`、`[[plugins]]`、`[avatars]`、`[digest]`、`[stall]`、`auto_update`） | `~/.bonfire/config.toml` |
| 机器凭据 | `~/.bonfire/credentials.json`（Windows 上 DPAPI 加密） |
| 命令行客户端的凭据 | `~/.bonfire/client.json` |
| 程序 | `~/.bonfire/bin/`（Windows 上还有 `bonfirew.exe`、`bonfire-linux`） |
| 本机 socket | `~/.bonfire/run/daemon.sock`；Windows 上是同名路径前加 `\\.\pipe\` 的命名管道 |
| Bonfire 启动的窗格 | `~/.bonfire/launched-panes.json`（第 5.3 节） |
| 队伍 | hub 的会话摘要、`team_relations`、`team_wait` 和 outbox。daemon 的 `~/.bonfire/team.json` 只管本机身份、布局和计数（第 5.8 节） |
| 每轮的摘要 | `~/.bonfire/digest.json`（第 5.4 节）；调 Claude 用的临时目录 `~/.bonfire/run/digest/`、`~/.bonfire/run/emoji/` |
| 插件的工作目录 | `~/.bonfire/plugins/<名字>/`（第 5.7 节） |
| 跟随的 WSL 发行版 | `~/.bonfire/wsl.json`（只在 Windows 上，第 12.2 节） |
| 文件 | `~/.bonfire/inbox/`（用户发送的附件）、`~/.bonfire/blobs/`（对话记录里的图、仓库头像）、`~/.bonfire/shared/`（`bonfire share` 和 `FetchFile` 提供的会话文件） |
| 任务 emoji、仓库头像找到的 | `~/.bonfire/emoji.json`、`~/.bonfire/repo-faces.json`（`protocol.md` 第 5.2、5.4 节） |
| 日志 | macOS、Windows：`~/.bonfire/daemon.log`；Linux：`journalctl --user -u bonfire` |

- `~/.bonfire` 能用环境变量 `BONFIRE_HOME` 换掉。
- 桌面读取 `bonfire status --json`，并用 `bonfire start-daemon` 启动已识别的服务。首次安装用 `bonfire install --fresh`，只在默认目录和系统服务名都空闲时排他创建。桌面退出不影响 daemon。见 [桌面端](desktop.md)。
- daemon 自己不用数据库。会话的状态在内存里，重启后从 herdr 和对话记录重建，条目从 hub 给的游标接着报；上面表里的几个 JSON 文件（启动的窗格、队伍、摘要、emoji、仓库头像）存在盘上，重启后读回来。

- **代理**：遵守 `HTTPS_PROXY` 环境变量。
- **版本**：daemon 把自己的版本和 build 号报给 hub，hub 给每台电脑带上它那个平台最新的 build（`protocol.md` 第 5.1 节）。
  - 「电脑」页的电脑行上标「旧版」：比 hub 上的旧，而且不会自己更新，或者新版发布 40 分钟了还没换上（会自己更新的电脑 30 分钟检查一次）。
  - 长按电脑行（或进电脑页）：看 build 号；owner 设备上，会自己更新的电脑可以「更新到 build N」，不用等下一次检查（`protocol.md` 第 9.5 节）。关了自动更新的电脑 hub 叫不动，只能在电脑上 `bonfire update`。
- **自动更新**（2026-11-02 做了）：
  - build 号是源码的提交数（`git rev-list --count HEAD`），编译时写进程序，和 App 的 build 号一个算法。`bonfire version` 会显示。
  - hub 像存 App 安装包一样，存 bonfire 各平台的程序（平台名 `bonfire-<系统>-<架构>`，每个平台留最近 3 个）。发布有两种办法：
    - 在 hub 那台机器上：`sudo -u firelink firelink release <dist 目录>`，不用重启 hub；
    - 从别处用 owner 的命令行客户端：`bonfire release dist <dist 目录>`。hub 配置里要打开 `releases.bonfire_uploads`，默认关（第 13.5 节）。
    - 都先验 `SHA256SUMS.sig`（第 13.5 节），再按 `SHA256SUMS` 核对文件：bonfire 各平台的和 `dist.json` 少一个也不行；另一个架构的 firelink 这类用不上的可以不下，下了就核。`dist` 目录来自 `make dist`，或 GitHub 上的 Release。
    - hub 把 `SHA256SUMS` 原文和签名跟每个 build 存在一起，告诉 daemon 最新 build 时一起给（`protocol.md` 第 3.4 节）。
  - daemon 启动 2 分钟后问一次 hub，以后每 30 分钟（再加 0–5 分钟的随机数，`internal/daemon/update.go`）问一次。hub 上这个平台的 build 比自己新，就：
    1. 验签：hub 给的 `SHA256SUMS` 是编进程序的公钥签过的，里面这个平台的那一行就是 hub 说的 SHA-256。不满足就不换，日志里写原因，`bonfire update` 告诉用户；
    2. 下载，核对大小和 SHA-256；
    3. 试运行一次新程序的 `version`，跑不起来就放弃；
    4. 把 `~/.bonfire/bin` 里的程序换掉，旧的留成 `.old`，出问题时可以手动换回去；
    5. 退出，退出码 75，由服务管理器启动新程序。macOS 的 launchd 一直保持运行，Linux 的 systemd 在失败时重启；Windows 的任务计划程序不会自己重启，daemon 退出前安排几秒后再运行一次任务。
  - 在电脑上运行 `bonfire update` 可以马上检查、马上更新，不用等 30 分钟。
  - 不自己更新的情况：
    - 本地编译、没有 build 号的程序；
    - 不是从 `~/.bonfire/bin` 运行的（比如开发时前台跑的）；
    - 配置里写了 `auto_update = false` 的。这时只是不定时检查，`bonfire update` 照样能用。
  - 2026-11-06 以前的 daemon 不验签，只核 sha256，所以签过名的版本照样能装上，装上以后就验签了。以前的 firelink 不给签名，新 daemon 就不更新：**先升 firelink，再发版**（`deploy.md` 第 8.4 节）。
  - Windows：更新时顺便下载 Linux 版，放在 `~/.bonfire/bin/bonfire-linux`，同样验签。daemon 每次带起一个正在运行的 WSL 发行版之前，比一下里面那份的校验和，不一样就拷进去。不会为了更新去启动没在运行的发行版。
  - 改服务配置（plist、unit、任务）的改动，自动更新带不过去，要在电脑上再运行一次 `bonfire install`。
  - 信任：hub 能给自己的电脑换程序，但只能换成项目签过名的（第 13.5 节）。hub 本来就能往 agent 里打字，所以签名防不住一个被攻破的 hub，防的是它借更新直接换掉电脑上的程序。

### 14.3 App 的更新

桌面整包沿用 Firelink 的发版接口。平台是 `desktop-darwin-arm64` 和 `desktop-windows-amd64`。桌面校验 Ed25519 签名、包哈希和签名覆盖的 build 号，只安装更新的 build。窗口收进托盘后可重启更新，daemon 和 agent 继续运行。见 [桌面端设计](desktop.md#3-界面与更新)。

手机上要经常装新版本，不能每次都插线。新版本放到 hub 上，App 自己检查、下载、安装（2026-10-31 定，排在所有功能前面，见 `features.md` 第 5 节）。

| | Android | iOS |
| --- | --- | --- |
| 怎么装 | App 下载 APK，交给系统安装器（`PackageInstaller`），系统弹一次确认 | App 打开 `itms-services://` 链接，系统下载 Ad Hoc 包、问一句就装 |
| 在哪能装 | 任何地方 | 任何地方 |
| 有效期 | 不过期 | 一年（付费开发者账号的 Ad Hoc 签名） |
| 第一次 | 带更新功能的那一版要连线（或无线调试）装一次；第一次更新时允许 Bonfire「安装未知应用」 | 每台设备连一次线、打开开发者模式，登记到开发者账号里：Ad Hoc 包只能装在登记过的设备上 |
| 包多大 | 约 4 MB（R8 压缩后；不压缩约 50 MB，大头是没用到的图标） | — |

**版本号**：一个递增的整数，就是 git 里的提交数（`git rev-list --count HEAD`），Android 的 `versionCode`、iOS 的 `CFBundleVersion` 都用它；再加上提交号。所以每次发版都要有新的提交。版本名（`0.1.0`）手动改。

**发的是最新的提交**：两边都在单独的 git worktree 里编译 HEAD，工作区里没提交的改动（自己的，或者同一个仓库里别的会话的）不会带进去，也不会挡着发版。

**Android 的流程**：

1. **发版**：Mac 上 `make release-android`（`apps/android/release.sh`）：编译、R8 压缩、签名，`bonfire release` 用命令行客户端的 owner token 传到 hub（`POST /v1/app/releases`，`protocol.md` 第 3.4 节）。更新说明是上一个版本以来的提交标题。
2. **存**：hub 每个平台只留最近 3 个版本，放在数据目录的 `releases/<平台>/` 下（`<版本号>.pkg` 和 `<版本号>.json`）。
3. **检查**：App 启动、回到前台时问每个 hub 的 `GET /v1/app/latest`，最多 1 小时一次，取版本号最大的。有新版本时：
   - React 界面显示可安装的 build、下载进度或失败原因。
   - 「Android 设置」里可查看当前版本和「检查更新」（`apps/web/src/android/AndroidSettings.tsx`）。
4. **装**：下载（显示进度，断了从断点续）→ 校验大小和 SHA-256 → 没有「安装未知应用」权限就先带用户去系统设置，回来后接着装 → 交给 `PackageInstaller` → 系统确认 → 装好后旧进程被系统关掉，新版本发一条通知「Bonfire 已更新 · 点按打开」。
   - Android 12 起，上一版是 Bonfire 自己装的，就可以不弹确认（`USER_ACTION_NOT_REQUIRED`）。实测（2026-10-31，模拟器，Android 17）：从 adb 装的那版更新时要确认；之后 Bonfire 成了安装来源，系统不再问。
   - 有 Google Play 服务的手机上，Play Protect 每个新版本都会拦一下（「App scan recommended」，它没见过这个包）：展开「More details」点「Install without scanning」，或者让它扫描。不想每次都点，可以在 Play 商店的 Play Protect 设置里关掉扫描。
   - 装完系统把 App 重新放回前台（模拟器上实测）。
   - App 在后台时系统不让它弹确认框，改成发一条「新版本已经下载好 · 点按安装」的通知。

**iOS 的流程**（2026-11-01 起；开发者账号审核期间是 Mac 经 Wi-Fi 装免费签名的版本，7 天有效、定时续签）：

1. **发版**：Mac 上 `make release-ios`（`apps/apple/release.sh`）：编译最新的提交，导出 Ad Hoc 包（自动签名，带上开发者账号里登记过的设备），`bonfire release` 传到 hub。局域网里、打开了开发者模式的设备顺便直接装上。
2. **检查**：App 启动、回到前台时问 `GET /v1/app/latest?platform=ios`，最多 1 小时一次。有新版本时「现在」顶上一行「有新版本」，「电脑」页「管理」里的「App 更新」旁写「有新版本」（2026-11-03 以前是首页顶上和「…」菜单），点开是更新页：当前版本、新版本、更新说明。
3. **装**：点「更新」，App 先用 token 换一张票（`POST /v1/app/ios/{build}/ticket`），再打开 `itms-services://?action=download-manifest&url=<安装清单>`。系统下载清单和安装包时不带 Bonfire 的 token，所以两个地址都带这张票：只对这一版有效，10 分钟（`protocol.md` 第 3.4 节）。系统问一句后装上，App 被换掉，配对和设置都在。实测（2026-11-01，iOS 27）可用。
4. **新设备**：连线、打开开发者模式后运行 `release.sh register` 登记，再发一版，新包才带上它。

**签名和安全**：

- Android 必须一直用同一把签名密钥。换了密钥，手机上只能卸载重装、重新配对。密钥由发版的人自己保管，不进仓库，路径写在 `~/.gradle/gradle.properties`（`deploy.md` 第 3.1 节）。调试版也用这把，这样调试版和发的版能互相覆盖安装。
- 只有 owner 设备能发版。
- App 只装从自己的 hub 下载、SHA-256 对得上的包。Android 系统也会拒绝签名不一样的包。

## 15. 仓库结构和技术选型

```
proto/bonfire/v1/             协议定义（.proto）
cmd/bonfire/                  bonfire：daemon、hook、env（WSL 的环境 daemon），kindle、install、uninstall、doctor、update、warp、share、wsl、release、team、version；
                              命令行客户端：fleet、watch、send、answer、keys、interrupt、screen、term、launchers、models、start、keeper
cmd/firelink/                 firelink：serve（hub），和 init、kindle、devices、revoke、release、link、update、version 这些管理命令
internal/protocol/            信封、连接层、能力、错误码；bonfirev1/ 是生成的 Go 代码
internal/daemon/              daemon：跟着 herdr、报会话、交互、各种操作、终端流、隧道、自动更新、WSL 和插件（含看板）、
                              队伍和它的 herdr 布局、每轮的摘要、任务 emoji、仓库头像、就绪检查（doctor）
internal/host/herdr/          herdr 客户端：JSON API、事件、终端流子进程；Windows 上走命名管道
internal/agent/               agent 适配器的接口和共用部分
internal/agent/{claude,codex,pi,agy}/
internal/agent/jsonl/         增量读 JSON Lines 对话记录
internal/agent/proc/          herdr 不给的进程信息：启动时间、环境变量
internal/screen/              读屏解析：ANSI、对话框、草稿、卡片、屏幕上正在写的回答
internal/hub/                 hub：存储、fleet、轮次折叠、交互、推送决策、终端、文件、隧道、发版、串联、
                              首页位置和简报（attention.go）、队伍（team*.go）、看板（board.go）、邀请和一键装（invite.go、machine_install.go）、
                              会话名字（titles.go）、头像（avatars.go）、摘要里的待办和改动（wall.go）、给小组件和实时活动的汇总
internal/push/{fcm,apns}/     推送的发送端
internal/pairing/             配对的客户端一侧（kindle）
internal/client/              最小的 hub 客户端，命令行和端到端测试用
internal/certs/               hub 的证书：ACME（DNS-01）、证书文件、自签
internal/certpin/             客户端按指纹认自签证书
internal/secret/              存 token 的文件（Windows 上用 DPAPI）
internal/dist/                读 `make dist` 的产物，发布到 hub
internal/hubupdate/           找、下载、核对 firelink 的新版（第 14.1 节）
internal/sysproc/             子进程不弹黑框（Windows）
internal/version/             版本号和 build 号
deploy/firelink/              systemd 单元、配置示例
examples/echo-plugin/         插件的示例（第 5.7 节）
integrations/team/            Keeper、Leader、Fire Keeper 的工具手册（第 5.8 节），打进 bonfire 程序
apps/android/                 Android 原生外壳和系统功能
apps/web/                     React 界面（网页、桌面、Android）
apps/apple/                   SwiftUI（iOS、iPadOS），用 XcodeGen 生成工程
  Bonfire/                    App
  Notify/                     通知扩展
  Widgets/                    小组件和实时活动（M4）
  Shared/                     App 和扩展共用的代码
docs/
```

- Telegram（`internal/telegram/`）是 M3 的计划，目录还没有。

| 部分 | 选型 | 理由 |
| --- | --- | --- |
| daemon 和 hub | Go | 单二进制，能交叉编译到 macOS、Linux、Windows |
| WebSocket | `github.com/coder/websocket` | 维护活跃，好配合 `context` 用 |
| 存储 | SQLite，`modernc.org/sqlite` | 纯 Go、不用 cgo，交叉编译省事 |
| 证书 | `go-acme/lego`，DNS-01 | 443 被占也能签 |
| Windows 命名管道 | `github.com/Microsoft/go-winio` | 连 herdr、本机 socket（第 12.1 节） |
| 配置 | TOML，`github.com/BurntSushi/toml` | |
| 配对二维码（firelink） | `github.com/skip2/go-qrcode` | 终端里打出二维码 |
| 协议 | protobuf + buf | 见 `protocol.md` 第 2 节 |
| iOS / iPadOS | SwiftUI、swift-protobuf、`URLSessionWebSocketTask`；WidgetKit、ActivityKit（小组件、实时活动） | |
| Android | Kotlin、WebView、共享 React、OkHttp、Wire、FCM、Jetpack Glance（小组件） | `android.md` |
| 终端渲染 | 自己写小网格 | 见第 5.5 节 |
| hub 串联的隧道 | tailcat，单独的程序 | 见第 11.2 节 |

## 16. 里程碑

herdr 和各个 agent 的操作逐项对照、哪些在手机上做、先后顺序，见 `features.md`。同类产品的界面怎么做，见 `ui-research.md`。

工作分两条线：

- **被控端**：让哪些电脑能被连上，也就是 daemon 那一侧。Windows 属于这一边，它是被控制的开发机。
- **控制端**：用什么设备来看和指挥，也就是客户端那一侧。

两条线并行推进，下表按时间排（状态到 2026-11-06）：

| 阶段 | 被控端（电脑） | 控制端（设备） | 做完能怎么用 | 状态 |
| --- | --- | --- | --- | --- |
| M0 | firelink；bonfire 支持 macOS、Linux。先接通 Claude（启动、收编、对话记录、hook、读屏），再接 Codex 和 Pi | 只有调试用的命令行客户端：列会话、看条目、回答交互、发消息 | 协议和状态模型跑通 | 完成（2026-10-31，`m0.md`） |
| M1 | Windows：原生和 WSL 两个环境 | Android App，含折叠屏适配（第 5.6 节）和 FCM 推送 | 所有电脑都接进来；主力手机上用 App | 完成（2026-10-31，`m1.md`） |
| M2 | — | iOS / iPadOS App，含 APNs 推送（用付费的 Apple 开发者账号） | iPhone、iPad 上用 App | 基本完成（2026-11-01，`m2.md`）：iPhone 上 Ad Hoc 包、推送、通知上回答、App 里更新都实测过；iPad 只在模拟器上看过，还没装到真机 |
| M3 | — | Telegram bot | 没装 App 的设备上也能收推送、回答交互 | 没开始。2026-11-03 用户定往后放（`features.md` 第 5 节） |
| M4 | — | 系统集成：Android 的实时通知、小组件、快捷设置磁贴；iOS 的 Live Activity 和小组件 | 不打开 App 也能看到哪些在等你、哪些在干活（`m4.md`） | 代码做完（2026-11-03），模拟器上看过一部分，等真机 |
| M5 | 更多 agent、herdr-core 适配器、公司 hub | | | 做了一部分：公司 hub（多 hub、自签证书，2026-11-02，第 11.1 节）、hub 串联（2026-11-03，第 11.2 节）。更多 agent、herdr-core 适配器还没做 |

- M4（2026-11-03，`m4.md`）：
  - Android：常驻通知、小组件、快捷设置磁贴，App 不在前台时靠 hub 的摘要推送更新。模拟器上的 release 版看过：常驻通知（三个数）、快捷设置磁贴、状态栏图标都正常；小组件还没在设备上看过。
  - iOS：锁屏和灵动岛上的实时活动（整台手机一个，App 在后台时由一个 hub 经 APNs 更新），小组件读 App 写进 App Group 的快照（`protocol.md` 第 13.4、13.5 节）。iPhone 模拟器上锁屏的实时活动出来了；灵动岛、小组件还没看。
  - 两边都还没上真机（第 17 节第 14 条）。
- 里程碑之外另做的（App 的无线更新、P0 到 P2、界面优化、bonfire 自动更新、端口转发、Codex 的卡片等），顺序和日期见 `features.md` 第 5 节。
- 2026-11-03 以后另做的，`features.md` 里还没有：
  - 界面：三个标签页和头像（`layout.md` 第 3–9 节）；指挥台，做了又拿掉（第 10 节）；Keeper、Leader 和简报的首页（第 11 节）；界面规范（`ui-guidelines.md`）。
  - 队伍、简报、首页规则（本文第 5.8、6.3 节，`protocol.md` 第 5.7、11.12、12.4 节）。
  - 插件和看板（第 5.7 节，`protocol.md` 第 11.11 节）。
  - 第一次配置：一键装、`bonfire doctor`、App 里加电脑和设备（第 13.3 节，`protocol.md` 第 5.8、9.7 节，`deploy.md`）。
  - 会话改名、仓库头像、任务 emoji 和人设图（`protocol.md` 第 5.2–5.5 节）。
  - 装 hub（2026-11-06）：一行装和 `firelink setup`、`proxy` 模式和 IP 证书（第 13.1、14.1 节）、发布签名（第 13.5、14.2 节）、hub 有新版时提示（第 14.1 节，`protocol.md` 第 3.6 节）。

## 17. 验证

### 17.1 已完成

第 1–9 条是 2026-10-30 做的，后面的标了日期。

| # | 验证什么 | 结果 | 影响 |
| --- | --- | --- | --- |
| 1 | Windows 原生：用 Go 连 herdr 的命名管道；观察流和接管 | 都能用，细节和坑见第 5.2、12.1 节 | M1 的 Windows 按原计划做 |
| 2 | Claude Code：hook 等待时终端显示什么；按 Esc 会怎样；`--settings` 直接传 JSON | 权限和计划审批时，hook 和终端对话框同时在，先答者生效；提问时终端只有转圈。Esc 会给 hook 发 SIGTERM。直接传 JSON 可以 | 第 8.2 节改成按交互种类区分 |
| 3 | Codex：只给一个进程注入 hook | `-c` 和 `-p` 都会进入嵌入模式，嵌入模式下命令工具不能用 | 第一版 Codex 不注入 hook，靠读屏和按键（第 5.3 节） |
| 4 | Pi：扩展能不能让原生对话框和远程回答同时等 | 能，两个方向都试过：远程先答时对话框立即收起；本地先答时远程那边被收掉 | Pi 按「两边同时等」做 |
| 5 | 网络：hub 的端口从外面和手机能不能连上；DNS-01 签证书 | macOS、Windows、iPhone、Android 都连上了（都开着代理）；DNS-01 在测试环境和正式环境都签成功 | 部署按第 14.1 节做 |
| 6 | Telegram：bot 私聊里的话题、按钮、流式草稿 | 都能用，细节见第 10 节 | Telegram 按第 10 节做 |
| 7 | M0 端到端（本机）：hub、daemon、命令行客户端，接真实的 herdr 和 Claude Code 2.1.308 | 新建会话、信任目录对话框（读屏卡片）、提问（hook 卡片）、按键回答、发消息、晚到的回答被拒、没人在线时交回终端，都通过。见 `m0.md` | 发现：Claude 在用户信任目录之前不写 `sessions/<pid>.json`，Bonfire 启动的会话改用命令行里的 `--session-id` 识别；信任对话框默认选中「No, exit」 |
| 8 | Codex 0.165 接入（本机，经过部署好的 hub） | 认出已有的会话（包括跑了 4 天、对话记录在 4 天前目录里的）；审批对话框和「有新版本」对话框变成读屏卡片，按键回答成功；新建会话先用临时 id，第一轮开始后改成真实 id | 发现 herdr 报的 Codex 会话会张冠李戴（见第 5.3 节），改成只作参考 |
| 9 | Pi 1.4（DeepSeek）接入（本机，经过部署好的 hub） | 认出已有的会话和还没发过消息的会话；权限扩展弹的对话框变成读屏卡片，回答后命令被拦下；新建会话在会话文件出现前就用上指定的 id | 发现 herdr 在 Pi 扩展弹框时报 `done`，Pi 进程的参数看不到；第一版改成不加载扩展（见第 5.3 节） |
| 10 | FCM：在国内网络下（手机开着代理）能不能收到推送（2026-10-31，Android 真机，`m1.md` 第 7 步） | 能。推送的长连接（`mtalk.google.com`）直连就通；申请推送 token 要连 `*.googleapis.com`，代理规则里要让它走代理（很多规则集把「谷歌 FCM」设成了直连）。改了规则后，App 在后台时卡片几秒内弹出通知 | 第 9.2 节写明代理规则；App 的通知设置里显示推送登记上没有、为什么没有 |
| 12 | APNs：Ad Hoc 包在国内网络下（开着代理）的推送和通知按钮；App 里更新（2026-11-01，iPhone 真机，`m2.md` 第 6、7 步） | 收到卡片推送，在通知上点「允许」，电脑上的 Claude 接着执行；App 里从一版点「更新」装上下一版 | iOS 按第 9.2、14.3 节做 |
| 13 | M4 在模拟器上（2026-11-03） | Android 模拟器上的 release 版：常驻通知（三个数）、快捷设置磁贴、状态栏图标正常。iPhone 模拟器：锁屏上的实时活动出来了 | 剩下的等真机（第 14 条） |

### 17.2 还没做

| # | 验证什么 | 影响 |
| --- | --- | --- |
| 11 | Codex 新版本的嵌入模式是否修好；在别的机器上是否也有同样的问题。0.166 在开发机上还没修好（2026-11-01：带 `-c` 启动时说明能生效，命令一直卡住，`features.md` 第 4.4 节）。另外查到 Codex 带 `-c`、`--profile` 启动时不连共享的后台服务，可能就是原因（`ui-research.md` R11） | 什么时候给 Codex 加 hook |
| 14 | M4 上真机：Android 小组件、三星手机上「实时更新」的样子；iOS 灵动岛、小组件、App 在后台时 hub 经 APNs 开和更新实时活动（`m4.md`「真机上要验证的」「要在真机上看的」） | M4 能不能算完成 |
| 15 | Codex 的卡片（2026-11-03，`protocol.md` 第 7.3 节）接真的 Codex 走一遍：审批、Plan 模式的提问、异步提问在手机上答。现在只用录下来的屏幕和对话记录测过 | R11 能不能算完成 |
| 16 | hub 串联走真的 tailcat，两台机器之间跑一次（第 11.2 节）。现在只用假的 tailcat 测过 | 公司 hub 能不能在外面看 |
| 17 | iPad 真机：装 App，看分屏、台前调度下的布局（`m2.md` 第 5、7 步） | M2 收尾 |
| 18 | 两个 App 接真的 hub 走一遍看板、添加电脑和设备、就绪清单。2026-11-06 只在模拟器上、对着演示数据看过（提交 75f19a2、e376e20 里写的没测到的） | 第一次配置、看板能不能算完成 |
| 19 | 装 hub 走一遍真的（2026-11-06 只在临时容器里、用假的 systemctl、假的 Cloudflare API 和假的 ACME 测过）：空 VPS 上一行装；Cloudflare Tunnel（真的 cloudflared、systemd 的 credential）；Let's Encrypt 真签一张 IP 证书、6 天后续上；GitHub Actions 出第一个 Release、`firelink update -check` 从它拿到新版 | 首次安装能不能算完成 |
| 20 | 签名的过渡：老 daemon 装上签名版以后，下一次只认签过名的（`deploy.md` 第 8.4 节） | 签名能不能算完成 |

## 18. 已定的决定

第 1–6 条是 2026-10-30 定下的。

| # | 问题 | 决定 | 见 |
| --- | --- | --- | --- |
| 1 | WSL 常驻还是按需启动 | 「跟随」：发行版在运行就接上，herdr 停了 10 分钟就退出 | 第 12.2 节 |
| 2 | 协议线上格式 | protobuf 二进制帧，调试时转成 JSON | `protocol.md` 第 2.1 节 |
| 3 | hub 存不存条目副本 | 存，保留最近 30 天有更新的会话 | 第 5.4 节 |
| 4 | Telegram 布局 | bot 私聊的话题；不支持就退回私有超级群的话题 | 第 10 节 |
| 5 | 打开终端时 | 默认镜像，接管要用户点 | 第 8.4 节 |
| 6 | 最低支持的 herdr 版本 | 0.9.2 | 第 5.2 节 |
| 7 | iOS 和 Telegram 谁先做（2026-10-31） | iOS 先做（M2），Telegram 放到 M3。iOS 按有付费开发者账号做，推送用 APNs | 第 9.2、16 节 |
| 8 | 两个 App 的界面怎么统一 | 核心体验一致。iOS 用 SwiftUI，Android 外壳复用 React | 第 5.5 节 |
| 9 | 手机上做 herdr 和 agent 的哪些操作、先后顺序（2026-10-31） | 按 `features.md` 第 5 节：先做 App 的无线更新；然后 P0（每段话都显示、实时输出、最常用的操作、恢复和结束会话、图片和视频两个方向、Codex 的中途补充）连同界面优化第一批，再界面第二批、P1、P2。分屏、布局、各种设置不做 | `features.md`、`ui-polish.md` |
| 10 | 手机上换模型、思考强度、权限模式时，改到哪（2026-10-31） | 只改这个会话，不动用户在电脑上的默认设置。会存成默认的那条路（比如 Claude 直接带参数的 `/model`、`/effort`）不用 | `features.md` 第 3.9、3.10 节 |
| 11 | App 怎么更新（2026-10-31） | 新版本放到 hub，App 自己检查、下载、安装。iOS 在开发者账号通过前先用 Xcode 通过 Wi-Fi 装 | 第 14.3 节 |
| 12 | 一个 hub 的客户端怎么看到另一个 hub 的机器（2026-11-01） | hub 串联：汇聚 hub 主动连远端 hub，复用机器连接的协议；传输走直连 WSS 或两 hub 间的 tailcat 隧道；远端 hub 签 token、定范围、可吊销，链路随时能断。2026-11-03 做了：远端机器挂在汇聚 hub 下（id 带远端 `hub_id` 前缀），汇聚 hub 存一份、自己算状态、自己推送 | 第 11.2 节 |
| 13 | 新对话、恢复会话放在哪（2026-11-01） | 「新对话」进欢迎页、新开标签页，不在原窗格里 `/clear`（原来的「在这个窗格里重来」拿掉）；恢复已结束的会话在新标签页里接着原来那条，会话 id 不变，不复用原来的空窗格 | 第 6.1、6.3 节，`features.md` 第 5 节 |
| 14 | 公司的电脑连哪（2026-11-02） | 公司内网单独一个 hub，数据不经过个人的 hub。用自签证书，配对时带证书指纹，daemon、命令行和两个 App 只认这张证书；手机在公司网络里或开 VPN 时直连；第一版不推送 | 第 11.1、13.1 节，`deploy.md` 第 6 节 |
| 15 | 在外面怎么看公司的电脑（2026-11-02 定，11-03 做了） | 个人的 hub 当汇聚 hub，公司 hub 当远端 hub，中间走 tailcat，不在公司防火墙上开端口。App 里断开链路的开关先不做，用命令 | 第 11.2 节 |
| 16 | 电脑上的 bonfire 怎么升级（2026-11-02） | hub 存各平台的 bonfire，daemon 每 30 分钟问一次，自己下载、核对、试运行、替换、重启。默认只有 hub 那台机器上的 `firelink release` 能发布（`releases.bonfire_uploads` 默认关）；电脑上 `auto_update = false` 能关，hub 改不了 | 第 13.5、14.2 节 |
| 17 | 端口转发（2026-11-02） | 每条连接经 hub 转到那台电脑，只连电脑本机的端口；只有 owner 设备能开；每个环境在本机配置里用 `disable_port_forward` 关掉 | 第 13.5 节，`protocol.md` 第 9.6 节 |
| 18 | 换设备接着做（2026-11-02） | 草稿只同步文字，按设备自己的钟最后改的算；「回到电脑」放开接管、交回拦截的卡片、切 herdr 的焦点，只在用户点了以后做；电脑上用 `bonfire warp` 切过去 | 第 8.6 节 |
| 19 | 「需要你」怎么推（2026-11-02、11-03） | 一个会话只挂一条，读屏卡片每变一下不再推；卡片出来时有设备在前台开着这一页就不推，满 60 秒还在等再推 | 第 9.1 节 |
| 20 | 人在电脑前时（2026-11-02、11-03） | 只用来决定推不推「做完了」，不用来拦交互。信号：点了「回到电脑」的设备 30 分钟不推；推之前问电脑键盘鼠标 2 分钟内动过没有（Linux 不知道，当作没人），每台设备能关 | 第 8.1、9.1 节 |
| 21 | 不打开 App 怎么看（2026-11-03） | 整台手机一个实时活动、一条常驻通知，不是每个会话一个；App 在后台时，iOS 的实时活动只由一个 hub 更新，Android 靠摘要推送 | `m4.md`、`ui-research.md` R22 |
| 22 | M3 什么时候做（2026-11-03） | Telegram 往后放，先做 Codex 补齐、hub 串联、M4、小修 | 第 16 节，`features.md` 第 5 节 |
| 23 | 插件（2026-11-04） | 插件是本机配置里的外部程序，给机器多报一个环境，复用 WSL 环境 daemon 的协议。Bonfire 只管拉起、转发、把关（只认它自己的环境，本机策略先查）；数据和操作的逻辑都在插件里；不画插件自己的界面。下一个能力是看板，只给接 agent 平台的插件用（2026-11-06 做了） | 第 5.7 节，`protocol.md` 第 11.11 节 |
| 24 | agent 怎么指挥 agent（2026-11-05） | Keeper、Leader、Worker 三级，都是 herdr 里真的 agent 进程，不用 subagent；用户只看 Keeper 和 Leader；`bonfire team` 经 daemon 到 hub；本机 `[team]` 限数目 | 第 5.8 节 |
| 25 | 首页放什么（2026-11-05） | 列事不列会话：Keeper、等你、在跑的 Leader 的简报卡、新进展，其余收起；指挥台的瓦片墙、仪表条不要了 | 第 5.5 节，`layout.md` 第 11 节 |
| 26 | 怎么装 hub（2026-11-06） | 服务器上一行装：脚本从 GitHub Release 下载、核对、验签，`firelink setup` 问几个问题。有 Cloudflare 上的域名默认直连 + DNS-01，Cloudflare Tunnel 是选项（hub 走 `proxy` 模式）；没域名先试 Let's Encrypt 的 IP 证书，80、443 用不了自动退回自签加指纹。trycloudflare（重启换地址）、Tailscale Serve（手机要开 VPN，和代理软件冲突）不用 | 第 13.1、14.1 节，`deploy.md` 第 1 节 |
| 27 | 发的程序签不签名（2026-11-06） | 签：ed25519 签 `SHA256SUMS`，公钥编进程序；`firelink release`、daemon 自更新、`firelink update` 只认签过的。老 daemon 不认签名，照常能装上签名版，这就是过渡的路；先升 firelink 再发版 | 第 13.5、14.2 节，`deploy.md` 第 8 节 |
| 28 | hub 自己怎么更新（2026-11-06） | 只提示：hub 每天查一次 Release，有新版就告诉 owner 的 App；换要人在服务器上运行 `firelink update` | 第 14.1 节 |

更早定下的方向（对接 herdr TUI、端到端加密的取舍、第一版的三种 agent、多 hub 等）已经写进前面各节。

## 19. 参考和致谢

只借鉴宽松许可证的项目，复用代码时注明出处（见 `CLAUDE.md`）。下表的项目，仓库里都没有它们的代码：多数只借鉴了设计或做法，tailcat 是运行时另装的程序；仓库里直接包含的第三方文件登记在 `THIRD_PARTY_NOTICES.md`（2026-11-03 只有 Gradle wrapper）。

| 项目 | 许可证 | 借鉴了什么 |
| --- | --- | --- |
| [cindy](https://github.com/makecindy/cindy) | Apache-2.0 | 信封和能力协商、主题订阅、保活和重连参数、多端输入去重、先答者生效、一次性配对码 |
| [botmux](https://github.com/deepcoldy/botmux) | MIT | herdr 后端的用法、零打扰收编已有会话、一轮一张卡片、remote-runner 协议里的幂等和「结果未知」 |
| [Ovis](https://github.com/devswha/ovis) | MIT | Claude 输入框草稿的判断规则 |
| herdrup | Apache-2.0 | 终端尺寸礼让：手机进后台后把尺寸还给桌面 |
| [tailcat](https://github.com/tailscale/tailcat) | BSD-3-Clause | hub 串联的隧道（第 11.2 节）。作为单独的程序运行，仓库里没有它的代码 |
| Heeler、Moshi、Happy | — | 产品对照 |
