# Web 界面（apps/web）

Web、桌面端和 Android 外壳共用 React 界面。界面规范见 `ui-guidelines.md`。这里写 `apps/web` 的做法。

桌面入口用 `desktop.html`，通过桌面桥接给 `HubTransport` 注入连接。浏览器入口继续用同源 cookie。见 [桌面端设计](desktop.md)。

Android 入口用 `android.html`，通过原生桥注入连接、前后台状态、上传、打开链接和附件等操作。见 [Android 外壳](android.md)。

## 1. 技术

- Vite + React + TypeScript（strict）+ Tailwind v4 + Base UI（`@base-ui/react`）。包管理用 npm，锁文件提交。Node 24 起。
- 协议的 TS 代码：`make proto` 生成到 `src/protocol/`（protobuf-es），不手改。
- 目录：

| 目录 | 放什么 |
| --- | --- |
| `src/styles/` | `tokens.css`（颜色、圆角、动效、字重，浅深两套）；`index.css` 只引入 |
| `src/ui/` | 原语。页面只用它们拼；`src/ui/agent/` 放 Agent 专用组件（`ToolTrail`、`Changes`、`TaskRing`、`TaskList`、`TeamTree`、`Activity`、`Rhythm`、`ApprovalCard`、`ThinkingLine`、`HearthFilament`、`StatusMark`、`MachineChip`，`design-system.md` 第 6 节） |
| `src/model/` | 视图类型（含按 proto 映射的项目、任务、账本、Fire Keeper 转交与环境视图）、`Transport` 接口、排序分组、格式化 |
| `src/net/` | 真的连接（第 8 节）：信封、连接和重连（`link.ts`，支持同源与跨域票据解析）、fleet、会话、账本（`ledgerData.ts`）和机器插件（`pluginData.ts`）的数据、把 proto 算成视图类型（`mapping.ts`）、`HubTransport`、配对 |
| `src/spaces/` | 多空间模型与可复用 UI（`SpaceManager`、持久化 `storage.ts`、`SpacesProvider`、`SpaceSwitcher`、`SpaceSettingsCard`）。Android 由桥提供空间清单和切换 |
| `src/screens/cards/` | 可复用的卡片（Leader 简报、待处理卡、Leader 状态行）：一个文件一个，props 只收数据和回调，不读 hub |
| `src/screens/` | 页面：会话页（`session/`）、看板页（`board/`）、项目页与账本（`project/`，按需懒加载）、插件管理页（`plugins/`，按需懒加载）、主界面（`main/`：`MainScreen` 按宽度挑布局 H 的 `layoutH/` 或布局 I 的 `layoutI/`，`layout.md` 第 12 节）；把 hub 的状态经 `src/model/` 算成页面要的数据 |
| `src/app/` | 生产的 App：配对页、连上以后的主界面 |
| `src/android/` | Android 入口、原生消息桥、附件上传、深链、空间存储和系统设置 |
| `src/dev/` | fixtures、`FakeTransport`、gallery。生产构建里没有 |

## 2. 原语

| 原语 | 用在 | 规矩 |
| --- | --- | --- |
| `Button` | 写字的按钮 | `primary` 用实心墨色加顶边内高光（`bevel-primary`），`outline` 用细边浮层底加压按高光（`bevel-control`），`secondary` 用无边浅底，`ghost` 悬停出现底色，`danger` 用深红底白字。尺寸 `sm/md/lg` 对应 `ctl-sm/md/lg`，默认 `md`。支持圆形胶囊外形。`children`/`busy`/`done` 在 1×1 网格槽内经 `motion-btn-slot` 平滑切换且锁定原宽度、禁止重复点按 |
| `BackButton` | 布局 H 子页顶栏返回 | 保持 `ctl-sm` 视觉高度与 `min-w-ctl-md` 宽度，触控下纵向用伪元素补齐 44 px 命中区（`pointer-coarse:after:-inset-y-1`） |
| `IconButton` | 图标按钮 | 必填读屏名 `label`，也是悬停提示。支持 `ghost`/`outline`/`secondary`/`primary`/`danger`。常用 `sm/md`，删附件用 `compact`（20 px）。触控点按区补到 44 px（相邻并排放置时用 `gap-2` 防重叠），可选内收焦点环 |
| `Menu`、`MenuItem`、`MenuChoices` | 菜单、胶囊选项 | 12 px 圆角、0.5/1 px 发丝边、4 px 内边距、`shadow-popover`、`bevel-card` 和方向感知 `motion-popup`。行至少 `ctl-md` 高。图标、说明、等宽快捷键和选中对勾各自对齐，禁用项用 `text-disabled`，危险项放最后 |
| `MenuHighlight` | 菜单和下拉列表的高亮 | `Menu`、`Select` 和有菜单的 `Pill` 共用一块纯 GPU `transform`（`translateY` + `scaleY`）滑动底色，不触发布局重排。跟随键盘或指针高亮项，遇到禁用项或指针移出时隐藏 |
| `focusModality` | 焦点和提示 | 记录指针点按与键盘导航，写入 `data-input-modality`。鼠标关菜单时，焦点回到触发器而不闪焦点环或弹提示 |
| `ChoiceList` | 提问的选项 | 整行大按钮，推荐项标「推荐」，最后一行「自己写…」。有鼠标时显示 1–9、数字键选（8.11、8.12）。任一选项含预览时按容器宽度切换排法（8.17）：宽卡片左列选项、右列单块等宽双向滚动预览区（悬停 > 聚焦 > 已选/最后切换 > 第一项，无预览显「这个选项没有预览」）；窄卡片只在列表下方放默认折起的「看预览」单块预览 |
| `Overlay`（`OverlayDialog`、`OverlaySheet`） | 统一弹层底座 | 全应用唯一的弹层实现，供 `ConfirmDialog`、`Sheet`、`Lightbox` 和命令面板 `Palette` 共用遮罩、返回手势、焦点管理、0.5/1 px 细边和顶边高光 |
| `ConfirmDialog` | 改不回来的操作 | 基于 `OverlayDialog`（`variant="alert"`），居中、`max-w-dialog`、`motion-dialog`；红色动词按钮；点遮罩等于取消，执行中关不掉（6.3） |
| `Sheet` | 面板 | 基于 `OverlaySheet`（Base UI `Drawer`）：窄屏从下面滑出并支持触屏下拉拖拽关闭（带抓手和速度缩放离场），宽屏从右边出（8.7），`side="start"` 为左抽屉；`shadow-dialog`、遮罩 `bg-scrim`；默认 `layout="scroll"` 仅正文滚，`layout="fill"` 让子项 `flex-1` 填满剩余高度并贴底固定操作栏，支持按开启方式和面板 ref 定制 `initialFocus` |
| `Notice` | 出错、提醒、说明、完成、进行中 | 5.10 的提示行；完成 2 秒、说明 4 秒经 150 ms `data-leaving` 淡出消失，手动关闭亦带离场过渡 |
| `ListRow` | 会话行、项目行 | 按 `design-system.md` 3.5 结构：固定前导槽（`leadingSlot="mark"` 16 px 或 `"avatar"` 28/32 px，无内容亦占位以保证整列对齐）、`data-row-title` 一行 500 标题、副标题最多一行、右对齐等宽数字元信息、尾部最多一个控件。整行可点，最矮 `ctl-row`。`inset` 内缩圆角，`bleed` 铺满，悬停/选中无颜色过渡 |
| `SessionAvatar`、`ProjectAvatar`、`FireKeeperAvatar` | 头像 | `ProjectAvatar` 优先以白底细边（`bg-avatar-backing` + `border-border`）展示 hub 同步的仓库头像（`/v1/blobs/{id}?session=...`），缺省或加载失败退回项目色（`projectColorIndex`，同 iOS/Android）+ 白色文件夹；`SessionAvatar` 任务模式下无 emoji 时退回 `ProjectAvatar`，角标按 `modelFamily(model, agent)`（`model/personas.ts`）展示对应模型家族人设圆图与 1.5px 家族色环（`--family-*`），未配置或失败退回 `AgentMark`；`FireKeeperAvatar` 圆形展示 `fire_keeper` 人设图，缺省退回应用图标 `bonfire-mark`。三者统一经 `useMediaUrl` 鉴权取图（同源 cookie / 跨域 `Authorization` + 本地 `blob:` 缓存） |
| `StatusDot`、`StateLabel`、`StateCounts` | 状态、「● 1 ● 2」 | 点总要配字（4.3）；数目读屏念全文，0 不显示 |
| `Pill` | 模型、思考强度、权限模式 | `ctl-sm` 高、平时没有边框，悬停出底色，打开时 `bg-selected`；有 `menu` 才能点；没有就只显示值（1.11） |
| `PillSummary` | 矮屏、窄栏的输入栏里 | 几个胶囊收成一行 28px（「Opus 5.5 · high · auto」），点了打开胶囊（会话页放在 `Sheet` 里，旁边的 `ContextRing` 保持独立可点）；点按区域比这一行高（2.1）。会话页用 `SessionView` 的 `compactControls`：`true`，或 `"auto"`（页面高不到 700、或宽 400–500 时收起），默认不收 |
| `ContextRing` | 输入栏上下文用量圆环 | 18 px 圆环进度（按 `meterLevel` 取正常 / `warning` / `danger` 色，读屏 `上下文 N%`）；悬停显示百分比与用量，点击立即弹出 `Popover` 展示 `used / window` 与按能力门控的「压缩上下文」操作。弹层打开时焦点落在弹层本身（`focusPanel`），避免回车直接压缩。压缩中圆弧用 `--animate-spin` 转动，减弱动效时为静态虚线环 |
| `Tabs` | 一个区域内的分段 | `segmented` 用浅凹槽和带 `shadow-thumb` 的滑块，`pills` 用无边胶囊和 `bg-selected`。总高 `ctl-sm`，滑块仅用 GPU `transform`（`translateX` + `scaleX`）加 `ease-snappy`，数目用 `text-2xs`，外层锁定 `overflow-y-hidden` 只留横向滚动 |
| `Disclosure` | 折叠 | 最多两层（7.6）；箭头转 90°，高度用 `motion-collapse`；折起的内容浏览器的「查找」也找得到 |
| `Tray`、`Card` | 托盘与卡片 | `Tray` 为 `bg-tray`、6 px 内边距和 `rounded-tray`（18 px = 卡片圆角 12 + 内边距 6）；`Card` 为圆角 12 px、内边距默认 16 px（`sm` 为 12 px）、0.5/1 px 发丝边、1 px 顶边高光（`bevel-card`）与柔和 `shadow-card`。可点的卡用填色反馈，卡片里不再套卡片 |
| `LineInput` | 一行输入和发送 | 桌面高 `ctl-lg`，粗指针下增至 48 px 以保证内部输入框满 44 px、字号 `pointer-coarse:text-md`（16 px）。聚焦有淡色环，输入法组字的回车不发送。发送时输入框仍可编辑 |
| `SectionHeader`、`EmptyState`、`Skeleton`、`SkeletonRow`、`Spinner`、`OrbitSpinner`、`CountBadge` | | 分组标题 `inset` 对齐卡片；空状态是一个凹底图标、一句标题、一句说明、最多一个按钮；骨架是静的（9.1）；按钮与加载转圈用细线圆弧 `Spinner`，会话页「工作中」指示用 16–18 px「轨道转圈」`OrbitSpinner`（减弱动态效果下为静态单帧），一个会话页只转一个圈（9.7）；角标 0 不显示 |
| `Elapsed` | 已用时间 | 自己按秒或按分钟走，只重画它自己（7.8） |
| `LiveRegionProvider`、`useAnnounce` | 读屏要念的变化 | 整个 App 一个隐藏的读屏区；新增的待处理事项、答完的结果各念一次（10.5） |
| `copyText`、`useCopy` | 复制纯文本 | `src/lib/clipboard.ts` 优先调用桌面桥，失败或缺少接口时尝试安全上下文的 `navigator.clipboard.writeText`，最后用屏外文本框选中全文并执行 `execCommand("copy")`，随后恢复原焦点和选区。按钮通过 `useCopy` 显示并播报结果，反馈持续 1.5 秒（界面规范 3.7） |
| `Composer`、`ComposerSendSlot` | 输入栏与发送/停止槽 | `rounded-3xl`、`shadow-composer`。附件在文字上方，底部是无边附件键、胶囊/`ContextRing` 与复用 `ComposerSendSlot` 的主操作位（空闲发消息；工作中且无字/无附件时切换为中性 `bg-ink` 圆停止键且支持空框 Esc；工作中含文字或附件时主按钮发消息，左侧出现 `sm` 圆 ghost 停止键；点停保持忙碌直至结束或报错）。布局 I 的 `SendBox` 共用 `ComposerAttachments.tsx` 的外壳样式及 `ComposerSendSlot`、`ContextRing`（`line` 单行除外）。单行插话用无阴影的小输入框。拖放层用虚线标出落点 |
| `Markdown` | agent 的回答 | 正文 `text-md`（15/24），段距 12 px、标题 `h1`–`h6` 用 600 字重、嵌套列表（实心圆→空心圆→方块，有序数字等宽次要色，GFM 任务列表渲染为禁用的小勾选框）、行线表格（表头 13 px `semibold`、首尾列贴边、数字等宽、独立横滚）、3 px 圆角引用竖线、0.88 em 行内代码、1 px 下划线偏移 3 px 链接与 `hr`；不渲染原始 HTML，危险链接去掉，远程图片只给链接（U8）；普通围栏代码块传给 `CodeBlock` 并带精选语言语法高亮（`highlight.tsx` + `lowlight`，只打进 Markdown 懒加载块，未知语言或超过 2,000 行 / 100 KB 保持纯文本），`diff`/`patch` 围栏走 diff 样式 |
| `CodeBlock` | 代码、命令、输出、diff | 围栏代码圆角 12、`surface-sunken` 底（`data-well` 内为 `surface`）、32 px 顶栏（左 12 px 等宽语言名或「代码」，右悬停/聚焦/触控显示换行开关与 1.5 s 复制确认）、13/20 等宽默认横滚、超过 24 行带 32 px 淡出与「显示全部 N 行」（展开不限高，流式未闭合不折起）；`diff` 为圆角 8、12/18 等宽、单列 `+/−` 符号、`@@` 全宽分隔行，超过 320 px 内滚并附「展开全部」；命令与输出默认 10 行折起、展开最高 30 行内滚，能滚时可键盘聚焦 |
| `NavStack` | 布局 H 推入导航 | 覆盖下的页面保持挂载，用 `inert`、`aria-hidden` 隐藏。触控和笔可从左缘 28 px 内右滑返回 |
| `ChatTimeline`、`HandoffCard`、`ChatExtras`（`screens/session/`）、`model/chat.ts` | Fire Keeper 对话 | agent 正文无气泡，用户靠右用 `bg-bubble-out` 和 `rounded-bubble`。日期和间隔时间单独显示，每条回答下的过程用与 `Timeline` 同一套「已处理 …」折起行和批量、单步组件，有出错或没有回答文字时自动展开。转交用独立卡，确认后发给 Keeper。建议回复只填输入框。Keeper、Leader 等普通会话用 `Timeline`，同样只给用户消息加气泡 |
| `LeaderStatusLine`（`screens/cards/`）、`leaderStatus()`（`model/leaderStatus.ts`） | 布局 H、I 的 Leader 行 | 一行说清它在干嘛：「正在运行 npm test · 待办图标 3/5 · +9 −1 · 25 分钟 · 2W · 1 错」。字先截，数目和时间不截（7.8）；`parts` 挑显示哪几项，`doing="recent"` 换成最近一步；只有出错的 Worker 上色：`danger` 三角加数目（5.10）；读屏念成一句话 |
| `Field` | 表单项的标签、说明、出错 | 基于 Base UI `Field`，把 `htmlFor`、`id`、`aria-describedby`、`aria-invalid`、`disabled`、`required` 接到里面的控件；出错行带图标和 `role="alert"` |
| `Input`、`Textarea` | 单行、多行输入 | `outline` 或 `filled`。Input 常规与 `sm` 在粗指针下均撑高到 48 px、字号扩至 `text-md`（16 px）以防移动浏览器聚焦缩放。输入聚焦用柔和的 2 px 环，出错用红边。支持路径等宽字，Input 有前后槽，Textarea 可按行数自动长高 |
| `Checkbox`、`Switch`、`RadioGroup` | 勾选、开关、单选 | 点标签就切换；手指下点按区域补到 44（2.2）；开关的滑块用 `ease-spring`，按住变宽 2px |
| `Select` | 下拉选择 | 触发器尺寸和变体同 `Input`，浮层用 `MenuHighlight`。选中项右边打勾，支持键盘选择 |
| `Popover`、`Tooltip` | 浮层、悬停提示 | Popover 为 12 px 圆角，无箭头，最宽 `max-w-popover`，支持可选 `tooltip`（展开时自动禁用提示）和无可见标题时的 `ariaLabel`。Tooltip 为 8 px 圆角，使用 `bg-ink`，支持路径提示加宽换行等宽样式 |
| `TruncatedText`、`TruncatedPath` | 单行截断标识与路径 | 用 `ResizeObserver` 检测实际溢出（`scrollWidth > clientWidth`），仅截断时在悬停与键盘聚焦时弹出 `Tooltip` 并赋 `tabIndex={0}`（触屏无悬停设备及按钮内嵌场景不加焦点位）；`TruncatedPath` 将末 1–2 级目录拆入尾部 span 实现中间省略，保留完整路径供选中复制，并配合加宽换行等宽 `Tooltip` |
| `Badge` | 行内的小标签 | 默认中性（`bg-surface-sunken`），另有 `outline` 描边款；`info`、`warning`、`danger` 是白底描边加有色字（对比度够 4.5:1），`success` 用浅绿；只表示真的状态（4.2），不当装饰 |
| `Kbd` | 快捷键 | 等宽 `text-2xs`、`rounded-xs`、发丝 `border-border-input` 与 `shadow-xs` |
| `ToastProvider`、`useToast` | 不挡操作的短提示 | 窄屏底部居中、宽屏右下，最多叠 3 条、支持堆叠景深与手势滑走，使用 `motion-toast` 进出过渡；时长同 `Notice`（5.10：完成 2 秒、说明 4 秒，提醒、出错、进行中不自己消失） |
| `ScrollArea` | 面板里能滚的区域 | 桌面用 6 px 次档色浮层滚动条（悬停或滚动时出现），手机和触屏布局隐藏滚动条但仍可滑动；`edgeFade` 用 10 段缓动渐隐遮罩代替硬边（design-system 3.7） |
| `Separator` | 分割线 | 1px `bg-border` |
| `icons.tsx` | 图标 | 一个意思一个图标，照 1.9；页面不直接引 `lucide-react` |

缺参数时不在页面里改样子，在原语上加 variant；原语和 token 由维护者统一改，别的分支提出来再加。

## 3. 样式放哪

- 颜色、圆角、阴影、字号、控件高、时长都从 token 来（`src/styles/tokens.css`），动效从 `src/styles/motion.css` 的工具类来，`prose.css` 只放正文排版、代码块间距与 `--hl-*` 语法高亮令牌：`bg-surface`、`text-secondary`、`rounded-lg`、`h-ctl-md`、`shadow-popover`、`motion-popup`。Tailwind 自带的调色板、字号、600 以上的字重、`animate-*` 循环都删了，写了 lint 会报。
- 间距只用 2.4 那一组：`0.5`、`1`、`1.5`、`2`、`3`、`4`、`6`、`8`（`p-1` = 4px，`p-0.5`、`p-1.5` 是 2、6）。内边距、外边距、`gap`、`space-*` 都算，带不带 `sm:` 这类前缀都算；方括号、`px` 不行。
  - 还没改的老地方带着 `oxlint-disable-next-line bonfire/spacing-scale` 和原因，改了会挪位置，等定了再改；`grep -rn spacing-scale src` 能列出来。
- 页面给原语只传 variant、size；放在哪、多宽这类布局类写在父元素上。图标可以带颜色和大小。
- 不写静态 `style={{}}`；只给运行时算出来的值（宽度、缩放）。
- 全局 CSS 只在 `tokens.css` 的 `@layer base`（字体、焦点框、滚动条、根与内滚区域 `overscroll-behavior`/`touch-action`、清除 `-webkit-tap-highlight-color`、减弱动效，以及 `@media (hover: none)` 对 `pointer-coarse:opacity-100` 的显隐兜底）；动效工具类只在 `motion.css`。
- `safeArea.css` 保留顶部/底部安全区自适应并在 680 px 以下矮屏将移动底部 `Sheet` 上限扩至 92 dvh，且用 `max(1rem, env(safe-area-inset-bottom, 0px))` 兼顾原生已垫好安全区的 Android 壳；`ProjectPage` 嵌入 `Sheet` 时走 `inSheet` 去掉重复外滚与内边距。

### 3.1 密度、字号、控件高

密度跟指针走，不跟宽度走：有鼠标（`pointer: fine`）是桌面的紧凑一档，手指（`pointer: coarse`）是 44px 的点按区域、字大一档（2.1）。`sm`、`base`、`md` 三档字号和控件高自己跟着变，页面不写 `pointer-coarse:`。

| 字号 | 鼠标 | 手指 | 用在 |
| --- | --- | --- | --- |
| `text-2xs` | 11/16 | 11/16 | 角标数字、键帽 |
| `text-xs` | 12/16 | 12/16 | 时间、分组标题、次要的一行字 |
| `text-sm` | 13/20 | 14/20 | 按钮、胶囊、菜单项、行的第二行 |
| `text-base` | 14/22 | 15/24 | 正文、行的标题、卡片正文 |
| `text-md` | 15/24 | 16/26 | agent 的回答、输入栏 |
| `text-lg` | 17/24 | 17/24 | 页面、面板的标题 |
| `text-xl` | 20/28 | 20/28 | 对话框标题 |
| `text-2xl`、`text-3xl` | 24/32、30/36 | 同 | 根列表和项目大标题、登录页 |

- 界面控件用 `font-normal`（400）和 `font-medium`（500）。`font-semibold`（600）只给白名单里的 17 px 及以上标题或 Markdown 标题和表头（`design-system.md` 第 3.2 节）。当前白名单只有 `Markdown.tsx` 的 `h1`–`h6` 和 `th`。
- 时间和计数用界面字体加 `tabular-nums`。代码、路径和快捷键用 `font-mono`。
- 图标常用 16 px，Lucide 线宽为 1.75。
- 字体先排中文字体再排 Segoe UI：Windows 上中文标点宽度才一致。

| 控件高 | 鼠标 | 手指 | 用在 |
| --- | --- | --- | --- |
| `ctl-xs` | 24 | 32 | 行内的小按钮（复制、消息上的操作） |
| `ctl-sm` | 28 | 36 | 小按钮、胶囊、分段切换 |
| `ctl-md` | 32 | 44 | 默认按钮、紧凑输入框、菜单项 |
| `ctl-lg` | 36 | 44 | 常规表单输入、对话框和登录页主按钮 |
| `ctl-row` | 34 | 44 | 侧栏及通用列表行 |

写法：`h-ctl-md`、`size-ctl-sm`、`min-h-ctl-row`。手指下看起来小的按钮，用原语自带的透明外扩把点按区域补到 44（2.2）。

宽度：对话的阅读栏最宽 `max-w-chat`（736 px），对话框 `max-w-dialog`（416），浮层 `max-w-popover`（320）。

### 3.2 颜色、层级、圆角与滚动条（design-system 3.6、3.7、4.1）

| Token | 浅色 | 深色 | 用在 |
| --- | --- | --- | --- |
| `tray` | `#F1F0EC` | `#0D0D0C` | 应用底、托盘（`Tray`） |
| `bg` | `#F6F5F2` | `#121211` | 托盘里的平面区域 |
| `surface` | `#FFFFFF` | `#1A1918` | 卡片和内容面板 |
| `surface-raised` | `#FFFFFF` | `#22211F` | 菜单、浮层、对话框、面板、分段滑块 |
| `surface-sunken` | `#EFECE6` | `#100F0E` | 侧栏凹槽、代码块、输入槽 |
| `text` | `#171615` | `#F3F2EE` | 正文 |
| `secondary` | `#5C5A55` | `#A6A39B` | 次要文字、时间、计数 |
| `tertiary` | `#78756E` | `#7A7770` | 弱档文字 |
| `placeholder` | `#9A968E` | `#5E5C56` | 输入框占位字（不借弱档） |
| `disabled` | `#ABA79F` | `#4F4D48` | 禁用态文字（不用透明度凑灰字） |
| `ember` | `#D97028` | `#F0924B` | 在干活状态点、应用标记 |
| `needs` / `waiting` | `#E5484D`（徽标 `#C4282E`） | `#E5484D` | 待处理环与计数徽标 |
| `danger` | `#D1242F` | `#FF6B63` | 出错状态与文字 |
| `bubble-out` | `#EFECE6` | `#272623` | 用户消息气泡 |

- 桌面和 Android 的窗口底色、配对页底色用 `tray`。两份 HTML 入口在脚本加载前按系统主题绘制 `tray`，之后跟随 CSS token。Windows 标题栏和 React 标题栏共用 `tray` 与 `text`（`design-system.md` 7.4）。
- 改 `tokens.css` 中的外壳颜色时，同步更新 Electron、Android 的浅深资源和 HTML 首帧配色。`shellColors.test.ts` 检查这些颜色。

- 线色三档：`border`（墨色 8.5% / 白 8%）、`border-input`（12% / 12%）、`border-strong`（18% / 18%）。2 倍及以上屏幕通过 `--hairline` 与 `border-hairline` 自动切到 `0.5 px`。
- 悬停和选中用 `hover`（4.5% / 5.5%）、`selected`（8% / 9.5%）填色。次按钮用 `control`、`control-hover`、`control-pressed`。
- 主按钮用 `ink`（`#171615` / `#F3F2EE`）、`ink-hover`、`ink-pressed` 配 `bevel-primary`。危险按钮用 `danger-solid` 深红底白字。遮罩用 `scrim`。
- 卡片靠发丝边、顶边 1 px 白色内高光（深色 5%，`bevel-card`）和淡阴影（`shadow-card`）浮起；按钮用 `bevel-control` / `bevel-primary`。

| 阴影 | 用在 |
| --- | --- |
| `shadow-xs` | 输入框、描边按钮、键帽等小控件 |
| `shadow-card` | 托盘里的卡片（含顶边 1 px 高光） |
| `shadow-composer` | 主输入栏 |
| `shadow-popover` | 菜单、浮层、选择框、提示、Toast |
| `shadow-dialog` | 对话框、面板、命令面板 |
| `shadow-thumb` | 分段滑块、开关滑块 |

| 圆角 | px | 用在 |
| --- | --- | --- |
| `rounded-xs` | 4 | 键帽、行内代码 |
| `rounded-sm` | 6 | 勾选框、小胶囊、小标签、分段滑块 |
| `rounded-md` | 8 | 按钮、输入框、列表行、菜单项、diff |
| `rounded-lg` | 12 | 卡片、菜单、浮层、代码块 |
| `rounded-xl` | 16 | 对话框、面板、命令面板 |
| `rounded-tray` | 18 | 托盘（卡片 12 + 内边距 6） |
| `rounded-bubble` | 18 | 用户气泡 |
| `rounded-2xl` / `rounded-3xl` | 22 | 主输入栏 |
| `rounded-full` | 随大小 | 胶囊、头像、圆按钮 |

- 滚动条（design-system 3.7）：电脑端用 6 px 次档色浮层滚动条，悬停或滚动时出现；手机、触屏指针及 `< 1100 px` 触屏宽度隐藏滚动条。
- 通用键盘焦点用 2 px 的 `:focus-visible` 轮廓（`focus` 55%）。按钮和行常用柔和的 2 px 环（`focus` 45%），按位置外移或内收。`focusModality` 避免指针操作归还焦点时显示导航环。文本输入聚焦仍保留柔和的输入环（`focus` 25%）。

### 3.3 动效（design-system 5.1、5.2）

动效只做反馈，且只动 `transform` / `translate` / `scale` 与 `opacity`（不动宽高、left、top）。退出是进入的 0.65–0.75 倍、以透明度为主。

| 时长 | 值 | 用在 |
| --- | --- | --- |
| `instant` | 80 ms | 按下、弹层和提示退出、菜单高亮 |
| `fast` | 140 ms | 悬停变色、弹层进入、箭头转、图标与按钮槽切换 |
| `base` | 220 ms | 对话框进入、标签滑块、行和工具展开、Toast 进入 |
| `slow` | 340 ms | 面板滑入、翻页、批准卡收起 |
| `expressive` | 420 ms | 「待处理」环出现、完成对勾、计数变化 |
| `exit-fast` / `exit-base` / `exit-slow` | 100 / 150 / 240 ms | 对应进场时长的 0.68–0.71× 离场档 |
| `reduced` | 120 ms | 减弱动效下的统一纯透明度淡切时长 |

| 曲线 | 值 | 用在 |
| --- | --- | --- |
| `ease-out` | `cubic-bezier(0.22, 1, 0.36, 1)` | 默认进入、展开 |
| `ease-in` | `cubic-bezier(0.4, 0, 1, 1)` | 退出、收起 |
| `ease-sheet` | `cubic-bezier(0.32, 0.72, 0, 1)` | 面板、翻页，不弹 |
| `ease-snappy`（及 `ease-spring`） | `linear(0, 0.118, …, 1.017, …, 1)`（约 1.5% 过冲） | 滑块、开关、弹层弹出、对勾 |
| `ease-bouncy` | `linear(0, 0.063, …, 1.094, …, 1)`（约 9% 过冲） | 仅给：待处理环、完成对勾、计数变化 |
| `ease-standard` | `cubic-bezier(0.2, 0, 0, 1)` | 既有页面兼容曲线 |

`motion.css` 的工具类（原语用，页面不自己写 transition）：

| 工具类 | 做什么 |
| --- | --- |
| `press`、`press-icon` | 按住时缩画面（按钮 0.97、图标 0.94），80 ms 压下、140 ms `ease-snappy` 回弹，布局和点按区不动 |
| `motion-popup` | 菜单、浮层和提示按 `data-side`（top/bottom/left/right）偏移 4 px、0.97 缩放 `ease-snappy` 进入 140 ms，80 ms `ease-in` 离开 |
| `motion-dialog` | 对话框与命令面板 220 ms `ease-out` 进入，150 ms `ease-in` 离开 |
| `motion-scrim` | 遮罩 220 ms 淡入、150 ms 淡出，支持抽屉拖拽进度联动 |
| `motion-sheet-bottom`、`-end`、`-start` | 面板 `ease-sheet` 340 ms 滑入、240 ms（或按拖拽速度缩放）离场；拖拽中 `data-swiping` 零延迟跟手 |
| `motion-appear` | 新出现的一条（新消息、Notice、附件 chip）上浮 4 px 220 ms 进入；带 `data-leaving` 时 150 ms 淡出离场 |
| `motion-toast` | Toast 220 ms `ease-snappy` 进入、150 ms `ease-in` 离场，支持手势滑动离场 |
| `motion-pop` | 420 ms `ease-bouncy` 弹性出现（仅限待处理环、完成对勾、计数变化） |
| `motion-btn-slot` | 按钮 1×1 网格槽在 `children` / `busy` / `done` 间缩放淡切 |
| `motion-fade` | 主对话等内容区域切换时淡入 140 ms |
| `motion-context-spin` | 压缩期间上下文圆弧按 `--animate-spin` 转动，减弱动效时显示静态虚线环 |
| `motion-collapse` | Base UI 折叠面板 220 ms 展开、150 ms 收起 |
| `OrbitSpinner`（`ui/orbit/`） | 会话页「工作中」16–18 px 三维点云轨道转圈（共用单 `rAF` 循环，隐藏标签页与视口外自动暂停，减弱动态效果下停为静态单帧） |

- 不引动画库：Base UI 的 `data-starting-style`、`data-ending-style`、`data-swiping` 和 CSS 的 `@starting-style`、`linear()` 够用，包也小。
- 减弱动态效果（design-system 5.2）：同时响应系统 `prefers-reduced-motion: reduce` 与 `:root[data-motion-reduce="true"]`，去掉全部动效工具类的位移、缩放、变换和模糊，统一降级为 120 ms 纯透明度淡切；按钮/加载 `Spinner`（`data-essential-motion`）照转，会话 `OrbitSpinner` 停在静态单帧。页面隐藏（`[data-app-hidden="true"]`）时暂停所有循环动画。
- 流式输出照来的速度显示，不做打字机、不做逐字淡入（9.4）。

Web 的 `LazyMarkdown` 在流式输出时按 Markdown 语法拆成顶层块，复用已完成的块，列表、表格和代码块各保留为一块。新块用 `motion-stream-in` 淡入 150ms，减弱动态效果时直接显示。输出结束、有跨段引用或脚注，或正文超过 64 KiB 时，按整段渲染。两种渲染共用正文外层和块间距。

会话观察正文容器的大小。离底部不到 80px 时继续跟随，向上阅读时保留视口中的内容，加载更早的对话时沿用翻页锚点。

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
- 显示一个会话的轮次的页面调 `useWatch(id)`（会话页和 Worker 页）：真的连接这时才订阅它（`protocol.md` 第 6.2 节）；没人看的会话只有摘要和卡片。
- `FakeTransport` 按场景演：发消息会流式回答；忙时按投递方式排队、中途补充或等这一轮结束；回答卡片会改状态；`failActions` 让一次性操作失败（5.7）。
- 场景在 `src/dev/fixtures/scenarios.ts`，数据只用占位值（`my-mac`、`dev-box`、`acme-api`、`/home/me/…`）。
- gallery：`/dev/gallery/<屏幕>/<状态>`，顶上切浅深、宽度（360 / 768 / 1280 / 铺满）、字号，并可点「审阅总览」进并排审阅页。`/dev/frame/<屏幕>/<状态>` 是同一个状态铺满窗口，能直接在手机上点。主界面只有一套，按 frame 的宽度自己挑形态：窄于 1100 是布局 H，1100 起是布局 I；要看哪一种就把 frame 开成那么宽（`?open=<会话>` 先开一个会话）。会话页的状态也是在主界面里开着那个会话。
- 加一个状态：在 `scenarios.ts` 加场景（或在 `dev/gallery/primitives.tsx`、`cards.tsx`、`motion.tsx` 加一个展示），再在 `dev/gallery/registry.tsx` 列出来。卡片只收数据，展示里直接写数据，不用假 hub。
- gallery 里不再放布局候选（2026-11-27 定成布局 H、I，`layout.md` 第 12 节）。要试新的排法，在分支上改，不在 gallery 里并排放几套。

### 5.1 控件目录、审阅总览与动效

- **原语目录**（`/dev/gallery/primitives/<状态>`）：`agent`、`buttons`、`notices`、`rows`、`truncated`、`avatars`、`controls`、`fields`、`composer`、`markdown`、`loading`、`surfaces`。按钮、表单和表面等页面并列展示可用的款式和状态，包括部分静态悬停、聚焦、按下、禁用及执行结果预览。
- **Agent 组件目录**（`/dev/gallery/agent/<状态>`，`src/dev/gallery/agent.tsx`）：`work`（`ToolTrail`、`Changes`）、`team`（`TaskRing`、`TaskList`、`TeamTree` 完整与 `compact` 侧栏态）、`activity`（`Activity`、`Rhythm`）、`decisions`（`ApprovalCard` 权限/破坏性/提问/出错与回执）、`live`（`ThinkingLine`、`Composer` 炉丝、`StatusMark`、`MachineChip`），支持浅深色与手机/桌面宽度预览。
- **审阅总览**（`src/dev/gallery/ReviewIndex.tsx`，路径 `/dev/review` 或静态包的 `#/review`）：分为「控件」「卡片」「开始页」「页面（按布局）」「桌面端」「动效」。顶部可切换浅色、深色与宽度预设。默认并排展示 402、816、1440 三种宽度，可直接跳进完整 gallery。
- **开始页与 worktree**（`start/*`、`session/worktree-*`）：`start/leader-worktree`（Leader + 新开 worktree，英文首条消息生成 ASCII slug）、`start/session`（普通会话，worktree 关闭为「主目录」）、`start/pick-project`（电脑·项目选择器展开，中文首条消息展示回退分支名）、`start/leader-running`（主目录已有 Leader 工作中提醒行与「开 worktree」）、`start/starting`（发送后正在建 worktree / 启动中）、`session/worktree-ask`（会话结束后的 worktree 留删卡与待处理行）、`session/worktree-delete-confirm`（含未提交文件与未合并提交计数的强删确认弹窗）。组件位于 `src/screens/main/start/`（`StartPage`、`ProjectPicker`、`WorktreeControl`、`worktreeSlug`、`startModel`、`startPrefs`）与 `src/screens/session/WorktreeCard.tsx`（`WorktreeAskCard`、`WorktreeDeleteConfirmDialog`）。
- **桌面端**（`desktop/*`）：登录各状态、「添加 Firelink」和已配对、未配对的「本机」面板，标题栏的「重启更新」提示（`desktop/update`、`desktop/update-windows`）。macOS 和 Windows 标题栏的系统按钮由审阅页模拟，其余复用桌面组件。登录与本机操作走审阅专用假 bridge。动效页另有登录状态切换、批准后打开空间和桌面面板开合。
- **双空间场景**：`desktop/spaces` 展示个人空间与公司空间的待答红点。`desktop/spaces-relay` 展示经个人空间中转。`desktop/spaces-offline` 展示公司空间不可达时的缓存提示。
- **动效**（`src/dev/gallery/motion.tsx`，`motion/all`、`motion/reduced`）：展示第 3.3 节的工具类、时长和曲线，也演示消息、卡片、空间切换、桌面登录和「本机」面板。旧横带和胶囊作为独立组件示例保留。支持逐项重播、0.25× 慢放和减弱动态效果。
- **静态子路径托管**：`npm run build:review` 输出完全自包含的 `apps/web/dist-review/`（`base: "./"` 相对资源路径、仅运行 `FakeTransport` 演示数据、hash 路由 `#/review` / `#/gallery/...` / `#/frame/...`），无需 hub 或服务端 SPA 重写，直接丢进任意静态文件服务器的任意子路径即可打开。

## 6. 构建

| 命令 | 结果 |
| --- | --- |
| `npm run dev` | 开发：gallery、审阅页、fixtures；`/app` 是真的 App，连 `BONFIRE_DEV_HUB`（第 8.4 节） |
| `npm run build` | 生产（`dist/`）：没有 gallery 和 fixtures，带 CSP；按路由和重模块拆包（配对入口与已配对主程序 `ConnectedApp`、布局 H 与布局 I、项目页 `LazyProjectPage`、插件页 `LazyPluginsPage`、`LazyMarkdown`、终端 `TerminalPage` 按需加载），加载态留出高度不跳动（5.3、9.1、9.7）；所有懒加载块都包了错误边界且不缓存失败 promise，主程序/布局失败提示刷新页面，Markdown 保持纯文本可读，项目页、插件页与终端在原区域提供重试和返回（5.10） |
| `npm run build:android` | Android 外壳（`dist-android/`）：只打包 `android.html` 和本地资源，使用 WebView CSP，随 APK 分发 |
| `npm run build:preview` | 给 `vite preview` 与 Playwright 扫描用的预览（`dist-preview/`）：包含 gallery、审阅页与演示，采用绝对路径 `/dev/*`；CSP 允许嵌同源演示页；`npm run preview` 起服务 |
| `npm run build:review` | 给静态托管用的独立审阅包（`dist-review/`）：默认打开三屏并排的审阅总览页，采用相对资源路径 `./assets/*` 与 hash 路由，使用演示数据和模拟原生桥，可部署到任意静态主机与任意子路径 |

`scripts/check-bundle.ts` 查网页与 Android 生产包的 CSP、脚本来源、500 kB 分包上限、真实连接入口，以及是否混入演示数据。另查网页首屏懒加载边界、审阅包的相对资源路径与 CSP。所有受检的构建都排除开发服务器的 hub 访问代码与硬编码 token。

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
  - `type-scale`：字号用 `text-2xs` 到 `text-3xl`，下限 11 px（`design-system.md` 第 3.1 节）。`text-sm/5` 的斜线后是行高。
  - `font-weight`：字重用 400 或 500，600 按第 3.1 节白名单（`design-system.md` 第 3.2 节）。
  - `mono-numeral`：同一处只用 `font-mono` 或 `tabular-nums`（`design-system.md` 第 3.4 节）。
  - `no-opacity-text`：灰字用文字色阶，检查 `opacity-*` 和 `text-颜色/透明度`（`design-system.md` 第 3.3 节）。允许 `opacity-0` / `opacity-100` 做显隐，以及 `starting:`、`data-[starting-style]:`、`data-[ending-style]:` 上的元素透明度。禁用态允许 `disabled:`、`aria-disabled:`、`aria-[disabled=true]:`、`data-disabled:`、`data-[disabled]:` 和 `has-[input:disabled]:`。
  - 另外：页面不直接引 Base UI、lucide；App 不引 `src/dev/`。
- 四条排版规则检查 `src/` 下的应用和 gallery 源码，测试文件除外。纯图标、图片的透明度用单行豁免说明对象。
- 每条规则在 `lint/rules.test.ts` 里有一个故意违规的例子，确认会报红；加规则时一起加。
- `npm run test`：Vitest。token 浅深两套的文字对比度 ≥ 4.5:1，Markdown 喂 `<script>`、`<img onerror>`、`javascript:`、`<svg onload>` 不出脚本，输入法回车、轮次不折叠（只折「已处理」）、项目色。
- `make web-check` 运行文案检查、多端检查、类型检查、lint、单测、网页 / Android / 预览 / 审阅构建和包检查。改了 `apps/web` 合并前要过。
- `make parity-check` 核对[图标表](icons.md)、[组件表](components.md)、生成的 Swift 枚举和两端的共用测试数据引用。登记、生成和清理基线见[多端准则第 7 节](multiplatform.md#7-检查门和清单)。
- `npm run scan`（`make web-scan`，`e2e/`）：无头 Chromium 走一遍 gallery。改了界面合并前要过。预览服务默认端口 4319，两个工作树同时扫描时用 `SCAN_PORT` 换一个。
  - 范围：gallery 列出的每个状态 × 设备预览的五种尺寸（402×874 手机、416×657 折叠屏外屏、816×616 折叠屏展开，这三种是布局 H；1440×900、1920×1080 电脑，是布局 I）× 浅色、深色。
  - 先构建预览包，在 4319 端口起服务，跑完自己停；不碰开发用的端口。时间定在 fixtures 的「现在」，时钟不走。
  - 报错的情况：控制台报错；页面比窗口宽；同级元素互相压住（图标里的形状、文字里的行内元素不算）；字被裁掉又没有省略号；能聚焦的元素没有读屏名字；用户看得到的英文不在 `e2e/english.ts` 的名单里（agent、模型名这类，加上 fixtures 里 agent 和用户写的字）。
  - 同一列表的行标题左边、前导槽宽度各允许 0.5 px 的误差（设计规范 3.5）。用原生列表、`role="list"` 或 `data-list` 定义范围，子列表单独检查。`ListRow` 自带标记，自定义行用 `data-row-title`、`data-row-leading` 标记标题和前导槽，非原生行用 `data-list-row`。已登记的状态和宽度仅报告，其余偏差报错。
  - 402、416、816 px 的状态额外用粗指针重跑。如果出现占空间的滚动条或可见浮层滚动条就报错（设计规范 3.7）。截图沿用原来的鼠标上下文。
  - gallery 自己的说明文字带 `data-dev-note`，不算用户看得到的字。
  - `e2e/checks.spec.ts` 用故意出错的页面确认每种检查会报。
  - `e2e/caps.spec.ts` 在 390 宽的手机上（会话从根列表推入）按能力点一遍输入栏和排队（8.13）：不能中途插话的 agent 没有「忙时」胶囊，排队的消息只能撤回；能插话的有胶囊，排队的消息能立即发送、撤回；权限模式按适配器的 id 传（`acceptEdits`），屏上显示 agent 自己的叫法（「accept edits」），对照表只在 `model/words.ts` 一处。

### 文案检查

在仓库根目录运行 `make copy-check`（Node 24 起）。它运行规则测试，检查[界面词表](glossary.md)是否过期，并扫描 Web、桌面主进程和 iOS 的生产源码。跳过测试、演示数据和生成的协议代码。`make ios-test` 在 Xcode 前运行 `make parity-check` 和 iOS 文案检查。只查 iOS 文案可单独运行 `node scripts/check-copy.mjs --ios`，无需安装 Web 依赖。

- 报错会列出文件、行号、规则和[界面规范](ui-guidelines.md#11-文案)条目。先看这句话在哪出现、指什么，再逐条手改。禁止用词表批量查找替换。
- 改术语只编辑 [`copy/glossary.json`](../copy/glossary.json)，运行 `node scripts/generate-glossary-doc.mjs` 并把生成的 `docs/glossary.md` 一起提交。
- [存量基线](../copy/baseline.json) 按文件、规则和文字逐次登记。空白会合并，插值记成 `{}`，行号不入库。新增违规和已消失的旧记录都会报错。
- 修好旧问题后运行 `node scripts/check-copy.mjs --update-baseline` 删除失效记录，再跑 `make copy-check`。只有明确要登记存量问题时才加 `--allow-grow`，提交说明必须写明原因。

### 交互流程

- `src/dev/sessionFlows.test.tsx` 随 `make web-check` 运行。用 Testing Library 操作真实会话组件，核对 `FakeTransport` 收到的消息、投递方式、消息 ID 和卡片决定，也查按钮显隐及回答回执。
- `cd apps/web && npm run test:flows` 用 Chromium 跑 `e2e/flows/`。覆盖手机 402×874、折叠屏 816×616、桌面 1440×900 的启动入口，以及跨宽度切换时的草稿和最终回复。独立服务默认在本机 4321（`FLOWS_PORT` 可换），测试结束后自动停止。
- 浏览器流程走 `e2e/flows/app.html`，以相同的 `MainScreen` 和假数据运行。`window.flow` 用来读启动请求和回合状态，以及让假 agent 在指定时刻发出提问。通过角色、读屏名和显示的消息定位；流程不进 `npm run scan`，也不需要截图基线。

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
  - 启动、每 2 分钟及 `online` 事件时探测额外空间可达性：可达才出现在 `SpaceSwitcher`（H 在根列表标题下，I 在侧栏顶部，仅 1 个空间可见时隐藏），不可达仅在设置中标「现在连不上」。当前额外空间断线先保留缓存显示「连不上 <空间>，显示的是 HH:mm 的缓存」与「重连」，若下一次探测仍断则切回主空间。各空间的草稿、滚动位置、上次停留页和置顶项目完全按空间隔离，移除额外空间只清本机数据。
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

- `wss://<本页的 host>/v1/client`（http 页面是 `ws://`）。`ClientHello`：`platform` `web`，能力 `runtime`（结构化的 `AgentCaps` 和完整队列）、`terminal`（herdr 终端流）、`ledger`（规范项目、任务、账本与 Fire Keeper）、`plugins`（机器插件管理，仅 owner 生效）、`hub_plugins`（Firelink 自己的插件与写工具审批，仅 owner 生效）、`fire_keeper_swap`、`hub_update`、`add_project`（浏览目录与添加项目，仅 owner 且有 `ledger` 时返回）、`remove_project`（从项目列表归档移除项目，仅 owner 且有 `ledger` 时返回）、`trouble`、`headless_move`（将终端会话切到无头运行时，仅 owner 生效）和 `user_leaders`（开始页开用户指挥的 Leader 与 git worktree 及其结束后留删处理，仅 owner 生效），见 `protocol.md` 第 2.4、5.9–5.12、11.13、11.14 节。
- 重连、关闭码、请求等连接、不重发写出去的请求：照 `protocol.md` 第 3.2、3.3 节，`link.ts` 有单测。退避在握手成功 10 秒后才重置（从拨号算的话，握手卡住的连接也会重置）。断线不到 5 秒 `hub.connected` 不变，界面不提示。
- 写出去了、没等到回复的请求可能已经生效：错误是 `MaybeDoneError`，界面照它的原话说（「可能已经发出去了，先看看对话里有没有」），前面不加「没…成」，后面不加「再点一次」（`failureText`，ui-guidelines 5.4、5.7）。发消息打到一半出错（`delivery` 是 `unknown`，拒绝里的、应答里的都算）也是它；这时字不放回输入框（`putBack`），免得像没发出去一样再发一遍。发消息若拒收且带有 `NOT_SUBMITTED` / `NOT_CONFIRMED`，映射到继承自 `MaybeDoneError` 的 `SendUnconfirmedError`（携带 `reason` 与 `draft`），非发消息 RPC（如设置项 `NOT_CONFIRMED`）仍按普通错误提示。
- 会话发出消息后立即在时间线/聊天末尾显示实心用户气泡（不置灰，`model/outgoingMessages.ts`，按会话在内存中最多保留 20 条，支持 `Timeline` 与 `ChatTimeline`），气泡下方保留固定高度 `min-h-ctl-sm` 状态行避免切换状态时画面跳动：前 0.6 秒留白，之后弱对比写「发送中」；返回 `delivery == YES` 时收起文案并在收到对应 `client_msg_id`（或发送后首个未匹配的空白规范化正文 / 附件项）的对话条目或队列 `QueuedList` 条目时就地替换（不双显），若始终未进对话或队列（如 `/compact`、`/model` 等命令），在会话连续处于非工作中状态满 20 秒后自动移除，工作中继续保留；遇到 `SendUnconfirmedError` 时显示警告色「可能没发出去」+「重发」（切换回发送态、生成新 `client_msg_id` 并以首次尝试 id 填 `retry_of`，执行中按钮 `busy` 防连点）+「看终端」（仅在 `terminal.open` 可用时显示）；普通 `MaybeDoneError` 显示「可能已经发出去了，先看看对话里有没有」+「看终端」；两者都不再在输入栏挂重复错误 `Notice`；`delivery == NONE` 或未送出的失败移除本地气泡并恢复旧行为（放回输入框 + `Notice`）；打断把未发送内容恢复进草稿并回到输入栏时同样移除匹配气泡。审阅见 `session/delivery-sending`、`session/delivery-unsure`、`session/delivery-retrying` 和 `session/delivery-maybe`。
- 发消息带 `client_msg_id`（首次及重试每次各换唯一 id，重试通过 `retry_of` 关联首次尝试；同一条输入因 `NONE` 放回再重发沿用 `DraftId`）：输入框、派活框各自一个 `DraftId`（`model/messageId.ts`）。转发、转交卡用自己的 id。跟 Keeper 说（`AskKeeper`）没有这个字段，等 60 秒（同 iOS）。
- 浏览器发不了 WebSocket ping，也看不到 hub 的 ping（浏览器自己回 pong）。所以：
  - 收到任何帧都算活着；安静 20 秒发一个 `GetAttentionRules`（hub 从内存回，任何角色都能发），60 秒什么都没收到就当断了，马上重拨；
  - 页面回到前台（`visibilitychange`）、点断线行的「重连」（读屏「重连 <空间>」）：先发一个，3 秒没有任何帧就重拨，不等退避。
- 页面前后台随 `ClientState{foreground}` 告诉 hub（握手后一次，之后每次变）。不报的话，藏在后台的标签页也算「有人开着会话页」，hub 就扣着手机的推送（`protocol.md` 第 13 节）。
- 桌面入口在网页那一组之外另报 `spaces` 和 `desktop_notify`。桌面主进程通过已验证的空间连接上报系统通知状态、接收通知事件。网页连接只报原有的前后台状态。见 `protocol.md` 第 13.6 节。
- Android 入口在网页能力上另报 `spaces`。原生桥代理当前空间的 socket，`state.foreground` 驱动协议前后台状态与回前台重连。通知深链经过原生切换空间，页面收到路由后打开目标。
- 共用连接报 `hub_update`，owner 从 `Welcome.update` 和 `HubUpdate` 读更新提示（`protocol.md` 第 3.6 节）。

### 8.3 数据怎么来

| 视图 | 从哪来 |
| --- | --- |
| 会话（`SessionView`） | `fleet` 的会话摘要。id 是 `<机器>/<环境>/<会话>`。能力从这个环境的 `AgentInfo.caps`，老 daemon 没有时按 `actions` 推 |
| 环境与按需启动 herdr | `EnvView` 保留原有 `online`（仅 `ONLINE` 且机器在线），另算 `hostState`（`ready` / `starting` / `down`）与 `launchable`（机器在线且为 `ONLINE`，或 `herdr` 环境处于 `HOST_DOWN` / `HOST_STARTING`）。新建会话和添加项目按机器选择：普通 daemon 是一项，WSL 是单独一项（如 `my-mac · WSL`），目标是同一文件系统里 `host_kind == "runtime"` 的环境；插件环境仍单独可选。herdr 只显示状态，不作为客户端启动目标，也不会在缺少运行时时静默回退。机器没有 runtime 时显示「在 `~/.bonfire/config.toml` 的 `[runtime]` 中设置 `enabled = true`，然后重启 bonfire」。Fire Keeper 仍只认在线本地 `runtime` 环境。「本机」环境行里 `HOST_STARTING` 显示「正在启动 herdr…」，`HOST_DOWN` 显示「herdr 未运行」并标为不可从客户端启动。`host_unavailable` 按 `HostProblem` 转为 `HostUnavailableError`（`MISSING`、`TOO_OLD` 含已知或未知版本、`START_FAILED` 并把 `detail` 收进折叠「技术细节」、`AUTOSTART_OFF`、无详情兜底），直接写一句现状加下一步，不加「没开成会话：」或「没恢复成：」前缀；Fire Keeper 换 agent 同步映射 `herdr_missing`、`herdr_too_old`、`herdr_down` |
| 看板（`HubSnapshot.boards`） | 带 `board` 能力且有列的环境才建看板。卡片按 `board_column` 归列，未知列进末尾不可放入的「没分列」。每列待处理的在前，再按更新时间；`groups` 提供分区筛选值。看板会话从首页的 Keeper、Leader、其他会话和新进展列表移出，照常计入待处理。owner、limited 的 `MoveCard` 等插件重报 fleet 才换列 |
| 电脑更新与就绪 | `MachineView` 映射当前和最新 build 及自更新。自更新电脑有 40 分钟的落后宽限期。连接中、在线且有新版的自更新电脑允许 owner 发 `UpdateMachine`，版本等 fleet 推送。就绪清单从 `native` 环境的 `setup` 来，有修法的失败项计入 `setupProblems` |
| Firelink 更新 | owner 的 `HubView.firelinkUpdate` 取 Welcome 或后续事件，build 0 清空，`serverVersion` 提供当前版本。`FIRELINK_UPDATE_COMMAND` 是在服务器上运行的命令 |
| 会话文字草稿 | `SessionSummary.draft` 映成 `SessionView.draft`。`draft.text` 有字才标「草稿」。按设备和空间保存本地编辑时间；停输 1 秒发 `SaveDraft`，发出或删光后立即同步空草稿。正在组字或最近 1 秒有输入时暂缓应用远端草稿，到期后重新比较时间。owner、limited 重连后先合并 fleet 再补发；旧 hub 若回 `unsupported` 则暂停本次连接的同步。附件留在本机 |
| 本机端口 | `namedPorts` 识别回答里的回环端口，按端口去重，最多三个。`canForwardPorts` 要求 owner，且会话环境的 `host_kind` 为空、为 `herdr`，或 `caps` 包含 `tunnel`。平台还须提供 `PortOpenerContext`。实际打开隧道时由 Firelink 检查 daemon 能力 |
| 轮次（`TurnView`） | 订阅了的会话：`SessionSnapshot`、`TurnUpdate`、`SessionItems`、`LiveTail`。有条目时按条目画（同一轮的工具调用按 id 合并，再配结果；插话放在它进来的位置），没有时按 `Turn.steps` 画。快照里缺条目的轮次先按新到旧取最多 6 页；更早的轮次（`TurnsPageRequest`）或超出 6 页的条目在顶部点「加载更早的对话」按需翻页（`loadEarlier`），插入时保持当前滚动位置。不再有人看的会话不画轮次（留着只为续传），免得停在「工作中」 |
| 卡片 | `fleet` 的交互。协议里卡片不带轮次，按它的时间放进它出现时的那一轮（那一轮开始以后、结束 2 秒以内），之后不挪；还在等的找不到那一轮就放最后一轮；答过的放进它之前最近的一轮（一轮的结束是它最后一条条目的时间，对话框可能在那之后、两轮之间才出来），比这里所有轮次都早的不显示，不堆到最后一轮。没订阅的会话没有轮次时，只把还在等的放进一个只装卡片的轮次，首页的卡才找得到。会话自己的卡待处理、又没有求助（求助是队伍的）时，用这张卡当它的求助（同 iOS `Home.userCard`），行上点开就是这张卡。Leader 管着的 Worker 卡片（`handled_by`）只在打开那个 Worker 时出现 |
| 权限卡的文案和范围 | 按工具种类写标题和代码块标签。改文件写「要改文件」，命令写「要运行命令」，其它写「要用 <工具>」和「内容」。运行时卡只给 `allow_*` 对应的范围，空选项只保留拒绝入口。有选项时回答带选项 id，拒绝依次选 `deny_once`、`cancel`、`deny_always`。旧 herdr 卡没有选项时保留「只这一次」和原有的 `grants`、`scopes` 规则。行上只有操作内容可见、支持「只这一次」且可撤回时才可一键允许。完整卡要先选较宽的范围，改不回来的操作先确认（ui-guidelines 6.1、6.4） |
| 模型名与列表 | 只在显示时换：去掉 `/` 前面的服务商（网关、Pi 的），Claude 的 id 照 iOS 写成「Opus 5.5 · 1M」（`modelName`）；请求里照旧用 agent 的 id。完整列表只在用户点开模型胶囊时发 `ListModels`（它会打开电脑上 agent 的选择器，不在打开会话时问）；读取中转圈、出错在菜单里提示并可重试；带 `relaunch` 的模型确认后先结束再带新模型恢复 |
| 改动的行数 | 改文件的工具调用要有结果、没出错才算（等着权限的 Write 还没改） |
| 计划 | 「批准，逐个确认」发送 `default`。会话提供 accept edits（如 `acceptEdits`、`accept-edits`）且计划允许切换时，才提供相应的批准入口。所有批准带具体模式，因为 herdr 上的 Claude 把空模式当成 auto |
| 提问 | 任一选项含 `preview` 时按容器宽度排布（ui-guidelines 8.17）：宽卡片左右分栏显示单块等宽无截断双向滚动预览，窄卡片列表下默认折起单块「看预览」；点选与数字键只选中，由浅色按钮（「就选这个」/「提交回答」/「继续」）提交，并以可选「加备注…」替代「自己写…」（仅文字不能作答，备注随已选项的 `text` 发送）。回答遇 `NOT_CONFIRMED` 时在卡内顶部提示「没答上，去终端看看」并附「看终端」按钮，保留已选项且不自动重发（5.7）。审阅见 `session/question-preview`、`question-preview-expanded`、`question-preview-failed`、`question-preview-multi` |
| 轮次提示 | `compacted` 开轮时也显示压缩结果。手动压缩期间，该次结果合入时间线的本地状态行。`raw:*` 显示为次要色的一行「未识别的事件：<类型>」，有内容时折叠显示原文 |
| 表单卡片 | `FormRequest` 按 `schema_json` 渲染平铺表单字段（字符串含邮箱/网址/日期/密码、数字/整数、布尔、单选 `enum`/`oneOf`、多选数组），本地校验后发 `FormDecision`（`accept` 带 `content_json`，或 `decline`/`cancel`）；不支持的嵌套或超限 schema 失败关闭，只保留拒绝与取消，首页行只打开会话不一键提交 |
| 轮次里的图片和文件 | `Turn.prompt_attachments`、`Turn.interjection_attachments`、`Turn.images`、`Item.image`、`Turn.shared` 映成轮次附件与 `files` 块。字节经同源 `GET /v1/blobs/{id}?session=...` 带 cookie 取（CSP 放行 `img-src 'self' blob:`、`media-src 'self' blob:`）。图片与视频加载前按附件宽高元数据（缺省时用固定缩略图框或 16:9 框）与中性占位底色预留盒尺寸，加载完成或报错重试均不触发布局偏移（`design-system.md` 5.2）；光栅图缩略图点开进 `Lightbox` 预览；常见视频直接内联播放并附下载；其它文件（含 HTML、SVG）只做下载卡片，绝不按 HTML 渲染 |
| 排队、后台任务 | 会话摘要的 `queued`、`background`（含 `summary` 映射，仅在非空且不同于 `description` 时保留；已结束或宿主未运行的会话按 0 个工作中计）。排队消息的 id 是「位置:原文」，撤回、立即发送时带上。撤回把 `QueueActionResult.text` 放回输入框，有草稿时换行追加。时间线控制条只在有工作中的任务时展开（「后台任务 · N 个工作中」），最后一条结束时以「后台任务 · 刚结束」（混合时「N 个工作中，M 个刚结束」）多停 5 秒后平滑收起，指针或焦点在内保持行稳（至多 30 秒）；历史列表收入「检视」（运行中置顶并保留停止按钮，已完成按最近倒序最多 20 条，附可选 `summary`、状态耗时与超额折叠提示），支持 `workflow`/「工作流」和 `schedule`/「定时任务」图标 |
| 项目、添加与移除 | hub 报了 `ledger` 时直接取 `fleet.projects`（`ProjectView`，保留展示用的 `remote`，按 `SessionSummary.project_id` 归组，`project_id` 为空留在「其他会话」；原项目被移除后仍在工作的孤立 `keeper`/`leader` 也归入「其他会话」显示）；旧 hub 按工作区名或目录名兜底分组；同名项目在同一机器组内附目录区分；机器名由组标题显示，不重复放进项目副标题。侧栏和根列表按「机器 → 项目 / 其他会话」分组，Fire Keeper 始终在所有组之上。桌面端本机排最前、默认展开，标题为「本机 · <name>」；其他机器默认收起，标题显示项目数和待处理数。没有本机概念的手机 / Web 按最近活动排序，最近的在线机器默认展开。离线机器排最后并置灰。展开状态按 space 存在 `bonfire.machineGroups.expanded.v1:<spaceId>`；当前打开项目所在的组没有显式选择时自动展开。每组的其他会话收成一行「其他会话」（`layout.md` 12.1），展开状态存在同一处，键是 `solo:<组 key>`，默认收起，打开的会话在里面时自动展开。WSL 单独成组。owner 在 hub 确认 `add_project`、在线且存在报 `"folders"` 的环境时可用 `AddProjectSheet`（默认选本机 runtime；没有 runtime 的机器仍可选中并显示启用说明，不会改用 herdr；`BrowseFolders` 拉取分组建议与子目录、`AddProject` 返回 `Project` 后立即同步快照并切往其 Keeper 页；`not_found`/`forbidden`/`env_offline`/其它错误和超时 `MaybeDoneError` 按统一中文一句提示）。owner 且 hub 报了 `remove_project` 时，在项目行右键/长按 `ContextMenu`（根列表与桌面侧栏保持行内无「⋯」按钮）以及项目页/项目屏「⋯」菜单显示危险操作「移除项目」，点击先弹出 `ConfirmDialog` 确认；发 `RemoveProject` 后立即同步快照，若正在查看该项目页则退回项目列表（桌面切回 Fire Keeper），失败或超时由 `useToast().error` 输出 `failureText("没移除成", e)` 或 `MaybeDoneError("可能已经移除了，看看项目列表")`。L1 协议暂无服务端置顶写接口，前端用 `localStorage`（`bonfire.pinnedProjects.v1`）叠加在 `Project.pinned` 上 |
| 任务、账本 | 任务直接读 `fleet.tasks`，随 `FleetUpdate` 和 `Deleted{kind:"task"}` 实时更新，证据经 `GET /v1/blobs/{id}?session=<leader_session_id>` 复用 `MediaBlock`/`Lightbox`。Git 流水由 daemon 上报，项目页打开时经 `useWatchLedger` 订阅 `ledger/<project_id>` 并拉取 `LedgerPage(20)` 与 `LedgerNotes`（`protocol.md` 第 5.9 节），重连时自动重订并重取；收到 `merged_into` 自动切往目标项目，收到 `refetch` 静默重取不覆盖正在编辑的沉淀草稿 |
| Fire Keeper 与转交 | `SessionRole.FIRE_KEEPER` 映为 `role: "super"`；空态按 `hub.role` 与本机在线 `runtime` 环境（`env.host_kind == "runtime"`，检查 `env.caps` 是否报 `ledger` 决定是否显示必填工作目录）提供「开一个 Fire Keeper」面板，默认选中首个 `claude` 启动配置。`SessionSummary.handoffs` 按 `created_at_ms` 混排进聊天时间线，4 种状态（`draft`/`sending`/`sent`/`failed`）经 `ConfirmHandoff` 确认并按 5.4、5.7 处理 `MaybeDoneError` |
| Fire Keeper 头像 | 读 `fleet.personas["fire_keeper"]` 映成 `HubSnapshot.fireKeeperAvatar`（同源 `/v1/personas/fire_keeper?v=<image_id>`，带 `__Host-bonfire` cookie 取图）。owner 在「管理」页（布局 I「设置」）选图后前端居中裁成正方形并缩放到 512×512、编码至 512 KB 以内（`avatarImage.ts`），经同源 `PUT /v1/personas/fire_keeper` 上传、「恢复默认」发 `DELETE /v1/personas/fire_keeper`（404 视为幂等成功），出错用提示行（5.4、5.10）；非 owner 只看不改（1.11） |
| 模型人设与仓库头像 | `fleet.personas` 的全部模型家族（`claude`、`gpt`、`deepseek`、`gemini`、`kimi`、`qwen`、`glm`、`grok`、`mistral`、`llama`、`minimax`、`doubao`、`other`）映成 `HubSnapshot.personas`（`/v1/personas/{family}?v=<image_id>`），随 `FleetUpdate` 更新和墓碑删除实时刷新；`SessionSummary.repo_avatar` 映成 `SessionView.repoAvatar`（`/v1/blobs/{id}?session=<key>`），项目头像按同项目最新 `updatedAt` 会话选取（同 iOS `Project.face`），在根列表或侧栏的项目行、项目页和会话等相关位置展示 |
| 人设编辑 | `HubView.canEditPersonas` 要求 owner 和同源连接或平台注入的 `personaWriter`。`setPersona`、`deletePersona` 支持全部家族，复用 `avatarImage.ts` 的裁图工具以及现有的 HTTP 接口。Fire Keeper 头像沿用这一组操作 |
| 机器插件（P1b） | 仅 owner 且 hub 确认 `plugins` 能力时在「管理」页显示「插件」入口（布局 H 管理页、布局 I 设置，1.11）。打开后经 `useWatchPlugins` 订阅 `plugins` 主题接收各机 `PluginState`（按 `revision` 丢弃旧快照），支持按机刷新、来源增删与浏览可用插件、两步预览确认安装与权限扩大升级（令牌过期/内容变更触发 `PluginApprovalExpiredError` 并给出「重新预览」，6.6）、类型化配置表单、只写密钥安全输入（`type="password"` + `autocomplete="off"`，发送前后清空内存字节且不记日志，原样展示缺少 TLS 错误，6.5）、带「同时删除数据」选项的破坏性卸载（6.1、6.3）以及分页审计 `PluginAudit` |
| Firelink 插件（P1b2） | owner 且 Welcome 确认 `hub_plugins` 时，选择器第一项是 Firelink（`PluginRequest.hub`，目录键 `@hub`）。前台订阅 `plugin_approvals` 并在（重）连时拉 `HubPluginApprovals`；插件页顶上是待批准卡（完整 JSON 参数，收起时无「批准」，6.7），Web H 的根列表和 Fire Keeper 页、Web I 的主区用提醒行。`HubPluginDecide` 的过期回「已在别的设备上处理」，途中丢回复是 `MaybeDoneError`。审批不进推送 |
| 卡住与中断（§5.10） | 仅当 hub 在 `Welcome.capabilities` 声明 `"trouble"` 时生效（旧 hub 一律隐藏相关按钮与提示）：映出 `SessionSummary.trouble`（`stalled`/`interrupted`、`sinceMs`、`step`、`parentTold`、`nudgedAtMs`、`batchId`、`batchSize`）及 `TaskState.INTERRUPTED`（「中断」，警戒色图标与徽标，在项目任务页活跃任务里排最前）。`parent_told` 的卡住仍算工作中，只在会话行、Worker 展开栏与会话头部显示安静琥珀色「N 分钟没有进展 · 已告诉 Leader/Keeper」，不进「待处理」。卡住仅在 `attention === "waiting"` 且 `!parent_told` 时进「待处理」（包含 step ≥ 2 升级给用户的 Worker；Keeper step 1 自动打断期间 `parent_told=false` 但 `attention` 仍非待答，不进「待处理」），在列表与对应会话/Worker 面板展示实时分钟「N 分钟没有进展」（≥ 60 分钟写「X 小时 Y 分钟没有进展」，每分钟更新）和可选「已自动打断并继续过一次」，以及「打断并继续」（`NudgeSession`）、「结束」（走确认弹窗）与「看终端」（无终端的运行时会话在列表卡片提供「打开会话」）。中断的 `!parent_told` 会话（即使 `ended`；中断 Worker 按 §5.10 保持 `parent_told`）留在活跃「待处理」与项目/其他会话树中：列表里单条中断行写「工作中中断了 · 相对时间」并只放一个浅色「处理」按钮，同批中断有多条仍在「待处理」展示时合并为普通一行「herdr 重启，N 个会话中断了」（副行以「、」列成员名，按实际展出的中断会话计数，仅剩 1 条时退回普通单条中断行）并只放一个浅色「处理」按钮（不再画带实心「全部恢复」的分组盒子）。点「处理」或桌面侧栏溢出批量行都打开共享决定面板（`DecisionSheet`）：普通中断卡左浅色「知道了」（`ResolveTrouble`）、右浅色「恢复会话」（`ResumeSession`）；带中断任务的 Leader 给「放弃」（先确认「放弃这个任务？」调 `ResolveTrouble(id, "failed")`）、「标为完成」（`ResolveTrouble(id, "done")`）与「恢复会话」；同批成员下方另附静默 ghost「都知道了」（跳过带中断任务的 Leader，仅作用于普通中断成员）与「全部恢复」（作用于全批成员），部分失败时面板级出错提示行保持可见。认不出窗格（`HostStatus.PANE_UNVERIFIED`）的会话从首页、待处理、侧栏、桌面托盘/Dock 计数与本机运行列表排除（隐藏态 Fire Keeper 不按已结束处理，行上静默写「在电脑上运行，认不出窗格」且不提供启动；隐藏 Leader 下可见 Worker 的待答直接回落到该 Worker），只在对应电脑页以静默折叠「N 个会话认不出窗格，已隐藏」列出标题与提示（无操作按钮）。会话页在输入栏上方只显示一张提示卡（与列表不重复，中断态隐藏输入栏自带的重复恢复按钮）。操作加内存锁与禁用防连点，出错用现有错误 Toast 或面板内提示行。审阅见 `main/trouble-*`、`machines/hidden-sessions`、`session/trouble-*`、`project/tasks-interrupted` |
| 切到无头（§5.11） | 声明 `"headless_move"` 并在 `Welcome.capabilities` 确认后向 owner 开放可操作入口；映出 `SessionSummary.headless_move`（`targetEnvId`、`offerMethod`、`phase`、`method`、`interrupt`、`problem`、`detail`、`oldRunning`、`replacement`、`handoffUnconfirmed`、`startedAtMs`、`updatedAtMs`、`movedFrom`）。`HeadlessMoveNotice` 位于布局 H/I 会话页与 Worker 页顶栏正下方，展示 Keeper/Leader 中性提示、各阶段进度与步数（`WAITING` 附「中断后切换」「取消」）、`UNKNOWN`、`FAILED`（含 `detail`、旧会话状态与条件性「再试」）及 `SUCCEEDED` 时的「已切到无头 ›」（非 owner 与无能力客户端亦可见）；顶栏「⋯」菜单经 `useSessionMenuActions` 提供「切到无头」并共用 `HeadlessMoveConfirmSheet`；新会话时间线顶部通过 `MovedFromLine` 显示「从终端切过来 ›」；仅在页面可见且阶段实时转为 `SUCCEEDED` 时原地替换路由到 `replacement`（不留旧会话历史）。审阅见 `session/headless-*` |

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
- 添加后立即经 `POST /v1/uploads` 上传。浏览器发 Blob，桌面经本地协议流式上传，Android 经桥把文件按 256 KiB 分块，每块等确认再发下一块。可以移除或重试，切换会话或窗格时保留附件，刷新清空。
- 附件传完才能发送，可以只发附件。确认未送达时留在草稿。忙时仅在 `steer_with_attachments` 开启时可以带附件中途插话，否则发送按钮提示本轮结束后发。

| 拖入的内容和位置 | 结果 |
| --- | --- |
| 桌面，本机会话 | 文件夹插入路径。按住 Alt/⌥ 拖文件，或会话不收该类型，也插入路径。路径有空格就加双引号，插在光标处。文件夹末尾加 `/`，原生 Windows 路径加 `\` |
| 桌面，本机 WSL 会话 | `C:\dir\x` 变成 `/mnt/c/dir/x`。同一发行版的 `\\wsl.localhost\发行版\…` 和 `\\wsl$\发行版\…` 转成 WSL 内的绝对路径 |
| 桌面，远端会话 | 可上传文件。拖入文件夹时提示该电脑用不了本机路径 |
| 浏览器或没有路径桥接的桌面 | 可上传文件。拖入文件夹时提示手动输入路径 |

## 9. 主界面：Web 这边的做法

- 布局 H 的终端按钮打开独立页。布局 I 在该会话区域覆盖对话，侧栏仍可使用。两种布局都保留被覆盖的会话。页面按现有协议订阅 `terminal/<会话>`，用 xterm.js 画原始帧。接管期间才发送按键、粘贴和尺寸。主指针为粗指针时显示触控按键栏；键盘设备在终端里用系统粘贴。Shift+Esc 把焦点从网格移回返回按钮。页面和 WebSocket 继续用同源 CSP。
- 控制权与「回到电脑」依设备角色和环境判断。桌面端确认会话的 Firelink ID 和机器 ID 都与本机 daemon 匹配时，隐藏「回到电脑」，仍可按原有权限「打开终端」。串联会话按来源 ID 匹配。
- Gallery 的 `terminal` 有镜像、接管、被占用、被抢占、流结束五种假数据。同一路径按视口宽度显示布局 H 或 I；在手机或开启触控模拟的浏览器里看接管键栏。

`layout.md` 第 12 节定排法；这里记 Web 怎么做到、用哪些代码。

- 布局 H 用 `RootList`、`ProjectScreen`、`ConversationScreen` 和 `NavStack`。折叠屏在左右栏各走自己的页面栈。布局 I 用 `RepoSidebar` 切项目或会话，`IInspector` 显示当前内容的检视。桌面窄窗和宽窗都由外壳标题栏提供空间切换。
- 布局 H、I 的 Keeper 空态和已结束会话共用贴底的 `StartSmithComposer`。用 `smithMachine` 显示启动电脑，经 `askKeeper` 启动，按空间和项目存草稿。同一项目的启动请求正在发送时不再发第二次，输入框仍可编辑。确认未送达时放回文字，结果不明时沿用第 8.2 节的提示。已结束会话的恢复操作仍在。两种视口可在 `project/no-smith`、`project/smith-ended` 审阅。
- 「待处理」按会话聚合待答，点了进入会话（手机根列表或 `NeedYouList`）。桌面会话用 `PinnedAsk` 把待答卡固定在输入栏上方。转上的 Worker 待答带「去 Worker 里看」等入口。
- 桌面登录请求在首页显示待批卡。客户端显式启用 `HubTransportOptions.announcePairRequests`，且 owner 设备收到 `Welcome.pair_requests` 才显示。审批面板显示设备、系统、来源和核对码，到期停用。Android 入口在空间切换之上用 `usePairRequestRoutes`，把结果交给 `MainScreen.pairRequestRoutes`。`openPairRequest(id)` 用当前空间，`openApproveLink(link)` 按已有空间地址、指纹和 owner 身份定位，再核对 Firelink 返回的四位码。审阅见 `pair-approval/*`。
- 「管理」里的「添加设备」「添加电脑」仅对收到 `invites` 能力的 owner 显示。面板通过 `CreateInvite` 取一次性配对码，复制设备链接或对应系统的安装命令，到期可重新生成。审阅见 `invites/*`。
- 会话菜单按角色和能力显示改名字、静音和归档，无任何菜单项时隐藏「⋯」按钮；「压缩上下文」随 `ContextRing` 弹出详情按能力与空闲状态展示。自定义名字先显示，可恢复 agent 的标题。静音和归档的菜单状态先更新，首页分组随 fleet 确认。审阅见 `session/rename`、`session/context-warning`、`session/context-danger`、`session/context-popover`、`session/composer-text`、`session/composer-stopping`。
- 手动压缩点击即收起浮层。圆环和时间线立即显示「正在压缩上下文…」，输入栏不再重复显示提示。完成时写「已压缩上下文」，前后用量都已知时附「180K → 42K」。明确失败显示原因与「重试」。60 秒无结果时停转并显示「压缩可能还在进行，稍后看上下文用量」，不自动重发，「压缩上下文」可以再按。收到稍晚的结果仍会更新该行。审阅见 `session/compact-ring`、`session/compact-progress`、`session/compact-done`、`session/compact-error` 和 `session/compact-timeout`。
- 「管理 → Agents 规则」仅对当前空间的 owner 显示，要求 Firelink 有 `teams` 能力。设置自动归档和 Worker 转交时限，修改即保存，失败恢复到上次读到的值。审阅见 `agents-rules/ready`。
- 布局 H 的项目和「其他会话」行沿用 `AskPanel`、`useAsks`。纯文字求助只有在没有待答交互时才允许输字，发送前再查一次 `pendingCards` 和当前问题。草稿按问题保存，内容相同的重试复用 `DraftId`，已发未确认按 `MaybeDoneError` 处理（第 8.2 节）。
- 还没有 Fire Keeper 时，hub 报 `ledger`、设备是 owner 且有在线本机 `runtime` 环境才显示「开一个 Fire Keeper」。有已结束的旧会话时可只读查看（`layout.md` 第 12.7 节）。
- 项目页、账本、任务和 Fire Keeper 已按 `layout.md` 第 12.7 节接通真实协议与 dev gallery。
- 布局 H、I 共用 Fire Keeper 的「换 agent」面板与页内进度（`layout.md` 第 12.4 节）。由 `fire_keeper_swap` 能力控制，重连按订阅恢复进度，已发未答时保留查看状态的提示。
- 插件看板与跨端细节（`screens/board/`、`MachinePage.tsx`、`SetupList.tsx`、`FirelinkUpdateSheet.tsx`、`PersonasPage.tsx`、`PortChips.tsx`、`DraftMark.tsx`）：
  - **看板**：根列表、`NeedYouList` / 侧栏（等待中列在「待处理」并计入待答总数，无等待列在「看板」）、电脑页和项目页顶部显示 `「<env>：N 项待处理 ›」` / `「<env>：看板 ›」`；窄屏（`< 600 px`）用 `Tabs` 计数胶囊 + `ShellPager` 左右切列并默认打开首列含待答的列；宽屏（`>= 600 px`）横排 `min-w-66` 横向滚动列并自动将首个含待答/非空列滚入视野，列计数紧跟列标题以防半露出时被裁掉，纵滚列体保留 `pan-x pan-y` 触控滑动且仅细指针启用卡片拖拽；每张卡提供「移到…」菜单，只列 `droppable` 目标列，确认列弹 `ConfirmDialog`，失败显示 `Notice`；布局 H 推入会话，布局 I 宽屏分栏在右侧打开卡片会话；常规首页选择器过滤看板会话但保留等待统计。
  - **更新与电脑就绪**：owner 设备在「管理」看到 `「Firelink 有新版」` 及命令面板（`sudo firelink update`，可复制）；「管理 → 电脑」与 `MachinePage`（含桌面 `LocalPanel`）显示 `「旧版」` 标签、`「更新到 build N」` 按钮及返回提示，并发 `SetupList`（已就绪 / 问题与可复制 `fix` / 未安装；「添加电脑」连上后亦即显示）。
  - **人设头像页**：`ManagePage` 保留 `FireKeeperAvatarCard` 并新增 `「头像」` 子页列全 `PERSONA_FAMILIES` 与自定义模型家族；两者统一按 `hub.hub.canEditPersonas` 决定是否允许选图裁切上传或确认恢复默认。
  - **本机端口按钮**：`PortOpenerContext` 非空且 `transport.canForwardPorts` 允许时，已结束文本回复下方按 `namedPorts` 探测 `:port · 标题`（`null` 显示 `没在运行`），点按打开并重探。
  - **草稿标记**：会话仅存在非空白 `draft.text` 时在根列表、侧栏、会话行及看板卡片显示 `「草稿」`（清空墓碑空串不显示）。
- gallery：`main/words`、`main/no-fire-keeper`、`main/legacy-hub`、`main/custom-avatar`、`main/custom-avatar-non-owner`、`main/avatars-custom`、`main/android-parity`、`main/herdr-down`、`main/herdr-starting`、`main/machine-groups`、`board/*`（`phone`/`wide`/`main`）、`machines/*`（`behind`/`setup-problems`/`joined-setup`/`firelink-update`）、`avatars/*`（`agents`/`project`/`personas-owner`/`personas-readonly`）、`session/port-chips`、`motion/*`（`all`/`reduced`）、`project/*`（`log`/`notes`/`note-conflict`/`tasks`/`sessions`/`rename`/`merge`/`legacy`/`no-smith`/`smith-ended`）、`fire-keeper/*`（`avatar-default`/`avatar-custom`/`avatar-calm`/`avatar-non-owner`/`manage-default`/`manage-custom`/`manage-non-owner`/`handoffs`/`start`/`start-sheet`/`swap-herdr-missing`/`swap-herdr-too-old`/`swap-herdr-down`/`no-runtime`/`non-owner`）、`desktop/*`（含 `local-herdr-down`/`local-herdr-starting`/`machine-groups`/`new-session-no-runtime`）、`plugins/*`（`empty`/`installed`/`preview`/`preview-expired`/`config`/`secrets`/`secret-tls-error`/`non-owner`/`no-cap`）、`spaces/*`（`two-spaces`/`red-dot`/`unreachable-cache`/`single-space`/`manage`/`manage-add`），审阅总览见 `/dev/review`（或静态包 `dist-review/` 的 `#/review`）；互动端到端用例见 `e2e/ledger.spec.ts`、`e2e/f28.spec.ts`、`e2e/avatars.spec.ts`、`e2e/plugins.spec.ts`、`e2e/spaces.spec.ts`、`e2e/open-session.spec.ts`（布局 I 开 Keeper、打开已结束的 Keeper、新建会话）与 `e2e/review-motion.spec.ts`。
