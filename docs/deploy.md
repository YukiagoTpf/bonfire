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
- 手机在那个网络里、或者开着那个网络的 VPN 时才连得上。第一版不推送。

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

