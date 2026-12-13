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

2026-12-07 起按文件系统：同一台电脑上共用文件系统的环境（herdr 环境和它旁边的无界面运行时）是同一个地方（第 2.1.1 节）。

### 2.1 对象

- hub 上的对象 `Project`：`id`、`name`、`keys`、`locations`、`created_at_ms`、`pinned`、`rev`、`remote`。
- `locations` 只有一项，含 `machine_id`、`env_id`、`dir`。`env_id` 是拥有这个文件系统的环境（第 2.1.1 节）；`dir` 是用户选的项目根。monorepo 的两个子目录可以分别添加。旧项目按第 2.6 节从原记录中选一个根。
- 身份：`keys` 只有一项 `dir:<machine_id>:<文件系统环境>:<项目根>`。同一电脑、同一文件系统、同一个根只有一个项目：在哪个环境里添加的、在哪个环境里跑的会话，都归到它。
- `remote` 保存检出的规范化远端，供显示和添加面板提示。用户分别添加 `trunk` 和 `trunk_02` 后，即使远端相同，两个项目也各有自己的任务和账本。
- 名字：默认取项目根的最后一段。重名的项目照样可以有；客户端靠电脑名和目录区分。用户能改名。

### 2.1.1 文件系统环境

- 环境报 `EnvInfo.files_env_id`（`protocol.md` 第 11.1 节）：与它共用文件系统的环境的 id，空表示它自己的。无界面运行时填它旁边的 herdr 环境 id（本机 daemon 是 `native`，WSL 里是 `wsl:<发行版>`）。
- 项目的环境以文件系统环境为准（`internal/hub/files_env.go`）：项目键、按工作目录找项目（`deepest(machine, env, cwd)`）、`ProjectContextRequest`、Git 提交归属都按它算。Windows 原生环境和 WSL 环境各有各的文件系统，互不相干。
- 不报 `files_env_id` 的旧 daemon：这台电脑同时报了 `native` 时，环境 id `runtime` 算作与 `native` 共用。
- 已有项目按第 2.10 节归并。

### 2.2 三种文件夹

| 文件夹 | 项目根 | `remote` |
| --- | --- | --- |
| 在 git 检出里，有远端（GitHub、自建 GitLab、任何主机） | 选的文件夹 | 规范化远端：去掉协议、用户名和口令、末尾的 `.git`，主机名小写。`git@github.com:me/x.git` 和 `https://github.com/me/x` 都是 `github.com/me/x`。远端选法同 `repoface.go`（origin 优先）。不联网 |
| 在 git 检出里，没有远端 | 选的文件夹 | 空 |
| 不在 git 里 | 选的文件夹 | 空 |

- 文件夹在 git 检出里时，所在的检出根、分支和远端只作为信息显示。

- 仓库头像在自建或私有主机上取不到时，安静地退回文件夹头像。
- 嵌套：会话归到同一电脑、同一文件系统里包含它工作目录的最深的项目根（项目根就是添加的文件夹）。不在任何项目根下的会话不归项目，在界面上是独行（发现的 agent）。

### 2.3 会话怎么归项目

- daemon 照旧在会话摘要里报 `repo_key`、`repo_root`。它们只是信息：hub 用会话的工作目录按上面的「最深的项目根」找项目，填 `SessionSummary.project_id`。
- 会话在 Bonfire 建的 worktree 里时，hub 用它在原检出里的对应目录找项目。
- 没有找到就留空。hub 不为任何会话自动建项目。
- 路径比较：同一文件系统按它报的路径比。Windows 路径不分大小写，`\` 和 `/` 等同。
- `ProjectContextRequest` 按环境（换算成文件系统环境）和会话工作目录（`dir`）找项目。`ReportGitCommits` 报的是一个检出，流水记给这个文件系统里根在这个检出里面或就是检出根的每个项目（同一检出的几个子文件夹项目都收到主干提交，各自去重）。旧 daemon 不给 `dir` 时，只在这个文件系统恰好有一个项目带这个远端时采用。

### 2.4 添加项目

- owner 在 App 里选电脑和环境，再选文件夹：电脑上在跑的 agent 的目录、herdr 工作区（带分支）、最近的目录、常用目录下找到的检出、手输的路径（带补全），桌面端在本机时可用系统的文件夹选择框。
- daemon 检查文件夹存在、可读、在 `[policy] allowed_dirs` 里，并报所在的检出根、远端和分支（`CheckFolder`）。hub 以选的文件夹为根，按 2.1 节的身份找到或新建项目（记在文件系统环境上），回 `Project`。在共用文件系统的环境里重复添加同一个文件夹回已有的项目。运行中和已结束的会话都按最深的项目根重新归属，Fire Keeper 始终独立。
- 再次添加已移除的文件夹会恢复原项目，沿用原 ID、名称和置顶状态（第 2.8 节）。
- 添加以后，项目没有会话也照常显示、能开 Keeper、能新建会话。
- 协议见 `protocol.md` 第 5.9 节（能力 `add_project`，环境能力 `folders`）。

### 2.5 合并和改名

- 改名照旧。
- `MergeProjects` 保留给旧客户端：把源项目的流水、沉淀、任务、会话搬到目标项目，删掉源项目；源项目的位置不并过去（一个项目只有一个文件夹）。源项目的 id 留作别名，按 id 的请求解析到目标项目。新客户端不再提供「合并」。

### 2.6 旧项目的目录迁移

旧 hub 按仓库身份建项目，常把临时工作树也记为项目位置。第一版迁移（构建 1373）把各个位置都变成了项目。第二版只为每个旧项目保留一个根。

1. 每个会话只给自己旧项目中包含其工作目录的最深位置计一次活动。路径按第 2.3 节匹配。同一位置有多种写法时沿用第一种。活动时间取 `SessionSummary.updated_at_ms`，包括已结束会话，排除 Fire Keeper。
2. 旧项目保留最近活动的 Keeper 所在的位置。多个 Keeper 同时活动时取完整会话标识字典序最小的一个。没有 Keeper 时取最近有会话活动的位置。时间并列时取记录靠前的位置。没有会话时取第一处。
3. 保留的项目沿用原 ID、名字、置顶、创建时间和远端，身份改为 `dir:` key。若多个旧项目选中同一个根，依次比较该处最近的 Keeper、最近的会话、较早的项目创建时间和较小的项目 ID。其余旧项目归并给胜者。用户在第一版迁移后手动添加的项目保留原 ID。同目录发生冲突时，手动添加的项目优先。
4. 所有普通会话和 Keeper 按工作目录归到最终最深的项目根，匹配不到就归入独行。一个项目可以容纳多个 Keeper。Fire Keeper 的项目 ID 始终为空。例如保留 `/home/me/proj` 后，里面 `.claude/worktrees/x` 的会话归入该项目。
5. 任务、所有来源的流水、沉淀、转交记录和会话里的转交卡都随原项目归属。原项目被归并时，这些数据一起转到接收项目。流水的 ID 和顺序保留，旧游标可在接收项目中续读。

hub 启动时读取 `meta.project_folder_migration`。迁移已有数据库前，先用 `VACUUM INTO` 在数据目录备份为 `hub.db.before-project-resplit-<时间>-<后缀>`。

| 启动前标记 | 启动时的操作 |
| --- | --- |
| 空或尚无标记 | 直接执行第二版。 |
| `split` | 在同一事务内先撤回第一版，再执行第二版。第一版之后写进工作树项目的数据随旧项目归位，新会话按工作目录归属。 |
| `unsplit` | 第一版已经手动撤回，直接执行第二版。 |
| `split2`、`unsplit2` | 保持当前状态。 |
| 其他值 | 启动报错。 |

迁移成功后标记为 `split2`。事务失败时全部回滚。项目、会话和任务共用一个 fleet 修订，移除的项目 ID 发布墓碑。

停服后运行 `firelink projects unsplit` 可撤回当前版本。第二版用 `project_splits` 保存原项目快照，用 `project_split_moves` 保存变动归属。旧客户端随后合并项目时也记入日志。撤回会恢复旧项目、目录写法、数据归属和游标，保留迁移后新写的数据，并标记为 `unsplit2`。撤回第一版则标记为 `unsplit`，下次启动会执行第二版。

### 2.7 旧客户端和旧 daemon

- 旧客户端继续按 `SessionSummary.project_id` 分组。重连后按 fleet 墓碑移除第一版拆出的工作树项目和被归并的旧项目。其他设备手动添加的项目照常显示。
- 旧 daemon 不报 `repo_root` 时，hub 用会话工作目录找项目。旧 daemon 没有 `folders`，在它的环境上不能添加项目，客户端不提供这个环境。
- 旧 daemon 不报 `files_env_id`：按第 2.1.1 节的规则算文件系统。

### 2.8 移除项目

- owner 用 `RemoveProject` 移除项目。hub 将项目归档，保留原 ID 下的任务、流水、沉淀、转交和游标，方便日后恢复。归档期间，账本请求返回 `not_found`，已有订阅结束。
- 原项目的运行中和已结束会话按第 2.3 节重新归属。例如移除 `/home/me/proj/app` 后，其中的会话归入已添加的父项目 `/home/me/proj`。没有匹配的项目根时归属留空。Fire Keeper 始终独立。
- 选归档不选删除：移除常是误操作或暂时不想看，归档让数据原样留着，重新添加就回来。电脑上的文件夹不动。
- 停服撤回第二版迁移（2.6 节）时，迁移前就有的项目即使后来被移除，也恢复成活动项目。
- 支持账本的旧客户端照常处理 fleet 里的项目和任务删除标记。重新添加同一台电脑、同一文件系统的同一个文件夹后，原项目和任务重新出现，账本可从原游标续读。

### 2.9 从哪里启动

2026-12-07 用户定：客户端开的会话和队伍成员都在无界面运行时环境里跑，herdr 只托管用户在终端里自己开的会话。

- 客户端（手机、桌面、Web、Telegram）发的 `StartSession`，和队伍开的 Keeper、Leader、Worker，hub 都转到与目标文件系统共用的运行时环境（`internal/hub/files_env.go` 的 `routeStartLocked`）。老客户端点名 herdr 环境时同样转过去；它先问的启动配置和不带会话的模型列表也按运行时环境回答。
- owner 协商 `user_leaders` 后可以在开始页直接开 Leader。支持 `worktrees` 的本地运行时能先建 worktree，再启动 Leader 或普通会话（`protocol.md` 第 5.12 节）。
- 要恢复的会话在另一个共用文件系统的环境里还开着时（比如还在终端里），hub 直接回那个会话，不再开第二份。
- 这台电脑没有运行时环境时，启动失败：回 `unsupported` 和一句中文说明（怎么开），不退回 herdr。
- 更早开的、还在终端里的会话（包括 Keeper、Leader），owner 可以在会话页一键切到无头（2026-12-08，`protocol.md` 第 5.11 节）：Claude、Codex 恢复同一段对话；别的 agent、或者对话找不到时，先写 `handoff.md` 再开新的。项目、角色、队伍不变，旧会话指向新会话。
- 在终端里开的会话照旧归入同一个项目。

### 2.10 文件系统归并

hub 启动时读取 `meta.project_files_env_merge`；没有标记时执行一次，之后记为 `merged1`（`internal/hub/project_files_env.go`）。

1. 每个项目记到文件系统环境上（`locations[].env_id` 和 `keys`）。
2. 同一电脑、同一文件系统、同一个根的多个项目归并到最早的那个（`created_at_ms`，并列取 id 小的）：任务、流水、沉淀、转交、会话和置顶都搬过去，其余项目发墓碑。已归档的项目并入同位置的活动项目；没有活动项目时并入最早的归档项目。
3. 同一个提交在两个项目里都记过流水的，归并后只留一条。
4. 被归并的项目 id 记入 `project_aliases`，按 id 的请求（账本分页、沉淀、订阅、记账、合并、改名、移除、`AskKeeper`）照旧解析到接收的项目。客户端本地缓存里的项目按墓碑移除。

执行前用 `VACUUM INTO` 在数据目录备份为 `hub.db.before-project-files-env-<时间>-<后缀>`。`firelink projects unsplit`（第 2.6 节）撤回的是更早的目录迁移：归并之后运行它，被归并掉的项目可能回来，不撤回归并本身。

## 3. 任务

- hub 上的对象 `Task`：`id`、`project_id`、`goal`、`state`（planning、working、waiting、review、done、failed、interrupted）、`leader_session_id`、`leader_session_ids`、`dir`、`branch`、`acceptance`（`criteria[]`：文字和是否满足；`tools[]`；`evidence[]`：blob、种类、一句说明、看没看过）、`created_at_ms`、`updated_at_ms`、`rev`。
- Keeper 或用户开 Leader 时，默认建任务并记流水。没有 Keeper 也可建。owner 或同项目的 Keeper 指定已有的开放任务时，新 Leader 加入该任务。一个任务可有多个 Leader，各自管理自己的 Worker。
- `leader_session_ids` 按加入顺序保存完整会话键。旧任务按单成员读取。续接替换原位置，首项始终等于 `leader_session_id`。目标、目录和 worktree 分支按首个 Leader 记录。每个 Leader 和它的 Worker 都带同一个 `SessionSummary.task_id`。
- 只完成某个 Leader 会连同它的 Worker 一起结束，其他 Leader 继续工作。完成整个任务会等每个会话确认关闭再记 done。恢复已完成会话会清除其完成标记，重开任务，其他已完成会话保持原样。详见 [协议 5.12](protocol.md#512-用户开的-leader-和-worktree)。
- 还有其他 Leader 在工作时，单个 Leader 退出不结束任务。最后一个 Leader 退出时，沿用以下规则（`protocol.md` 第 5.10 节）：
  - Leader 熄火，或者一轮做完以后退出：算 done，流水「已完成：<目标>」。
  - Leader 在一轮中间没了（崩溃、窗格关了、herdr 重启）：进 interrupted，流水「中断：<目标>」，Leader 进首页等你，卡片上「恢复会话」「标为完成」「放弃」。恢复以后回到 working（流水「继续：<目标>」）；标为完成进 done（「已完成：」）；放弃进 failed（「放弃：」）。
  - 以前所有结束都算 done，崩溃也记成「已完成」。
- Leader 用命令维护：`bonfire task state <state>`、`bonfire task criteria add <文字>`、`bonfire task criteria met <序号>`、`bonfire task criteria tools [工具…]`、`bonfire task evidence <文件> <说明>`（文件走现有的 share 流程变 blob）。只能改自己的任务。
- 普通会话不建任务。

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
- **Keeper 每轮读增量**：运行时 Keeper 开始新一轮时，daemon 把上一轮以来的流水按写入顺序放在用户消息前，标明来源，每轮最多 30 条。新 Keeper 以开会话时的简报游标为起点；没有游标时，从最近 30 条开始。daemon 在适配器接收新轮后更新会话记录，重启时接着读。轮中插话和斜杠命令沿用原来的发送方式。
- **读取和显示**：hub 只给已登记项目位置的机器和环境返回简报和增量。首次从新环境打开时，会话照常启动，位置登记后可读增量。daemon 在上报实时和历史对话时，从用户文字开头去掉它添加的流水、工具手册和项目简报前缀。排队仍显示用户原文。

## 6. Fire Keeper（F1）

- **角色**：`SessionRole` 加 `SESSION_ROLE_FIRE_KEEPER`。一个用户一个（一个 hub 一个），在 owner 指定的电脑上用运行时跑。
- **怎么开**：客户端在没有 Fire Keeper 时，「开一个 Fire Keeper」选电脑和 agent（默认 Claude），hub 记下这台电脑。daemon 报了 `ledger` 时，hub 用带角色的 `StartSession` 启动，daemon 保留角色。会话结束后再开就是新的会话，旧的留着可看。旧 daemon 仍可用显式工作目录启动，由 hub 保存角色。
- **它的记忆**：启动请求省略工作目录时，daemon 使用 `~/.bonfire/fire-keeper/`（设置了 `BONFIRE_HOME` 时用它下面的 `fire-keeper/`）。目录在 Unix 上的权限为 `0700`，Windows 上继承父目录权限。Fire Keeper 自己维护里面的文本文件。显式给出允许的工作目录时使用指定目录。
- **看**：它能用 `bonfire project log|notes <项目>` 查询本 hub 的任一项目，用 `bonfire fleet` 看本 hub 的状态快照。会话 token 只给这些查询和起草转交授权。其他运行时会话用 `bonfire fleet` 时，hub 拒绝会话身份后，命令按设备配对信息连接。
- **交给项目**：只有用户明确说「交给 X」时才做（`redesign.md` 第 8 节）。客户端的转交卡由 Fire Keeper 用 `bonfire handoff <项目> <内容>` 起草（这时不发），用户点「发给 X Keeper」才发：
  - hub 在 X 的流水里记一条 `user` 来源的条目（L1 之前没有账本，就跳过这一步）；
  - 给 X 的 Keeper 发一条带出处的消息：「来自 Fire Keeper（用户确认过）：…」；X 没有 Keeper 就像 `bonfire keeper` 那样开一个。
  - 最近 20 张转交卡的状态（起草、发送中、已发、失败）随 Fire Keeper 会话摘要走，客户端照 `layout.md` 第 12.4 节画。hub 在开始投递前把确认和流水一起持久化，重启后报告结果不明，不自动补发。
- **工具手册**：启动时附上 `integrations/team/fire_keeper.md`，说明项目查询和转交草稿命令的参数、返回值和副作用。
- **换 agent**：owner 选电脑和另一个启动配置，由 hub 执行。先检查目标能启动，再请空闲的 Fire Keeper 在当前记忆目录写 `handoff.md`，记下手头的事、未完的线索和要记住的事，回「交接写好了」。忙时由用户选择「等这一轮结束」「中断后交接」或「跳过交接」。等待旧工作超过五分钟时保留旧会话；交接失败或超时后继续并提示。
- **交接结果**：确认旧会话结束才开新的。留在同一环境时复用旧工作目录，换环境时使用目标的默认记忆目录，原笔记留在原处。新会话首条消息提供本地笔记和 `handoff.md` 的位置及读取方式。从上次对话可以看旧记录，项目账本、任务和已确认转交仍在 hub，插件按 Fire Keeper 角色配置。

## 7. 没定、先按默认做的

| 问题 | 默认 |
| --- | --- |
| 流水保留多久 | 一直留；以后按项目设上限 |
| 跨 hub | 不读别的 hub 的账（`redesign.md` 第 14 节第 4 条） |
| Keeper 原来的 `.bonfire/keeper.md` | 先保留。Keeper 优先用账本，账本命令不可用时再用这个文件，内容可另行迁入沉淀 |
| 背景简报给 herdr 会话 | 不给（管不着它的启动参数） |

