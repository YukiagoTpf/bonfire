# 部署

设计见 `architecture.md` 第 14 节。下面的 `hub.example.com`、`8443`、`my-mac` 都换成自己的。

## 1. firelink（hub）

一台有公网 IP 的 Linux 服务器，1 核 2 GB 内存就够。

### 1.1 准备

- **域名**：一条 A 记录指向服务器。
- **端口**：任选一个空闲端口。443 被占了就用 8443 之类。防火墙放行这个端口。
- **证书**（二选一）：
  - **ACME**（推荐）：用 Cloudflare 的 DNS-01 签 Let's Encrypt 证书，不需要 80、443 端口。要一个 Cloudflare API token，权限是这个域名所在 zone 的「DNS 编辑」。
  - **证书文件**：自己签好放到服务器上。文件变了 hub 会自动重新加载。

### 1.2 安装

在本机交叉编译，传到服务器：

```sh
make build-linux     # bin/linux-amd64/、bin/linux-arm64/
scp bin/linux-amd64/firelink deploy/firelink/firelink.service deploy/firelink/config.example.toml server:/tmp/
```

在服务器上（root）：

```sh
install -m 755 /tmp/firelink /usr/local/bin/firelink
useradd --system --home /var/lib/firelink --shell /usr/sbin/nologin firelink
install -d -m 750 -o root -g firelink /etc/firelink
install -m 640 -o root -g firelink /tmp/config.example.toml /etc/firelink/config.toml
# 编辑 /etc/firelink/config.toml：name、listen、url、tls

# ACME 用的 Cloudflare token，只给 firelink 读
install -m 640 -o root -g firelink /dev/null /etc/firelink/cloudflare-token
# 把 token 写进去（一行），别留在 shell 历史里

install -m 644 /tmp/firelink.service /etc/systemd/system/firelink.service
systemctl daemon-reload
install -d -m 700 -o firelink -g firelink /var/lib/firelink
sudo -u firelink firelink init -config /etc/firelink/config.toml
systemctl enable --now firelink
journalctl -u firelink -f        # 第一次启动会签证书，约 15 秒
curl https://hub.example.com:8443/v1/health   # {"ok":true}
```

### 1.3 推送（可选）

Android 的推送走 FCM，要一个自己的 Firebase 项目。App 也要用同一个项目编译（见 App 的说明）。

1. 在 Firebase 控制台建项目，「项目设置 › 服务账号 › 生成新的私钥」，下载 JSON。
2. 传到服务器，只给 firelink 读：

   ```sh
   install -m 640 -o root -g firelink /tmp/fcm.json /etc/firelink/fcm-service-account.json
   rm /tmp/fcm.json
   ```

3. 在 `config.toml` 里加：

   ```toml
   [push]
   fcm_service_account_file = "/etc/firelink/fcm-service-account.json"
   ```

4. `systemctl restart firelink`，日志里有 `pushes on`。

服务器要能连上 `oauth2.googleapis.com` 和 `fcm.googleapis.com`。

iPhone、iPad 的推送走 APNs，要付费的 Apple 开发者账号，App 也要用这个账号签名：

1. 开发者后台「Certificates, Identifiers & Profiles › Keys」新建一个密钥，勾 Apple Push Notifications service (APNs)，环境选 Sandbox & Production。下载 `AuthKey_<密钥 ID>.p8`，只能下载一次。
2. 传到服务器，只给 firelink 读：

   ```sh
   install -m 640 -o root -g firelink /tmp/AuthKey_ABC123DEFG.p8 /etc/firelink/apns-key.p8
   rm /tmp/AuthKey_ABC123DEFG.p8
   ```

3. 在 `config.toml` 的 `[push]` 里加上密钥 ID 和账号的 Team ID：

   ```toml
   apns_key_file = "/etc/firelink/apns-key.p8"
   apns_key_id = "ABC123DEFG"
   apns_team_id = "TEAM123456"
   ```

4. 重启，日志里有 `pushes on apns_key=…`。一个密钥两种环境都能推：开发版 App 的 token 走 sandbox，Ad Hoc 包走正式环境，App 登记时自己说明。

服务器要能连上 `api.push.apple.com` 和 `api.sandbox.push.apple.com` 的 443 端口。

### 1.4 日常

管理命令都以 `firelink` 用户运行（数据库只有它能读写）：

```sh
alias fl='sudo -u firelink firelink'   # 配置默认读 /etc/firelink/config.toml
fl kindle machine my-mac     # 加机器，打印给那台机器运行的命令
fl kindle device phone       # 加设备（App 扫码，或者命令行客户端）
fl kindle device ipad -limited
fl devices
fl revoke <设备 id>          # 一分钟内断开它的连接
```

- **升级**：替换 `/usr/local/bin/firelink`，`systemctl restart firelink`。
- **备份**：`/var/lib/firelink/hub.db`（SQLite，WAL 模式；停服务后复制，或者用 `sqlite3 .backup`）。证书和 ACME 账号在 `/var/lib/firelink/acme/`，丢了会重新签。

## 2. bonfire（每台机器）

需要 herdr 0.9.2 或更新的版本，以及要接入的 agent（Claude Code 等）。

```sh
make build                              # 或者 make build-linux 后拷过去
bin/bonfire kindle https://hub.example.com:8443 <一次性码>   # 码来自 fl kindle machine
bin/bonfire install
```

`bonfire install` 做三件事：

- 把自己复制到 `~/.bonfire/bin/bonfire`。以后升级就是用新版本再运行一次 `bonfire install`。
- 写后台服务并立即启动：
  - macOS：`~/Library/LaunchAgents/bonfire.daemon.plist`，日志在 `~/.bonfire/daemon.log`。
  - Linux：`~/.config/systemd/user/bonfire.service`，日志用 `journalctl --user -u bonfire`。服务器上要开 linger（`sudo loginctl enable-linger $USER`），否则退出登录后会被停掉。
  - Windows：任务计划程序里的 `Bonfire` 任务，登录时启动，日志在 `%USERPROFILE%\.bonfire\daemon.log`。要在登录了桌面的情况下装；从 SSH 装也行，任务由任务计划程序启动，SSH 断开不影响。
- 当前环境里的 `PATH`、`BONFIRE_HOME`、`HTTPS_PROXY`、`NO_PROXY`、`CLAUDE_CONFIG_DIR` 会写进服务配置（macOS、Linux；Windows 的任务直接用用户的环境变量）。
  - 每次运行都重写：当时没设的变量，服务里也就没了。比如要绕过代理的机器，**每次**手动 `install` 之前都要先设好 `NO_PROXY`。装完会列出写进去的变量名，核对一下。
  - 自动更新只换程序，不重写服务配置。

Windows 的二进制在 Mac 或 Linux 上交叉编译：`make build-windows`，把 `bin/windows-amd64/` 整个拷过去再运行上面两条命令。凭据在 Windows 上用 DPAPI 加密保存。

### 2.1 WSL

WSL 里的 herdr 是同一台机器的另一个环境，由 Windows 上的 daemon 带着，不用单独配对：

```sh
bonfire wsl install Ubuntu      # 在 Windows 上运行；用 bonfire.exe 旁边的 bonfire-linux
bonfire wsl list
```

- 发行版在运行时，30 秒内出现在 App 里；没运行时显示「休眠」，Bonfire 不会去启动它。
- 发行版里不要再单独运行 `bonfire install`。

`bonfire uninstall` 去掉后台服务，配对和设置保留。

**更新**：装好以后，bonfire 从自己连的 hub 上更新自己（`architecture.md` 第 14.2 节）。发布新版：

- 在开发机上 `make dist`，把整个 dist 目录拷到 hub 那台机器上，运行 `sudo -u firelink firelink release <目录>`；
- 或者用 owner 的命令行客户端 `bonfire release dist dist/<版本>`。这要 hub 的配置里写了 `[releases]` 下的 `bonfire_uploads = true`，默认不许（`architecture.md` 第 13.5 节）。

电脑 30 分钟内自己换上；`bonfire update` 马上换。不想自动更新的电脑，在 `~/.bonfire/config.toml` 里写 `auto_update = false`。本地策略（关掉终端接管等）要防住 hub，也得关掉自动更新。

### 2.2 命令行客户端

调试用，也可以在没有 App 时用：

```sh
bonfire kindle -device https://hub.example.com:8443 <一次性码>   # 码来自 fl kindle device
bonfire fleet
bonfire watch <会话>
bonfire                 # 不带参数：列出全部命令
```

## 3. Android App

在 `apps/android/` 里，要 JDK 21 和 Android SDK（`ANDROID_HOME`）：

```sh
cd apps/android
./gradlew assembleDebug        # app/build/outputs/apk/debug/app-debug.apk
./gradlew testDebugUnitTest
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

- **推送**：用自己的 Firebase 项目。在 Firebase 控制台加一个 Android 应用，包名默认是 `app.bonfire`（想换就在 `~/.gradle/gradle.properties` 里写 `bonfire.applicationId=...`），下载 `google-services.json` 放到 `apps/android/app/`（不进仓库）。没有这个文件也能编译和使用，只是收不到推送。hub 这边的配置见第 1.3 节。
- **配对**：在 hub 上运行 `fl kindle device <名字>`，用 App 扫它打印的二维码。

### 3.1 发版：App 自己更新

装过一次以后，新版本经 hub 发到手机上，App 自己检查、下载、安装（`architecture.md` 第 14.3 节）。

准备一次：

1. **签名密钥**：发的版必须一直用同一把密钥签，换了密钥手机上只能卸载重装。用 `keytool` 生成一把（或者沿用已经装在手机上的那把），放在仓库外面，在 `~/.gradle/gradle.properties` 里指过去：

   ```properties
   bonfire.signing.storeFile=/home/me/.config/bonfire/secrets/android-release.keystore
   bonfire.signing.storePassword=...
   bonfire.signing.keyAlias=...
   bonfire.signing.keyPassword=...
   ```

   调试版也用这把签，所以 `adb install` 的调试版和发的版能互相覆盖。
2. **发版的人**：命令行客户端要以 owner 配对（第 2.2 节）。只有 owner 能发版。
3. **手机**：带更新功能的这一版先用 `adb install -r` 装一次。

以后每次：

```sh
git commit ...
make release-android        # 编译最新的提交、压缩、签名，传到 hub
```

- 在单独的 git worktree 里编译（macOS 上在 `~/Library/Caches/bonfire-android/src`），没提交的改动不会带进去。`google-services.json` 从仓库里拷过去。
- 版本号是 git 的提交数，所以每次都要有新的提交；版本名（`versionName`）手动改。
- 更新说明是上一个版本以来的提交标题。
- hub 每个平台留最近 3 个版本，在 `/var/lib/firelink/releases/`。
- 手机上第一次更新时，系统会要求允许 Bonfire「安装未知应用」。
- 有 Google Play 服务的手机，Play Protect 每次都会问要不要扫描这个包：展开「More details」可以直接装。

## 4. iPhone 和 iPad App

在 `apps/apple/` 里，要 Xcode 和 XcodeGen（`m2.md`）。签名设置写在 `Signing.xcconfig`（从 `Signing.example.xcconfig` 复制，不进仓库）：付费开发者账号的 Team ID 和自己的 Bundle ID。

和 Android 一样经过 hub 发版：Ad Hoc 包，一年有效，App 里点「更新」在哪都能装（`architecture.md` 第 14.3 节）。

第一次：

1. Xcode 里登录开发者账号（设置 → Accounts）。
2. 每台 iPhone、iPad 用线连一次 Mac，信任这台电脑，打开开发者模式（设置 → 隐私与安全性 → 开发者模式，会重启），然后 `apps/apple/release.sh register`，把它登记到账号里。Ad Hoc 包只能装在登记过的设备上。
3. 命令行客户端以 owner 配对（第 2.2 节）。

以后每次：

```sh
git commit ...
make release-ios     # 编译最新的提交，导出 Ad Hoc 包，传到 hub；局域网里的设备顺便装上
apps/apple/release.sh publish   # 只传到 hub，设备自己更新
```

- 新登记了设备，要再发一版，新的包才带上它。
- 推送：Xcode 直接装的开发版走苹果的 sandbox，Ad Hoc 包走正式环境，App 登记时自己说明。hub 要配 APNs 密钥（第 1.3 节）。

## 5. 手机上的代理

手机连 hub 是直连还是走代理，取决于代理软件的分流规则。跨境直连可能不稳，建议给 hub 的域名加一条明确的规则（`architecture.md` 第 14.1 节）。

## 6. 内网里单独一个 hub

公司这类网络：hub 放在内网的一台 Linux 服务器上，那个网络里的电脑都连它，数据不出这个网络（`architecture.md` 第 11.1 节）。和第 1 节的区别：

- 不要域名、不要 Cloudflare token，用自签证书（`tls.mode = "self"`），地址可以是内网 IP。
- 配对命令和二维码里带证书指纹（`-pin sha256:…`），daemon 和 App 只认这张证书（`architecture.md` 第 13.1 节）。
- 手机在那个网络里、或者开着那个网络的 VPN 时才连得上。第一版不推送。在外面也要看，就把它串联到个人的 hub 上（第 7 节）。

### 6.1 拿到程序

在开发机上 `make dist`，得到 `dist/<版本>/`：`firelink-linux-amd64`、`bonfire-darwin-arm64`、`bonfire-windows-amd64.exe` 等，还有 `firelink.service`、`config.example.toml` 和 `SHA256SUMS`。传到那个网络里能下载的地方（比如仓库的 Release），下载后用 `shasum -a 256 -c SHA256SUMS` 核对。

### 6.2 hub

```sh
install -m 755 firelink-linux-amd64 /usr/local/bin/firelink
useradd --system --home /var/lib/firelink --shell /usr/sbin/nologin firelink
install -d -m 750 -o root -g firelink /etc/firelink
install -m 640 -o root -g firelink config.example.toml /etc/firelink/config.toml
# 编辑 /etc/firelink/config.toml：
#   name = "work"
#   url  = "https://10.0.0.5:8443"     # 这台服务器的内网地址
#   [tls] 只留 mode = "self"（domains 默认就是 url 里的地址）
install -m 644 firelink.service /etc/systemd/system/firelink.service
systemctl daemon-reload
install -d -m 700 -o firelink -g firelink /var/lib/firelink
sudo -u firelink firelink init -config /etc/firelink/config.toml
systemctl enable --now firelink
journalctl -u firelink | grep pin      # 第一次启动生成证书，日志里有指纹
curl -k https://10.0.0.5:8443/v1/health    # {"ok":true}
```

- 防火墙在内网里放行这个端口。
- `/var/lib/firelink/tls/` 里是证书和私钥。备份它；删了就会换一张新证书，所有电脑和手机都要重新配对。

### 6.3 电脑

在 hub 上 `sudo -u firelink firelink kindle machine <名字>`，拿到的命令已经带了指纹：

```sh
chmod +x bonfire-darwin-arm64
./bonfire-darwin-arm64 kindle -pin sha256:… https://10.0.0.5:8443 <一次性码>
./bonfire-darwin-arm64 install
```

- Linux 一样，用 `bonfire-linux-amd64`；服务器上记得开 linger（第 2 节）。
- Windows：把 `bonfire-windows-amd64.exe` 和 `bonfire-linux-amd64` 放在同一个文件夹，用 `bonfire-windows-amd64.exe` 运行同样的 `kindle`、`install`，不用改名；WSL 再运行 `bonfire-windows-amd64.exe wsl install <发行版>`（第 2.1 节）。
- 一台电脑只连一个 hub（`architecture.md` 第 11.1 节）。家里的电脑继续连家里的 hub。

### 6.4 手机、平板

- 在 hub 上 `sudo -u firelink firelink kindle device <名字>`，用 App 扫二维码。App 会多出一个 hub，首页每台电脑旁边标出它在哪个 hub。
- Android 17 起会先问「附近的设备」权限（连内网地址要它），要允许；iOS 第一次连会问「本地网络」，也要允许。
- 手机上开着别的 VPN 或代理（比如 Clash）时，要让这个内网地址走那个网络的 VPN，或者直连。

### 6.5 更新

电脑上的 bonfire 会自己更新（`architecture.md` 第 14.2 节），只需要更新 hub、再把新的 bonfire 发布到 hub 上：

```sh
# 新版的 dist 目录下载到 hub 那台机器上，核对
sha256sum -c SHA256SUMS
# hub 自己
sudo install -m 755 firelink-linux-amd64 /usr/local/bin/firelink
sudo systemctl restart firelink
# 给电脑们的 bonfire，不用重启 hub
sudo -u firelink firelink release .
```

- 30 分钟内，每台电脑会自己下载、换上新版、重启 daemon。想马上更新，就在那台电脑上运行 `bonfire update`。
- 在 hub 上看每台电脑的版本：`sudo journalctl -u firelink --since "-1h" | grep "machine connected"`。
- 不想让某台电脑自己更新：在它的 `~/.bonfire/config.toml` 里写 `auto_update = false`，这时只能在那台电脑上手动运行 `bonfire update`。
- 新版改了后台服务的配置时，发布说明里会写，要在电脑上再运行一次 `bonfire install`。先设好 `NO_PROXY` 这些环境变量（第 2 节）。
- `firelink release` 会核对 `SHA256SUMS` 里列的每个文件，所以 hub 上要把整个 dist 目录下全，不能只下需要的几个。
- 这个 hub 默认不让手机和别的设备经网络发布 bonfire（`releases.bonfire_uploads` 关着），只能在 hub 本机 `firelink release`，保持这样就好。
- 2026-11-02 以前装的 bonfire 还没有自动更新：要按第 6.3 节手动装一次新版，以后就不用了。


## 7. hub 串联（传火）：在外面也能看内网 hub 的电脑

第 6 节的公司 hub 只在公司网络里连得上。串联以后，个人 VPS 上的 hub（第 1 节，下面叫「汇聚 hub」）把公司 hub（「远端 hub」）的电脑接过来，手机在哪都能看、能操作（`architecture.md` 第 11.2 节）。

先想清楚：

- 汇聚 hub 会存一份串联来的对话记录，它被攻破，这些也就泄露了。只授权需要的电脑，只串联自己运维、或已获对方授权串联的 hub。
- 推送由汇聚 hub 发，远端 hub 不放推送密钥。
- 远端 hub 没有能从外面连到的地址时，走 tailcat（第 7.3 节）；有的话直连（第 7.2 节）。

下面的 `10.0.0.5`、`work`、`my-mac` 都换成自己的。命令在 hub 上用 root 运行。

### 7.1 在远端 hub 上签一个 token

```sh
sudo -u firelink firelink link token work -env my-mac -env my-pc/wsl:Ubuntu -config /etc/firelink/config.toml
```

- `-env` 写电脑的名字或 id（`firelink devices` 里的），整台电脑；`<电脑>/<环境>` 只给一个环境。可以写好几个。
- `-all`：全部电脑，以后配对的也算。`-limited`：只能看、答卡片、发消息，不能新建会话、接管终端、转发端口。
- 打出来的是一个一次性码（10 分钟），和要填进汇聚 hub 配置的 `url`、`pin`。token 本身不打印。
- 以后在这里 `firelink devices` 能看到它（角色 `hublink`，最后一列是它能到哪）；`firelink revoke <设备 id>` 吊销，链路一分钟内断开，汇聚 hub 上的这些电脑随之消失。要改范围就再签一个、吊销旧的。

### 7.2 直连：远端 hub 有能连到的地址

在汇聚 hub 的 `/etc/firelink/config.toml` 末尾加：

```toml
[[links]]
name = "work"
url = "https://work-hub.example.com:8443"
# 远端 hub 是自签证书时（第 6 节）：
pin = "sha256:…"
```

然后：

```sh
sudo -u firelink firelink link add work <一次性码> -config /etc/firelink/config.toml
systemctl restart firelink
sudo -u firelink firelink link list -config /etc/firelink/config.toml   # STATE 是 connected
```

- `link add` 换到 token，存进 `/var/lib/firelink/links/work.token`（只有 firelink 能读）。不打印，也不写进配置。
- App 里，远端的电脑出现在汇聚 hub 下，电脑标题旁标着远端 hub 的名字和一个链接记号。手机同时配对了远端 hub、又在公司网络里时，只显示直连的那份。

### 7.3 tailcat：远端 hub 在内网里

[tailcat](https://github.com/tailscale/tailcat)（BSD-3-Clause）在两台机器之间打一条用户态的 WireGuard 隧道：先经它的 DERP 中继握手，能打洞就直连。不要账号、root、TUN，公司防火墙上也不用开端口，只要远端那台服务器能连外网。两台 hub 机器都装它（Releases 页有 Linux 的静态程序和 deb、rpm），放在 `/usr/local/bin/tailcat`。

**汇聚 hub**：先建一个客户端钥匙，让远端只认它：

```sh
sudo -u firelink -H tailcat genkey --client --key=client-default
# 打出 nodekey:…，下一步要用
```

**远端 hub**：用 firelink 用户存一把固定的服务端钥匙，常驻 `tailcat serve`，把 hub 的端口露进隧道：

```sh
sudo -u firelink -H tailcat genkey --key=default --fixed-region
# 打出 tc… 地址：这就是机密，下一步要用，别贴到聊天里
cat > /etc/systemd/system/firelink-tailcat.service <<'EOF'
[Unit]
Description=tailcat tunnel to firelink
After=network-online.target firelink.service
Wants=network-online.target

[Service]
User=firelink
ExecStart=/usr/local/bin/tailcat serve --allow=nodekey:<汇聚 hub 的 nodekey> 8443
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now firelink-tailcat
```

- `8443` 是远端 hub 的端口，`tailcat serve` 转给本机的这个端口。
- `--allow` 让隧道只接汇聚 hub：地址万一漏了，别人也连不上。

**汇聚 hub**：把 `tc…` 地址存进一个只有 firelink 能读的文件，配置里写 tailcat：

```sh
install -m 640 -o root -g firelink /dev/null /etc/firelink/work.tailcat
# 把地址写进去（一行），别留在 shell 历史里
```

```toml
[[links]]
name = "work"
transport = "tailcat"
tailcat_address_file = "/etc/firelink/work.tailcat"
# 远端 hub 的端口，默认 8443
tailcat_port = 8443
# 远端 hub 的自签证书指纹，第 7.1 节打出来的
pin = "sha256:…"
```

firelink 自己运行 `tailcat forward`，隧道断了会重起。tailcat 要用 netlink 看网络的变化，而 `firelink.service` 只放行了 IPv4、IPv6 和 Unix socket，所以给它加一条：

```sh
systemctl edit firelink
# 写入：
# [Service]
# RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
```

然后和第 7.2 节一样 `sudo -u firelink -H firelink link add work <一次性码>`（它会临时开一条隧道去换 token；`-H` 让 tailcat 找到 firelink 用户的客户端钥匙）、重启 firelink、`firelink link list` 看状态。

- tailcat 只认命令行参数里的地址，汇聚 hub 那台机器上的其他用户用 `ps` 能看到它。那台机器上不要有不信任的用户。
- 不想让 firelink 自己运行 tailcat，也可以像远端那样写一个 systemd 服务常驻 `tailcat forward <地址> 18443:8443`，再按第 7.2 节直连 `url = "https://127.0.0.1:18443"`（带 `pin`）。
- 2026-11-03 只用一个假的 tailcat 测过这条路，真的 tailcat 还没在两台机器之间试过。

### 7.4 日常

| 想做什么 | 在哪 | 命令 |
| --- | --- | --- |
| 看链路连没连上 | 汇聚 hub | `firelink link list`（STATE：connected、offline、dropped、no token、revoked、rejected；ERROR 是最近的错误） |
| 暂时断开，远端电脑从 App 里消失 | 汇聚 hub | `firelink link drop work`，几秒内生效 |
| 恢复 | 汇聚 hub | `firelink link up work` |
| 永久去掉 | 汇聚 hub | 删掉 `[[links]]` 那段、重启 firelink：它的电脑和对话记录一起删掉。再到远端 hub 吊销 token |
| 不再让对方看 | 远端 hub | `firelink revoke <设备 id>` |
| 看链路的连接日志 | 两边 | `journalctl -u firelink | grep -E "linked|hub link|link lost"` |

- 吊销以后，汇聚 hub 不再拿旧 token 重连（STATE 是 revoked）。要恢复，到远端 hub 重新签一个码，在汇聚 hub 上再 `firelink link add`。
- 远端 hub 上的电脑开着自动更新时，汇聚 hub 的 owner 设备长按电脑标题也能「更新到 build N」，换成远端 hub 上发布的那个 build。
