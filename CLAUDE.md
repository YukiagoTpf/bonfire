# Bonfire 仓库约定

Bonfire 让手机、平板和 Telegram 查看和指挥各台电脑上 herdr 里跑着的 coding agent。
设计见 `docs/architecture.md`（整体）和 `docs/protocol.md`（协议）。改动之前先读这两份；改了设计，同一个提交里更新文档。

## 语言

| 内容 | 语言 |
| --- | --- |
| 文档（`docs/`、README） | 中文 |
| 代码注释、标识符、日志、提交信息、PR 描述 | 英文 |
| 界面文案（App、Telegram bot） | 中文为主；agent 自己的叫法（模型名、强度、模式、Token）保留英文，见 `docs/ui-guidelines.md` 第 11 节 |

文档写短句，多用列表和表格，少用长段落。

## 不提交个人信息

这个仓库以后要开源。下面这些一律不进代码、文档、测试数据和提交信息：

- 主机名、机器名、IP 地址、域名、端口以外的网络拓扑；
- 账号、邮箱、token、密钥、证书；
- 带用户名的绝对路径。

需要时都走配置文件或环境变量。示例和测试里用占位值，比如 `hub.example.com`、`my-mac`、`/home/me/project`。
个人和本机环境写在 `*.local.md`（已被 gitignore）。

脱敏检查用的词表本身也是个人信息：
- 词表只放在本机 `~/.config/bonfire/secrets/sanitize-deny`，不进仓库。
- 提交说明、给 agent 的任务说明、命令里都不写表里的词，只写「用本机词表查过」。
- 本机装了 git 钩子（`commit-msg`、`pre-commit`），提交说明或改动里出现表里的词就拒绝提交。不要用 `--no-verify` 绕过。

## 第三方代码

- 只复用 MIT、Apache-2.0 这类宽松许可证的代码。复用时在文件头注明来源和许可证，并登记到 `THIRD_PARTY_NOTICES.md`。
- 没有许可证或许可证不明的项目，只能借鉴想法，不能复制代码。

## 命名

- 魂系彩蛋只用在命令名和界面上：每台机器上的 daemon 叫 `bonfire`，hub 叫 `firelink`，配对叫 kindle，切换设备叫 warp。
- 界面上的 Fire Keeper（用户自己的 agent）、「<项目> Keeper」（项目的 Keeper）、Agents（Keeper 和 Leader 那一页）也只在界面上；代码、字段、协议照旧叫 `keeper`，用户自己的 agent 在协议里还没有角色（`docs/ui-guidelines.md` 11.10）。
- 代码里的包名、类型名用直白的英文：`hub`、`daemon`、`pairing`、`handoff`。

## 界面

- 各端（iOS、Android、桌面、网页）的用词、图标、agent 运行时组件和流程必须一致，按 `docs/multiplatform.md`（多端准则）；只能一端有的写进它的例外表。
- 改界面之前读 `docs/design-system.md`（总纲：设备分工、版式与对齐、颜色和状态、动效、agent 组件、质量门）和 `docs/ui-guidelines.md`（逐条细则），提交说明里写依据的节号或条目号；没写到又容易错的，先补进去再写代码。
- 改 `apps/web` 前读 `docs/web-ui.md` 和 `docs/ui-guidelines.md`；合并前过 `make web-check`。
- 提交前按它第 13 节的清单过一遍，没测到的写清楚。

## 开发

- Go 1.27。`make test`（带 `-race`）、`make lint`（`go vet` + `buf lint`）、`make build`（输出到 `bin/`）。
- 协议定义在 `proto/bonfire/v1/`。改完运行 `make proto`，生成的 Go 代码（`internal/protocol/bonfirev1/`）一起提交。
- 协议只增不改：字段编号不复用，删掉的字段标 `reserved`（`docs/protocol.md` 第 2.3 节）。
- 和 herdr、agent 打交道的代码要有不依赖真实环境的测试：用假的 herdr 服务、录下来并脱敏过的对话记录和屏幕。
- 会发真实信号的代码（holder、runtimeenv、进程管理）：
  - 变异测试，和任何对不是测试自己起的进程发信号的测试，只在 Linux 容器里跑（`docker run --init`，非 root 用户）；本机只跑 `make test`。
  - 发信号的地方自己拒绝 pid ≤ 1，不靠上游的检查：`kill(-1)` 会打到当前用户的所有进程，`kill(0)` 会打到自己所在的进程组。
