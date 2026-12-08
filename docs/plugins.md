# 小核心和插件：设计

> 2026-11-29 定稿（第 9 节是用户的答复），开工，从 P1a 做起。
> 定稿后替换 `redesign.md` 第 10 节；`architecture.md` 第 5.7 节跟着改。

## 1. 目标

- Bonfire 只留一个小核心：手机上能看到 agent、给它发话、回答它的卡。别的都是插件。
- 插件关掉，核心照常能用；插件出错，不拖垮核心。
- 一个人用几台手机：一台是**主手机**，给 agent 提供日历、提醒、运动健康、位置这些数据；别的手机不提供数据。

## 2. 核心的边界

判断标准：用户说「这个我不用」，看 agent、发话、答卡还照常，它就不是核心。

| 留在核心 | 说明 |
| --- | --- |
| 协议的信封、握手、能力协商 | `internal/protocol`、`proto/bonfire/v1` |
| 配对、设备和角色 | owner、limited、readonly；新加的「主手机」标记（第 6 节） |
| hub 的 fleet、存储、会话、条目、轮、交互卡 | `internal/hub` 里看和指挥的部分 |
| daemon 连 hub、`Environment` 接口 | 环境由谁实现不归核心管 |
| 危险判断的入口、「只允许一次」 | 安全检查不能交给可能出错的插件；规则表可以外置 |
| 推送的投递 | APNs、FCM 的通道在核心；**推什么**可以交给插件 |
| 插件宿主 | 拉起、握手、授权、限时、重启（第 4 节） |

| 拆成插件（先在仓库里，过接口） | 现在在哪 |
| --- | --- |
| 各家 agent 的适配（herdr 路径、运行时路径） | `internal/agent`、`internal/runtime`；内置插件，第 3.3 节 |
| 队伍（Keeper、Leader、Worker） | hub `team*.go`、daemon `team.go` |
| 账本、项目、任务、Fire Keeper 转交 | hub `ledger*.go`、`internal/repogit` |
| 简报、首页规则 | daemon `digest.go`、hub `attention.go` 的规则部分 |
| 看板 | 已经是插件能力 |
| 终端、端口转发、hub 串联 | hub `terminals.go`、`tunnels.go`、`hublink*.go` |
| 实时活动、摘要推送 | hub `live_activity.go`、`push_summary.go` |
| 人设图、仓库头像、会话标题和 emoji | hub `avatars.go`、daemon `repoface.go` |
| 网页客户端的托管、Telegram | hub `web.go`；Telegram 还没写 |
| 发版和自动更新 | `internal/dist`、hub `releases.go`、daemon `update.go` |

规矩：

- **关掉不丢数据。** 关掉一个插件，只去掉它的写入、工具、后台任务和界面入口；已经存下的数据核心照样能读、能导出。
- **核心不认识插件。** 核心的包不 import 插件的包，用架构测试卡住（`go test` 里扫 import 图），不靠约定。
- **规则在服务端算。** 状态、权限、排序、计数都在 hub 或 daemon 算好下发，客户端只画。

## 3. 插件的形态

### 3.1 只有两种，用同一份合同

| 形态 | 跑在哪 | 用途 |
| --- | --- | --- |
| 内置插件 | 编进 hub 或 daemon，进程内，走插件接口 | Bonfire 自己的功能（第 2 节右表），能按开关关掉 |
| 外部插件 | 独立进程，标准输入输出上说协议 | 第三方、用户自己写的、要隔离的 |

- 内置插件「毕业」成外部插件时，合同不变，只换跑法。
- 不做第三种（编译开关裁剪、脚本运行时）。

### 3.2 宿主在哪

| 宿主 | 登记在哪 | 例子 |
| --- | --- | --- |
| 电脑（daemon） | `~/.bonfire/config.toml` 的 `[[plugins]]`（已有） | 接别的 agent 系统的环境、看板、本机数据 |
| hub（firelink） | `/etc/firelink/config.toml` 的 `[[plugin_sources]]`，已安装记录在 `/var/lib/firelink/plugins/` | 事件通知、通知分级、agent 工具 |
| 手机 | **不跑插件代码** | 手机只画插件声明的界面（第 5 节） |

- 从「源」装（第 3.4 节）。装、升级、卸载都要 owner 发起；不做公开市场、不从手机给的任意地址装。
- hub 上的插件以 firelink 的用户跑，不能读 hub 的数据库文件，只能走插件接口。

### 3.4 源：插件从哪来（2026-11-29 用户定：要能设多个源）

一个源是一处放插件的地方。可以同时设几个，比如一个内部的、一个外部的。

| 字段 | 说明 |
| --- | --- |
| `name` | 自己起的名字，`internal`、`personal` |
| `kind` | `git`（一个仓库，按分支或标签取）或 `dir`（本机目录，开发时用） |
| `url` / `path` | 仓库地址或目录。私有仓库用这台机器自己的 git 凭据（ssh key、credential helper），Bonfire 不存仓库的密码 |
| `ref` | 分支或标签，默认 `main` |
| `trust` | `ask`（默认：每装一个、每次权限变多都要 owner 确认）或 `pinned`（只认清单里列出的提交号） |

- 源登记在宿主的本机配置里：电脑在 `~/.bonfire/config.toml` 的 `[[plugin_sources]]`，hub 在 `/etc/firelink/config.toml`。命令行 `bonfire plugin source add|list|remove`、`firelink plugin source …`。
- Firelink 的系统配置归管理员。运行中加删的来源存在数据目录的 `plugin-sources.json`，与系统配置合并。显式删除会隐藏系统配置里的同名来源。
- 源的格式：仓库根目录下每个插件一个目录，目录里一份 `bonfire-plugin.toml`（第 4 节）。根目录可以有一份 `bonfire-plugins.toml` 列出来、写说明，没有就扫一层目录。
- P1a 的源索引使用 `[[plugins]]`。每项写 `path`（根目录的一层子目录）与可选 `description`。`pinned` 源用 `commits` 写完整提交号。目录源没有提交号，使用 `ask`。
- Git 快照和安装包只接受目录及普通文件。卸载后保留的数据仍归原来源；同名插件换源重装前须清除旧数据。
- 同一个插件 id 在两个源里都有：装的时候要说从哪个源装，记下来，以后只从那个源升级。
- 装下来的东西放在 `~/.bonfire/plugins/<id>/`（hub 上 `/var/lib/firelink/plugins/<id>/`），记下源、提交号、清单的哈希。升级是把新提交拿下来，比较权限，权限变多就等 owner 确认。
- 第一版不做签名；`trust = pinned` 和仓库本身的访问权限就是边界。以后要从不信任的地方装再加签名。

Bonfire 自己的插件放在单独的私有仓库 `bonfire-extensions`（作为一个源），不放在这个仓库里。

### 3.3 合同：插件能做的事（扩展点）

一个插件在清单里声明自己做哪几样。第一版只开这几样，够用再加：

| 扩展点 | 插件交出什么 | 宿主 | 出错时 |
| --- | --- | --- | --- |
| `environment` 环境 | 会话、条目、交互；接受开始、发话、打断、回答（现有 `architecture.md` 第 5.7 节合同，`redesign.md` 第 10 节的三条补充） | 电脑 | 回错误给发起的客户端 |
| `agent` agent 种类 | 新的 agent 种类的适配（herdr 路径和运行时路径合成一份） | 电脑 | 这类会话不可用，别的照常 |
| `ledger_source` 账本数据 | 按项目报「上次之后发生了什么」，游标插件自己管 | 电脑、hub | 记日志，放行 |
| `tools` 给 agent 的工具 | 命令（`bonfire tool <插件> <命令> [参数…]`）和参数说明；写操作要在 owner 客户端确认 | hub | 工具调用回错误 |
| `agent_tools` 给 agent 接现成的工具 | 一个 MCP 服务或命令行工具的说明（怎么启动、给哪些角色）。宿主在开那些角色的会话时接上，凭据留在那个工具自己那边 | 电脑 | 这个工具不可用，会话照开 |
| `ui` 界面 | 页面、卡片、设置表单，用固定的几种组件描述（第 5 节） | 电脑、hub | 那一块显示「插件没响应」 |
| `events` 订阅 | 只读收 fleet、轮次结束、卡片这些事件；不能拦、不能改 | hub | 丢事件，不重放 |
| `notify` 发通知 | 一条通知（标题、正文、级别、跳到哪） | hub | 回错误 |

电脑上的环境示例 `examples/echo-plugin` 支持输入 `stream [n]`，每 250 毫秒生成一段 Markdown（`n` 默认为 200，可填 1 到 2000），可用来测试实时输出。

不做：插件拦截或改写核心的数据（只有事件通知）；插件之间互相调用；给客户端下发代码。

## 4. 清单、授权、生命周期

**清单**（插件目录里的 `bonfire-plugin.toml`，未知字段直接拒）：

| 字段 | 例子 |
| --- | --- |
| `id`、`version` | `calendar-brief`、`0.3.0` |
| `protocol` | 插件协议的主版本，`1` |
| `host` | `machine` 或 `hub` |
| `provides` | 用到的扩展点，`["tools", "ui"]` |
| `run` | 外部插件怎么起：`command`（相对插件目录或配置项里的路径）、`args`、按系统分的程序（`bin/darwin-arm64/…`）。只有 `agent_tools` 的插件可以没有 |
| `permissions` | 要的权限，见下 |
| `config` | 设置项：名字、类型（`string`、`path`、`bool`、`int`）、说明、默认值。客户端据此画设置页 |
| `secrets` | 要的密钥的名字和说明。值由 owner 填，宿主那边存（文件 0600，不进日志），插件启动时经环境变量拿到 |

Firelink 插件目前声明 `events`、`notify` 或 `tools`。例如 `examples/hub-echo-plugin/bonfire-plugin.toml`：

```toml
[[tools]]
name = "echo"
description = "返回传入的参数"
roles = ["fire_keeper", "solo"]
write = false
```

- `roles` 和机器 MCP 的角色相同。hub 根据已认证会话的当前角色判断，agent 不能自己填写。用 `write = true` 标记改变外部状态的工具。审批显示具体插件、命令、参数，绑定本次调用和当前插件实例，两分钟后失效。
- Owner 在已配对的 CLI 用 `bonfire plugins approvals` 看待确认项，`bonfire plugins approve <id>` 或 `bonfire plugins deny <id>` 回答。批准只对这一条生效。拒绝、超时或插件在等待中退出会结束请求。

`agent_tools` 的写法（例：给 Fire Keeper 接一个本机已装好的 MCP 服务）：

```toml
id = "work-im"
version = "0.1.0"
protocol = 1
host = "machine"
provides = ["agent_tools"]

[config.client_dir]
type = "path"
description = "本机客户端插件的目录"

[secrets.AGENT_TOKEN]
description = "客户端给 agent 用的 token"

[[agent_tools.mcp]]
name = "work-im"
roles = ["fire_keeper"]          # 只接给这些角色的会话
command = "node"
args = ["${config.client_dir}/server/server.mjs"]
cwd = "${config.client_dir}"
env = { CLIENT_AGENT_TOKEN = "${secret.AGENT_TOKEN}" }
```

- 宿主开会话时，只给 `roles` 里的角色接上。Claude 用 `--mcp-config`（生成一份只有这些服务的配置），Codex 用它的 MCP 配置覆盖，ACP（agy、Grok）在 `session/new` 里带 `mcpServers`。
- `${secret.*}` 只在起 MCP 服务时代进环境变量，不出现在命令行参数、日志、会话记录里。
- P1a 的角色名为 `fire_keeper`、`keeper`、`leader`、`worker` 和 `solo`。ACP 恢复会话也带上对应工具。Pi 会照常开会话并记录一条跳过 MCP 注入的日志。
- `run.platform` 可以用 `darwin-arm64` 等键替换该平台的命令。相对命令和工作目录以插件目录为根，`path` 类型的设置可以指向外部绝对路径。MCP 的裸程序名也可以从 PATH 查找。

**权限**：清单用固定的词表声明权限。daemon 比较安装前后的声明，决定升级是否需要确认。

- 例：`fleet.read`、`session.send`、`ledger.write`、`notify`、`device.calendar.read`、`device.health.read`、`network:<域名>`。
- hub 清单的词表是 `fleet.read`、`ledger.read`、`ledger.write`、`notify`、`session.send`。事件要求 `fleet.read`，其中项目和任务字段另需 `ledger.read`。发通知同时要求 `notify` 扩展点和同名权限。不认识的 RPC 会被拒绝。
- 管理本机用 `bonfire plugin`。用 owner 设备配对后，`bonfire plugins` 经 hub 管理指定电脑，机器 ID 可用 `bonfire fleet` 查。比如 `bonfire plugins available <machine-id> --from <source>` 查看来源，`bonfire plugins install <machine-id> echo --from <source>` 安装。
- 远程安装和扩大权限的升级分两步。客户端先展示变更前后的提交、权限、MCP 服务和角色。确认后，客户端用 daemon 签发的单次令牌提交。`--yes` 省去终端提问，仍走两次请求。令牌仅两分钟有效。若目录源里的包在预览后换了，即使版本号没变也要重新预览。
- `bonfire plugins secret set <machine-id> echo API_TOKEN` 从标准输入读取密钥。hub 经认证的 WSS 转发，客户端只看到是否已设置。
- `bonfire plugins audit` 查看 hub 的只增审计，包含 owner 设备、电脑、动作、结果及插件 ID，含失败与预览。用 `--before <row-id>` 翻页。直接运行本机 `bonfire plugin` 的动作由本机处理，hub 只收到更新后的目录。
- `firelink plugin` 管理 hub 本机的插件。配对后，在 `bonfire plugins` 命令中用 `hub` 替代机器 ID，即可远程管理 hub 插件。安装与权限扩张同样需要预览和确认。

**生命周期**：

- 随宿主启动，不等它：hub、daemon 先起来，插件后接上。
- 请求默认 30 秒超时；每 30 秒探一次活，连着 3 次没回就重启；崩了按 2 秒到 5 分钟退避重启。
- 机器上改完会更新目录。环境插件的运行配置在 daemon 启动时读取，重启 daemon 后生效。MCP 工具在启动新会话时读取当前设置。
- Firelink 检测到已安装版本、配置或密钥变动时重启对应进程。Linux Landlock 只给进程读自己的版本目录和必要运行文件、写自己的 `data/work/`。数据库和其他插件的密钥目录不在许可内。内核缺少隔离能力时，插件保留为待重启，Firelink 继续服务。
- Hub 插件的 stderr 被丢弃，避免日志带入环境密钥。目录提供运行状态和事件丢弃计数。
- 没有专门的插件日志接口；客户端插件页还没显示运行状态和错误数（也没有丢弃事件计数）。

## 5. 界面：插件声明，客户端画

- 插件不能带客户端代码。它交出一棵用固定组件拼的树，hub 校验过再下发，iOS、Android、网页各自用原生控件画。
- 第一版的组件：`text`、`metric`（数字加标签）、`row`（一行，可点）、`list`、`button`（触发插件的一个动作）、`field`（输入）、`image`（blob）、`markdown`。颜色只有语义色（正常、提醒、危险、次要）。
- 能放在哪：管理页里的插件设置页、插件自己的页面（侧边栏一项）、项目页的一张卡、Agents 页的一行。不能盖住或改核心的界面。
- 组件集带版本号；客户端不认识的组件按「需要更新 App」画，不崩。

## 6. 主手机和别的手机

### 6.1 角色

- 每个 hub 最多一台**主手机**，由 owner 在设置里指定，随时可换。设备被移除，标记跟着清掉。
- 只有主手机：
  - 在系统里申请日历、提醒、健康、位置、通知这些权限；
  - 向 hub 登记它能提供哪些数据（`device.calendar`、`device.health`……）；
  - 回答 agent 和插件要这些数据的请求；写操作（加日程、记一条健康数据）在它上面弹确认。
- 别的手机：不申请这些权限，不登记，不回答数据请求。看和指挥 agent（发话、答卡、派活）照常（用户定）。
- 主手机是 iPhone。Android 先只当别的手机；以后要能在设置里把主手机换成 Android（备用机），换过去用 Health Connect。

### 6.2 取数据

- agent 和插件要数据时，hub 只问主手机。
- 主手机在线：直接问。
- 不在线：iOS 发一次静默推送叫醒，最多等 20 秒；还不在，就回「主手机离线」。**不让别的手机代答**（位置、健康换一台手机就是错的数据）。
- 锁屏时 iOS 读不了健康数据：主手机在前台和后台被叫醒时，把最近的汇总写进一份本机快照（加密、不进备份）；锁屏时用快照回答，结果里带「来自快照」和时间。
- 写操作离线时可以排队，等主手机回来按顺序确认；投递中途断了，状态记成「不确定」，**不自动重发**。
- 区分清楚三种失败：主手机离线；主手机在线但这类数据没开；用户在手机上拒绝了。

### 6.3 谁能拿到这些数据

- 设备数据的工具只给 Fire Keeper（用户定）。项目的 Keeper、Leader、Worker 拿不到原始的日历、健康数据。
- Fire Keeper 整理出来的东西可以给 Keeper 读：比如 Fire Keeper 从日历和消息里整理出「今日待办」，用户让某个 Keeper 去读，Keeper 直接开工。
  - Fire Keeper 用 `bonfire keeper-out add|done|list` 维护几张清单（今日待办之类），存在 hub 上；
  - Keeper、Leader 用 `bonfire keeper-out list` 只读；不能改，也读不到清单以外的设备数据；
  - 客户端在 Fire Keeper 页能看到这些清单。
- 健康数据单独一档权限，默认不给任何插件。

### 6.4 协议上要加的

- 设备的「主手机」标记，客户端能看到哪台是主手机。
- 主手机登记数据能力、hub 转发数据请求、手机回结果（带请求 id，重连后能补交）。
- 写请求的确认和离线队列。
- agent 侧：`bonfire device calendar|health|location …`，走会话 token，hub 按角色和权限放行。

## 7. 和现在的关系

| 现在 | 改成 |
| --- | --- |
| 插件只在电脑上、只能报环境（`architecture.md` 第 5.7 节） | 电脑和 hub 都能跑插件；扩展点按第 3.3 节 |
| `redesign.md` 第 10 节：插件没有界面、不给 agent 加工具、hub 不跑插件 | 第 3、5 节放开：声明式界面、工具、hub 插件 |
| herdr 和运行时两套 agent 适配合同 | 合成一份（`agent` 扩展点） |
| 队伍、账本、看板等写在 hub、daemon 里 | 过插件接口，能关掉；先在仓库里，不急着拆进程 |
| 能力字符串在握手里协商 | 不变；每个插件在握手里多报一个 `plugin.<id>`，客户端据此显隐入口 |

## 8. 分期（定稿以后）

| 期 | 内容 |
| --- | --- |
| P0 | 核心边界：架构测试（核心不 import 插件包）；列出要过接口的调用（摸底报告里的耦合点） |
| P1a | 电脑这边：清单、源（`git`、`dir`，可设多个）、装卸升级、设置和密钥、`agent_tools`；把现有 `[[plugins]]` 环境插件并进清单；第一个插件（`bonfire-extensions` 里给 Fire Keeper 接工作 IM） |
| P1b | hub 这边：hub 上的源和宿主、权限令牌、`events`、`notify`、`tools`；客户端「插件」页（列表、装卸、设置、填密钥、看状态） |
| P2 | 主手机：设置里指定、iOS 提供日历和健康运动（含锁屏快照）、`bonfire device …` 只给 Fire Keeper；Fire Keeper 的清单（`bonfire keeper-out`），Keeper 只读 |
| P3 | 声明式界面 v1（第 5 节），三端一起画 |
| P4 | 把内置功能挪到插件接口后面：看板、实时活动、人设图、终端、隧道、串联、账本数据源；最后队伍 |
| P5 | 两套 agent 适配合成一份 |

## 9. 用户定的（2026-11-29）

| 问题 | 答复 |
| --- | --- |
| 别的手机「只负责看」 | 只是不提供数据，发话、答卡、派活照常 |
| 设备数据给谁 | 只给 Fire Keeper；Keeper 能读 Fire Keeper 整理出来的清单（第 6.3 节） |
| 第一批数据 | 日历、健康运动。提醒事项、位置先不做 |
| hub 上跑插件 | 同意 |
| 主手机 | iPhone；Android（备用机）先当别的手机 |
| 另外要的 | 让 Fire Keeper 能读工作 IM 的消息：用 `agent_tools`，接本机已有的客户端提供的 MCP 或命令行，只给 Fire Keeper |

分期跟着改：P2 是「主手机：日历、健康运动 + Fire Keeper 的清单」；`agent_tools` 和第一个工作 IM 插件放进 P1，因为它不用等界面和主手机。
