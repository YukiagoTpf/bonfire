# Android 外壳

Android 是原生外壳，里面跑 `apps/web` 的同一套 React 界面（`redesign.md` 第 11.1 节）。界面随 APK 打包，不从网上加载代码。外壳的分工照桌面端（`desktop.md` 第 1 节）：连接、凭据、系统功能在原生，页面只拿到固定的几个方法。

## 1. 分层

| 层 | 做什么 |
| --- | --- |
| 原生（Kotlin） | Activity 加载 React 页面，附件和端口预览用独立的 WebView。原生保管凭据（`hubs.enc`），负责连接、媒体、上传和系统集成 |
| 桥 | 一个 `WebMessageListener`，只对本包页面的来源开放。消息是 JSON，二进制用 base64。每个操作单独校验参数 |
| 页面（React） | `android.html` 入口。`HubTransport` 讲协议，界面和 Web、桌面同一份：手机宽度用布局 H，折叠屏展开（816 宽）也是布局 H |

## 2. 留在原生的

| 功能 | 说明 |
| --- | --- |
| 配对和凭据 | 继续用 `hubs.enc`（Android Keystore 的 AES-GCM 密钥加密），格式不变。升级以后原来配对的 hub 照常可用，不用重新配对 |
| 推送（FCM） | 原生拿 token，在页面的连接握手以后插入 `RegisterPush`（第 5 节）。推送设置在页面的设置里改，经桥存到原生 |
| 通知上回答 | 页面的连接在线时插入这条连接；不在线时原生临时连一次（第 5.3 节） |
| 常驻通知、小组件、磁贴 | 数据照旧：连着时来自 fleet（原生旁听页面连接里的 fleet），没连时来自摘要推送 |
| App 内更新 | `Updater` 不变。页面经桥看状态、点「更新」 |
| 扫码 | Google code scanner，经桥返回扫到的文字 |
| 选文件、拍照 | WebView 的文件选择交给系统选择器；`accept` 是图片时可以拍照 |
| 打开文件 | 附件由原生下载。HTML 在独立的原生 WebView 打开；其余用 `FileProvider` 交给别的 App |
| 端口转发 | 主人设备可在独立的原生 WebView 打开电脑上的网页。监听回环地址，隧道走当前页面的连接（第 5.2 节） |
| 人设图 | 原生代主人设备上传和删除（第 6 节） |
| 深链 | `bonfire://kindle`、`approve`、`warp`、`space`、`project`、`home`、`home/needs_you`、`pair-request`，原生解析后发给页面（第 4.3 节 `route`） |
| 返回键、键盘、系统栏、折叠屏、深色 | 第 7 节 |

## 3. 页面怎么加载

- 用 `WebViewAssetLoader`，页面来源固定为 `https://appassets.androidplatform.net`，文件在 APK 的 `assets/web/`。静态资源只认 `/android.html` 和 `/assets/<名字>.<扩展名>`。第 6 节列出的媒体请求由原生代办，其它路径 404。
- CSP 写在 `<meta>` 和响应头里：`default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-src 'none'; worker-src 'none'`。响应头另加 `frame-ancestors 'none'`。
- WebView 设置：开 JS 和 DOM storage；关文件访问、content 访问、`file://` 跨源；禁混合内容；不开多窗口；不给页面任何权限请求（摄像头走文件选择）；关算法深色；只在调试版开远程调试。
- 主框架只加载本来源的 `/android.html`。其它 `http`、`https` 链接交给系统浏览器。共享页面打开新窗口链接时调用 `openExternal`。
- 渲染进程崩了就重建 WebView，从桥的状态恢复，不丢配对。
- 页面的 `localStorage`（草稿、停留页）按空间分开，同 Web。原生移除空间后发布新空间列表，页面清掉被移除空间的本地数据。

## 4. 桥

页面里的 `window.bonfireAndroid` 由 `WebViewCompat.addWebMessageListener` 注入，允许的来源只有第 3 节那一个。页面的 `src/android/bridge.ts` 把它包成和桌面 `DesktopBridge` 相近的方法。

### 4.1 消息

| 方向 | 形状 |
| --- | --- |
| 页面 → 原生，要回复 | `{"t":"req","id":7,"op":"pair","a":{...}}` |
| 原生 → 页面，回复 | `{"t":"res","id":7,"ok":true,"v":...}`，失败是 `{"t":"res","id":7,"ok":false,"err":"<代码>","msg":"<原因>"}` |
| 页面 → 原生，不回复 | `{"t":"cast","op":"send","a":{...}}` |
| 原生 → 页面，事件 | `{"t":"ev","ev":"state","v":...}` |

- 页面挂好监听后先发 `{"t":"cast","op":"hello","a":{"v":1}}`。原生在这之前的事件先存着，之后按顺序发。版本不对时原生只回一个带原生 `bridgeVersion` 的 `state`，页面提示更新 App。
- 二进制（连接的帧、上传的块）用 base64 放在 `b64`。
- 原生拒绝未知的 `op`、多余或缺的参数、超长的字符串（地址 2 KiB、帧 16 MiB、上传块 512 KiB）。

### 4.2 操作

| op | 参数 | 结果 |
| --- | --- | --- |
| `bootstrap` | 无 | `AndroidState`（4.3） |
| `pair` | `{address, code, pin}` 或 `{link}`（`bonfire://kindle?...`） | `{space}`；原生 `POST /v1/pair`（`platform` `android`），只收 owner、limited |
| `scanQr` | 无 | 扫到的文字，取消是 `null` |
| `switchSpace` | `{id}` | 无 |
| `forget` | 无 | 删掉当前空间：先注销推送，再删凭据和缓存 |
| `connect` | `{wire}` | `true` 表示开始拨号；后台挂起时 `false` |
| `send`（cast） | `{wire, b64}` | |
| `disconnect`（cast） | `{wire}` | |
| `uploadStart` | `{query, size, type, name}` | `{upload}`；`query` 是 URL 编码的查询字符串，无前导 `?`，只含 `session` 或 `env`，可带 `name` |
| `uploadChunk` | `{upload, b64}` | 无；页面等到回复再发下一块，这就是限流 |
| `uploadEnd` | `{upload}` | `{status, body}`，`body` 是 hub 的 JSON 回复（≤ 64 KiB） |
| `uploadAbort`（cast） | `{upload}` | |
| `openExternal` | `{url}` | 只收 `http`、`https` |
| `openFile` | `{path, name, type}` | `path` 为 `/v1/blobs/<32 位十六进制>`，可带 `?session=<会话键>` 供 hub 在缓存未命中时回源。HTML 原生预览，其余交给别的 App |
| `portTitle` | `{machine, env, port}` | 探测 `/` 并缓存 60 秒。返回标题，无标题是空字符串，连不上是 `null` |
| `openPort` | `{machine, env, port, path}` | 打开原生端口页。`path` 从单个 `/` 开始；可带查询和片段 |
| `persona` | `{family, method, b64?, type?}` | 仅主人。`PUT` 需 base64 图和图片 MIME 类型，`DELETE` 只传家族和方法。返回 `{status, body}`，`body` 为原样 JSON 文本或空字符串 |
| `settings` | 无 | 推送和常驻通知的设置、通知权限、版本（4.4） |
| `setSetting` | `{key, value}` | 新的设置 |
| `notificationSettings`（cast） | 无 | 打开系统的通知设置 |
| `checkUpdate`、`installUpdate` | 无 | 更新状态 |
| `ready`（cast） | 无 | 首屏画好，去掉启动画面 |
| `backResult`（cast） | `{id, handled}` | 回答 `back` 事件 |

### 4.3 事件

| ev | 内容 |
| --- | --- |
| `state` | `AndroidState`：`spaces`（`id`、`label`、`origin`、`deviceId`、`role`，自签 hub 另有公开的 `pin`；没有 token）、`current`（当前空间对象或 `null`）、`attention`（有待答的空间 id）、`foreground`、`bridgeVersion`、`update`（`state` 为 `none`、`available`、`downloading`、`ready`、`failed`，可带 `build`、`progress`（0–1）、`message`） |
| `route` | `{kind:"session", key}`、`{kind:"project", name}`、`{kind:"home"}`、`{kind:"needs_you"}`、`{kind:"space"}`、`{kind:"pair", link}`、`{kind:"approve", link}`、`{kind:"pair_request", id}`；`key` 是协议里的会话键（`<machine>/<env>/<session>`）。要切空间时原生先切，再发 `route` |
| `wire` | `{id, type:"open"}`、`{id, type:"message", b64}`、`{id, type:"close", code}` |
| `back` | `{id}`。页面关掉最上面的面板、菜单或推入的页，回 `handled: true`；没有可关的回 `false`，原生退到后台 |

配对、切换或移除空间后，原生发送新的 `state`。切空间的深链与通知先发目标空间的 `state`，再发 `route`。会话或项目在首次 fleet 到齐后打开。「需要你」定位到布局 H 根页的待答区。

`AndroidState.features` 可缺省。值 `ports`、`htmlPage`、`persona` 分别表示原生端口桥、HTML 预览、人设图写入已提供。
旧版未列出对应值时，页面视为不支持。主人角色和环境能力单独判断。`bridgeVersion` 仍为 1。

Activity 在首次启动和收到新的 Intent 时处理深链，处理后换成普通启动 Intent。从最近任务恢复或 Activity 重建时跳过旧深链。`kindle` 链接的地址已配对时，直接切到对应空间。

### 4.4 设置

| key | 值 |
| --- | --- |
| `turnDone` | 协议 `TurnDonePush` 的名字 |
| `muteNeedsYou`、`pushAtComputer`、`liveNotification` | 布尔 |
| 只读 | `pushStatus`（一句话）、`notificationsAllowed`、`pushAvailable`、`version`（`{name, build, commit}`） |

改推送设置后，原生在在线的连接上重新插入 `RegisterPush`。
原生登记摘要推送，供其它空间的待答标记和系统界面使用。

## 5. 连接

### 5.1 一个 hub 一条

- hub 对同一台非 Web 设备只留最新的连接（`protocol.md` 第 3.2 节），所以每个 hub 只有一条：页面的 `HubTransport` 讲协议，原生代管 socket。
- 原生拨号照旧：先直连，失败再经中转（`RelayClient`），自签的核对指纹，Android 17 要本地网络权限。`Authorization: Bonfire <token>` 只在原生。
- 只连当前空间时，中转候选来自已配对空间最近一次 fleet 的 `LinkedSpace.relay`。原生发出 CONNECT 验证这条路还能不能走。
- 只连当前空间。别的空间的红点来自摘要推送。
- `ClientHello` 的 `platform` 是 `android`，能力是 Web 那一组加 `spaces`（中转列表）和 `pair_requests`（手机批准桌面登录）。
- 媒体、上传、下载走和这条连接同一条路（直连或中转），同桌面。

### 5.2 原生旁听和插入

- 原生解开收到的帧。`Welcome` 的 hub id 和设备 id 要与当前凭据一致，fleet 的更新喂给常驻通知、小组件和磁贴。页面自己的帧保持原字节。
- 原生请求 id 从 `2^62` 起。带这些 `reply_to` 的帧由原生收下，其它回复照常交给页面。
- 插入握手后的 `RegisterPush`、`UnregisterPush`，通知上回答的 `ResolveInteraction`、读卡片请求和 `TunnelOpen`。
- 原生隧道 id 在同一条连接内递增，前缀是 `android-native:`。页面不能发送带此前缀的隧道帧。
- 原生隧道的 `TunnelData`、`TunnelClose` 事件由原生消化，其他隧道事件照常交给页面。
- 只允许当前空间的主人设备打开隧道。插件环境须声明 `tunnel`，herdr 的能力由 hub 按 daemon 握手校验。
- 原生先尝试同一个回环端口，被占就换随机端口。每个 TCP 连接各开一条隧道，分 32 KiB 传数据，写到本机后回累计 ACK。
- 页面连接断开时监听和本地连接都关掉。端口页可刷新，重连后重新开隧道。
- 端口页用独立 WebView 加载 `http://localhost:<本地端口>/<路径>`。开 JS，无桥、无文件访问；系统返回先回网页历史。

### 5.3 后台

- 只要有一个 `MainActivity` 已启动，外壳就在前台。最后一个停止时才进后台。
- 进后台时页面报 `foreground: false`（`ClientState`），推送接手。60 秒后原生关掉连接，之后 `connect` 回 `false`，直到回到前台。
- 回前台时原生恢复拨号并发 `state`。页面有连接就探测，断了就马上重连。
- 通知上回答：当前空间的连接在线就插入；不在线就临时连一次，答完就关。
- 临时连接握手后报 `foreground: false`。回答提问时，在同一连接上订阅 fleet 读卡片。页面重新拨号等该空间的临时连接结束。

## 6. HTTP 资源

- 图片、视频、头像：页面照旧请求同源的 `/v1/blobs/<id>` 和 `/v1/personas/<family>`。两种路径只收 GET、HEAD。家族名须匹配 `^[a-z0-9_]{1,40}$`。原生带当前空间的 token 代为请求，转 `Range` 等头，按桌面的规矩回类型（只把图片、视频当原样，别的当下载）和 `Content-Security-Policy: sandbox`。上限 512 MiB。别的 `/v1/` 路径 404。
- WebView 响应 API 不支持 304。Firelink 回 304 时，原生保留字节范围，去掉缓存验证头重取一次。媒体和上传代理拒绝重定向。
- 上传：WebView 拦请求时拿不到请求体，所以走桥（4.2 的 `upload*`）。原生边收边转给 `POST /v1/uploads`，上限 500 MiB，空闲 10 分钟超时。换空间或移除空间时中止。
- 人设图写入走桥的 `persona`。原生以当前空间的 token 请求 `/v1/personas/<family>`，跟媒体走同一路由。
  家族名同读取，图最多 512 KiB，回复最多 64 KiB。换空间会中止在途请求。
- 下载和「用别的 App 打开」走 `openFile`。
- `text/html` 或文件名以 `.html` / `.htm` 结尾时，用隔离的 `https://file.bonfire.invalid/` 来源。
  只有主框架能读附件，允许网页脚本、站点子资源和页内锚点。点外链才交给浏览器。
  关闭时清除此站点的数据。页头可分享原文件。

## 7. 系统

- **系统栏和键盘**：WebView 不画到系统栏下面。原生给 WebView 留出状态栏、导航栏和输入法的高度，系统栏用窗口底色（`tray`），图标深浅跟主题。页面里的 `env(safe-area-inset-*)` 因此是 0。输入法弹出时页面变矮，输入框留在键盘上面。
- **返回键**：原生先问页面（`back` 事件），页面没有可关的才退到后台。
- **深色**：跟系统；页面的 `prefers-color-scheme` 和系统一致，切换时不重开页面。
- **折叠屏**：外屏、内屏、半折都只是宽度变化，布局由页面按宽度挑（`layout.md` 第 12 节）。折叠和展开时不重建 Activity（`configChanges`），页面保持状态。
- **推送点开**：通知带 hub 和会话键，原生切到那个空间，再发 `route`。
- **启动画面**：系统启动画面留到页面发 `ready`，最多 3 秒。收到 `ready` 后 Activity 向 Android 报告首屏完成。启动画面、窗口和 WebView 的底色都用当前主题的 `tray`。

## 8. 构建和更新

- 只有 Glance 小组件需要 Compose 编译器和运行时。
- `apps/web` 的 `npm run build:android` 出 `dist-android/`（只有 `android.html` 一个入口）。Gradle 组包时把它拷进 `assets/web/`，不提交。默认构建和 `make release-android` 需要 Node.js/npm，可以用 `-Pbonfire.webDist=<目录>` 指定已经编好的目录。单元测试不需要 Node.js。
- Gradle 把 APK 的 `versionName` 作为 `BONFIRE_VERSION` 传给 Web 构建。页面握手的 `ClientHello.app_version` 用这个值。手动预构建时也要设置同一个值。缺省、空白或 `dev` 会让 Web 构建失败。
- 界面跟着 APK 一起更新，走原来的 App 内更新（`architecture.md` 第 14.3 节）。不从 hub 下载界面。
- `scripts/check-bundle.ts` 也查 `dist-android/`：有 CSP、没有内联脚本、没有开发用的代码和 token。

## 9. 验收

| 项 | 怎么验 |
| --- | --- |
| 配对保留 | 旧版 APK 配对后装新版，直接进主界面 |
| 长会话 | 实时输出的长会话在折叠屏展开时滚动、输入不卡 |
| 键盘 | 输入框不被挡；组字时回车不发送 |
| 返回 | 关面板、退推入页、最后退到后台 |
| 推送 | 点通知进对的会话；通知上回答成功 |
| 小组件、磁贴、常驻通知 | 在线时跟着变，后台时跟着摘要推送 |
| 折叠 | 外屏、内屏、半折，浅色和深色 |
| 安全 | 页面里拿不到 token；外部链接去浏览器；别的来源调不了桥 |
| 发布包 | `make android-smoke` 用 R8 发布配置打包，装进临时 API 37 模拟器验证启动、配对和路由。另验真实会话收发 |

`make android-smoke` 保留发布版的 R8、资源压缩和 WebView 设置。构建沿用已配置的签名密钥，缺省时用 Android 调试密钥签名，并跳过 Firebase 配置。依赖、临时 AVD 和覆盖范围见 [测试文档](testing.md#android-外壳冒烟测试)。

## 10. 当前缺口

React 已提供桌面登录审批。Android 入口启用 `announcePairRequests`，把 `approve`、`pair_request` 路由交给共用的 `usePairRequestRoutes`。带证书指纹的链接需要传入该已配对空间的指纹供核对。
「添加设备」「添加电脑」由 React 共用界面提供。
会话菜单支持改名字、静音、归档和压缩上下文。
「管理 → Agents 规则」可读取和保存当前空间的自动归档和 Worker 转交规则。

| 功能 | 现在 |
| --- | --- |
| 设备配对二维码 | 可以复制链接，页面还不能把它画成二维码 |
