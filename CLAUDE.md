# Bonfire 仓库约定

Bonfire 让手机、平板和 Telegram 查看和指挥各台电脑上 herdr 里跑着的 coding agent。
设计见 `docs/architecture.md`（整体）和 `docs/protocol.md`（协议）。改动之前先读这两份；改了设计，同一个提交里更新文档。

## 语言

| 内容 | 语言 |
| --- | --- |
| 文档（`docs/`、README） | 中文 |
| 代码注释、标识符、日志、提交信息、PR 描述 | 英文 |
| 界面文案（App、Telegram bot） | 中文 |

文档写短句，多用列表和表格，少用长段落。

## 不提交个人信息

这个仓库以后要开源。下面这些一律不进代码、文档、测试数据和提交信息：

- 主机名、机器名、IP 地址、域名、端口以外的网络拓扑；
- 账号、邮箱、token、密钥、证书；
- 带用户名的绝对路径。

需要时都走配置文件或环境变量。示例和测试里用占位值，比如 `hub.example.com`、`my-mac`、`/home/me/project`。
个人和本机环境写在 `*.local.md`（已被 gitignore）。

## 第三方代码

- 只复用 MIT、Apache-2.0 这类宽松许可证的代码。复用时在文件头注明来源和许可证，并登记到 `THIRD_PARTY_NOTICES.md`。
- 没有许可证或许可证不明的项目，只能借鉴想法，不能复制代码。

## 命名

- 魂系彩蛋只用在命令名和界面上：每台机器上的 daemon 叫 `bonfire`，hub 叫 `firelink`，配对叫 kindle，切换设备叫 warp。
- 代码里的包名、类型名用直白的英文：`hub`、`daemon`、`pairing`、`handoff`。
