# Bonfire 桌面端

首发 macOS arm64 和 Windows x64。Linux 后做。桌面是 Electron 和 `apps/web` 的同一套 React 界面。每个 Firelink 是独立空间。Daemon、holder 和 agent 由本机服务管理，关窗口或退出桌面都不停止它们。

0.4.0 支持独立空间、中转、托盘、系统通知和 `bonfire://warp`。桌面先看本机，能检查、启动已识别的 daemon，也能在空白环境首次安装。`bonfire warp` 的命令行接入后续补齐。

## 1. 进程与安全

| 层 | 做什么 |
| --- | --- |
| main | 窗口、托盘、系统通知、凭据、TLS、WebSocket、受限的附件读取和流式上传、安装与更新 |
| preload | 每种操作单独定义参数和结果。配对和账户、连接和消息、附件、拖入文件的路径、系统目录选择器（`pickFolder`）、复制纯文本（`copyText`）、打开外部链接、窗口状态、深链、安装检查。事件监听返回取消函数 |
| renderer | 共享 React 页面、`HubTransport` 状态、草稿、xterm。连接与 HTTP 依赖由桌面入口注入 |

- 打包资源从 `bonfire-app://ui/` 加载。显式开 `contextIsolation`、`sandbox`、`webSecurity`，关 Node、`webview`、子框架 preload。主进程校验 IPC 的窗口、主框架、来源、操作和大小。只暴露固定方法。Token、原始 IPC、任意网络请求、任意文件读取和命令执行无入口。
- 附件经同源 `POST /v1/uploads` 上传。查询只收 `session` 或 `env`，以及可选的 `name`。主进程带窗口所属空间的设备 token 流式转发，最多 500 MiB。切换空间后，隐藏窗口的上传继续。窗口实际关闭、空间被移除或设备凭据被替换时中止。
- 上传请求空闲超时为 10 分钟。Firelink 等目标机器收齐文件后才回复，并按类型限额。见 [协议第 3.4 节](protocol.md#34-http-接口)。
- 桌面页面用 `body: file.stream()`、`duplex: 'half'` 发送，并显式填写 `Content-Type`。Electron 45 直接收到 `Blob` 或 `File` 请求体时，会先在主进程读完再交给协议处理器。
- `bonfireDesktop.pathForFile(file)` 只用于用户拖入的文件或目录。preload 调用 `webUtils.getPathForFile`，只向页面返回路径字符串。输入没有磁盘路径或处理失败时返回空字符串。窗口禁止拖放导航和新开窗口。
- `bonfireDesktop.copyText(text)` 经 `desktop:copy-text` 请求主进程写入系统剪贴板。主进程只接受已登记空间窗口的包内主页面和最多 1 MiB 的 UTF-8 纯文本，等 `clipboard.writeText` 完成才返回 `true`。校验或写入失败返回 `false`。空间会话继续拒绝网页权限检查和申请，让复制按钮只获得写入纯文本所需的能力。[Electron 剪贴板](https://github.com/electron/electron/blob/v45.5.0/docs/api/clipboard.md#clipboardwritetexttext)
- `bonfireDesktop.pickFolder()` 调用主进程 `dialog.showOpenDialog(win, { properties: ['openDirectory'] })`，只向可见当前主窗口提供，取消或旧外壳返回 `undefined`；页面只在添加了项目面板选定本机原生环境（`useLocalMachine()` 匹配的机器且 `envId === "native"`，不含 WSL 或其他电脑）时展示「选择文件夹…」。
- 外部链接交给系统默认浏览器，窗口本身不跳转：
  - 回复、卡片、简报、账本等 Markdown 里的链接，点击时经 `bonfireDesktop.openExternal(url)` 交给主进程。主进程用 `shell.openExternal` 打开，结果为是否已交出；失败时页面提示「无法打开链接」。
  - 其它 `target="_blank"` 链接和 `window.open` 走窗口的新开窗口处理器，按同一规则交出，再拒绝新开窗口。
  - 只交出 `http:`、`https:`（要有主机名，不带用户名和密码，含 `localhost`、`127.0.0.1` 的预览）和 `mailto:`，长度不超过 4096。`file:`、`javascript:`、`data:`、`bonfire-app:` 和其它自定义协议一律拒绝。`bonfire://warp` 只从系统深链进入，见第 5 节。
  - 不认识 `openExternal` 的旧外壳上，链接仍不打开，不会跳转。
- CSP 只加载本包脚本和静态资源，网络由主进程代办。样式沿用 Web 对动态样式的支持。拒绝外部导航、新窗口和权限请求。附件以独立内部资源来源或 blob 显示，限制类型和大小，拒绝同源执行 HTML/SVG。开发代理、gallery 和测试 token 不进包。[Electron 安全清单](https://www.electronjs.org/docs/latest/tutorial/security) · [上下文隔离](https://www.electronjs.org/docs/latest/tutorial/context-isolation) · [进程沙箱](https://www.electronjs.org/docs/latest/tutorial/sandbox) · [本地协议](https://www.electronjs.org/docs/latest/api/protocol)

## 2. 配对与独立空间

- 首选登录请求（`protocol.md` 第 9.8 节）：
  - 本机 daemon 已配对、桌面还没有它所在的空间时，打开就经 daemon 申请。显示「在手机上批准」、四位数和备用二维码。
  - 「添加 Firelink」里填 hub 地址，桌面端直接申请，显示二维码让手机扫。使用自签证书的 Firelink 可以另填指纹。
  - 等批准时一直调 `wait`，拿到 token 后和设备码配对一样保存。过期就重新申请。
  - hub 没有 `pair_requests` 能力时退回下面的设备码。老版本开启网页服务时，申请端点也可能回 405。
- 手输 Firelink 地址和一次性设备码，也可读配对二维码。二维码链接先展示地址和指纹，再确认使用。按原生方式 `POST /v1/pair`，只接受 owner、limited 的返回。支持 `desktop` 校验的 Firelink 在兑换前拒绝机器码和串联码。旧 Firelink 仍可用设备码配对。
- main 用 `safeStorage` 和系统 Keychain / DPAPI 保存每个空间的独立设备 token。解密失败要重新配对。浏览器继续走同源 `HttpOnly` cookie。桌面去掉本机空间只清本机凭据，服务端吊销走 Firelink 的设备管理。[Electron safeStorage](https://www.electronjs.org/docs/latest/api/safe-storage)
- main 握持 WSS，用 `Authorization: Bonfire …`。附件和头像走同一个经过验证的 HTTP 客户端。普通证书走系统信任，无效证书失败。配对给了指纹时，在送出码或 token 前核对叶证书 DER 的 SHA-256。每个 hub 独立验证，拒绝重定向。指纹变化要重新确认配对。
- 配对走直连。每次拨 WSS 先直连。直连握手失败后，从已配对、在线且通过 `LinkedSpace.relay` 列出目标空间的来源里选中转。主进程核对 `Welcome` 的 hub id 并直接从连接读取 fleet。支持 `spaces` 的 Firelink 每次重连都取全量 fleet，补上掉线期间的中转和待答变化。
- 中转先验证来源空间的 TLS，再用其设备凭据发 HTTPS CONNECT，目标用配对地址的 `host:port`。隧道内按目标主机名和指纹（如配置）重新验证 TLS。目标的 WSS、附件和头像走同一条路由，只带目标自己的 token。来源掉线、重新配对或撤回中转时，释放这条路由。已发出的 HTTP 请求不自动重发。见 [协议第 11.7 节](protocol.md#117-hub-串联hub--hub)。
- 用 `hub_id` 保存空间表和当前空间。每个空间各有连接、会话键、草稿和资源缓存。切换只展示所选空间。晚到的事件按空间与连接代数丢弃。各空间使用独立 token，最多各一条连接。无网络仍能打开包内界面并切换空间。
- 沿用 `Transport` 的续传、能力和错误模型。旧 hub 缺能力时逐项隐藏。写出未应答仍是「可能已执行」，同一草稿用同一个 `client_msg_id`。版本、认证和吊销关闭码按 [协议第 3 节](protocol.md#3-客户端连接) 处理。

## 3. 界面与更新

- 新建或恢复会话时，daemon 可以启动 herdr，无需先开终端。客户端按环境的 `HOST_STARTING` 状态显示「正在启动 herdr…」。
- 首发把界面随程序打包。Firelink 的 `[web].dir` 继续服务浏览器。桌面只运行本机资源。
- D3 加 `desktop-ui` 发布目标，沿用 Firelink 的 `latest/package` 和发布保留规则。从所选发布 Firelink 查询。复用现有 Ed25519 发布钥匙和 `SHA256SUMS.sig`。签名覆盖 UI 包内的 build、平台和 preload API 版本。下载后核对签名、大小、哈希和包内元数据。例：hub 把旧包标成高 build，包里的 build 会对不上。
- UI 压缩包解到独立目录。拒绝越界路径、链接、重复路径和超限内容。验证后切到候选，首屏握手成功才记录为可用。失败回到上次可用版，再失败回内置版。记录已接受 build 的上限，恢复本机旧版时也保留上限。缺目标或 API 不兼容继续运行本地版。
- 整包更新支持 macOS arm64 ZIP 和 Windows x64 NSIS。优先用本机 daemon 所在的已配对空间，否则用第一个已配对空间。用设备 token 和已验证的 HTTPS 直连，拒绝重定向。
- 何时检查：

  | 时机 | 节流 |
  | --- | --- |
  | 启动后约 5 秒 | 无 |
  | 每 6 小时 | 无 |
  | 窗口获得焦点、从睡眠唤醒 | 距上次检查不到 10 分钟就跳过 |
  | 更新空间的 fleet 里电脑的最新 build 变大（hub 刚收了新的 dist） | 1 分钟 |

  第四条不加协议字段：`firelink release` 同时发 daemon 和桌面包，`Machine.latest_build` 跟着变。
- 只安装更大的 build。build 是打包时的 Git 提交数，版本名来自桌面 `package.json`。桌面用与 daemon 相同的公钥验 `SHA256SUMS.sig`，再核包的大小、哈希和签名覆盖的 `dist.json`。旧包即使被标成更大 build 也会被拒绝。
- 下载、验签、核对完的包记在 `updates/pending.json`，重启后还在。何时装：

  | 情况 | 做法 |
  | --- | --- |
  | 启动时已有待装的包 | 打开窗口前重核大小、哈希和应用信息（macOS），通过就装并重开；不通过删掉，照常启动 |
  | 用户退出（Cmd+Q、托盘「退出」） | 装好不重开。系统关机或注销时不装，留到下次启动 |
  | 窗口开着 | 标题栏显示「新版本 build N 已就绪 · 重启更新」，窄窗只留「重启更新」。用户点了才装并重开。托盘菜单同样有这一项；窗口可见但不在前台时另发一条系统通知 |
  | 窗口收进托盘或最小化 | 直接装，重开后仍只在托盘 |

  窗口可见时从不自己重启，免得打断正在输入的人。例：用户 1132 时下载了 1301，没点提示就 Cmd+Q；下次打开时先装 1301，再开窗口。
- 每次检查都删掉待装包以外的下载目录。`install.log` 超过约 256 KB 就截断。待装包的 build 不大于当前 build 时直接删掉。
- macOS 应用须在可写的系统或用户 `Applications` 目录里。桌面解包后核对应用 ID、版本和 build，退出后由助手替换，按需要重新打开。助手忽略注销时的挂断信号，两次改名之间不会被打断。替换失败时恢复旧包。Windows 从已安装的位置调用当前用户的 NSIS 安装器静默安装，要重开时加 `--force-run`。
- 检查或校验失败时保留当前版本，记录原因，下次再查。坏包删除。旧 hub 仍可配对，升到支持桌面发版的版本后才提供整包更新。发布步骤见 [部署第 8 节](deploy.md#8-发布签名)。
- 用 `make desktop-update-smoke-mac` 验证整包更新、重启后配对和空间保留，以及坏包拒绝与清理。运行条件和临时目录见 [测试指南](testing.md#macos-桌面整包更新冒烟测试)。

## 4. 本机 daemon 与 CLI

| 首启发现 | 处理 |
| --- | --- |
| 服务和本机 IPC 都可用 | 接入。保持现有服务、版本和配对 |
| 服务已安装、未运行 | 校验服务所指的程序与配置，显示「启动本机服务」。启动不会重启已运行的服务 |
| 有文件、凭据或服务，但状态不明 | 显示查到的原因，保留现有安装 |
| 当前用户全新 | 用户点「安装本机服务」才运行随包的 `bonfire install --fresh`。macOS 新建 LaunchAgent，Windows 注册当前用户的登录任务 |

- `bonfire status --json` 返回状态、`BONFIRE_HOME`、版本和 build、已配对的 `hub_id`、`machine_id`、IPC 可达性及可用的本机 agent 数量。有 HTTPS 配对地址时也返回 `hub_url` 和可选的 `pin`，供旧配对表单预填。返回里没有 token。旧 daemon 可继续用本机 IPC 和已有配对资料识别。自定义 `BONFIRE_HOME` 只探测自己的 IPC；系统服务标签由默认安装占用。
- 安装前再次确认系统服务名和数据目录空闲，排他创建文件。Windows 用 Task Scheduler 的仅创建模式。Mac 只创建并加载新 plist。Windows 随包带 GUI 启动所需的程序、holder 和 WSL 二进制。机器配对单独用 `bonfire kindle`。
- Daemon 自更继续由其已配对的 Firelink 管。更新桌面或关窗口时不动服务。卸载桌面默认留服务。另行确认且能核实服务仍归桌面安装时才调用 `bonfire uninstall`，留配置、凭据、文件和 WSL。

## 5. 桌面行为

- macOS 标题栏用 `hiddenInset`，左侧留给系统红黄绿按钮。Windows 用原生窗口控件覆盖层，底色与标题栏相同，按钮随系统切换浅色和深色。标题栏空白可拖动，切换空间和「本机」可以直接点。
- 启动时优先打开本机 daemon 配对的空间。宽窗和窄窗都在标题栏切换空间。每个空间显示图标和名称，当前空间可显示中转来源，其它空间有待答时加红点。掉线空间的红点来自在线中转来源的 `LinkedSpace.waiting`。切换器里的加号打开「添加 Firelink」，只有一个已配对空间时也能用。
- 标题栏的「本机」带电脑图标。宽窗从右侧打开面板，窄窗从下方打开。原页面留在后面。Esc、点遮罩或右上角关闭图标都会收起面板，焦点回到入口。未配对时关闭「本机」回到原来的登录步骤。本机 daemon 所在空间的本机会话和可用启动环境排在前面。见 [布局 I](layout.md#125-布局-i电脑)。
- 首次登录用居中的表单。填写 Firelink HTTPS 地址后申请，证书指纹收在「高级选项」。申请时转圈，等待时显示二维码、四位数和 5 分钟倒计时。过期或被拒绝时可重新申请。保存已批准的凭据后显示对勾，再打开空间。「用配对码登录」展开设备码表单，旧 Firelink 自动打开该表单。关闭「添加 Firelink」会取消正在等待的登录请求。
- 托盘显示本机 daemon 状态、工作中和等你数量。每个空间单列连接和「N 件要你回答」。离线时用中转来源的数目，两路都断开时标出上次数目。macOS 菜单栏图标旁显示各空间的合计。关窗后继续读本机 IPC。没有 Firelink 连接时，本机数量只含 daemon 进程内环境，WSL 等外部环境等连上再汇总。开机自启在托盘单独可选，首次默认关。关窗或退出桌面不会停止 daemon 或 agent。[托盘](https://www.electronjs.org/docs/latest/api/tray) · [登录项](https://www.electronjs.org/docs/latest/api/app#appsetloginitemsettingssettings-macos-windows)
- 窗口显示时，并行连接已配对空间以发现中转。其他空间的窗口隐藏并报告后台。只有实际显示的会话窗格才报 `MarkSeen`。窗口隐藏、锁屏、切换或终端接管失焦就撤可见状态。最小化、关进托盘、锁屏或休眠时断开各空间连接；macOS 上只隐藏窗口（Cmd+H）不断开，只改前台状态。
- 默认走手机。owner 可在托盘的空间菜单打开「优先桌面通知」。桌面在已握手的连接上报告解锁、就绪和前台状态。窗口可见、未最小化、空间已连接且系统通知可用时才就绪。切到其他应用后，hub 可为本空间的新事件选择桌面。旧 hub 未协商时，桌面仍显示徽标。系统通知报错后，桌面撤回就绪状态。系统通知需在系统设置中允许。
- 投递决定发出前桌面失去连接或就绪状态时，按原规则走手机。桌面通知的标题以空间名开头。点通知打开该空间的会话，回答在会话里完成。直连和中转用同一个协议，重连不补发。见 [协议第 13.6 节](protocol.md#136-桌面通知)。[系统通知](https://www.electronjs.org/docs/latest/api/notification) · [活动状态](https://www.electronjs.org/docs/latest/api/power-monitor)
- `bonfire://warp/<hub>/<machine>/<env>/<session>` 只打开已配对空间的会话。macOS 捕获 `open-url`，Windows 用首个进程参数和 `second-instance`。按单实例处理，校验完整路径和每段。运行时的 `bonfire warp` 由本机 daemon 返回确切会话链接再交系统打开。Herdr 的 `warp` 继续聚焦窗格。[Electron 深链](https://www.electronjs.org/docs/latest/tutorial/launch-app-from-url-in-another-app)
- Windows 安装时给当前用户注册链接。已有同名处理器时保留。卸载只移除仍指向当前安装的链接。
- 宽窗复用布局 I 的项目树、命令面板、会话与检视。窄窗使用布局 H 的根列表和推入导航。保留 xterm 的系统复制粘贴和 Shift+Esc。切空间、离开终端或退后台时先释放终端接管。输入法组字时不把按键当命令。

## 6. 打包、Windows 和验收

- 用 electron-builder。与 Forge 都是 MIT，选它的 macOS DMG/ZIP 和 Windows NSIS。固定版本并在引入时把许可证和实际打入的第三方组件登记到 `THIRD_PARTY_NOTICES.md`。[builder 许可证](https://github.com/electron-userland/electron-builder/blob/master/LICENSE) · [Forge 许可证](https://github.com/electron/forge/blob/main/LICENSE) · [NSIS 配置](https://www.electron.build/docs/nsis/)
- Windows 用当前用户安装。桌面进程名是 `BonfireDesktop.exe`，给 NSIS 安装和升级单独识别。后续 daemon 的登录任务启动 GUI 子系统的 `bonfirew.exe`。终端里仍用 `bonfire.exe`。后台子进程用 `CREATE_NO_WINDOW`，沿用 `020442a` 与 `sysproc.HideWindow`，禁用 `DETACHED_PROCESS`。任务按用户区分并接入该用户原有的 `Bonfire` 任务。WSL 由 daemon 按现有规则管理，桌面照 hub 的环境列表显示。
- macOS 发布用 Developer ID Application 加固运行时签名，再公证和 staple（做法见本节下面）。缺证书的电脑出 ad-hoc 测试包。Windows 有证书时用 Authenticode 并加时间戳。首版可以 unsigned，注明 SmartScreen 可能提示或阻止。Firelink 新目标的发布包也用项目的发布钥匙签名，给公司 Firelink 的包另附在 GitHub prerelease。[Electron 签名](https://www.electronjs.org/docs/latest/tutorial/code-signing) · [Apple 公证](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution) · [SmartScreen](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation)
- `apps/desktop` 放主进程、preload 和打包。桌面入口、共享界面、protobuf、终端和业务状态在 `apps/web`。Node 24 以上用 `make desktop-check` 检查。在 Mac 上用 `make desktop-package-mac` 打 arm64 ZIP，用 `make desktop-package-win` 交叉打包 x64 NSIS。产物在 `apps/desktop/release/`。打包后可用 `make desktop-smoke-mac` 跑双空间测试。开会话的冒烟（布局 I 和 H 下开 Fire Keeper、给没有 Keeper 的项目派活、打开已结束的 Keeper、新建会话、回复里的链接交给系统浏览器）：先打包、在 `.cache/test/firelink` 放 macOS 版 Firelink，再从 `apps/desktop` 跑 `node scripts/smoke-open-session-mac.cjs`。它用 `/tmp` 下的临时 Firelink、daemon 和假 agent，不碰本机在跑的 daemon。
- 验证开始页开 Leader 和结束后保留、删除 worktree 时，沿用上面的打包和 Firelink 准备步骤，从 `apps/desktop` 跑 `node scripts/smoke-start-leader-mac.cjs`。脚本用没有远端的 Git 仓库检查 Leader 默认开启 worktree，截图默认放在 `.cache/test/start-leader-shots/`。
- 验证 macOS 通知时，先交叉编译 `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -c -o apps/desktop/.cache/test/notify-hub ./internal/hub`。把这个测试程序放到 Mac 上相同的相对路径，从 `apps/desktop` 跑 `node scripts/smoke-notify-mac.cjs`。它启动临时 Firelink 和假手机推送器，用打包应用检查系统通知。
- macOS 签名和公证（`apps/desktop/scripts/package.cjs`）：

  | 情况 | 结果 |
  | --- | --- |
  | 登录钥匙串有 Developer ID Application，notarytool 的钥匙串 profile 可用 | 签名、公证、staple，再核对 ZIP（见下） |
  | 有证书，`BONFIRE_MAC_NOTARIZE=0` | 只签名，打警告。下载后 Gatekeeper 照样拦，只给本机测 |
  | 有证书，profile 不在或凭据失败 | 上传前就报错，不出半成品 |
  | 没有证书（CI、别人的电脑） | ad-hoc 测试包，打警告。不开加固运行时：否则库校验拒绝同样 ad-hoc 签名的 Electron 框架，应用起不来。下载后会被说「已损坏」或「无法验证开发者」 |

  - 签名身份和 profile 名不进仓库。`BONFIRE_MAC_SIGN_IDENTITY` 指定身份（名字或 SHA-1，`-` 强制 ad-hoc），默认取钥匙串里第一个 Developer ID Application。`BONFIRE_MAC_NOTARY_PROFILE` 指定 profile，默认 `bonfire-notary`。profile 用 `xcrun notarytool store-credentials` 存进钥匙串。
  - 加固运行时。主程序和 Electron 的 helper 只给 `com.apple.security.cs.allow-jit`（V8 要用）。`Resources/daemon` 里的 bonfire 和 holder 单独签，不给任何 entitlement（`scripts/sign-mac.cjs`）。框架、helper、daemon 都带时间戳签名，公证才收。
  - 公证用 electron-builder 自带的流程（`APPLE_KEYCHAIN_PROFILE`），先 staple 进 `Bonfire.app`，再打 ZIP。ZIP 里的应用离线也能过 Gatekeeper。
  - 打完核对 ZIP 本身：用 `ditto -x -k` 解开（和更新器一样），`codesign --verify --deep --strict`；公证过的还跑 `stapler validate`，加上隔离属性后 `spctl --assess` 要通过。任何一步失败，命令失败。
  - 整包更新时，桌面解开 ZIP 后也跑 `codesign --verify --deep --strict`，签名坏了就不装。解包、暂存、替换都用 `ditto` 和改名，签名和 staple 原样保留。桌面自己写的文件不带隔离属性。
  - 从 ad-hoc 版更新到签名版后，第一次读配对 token 时，macOS 可能问一次能否访问钥匙串里的「Bonfire Safe Storage」：ad-hoc 签名每版都变，Developer ID 签名以后不变。点「始终允许」。
- 可在 `apps/desktop/.cache/runtime/` 放官方 Electron ZIP，打包前会核对固定版本的 SHA-256。[Electron Fuses](https://www.electronjs.org/docs/latest/tutorial/fuses)

| 阶段 | 验收 |
| --- | --- |
| D0 外壳、配对 | 离线能开，两空间分开。临时 Firelink 验证自签、错指纹、HTTP 资源、断线和吊销。Web 构建与 cookie 回归 |
| D1 安装、托盘、通知 | 新装、接入已有 daemon、版本不降级。关窗后 agent 继续。显示、锁屏和手机通知不重复 |
| D2 空间中转与 Windows | 打包应用用两个临时 Firelink 验证直连回落、中转和媒体。重建 arm64 ZIP、x64 安装器。Windows 真机验当前用户安装/卸载、登录、WSL、更新与全链路无黑框 |
| D3 界面更新 | 验签后才激活，坏包和旧签名包拒绝。断电、渲染崩溃、旧 Firelink 和离线可回退 |

待定事项包括 Windows 签名证书的采购方式、Linux 的优先级和公司 Firelink 的默认发布渠道。
