# Bonfire

用手机和平板查看、指挥你各台电脑上 herdr 里正在跑的 coding agent（Claude Code、Codex、Pi）。
agent 一直是 herdr 窗格里那个普通的交互式进程：手机上看到的是它的镜像和遥控器，回到电脑前，herdr 里还是同一个会话，接着用。
每台电脑上的 daemon 主动连一台常开的 hub，手机连 hub，电脑不用开入站端口。

## 现在能做什么（2026-11-06）

- **电脑**：macOS、Linux、Windows 原生和 WSL。需要 herdr 0.9.2 或更新。
- **agent**：Claude Code、Codex、Pi。Bonfire 启动的、你自己在 herdr 里开的都能接。
- **App**：iOS / iPadOS 用 SwiftUI（iOS 26 起）；Android 用原生外壳和共享的 React 界面，适配折叠屏。
  - 每一轮的过程和回答、实时输出；发消息、图片和文件；回答提问、权限确认、计划审批。
  - 换模型、思考强度、权限模式，压缩；新建、结束、恢复会话；看终端，也能接管。
  - 排队消息的立即发送和撤回、从某一句重来、后台任务、改动页、端口转发（在手机上打开 agent 起的网页）。
  - 草稿跟着人换设备；「回到电脑」把会话交回电脑上的 herdr。
  - 首页列事不列会话：每个项目的 Keeper、等你的、在跑的 Leader 的简报卡；首页规则管自动归档。会话能改名、静音、归档，项目带仓库的头像。
- **agent 队伍**：Keeper 拆事、开 Leader，Leader 开 Worker，都是 herdr 里真的 agent 进程。agent 用 `bonfire team` 指挥下级，你只看 Keeper 和 Leader；在 App 里或用 `bonfire keeper` 跟 Keeper 说话。
- **插件**：本机配置里登记的外部程序，给电脑多报一个环境，比如把别的 agent 平台的对话接进来。可以带看板，在 App 里拖卡片。示例在 `examples/echo-plugin`。
- **装 hub**：服务器上一行装，`firelink setup` 问几个问题：有 Cloudflare 上的域名就直连或走 Cloudflare Tunnel，没有就用 Let's Encrypt 的 IP 证书或自签。发的程序带 ed25519 签名，电脑只装签过名的更新；hub 有新版时 App 里提示。
- **第一次配置**：App 里「添加电脑」给出一行安装命令（下载、配对、装成服务、`bonfire doctor` 自检），电脑的就绪清单显示在 App 里；「添加设备」给出二维码。
- **推送**：Android 走 FCM，iOS 走 APNs，通知上能直接回答。
- **系统集成**：Android 常驻通知、小组件、快捷设置磁贴；iOS 实时活动、小组件。代码做完，模拟器上看过一部分，还没上真机。
- **多个 hub**：App 同时连好几个 hub。内网里的 hub 用自签证书，配对时带指纹。
- **hub 串联**：在外面也能看内网 hub 的电脑，中间可以走 tailcat 隧道。
- **自动更新**：电脑上的 bonfire 从 hub 自己更新；App 也从 hub 更新（Android 装 APK，iOS 装 Ad Hoc 包）。
- **还没做**：Telegram bot（M3）。

进度和日期见 `docs/architecture.md` 第 16 节。

## 组成

| 部分 | 界面和命令里 | 代码里 | 做什么 |
| --- | --- | --- | --- |
| hub | 命令 `firelink`，界面上 Firelink | `cmd/firelink`、`internal/hub` | 跑在常开的服务器上。存会话和对话的副本，算状态，决定推送，转发请求 |
| daemon | `bonfire` | `cmd/bonfire`、`internal/daemon` | 每台电脑一个。跟着本机 herdr，读对话记录和屏幕，替手机打字、按键 |
| App | Bonfire | `apps/apple`、`apps/android` | iPhone、iPad、Android 手机和折叠屏 |
| 配对 | kindle | `internal/pairing`、`internal/hub/invite.go`、`machine_install.go` | `firelink kindle` 或 App 里的「添加电脑」「添加设备」出一次性码，电脑或手机拿它换 token |
| 队伍 | `bonfire team`、`bonfire keeper` | `internal/hub/team*.go`、`internal/daemon/team.go`、`integrations/team` | Keeper、Leader、Worker |
| 插件 | `[[plugins]]` | `internal/daemon/plugins.go`、`examples/echo-plugin` | 给电脑多报一个环境 |
| 换设备 | warp | `handoff.go`（hub、daemon 各一份） | 在别的设备上接着做；电脑上 `bonfire warp` 切到那个会话 |
| hub 串联 | 传火（`firelink link`） | `internal/hub/hublink*.go`、`links.go` | 把另一个 hub 的电脑接进来 |

名字取自魂系列：篝火是存档点和传送点，firelink 是传火祭祀场。这些彩蛋只用在命令名和界面上，代码里用直白的英文。

## 上手

都在 `docs/deploy.md`：

1. 架 hub：Linux 服务器上（root）一行 `curl -fsSL https://github.com/YukiagoTpf/bonfire/releases/latest/download/install.sh | sh`，下载、核对、验签后问几个问题（第 1 节「firelink（hub）」）。公司内网这类网络单独一个 hub：第 6 节「内网里单独一个 hub」。发的程序带签名：第 8 节。
2. 每台电脑装 bonfire：第 2 节「bonfire（每台机器）」。WSL 见第 2.1 节，更新见第 2.3 节，本机配置和安全开关见第 2.4 节。
3. 装 App：第 3 节「Android App」、第 4 节「iPhone 和 iPad App」。手机开着代理的，看第 5 节「手机上的代理」。
4. 在外面看内网 hub 的电脑：第 7 节「hub 串联（传火）」。

开发：Go 1.27。`make test`（带 `-race`）、`make lint`、`make build`（输出到 `bin/`）。协议在 `proto/bonfire/v1/`，改完运行 `make proto`。

## 文档

| 文档 | 写什么 |
| --- | --- |
| [architecture.md](docs/architecture.md) | 整体设计：分层、数据模型、交接规则、推送、多 hub、安全、部署形态、里程碑、已定的决定 |
| [redesign.md](docs/redesign.md) | 重设计（2026-11-24 定方向，还没实现）：agent 不经过终端，常驻的运行时，项目、任务和账本，桌面端和 Web |
| [orchestration.md](docs/orchestration.md) | 编排（2026-12-13 定方向，还没实现）：命令、待办和唤醒，Leader 和 Worker 的关系怎么记、Worker 做完怎么叫醒 Leader |
| [protocol.md](docs/protocol.md) | 协议：客户端、机器、hub 之间的消息，和兼容规则 |
| [deploy.md](docs/deploy.md) | 部署：hub、每台电脑、两个 App、内网 hub、hub 串联 |
| [onboarding.md](docs/onboarding.md) | 新电脑上手：拉代码、接上 hub、手机和桌面端、在外面看公司空间；敏感信息从哪拿 |
| [features.md](docs/features.md) | herdr 和各 agent 的操作逐项对照：手机上做哪些、怎么做、先后顺序 |
| [multiplatform.md](docs/multiplatform.md) | 多端准则：各端必须一样的用词、图标、agent 运行时组件和流程，单一来源和检查门，例外表 |
| [ui-guidelines.md](docs/ui-guidelines.md) | 界面规范：按钮、点按区域、文字、颜色、状态、文案，提交前的检查清单 |
| [ui-polish.md](docs/ui-polish.md) | 界面优化专项，和用户反馈的问题 |
| [ui-research.md](docs/ui-research.md) | 同类产品的界面调研，和由此来的建议 |
| [layout.md](docs/layout.md) | 界面布局重构：现在 / 项目 / 电脑三个标签页，会话的头像，插件的看板，指挥台（已拿掉），Keeper、Leader 和简报 |
| [m0.md](docs/m0.md) | M0：协议、hub、daemon、三种 agent、命令行客户端 |
| [m1.md](docs/m1.md) | M1：Windows 和 WSL、Android App、FCM 推送 |
| [m2.md](docs/m2.md) | M2：iPhone 和 iPad App、APNs 推送 |
| [m4.md](docs/m4.md) | M4：系统集成（常驻通知、实时活动、小组件、磁贴） |

仓库里直接包含的第三方文件见 `THIRD_PARTY_NOTICES.md`。
