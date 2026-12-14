# 多端准则

**状态：2026-12-14 立。** iOS、iPadOS（SwiftUI）、Android（原生外壳加共用 React）、桌面（Electron 加共用 React）、网页（React）都按这份。

- 这份管「哪些东西各端必须一样、怎么保证一样」。长什么样看 `design-system.md`，逐条细则看 `ui-guidelines.md`，页面看 `layout.md`。
- 两端写法不同没关系，意思、状态、文字、图标、组件、流程必须一样。

## 1. 原则

- 1.1 **同一个东西各端都有。** 概念（任务、Leader、Worker、Keeper、待处理……）、状态、用词、图标、agent 运行时组件、操作，不允许只在电脑上有或只在手机上有。确实只能一端有的（硬件、系统能力、输入方式），写进第 6 节的例外表并写原因。
- 1.2 **同义不同形**（`design-system.md` 2.6）。信息、状态、顺序、文字、图标一致；容器和输入方式按平台：侧栏对首页列表、右栏对底部面板、悬停对长按、Esc 对下滑。
- 1.3 **单一来源加检查门。** 每类东西只在一处登记，各端从登记读，检查脚本比对：

| 类 | 唯一来源 | 生成的文档 | 检查 |
| --- | --- | --- | --- |
| 用词 | `copy/glossary.json` | `docs/glossary.md` | `make copy-check` |
| 图标 | `design/icons.json` | `docs/icons.md` | `make parity-check` |
| agent 运行时组件 | `design/components.json` | `docs/components.md` | `make parity-check` |
| 状态和派生规则（展示模型） | `testdata/agent-ui/`、`testdata/home-model/` 里的共用测试数据 | — | 两端各自的单元测试读同一份数据 |
| 颜色、字号、间距、动效 token | 现在是 `design-system.md` 第 3–5 节手抄到两端；下一步改成一份 `design/tokens.json` 同时生成 CSS 和 Swift，检查两端生成物和正本一致 | — | 待做 |

- 1.4 **先登记，再写代码。** 新概念、新图标、新组件，先在登记表里加一行（两端各用什么、在哪个文件），再在两端实现。
- 1.5 **两端一起合。** 改一端的界面，另一端在同一次合并里跟上。跟不上的，在登记表里把那一端标成 `pending` 并写原因；`pending` 不能带进发版（第 7 节）。

## 2. 用词

- 只用词表里的词（`ui-guidelines.md` 第 11 节）。词表里的词默认各端都用；只在某端用的词必须在词表 `notes` 里写清并能在第 6 节找到原因。
- 状态词各端一样（`design-system.md` 4.2）：工作中、待批准、待回答、计划待批、出错、已中断、已完成、在等 Worker、空闲；汇总叫「待处理」。
- 能用图标加数字说清的不写句子；去掉的字放进悬停提示（电脑）和读屏标签（各端），两处用同一句。

## 3. 图标

- 3.1 一个意思一个图标；一个图标只表示一个意思。各端用对应的系统图标：iOS 用 SF Symbols，React 用 lucide，经 `src/ui/icons.tsx` 导出，页面不直接引 `lucide-react`。iOS 页面用 `BonfireIcon`（由登记表生成），不直接写 `systemName:` 字面量。
- 3.2 `design/icons.json` 每行：`id`、意思、SF Symbol、lucide 名、React 导出名、状态（`ok`、`pending`、`exception`）。两端字形不必一模一样，意思和轮廓要对得上（比如两边都是盾牌）。
- 3.3 状态标记（红环、余烬点、红三角、对勾、墨点）不是图标，是 `design-system.md` 4.2 定的形状，各端各有一个 `StateMark` 组件画。
- 3.4 方向和展开用的箭头（左、右、下）、关闭的叉、更多的三个点属于基本字形，也登记，但不算「意思」重复。
- 3.5 2026-12-14 新定的（任务界面用到的）：

| 意思 | SF Symbol | lucide | 说明 |
| --- | --- | --- | --- |
| 新建任务 | `square.and.pencil` | `SquarePen` | 侧栏、首页按钮、欢迎页 |
| Worker | `hammer` | `Hammer` | 计数胶囊、右栏和面板标题、已完成折叠行 |
| 子 agent | `person.2` | `UsersRound` | 原来 React 用 `Bot`，和 iOS 不一致，改掉 |
| 队伍内部的话 | `person.3` | `Users` | 不变 |
| 项目 Keeper（Keeper 开的任务） | `shield` | `Shield` | |
| Fire Keeper | `flame` | `Flame` | |
| 完成（任务、Leader、Worker） | `checkmark.circle` | `CircleCheck` | 「已完成 N」行也用它 |
| 工具调用次数 | `wrench.adjustable` | `Wrench` | Worker 卡 |
| 用时 | `clock` | `Clock` | Worker 卡 |
| 轮次里的查看文件 | `doc.text` | `FileText` | `eye` 已是「只读模式」 |
| 轮次里的搜索 | `magnifyingglass` | `Search` | |
| 轮次里的修改文件 | `pencil.line` | `PencilLine` | `pencil` 已是草稿 |
| 轮次里的运行命令 | `terminal` | `SquareTerminal` | 同「终端、跑命令」 |
| 改动卡 | `plus.forwardslash.minus` | `Diff` | 同「看改动」，不用文件图标 |
| 其他会话 | `circle.dashed` | `CircleDashed` | 原「独行」 |
| 返回 | `chevron.left` | `ChevronLeft` | 基本字形 |

- 3.6 **agent 的 logo**（2026-12-14 定）。Claude Code、Codex、Pi、Antigravity、Grok 用各家真 logo，不用系统图标，也不自己画：
  - 唯一的源文件是 `design/agent-logos/<agent>.svg`，取自 [lobe-icons](https://github.com/lobehub/lobe-icons)（MIT），商标归各公司（`THIRD_PARTY_NOTICES.md`）。Claude 用星芒，Codex 用 Codex 自己的标（不用 OpenAI 的花）。
  - 颜色：Claude、Antigravity 带 logo 本身的颜色，Codex、Pi、Grok 跟文字同色（`design-system.md` 2.2 的例外）。没有自己 `fill` 的 SVG 就是跟文字同色的。
  - 改了源文件后运行 `node scripts/generate-agent-logos.mjs`，一起提交它生成的：React 的 `apps/web/src/ui/agentLogos.gen.ts`（`AgentMark` 用），iOS 资源目录 `Assets.xcassets/AgentLogos/agent-<agent>`（`AgentGlyph` 用）和 `UI/AgentLogo.swift`。`make parity-check` 带 `--check` 比对，源文件和两端不一致就报错。
  - iOS 画不了的 SVG（Antigravity 用了模糊滤镜）在旁边放同名 PNG（144 像素，从这个 SVG 渲染），iOS 用 PNG，网页仍用 SVG。
  - 尺寸：单独出现（选择器、胶囊、卡片）14 点；头像角标和 Worker 的圆形标里 10 点。没有 logo 的 agent 显示名字的头一两个字母。

## 4. agent 运行时组件

- 4.1 下面这些各端都有，信息和状态一致，从同一个视图模型画：

| 组件 | 说明在 |
| --- | --- |
| 状态标记 | `design-system.md` 4.2 |
| 轮次折行（已处理 N 秒、图标加数字、节奏条）和展开的步骤 | `design-system.md` 6 |
| 子 agent 行 | 同上 |
| Worker 卡、已完成折叠行 | `layout.md` 13.5 |
| 在等 Worker 行 | 同上 |
| 思考行（转圈、工作中、计时、现在在做的事） | `design-system.md` 6 |
| 来源气泡（Keeper、Leader 发来的第一条） | `layout.md` 13.5 |
| 改动卡 | `design-system.md` 6 |
| 批准卡（含改不回来的两步）、计划卡、提问卡、出错卡 | 同上，`layout.md` 13.5 |
| 回执行 | `ui-guidelines.md` 6.4 |
| 输入框、模型三栏、权限胶囊、上下文环、炉丝 | `design-system.md` 6 |
| 任务行和任务卡、Worker 计数胶囊 | `layout.md` 13、14 |
| 节奏条、任务环和清单 | `design-system.md` 6 |

- 4.2 `design/components.json` 每行：`id`、React 文件、Swift 文件、共用测试数据、gallery 和 iOS 预览的名字、状态。
- 4.3 iOS 是原生 SwiftUI，和 React 共享不了组件代码，所以共享的是**展示模型**：一轮里每一步是查看、搜索、运行、修改还是思考，失败没有，折不折，汇总怎么写，Worker 卡显示哪个状态词和哪一行，任务排第几。两端各写一个纯函数算它，组件只负责画。展示模型里的图标写图标登记表的 `id`，不写具体字形，各端自己换成 SF Symbol 或 lucide。
- 4.4 每个组件的派生规则（显示哪个状态词、数字怎么算、按什么排序、预览那一行取什么）写在共用测试数据里：`testdata/agent-ui/*.json`，输入是一段快照，期望是视图模型。React 和 Swift 的单元测试读同一批文件。首页已经这样做（`testdata/home-model/`）。
- 4.5 截图对照（审查用，不是检查门）：gallery（React）和 iOS 预览用同一批测试数据，同一个状态各出一张，放在一页里对着看。改了组件的合并要附这一页。

## 5. 交互逻辑

- 5.1 流程一样：步骤、顺序、确认、撤销的时机、结果写法都一样。

| 流程 | 规则 |
| --- | --- |
| 新建任务 | 先定电脑和项目，再写任务；agent 最后一项是项目 Keeper |
| 打开 Worker | 电脑在右栏，手机在底部面板；都是先列表、再对话、能返回 |
| 几个 Leader | 电脑并排（放不下改标签），手机分段标签 |
| 批准 | 危险的两步：「核对并允许…」→「确认允许这一次」；回执和按钮同词 |
| 中断 | 干活时发送键变停止；只停当前这一轮 |
| 完成 | 有没做完的先确认；完成请求延后 5 秒发，期间可撤销 |
| 能力 | 做不了的不出现（`design-system.md` 2.5）。由 hub 和 agent 的能力决定，不由平台决定 |

- 5.2 输入方式对照：

| 电脑 | 手机 |
| --- | --- |
| 悬停出现的操作（如任务行的「完成」） | 左滑操作，或常显 |
| 右键菜单 | 长按菜单 |
| 悬停提示 | 读屏标签（同一句）；需要时长按看 |
| Esc 关浮层 | 下滑关闭、返回 |
| ⌘↵ 发送 | 发送按钮 |
| 快捷键 | 没有（第 6 节） |

## 6. 例外：只能一端有的

| 东西 | 只在 | 原因 |
| --- | --- | --- |
| 快捷键和快捷键提示 | 电脑 | 没有实体键盘 |
| 终端按键栏（Ctrl、Esc、方向键） | 手机 | 电脑有实体键盘 |
| 扫码配对 | 手机 | 要摄像头；电脑显示二维码 |
| 系统集成：小组件、实时活动、常驻通知、快捷设置磁贴 | 手机 | 系统能力 |
| 系统集成：菜单栏图标、托盘、系统选择文件夹 | 电脑 | 系统能力 |
| 并排看几个 Leader | 电脑 | 屏幕宽度；手机用分段标签，信息一样 |

- 加一行例外要写原因，并在登记表里把对应项标 `exception`。

## 7. 检查门和清单

- 改 [`design/icons.json`](../design/icons.json) 后运行 `node scripts/generate-icons-doc.mjs`。一起提交[图标表](icons.md)和 `apps/apple/Bonfire/UI/BonfireIcon.swift`。没有 SF Symbol 的行不生成枚举项。
- 改 [`design/components.json`](../design/components.json) 后运行 `node scripts/generate-components-doc.mjs`，一起提交[组件表](components.md)。两个生成命令加 `--check` 只检查，不写文件。
- `make parity-check` 跑规则测试，再运行 `node scripts/check-parity.mjs`。需要 Node 24 及以上，会按锁文件安装 Web 依赖。`make web-check` 和 `make ios-test` 都先跑它。
  - 检查登记格式和生成文件。`ok` 要有两端，`pending` 和 `exception` 要写明原因。只有第 6 节的例外能用 `exception`。
  - React 图标的导出名（含同义别名 `aliases`）和 lucide 字形要和 `apps/web/src/ui/icons.tsx` 双向对上。类型导出不算图标。其他源码不能直接引 `lucide-react`。除基本字形外，SF Symbol 和 lucide 字形都不能重复。
  - Swift 检查 `systemName:` 和 `systemImage:` 的字面量，包括三元表达式里的字面量。动态返回的名字要人工核对。模拟器测试逐个加载 `BonfireIcon` 的系统图标。
  - [存量基线](../design/parity-baseline.json)按文件、未登记的 SF Symbol 和出现次数核对，新增和失效都报错。修好后运行 `node scripts/check-parity.mjs --update-baseline`，只能删减，再跑 `make parity-check`。
  - 组件登记的文件都要存在。React 新组件放在 `apps/web/src/ui/agent/`（测试和入口 `index.ts` 除外）。iOS 已有 `apps/apple/Bonfire/UI/AgentComponents.swift`，新拆的组件放在同级 `Agent/`。两个目录里的源文件都要登记。
  - `testdata` 填共用 JSON 文件的仓库相对路径。Web 和 Swift 测试都要引用该文件。Swift 用打包资源时，检查 `apps/apple/project.yml` 里的测试资源路径和测试里的 `forResource:` 名字。
  - `pending` 只出警告；发版脚本遇到 `pending` 就停（`make dist` 前检查）。
- 给人和 agent 的规矩：改了界面，提交说明和报告里要逐个点名每一端（iOS、Android、桌面、网页）是改了、本来就一样，还是标了 `pending`。
- 改界面提交前（加到 `ui-guidelines.md` 第 13 节）：
  - 这次改的东西，另一端有没有？没有就同一次合并补上，或标 `pending` 写原因。
  - 新词进了词表，新图标进了图标表，新组件进了组件表。
  - 共用测试数据加了这次的状态，两端测试都跑过。
  - 附两端同一状态的截图。

`make dist` 在写入产物前运行 `node scripts/check-parity.mjs --dist`，列出待补项和原因。有待补项时，只有显式运行 `ALLOW_PENDING=1 make dist` 才放行，仍打印清单。
