# Web 界面（apps/web）

React 这一套（Web 先，桌面、Android 外壳以后用同一份）的写法。界面的规矩还是 `ui-guidelines.md`；这里只写在 `apps/web` 里怎么落实。

桌面入口用 `desktop.html`，通过桌面桥接给 `HubTransport` 注入连接。浏览器入口继续用同源 cookie。见 [桌面端设计](desktop.md)。

## 1. 技术

- Vite + React + TypeScript（strict）+ Tailwind v4 + Base UI（`@base-ui/react`）。包管理用 npm，锁文件提交。Node 24 起。
- 协议的 TS 代码：`make proto` 生成到 `src/protocol/`（protobuf-es），不手改。
- 目录：

| 目录 | 放什么 |
| --- | --- |
| `src/styles/` | `tokens.css`（颜色、圆角、动效、字重，浅深两套）；`index.css` 只引入 |
| `src/ui/` | 原语。页面只用它们拼 |
| `src/model/` | 视图类型（含按 proto 映射的项目、任务、账本、Fire Keeper 转交与环境视图）、`Transport` 接口、排序分组、格式化 |
| `src/net/` | 真的连接（第 8 节）：信封、连接和重连（`link.ts`，支持同源与跨域票据解析）、fleet、会话、账本（`ledgerData.ts`）和机器插件（`pluginData.ts`）的数据、把 proto 算成视图类型（`mapping.ts`）、`HubTransport`、配对 |
| `src/spaces/` | 多空间模型与可复用 UI（`SpaceManager`、持久化 `storage.ts`、`SpacesProvider`、`SpaceSwitcher`、`SpaceSettingsCard`，供 Web 与桌面端共用） |
| `src/screens/cards/` | 可复用的卡片（Leader 简报、要你回答的卡、Leader 状态行）：一个文件一个，props 只收数据和回调，不读 hub |
| `src/screens/` | 页面：会话页（`session/`）、项目页与账本（`project/`，按需懒加载）、插件管理页（`plugins/`，按需懒加载）、主界面（`main/`：`MainScreen` 按宽度挑布局 H 的 `layoutH/` 或布局 I 的 `layoutI/`，`layout.md` 第 12 节）；把 hub 的状态经 `src/model/` 算成页面要的数据 |
| `src/app/` | 生产的 App：配对页、连上以后的主界面 |
| `src/dev/` | fixtures、`FakeTransport`、gallery。生产构建里没有 |

## 2. 原语

| 原语 | 用在 | 规矩 |
| --- | --- | --- |
| `Button` | 写字的按钮 | variant：primary（一屏一个，1.6）、secondary（细边、`shadow-xs`）、ghost、danger（`danger-solid` 深红底白字，浅深一样）；size：sm、md（默认）、lg，高度是 `ctl-sm/md/lg`；按住 `press`；`busy` 转圈不变宽（1.8），读屏还念原来的字；`done` 对勾加字不变宽（1.12）；busy、done 时不能再点 |
| `IconButton` | 小按钮 | 必填 `label`（动词 + 对象，1.2）；悬停 400ms 后显示同一句，相邻按钮之间直接切换；size：compact（20，删附件）、sm（`ctl-sm`）、md（`ctl-md`）；手指下点按区域透明补到 44；按住 `press press-icon` |
| `Menu`、`MenuItem`、`MenuChoices` | 「⋯」、胶囊的选项 | `shadow-popover`、`motion-popup` 从触发点放大；一行 `ctl-row`；危险项最后、红色（1.5）；`detail` 放次要色的小字（「推荐」）；同一个菜单里有一项带图标，其它项也留出图标的位置，字对齐 |
| `ChoiceList` | 提问的选项 | 整行大按钮，推荐项标「推荐」，最后一行「自己写…」。有鼠标时显示 1–9、数字键选（8.11、8.12）。有预览时放在对应选项下方，保留缩进，不折行 |
| `ConfirmDialog` | 改不回来的操作 | 居中、`max-w-dialog`、`motion-dialog`；红色动词按钮；点遮罩等于取消，执行中关不掉（6.3） |
| `Sheet` | 面板 | 窄屏从下面滑出（带抓手），宽屏从右边出（8.7）；`shadow-dialog`、遮罩 `bg-scrim`；只有正文滚 |
| `Notice` | 出错、提醒、说明、完成、进行中 | 5.10 的提示行；完成 2 秒、说明 4 秒自己消失 |
| `ListRow` | 会话行、项目行、Keeper 行、「独行 ›」 | 整行可点；侧栏和没有分割线的列表里四边缩进、圆角 `rounded-md`，有分割线的卡片里铺满；行不做颜色过渡（重排时不留残影）；尾部最多一个控件（1.4）；`meta` 放只读的数目；`size="lg"` 加第三行 `detail`、右边只读的 `aside`；`qualifier` 不截（7.7）；`chevron` 去别处 |
| `SessionAvatar`、`ProjectAvatar`、`FireKeeperAvatar` | 头像 | `ProjectAvatar` 优先以白底细边（`bg-avatar-backing` + `border-border`）展示 hub 同步的仓库头像（`/v1/blobs/{id}?session=...`），缺省或加载失败退回项目色（`projectColorIndex`，同 iOS/Android）+ 白色文件夹；`SessionAvatar` 任务模式下无 emoji 时退回 `ProjectAvatar`，角标按 `modelFamily(model, agent)`（`model/personas.ts`）展示对应模型家族人设圆图与 1.5px 家族色环（`--family-*`），未配置或失败退回 `AgentMark`；`FireKeeperAvatar` 圆形展示 `fire_keeper` 人设图，缺省退回应用图标 `bonfire-mark`。三者统一经 `useMediaUrl` 鉴权取图（同源 cookie / 跨域 `Authorization` + 本地 `blob:` 缓存） |
| `StatusDot`、`StateLabel`、`StateCounts` | 状态、「● 1 ● 2」 | 点总要配字（4.3）；数目读屏念全文，0 不显示 |
| `Pill` | 模型、思考强度、权限模式、上下文 | `ctl-sm` 高、平时没有边框，悬停出底色，打开时 `bg-selected`；有 `menu` 才能点；没有就只显示值（1.11） |
| `PillSummary` | 矮屏、窄栏的输入栏里 | 几个胶囊收成一行 28px（「Opus 5.5 · high · auto · 上下文 76%」），点了打开胶囊（会话页放在 `Sheet` 里）；点按区域比这一行高（2.1）。会话页用 `SessionView` 的 `compactControls`：`true`，或 `"auto"`（页面高不到 700、或宽 400–500 时收起），默认不收 |
| `Tabs` | 分段切换 | 凹槽里一块滑块，滑块用 `ease-spring` 落位；总高 `ctl-sm`；数目用 `text-2xs` |
| `Disclosure` | 折叠 | 最多两层（7.6）；箭头转 90°，高度用 `motion-collapse`；折起的内容浏览器的「查找」也找得到 |
| `Card` | 卡片 | 圆角 12、细边加 `shadow-card`，内边距 16（`sm` 12）；`onOpen` 整张可点（只变底色，不缩放），按钮放 `trailing`、`footer`；`accent="waiting"` 是 1px 红色细边（不加厚光环），配头部红点、图标和字，不只靠颜色；卡片里不套卡片（2.5） |
| `LineInput` | 卡片上的一行输入 | `ctl-md` 高，聚焦出淡蓝光环；组字的回车不发送，发送不禁用；发送键不实心（1.6）；可以受控；`onAttach` 同输入栏 |
| `SectionHeader`、`EmptyState`、`Skeleton`、`SkeletonRow`、`Spinner`、`CountBadge`、`Tooltip` | | 分组标题 `inset` 对齐卡片；空状态是一个凹底图标、一句标题、一句说明、最多一个按钮；骨架是静的（9.1）；转圈是细线圆弧，一个会话页只转一个圈（9.7）；角标 0 不显示 |
| `Elapsed` | 在跑的时间 | 自己按秒或按分钟走，只重画它自己（7.8） |
| `LiveRegionProvider`、`useAnnounce` | 读屏要念的变化 | 整个 App 一个隐藏的读屏区；新的等你、答完的结果各念一次（10.5） |
| `Composer` | 输入栏 | 一个 20px 圆角、带 `shadow-composer` 的框：附件在最上，输入（`text-md`）在中间，下面一行是加文件、胶囊、发送或停止；聚焦时边变深，不出蓝框；长高到窗口高的四分之一（至少 200px）后在框里滚。布局 I 的 `SendBox` 用同一套样子（`ComposerAttachments.tsx` 的 `composerShell` 等）；行上的插话是小一号、没有阴影的一行。组字的回车不发送（3.6）；发送不禁用输入框（8.6）。附件：图片 56px 缩略图，文件是图标加名字和大小；删除键悬停或聚焦时出现（手指下一直在）；上传中、失败重传在文件的图标格里。拖文件进来是整块淡出的虚线框 |
| `Markdown` | agent 的回答 | 正文 `text-md`；不渲染原始 HTML，危险链接去掉，远程图片只给链接（U8）；代码块用 `CodeBlock` |
| `CodeBlock` | 代码、命令、输出、diff | 一种样子（3.8）：`surface-sunken` 底、圆角 12，顶上一行说明和复制；长的先显示一段加「显示全部」，展开最多约 30 行、在框里滚；能滚时能用键盘聚焦；复制后对勾 1.5 秒 |
| `ShellPager`、`usePaneVisible` | 布局 H 的带子：侧边栏、Fire Keeper、Agents | 跟手翻页（夹角 30°、死区 12px、甩动 300px/s 或过半宽才翻、两端阻尼，`swipe.ts`、`shellSwipe.ts`，有单测），一次最多翻一步；能横滚的内容先滚到头再交出，自己处理拖动的内容标 `data-swipe-ignore`，左边缘 20px 留给系统返回。几页一直挂着，藏起来的 `inert` + `aria-hidden`，页面经 `usePaneVisible` 知道自己看不看得见；拖动时收键盘。布局 H 顶栏（`TopBar`）用 `useShellProgress` 驱动中间胶囊（左圆 Fire Keeper 头像 + 右「Agents」及红点，已在 Fire Keeper 页时再点头像开侧边栏，旁附读屏「打开侧边栏」按钮），`ShellMorph` 负责翻页时右侧按钮渐变。`ref` 的 `go` 给按钮用 |
| `ChatTimeline`、`HandoffCard`、`ChatExtras`（`screens/session/`）、`model/chat.ts` | Fire Keeper：`SessionView` 的 `chat` 模式 | 对话画成聊天（`layout.md` 第 12.4 节）：你的话在右、Fire Keeper 的在左，气泡 `bg-bubble-out`、`bg-bubble-in`，圆角 `rounded-bubble`，一组最后一个留尾角、旁边是篝火；有代码、表格、图片的气泡撑满，里面横滚。不画轮次块、时间段、思考；工具收成气泡下面一行（「查了 3 个文件 · 记了 1 条」），点开列每一步，有出错时前面红三角。日期线、隔 15 分钟以上的时间线，气泡上不写时间。还没出字时是一个带转圈的空气泡（9.7），出字后转圈挪到下面一行。转交是单独的卡，点「发给 X Smith」才发，发完收成「已交给 … ›」。输入栏不放模型、强度胶囊，换成最多两个建议回复（点了填进框）和 `@项目`（「交给 X Smith ×」）。Smith、Leader 的会话照旧用 `Timeline` |
| `LeaderStatusLine`（`screens/cards/`）、`leaderStatus()`（`model/leaderStatus.ts`） | 布局 H、I 的 Leader 行 | 一行说清它在干嘛：「正在跑 npm test · 待办图标 3/5 · +9 −1 · 25 分钟 · 2W · 1 错」。字先截，数目和时间不截（7.8）；`parts` 挑显示哪几项，`doing="recent"` 换成最近一步；只有出错的 Worker 上色：`danger` 三角加数目（5.10）；读屏念成一句话 |
| `Field` | 表单项的标签、说明、出错 | 基于 Base UI `Field`，把 `htmlFor`、`id`、`aria-describedby`、`aria-invalid`、`disabled`、`required` 接到里面的控件；出错行带图标和 `role="alert"` |
| `Input`、`Textarea` | 单行、多行输入 | 页面不再自己画输入框。`h-ctl-md`（`size="sm"` 是 `h-ctl-sm`）、细边、聚焦时淡蓝光环、出错红边；`mono` 给路径和地址；`Input` 有前后槽；`Textarea` 不能手拖，`autoGrow` + `maxRows` 自己长高 |
| `Checkbox`、`Switch`、`RadioGroup` | 勾选、开关、单选 | 点标签就切换；手指下点按区域补到 44（2.2）；开关的滑块用 `ease-spring`，按住变宽 2px |
| `Select` | 下拉选择 | 触发器同 `Input`，弹出同 `Menu`；选中的右边打勾，键盘可选 |
| `Popover` | 挂在按钮上的小浮层 | 无箭头，最宽 `max-w-popover`，可带标题和说明 |
| `Badge` | 行内的小标签 | 默认中性（`bg-surface-sunken`）；`info`、`warning`、`danger` 是白底描边加有色字（对比度够 4.5:1），`success` 用新进展的浅绿；只表示真的状态（4.3），不当装饰 |
| `Kbd` | 快捷键 | 等宽 `text-2xs`、`rounded-xs` |
| `ToastProvider`、`useToast` | 不挡操作的短提示 | 窄屏底部居中、宽屏右下，最多叠 3 条，手指可以滑走；时长同 `Notice`（5.10：完成 2 秒、说明 4 秒，提醒、出错、进行中不自己消失） |
| `ScrollArea` | 面板里能滚的区域 | 6px 的浮层滚动条，滚动或悬停时出现；`edgeFade` 在能滚的那头淡出，代替硬分割线 |
| `Separator` | 分割线 | 1px `bg-border` |
| `icons.tsx` | 图标 | 一个意思一个图标，照 1.9；页面不直接引 `lucide-react` |

缺参数时不在页面里改样子，在原语上加 variant；原语和 token 由维护者统一改，别的分支提出来再加。

## 3. 样式放哪

- 颜色、圆角、阴影、字号、控件高、时长都从 token 来（`src/styles/tokens.css`），动效从 `src/styles/motion.css` 的工具类来：`bg-surface`、`text-secondary`、`rounded-lg`、`h-ctl-md`、`shadow-popover`、`motion-popup`。Tailwind 自带的调色板、字号、600 以上的字重、`animate-*` 循环都删了，写了 lint 会报。
- 间距只用 2.4 那一组：`0.5`、`1`、`1.5`、`2`、`3`、`4`、`6`、`8`（`p-1` = 4px，`p-0.5`、`p-1.5` 是 2、6）。内边距、外边距、`gap`、`space-*` 都算，带不带 `sm:` 这类前缀都算；方括号、`px` 不行。
  - 还没改的老地方带着 `oxlint-disable-next-line bonfire/spacing-scale` 和原因，改了会挪位置，等定了再改；`grep -rn spacing-scale src` 能列出来。
- 页面给原语只传 variant、size；放在哪、多宽这类布局类写在父元素上。图标可以带颜色和大小。
- 不写静态 `style={{}}`；只给运行时算出来的值（宽度、缩放）。
- 全局 CSS 只在 `tokens.css` 的 `@layer base`（字体、焦点框、滚动条、减弱动效）；动效工具类只在 `motion.css`。

### 3.1 密度、字号、控件高

密度跟指针走，不跟宽度走：有鼠标（`pointer: fine`）是桌面的紧凑一档，手指（`pointer: coarse`）是 44px 的点按区域、字大一档（2.1）。`sm`、`base`、`md` 三档字号和控件高自己跟着变，页面不写 `pointer-coarse:`。

| 字号 | 鼠标 | 手指 | 用在 |
| --- | --- | --- | --- |
| `text-2xs` | 11/16 | 11/16 | 角标数字、键帽 |
| `text-xs` | 12/16 | 12/16 | 时间、分组标题、次要的一行字 |
| `text-sm` | 13/18 | 14/20 | 按钮、胶囊、菜单项、行的第二行 |
| `text-base` | 14/22 | 15/24 | 正文、行的标题、卡片正文 |
| `text-md` | 15/26 | 16/26 | agent 的回答、输入栏 |
| `text-lg` | 17/24 | 17/24 | 页面、面板的标题 |
| `text-xl` | 20/28 | 20/28 | 对话框标题 |
| `text-2xl`、`text-3xl` | 24、30 | 同 | 只给登录页 |

- 字重只有 400、500（3.2）。数字、时间、计数一律 `tabular-nums`。
- 字体先排中文字体再排 Segoe UI：Windows 上中文标点宽度才一致。

| 控件高 | 鼠标 | 手指 | 用在 |
| --- | --- | --- | --- |
| `ctl-xs` | 24 | 32 | 行内的小按钮（复制、消息上的操作） |
| `ctl-sm` | 28 | 36 | 小按钮、胶囊、标签页 |
| `ctl-md` | 32 | 44 | 默认按钮、输入框、图标按钮 |
| `ctl-lg` | 36 | 44 | 对话框、登录页的主按钮 |
| `ctl-row` | 32 | 44 | 侧栏、菜单的一行 |

写法：`h-ctl-md`、`size-ctl-sm`、`min-h-ctl-row`。手指下看起来小的按钮，用原语自带的透明外扩把点按区域补到 44（2.2）。

宽度：对话的阅读栏最宽 `max-w-chat`（768），对话框 `max-w-dialog`（416），浮层 `max-w-popover`（320）。

### 3.2 颜色、层级、圆角

- 页面是白底（深色 `#18181B`），和 iOS 一样；侧栏、代码、凹进去的区域低一档 `surface-sunken`。卡片靠一条细边和很淡的阴影和页面分开，不靠灰底。
- `hover`、`selected`、`border`、`border-strong` 是半透明的墨色（深色是半透明白），在页面、侧栏、卡片上看起来一样深。对比度测试把它们叠在 `bg`、`surface-sunken`、`surface-raised` 上算。
- 实心按钮 `bg-ink`，悬停 `bg-ink-hover`，按下 `bg-ink-pressed`。红色实心按钮（结束、停止）用 `bg-danger-solid`（浅深都是深红底白字；`danger` 本身是给字用的，深色下太浅不能当底）。遮罩 `bg-scrim`。
- 层级四档，每档一个阴影，深色多一圈很淡的内描边：

| 阴影 | 用在 |
| --- | --- |
| `shadow-card` | 页面上的卡片 |
| `shadow-composer` | 输入栏 |
| `shadow-popover` | 菜单、浮层、选择框、提示 |
| `shadow-dialog` | 对话框、面板 |

- 圆角：里面的圆角 = 外面的圆角 − 两者之间的空隙（菜单 12、内边距 4，菜单项就是 8）。

| 圆角 | 值 | 用在 |
| --- | --- | --- |
| `rounded-xs` | 4 | 键帽、行内代码 |
| `rounded-sm` | 6 | 勾选框、小标签 |
| `rounded-md` | 8 | 按钮、输入框、行、菜单项、工具调用行 |
| `rounded-lg` | 12 | 卡片、菜单、浮层、代码块、提示行 |
| `rounded-xl` | 16 | 对话框、面板 |
| `rounded-2xl` | 20 | 输入栏 |
| `rounded-bubble` | 18 | 聊天气泡 |
| `rounded-full` | | 胶囊、头像、圆形图标按钮 |

- 焦点框：只在键盘聚焦时出（`:focus-visible`），2px `focus` 色。

### 3.3 动效

动效只做反馈（9.1）。进来慢一点、用 ease-out；出去快、用 ease-in、以淡出为主，关东西永远不比开东西重。

| 时长 | 值 | 用在 |
| --- | --- | --- |
| `instant` | 80 | 按下、离开的浮层 |
| `fast` | 140 | 悬停变色、浮层出现、换内容淡入 |
| `base` | 200 | 对话框、折叠展开、新出现的东西 |
| `slow` | 280 | 面板滑入、胶囊滑块 |
| `slower` | 400 | 留给大的换位，目前不用 |

| 曲线 | 值 | 用在 |
| --- | --- | --- |
| `ease-out` | `cubic-bezier(0.16, 1, 0.3, 1)` | 进来 |
| `ease-in` | `cubic-bezier(0.4, 0, 1, 1)` | 出去 |
| `ease-standard` | `cubic-bezier(0.2, 0, 0, 1)` | 移动、改大小 |
| `ease-spring` | `linear(...)`，过冲约 3% | 滑块落位、红点出现 |

`motion.css` 的工具类（原语用，页面不自己写 transition）：

| 工具类 | 做什么 |
| --- | --- |
| `press`、`press-icon` | 按住时缩一点（按钮 0.97；图标按钮再加 `press-icon`，0.92），只动画面，不动布局和点按区域 |
| `motion-popup` | 菜单、浮层、提示：从触发点（Base UI 的 `--transform-origin`）由 96% 放大淡入 140ms；离开只淡出 80ms |
| `motion-dialog` | 对话框：上移 8px、由 98% 放大、淡入 200ms；离开 140ms |
| `motion-scrim` | 遮罩淡入淡出 |
| `motion-sheet-bottom`、`-end`、`-start` | 面板从边上滑进来 280ms，出去 200ms |
| `motion-appear` | 新出现的一条（新消息、新卡片）上浮 4px 淡入；只给新来的，不给重画的行（7.10） |
| `motion-fade` | 换了内容的区域（换会话、换标签页）淡入 140ms |
| `motion-collapse` | Base UI 折叠面板的高度 |

- 不引动画库：Base UI 的 `data-starting-style`、`data-ending-style` 和 CSS 的 `@starting-style` 够用，包也小。
- 减弱动态效果（9.2）：所有过渡缩到 1ms，`press` 不再缩放；转圈照转（它是唯一说明还在干活的东西）。
- 流式输出照来的速度显示，不做打字机、不做逐字淡入（9.4）。

## 4. `render` 的写法（Base UI）

要把原语的行为套到别的元素上，用 `render`，不用 Radix 的 `asChild`：

```tsx
<Menu trigger={<IconButton icon={MoreIcon} label="修登录超时的更多操作" noTooltip />}>
  <MenuItem icon={RenameIcon}>改名字</MenuItem>
</Menu>
// 原语内部：<Base.Trigger render={trigger} />；自己写原语时用 useRender + mergeProps（见 Button.tsx）。
```

## 5. 数据、fixtures、gallery

- 页面只认 `Transport`（`src/model/transport.ts`），经 `useHub()`、`useTransport()` 拿。真的连接是 `src/net/HubTransport.ts`（第 8 节），gallery 和演示用 `FakeTransport`。
- 显示一个会话的轮次的页面调 `useWatch(id)`（会话页、布局 I 的会话格和 Worker 格）：真的连接这时才订阅它（`protocol.md` 第 6.2 节）；没人看的会话只有摘要和卡片。
- `FakeTransport` 按场景演：发消息会流式回答；忙时按投递方式排队、中途补充或等这一轮结束；回答卡片会改状态；`failActions` 让一次性操作失败（5.7）。
- 场景在 `src/dev/fixtures/scenarios.ts`，数据只用占位值（`my-mac`、`dev-box`、`acme-api`、`/home/me/…`）。
- gallery：`/dev/gallery/<屏幕>/<状态>`，顶上切浅深、宽度（360 / 768 / 1280 / 铺满）、字号，并可点「审阅总览」进并排审阅页。`/dev/frame/<屏幕>/<状态>` 是同一个状态铺满窗口，能直接在手机上点。主界面只有一套，按 frame 的宽度自己挑形态：窄于 1100 是布局 H，1100 起是布局 I；要看哪一种就把 frame 开成那么宽（`?open=<会话>` 先开一个会话）。会话页的状态也是在主界面里开着那个会话。
- 加一个状态：在 `scenarios.ts` 加场景（或在 `dev/gallery/primitives.tsx`、`cards.tsx`、`motion.tsx` 加一个展示），再在 `dev/gallery/registry.tsx` 列出来。卡片只收数据，展示里直接写数据，不用假 hub。
- gallery 里不再放布局候选（2026-11-27 定成布局 H、I，`layout.md` 第 12 节）。要试新的排法，在分支上改，不在 gallery 里并排放几套。

### 5.1 审阅总览与动效页

- **审阅总览**（`src/dev/gallery/ReviewIndex.tsx`，路径 `/dev/review` 或静态包的 `#/review`）：分为「控件」「卡片」「页面（按布局）」「桌面端」「动效」。顶部可切换浅色、深色与宽度预设。默认并排展示 402、816、1440 三种宽度，可直接跳进完整 gallery。
- **桌面端**（`desktop/*`）：登录各状态、「添加 Firelink」和已配对、未配对的「本机」面板。macOS 和 Windows 标题栏的系统按钮由审阅页模拟，其余复用桌面组件。登录与本机操作走审阅专用假 bridge。动效页另有登录状态切换、批准后打开空间和桌面面板开合。
- **动效**（`src/dev/gallery/motion.tsx`，`motion/all`、`motion/reduced`）：顶部为「动效令牌」区，集中演示 `motion.css` 与 3.3 的整套令牌（`Button` / `IconButton` 的 `press` 与 `press-icon`、真实 `Menu` / `Tooltip` / `Popover` 的 `motion-popup`、`ConfirmDialog` 的 `motion-dialog`、`Sheet` 的 `motion-sheet-bottom/end`、增行列表的 `motion-appear`、视图切换的 `motion-fade`、`Disclosure` 的 `motion-collapse`，以及 5 档时长与 4 条缓动曲线各自的移动圆点对照表）；其下收录 Web 端全部 14 项真实界面动效——面板开合（`Sheet`）、布局 H 翻页与胶囊滑块（`ShellPager` + `TopBarCapsule` + `ShellMorph` + `Rise`）、侧边栏展开（`ShellPager` drawer + `NavSidebar`）、发送消息（`ChatTimeline` + `Composer`）、流式文本（`ChatTimeline` + `LazyMarkdown`）、转圈规则（`ui-guidelines 9.7`）、红点出现（`AskDot` + `TopBar` `@starting-style` 弹簧弹出）、卡片进出与行位稳定（`ui-guidelines 7.10` `SoloGroup` + `useInside` + `Reveal`）、提示行（`Notice` 2s/4s 自动消失与错误常驻）、空间切换（`SpaceSwitcher`）、中转标记（`SpaceSwitcher relayedBy` + `SpaceRelayIcon`）以及桌面端登录流与「本机」面板开合（2 项登录演示 + 1 项面板）。全部直接复用真实组件与原版 CSS 过渡，提供逐项「重播」、**慢放 0.25×**（实时放大 `--duration-instant`、`--duration-fast`、`--duration-base`、`--duration-slow`、`--duration-slower` 与 `--animate-spin` 令牌为 4 倍）及 **减弱动态效果** 切换（自动跟随系统 `prefers-reduced-motion: reduce`，同时支持手动模拟 1ms 瞬时过渡且仅 `Spinner [data-essential-motion]` 保持旋转）。
- **静态子路径托管**：`npm run build:review` 输出完全自包含的 `apps/web/dist-review/`（`base: "./"` 相对资源路径、仅运行 `FakeTransport` 演示数据、hash 路由 `#/review` / `#/gallery/...` / `#/frame/...`），无需 hub 或服务端 SPA 重写，直接丢进任意静态文件服务器的任意子路径即可打开。

## 6. 四种构建

| 命令 | 结果 |
| --- | --- |
| `npm run dev` | 开发：gallery、审阅页、fixtures；`/app` 是真的 App，连 `BONFIRE_DEV_HUB`（第 8.4 节） |
| `npm run build` | 生产（`dist/`）：没有 gallery 和 fixtures，带 CSP；按路由和重模块拆包（配对入口与已配对主程序 `ConnectedApp`、布局 H 与布局 I、项目页 `LazyProjectPage`、插件页 `LazyPluginsPage`、`LazyMarkdown`、终端 `TerminalPage` 按需加载），加载态留出高度不跳动（5.3、9.1、9.7）；所有懒加载块都包了错误边界且不缓存失败 promise，主程序/布局失败提示刷新页面，Markdown 保持纯文本可读，项目页、插件页与终端在原区域提供重试和返回（5.10） |
| `npm run build:preview` | 给 `vite preview` 与 Playwright 扫描用的预览（`dist-preview/`）：包含 gallery、审阅页与演示，采用绝对路径 `/dev/*`；CSP 允许嵌同源演示页；`npm run preview` 起服务 |
| `npm run build:review` | 给静态托管用的独立审阅包（`dist-review/`）：默认打开三屏并排的审阅总览页，采用相对资源路径 `./assets/*` 与 hash 路由，仅以 `FakeTransport` 运行（不连 hub），可部署到任意静态主机与任意子路径 |

`scripts/check-bundle.ts` 查生产包里没有 fixtures 的字样、有 CSP、没有内联 `<script>`（满足 `script-src 'self'`）、所有 JS 块都不超过 500 kB、首屏入口不打入 hub 连接/项目页/插件页/Markdown/终端重模块、有真的连接（`/v1/client`）；查 `dist-review/` 仅含相对资源路径、`frame-src 'self' blob:` CSP 且无内联脚本；三种构建里都没有开发服务器连 hub 的代码与硬编码 token（`BONFIRE_DEV_`、`devProxyAllows`）。

## 7. 检查

- `npm run lint`（也在 `make lint` 里）：oxlint + jsx-a11y + `@shadcn/lint`（`no-raw-colors`、`no-unknown-classes`、`no-arbitrary-values`、`no-restyle`、`require-static-classes`）+ 自写规则（`lint/rules/`）：
  - `no-native-title`：不用 `title=` 当提示，用 `Tooltip`；
  - `no-static-style`：不写静态 `style={{}}`；
  - `no-emoji-icon`：不用 emoji、✳ ✔ ⚠ 这类字当图标（1.10）；
  - `no-decorative-animation`：除了 `Spinner` 不循环动（9.1）；
  - `require-suppression-reason`：豁免要写理由（`-- 理由` 或上一行注释）；
  - `spacing-scale`：间距只用 2.4 那一组（第 3 节），`src/dev/` 和测试除外；
  - `no-legacy-shadow`：不用 `shadow-sm` / `shadow-md` / `shadow-lg`，改用 `shadow-xs`、`shadow-card`、`shadow-popover`、`shadow-dialog`（第 3.2 节）；
  - `no-coarse-size`：页面不写 `pointer-coarse:` 的 `h-` / `min-h-` / `size-` / `w-` / `text-`（第 3.1 节，尺寸跟指针走 token）；`src/ui/` 除外。
  - 另外：页面不直接引 Base UI、lucide；App 不引 `src/dev/`。
- 每条规则在 `lint/rules.test.ts` 里有一个故意违规的例子，确认会报红；加规则时一起加。
- `npm run test`：Vitest。token 浅深两套的文字对比度 ≥ 4.5:1，Markdown 喂 `<script>`、`<img onerror>`、`javascript:`、`<svg onload>` 不出脚本，输入法回车、按事分组、项目色。
- `make web-check`：类型检查、lint、单测、两种构建、生产包检查。改了 `apps/web` 合并前要过。
- `npm run scan`（`make web-scan`，`e2e/`）：无头 Chromium 走一遍 gallery。改了界面合并前要过。
  - 范围：gallery 列出的每个状态 × 设备预览的五种尺寸（402×874 手机、416×657 折叠屏外屏、816×616 折叠屏展开，这三种是布局 H；1440×900、1920×1080 电脑，是布局 I）× 浅色、深色。
  - 先构建预览包，在 4319 端口起服务，跑完自己停；不碰开发用的端口。时间定在 fixtures 的「现在」，时钟不走。
  - 报错的情况：控制台报错；页面比窗口宽；同级元素互相压住（图标里的形状、文字里的行内元素不算）；字被裁掉又没有省略号；能聚焦的元素没有读屏名字；用户看得到的英文不在 `e2e/english.ts` 的名单里（agent、模型名这类，加上 fixtures 里 agent 和用户写的字）。
  - gallery 自己的说明文字带 `data-dev-note`，不算用户看得到的字。
  - `e2e/checks.spec.ts` 用故意出错的页面确认每种检查会报。
  - `e2e/caps.spec.ts` 在 390 宽的手机上（会话页盖在带子上，胶囊都在一排）按能力点一遍输入栏和排队（8.13）：不能中途插话的 agent 没有「忙时」胶囊，排队的消息只能撤回；能插话的有胶囊，排队的消息能立即发送、撤回；权限模式按适配器的 id 传（`acceptEdits`），屏上显示 agent 自己的叫法（「accept edits」），对照表只在 `model/words.ts` 一处。

### 截图基线

- 每个状态、五种尺寸、浅深两套各一张截图。和基线差超过 20 个像素就失败（同一台机器上两次截图逐字节一样；按比例算的话，1280 宽的图上多一个胶囊都不报）。
- 基线不进 git，只放在协调的人的 Mac 上：默认 `apps/web/e2e/baselines/<系统>/`（已 gitignore），`SCAN_BASELINES=<目录>` 可以换地方（几个 worktree 共用一份时用）。
- 有基线的机器才比截图；没有的（CI 的 Linux、别人的电脑）只跑上面的检查，日志里写「checks only」。字体渲染跟系统走，基线只和做它的系统比。
- 界面有意改了样子时，`UPDATE_BASELINES=1 npm run scan` 重写基线。要先经协调的人同意；改样子的那个提交里写清哪些状态变了、为什么。

## 8. 真的连接（`src/net/`）

生产的 App（`src/app/App.tsx`）：没配对时是配对页，配对以后在主界面上用 `HubTransport`。逻辑照 iOS 的 `HubLink.swift`、`Fleet.swift`、`SessionModel.swift`。

### 8.1 配对和登录

- 网页由 Firelink 自己发，和 `/v1` 同源。token 在 hub 设的 HttpOnly cookie 里，JS 拿不到（hub 那边的做法见 `protocol.md`）。
- 配对页：贴 `firelink kindle device <名字>` 打出来的码或链接，`POST /v1/pair`（`platform` 是 `web`）。localStorage 只存 `{hub_id, hub_name, device_id, role}`，老 hub 回了 token 也不存。
- 401、429、连不上各一句话（ui-guidelines 5.4）；403 分两种：电脑的码（要 `firelink kindle device` 的码），或者页面不是 Firelink 自己发的。被 hub 拒绝（4401、4410）回配对页，说为什么；4400、4409 停在一页说明上，不再连。被拒绝、移除时只删掉存着的配对里属于这个标签页的那一份：别的标签页重新配对存下的不动。
- 「管理」页最后一行「移除这个 Firelink」：确认后 `POST /v1/web/logout`，成了回配对页；没成在下面一行说（ui-guidelines 1.5、6.1、5.10）。hub 撤销时用 4410 关掉这个浏览器的所有连接：发起移除的标签页不提示，别的标签页回配对页、说「被移除了」。只有真的 App 有（`AccountContext`），gallery 里没有。
- `platform` 是 `web` 时，同一台设备可以开几个标签页，hub 不挤掉旧的。
- 页面的 CSP：构建时写进 `<meta>`（`vite.config.ts`），和 hub 发页面时的响应头一样（少 `frame-ancestors`，`<meta>` 设不了）；两份都生效，取交集。`connect-src 'self' https: wss:` 允许同源连接及直连用户在多空间里配对的其它 HTTPS hub；`img-src` / `media-src` 放行 `blob:` 以展示跨域空间拉回的图片与附件。
- **多空间（`src/spaces/`、`spaces.md` 第 2.3 节）**：
  - 发网页的主空间始终排第一位，沿用同源 cookie；额外空间在「管理 / 设置 → 空间 → 添加空间」输入目标地址与一次性设备码（或贴 `bonfire://kindle?...` 链接），跨域 `POST <目标>/v1/pair`（`credentials: "omit"`）拿回 web 设备 token 存 `localStorage`（`bonfire.spaces.v1`），另存当前空间（`bonfire.activeSpace.v1`）与主空间外观（`bonfire.space.serving.v1`）。
  - `SpaceManager` 为每个空间各自运行一条独立的 `HubTransport`：额外空间拨号前先以 `Authorization: Bonfire <token>` 调 `POST /v1/ws-ticket` 换 30 秒单次票据，再连 `wss://<目标>/v1/client?ticket=<票据>`（token 永不进 URL）；文件和头像经 `resolveMediaUrl` 带 `Authorization` 拉取并转成本地 `blob:` URL 缓存（上限 128 项 LRU 淘汰、人设更新/删除或会话移除时立即 `revokeObjectURL`，单组件卸载不中断共享在途拉取，`stop()` 时统一取消并回收）；跨域空间隐藏 Fire Keeper 头像写操作和主空间「移除这个 Firelink」（1.11）。
  - 启动、每 2 分钟及 `online` 事件时探测额外空间可达性：可达才出现在侧栏顶部 `SpaceSwitcher`（仅 1 个空间可见时隐藏），不可达仅在设置中标「现在连不上」。当前额外空间断线先保留缓存显示「连不上 <空间>，显示的是 HH:mm 的缓存」与「重连」，若下一次探测仍断则切回主空间。各空间的草稿、滚动位置、上次停留页和置顶项目完全按空间隔离，移除额外空间只清本机数据。
- 端到端（cookie、配对、两个标签页、移除）要 HTTPS：`__Host-` cookie 在 http 上存不下。用 hub 的 `[web] dir` 指向 `dist/`，`tls.mode = "self"`，浏览器忽略证书错误；开发服务器的 token 方式（8.4）不受影响。
- WebKit 端到端检查在 `apps/web` 运行 `npx playwright install webkit`（首次）和 `npm run test:webkit`。它构建生产网页和 Firelink，在回环地址的随机端口启动临时 HTTPS hub，退出时关闭进程并清理数据。不进默认的 `npm run scan`。
- 这个检查验证响应头和页面内两份 CSP 同时生效时，WebKit 能保存 `__Host-bonfire` cookie、通过同源 WSS 连接、让两个标签页同时在线，并在移除配对后返回配对页。

**扫码登录（2026-11-29 用户提，没做，等开工）**：网页现在要手输 `firelink kindle device` 或 App「添加设备」的码。用户想要网页上出一个二维码，手机扫一下就进去，像别的应用的网页版。想法：
- 网页向 hub 要一个登录请求（几分钟内有效、只能用一次），画成二维码，自己等着结果；
- 已配对的 App（owner）扫码，弹「让这个浏览器登录吗」，写清楚浏览器、系统、大致在哪（hub 看到的 IP），选角色，确认；
- hub 收到 App 的确认，给等着的网页发 cookie（同现在的配对），网页直接进主界面；
- 要防的：别人拿自己网页上的码骗你扫（确认页写清楚是谁、在哪，默认 limited，过期快）；码要和发起请求的浏览器绑在一起（只有那个浏览器能拿到 cookie）；
- 协议、hub、两个 App 的扫码入口都要加，属于新的登录方式，开工前先给用户看方案。

### 8.2 连接

- `wss://<本页的 host>/v1/client`（http 页面是 `ws://`）。`ClientHello`：`platform` `web`，能力 `runtime`（结构化的 `AgentCaps` 和完整队列）、`terminal`（herdr 终端流）、`ledger`（规范项目、任务、账本与 Fire Keeper）、`plugins`（机器插件管理，仅 owner 生效）和 `hub_plugins`（Firelink 自己的插件与写工具审批，仅 owner 生效），见 `protocol.md` 第 2.4、5.9、11.13、11.14 节。
- 重连、关闭码、请求等连接、不重发写出去的请求：照 `protocol.md` 第 3.2、3.3 节，`link.ts` 有单测。退避在握手成功 10 秒后才重置（从拨号算的话，握手卡住的连接也会重置）。断线不到 5 秒 `hub.connected` 不变，界面不提示。
- 写出去了、没等到回复的请求可能已经生效：错误是 `MaybeDoneError`，界面照它的原话说（「可能已经发出去了，先看看对话里有没有」），前面不加「没…成」，后面不加「再点一次」（`failureText`，ui-guidelines 5.4、5.7）。发消息打到一半出错（`delivery` 是 `unknown`，拒绝里的、应答里的都算）也是它；这时字不放回输入框（`putBack`），免得像没发出去一样再发一遍。
- 发消息带 `client_msg_id`：输入框、派活框各自一个 `DraftId`（`model/messageId.ts`）。正文和附件的 blob id 都相同时，重试沿用原 id，hub 和 daemon 只打一次。正文或附件改了、发成了，就换新的 id。转交卡用自己的 id。跟 Keeper 说（`AskKeeper`）没有这个字段，等 60 秒（同 iOS）。
- 浏览器发不了 WebSocket ping，也看不到 hub 的 ping（浏览器自己回 pong）。所以：
  - 收到任何帧都算活着；安静 20 秒发一个 `GetAttentionRules`（hub 从内存回，任何角色都能发），60 秒什么都没收到就当断了，马上重拨；
  - 页面回到前台（`visibilitychange`）、点断线行的「重连」（读屏「重连 <空间>」）：先发一个，3 秒没有任何帧就重拨，不等退避。
- 页面前后台随 `ClientState{foreground}` 告诉 hub（握手后一次，之后每次变）。不报的话，藏在后台的标签页也算「有人开着会话页」，hub 就扣着手机的推送（`protocol.md` 第 13 节）。
- 桌面入口在网页那一组之外另报 `spaces` 和 `desktop_notify`。桌面主进程通过已验证的空间连接上报系统通知状态、接收通知事件。网页连接只报原有的前后台状态。见 `protocol.md` 第 13.6 节。

### 8.3 数据怎么来

| 视图 | 从哪来 |
| --- | --- |
| 会话（`SessionView`） | `fleet` 的会话摘要。id 是 `<机器>/<环境>/<会话>`。能力从这个环境的 `AgentInfo.caps`，老 daemon 没有时按 `actions` 推 |
| 轮次（`TurnView`） | 订阅了的会话：`SessionSnapshot`、`TurnUpdate`、`SessionItems`、`LiveTail`。有条目时按条目画（同一轮的工具调用按 id 合并，再配结果；插话放在它进来的位置），没有时按 `Turn.steps` 画。快照里缺条目的轮次先按新到旧取最多 6 页；更早的轮次（`TurnsPageRequest`）或超出 6 页的条目在顶部点「加载更早的对话」按需翻页（`loadEarlier`），插入时保持当前滚动位置。不再有人看的会话不画轮次（留着只为续传），免得停在「在跑」 |
| 卡片 | `fleet` 的交互。协议里卡片不带轮次，按它的时间放进它出现时的那一轮（那一轮开始以后、结束 2 秒以内），之后不挪；还在等的找不到那一轮就放最后一轮；答过的放进它之前最近的一轮（一轮的结束是它最后一条条目的时间，对话框可能在那之后、两轮之间才出来），比这里所有轮次都早的不显示，不堆到最后一轮。没订阅的会话没有轮次时，只把还在等的放进一个只装卡片的轮次，首页的卡才找得到。会话自己的卡在等你、又没有求助（求助是队伍的）时，用这张卡当它的求助（同 iOS `Home.userCard`），行上点开就是这张卡。Leader 管着的 Worker 卡片（`handled_by`）只在打开那个 Worker 时出现 |
| 权限卡的文案和范围 | 按工具种类写标题和代码块标签。改文件写「要改文件」，命令写「要运行命令」，其它写「要用 <工具>」和「内容」。运行时卡只给 `allow_*` 对应的范围，空选项只保留拒绝入口。有选项时回答带选项 id，拒绝依次选 `deny_once`、`cancel`、`deny_always`。旧 herdr 卡没有选项时保留「只这一次」和原有的 `grants`、`scopes` 规则。行上只有操作内容可见、支持「只这一次」且可撤回时才可一键允许。完整卡要先选较宽的范围，改不回来的操作先确认（ui-guidelines 6.1、6.4） |
| 模型名与列表 | 只在显示时换：去掉 `/` 前面的服务商（网关、Pi 的），Claude 的 id 照 iOS 写成「Opus 5.5 · 1M」（`modelName`）；请求里照旧用 agent 的 id。完整列表只在用户点开模型胶囊时发 `ListModels`（它会打开电脑上 agent 的选择器，不在打开会话时问）；读取中转圈、出错在菜单里提示并可重试；带 `relaunch` 的模型确认后先结束再带新模型恢复 |
| 改动的行数 | 改文件的工具调用要有结果、没出错才算（等着权限的 Write 还没改） |
| 计划 | 「批准，逐个确认」发送 `default`。会话提供 accept edits（如 `acceptEdits`、`accept-edits`）且计划允许切换时，才提供相应的批准入口。所有批准带具体模式，因为 herdr 上的 Claude 把空模式当成 auto |
| 提问 | 选项的 `preview` 以预格式化文字放在该选项下方。读预览或展开长预览时不会选择答案 |
| 轮次提示 | `compacted` 开轮时也显示「上下文压缩过了」。`raw:*` 显示为次要色的一行「未识别的事件：<类型>」，有内容时折叠显示原文 |
| 表单卡片 | `FormRequest` 按 `schema_json` 渲染平铺表单字段（字符串含邮箱/网址/日期/密码、数字/整数、布尔、单选 `enum`/`oneOf`、多选数组），本地校验后发 `FormDecision`（`accept` 带 `content_json`，或 `decline`/`cancel`）；不支持的嵌套或超限 schema 失败关闭，只保留拒绝与取消，首页行只打开会话不一键提交 |
| 轮次里的图片和文件 | `Turn.prompt_attachments`、`Turn.interjection_attachments`、`Turn.images`、`Item.image`、`Turn.shared` 映成轮次附件与 `files` 块。字节经同源 `GET /v1/blobs/{id}?session=...` 带 cookie 取（CSP 放行 `img-src 'self' blob:`、`media-src 'self' blob:`）。光栅图缩略图点开进 `Lightbox` 预览；常见视频直接内联播放并附下载；其它文件（含 HTML、SVG）只做下载卡片，绝不按 HTML 渲染 |
| 排队、后台任务 | 会话摘要的 `queued`、`background`。排队消息的 id 是「位置:原文」，撤回、立即发送时带上。撤回把 `QueueActionResult.text` 放回输入框，有草稿时换行追加。后台的 `workflow` 和 `schedule` 分别显示「工作流」和「定时任务」，各用对应的图标 |
| 项目 | hub 报了 `ledger` 时直接取 `fleet.projects`（`ProjectView`，按 `SessionSummary.project_id` 归组，`project_id` 为空留在「独行」）；旧 hub 按工作区名或目录名兜底分组。L1 协议暂无服务端置顶写接口，前端用 `localStorage`（`bonfire.pinnedProjects.v1`）叠加在 `Project.pinned` 上 |
| 任务、账本 | 任务直接读 `fleet.tasks`，随 `FleetUpdate` 和 `Deleted{kind:"task"}` 实时更新，证据经 `GET /v1/blobs/{id}?session=<leader_session_id>` 复用 `MediaBlock`/`Lightbox`。Git 流水由 daemon 上报，项目页打开时经 `useWatchLedger` 订阅 `ledger/<project_id>` 并拉取 `LedgerPage(20)` 与 `LedgerNotes`（`protocol.md` 第 5.9 节），重连时自动重订并重取；收到 `merged_into` 自动切往目标项目，收到 `refetch` 静默重取不覆盖正在编辑的沉淀草稿 |
| Fire Keeper 与转交 | `SessionRole.FIRE_KEEPER` 映为 `role: "super"`；空态按 `hub.role` 与本机在线 `runtime` 环境（`env.host_kind == "runtime"`，检查 `env.caps` 是否报 `ledger` 决定是否显示必填工作目录）提供「开一个 Fire Keeper」面板，默认选中首个 `claude` 启动配置。`SessionSummary.handoffs` 按 `created_at_ms` 混排进聊天时间线，4 种状态（`draft`/`sending`/`sent`/`failed`）经 `ConfirmHandoff` 确认并按 5.4、5.7 处理 `MaybeDoneError` |
| Fire Keeper 头像 | 读 `fleet.personas["fire_keeper"]` 映成 `HubSnapshot.fireKeeperAvatar`（同源 `/v1/personas/fire_keeper?v=<image_id>`，带 `__Host-bonfire` cookie 取图）。owner 在「管理」页（布局 I「设置」）选图后前端居中裁成正方形并缩放到 512×512、编码至 512 KB 以内（`avatarImage.ts`），经同源 `PUT /v1/personas/fire_keeper` 上传、「恢复默认」发 `DELETE /v1/personas/fire_keeper`（404 视为幂等成功），出错用提示行（5.4、5.10）；非 owner 只看不改（1.11） |
| 模型人设与仓库头像 | `fleet.personas` 的全部模型家族（`claude`、`gpt`、`deepseek`、`gemini`、`kimi`、`qwen`、`glm`、`grok`、`mistral`、`llama`、`minimax`、`doubao`、`other`）映成 `HubSnapshot.personas`（`/v1/personas/{family}?v=<image_id>`），随 `FleetUpdate` 更新和墓碑删除实时刷新；`SessionSummary.repo_avatar` 映成 `SessionView.repoAvatar`（`/v1/blobs/{id}?session=<key>`），项目头像按同项目最新 `updatedAt` 会话选取（同 iOS `Project.face`），在布局 H（侧栏、主页分组头、Smith 行、折叠树、项目页、会话页）与布局 I（侧栏项目行、工作区顶栏、LeaderBoard、会话/Worker 格顶栏、检视面板、项目页）统一展示 |
| 机器插件（P1b） | 仅 owner 且 hub 确认 `plugins` 能力时在「管理」页显示「插件」入口（布局 H 管理页、布局 I 设置，1.11）。打开后经 `useWatchPlugins` 订阅 `plugins` 主题接收各机 `PluginState`（按 `revision` 丢弃旧快照），支持按机刷新、来源增删与浏览可用插件、两步预览确认安装与权限扩大升级（令牌过期/内容变更触发 `PluginApprovalExpiredError` 并给出「重新预览」，6.6）、类型化配置表单、只写密钥安全输入（`type="password"` + `autocomplete="off"`，发送前后清空内存字节且不记日志，原样展示缺少 TLS 错误，6.5）、带「同时删除数据」选项的破坏性卸载（6.1、6.3）以及分页审计 `PluginAudit` |
| Firelink 插件（P1b2） | owner 且 Welcome 确认 `hub_plugins` 时，选择器第一项是 Firelink（`PluginRequest.hub`，目录键 `@hub`）。前台订阅 `plugin_approvals` 并在（重）连时拉 `HubPluginApprovals`；插件页顶上是待批准卡（完整 JSON 参数，收起时无「批准」，6.7），Fire Keeper / Agents 页顶是提醒行。`HubPluginDecide` 的过期回「已在别的设备上处理」，途中丢回复是 `MaybeDoneError`。审批不进推送 |

运行时的实时与历史用户文字由 daemon 清理前置上下文，Web 直接显示收到的条目。排队使用原输入。

### 8.4 开发时连真的 hub

`npm run dev` 的 `/app`：开发服务器把 `/v1`（HTTP 和 WebSocket）转给 `BONFIRE_DEV_HUB`。

| 环境变量 | 作用 |
| --- | --- |
| `BONFIRE_DEV_HUB` | hub 的地址，比如 `http://127.0.0.1:8443` |
| `BONFIRE_DEV_TOKEN` | 设了就给转过去的请求加 `Authorization: Bonfire <token>`（`firelink kindle device` 的码换来的 token），不用 cookie |
| `BONFIRE_DEV_DEVICE_ID` | 这个 token 的设备 id；设了就跳过配对页 |

- 转发时把 `Origin` 换成 hub 自己的：hub 只收同源的 WebSocket。
- 带着 token 的代理等于一台 owner 设备，所以只放开发服务器自己的页面过去（`scripts/devHub.ts`）：Host 要是本机的名字（防 DNS 重绑定），Origin 要是同一个 host。没有 Origin 的只放读（GET、HEAD），不放写和 WebSocket；`Sec-Fetch-Site` 是 `cross-site`、`same-site` 的（别的网站的 `<img>`、`<script>` 引起的）一律不放。别的页面的请求回 403，WebSocket 回 404（Vite 在那里只能回 404）。
- 这些只在开发服务器里，两种构建里都没有（`check-bundle.ts` 查）。

### 8.5 会话输入栏的附件

- 点回形针选文件，直接粘贴截图，或把文件拖到会话窗格任意位置。带 HTML 的剪贴板内容按普通文字粘贴。
- 会话能力决定能收图片还是其它文件。跨域网页空间隐藏上传按钮。只读及已结束的会话没有拖放提示。
- 每条草稿最多 10 个附件。单张图片 20 MB，单个视频 500 MB，其它文件 100 MB。PNG、JPEG、WebP、BMP、AVIF 上传前把长边缩到 2048 px 以内并重新编码，PNG 保持 PNG，其余转 JPEG。GIF、视频和解码失败的图片沿用原文件。
- 添加后立即经 `POST /v1/uploads` 上传。浏览器发 Blob，桌面经本地协议流式上传。可以移除或重试，切换会话或窗格时保留附件，刷新清空。
- 附件传完才能发送，可以只发附件。确认未送达时留在草稿。忙时仅在 `steer_with_attachments` 开启时可以带附件中途插话，否则发送按钮提示本轮结束后发。

| 拖入的内容和位置 | 结果 |
| --- | --- |
| 桌面，本机会话 | 文件夹插入路径。按住 Alt/⌥ 拖文件，或会话不收该类型，也插入路径。路径有空格就加双引号，插在光标处。文件夹末尾加 `/`，原生 Windows 路径加 `\` |
| 桌面，本机 WSL 会话 | `C:\dir\x` 变成 `/mnt/c/dir/x`。同一发行版的 `\\wsl.localhost\发行版\…` 和 `\\wsl$\发行版\…` 转成 WSL 内的绝对路径 |
| 桌面，远端会话 | 可上传文件。拖入文件夹时提示该电脑用不了本机路径 |
| 浏览器或没有路径桥接的桌面 | 可上传文件。拖入文件夹时提示手动输入路径 |

## 9. 主界面：Web 这边的做法

- 布局 H 的终端按钮打开独立页。布局 I 在该会话的格内打开终端，侧栏、标签栏和其它格照常可用。两种布局都保留被覆盖的会话。页面按现有协议订阅 `terminal/<会话>`，用 xterm.js 画原始帧。接管期间才发送按键、粘贴和尺寸。主指针为粗指针时显示触控按键栏；键盘设备在终端里用系统粘贴。Shift+Esc 把焦点从网格移回返回按钮。页面和 WebSocket 继续用同源 CSP。
- Gallery 的 `terminal` 有镜像、接管、被占用、被抢占、流结束五种假数据。同一路径按视口宽度显示布局 H 或 I；在手机或开启触控模拟的浏览器里看接管键栏。控制权与「回到电脑」依设备角色和环境判断。

`layout.md` 第 12 节定排法；这里记 Web 怎么做到、用哪些代码。

- 独行（布局 H 的 Agents 页、折叠屏的树底下，`SoloGroup`）：等你回答的独行会话各占一行（`SoloRow`，红点，点了在行下原地回答）；其余的（新进展、没看过的也算）都收在一行「独行 · N 个会话 ›」。这一行打开整个独行列表：N 数所有独行会话（等你的也算），有独行会话就出，自己不带红点（`layout.md` 12.3）。谁算等你同 Smith、Leader 的行（`askTarget`）。
  - 你在上面的行不挪（7.10）：正在发、还在说「已回答：…」的行，问题没了也留着；输入框里有字或光标在里面的行，问题还在时留着（`held`）。
  - 指针或焦点在这一组里时，行照进来时的顺序摆：不再问的留在原位，新问的排在后面（`steadySplit`、`useInside`）。
  - 布局 I 仓库里的独行列表本来就每个会话一行，原地回答同一个 `AskPanel`。
- 用话问的（`repliesInWords`）：求助没有卡（Leader、Smith 在回复里问的），而且这个会话一张在等的卡都没有。卡可能还没到这边，或者归 Leader 管：看 hub 数的 `pending_interactions`（`SessionView.pendingCards`），也看轮次里的卡。不然字会打进 agent 正显示的菜单里。
  - 布局 H：行下展开的回答里，有快捷回答照旧是按钮，下面多一行输入（`LineInput`，输入法选字时回车不发，3.6），写的字当消息发给问的那个会话；最后是「打开会话」。不再有只会打开会话的「回答」按钮。输入框读屏名「回答「<谁>」的问题」。
  - 布局 I 不在行上放这一行：会话标签里输入框上面钉着这个问题（`PinnedAsk`），用那里的输入框答；两处各一份草稿会发成两条。行上照旧是「回答」，点了打开那个标签。
  - 草稿跟着行存（`useAsks`），不跟着展开的面板：卡来了又走、面板关了再开，字还在。按问题（时间和原话）分开：换了新问题从空的开始。问题没了（别处答了）：草稿的字留着，但这一行不再有红点、面板收起、发不了（`writingOn`）。
  - 同一段字一个 `client_msg_id`（`DraftId`），失败后再发不重打；发成了换新的。发之前再看一眼：那时有卡在等，就不发，说「它现在在等你答一张卡，打开会话看看」。
  - 发的时候：发送按钮转圈，快捷回答先灰着，输入框照样能写（8.6）。
  - 发成了：问题那行换成「已回答：<写的字>」，读屏念一次，焦点挪到面板的收起按钮，2 秒后收起（5.11）。之后 hub 还显示同一个问题（agent 还没接着做）时，行上不再出红点，写「已回答」，等问题变了、不等了、或者过了 1 分钟再照常（`stillAnswered`，同 `layout.md` 12.3）。hub 回 `delivery: none`（什么都没打进去）算没发成，不记「已回答」。
  - 没发成：下面一行「没回答成：<原因>」，字放回输入框。`MaybeDoneError` 照它的原话说，字不放回（`failureText`、`putBack`，5.4、5.7）。这一行开着时一直留着，好让你看到这条提示；关掉提示、收起、打开别的行、或者换了新问题时放开（`failedToRelease`）。
- 还没有 Fire Keeper 时：hub 报了 `ledger` 且为 owner、存在在线本机 `runtime` 环境时显示主按钮「开一个 Fire Keeper」（及已结束会话的「看上次的对话 ›」只读入口），无运行时或非 owner 时隐去开启按钮并给出说明（`layout.md` 第 12.7 节）；旧 hub 或降级路径照旧保留「去 Agents」/「去 <项目> Smith」。
- 项目页、账本、任务和 Fire Keeper 已按 `layout.md` 第 12.7 节接通真实协议与 dev gallery。
- 布局 H、I 共用 Fire Keeper 的「换 agent」面板与页内进度（`layout.md` 第 12.4 节）。由 `fire_keeper_swap` 能力控制，重连按订阅恢复进度，已发未答时保留查看状态的提示。
- gallery：`main/words`、`main/no-fire-keeper`、`main/legacy-hub`、`main/custom-avatar`、`main/custom-avatar-non-owner`、`main/avatars-custom`、`avatars/*`（`agents`/`project`）、`motion/*`（`all`/`reduced`）、`project/*`（`log`/`notes`/`note-conflict`/`tasks`/`sessions`/`rename`/`merge`/`legacy`/`no-smith`/`smith-ended`）、`fire-keeper/*`（`avatar-default`/`avatar-custom`/`avatar-calm`/`avatar-non-owner`/`manage-default`/`manage-custom`/`manage-non-owner`/`handoffs`/`start`/`start-sheet`/`no-runtime`/`non-owner`）、`plugins/*`（`empty`/`installed`/`preview`/`preview-expired`/`config`/`secrets`/`secret-tls-error`/`non-owner`/`no-cap`）、`spaces/*`（`two-spaces`/`red-dot`/`unreachable-cache`/`single-space`/`manage`/`manage-add`），审阅总览见 `/dev/review`（或静态包 `dist-review/` 的 `#/review`）；互动端到端用例见 `e2e/ledger.spec.ts`、`e2e/f28.spec.ts`、`e2e/avatars.spec.ts`、`e2e/plugins.spec.ts`、`e2e/spaces.spec.ts`、`e2e/open-session.spec.ts`（布局 I 开 Smith、打开已结束的 Smith、新建会话）与 `e2e/review-motion.spec.ts`。
