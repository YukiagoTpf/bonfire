# 项目、任务、账本和 Fire Keeper：实现设计

`redesign.md` 第 6–8 节定了方向，这里定怎么做。改了这里的设计，同一个提交里改 `protocol.md`、`architecture.md`。

## 1. 范围和顺序

| 期 | 内容 | 依赖 |
| --- | --- | --- |
| L1 | 协议和 hub：项目、任务、账本的对象、存储、请求；`bonfire project`、`bonfire task` 命令 | — |
| L2 | daemon：报仓库身份、收主干提交、新会话带背景、Keeper 每轮读增量 | L1 |
| L3 | 客户端：项目页（流水、沉淀、任务），用户审沉淀（界面设计见 `layout.md` 第 12.7 节） | L1 |
| F1 | Fire Keeper 简化版：角色、会话怎么认、「交给项目」 | 和 L1 并行；转交写账本等 L1 |

SuperAgent 在界面上叫 Fire Keeper，代码和协议里叫 `fire_keeper`（不叫 super）。

## 2. 项目

- hub 上的对象 `Project`：`id`、`name`、`keys`（认它的身份，下面）、`locations`（每台电脑上的目录：`machine_id`、`env_id`、`dir`）、`created_at_ms`、`pinned`、`rev`。
- **身份（key）**：daemon 在会话摘要里报 `repo_key`：
  - 有远端：规范化的远端地址。去掉协议、用户名和口令、端口外的多余部分、末尾的 `.git`，主机名小写。`git@github.com:me/x.git` 和 `https://github.com/me/x` 都是 `github.com/me/x`。远端选法同 `repoface.go`（origin 优先）。
  - 没有远端：`local:<machine_id>:<仓库根的绝对路径>`。
  - 不在 git 仓库里：`repo_key` 为空，会话不归项目（独行，界面上照旧按目录名分组）。
- daemon 同时报 `repo_root`。同一个检出目录下的不同工作子目录共用一个项目位置。旧 daemon 省略根目录时，hub 沿用会话的工作目录。
- hub 收到一个没见过的 key，自动建项目，名字取远端最后一段或目录名。
- 用户能改名、合并（把一个项目的 keys 并到另一个；流水、沉淀、任务一起搬）。
- 会话摘要加 `project_id`（hub 填），客户端按它分组，不再自己推。

## 3. 任务

- hub 上的对象 `Task`：`id`、`project_id`、`goal`、`state`（planning、working、waiting、review、done、failed）、`leader_session_id`、`dir`、`acceptance`（`criteria[]`：文字和是否满足；`tools[]`；`evidence[]`：blob、种类、一句说明、看没看过）、`created_at_ms`、`updated_at_ms`、`rev`。
- 来源：现在的队伍。开 Leader 的时候（`bonfire team` 起 Leader）hub 建一个任务，`goal` 取派活的那句话，Leader 是它的 `leader_session_id`。Leader 结束、熄火时任务进 done 或 failed（Leader 用 `bonfire task state` 自己定；没定的，Leader 结束算 done）。
- Leader 用命令维护：`bonfire task state <state>`、`bonfire task criteria add <文字>`、`bonfire task criteria met <序号>`、`bonfire task criteria tools [工具…]`、`bonfire task evidence <文件> <说明>`（文件走现有的 share 流程变 blob）。只能改自己的任务。
- 不经队伍开的会话不建任务。

## 4. 账本

### 4.1 存储（hub，SQLite）

| 表 | 列 |
| --- | --- |
| `projects`、`project_keys` | 见第 2 节；key 唯一 |
| `tasks` | 见第 3 节 |
| `ledger_entries` | `id`、`project_id`、`at_ms`、`source`、`text`（一句话，最多 500 字）、`ref`（会话、任务、提交号）、`dedupe`（唯一，可空） |
| `ledger_notes` | `id`、`project_id`、`kind`（decision、convention、open、pitfall）、`title`、`body`、`reviewed`、`updated_at_ms`、`rev` |
| `ledger_note_history` | 每次改沉淀留一份旧的：`note_id`、`at_ms`、`by`（设备或会话）、`title`、`body` |

流水只增不删；沉淀能改，改了留历史；删一条沉淀是标记删除。

### 4.2 流水从哪来（L1 做前三种，L2 做 git）

| 来源 | 怎么写 | 去重 |
| --- | --- | --- |
| `session` | 一轮结束且有 `Turn.digest`，或 agent 用 `bonfire project add` 记一条。文字加上会话名，`ref` 是完整会话标识 | 摘要按轮 id；手动记的条目各自保存 |
| `task` | 任务新建、状态变化、验收条目满足、加证据 | 任务 id + 事件 |
| `user` | 客户端「记一条」；Fire Keeper 的转交（第 6 节） | — |
| `git` | daemon 报主干上新的提交（第 5 节） | 项目 id + 提交号 |
| `plugin` | 以后（`redesign.md` 第 10 节） | 插件给 |

### 4.3 协议

- 项目、任务放进 `fleet`（对象少、变化慢），各带 `rev`，删除走墓碑。
- 流水、沉淀量大，按请求取：
  - `LedgerPage{project_id, before_id, limit}` → 条目，新的在前；
  - `LedgerNotes{project_id}` → 全部沉淀；
  - 订阅 `ledger/<project_id>`：新条目、沉淀的改动实时推。
- 写：
  - `AddLedgerEntry{project_id, text}`：客户端记一条（source user）；
  - `SaveLedgerNote{project_id, note}`：新建或改（带 `rev` 防覆盖，`rev` 不对回 `conflict`）；`reviewed` 只有客户端能置；
  - `RenameProject`、`MergeProjects`。owner 才能做。
- agent 侧（daemon 转发，靠会话 token 认人，同 `bonfire team`）：`bonfire project log [-n N] [-since <id>]`、`bonfire project notes`、`bonfire project note add|edit`（Keeper 才能写沉淀，写的 `reviewed = false`）、`bonfire project add <一句话>`。
- 字段编号只增，按 `protocol.md` 第 2.3 节。

## 5. daemon（L2）

- **仓库身份**：herdr 和运行时环境按会话工作目录查 Git，按目录缓存。两者用和 `repoface.go` 相同的远端选择。Windows 和 WSL 各自查 Git、按 agent 看到的路径上报。
- **主干提交**：每个检出位置首次扫描只记录主干当前提交。以后每 10 分钟、会话结束或离开原目录时查 `git log <上次的提交>..<默认分支> --first-parent`。若设置了 `origin/HEAD`，用它指向的分支，优先取同名本地分支，再取远端跟踪分支。否则找本地 `main`，再找 `master`。每次最多取 50 条，从最早未上报的提交开始。hub 在同一项目内用提交号去重，保存主题行和作者名。daemon 收到 hub 确认才更新提交游标，检测到主干分叉改写时重新记录基线。只查本地 Git，有超时和输出限制，命令用 `sysproc.HideWindow`，并关闭 fsmonitor 和分页程序。
- **新会话带背景**：新建运行时会话时，daemon 向 hub 请求最多 2000 字的项目简报。先是经确认的沉淀，再是其他沉淀，然后是最近 20 条流水，达到上限即截断。Claude 用 `--append-system-prompt`，Pi 和声明支持的 ACP 适配器用自己的追加方式，其余适配器把带标记的简报放在首条消息前。
- **Keeper 每轮读增量**：运行时 Smith 开始新一轮时，daemon 把上一轮以来的流水按写入顺序放在用户消息前，标明来源，每轮最多 30 条。新 Smith 以开会话时的简报游标为起点；没有游标时，从最近 30 条开始。daemon 在适配器接收新轮后更新会话记录，重启时接着读。轮中插话和斜杠命令沿用原来的发送方式。
- **读取和显示**：hub 只给已登记项目位置的机器和环境返回简报和增量。首次从新环境打开时，会话照常启动，位置登记后可读增量。daemon 在上报实时和历史对话时，从用户文字开头去掉它添加的流水、团队指南和简报前缀。排队仍显示用户原文。

## 6. Fire Keeper（F1）

- **角色**：`SessionRole` 加 `SESSION_ROLE_FIRE_KEEPER`。一个用户一个（一个 hub 一个），在 owner 指定的电脑上用运行时跑。
- **怎么开**：客户端在没有 Fire Keeper 时，「开一个 Fire Keeper」选电脑和 agent（默认 Claude），hub 记下这台电脑。daemon 报了 `ledger` 时，hub 用带角色的 `StartSession` 启动，daemon 保留角色。会话结束后再开就是新的会话，旧的留着可看。旧 daemon 仍可用显式工作目录启动，由 hub 保存角色。
- **它的记忆**：启动请求省略工作目录时，daemon 使用 `~/.bonfire/fire-keeper/`（设置了 `BONFIRE_HOME` 时用它下面的 `fire-keeper/`）。目录在 Unix 上的权限为 `0700`，Windows 上继承父目录权限。Fire Keeper 自己维护里面的文本文件。显式给出允许的工作目录时使用指定目录。
- **看**：它能用 `bonfire project log|notes <项目>` 查询本 hub 的任一项目，用 `bonfire fleet` 看本 hub 的状态快照。会话 token 只给这些查询和起草转交授权。其他运行时会话用 `bonfire fleet` 时，hub 拒绝会话身份后，命令按设备配对信息连接。
- **交给项目**：只有用户明确说「交给 X」时才做（`redesign.md` 第 8 节）。客户端的转交卡由 Fire Keeper 用 `bonfire handoff <项目> <内容>` 起草（这时不发），用户点「发给 X Smith」才发：
  - hub 在 X 的流水里记一条 `user` 来源的条目（L1 之前没有账本，就跳过这一步）；
  - 给 X 的 Smith 发一条带出处的消息：「来自 Fire Keeper（用户确认过）：…」；X 没有 Smith 就像 `bonfire keeper` 那样开一个。
  - 最近 20 张转交卡的状态（起草、发送中、已发、失败）随 Fire Keeper 会话摘要走，客户端照 `layout.md` 第 12.4 节画。hub 在开始投递前把确认和流水一起持久化，重启后报告结果不明，不自动补发。
- **角色指南**：启动时附上 `integrations/team/fire_keeper.md`，说明怎么读项目、把自己的笔记写在工作目录，以及怎样请用户确认转交。派活、拆任务和开 Leader 由项目的 Smith 负责。
- **换 agent**：owner 选电脑和另一个启动配置，由 hub 执行。先检查目标能启动，再请空闲的 Fire Keeper 在当前记忆目录写 `handoff.md`，记下手头的事、未完的线索和要记住的事，回「交接写好了」。忙时由用户选择「等这一轮结束」「中断后交接」或「跳过交接」。等待旧工作超过五分钟时保留旧会话；交接失败或超时后继续并提示。
- **交接结果**：确认旧会话结束才开新的。留在同一环境时复用旧工作目录，换环境时使用目标的默认记忆目录，原笔记留在原处。新会话第一条提示要求先读本地笔记和 `handoff.md`。从上次对话可以看旧记录，项目账本、任务和已确认转交仍在 hub，插件按 Fire Keeper 角色配置。

## 7. 没定、先按默认做的

| 问题 | 默认 |
| --- | --- |
| 流水保留多久 | 一直留；以后按项目设上限 |
| 跨 hub | 不读别的 hub 的账（`redesign.md` 第 14 节第 4 条） |
| Keeper 原来的 `.bonfire/keeper.md` | 先保留。Smith 优先用账本，账本命令不可用时再用这个文件，内容可另行迁入沉淀 |
| 背景简报给 herdr 会话 | 不给（管不着它的启动参数） |
