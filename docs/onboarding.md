# 新电脑上手：拉代码、接设备、装 App

一台新电脑（比如公司的）从零到能用的清单。细节都在 `deploy.md`，这里只排顺序、写去哪拿东西。

## 0. 不进文档的东西

这份文档不放任何地址、账号、码或指纹，示例都是占位值（`hub.example.com`、`work.example.com`、`<码>`）。

| 要用的东西 | 从哪来 | 有效期 |
| --- | --- | --- |
| 电脑的配对码（含在安装命令里） | App 里「添加电脑」，或 hub 上 `firelink kindle machine <名字>` | 10 分钟，用一次 |
| 手机、平板、桌面的配对链接 / 二维码 | hub 上 `firelink kindle device <名字>`，或 App 里「添加设备」 | 一次 |
| 自签 hub 的证书指纹 | 跟着上面的命令和链接一起给，照抄即可 | 换证书前一直有效 |
| 两个 hub 之间的中转 token | 公司 hub 上 `firelink link token <名字> -relay` | 10 分钟，用一次 |
| 自己的真实地址、机器名 | 写在本机的 `*.local.md`（已被 gitignore） | — |

码都是现用现拿：贴错、泄露了就重新拿一个，旧的过期作废。

## 1. 拉代码（要在这台电脑上开发时才需要）

```sh
git clone git@github.com:<owner>/bonfire.git
cd bonfire
make build        # Go 1.27；输出到 bin/
make test         # 带 -race；会发信号的测试只在 Linux 容器里跑（CLAUDE.md）
make web-check    # Node 24；改 apps/web 时
```

- iOS 要 Xcode 和签名配置（`apps/apple/Signing.xcconfig`，不进仓库，见 `deploy.md` 第 4 节）。
- Android 要 JDK 21 和 Android SDK（`deploy.md` 第 3 节）。
- 只想用、不开发，跳过这一节。

## 2. 这台电脑连哪个 hub

- 一台电脑只连一个 hub（`architecture.md` 第 11.1 节）。公司电脑连公司 hub，家里的电脑连家里的 hub。
- 公司 hub 还没有：照 `deploy.md` 第 6 节在公司内网的 Linux 服务器上装一个（自签证书，不要域名）。

## 3. 接上电脑（daemon）

1. 在手机 App 里（owner 设备，切到要连的那个空间）点「添加电脑」，复制给出的一行命令。也可以在 hub 上 `sudo -u firelink firelink kindle machine <名字>`。
2. 在这台电脑平时用 agent 的终端里贴进去运行：
   - macOS、Linux：`curl … | sh`；
   - Windows：贴进 PowerShell（Windows PowerShell 5.1）。
3. 脚本会下载签过名的 bonfire、核对、配对、装成后台服务，最后跑 `bonfire doctor`。✗ 的项照提示修。

细节和手动装法：`deploy.md` 第 2 节（Windows 和 WSL：第 2.1 节；自签 hub：第 6.3 节）。装好以后 daemon 自己更新，不用再管。

## 4. 手机、平板

- **App 已经装了**（比如个人 iPhone）：再加一个空间就行。在公司 hub 上 `sudo -u firelink firelink kindle device <名字>`，用 App 扫二维码。顶上出现空间切换（`spaces.md` 第 3 节）。
- **新设备还没装 App**：
  - iPhone、iPad：Ad Hoc 包要先把设备登记到开发者账号，见 `deploy.md` 第 4 节；装上以后 App 在 hub 上自己更新。
  - Android：见 `deploy.md` 第 3 节；装上以后同样自己更新。
- 公司内网 hub 第一次连接时：iOS 会问「本地网络」，Android 17 起会问「附近的设备」，都要允许（`deploy.md` 第 6.4 节）。

## 5. 桌面端（macOS、Windows）

- 安装包在 GitHub 的 Release 里（`desktop-<版本>`，测试版）：macOS 是 ZIP（临时签名，第一次打开要右键「打开」），Windows 是安装程序（没签名，SmartScreen 可能要点「仍要运行」）。
- 打开后「添加 Firelink」：填地址和设备码，或粘贴 `bonfire://kindle?…` 链接，或读配对二维码图片（`desktop.md` 第 2 节）。
- 这台电脑上已经装了 daemon 的话，桌面端会认出来，默认进它所在的空间，本机排在最前（`desktop.md` 第 4 节）。

## 6. 在公司网络外也能看公司空间

两个 hub 各配一次（中转），之后手机和桌面端在外面也能连公司空间，个人 hub 看不到内容：`deploy.md` 第 7.4 节、第 9 节。网页端没有中转，连不上公司 hub 时那个空间就不显示。

## 7. 检查

- 电脑：`bonfire doctor` 全绿；App 的「电脑」页里这台电脑在线。
- 手机：切到公司空间，能看到这台电脑和它上面的会话。
- 中转（配了的话）：个人 hub 上 `firelink link list` 的 `STATE` 是 `connected`、`RELAY` 是 `yes`。
