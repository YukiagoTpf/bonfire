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

2026-12-04 起，一个项目就是一台电脑上的一个文件夹。项目由用户在 App 里「添加项目」得来，hub 不再按仓库身份自动建项目，也不按远端合并。

### 2.1 对象

- hub 上的对象 `Project`：`id`、`name`、`keys`、`locations`、`created_at_ms`、`pinned`、`rev`、`remote`。
- `locations` 只有一项：`machine_id`、`env_id`、`dir`。`dir` 是项目根，就是用户选的那个文件夹，不往上找检出根。monorepo 里的不同子文件夹可以是不同的项目，就像两个检出一样。2.6 节迁移来的项目，根照旧是原来记下的位置（检出根）。
- 身份：`keys` 只有一项 `dir:<machine_id>:<env_id>:<项目根>`。同一电脑、同一环境、同一个根只有一个项目。
- `remote`：检出的规范化远端，只用来显示，也可以在添加面板里提示「同一个仓库的另一个检出」。两个检出（比如 `trunk` 和 `trunk_02`）即使远端相同、分支不同，也是两个项目，各有自己的 Smith、任务和账本。
- 名字：默认取项目根的最后一段。重名的项目照样可以有；客户端靠电脑名和目录区分。用户能改名。

### 2.2 三种文件夹

| 文件夹 | 项目根 | `remote` |
| --- | --- | --- |
| 在 git 检出里，有远端（GitHub、自建 GitLab、任何主机） | 选的文件夹 | 规范化远端：去掉协议、用户名和口令、末尾的 `.git`，主机名小写。`git@github.com:me/x.git` 和 `https://github.com/me/x` 都是 `github.com/me/x`。远端选法同 `repoface.go`（origin 优先）。不联网 |
| 在 git 检出里，没有远端 | 选的文件夹 | 空 |
| 不在 git 里 | 选的文件夹 | 空 |

- 文件夹在 git 检出里时，所在的检出根、分支和远端只作为信息显示。

- 仓库头像在自建或私有主机上取不到时，安静地退回文件夹头像。
- 嵌套：会话归到同一电脑、同一环境里包含它工作目录的最深的项目根（项目根就是添加的文件夹）。不在任何项目根下的会话不归项目，在界面上是独行（发现的 agent）。

### 2.3 会话怎么归项目

- daemon 照旧在会话摘要里报 `repo_key`、`repo_root`。它们只是信息：hub 用会话的工作目录按上面的「最深的项目根」找项目，填 `SessionSummary.project_id`。
- 没有找到就留空。hub 不为任何会话自动建项目。
- 路径比较：同一环境按它报的路径比。Windows 路径不分大小写，`\` 和 `/` 等同。
- `ProjectContextRequest` 按环境和会话工作目录（`dir`）找项目。`ReportGitCommits` 报的是一个检出，流水记给这个环境里根在这个检出里面或就是检出根的每个项目（同一检出的几个子文件夹项目都收到主干提交，各自去重）。旧 daemon 不给 `dir` 时，只在这个环境恰好有一个项目带这个远端时采用。

### 2.4 添加项目

- owner 在 App 里选电脑和环境，再选文件夹：电脑上在跑的 agent 的目录、herdr 工作区（带分支）、最近的目录、常用目录下找到的检出、手输的路径（带补全），桌面端在本机时可用系统的文件夹选择框。
- daemon 检查文件夹存在、可读、在 `[policy] allowed_dirs` 里，并报所在的检出根、远端和分支（`CheckFolder`）。hub 以选的文件夹为根，按 2.1 节的身份找到或新建项目，回 `Project`。重复添加同一个文件夹回已有的项目。运行中和已结束的会话都按最深的项目根重新归属，Fire Keeper 始终独立。
- 再次添加已移除的文件夹会恢复原项目，沿用原 ID、名称和置顶状态（第 2.8 节）。
- 添加以后，项目没有会话也照常显示、能开 Smith、能新建会话。
- 协议见 `protocol.md` 第 5.9 节（能力 `add_project`，环境能力 `folders`）。

### 2.5 合并和改名

- 改名照旧。
- `MergeProjects` 保留给旧客户端：把源项目的流水、沉淀、任务、会话搬到目标项目，删掉源项目；源项目的位置不并过去（一个项目只有一个文件夹）。新客户端不再提供「合并」。

### 2.6 迁移（2026-12-04 之前的项目）

旧 hub 按仓库身份自动建项目，一个项目可能有好几处位置。新 hub 第一次启动时迁移一次：

1. **备份**：迁移前用 `VACUUM INTO` 把数据库整份拷成 `hub.db.before-project-split-<时间>`，放在数据目录。
2. **先确定每个目录归哪个旧项目。** 同一电脑、同一环境里的规范化路径只占一个位置。Windows 的大小写和分隔符按第 2.3 节处理。同一个旧项目记录过多种写法时，保留第一种写法作为项目根。
   - 多个旧项目登记同一位置时，先比较各自在这个位置的 Smith，活动时间最近的项目取得该位置。没有 Smith 或时间相同时，再比较各自在此位置最近的会话。活动时间用 `SessionSummary.updated_at_ms`，已结束的会话也参与，Fire Keeper 除外。
   - 仍不能区分时，取 `Project.created_at_ms` 最早的旧项目。创建时间也相同时，取项目 ID 字典序最小者。比如本地仓库后来添加了 origin，两个旧项目先后登记了同一目录，就按这条规则归到一个目录项目。
3. **每个取得的位置生成一个项目。** 旧项目在自己保有的位置中，选最近活动的 Smith 所在位置保留原 ID、名字和置顶。没有 Smith 时取第一处。其余位置各用新 ID，名字取目录最后一段，沿用原置顶。`keys` 换为 `dir:` 身份，`remote` 取原来的远端 key，本地仓库为空。
4. **按位置分配数据。**
   - 会话按电脑、环境和工作目录归到最深的项目根。任务按 Leader 的电脑、环境和 `task.dir` 归位，`task.dir` 为空时取 Leader 的工作目录。共享位置的会话、任务和能按它们归属的流水跟随该位置。
   - 流水的 `session` 来源按 `ref` 里的会话归位，`task` 来源跟着任务。旧项目还保有位置时，其余流水、沉淀、转交和游标留在保留原 ID 的项目。
   - 旧项目失去全部位置时，剩余会话、任务、各类流水、沉淀、转交和游标一并转给取得其原 Smith 位置的项目，然后为旧 ID 发布删除标记。没有 Smith 时取原记录中的第一处位置。如果不同位置分给不同项目，能按位置归属的数据仍各跟各的位置。流水 ID 和顺序保留，原游标可以在接收项目中续读。
5. **可以撤回。** `project_splits` 保留原项目快照（含名字、置顶、keys 和各位置的原始写法）以及拆分出的 ID 和位置。`project_split_moves` 保留归并目标和每条搬动数据的原归属，包括会话里的转交卡。旧客户端随后再合并项目时，搬动记录也随事务保存。停服后运行 `firelink projects unsplit` 会恢复原 ID、目录、keys、各条数据的归属和游标，并保留迁移后新写的数据。备份留在数据目录。
6. 迁移在一个事务里完成，在库里标记一次。失败时 hub 报错，事务回滚。客户端按普通 fleet 修订接收新增、变更和删除的项目。

### 2.7 旧客户端和旧 daemon

- 旧客户端照 `SessionSummary.project_id` 分组，不受影响；它们没有「添加项目」，只看到迁移来的和别的设备添加的项目。
- 旧 daemon 不报 `repo_root` 时，hub 用会话工作目录找项目。旧 daemon 没有 `folders`，在它的环境上不能添加项目，客户端不提供这个环境。

### 2.8 移除项目

- owner 用 `RemoveProject` 移除项目。hub 将项目归档，保留原 ID 下的任务、流水、沉淀、转交和游标，方便日后恢复。归档期间，账本请求返回 `not_found`，已有订阅结束。
- 原项目的运行中和已结束会话按第 2.3 节重新归属。例如移除 `/home/me/proj/app` 后，其中的会话归入已添加的父项目 `/home/me/proj`。没有匹配的项目根时归属留空。Fire Keeper 始终独立。
- 支持账本的旧客户端照常处理 fleet 里的项目和任务删除标记。重新添加同一台电脑、同一环境的同一个文件夹后，原项目和任务重新出现，账本可从原游标续读。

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
| `project_splits`、`project_split_moves` | 第 2.6 节的迁移记录，撤回用 |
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
