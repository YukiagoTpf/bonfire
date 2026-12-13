<!-- generated, edit design/icons.json -->
# 多端图标

修改[登记表](../design/icons.json)后运行 `node scripts/generate-icons-doc.mjs`，同时生成 Swift 的 `BonfireIcon`。
iOS 用 `BonfireIcon.worker.systemName`，React 从 `src/ui/icons.tsx` 导入。状态和例外见[多端准则](multiplatform.md)。

| 意思 | SF Symbol | lucide | React 导出 | 基本字形 | 状态 | 说明 | ID |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 更多 | ellipsis.circle | Ellipsis | MoreIcon | 是 | ok | — | more |
| 添加、新建会话 | plus | Plus | AddIcon | 否 | ok | — | add |
| 新建任务 | square.and.pencil | SquarePen | NewTaskIcon | 否 | ok | — | newTask |
| 删除、移除 | trash | Trash2 | DeleteIcon | 否 | ok | — | deleteItem |
| 图片 | photo | Image | ImageIcon | 否 | ok | — | image |
| 复制（含恢复命令） | doc.on.doc | Copy | CopyIcon | 否 | ok | — | copy |
| 分享 | square.and.arrow.up | Share | ShareIcon | 否 | ok | — | share |
| 发送 | arrow.up | ArrowUp | SendIcon | 否 | ok | — | send |
| 中断这一轮、停止后台任务 | stop.fill | Square | StopIcon | 否 | ok | 实心方块。 | stop |
| 重试、刷新、重新连接 | arrow.clockwise | RotateCw | RetryIcon | 否 | ok | — | retry |
| 关闭、收起 | xmark | X | CloseIcon | 是 | ok | — | close |
| 标为看过、操作完成反馈 | checkmark | Check | DoneIcon | 否 | ok | — | done |
| 完成任务、Leader、Worker | checkmark.circle | CircleCheck | CompleteIcon | 否 | ok | 已完成折叠行也用这个图标。 | complete |
| 电脑 | desktopcomputer | Monitor | ComputerIcon | 否 | ok | — | computer |
| 项目 | folder | Folder | ProjectIcon | 否 | ok | 头像里也用 folder.fill。 | project |
| 终端、跑命令 | terminal | SquareTerminal | TerminalIcon | 否 | ok | — | terminal |
| 出错、警告 | exclamationmark.triangle.fill | TriangleAlert | AlertIcon | 否 | ok | — | alert |
| 说明 | info.circle | Info | InfoIcon | 否 | ok | — | info |
| 建议回复、技能 | sparkles | Sparkles | SuggestionIcon | 否 | ok | — | suggestion |
| 自动批准模式 | wand.and.stars | WandSparkles | AutoModeIcon | 否 | ok | — | autoMode |
| 头像、换头像 | face.smiling | Smile | FaceIcon | 否 | ok | — | face |
| 改名字 | character.cursor.ibeam | TextCursorInput | RenameIcon | 否 | ok | — | rename |
| 草稿 | pencil | Pencil | DraftIcon | 否 | ok | — | draft |
| 结束运行 | stop.circle | CircleStop | EndSessionIcon、StopTaskIcon | 否 | ok | 会话和后台任务行共用圆圈停止键，后者导出名为 StopTaskIcon。 | endSession |
| 接管终端 | keyboard | — | — | 否 | pending | React 有接管操作，缺对应图标。 | takeTerminal |
| 交还终端 | keyboard.chevron.compact.down | — | — | 否 | pending | React 有交还操作，缺对应图标。 | releaseTerminal |
| Ctrl 锁定 | lock.fill | — | — | 否 | exception | 手机终端按键栏，电脑有实体键盘（第 6 节）。 | ctrlLock |
| 后台任务 | timer | Timer | BackgroundTaskIcon | 否 | ok | — | backgroundTask |
| 定时唤醒 | alarm | AlarmClock | WakeIcon | 否 | ok | — | wake |
| 自动接着做 | arrow.turn.down.right | CornerDownRight | ContinuesIcon | 否 | ok | — | continues |
| 子 agent | person.2 | UsersRound | SubagentIcon | 否 | ok | — | subagent |
| 队伍内部的话 | person.3 | Users | TeamIcon | 否 | ok | — | team |
| 监视任务 | dot.radiowaves.left.and.right | Radio | MonitorTaskIcon | 否 | ok | — | monitorTask |
| 只读模式 | eye | Eye | ReadOnlyIcon | 否 | ok | — | readOnly |
| 置顶项目 | pin | Pin | PinIcon | 否 | ok | — | pin |
| 取消置顶 | pin.slash | PinOff | UnpinIcon | 否 | ok | — | unpin |
| 看改动、改动卡 | plus.forwardslash.minus | Diff | ChangesIcon | 否 | ok | — | changes |
| 检视会话上下文 | sidebar.right | PanelRight | InspectorIcon | 否 | ok | — | inspector |
| 更新 App 或 Firelink | arrow.down.circle | CircleArrowDown | UpdateIcon | 否 | ok | — | update |
| 静音 | bell.slash | BellOff | MuteIcon | 否 | ok | — | mute |
| 取消静音 | bell | Bell | UnmuteIcon | 否 | ok | — | unmute |
| 归档 | archivebox | Archive | ArchiveIcon | 否 | ok | — | archive |
| 取消归档 | tray.and.arrow.up | ArchiveRestore | UnarchiveIcon | 否 | ok | — | unarchive |
| 解散队伍 | person.2.slash | UserX | DisbandIcon | 否 | ok | — | disband |
| 跟 Keeper 说 | bubble.left | MessageCircle | AskKeeperIcon | 否 | ok | 布局 H、I 的任务面板叫「新建任务」。直接交给指定的 Keeper 时写「交给 &lt;项目&gt; Keeper」。 | askKeeper |
| 首页规则 | line.3.horizontal.decrease | ListFilter | HomeRulesIcon | 否 | ok | Web 叫 Agents 规则。 | homeRules |
| 看板 | rectangle.split.3x1 | Columns3 | BoardIcon | 否 | ok | — | board |
| 其他会话 | circle.dashed | CircleDashed | SoloIcon | 否 | ok | 原「独行」。 | otherSessions |
| 切到无头 | — | ArrowRightFromLine | MoveToHeadlessIcon | 否 | pending | iOS 缺对应图标。 | moveToHeadless |
| 把卡片移到别的列 | arrow.right.square | — | — | 否 | pending | React 缺移列图标。 | moveCard |
| 添加电脑 | desktopcomputer.and.arrow.down | MonitorDown | AddComputerIcon | 否 | ok | 旧页面沿用电脑图标。 | addComputer |
| 添加设备、配对二维码 | qrcode | QrCode | PairDeviceIcon | 否 | ok | 旧页面沿用添加图标。 | pairDevice |
| 扫码配对 | qrcode.viewfinder | — | — | 否 | exception | 手机用摄像头扫码，电脑显示二维码（第 6 节）。 | scanPairing |
| 粘贴配对链接 | doc.on.clipboard | — | — | 否 | pending | React 缺粘贴配对链接图标。 | pastePairing |
| 就绪 | checkmark.circle.fill | — | — | 否 | pending | React 缺就绪图标。 | ready |
| 未安装 | minus.circle | — | — | 否 | pending | React 缺未安装图标。 | missing |
| 未就绪 | xmark.circle.fill | — | — | 否 | pending | React 缺未就绪图标。 | notReady |
| 账本、沉淀 | book.closed | BookOpen | LedgerIcon | 否 | ok | — | ledger |
| 流水 | list.bullet.rectangle | ScrollText | LogIcon | 否 | ok | — | log |
| 任务验收清单 | checklist | ListChecks | TaskIcon | 否 | ok | — | task |
| 提交 | point.3.connected.trianglepath.dotted | GitCommitHorizontal | CommitIcon | 否 | ok | — | commit |
| 合并项目 | arrow.triangle.merge | GitMerge | MergeIcon | 否 | ok | — | merge |
| 插件 | puzzlepiece.extension | Puzzle | PluginIcon | 否 | ok | — | plugin |
| 插件密钥 | key | KeyRound | SecretIcon | 否 | ok | — | secret |
| 个人空间 | house | Home | SpaceHomeIcon | 否 | ok | — | spaceHome |
| 公司空间 | building.2 | Building2 | SpaceWorkIcon | 否 | ok | — | spaceWork |
| 空间中转 | — | Route | SpaceRelayIcon | 否 | pending | iOS 现有字形与 git 分支重复，待改用独立字形。 | spaceRelay |
| 代码块自动换行 | — | WrapText | WrapIcon | 否 | pending | iOS 缺换行开关图标。 | wrap |
| git 检出与分支 | arrow.triangle.branch | GitBranch | BranchIcon | 否 | ok | — | branch |
| Worker | hammer | Hammer | WorkerIcon | 否 | ok | — | worker |
| 项目 Keeper | shield | Shield | ProjectKeeperIcon | 否 | ok | — | projectKeeper |
| Fire Keeper | flame | Flame | SuperAgentIcon | 否 | ok | — | fireKeeper |
| 工具调用次数 | wrench.adjustable | Wrench | ToolIcon | 否 | ok | — | tool |
| 用时 | clock | Clock | DurationIcon | 否 | ok | — | duration |
| 查看文件 | doc.text | FileText | ReadFileIcon | 否 | ok | — | readFile |
| 搜索 | magnifyingglass | Search | SearchIcon | 否 | ok | — | search |
| 修改文件 | pencil.line | PencilLine | EditFileIcon | 否 | ok | — | editFile |
| 返回 | chevron.left | ChevronLeft | BackIcon | 是 | ok | — | back |
| 前进 | chevron.right | ChevronRight | ForwardIcon | 是 | ok | — | forward |
| 展开 | chevron.down | ChevronDown | ExpandIcon | 是 | ok | — | expand |
| 折起 | chevron.up | ChevronUp | CollapseIcon | 是 | ok | — | collapse |
| 思考 | — | Brain | ThinkingIcon | 否 | pending | iOS 思考行用转圈，图标待定。 | thinking |
| 网页 | globe | Globe | WebIcon | 否 | ok | — | web |
| 待办 | — | ListTodo | TodoIcon | 否 | pending | iOS 现有字形与任务验收清单重复。 | todo |
| 计划 | list.clipboard | ClipboardList | PlanIcon | 否 | ok | — | plan |
| 提问 | questionmark | CircleHelp | QuestionIcon | 否 | ok | — | question |
| 权限 | — | ShieldQuestion | PermissionIcon | 否 | pending | iOS 现有盾牌已留给项目 Keeper。 | permission |
| 附件 | — | Paperclip | AttachIcon | 否 | pending | iOS 缺独立的附件图标。 | attach |
| 工作流 | — | Workflow | WorkflowIcon | 否 | pending | iOS 缺工作流图标。 | workflow |
| 现在 | — | FlameKindling | NowIcon | 否 | pending | 原火焰已留给 Fire Keeper，iOS 标签图标待定。 | now |
| 插话 | — | MessageSquarePlus | InterjectIcon | 否 | pending | iOS 缺列表插话图标。 | interject |
| 设置 | gearshape | Settings | SettingsIcon | 否 | ok | — | settings |
| Leader | — | Compass | LeaderIcon | 否 | pending | iOS 尚未定 Leader 角色图标。 | leader |
