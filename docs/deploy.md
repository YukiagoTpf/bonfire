# 部署

设计见 `architecture.md` 第 14 节。下面的 `hub.example.com`、`8443`、`my-mac` 都换成自己的。

## 1. firelink（hub）

一台 Linux 服务器（systemd，amd64 或 arm64），1 核 2 GB 内存就够。从外面连要有公网 IP，没有的话用 Cloudflare Tunnel（第 1.2 节）。

### 1.1 一行装

服务器上用 root 运行：

```sh
curl -fsSL https://github.com/YukiagoTpf/bonfire/releases/latest/download/install.sh | sh
```

- 脚本下载最新的发布：hub 的程序，以及给各平台电脑的 bonfire 和 holder。核对 sha256、验签（第 8 节）以后把程序装到 `/usr/local/bin/firelink`，再运行 `firelink setup`。
- `firelink setup` 问几个问题（第 1.2 节），然后建用户和目录、写配置、发布 bonfire 和 holder、启动 hub，最后在终端里打出手机配对的二维码。App 扫码后会带你添加第一台电脑（第 2 节）。
- 已经装过的机器再运行这一行：换新程序、发布新的 bonfire 和 holder、重启，不再问问题。
- 手动一步步装（自己编译、不用脚本）见文件末尾的「附录：手动装 hub」。

先准备好：

- **有域名**：域名要托管在 Cloudflare，再建一个 API token（下面）。
- **防火墙**：直连时放行 hub 的端口（默认 8443）；用 IP 证书时 80 或 443 也要能从外面连到。云厂商的安全组也要放行。用 Tunnel 不用开入站端口。

**建 Cloudflare API token**：

1. Cloudflare 后台：右上角头像 › My Profile › API Tokens › Create Token。
2. 模板选「Edit zone DNS」，它带着 `Zone · DNS · Edit`。
3. 要用 Tunnel：Permissions 里「+ Add more」，加一行 `Account · Cloudflare Tunnel · Edit`。
4. Zone Resources：Include › Specific zone › 选 hub 用的域名。加了 Tunnel 权限的，Account Resources 选这个域名所在的账号。
5. Continue to summary › Create Token，复制。token 只显示这一次。

| 用法 | 要的权限 | token 留不留在服务器上 |
| --- | --- | --- |
| 直连（默认） | `Zone · DNS · Edit` | 留：`/etc/firelink/cloudflare-token`（640，root:firelink），hub 续证书要用。别给它别的权限 |
| Cloudflare Tunnel | `Zone · DNS · Edit` 和 `Account · Cloudflare Tunnel · Edit` | 不留：`setup` 用完就丢。之后可以在后台删掉这个 token，以后重新配置时再建一个 |

- 权限不够、token 不对，`setup` 会说缺哪一项、为什么不认。
- 在 `setup` 里贴 token 时不回显。不想手贴就写进一个文件，用 `-cloudflare-token-file`，或者设环境变量 `CLOUDFLARE_API_TOKEN`。

### 1.2 `firelink setup` 问什么、做什么

问题按顺序，方括号里是默认值，直接回车就用它。每个问题都有对应的参数；加 `-y` 就一个都不问，取参数和默认值（适合脚本）。

| 问题 | 什么时候问 | 默认 | 参数 |
| --- | --- | --- | --- |
| `Keep it or set it up anew?` | 配置已经在了 | 保持：只发布、重启 | `-reconfigure` 重新配置 |
| `Hub name, shown in the apps` | 都问 | 机器名 | `-name` |
| `Is there a domain on Cloudflare for this hub?` | 都问 | 否；给了 token 时是 | `-access direct\|tunnel` 答是，`-access ip\|lan` 答否 |
| `Cloudflare API token (not shown)` | 有域名 | 无，错了能再输两次 | `-cloudflare-token-file`、`CLOUDFLARE_API_TOKEN` |
| `Which domain?` | token 能管好几个域名 | 第一个 | `-zone` |
| `Name for the hub in example.com` | 有域名 | `bonfire`，`@` 是域名本身 | `-subdomain` |
| `How do apps reach bonfire.example.com?` | 有域名 | 1：直连 | `-access direct\|tunnel` |
| `Use it only inside a local network?` | 没域名 | 否 | `-access lan` |
| `Address computers and phones reach this server at` | 只在局域网 | 本机的内网地址 | `-ip` |
| `Port for the hub` | 除了 Tunnel | 8443；重新配置时是原来的 | `-port` |

- 公网 IPv4 自己查（`https://1.1.1.1/cdn-cgi/trace`，`-ip-url` 能换），查不到才问；`-ip` 直接给。
- 端口被别的程序占着会再问一次（`-y` 时报错）。
- 别的参数：`-dist <目录>`（`install.sh` 给的；用里面的 unit 和配置样例，发布里面的 bonfire）、`-device <名字>`（第一台设备的名字，默认 `phone`）、`-replace-dns`（见下面）、`-email`（Let's Encrypt 的联系地址）、`-acme-ca`（换 ACME 服务，比如试用时的 Let's Encrypt staging）。`firelink setup -h` 列出全部。

**四种结果**：

| 选的 | `setup` 做的 | 配置里 |
| --- | --- | --- |
| 有域名，直连 | 查公网 IPv4；建 A 记录 `bonfire.example.com` → 这个 IP（不开 Cloudflare 代理），有就改；存 token | `url = "https://bonfire.example.com:8443"`，`tls.mode = "acme"`（DNS-01）。要放行端口 |
| 有域名，Tunnel | 用 API 建 tunnel `firelink-bonfire-example-com`（已经有就用它）；路由 `bonfire.example.com` → `http://127.0.0.1:8443`，最后一条 404；CNAME 指到 tunnel（开代理）；装 cloudflared；装成服务 `firelink-tunnel` | `url = "https://bonfire.example.com"`，`listen = "127.0.0.1:8443"`，`tls.mode = "proxy"`。不用开入站端口 |
| 没域名，公网 | 查公网 IP。80 或 443 空着（hub 自己用 443 时只看 80）就以 root 向 Let's Encrypt 试签一张 IP 证书，最多等 2 分钟 | 签下来：`tls.mode = "acme"`、`domains = ["203.0.113.7"]`、`challenge`、`profile = "shortlived"`。签不下来或 80、443 都被占：自动用自签（`tls.mode = "self"`），说原因 |
| 没域名，局域网 | 不碰网络 | `url = "https://10.0.0.5:8443"`，`tls.mode = "self"` |

- **IP 证书**：6 天有效，hub 大约 3 天续一次，每次都要用 80（或 443）一小会儿，所以这个端口要一直能从外面连到。`setup` 给 hub 加了绑低端口的权限：`/etc/systemd/system/firelink.service.d/setup-bind.conf`。hub 用 1024 以下的端口时也加这个。详见第 1.5 节。
- **自签**：配对的码和二维码里带证书指纹，App 只认这张证书。iPhone 上 App 里的更新可能用不了（第 1.5 节），`setup` 会提醒。
- **cloudflared**：Debian、Ubuntu 用 Cloudflare 的 apt 源（`pkg.cloudflare.com`，跟着 `apt upgrade` 更新）；别的系统从 cloudflared 的 GitHub Release 下载单个程序到 `/usr/local/bin/cloudflared`，不会自己更新，重跑 `setup` 或手动换。
  - GitHub 下载的这个只靠 HTTPS：`setup` 不核校验和、不验签。cloudflared 的 Release 没有单独的校验和文件，各文件的 SHA256 写在 Release 页面的正文里，想核对就手动比 `sha256sum /usr/local/bin/cloudflared`。apt 源的由 apt 用 Cloudflare 的签名钥匙验。
  - 要 cloudflared 2025.4.0 以后的版本：tunnel 的 token 存在 `/etc/firelink/tunnel-token`（600，只有 root 能读），由 systemd 作为 credential 交给 cloudflared（`LoadCredential=`、`--token-file %d/tunnel-token`），不出现在命令行和 unit 文件里。
  - 要 systemd 248 以后的版本（`%d` 从 248 起才有）：Debian 12、Ubuntu 22.04 起都够，Debian 11、Ubuntu 20.04 不够。不够时 `setup` 在建任何东西之前报错，直连、IP 证书、局域网照常能用。
- **DNS 记录冲突**：这个名字上已经有别的记录挡着（比如从直连改成 Tunnel 时原来的 A 记录、反过来的 CNAME），`setup` 先问要不要换掉，默认不换；`-y` 时要加 `-replace-dns` 才换。同一个名字上有两条 A 记录时不动，让你自己删。

问完以后：

1. 写 `/etc/firelink/config.toml`（640，root:firelink）。第一次从 `config.example.toml` 改，只动 `name`、`listen`、`url` 和 `[tls]`，别的注释都在。重新配置时推送、串联这些设置照旧，原来的存成 `config.toml.old`。
2. 清掉上一次留下、这一次用不着的：直连的 token 文件、`firelink-tunnel` 服务、绑低端口的 drop-in。Cloudflare 上的 tunnel 不删，`setup` 提醒你去后台删。
3. 以 firelink 用户 `firelink init`、`firelink release <dist>`（有 `-dist` 时）。发布失败（比如没签名）不中断 `setup`，只提醒：hub 照样能用，电脑的一键装要等发布成功。
4. `systemctl daemon-reload`、`enable firelink`、`restart firelink`。
5. 在本机连 hub 的 `/v1/health`（自签的按指纹连）：一般 30 秒内，第一次签证书最多等 3 分钟。起不来就打出最后 30 行日志、退出。再从外面的地址试一次，连不上只提醒（多半是防火墙、安全组）。
6. 打第一台设备的配对二维码（`firelink kindle device phone`），10 分钟内有效。过期了用 `fl kindle device phone`（第 1.4 节）再要一个。

- 再运行 `firelink setup`：问「保持」还是「重新配置」，默认保持，只发布、重启，不打二维码。要换方式（比如直连换 Tunnel）就选重新配置。
- 无人值守：一行装后面加 `sh -s --`，参数传给 `setup`；没有终端时（比如脚本里）必须带 `-y`。

```sh
curl -fsSL https://github.com/YukiagoTpf/bonfire/releases/latest/download/install.sh | sh -s -- -y -access direct -zone example.com -cloudflare-token-file /root/cf-token
curl -fsSL https://github.com/YukiagoTpf/bonfire/releases/latest/download/install.sh | sh -s -- -y -access lan -ip 10.0.0.5
sudo firelink setup -y -reconfigure -access ip    # 装好以后单独运行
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

配了 FCM，hub 也给 Android 的常驻通知、小组件、快捷设置磁贴发摘要推送（`protocol.md` 第 13.4 节、`m4.md`），不用另外配：握手时报 `summary_push`，App 要了才发。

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

同一个 `.p8` 密钥也推 iPhone 锁屏和灵动岛上的实时活动（APNs 的 `liveactivity` 推送，topic 是 `<Bundle ID>.push-type.liveactivity`，`protocol.md` 第 13.5 节）。不用另建密钥、不用另外配：hub 配了 APNs 就在握手时报 `live_activity`，App 把实时活动交给它。

### 1.4 日常

管理命令都以 `firelink` 用户运行（数据库只有它能读写）：

```sh
alias fl='sudo -u firelink firelink'   # 配置默认读 /etc/firelink/config.toml
fl kindle machine my-mac     # 加机器，打印给那台机器运行的命令
fl kindle device phone       # 加设备（App 扫码，或者命令行客户端）
fl kindle device ipad -limited
fl devices
fl revoke <设备 id>          # 一分钟内断开它的连接
fl release <dist 目录>       # 发布 bonfire 和 holder，电脑自己更新（第 2.3 节）
fl link list                 # hub 串联（第 7 节）
fl                           # 不带参数：列出全部命令
```

- owner 设备在 App 的「电脑」页也能「添加电脑」「添加设备」（可选受限），给出同样的码和命令。这要配置里写了 `url`；每台设备 10 分钟内最多要 20 个码。
- 配对出来的设备默认是 owner。`-limited` 的只能看、回答卡片、发消息；不能新建和结束会话、接管终端、转发端口、「回到电脑」、更新电脑、发版。
- **升级**：`sudo firelink update`（以 root 运行）。
  - 它下载最新的发布（这个架构的 firelink 和整个 dist），核对签名（第 8 节）和 SHA-256，用新的 firelink 发布 dist 里的 bonfire 和 holder（电脑自己更新，第 2.3 节），换掉 `/usr/local/bin/firelink`（旧的留成 `firelink.old`），再 `systemctl restart firelink`。
  - 停的时候 hub 先让连接收尾（最多 5 秒），再关数据库。App 和电脑自己重连。
  - `sudo firelink update -check`：只看有没有新版。
  - 不换的情况：发布没签名、签名对不上、文件对不上 `SHA256SUMS`；这台 firelink 是本地编译的（没有 build 号，按第 1.2 节手动换）。
  - 换坏了，退回去：`mv /usr/local/bin/firelink.old /usr/local/bin/firelink && systemctl restart firelink`。
  - 2026-11-06 以前装的 firelink 还没有这个命令：重跑一行装（第 1 节），以后就用它。
- **检查新版**：hub 启动几分钟后查一次，以后每天一次。有签过名、更新的 build 时：
  - 日志里一行 `a newer firelink is out`；
  - owner 设备的 App 在「电脑 › 管理」里多一行「Firelink 有新版」，点开是上面那条命令。
  - hub 不会自己换（`architecture.md` 第 14.1 节）。

  ```toml
  [update]
  # 不查新版
  #check = false
  # 发布地址：默认是项目的 GitHub Release；fork、内网镜像换成自己的
  #url = "https://github.com/YukiagoTpf/bonfire/releases/latest/download"
  ```

  - 发布地址 404（仓库还没公开）、没签名、签名对不上时只记 debug 日志，平时看不到；要看就在服务里设 `FIRELINK_LOG=debug`。
  - fork 编译时可以换掉默认地址：`make dist UPDATE_URL=https://github.com/<你>/bonfire/releases/latest/download`。
- **数据**都在 `/var/lib/firelink/`：

| 文件 | 是什么 | 要不要备份 |
| --- | --- | --- |
| `hub.db` | SQLite（WAL 模式）：配对、会话、对话记录、推送登记 | 要。停服务后复制，或者用 `sqlite3 .backup` |
| `acme/` | Let's Encrypt 证书和 ACME 账号 | 不用，丢了会重新签 |
| `tls/` | 自签证书（第 6 节） | 要。丢了换新证书，所有电脑和手机重新配对 |
| `links/` | 串联用的 token（第 7 节） | 丢了到远端 hub 重新签码 |
| `releases/` | 发布的 App 和 bonfire，每个平台留最近 3 个 | 不用，重新发 |
| `blobs/` | 手机和电脑之间传的图片、文件。7 天没人取就删；总量上限是配置里的 `files_max_mb`，默认 2048，满了先删最久没用的 | 不用 |

### 1.5 入口和证书的几种方式

手机和电脑怎么连到 hub、证书从哪来（`architecture.md` 第 13.1 节）。下面是手动的写法：改 `/etc/firelink/config.toml`，再 `systemctl restart firelink`。

| 方式 | 要什么 | `url` 举例 | `[tls]` |
| --- | --- | --- | --- |
| 直连 + DNS-01（有域名时推荐） | 域名在 Cloudflare、一个 API token、服务器开一个端口 | `https://hub.example.com:8443` | `mode = "acme"` |
| IP 证书（没域名） | 公网 IP；签发时 80 或 443 能用 | `https://203.0.113.7:8443` | `mode = "acme"`，地址是 IP |
| 自签 + 指纹（兜底） | 不要 | `https://203.0.113.7:8443` 或内网地址 | `mode = "self"` |
| 代理（Cloudflare Tunnel、反向代理） | 本机上一个做 TLS 的代理 | `https://hub.example.com` | `mode = "proxy"` |

**直连 + DNS-01**：

```toml
url = "https://hub.example.com:8443"
[tls]
mode = "acme"
cloudflare_token_file = "/etc/firelink/cloudflare-token"
```

- token 的权限：这个域名所在 zone 的「DNS 编辑」。
- 不用 80、443；443 被占了也能签。
- 写 `domains = ["*.example.com"]` 签通配符，公开的签发记录里就看不到 hub 的名字（`architecture.md` 第 13.5 节）。

**IP 证书**：

```toml
url = "https://203.0.113.7:8443"
[tls]
mode = "acme"
# 下面两项是 IP 时的默认值，可以不写；domains 默认取 url 里的地址
challenge = "http-01"      # 签发时开 80；"tls-alpn-01" 开 443
profile = "shortlived"
```

- 证书 6 天有效，hub 大约 3 天续一次。续期失败日志里有 `certificate renewal failed`，连着失败就拉长间隔，最长 6 小时一次。
- 签发、续期时才开 80（或 443），一般不到一分钟，签完就关。防火墙和云厂商的安全组要放行这个端口的入站，来源不限：Let's Encrypt 从好几个地方来验。
- hub 自己听 443 时，只能用 http-01（配置检查会报错）。
- 80 被别的程序（比如 nginx）占着：可以让它把 `/.well-known/acme-challenge/` 转给 hub，配 `http_addr = "127.0.0.1:8080"`，转的时候带上原来的 `Host`。没实测。都不行就用自签。
- 1024 以下的端口，firelink 用户默认绑不上。加一个 drop-in（`firelink setup` 选 IP 证书时会自己写）：

```sh
install -d /etc/systemd/system/firelink.service.d
cat > /etc/systemd/system/firelink.service.d/bind.conf <<'CONF'
[Service]
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
CONF
systemctl daemon-reload && systemctl restart firelink
```

- 限额：每个 IP（IPv6 是每个 /64）每 7 天 50 张，3 天一张够用。数据目录里的 `acme/` 别反复删：删了就重签。
- 手机：iPhone 的 App 已经设了 `NSAllowsLocalNetworking`，Apple 的文档说它放行连 IP 地址；Android 用系统信任的根证书。两边都不用改。连公网 IP 没实测。

**自签 + 指纹**：写法见第 6.2 节。

- 80、443 都用不了时用它。
- 配对的码和命令里带指纹；删了数据目录里的 `tls/` 就要全部重新配对。
- iPhone 上 App 里的更新可能用不了：系统的安装器不认 App 里的指纹（没实测）。

**代理**：

```toml
listen = "127.0.0.1:8443"      # proxy 模式的默认值
url = "https://hub.example.com"
[tls]
mode = "proxy"
#client_ip_header = "CF-Connecting-IP"   # 默认；nginx 用 "X-Real-IP"
```

- hub 只说明文 HTTP，只听本机。`listen` 改成别的地址，启动时日志里有警告。
- 客户端的地址（限频、日志用）从 `client_ip_header` 读，只认本机来的连接。
- 远程设置机器插件密钥时，代理要覆盖 `X-Forwarded-Proto`，反映客户端和 daemon 各自进来的连接是否用了 HTTPS。hub 只信本机代理。
- `tls` 下别的键（`domains`、`cloudflare_token_file` 等）不用写。

Cloudflare Tunnel，手动配（`firelink setup` 选 Tunnel 时用 API 做这几步，第 1.2 节）：

1. 域名托管在 Cloudflare。后台「Networking › Tunnels」建一个 tunnel，按页面给的命令在服务器上装 cloudflared（`cloudflared service install <token>`）。
2. 给这个 tunnel 加一条 Published application route：子域名 `hub`、域名 `example.com`、Service `http://127.0.0.1:8443`。写 `127.0.0.1`，别写 `localhost`。
3. hub 配成上面的 `proxy`，重启。`curl https://hub.example.com/v1/health` 应该回 `{"ok":true}`。

- 服务器不用开入站端口；出站要能连 Cloudflare 的 7844 端口。
- zone 的「Network」设置里 WebSockets 要开着。
- Cloudflare 发版时会断开 WebSocket，App 和 daemon 会自己重连。hub 每 15、30 秒 ping 一次，不会因为空闲被断。
- 免费计划一次请求最大 100 MB：手机发给电脑的大视频会传不上去。

反向代理（比如 nginx，证书由它管）：没实测，要点：

```nginx
location / {
    proxy_pass http://127.0.0.1:8443;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;     # WebSocket
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;    # 配 client_ip_header = "X-Real-IP"
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_read_timeout 1h;
    proxy_buffering off;
    proxy_request_buffering off;
    client_max_body_size 0;                     # 文件大小由 hub 自己限
}
```

### Firelink 插件（可选）

在 Firelink 的配置中加目录源。源放在 hub 数据目录之外，由 firelink 用户读取。

```toml
[[plugin_sources]]
name = "examples"
kind = "dir"
path = "/srv/bonfire/examples"
```

在目标 Linux 上构建示例，再用服务用户管理插件。

```sh
go build -o /srv/bonfire/hub-echo-plugin ./examples/hub-echo-plugin
sudo -u firelink firelink plugin available --from examples
sudo -u firelink firelink plugin install hub-echo --from examples
sudo -u firelink firelink plugin config set hub-echo binary /srv/bonfire/hub-echo-plugin
```

- 配对的 owner 可用 `bonfire plugins list hub` 查看状态，用同一套命令管理来源、安装和设置。运行中修改的来源写进数据目录，系统配置的权限照常。
- 插件要求 Linux Landlock ABI 3 或更高。插件以服务用户启动，隔离成功后才执行插件代码。启用检查失败只影响该插件。配置和密钥改动由 Firelink 检测并重启对应进程。[Linux Landlock](https://docs.kernel.org/userspace-api/landlock.html)
- 在 runtime 会话运行 `bonfire tool hub-echo echo hello`。示例也会为已结束的轮次请求普通通知，是否收到取决于设备推送设置。开发时用 `go test ./examples/hub-echo-plugin` 自检合同。

### 1.6 网页客户端（可选）

hub 可以把网页客户端（`apps/web`）一起发出去，浏览器打开 hub 的地址就能用（`protocol.md` 第 3.7 节）。

1. 编译：在仓库里 `cd apps/web && npm ci && npm run build`，得到 `apps/web/dist/`。
2. 拷到 hub 上，比如 `/var/lib/firelink/web/`（firelink 用户能读就行）。
3. 配置里加：

```toml
[web]
dir = "/var/lib/firelink/web"   # 相对路径按配置文件所在的目录算
# 允许哪些网页客户端跨域把这个 hub 加为额外空间（仅精确 https 来源，开发例外仅限 http://localhost 与 http://127.0.0.1 任意端口，不接受通配符；不写则关闭跨域）
#allowed_origins = ["https://hub.example.com:8443"]
```

4. 重启 firelink。日志里有 `web client on`（配了 `allowed_origins` 会有 `web cross-origin access on`）。目录里没有 `index.html` 就启动不了；只把这台 hub 当作另一个网页客户端的额外空间时，可以只配 `allowed_origins`、不配 `dir`。

- 浏览器打开 `https://hub.example.com:8443`（就是 `url`），用「添加设备」的码配对（owner 或 limited，机器码不行）。
- 浏览器拿到的是 cookie，不是 token；退出就是吊销这台设备。
- 多空间跨域：在被连的那台 hub（如公司 hub）配置 `[web] allowed_origins = ["https://hub.example.com:8443"]`（仅精确 `https` 来源，本机开发例外仅限 `http://localhost` 与 `http://127.0.0.1` 任意端口，不能用 `*`），并确保浏览器信任这台 hub 的 HTTPS 证书。若前面有反代并开启了访问日志，建议在 `/v1/client` 路径上不记录查询参数（hub 自身会对 `?ticket=` 脱敏）。
- 只能是 https：cookie 带 `Secure`。`tls.mode = "off"` 的 hub 上浏览器配不上（本机开发见 `protocol.md` 第 3.7 节）。
- 代理后面：代理要照原样转 `Host`，或者 `url` 写对外面看到的地址，不然浏览器的请求被当成跨站，回 403。
- 换版本：把新的文件拷进同一个目录，不用重启。`assets/` 下的旧文件可以留着，开着旧页面的浏览器还要用。
- 别把目录整个换掉（删了重建、`mv` 一个新的过来）：hub 开着的还是原来那个目录，换了要重启。

## 2. bonfire（每台机器）

需要 herdr 0.9.2 或更新的版本，以及要接入的 agent（Claude Code 等）。

**一键装**（推荐）：hub 上已经 `firelink release` 过这个平台的 bonfire（第 2.3 节），配置里写了 `url`。

1. 拿机器码：App 里（owner）「添加电脑」，或者在 hub 上 `firelink kindle machine <名字>`。两处都给出下面的命令，10 分钟内有效。
2. 在新电脑上贴一行：

```sh
# macOS、Linux
curl -fsSL https://hub.example.com:8443/v1/install/<码> | sh
```

```powershell
# Windows：贴进 PowerShell（cmd 里先输入 powershell）
[Net.ServicePointManager]::SecurityProtocol='Tls12'; iex ((New-Object Net.WebClient).DownloadString('https://hub.example.com:8443/v1/install/<码>.ps1'))
```

- 脚本从 hub 下载这个平台最新的 bonfire 和 holder、分别核对 sha256，再运行 `bonfire kindle`、`bonfire install`、`bonfire doctor`（下面）。老 hub 还没有 holder 时仍会装 bonfire；holder 要等 hub 升级、重新发布 dist 后补上。
- 自签证书的 hub（第 6 节）：命令里带着公钥哈希（curl `--pinnedpubkey`）或证书指纹（PowerShell 的校验回调），照抄就行。Windows 上要用自带的 Windows PowerShell 5.1（`powershell`），PowerShell 7（`pwsh`）里这个回调可能不起作用（没测过）。
- 下载脚本不用掉码；hub 上没有这个平台的 build 时，脚本说缺哪个，码还能用。
- `bonfire install` 会把当前的 `PATH`、代理变量写进服务（下面），所以在平时用 agent 的那个终端里贴。
- WSL 不在一键装里，装完照第 2.1 节加。

**手动装**：

```sh
make build                              # 或者 make build-linux 后拷过去
bin/bonfire kindle https://hub.example.com:8443 <一次性码>   # 码来自 fl kindle machine
bin/bonfire install
```

`bonfire install` 做四件事：

- 把自己复制到 `~/.bonfire/bin/bonfire`。以后 daemon 自己从 hub 更新（第 2.3 节）；只有改了服务配置的版本，才要再运行一次 `bonfire install`。
- 把旁边同平台的 holder 装成 `~/.bonfire/bin/bonfire-holder-1`（Windows 是 `.exe`；`1` 是 holder 协议主版本）。已经在跑的 holder 不被覆盖或结束，旧文件等没有会话使用时再删。
- 写后台服务并立即启动：
  - macOS：`~/Library/LaunchAgents/bonfire.daemon.plist`，日志在 `~/.bonfire/daemon.log`。
  - Linux：`~/.config/systemd/user/bonfire.service`，日志用 `journalctl --user -u bonfire`。服务器上要开 linger（`sudo loginctl enable-linger $USER`），否则退出登录后会被停掉。
  - Windows：任务计划程序里的 `Bonfire` 任务，登录时启动，日志在 `%USERPROFILE%\.bonfire\daemon.log`。要在登录了桌面的情况下装；从 SSH 装也行，任务由任务计划程序启动，SSH 断开不影响。
- 当前环境里的 `PATH`、`BONFIRE_HOME`、`HTTPS_PROXY`、`NO_PROXY`、`CLAUDE_CONFIG_DIR` 会写进服务配置（macOS、Linux；Windows 的任务直接用用户的环境变量）。
  - 每次运行都重写：当时没设的变量，服务里也就没了。比如要绕过代理的机器，**每次**手动 `install` 之前都要先设好 `NO_PROXY`。装完会列出写进去的变量名，核对一下。
  - 自动更新只换程序，不重写服务配置。
  - 无界面运行时给 agent 的 PATH 还会把当前 bonfire 所在目录放到最前。从 shell 直接跑 daemon、没走 `bonfire install` 时，Keeper 仍能找到 `bonfire team`。

Windows 的二进制在 Mac 或 Linux 上交叉编译：`make build-windows`，把 `bin/windows-amd64/` 整个拷过去再运行上面两条命令；目录里的 `bonfire-holder.exe` 和 `holder-linux` 分别给 Windows 原生和 WSL 用。凭据在 Windows 上用 DPAPI 加密保存。

`bonfire uninstall` 去掉后台服务，配对和设置保留。

`bonfire doctor` 查这台电脑有没有就绪，每项一行，✗ 的下面写修法：

- herdr：找没找到、版本（不低于 0.9.2）、在不在运行；
- claude、codex、pi：PATH 里有没有、版本，herdr 给它的集成（hook）装没装、是不是新的（`herdr integration status`；没装用 `herdr integration install <名字>`）；
- hub：配对了的话，连不连得上；
- 代理变量：设了哪些（密码打成 `***`）。

daemon 启动时和每小时也查一次，结果报给 hub，App 的电脑页显示成清单（`protocol.md` 第 5.8 节）。daemon 查的是服务里的 `PATH`，和终端里的可能不一样：终端里 `doctor` 都对、App 里还是 ✗，就在终端里再运行一次 `bonfire install`。

### 2.1 WSL

WSL 里的 herdr 是同一台机器的另一个环境，由 Windows 上的 daemon 带着，不用单独配对：

```sh
bonfire wsl install Ubuntu      # 在 Windows 上运行；用 bonfire.exe 旁边的 bonfire-linux 和 holder-linux
bonfire wsl list
```

- 发行版在运行时，30 秒内出现在 App 里；没运行时显示「休眠」，Bonfire 不会去启动它。
- 环境 daemon 启动时只跟随已有的 herdr。新建或恢复会话时才按需启动 herdr，空闲的发行版仍可休眠。
- 安装命令会把 Linux holder 同时装成发行版里的 `~/.bonfire/bin/bonfire-holder-1`；Windows daemon 更新时也会同步这两份 Linux 程序。
  - holder 先在发行版里跑一下 `-version`，协议主版本和 Windows daemon 的对不上就不装（Windows 上没法替它检查）。
  - 发行版里的环境每次启动时清掉旧主版本的 holder；还有 holder 在跑就等下次。
- 发行版里不要再单独运行 `bonfire install`。
- 发行版里的环境读它自己的 `~/.bonfire/config.toml`（第 2.4 节），和 Windows 上的分开写。

### 2.2 命令行客户端

调试用，也可以在没有 App 时用：

```sh
bonfire kindle -device https://hub.example.com:8443 <一次性码>   # 码来自 fl kindle device
bonfire fleet
bonfire watch <会话>
bonfire keeper my-project "把 issue #22 做了"   # 跟项目的 Keeper 说；没有就开一个（architecture.md 第 5.8 节）
bonfire                 # 不带参数：列出全部命令
```

`bonfire watch` 在收到结果后打印一次工具调用，带上最新摘要。没有结果的调用等轮次结束或退出命令时打印。

### 2.3 更新

装好以后，bonfire 从自己连的 hub 上更新自己（`architecture.md` 第 14.2 节）：

- daemon 大约每 30 分钟问一次 hub，有更新的 bonfire build 就下载、核对、试运行，换上后重启自己。`bonfire update` 马上换。
- 同平台的 holder 跟在 bonfire 后面，只算顺带：bonfire 已是最新时，或者 bonfire 换好、重启之前，再下载、核对、试运行并安装 holder。holder 出什么错都只记日志，不挡 bonfire 的更新：
  - hub 没有 holder（404），或者是还不认识 holder 的旧 firelink（回 400「unknown platform」）：只记一条日志。
  - holder 的协议主版本和这个 daemon 不一样：不装，记日志，同一个文件不再重复下载；等说这个协议的 bonfire 换上后由它来装。
  - 下载失败、校验不对、跑不起来、磁盘满：记日志，下次检查再试。
  - hub 上的 holder 比本机 bonfire 的 build 旧（比如这台手动装了更新的 dist）：已经装了的 holder 不换回旧的；还没装才用它。
- daemon 启动时，本协议主版本的 holder 还没装（刚升到新的主版本）就马上拉一次 holder，不等第一次检查；bonfire 自己的更新照常按上面的节奏。
- holder 安装名带协议主版本，更新不覆盖正在运行的映像；旧文件只在扫描确认没有 holder 使用时清理。Windows 同时更新 `holder-linux`，下次连接正在运行的 WSL 发行版时同步进去。
- App 的「电脑」页上，比 hub 上发布的旧的电脑标「旧版」；owner 设备长按电脑行或进电脑页，点「更新到 build N」让它现在换。

发布新版：

- GitHub 上的 Release（CI 出的，签过名）：升 hub 时一起发上去（第 1.4 节，或者重跑一行装）。
- 自己编的：

  ```sh
  make dist                                       # 开发机上，得到 dist/<版本>/，用本机的钥匙签名（第 8 节）
  scp -r dist/<版本> server:/tmp/
  sudo -u firelink firelink release /tmp/<版本>   # hub 那台机器上
  ```

- `firelink release` 先验 `SHA256SUMS.sig`，没有或不对就拒绝；再按 `SHA256SUMS` 核对文件，bonfire 各平台的和 `dist.json` 要全。holder 在 dist 里的名字是 `holder-<系统>-<架构>`（Windows 带 `.exe`），有就核对、发布，缺了不拦（还不认识 holder 的旧 install.sh 不下载它们），这次只是不发 holder。运行着的 hub 不用重启。
  - 没签名的（比如开发时没有钥匙）：`firelink release -unsigned`，打一句警告后发上去。新的 daemon 不会换成它（第 8 节）。
- 也可以用 owner 的命令行客户端经网络发：`bonfire release dist dist/<版本>`。同样要签名，hub 也验，没有 `-unsigned`。这要 hub 配置里写了 `[releases]` 下的 `bonfire_uploads = true`，默认关着：电脑直接运行 hub 发的程序，开了以后丢一台 owner 手机就等于能给所有电脑换程序（`architecture.md` 第 13.5 节）。
- daemon 只换签过名的版本：签名对得上编进程序的公钥，下载的程序也和签过名的 `SHA256SUMS` 对得上。不满足就不换，`bonfire update` 会说为什么。hub 是 2026-11-06 以前的 firelink 时给不出签名，新 daemon 不更新：先升 hub，再发版（第 8.4 节）。
- 新版改了后台服务的配置（plist、unit、计划任务）时，要在电脑上再运行一次 `bonfire install`，先设好环境变量（第 2 节）。
- 不想自己更新的电脑写 `auto_update = false`（第 2.4 节），这时只能在那台电脑上运行 `bonfire update`。

### 2.4 本机配置

`~/.bonfire/config.toml`（设了 `BONFIRE_HOME` 就在那下面）。只在这台电脑上，hub 改不了（`architecture.md` 第 13.5 节）。没有这个文件就全用默认。

```toml
# 顶层的键写在所有 [表] 前面
auto_update = false                   # 不自己更新

[policy]
disable_start_session = true          # 手机不能在这里新建会话
allowed_dirs = ["/home/me/project"]   # 新会话只能开在这些目录下面
disable_send = true                   # 手机不能往 agent 里打字：发消息、按键、改模型和模式、重来、排队和后台任务的操作都拒绝
disable_port_forward = true           # 手机不能经 hub 连这台电脑上只听本机的端口

[team]                                # Agent 队伍（architecture.md 第 5.8 节），下面是默认值
disable = false                       # true：不能用 bonfire team，hub 也不能在这里开 Keeper、Leader、Worker
max_workers = 6                       # 这台电脑上同时最多几个 Worker
max_workers_per_leader = 4            # 每个 Leader 同时最多几个 Worker
max_spawns_per_day = 0                # 一天最多开几个 Leader 和 Worker（Keeper 不算）；0 是不限。随开随关的话一天开多少都行，防跑飞靠上面两个同时在跑的上限
allow_worker_spawn = false            # Worker 能不能再开 Worker
ask_permissions = false               # true：Keeper、Leader、Worker 照常问权限；默认不问（Claude bypassPermissions、Codex never + danger-full-access）

[avatars]
pick_emoji = false                    # 不用这台电脑上的 Claude 给会话挑任务 emoji
repo_avatars = false                  # 不给项目找仓库头像（不跑 git、不连 GitHub/GitLab）

[digest]
enabled = false                       # 不用这台电脑上的 Claude 给每一轮写简报

[stall]
minutes = 12                          # 工作中连续多少分钟没有进展算卡住，0 关闭

# 手机新建会话时能选的启动配置
[[launchers]]
name = "claude-gw"
agent = "claude"                      # claude、codex、pi
command = ["claude"]
env = { ANTHROPIC_BASE_URL = "https://gw.example.com" }
description = "Claude 走网关"

# 旧插件配置：给这台电脑多报一个环境（architecture.md 第 5.7 节）
[[plugins]]
name = "echo"                         # 环境是 plugin:echo
command = ["/home/me/bin/echo-plugin"]
```

- daemon 启动时读一次，改完重启它：macOS `launchctl kickstart -k gui/$(id -u)/bonfire.daemon`，Linux `systemctl --user restart bonfire`，Windows 再运行一次 `bonfire install`（WSL 里的改了也这样，Windows 上的 daemon 重启时会把发行版里的一起重开）。
- 不写 `[[launchers]]` 时是 `claude`、`codex`、`pi` 三个，直接运行同名命令。写了就只有写的这些，默认的要用也得写上。
- **插件**：连着 hub 时 daemon 拉起它，以你的身份运行，工作目录是 `~/.bonfire/plugins/<名字>/`。插件程序能做你能做的一切，只装信得过的。上面的 `[policy]` 对插件的环境同样生效。写插件见 `protocol.md` 第 11.11 节，示例在 `examples/echo-plugin`。
- **端口转发**：App 里点回答中的 `localhost:5173` 这类地址，经 hub 打开电脑上 agent 起的网页（`protocol.md` 第 9.6 节）。默认开，只有 owner 设备能用。hub 被攻破就能连到这台电脑上所有只听本机的端口（数据库、管理后台……），用不着就关掉。
- 终端接管还没有本机开关（`architecture.md` 第 13.5 节列的「关掉终端接管」没做）。不想让某台设备接管，就把它配成 `-limited`（第 1.4 节）。
- 要靠这些挡住被攻破的 hub，必须同时写 `auto_update = false`：开着自动更新，hub 能直接换掉程序。
- **任务 emoji**（`protocol.md` 第 5.2 节）：默认开。会话有了标题以后，daemon 用这台电脑上的 Claude Code（`claude -p`，小模型 haiku）问一次配哪个 emoji：每个标题一次，一小时最多 20 次，用的是 Claude Code 在这台电脑上的账号或网关。Codex、Pi 会话的标题和第一句话也会这样发给 Claude。没装 Claude Code 的电脑不挑。不想要就写 `pick_emoji = false`。
- **简报**（`protocol.md` 第 5.7 节）：默认开。每轮结束，daemon 用这台电脑上的 Claude Code（`claude -p`，haiku）写一次会话的简报和这一轮的一行：一次一个，一小时最多 60 次，失败停 10 分钟。发给 Claude 的是这一轮用户的话、最后的回答、改动的文件名和上一版简报（最多 4000 字），Codex、Pi 会话也一样。结果存在 `~/.bonfire/digest.json`。没装 Claude Code 的电脑不写，App 显示标题和最后一句。不想要就写 `[digest] enabled = false`。
- **仓库头像**（`protocol.md` 第 5.4 节）：默认开。daemon 在会话目录的 git 仓库里找图标，找不到就不带登录地问 GitHub、GitLab、Gitea 要项目或主人的头像，一个目录一天问一次。会把仓库地址（`github.com/owner/name`）报给 hub。不想要就写 `repo_avatars = false`。
- **Agent 队伍**：`[team]` 由开 agent 的这台电脑查，hub 放宽不了。超了 `spawn` 报错，原因写给 agent 看。目录限制同 `[policy] allowed_dirs`。计数和队伍窗格记在 `~/.bonfire/team.json`，一天按本机时间算。
  - 队伍的会话默认不问权限（`ask_permissions = false`）：Leader 读个文件都开卡片，卡片又要 Leader、Keeper、用户一级级转，队伍就走不动。代价是这些 agent 能不经确认改文件、跑命令；要它们照常问，改成 `true`。用户自己开的会话不受影响。
- `herdr_socket`、`herdr_path` 用来指定自定义 socket 或 herdr 程序。daemon 启动的服务用 `HERDR_SOCKET_PATH` 监听同一个 socket。
- herdr 和无界面运行时共用 `[stall] minutes`。默认连续 12、30、60 分钟没有进展时各报一次。有进展就清除标记，同一轮下次从下一档开始等。改成 2 分钟时，三档分别是 2、5、10 分钟。见 `protocol.md` 第 5.10 节。
- 顶层的 `herdr_autostart` 默认开启。原生 daemon 启动时会在后台启动未运行的 herdr，原生和 WSL 环境在新建或恢复会话时也会尝试。想手动启动就写 `herdr_autostart = false`。
- macOS、Linux（含 WSL）用新的进程会话和用户的登录 shell 启动 herdr。Linux 的 systemd 用户服务优先为它另建 scope（独立的进程分组）。Windows 后台启动，尽量脱离 daemon 所在的 Job，不弹控制台。
- daemon 退出或更新时会让 herdr 继续运行。启动的标准输出和错误输出追加到 `~/.bonfire/herdr-server.log`（使用 `BONFIRE_HOME` 时在该目录下），daemon 运行时定期限制文件大小。

### 2.5 电脑上的清单插件

在 Bonfire 仓库根目录可以试装随仓库提供的 Echo 环境：

```sh
go build -o /home/me/bin/echo-plugin ./examples/echo-plugin
bonfire plugin source add local --kind dir --path "$PWD/examples"
bonfire plugin available --from local
bonfire plugin install echo --from local
bonfire plugin config set echo binary /home/me/bin/echo-plugin
bonfire plugin show echo
```

- Git 源用 `bonfire plugin source add internal --kind git --url <仓库地址>`。可带 `--ref` 选分支或标签。要限制提交，带 `--trust pinned` 和一个或多个 `--commit <完整提交号>`。
- 安装和扩大权限的升级会列出权限与 MCP 角色，等本机用户确认。无人值守时可以显式给 `--yes`。
- 清单声明密钥的插件用 `bonfire plugin secret set <id> <NAME>` 从标准输入读取。终端输入不回显。`show` 只显示是否已设。
- 重启 daemon 后载入环境插件的变更。MCP 工具随下一次无界面会话新建或唤醒载入。`bonfire doctor` 在本机检查源和设置。
- `bonfire plugin remove <id>` 保留数据。带 `--purge` 才同时删除设置和密钥。
- 删除源登记时会重排 `config.toml`，保留其余配置值。

## 3. Android App

在 `apps/android/` 里，要 JDK 21 和 Android SDK（`ANDROID_HOME`）：

```sh
cd apps/android
./gradlew assembleDebug        # app/build/outputs/apk/debug/app-debug.apk
./gradlew testDebugUnitTest
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

- **推送**：用自己的 Firebase 项目。在 Firebase 控制台加一个 Android 应用，包名默认是 `app.bonfire`（想换就在 `~/.gradle/gradle.properties` 里写 `bonfire.applicationId=...`），下载 `google-services.json` 放到 `apps/android/app/`（不进仓库）。没有这个文件也能编译和使用，只是收不到推送。hub 这边的配置见第 1.3 节。
- **配对**：在 hub 上运行 `fl kindle device <名字>`，用 App 扫它打印的二维码。已经配对的 owner 设备也能在「电脑」页「添加设备」出码。
- **常驻通知、小组件、快捷设置磁贴**（`m4.md`）：不用另外配。App 没连着 hub 时靠 hub 的摘要推送更新，所以 hub 和 App 都要配好 FCM；没配的 hub，它的会话只在 App 连着时算进去。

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

- 要装 Go：脚本最后用 `go run ./cmd/bonfire release` 把包传到 hub。
- 在单独的 git worktree 里编译（macOS 上在 `~/Library/Caches/bonfire-android/src`，别的系统在 `~/.cache/bonfire-android/src`，`BONFIRE_ANDROID_CACHE` 可以换），没提交的改动不会带进去。`google-services.json` 从仓库里拷过去，没有就警告一句、照样发（这一版收不到推送）。
- 版本号是 git 的提交数，所以每次都要有新的提交；版本名（`versionName`）手动改。
- 更新说明是上一个版本以来的提交标题。
- hub 每个平台留最近 3 个版本，在 `/var/lib/firelink/releases/`。
- 手机上第一次更新时，系统会要求允许 Bonfire「安装未知应用」。
- 有 Google Play 服务的手机，Play Protect 每次都会问要不要扫描这个包：展开「More details」可以直接装。

## 4. iPhone 和 iPad App

在 `apps/apple/` 里，要 Xcode 和 XcodeGen（`m2.md`）。`make ios` 编模拟器版，`make ios-test` 跑单元测试，模拟器不用签名。

签名设置写在 `Signing.xcconfig`（从 `Signing.example.xcconfig` 复制，不进仓库）：

```
DEVELOPMENT_TEAM = TEAM123456
BONFIRE_BUNDLE_ID = com.example.bonfire
```

一个 Bundle ID 推出来一组，都在付费开发者账号里：

| 是什么 | 名字 | 要打开的能力 |
| --- | --- | --- |
| App | `<Bundle ID>` | Push Notifications、App Groups |
| 通知扩展 `BonfireNotify` | `<Bundle ID>.notify` | 无 |
| 小组件和实时活动 `BonfireWidgets` | `<Bundle ID>.widgets` | App Groups |
| App Group | `group.<Bundle ID>` | App 和 `.widgets` 都选中它。App 把给小组件的快照写在这里（`m4.md`） |

- 工程用自动签名，`release.sh` 带 `-allowProvisioningUpdates`，这些一般由 Xcode 自己建好。没建好就在开发者网站上手动建，再发一次。检查办法见 `m4.md`「签名」。
- 换了 Bundle ID 就是另一个 App：钥匙串里的配对读不到，要重新配对。
- 实时活动不用在账号里另开什么，hub 的 APNs 密钥照用（第 1.3 节）。

和 Android 一样经过 hub 发版：Ad Hoc 包，一年有效，App 里点「更新」在哪都能装（`architecture.md` 第 14.3 节）。

第一次：

1. Xcode 里登录开发者账号（设置 → Accounts）。账号列表空了时发版会报「No Accounts」，重新登录就好。
2. 每台 iPhone、iPad 用线连一次 Mac，信任这台电脑，打开开发者模式（设置 → 隐私与安全性 → 开发者模式，会重启），然后 `apps/apple/release.sh register`，把它登记到账号里。Ad Hoc 包只能装在登记过的设备上。
3. 命令行客户端以 owner 配对（第 2.2 节）。
4. 发版脚本还要 `jq`（找局域网里的设备）和 Go（`go run ./cmd/bonfire release` 传包）。

以后每次：

```sh
git commit ...
make release-ios     # 编译最新的提交，导出 Ad Hoc 包，传到 hub；局域网里的设备顺便装上
apps/apple/release.sh publish   # 只传到 hub，设备自己更新
```

- 和 Android 一样在单独的 worktree 里编译（`~/Library/Caches/bonfire-ios/src`，`BONFIRE_IOS_CACHE` 可以换），build 号是提交数。
- 新登记了设备，要再发一版，新的包才带上它。
- 推送：Xcode 直接装的开发版走苹果的 sandbox，Ad Hoc 包走正式环境，App 登记时自己说明。hub 要配 APNs 密钥（第 1.3 节）。

## 5. 手机上的代理

手机连 hub 是直连还是走代理，取决于代理软件的分流规则。跨境直连可能不稳，建议给 hub 的域名加一条明确的规则（`architecture.md` 第 14.1 节）。

Android 的推送（FCM）在国内网络下：Google 推送的长连接（`mtalk.google.com`）直连就通，但 App 申请 token 要连 `*.googleapis.com`，代理规则里要让它走代理（不少规则集把「谷歌 FCM」设成直连）。登记上没有、为什么没有，App 的通知设置里看得到（2026-10-31 真机实测，`m1.md` 第 7 步）。

## 6. 内网里单独一个 hub

公司这类网络：hub 放在内网的一台 Linux 服务器上，那个网络里的电脑都连它，数据不出这个网络（`architecture.md` 第 11.1 节）。和第 1 节的区别：

- 不要域名、不要 Cloudflare token，用自签证书（`tls.mode = "self"`），地址可以是内网 IP。
- 配对命令和二维码里带证书指纹（`-pin sha256:…`），daemon 和 App 只认这张证书（`architecture.md` 第 13.1 节）。
- 手机在那个网络里、或者开着那个网络的 VPN 时才连得上。第一版不推送。在外面也要看，就把它串联到个人的 hub 上（第 7 节）。

### 6.1 拿到程序

从 GitHub 上的 Release 下载，或者在开发机上 `make dist`（得到 `dist/<版本>/`）。里面有 `firelink-linux-amd64`、`bonfire-darwin-arm64`、`bonfire-windows-amd64.exe`、`holder-darwin-arm64`、`holder-windows-amd64.exe` 等，还有 `firelink.service`、`config.example.toml`、`dist.json`、`SHA256SUMS` 和它的签名 `SHA256SUMS.sig`。

- 传到那个网络里能下载的地方，下载后核对：`sha256sum -c SHA256SUMS`，再验签（第 8.1 节）。
- hub 能上 GitHub 的话，直接用第 1 节的一行装，它会下载、核对、验签。内网里有放着 dist 目录的 HTTP 服务器的话，一行装可以用 `BONFIRE_DOWNLOAD_URL=http://<那台服务器>/<目录>` 指过去。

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
- 手动装时也把同平台的 `holder-<系统>-<架构>` 放在 bonfire 旁边；`bonfire install` 会识别 dist 文件名并安装成 `bonfire-holder-1`。
- Windows：把 `bonfire-windows-amd64.exe`、`holder-windows-amd64.exe`、`bonfire-linux-amd64` 和 `holder-linux-amd64` 原名放在同一个文件夹，用 Windows 程序运行同样的 `kindle`、`install`。WSL 再运行 `bonfire-windows-amd64.exe wsl install <发行版>`（第 2.1 节）。
- 一台电脑只连一个 hub（`architecture.md` 第 11.1 节）。家里的电脑继续连家里的 hub。

### 6.4 手机、平板

- 在 hub 上 `sudo -u firelink firelink kindle device <名字>`，用 App 扫二维码。App 会多出一个 hub，「电脑」页里按 hub 分组列出电脑。
- hub 标签前的点：绿是连着，黄是在重连，灰是连不上（显示的是缓存），红是被拒绝。人在外面、内网 hub 连不上时不再挂提示条（`ui-polish.md` 第 4 节 F16）。
- Android 17 起会先问「附近的设备」权限（连内网地址要它），要允许；iOS 第一次连会问「本地网络」，也要允许。
- 手机上开着别的 VPN 或代理（比如 Clash）时，要让这个内网地址走那个网络的 VPN，或者直连。

### 6.5 更新

电脑上的 bonfire 会自己更新（第 2.3 节），只需要更新 hub、再把新的 bonfire 发布到 hub 上：

```sh
# 新版的 dist 目录下载到 hub 那台机器上，核对、验签（第 8.1 节）
sha256sum -c --ignore-missing SHA256SUMS
# hub 自己
sudo install -m 755 firelink-linux-amd64 /usr/local/bin/firelink
sudo systemctl restart firelink
# 给电脑们的 bonfire（firelink 也验签），不用重启 hub
sudo -u firelink firelink release .
```

- 能用一行装的（第 6.1 节），重跑它就做完了上面这些。
- 30 分钟内，每台电脑会自己下载、换上新版、重启 daemon。想马上更新，就在那台电脑上运行 `bonfire update`。
- 在 hub 上看每台电脑的版本：`sudo journalctl -u firelink --since "-1h" | grep "machine connected"`。
- 不想让某台电脑自己更新：在它的 `~/.bonfire/config.toml` 里写 `auto_update = false`，这时只能在那台电脑上手动运行 `bonfire update`。
- 新版改了后台服务的配置时，发布说明里会写，要在电脑上再运行一次 `bonfire install`。先设好 `NO_PROXY` 这些环境变量（第 2 节）。
- `firelink release` 先验签，再核对 `SHA256SUMS` 里列的文件：bonfire 各平台的和 `dist.json` 都要下；holder 要发就一起下，另一个架构的 firelink 可以不下。
- 电脑上 2026-11-06 以前的 bonfire 不验签，照样换成签过名的新版；hub 要先升，新版的 bonfire 才拿得到签名（第 8.4 节）。
- 这个 hub 默认不让手机和别的设备经网络发布 bonfire（`releases.bonfire_uploads` 关着），只能在 hub 本机 `firelink release`，保持这样就好。
- 2026-11-02 以前装的 bonfire 还没有自动更新：要按第 6.3 节手动装一次新版，以后就不用了。


## 7. hub 串联（传火）：在外面也能看内网 hub 的电脑

2026-11-29 起新部署用空间中转（第 7.4 节，`spaces.md`）：个人 hub 只转发加密连接，公司的对话记录不存到个人 hub。下面 7.1–7.3 的「把远端电脑并进汇聚 hub」过时，协议还认。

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

- `-env` 写电脑的名字或 id（`firelink devices` 里的），整台电脑；`<电脑>/<环境>` 只给一个环境。可以写好几个。这会把对话记录存到个人 hub，过时；新部署用 `-relay`（第 7.4 节）。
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

- `link add` 换到 token，存进 `/var/lib/firelink/links/work.token`（只有 firelink 能读；想放别处就在 `[[links]]` 里写 `token_file`）。不打印，也不写进配置。
- 新加的 `[[links]]` 要重启 firelink 才认；已有的那段重新 `link add`，运行着的 hub 一分钟内换上新 token。
- App 里，远端的电脑出现在汇聚 hub 下，电脑标题旁标着远端 hub 的名字和一个链接记号。手机同时配对了远端 hub、又在公司网络里时，只显示直连的那份。

### 7.3 tailcat：远端 hub 在内网里

> 还没在真的两台机器之间试过：2026-11-03 只用一个假的 tailcat 测过 firelink 这边。下面 tailcat 自己的命令按它的说明写，第一次用时留意。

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
- tailcat 不在 `PATH` 里时，`[[links]]` 里写 `tailcat_bin = "/opt/tailcat/tailcat"`。
- 不想让 firelink 自己运行 tailcat，也可以像远端那样写一个 systemd 服务常驻 `tailcat forward <地址> 18443:8443`，再按第 7.2 节直连 `url = "https://127.0.0.1:18443"`（带 `pin`）。

### 7.4 空间中转（relay，新部署）

个人 hub 只转发加密连接，公司的代码和对话不经过、不存到个人 hub（`spaces.md`）。完整配置（公司/个人 hub、网页端跨域、`link list` 列说明、客户端能力对照、推送与排错表）见[第 9 节](deploy.md#9-两个空间个人和公司)，下面是两台 hub 最小命令：

**公司 hub**上签只给中转和代推提醒的 token（`-relay` 不能和 `-env`、`-all`、`-limited` 一起用）：

```sh
sudo -u firelink firelink link token work -relay -config /etc/firelink/config.toml
```

打出来的码 10 分钟有效一次。把 `url`、`pin` 填进个人 hub 的配置。

**个人 hub**的 `/etc/firelink/config.toml`：

```toml
[[links]]
name = "work"
url = "https://work.example.com:8443"
relay = true
# 公司 hub 是自签证书时：
pin = "sha256:…"
```

公司 hub 没有公网地址时，和 7.3 一样走 tailcat，同样写 `relay = true`。

```sh
sudo -u firelink firelink link add work <一次性码> -config /etc/firelink/config.toml
systemctl restart firelink
sudo -u firelink firelink link list -config /etc/firelink/config.toml
```

`link list` 的 `RELAY` 是 `yes`，`WAITING` 是公司空间等你回答的件数（没有内容），`STATE` 是 `connected` 就可以中转。

iOS 和 Android 先直连公司 hub；连不上再经个人 hub 的 HTTPS `CONNECT` 中转；桌面端同样（网页端不做中转）。公司 hub 不必放推送密钥：有事时个人 hub 推「公司有 N 件事要你回答」。

旧的 `-env` / `-all` 并表 token 仍能用，新部署不要签。

### 7.5 日常

| 想做什么 | 在哪 | 命令 |
| --- | --- | --- |
| 看链路连没连上 | 汇聚 hub | `firelink link list`（STATE：connected、offline、dropped、no token、revoked、rejected；RELAY / WAITING 见第 7.4 节；ERROR 是最近的错误） |
| 暂时断开，远端电脑从 App 里消失 | 汇聚 hub | `firelink link drop work`，几秒内生效 |
| 恢复 | 汇聚 hub | `firelink link up work` |
| 永久去掉 | 汇聚 hub | 删掉 `[[links]]` 那段、重启 firelink：它的电脑和对话记录一起删掉。再到远端 hub 吊销 token |
| 不再让对方看 | 远端 hub | `firelink revoke <设备 id>` |
| 看链路的连接日志 | 两边 | `journalctl -u firelink | grep -E "linked|hub link|link lost"` |

- 链路只能用这些命令管，App 里还没有开关（2026-11-03）。
- 吊销以后，汇聚 hub 不再拿旧 token 重连（STATE 是 revoked）。要恢复，到远端 hub 重新签一个码，在汇聚 hub 上再 `firelink link add`。
- 远端 hub 上的电脑开着自动更新时，汇聚 hub 的 owner 设备在「电脑」页也能「更新到 build N」，换成远端 hub 上发布的那个 build。

## 8. 发布签名

发的程序用 Ed25519 签名。同一组公钥随 Firelink、daemon 和桌面打包。daemon 和桌面自动更新时都验签（`architecture.md` 第 13.5 节）。

### 8.1 签什么、谁来验

- `SHA256SUMS.sig`：对 `SHA256SUMS` 原样字节的签名，64 字节原始二进制。`SHA256SUMS` 不列它。
- 谁验：

| 谁 | 什么时候 | 没有或不对时 |
| --- | --- | --- |
| hub 的一行装（`install.sh`） | 下载完，要 OpenSSL 3 以上 | 不装。没有 OpenSSL 3 时只核 sha256，打警告，说怎么手动核 |
| `firelink release` | 发布前 | 拒绝。开发时 `-unsigned` 只对 bonfire、holder 生效 |
| hub 收网络上传 | 收到 bonfire、holder 或桌面包时 | 拒绝（400） |
| daemon 自己更新、`bonfire update` | 下载前、下载后 | 不换，日志里写原因；`bonfire update` 告诉用户 |
| 桌面自动更新 | 下载前、安装前 | 保留当前版本，日志里写原因 |

- daemon 除了验签，还要下载的程序的 sha256 等于签过名的 `SHA256SUMS` 里这个平台那一行（bonfire 是 `bonfire-<系统>-<架构>`，holder 是 `holder-<系统>-<架构>`，Windows 都带 `.exe`）。
- hub 把 `SHA256SUMS` 原文和签名跟每个 build 存在一起。`latest` 会带上它们。桌面还核对签名覆盖的 `dist.json`，确认 build 和桌面版本名（`protocol.md` 第 3.4 节）。
- 手动验（OpenSSL 3 以上；`<公钥>` 见第 8.2 节）：

  ```sh
  printf '%s\n' '-----BEGIN PUBLIC KEY-----' 'MCowBQYDK2VwAyEA<公钥>' '-----END PUBLIC KEY-----' > release-key.pem
  openssl pkeyutl -verify -pubin -inkey release-key.pem -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig
  sha256sum -c --ignore-missing SHA256SUMS
  ```

- 仓库公开以后，GitHub 上的 Release 每个文件还有 CI 出的证明：`gh attestation verify <文件> -R YukiagoTpf/bonfire`。没有 OpenSSL 3 时用这个。私有仓库 GitHub 不给存证明，CI 跳过这一步。

### 8.2 钥匙

- 项目的公钥（原始 32 字节的 base64）：`hz0TqjXCrUNdDrvNhLVIY2pkzycbLARkskZiL6N5rxM=`。代码里在 `internal/dist/sign.go`，`deploy/firelink/install.sh` 里另写一份。
- 私钥是 PKCS#8 PEM，只放两个地方：
  - 发版的人的电脑：默认 `~/.config/bonfire/secrets/release-signing-ed25519.pem`（0600），`BONFIRE_SIGNING_KEY` 可换；
  - GitHub 仓库的 secret `BONFIRE_RELEASE_SIGNING_KEY`（PEM 原文），给 CI。
- 不进仓库、不进日志、不贴到聊天里。
- 换钥匙：程序可以同时认几把（`RELEASE_PUBKEYS` 用逗号隔开）。先用旧钥匙签一版同时认新旧两把的，等电脑都换上，再改用新钥匙签。
- 私钥丢了：已经装上的程序只认旧公钥，换了钥匙以后每台电脑和 hub 都要手动装一次新版。

### 8.3 怎么签

- 生成钥匙：`go run ./tools/releasekey keygen <路径>`。写 0600，只打印公钥，不覆盖已有的文件。
- `make dist` 最后签名：`BONFIRE_SIGNING_KEY`（默认第 8.2 节的路径）在就签，不在就警告一句、不签。
- 桌面发版在 Mac 跑 `make dist WITH_DESKTOP=1`。它把两个桌面包放进同一个 dist，再生成并签名 `SHA256SUMS`。两个包用同一个 Git build，版本名取桌面 `package.json`。默认 `make dist` 仍只打原来的包。
- 发版的 Mac 要有 Developer ID Application 证书（登录钥匙串）和 notarytool 的钥匙串 profile（默认 `bonfire-notary`，`BONFIRE_MAC_NOTARY_PROFILE` 可换）。macOS 包会签名、公证、staple，多花几分钟上传和等 Apple。没有证书时只出 ad-hoc 测试包并警告，这样的包不要发给别人：下载后 Gatekeeper 会拦。细节见 `desktop.md` 第 6 节。
- 发之前看一眼：`codesign -dv --verbose=2` 解开的 `Bonfire.app`，`Authority=Developer ID Application`，`flags` 有 `runtime`；`spctl -a -vvv -t exec` 写 `source=Notarized Developer ID`。打包命令已经自动核过，这一步是给人看的。
- 先升级 Firelink，再在 hub 上运行 `firelink release <dist 目录>`。`SHA256SUMS` 列了桌面包就一并提供。没有桌面包的旧 dist 照常发布。
- 签之前检查这把钥匙是编进程序的那把（`RELEASE_PUBKEYS`），不是就报错：签了也没用，程序会拒绝。
- 单独签、验：`go run ./tools/releasekey sign <私钥> <dist 目录>`、`go run ./tools/releasekey verify <dist 目录>`。
- CI（`.github/workflows/release.yml`）：
  - 打 `dist-*` 标签，或者在 Actions 里手动运行（标签自动是 `dist-<build 号>`）；
  - `make test` → 用 secret 签名的 `make dist` → 给每个文件出证明（`actions/attest`，只在公开仓库；私有时跳过，Release 照发）→ `gh release create`，带 dist 的全部文件和 `install.sh`；
  - 不标 prerelease：`releases/latest/download` 只认正式版，一行装从那里下载。
- 平时的检查：`.github/workflows/ci.yml`，push 和 PR 跑 `make lint`、`make test`。

### 8.4 过渡：老 daemon、老 firelink

- 2026-11-06 以前的 daemon 不看签名，只核 sha256：签过名的版本照样装得上，装上以后就验签。第一次发签名版，就是老 daemon 换成会验签的新 daemon 的路。
- 以前的 firelink 不存、也不给签名：新 daemon 从它那里拿不到签名，就不更新（日志里是 `the hub gave it without a signature`）。
- 所以顺序是**先升 firelink，再发版**：
  1. 升 hub：重跑一行装（第 1 节），它换 firelink、发布 Release 里签过名的 bonfire、重启 hub；或者按第 6.5 节手动。
  2. 老 daemon 30 分钟内换成新版，以后的更新都验签。
- hub 上以前发的 build 没有签名，新 daemon 不会换成它们。它们本来就更旧，不影响。
- 桌面先手动安装一次带整包更新的版本。以后由配对的 Firelink 提供更新。

### 8.5 fork：换成自己的钥匙

1. `go run ./tools/releasekey keygen ~/.config/bonfire/secrets/release-signing-ed25519.pem`，记下打出来的公钥。
2. 编译时带上：`make dist RELEASE_PUBKEYS=<公钥>`。或者改 `internal/dist/sign.go` 里的 `releaseKeys`。
3. GitHub 上：secret `BONFIRE_RELEASE_SIGNING_KEY` 放私钥，仓库变量 `RELEASE_PUBKEYS` 放公钥。
4. `install.sh` 里的 `REPO_URL`、`RELEASE_PUBKEY` 改成自己的；不改的话，装的时候设 `BONFIRE_DOWNLOAD_URL`、`BONFIRE_RELEASE_PUBKEY`。
5. hub 查新版的地址：`make dist UPDATE_URL=<自己的下载地址>`，或者 hub 配置里写 `[update] url`（第 1.4 节）。不换的话 hub 查的是项目的 Release，签名对不上，永远看不到新版。

### 8.6 信任的是谁

- 签名保证自动更新的 bonfire 和桌面包来自项目。桌面还核对签过名的 build 号，拒绝被标成新 build 的旧包。
- 挡不住的：
  - hub 把旧的签名版当新版发：daemon 只看 hub 说的 build 号；
  - 一键装电脑的脚本（App 里「添加电脑」给的那行，`architecture.md` 第 13.3 节）只核 hub 给的 sha256、不验签：第一次装信任的是 hub，装上以后的更新才验签；
  - hub 本来就能往 agent 里打字（`architecture.md` 第 13.5 节）。签名防的是借更新换程序，不是 hub 本身。

## 9. 两个空间：个人和公司

各自装两台 `firelink`（个人 hub `hub.example.com` 和公司 hub `work.example.com`），电脑各自配对到对应的 hub，内容不混（设计见 `spaces.md`）。人在公司外面时，移动端经个人 hub **中转**隧道连进公司 hub；个人 hub 只转发加密连接，看不到公司对话和代码。

先确认两条网络前提：

- 一台电脑只配对一个 hub（公司电脑连公司 hub，个人电脑连个人 hub）。
- 要开中转时，个人 hub 的 TLS 端口须能被客户端直接连上（`tls.mode` 用 `"acme"`、`"files"` 或 `"self"`；放在只转发普通 HTTP 的 Cloudflare Tunnel / 反向代理后面时，代理通常会拦截 `CONNECT`）。

### 9.1 配置公司 hub（`work.example.com`）

1. 按第 1 节或第 6 节部署好公司 hub，在 `/etc/firelink/config.toml` 配好 `name`（例如 `"公司"`）和 `url`（例如 `"https://work.example.com:8443"`）。
2. **不配 `[push]`**：不用写 `fcm_service_account_file` 或 `apns_*`。有事要回答时，公司 hub 通过链路把计数传给个人 hub 代推，公司 hub 不放推送密钥。
3. **签发中转一次性码**（要求配置里已经填了 `url`）：

```sh
sudo -u firelink firelink link token work -relay -config /etc/firelink/config.toml
```

- `-relay` 只授 `CONNECT` 中转和待办计数，不导出电脑或会话；**不能和 `-env`、`-all`、`-limited` 一起用**。
- 打出的一次性码 10 分钟有效、只能用一次，同时打印填进个人 hub 的 `[[links]]` 示例；公司 hub 用 `tls.mode = "self"` 时会带出 `pin = "sha256:…"`。

4. **如果还要从个人网页端直连公司空间**：在公司 hub 的 `/etc/firelink/config.toml` 加 `[web] allowed_origins`：

```toml
[web]
allowed_origins = ["https://hub.example.com:8443"]
```

- 写入打开网页客户端的**个人 hub 来源**：仅支持精确 `https://host[:port]`（不带路径、查询串和末尾 `/`），本机开发例外仅限 `http://localhost[:port]` 与 `http://127.0.0.1[:port]`，**不接受 `*` 通配符**（最多 64 条）。
- 公司 hub 只当别的网页客户端的额外空间时，可只配 `allowed_origins`、不写 `dir`。改完重启 `firelink`，日志有 `web cross-origin access on` 即生效。
- 浏览器必须信任公司 hub 的 HTTPS 证书（用 `acme`、`files`、`proxy` 的受信任证书，或本机装入公司根证书）；网页端不能靠自签 `pin` 绕过证书校验。

### 9.2 配置个人 hub（`hub.example.com`）

1. 按第 1 节配好个人 hub；需要手机接收待办推送时，按第 1.3 节配好 `[push]`。
2. 在个人 hub 的 `/etc/firelink/config.toml` 加一条 `[[links]]`：

个人 hub 能直接拨通公司 hub 时：

```toml
[[links]]
name = "work"                                # 只允许字母、数字、'.'、'_'、'-'，不可重复
url = "https://work.example.com:8443"        # 省略 transport 或写 "direct" 时必填
relay = true                                 # 启用 HTTPS CONNECT 中转与代推提醒
# pin = "sha256:…"                           # 公司 hub 为 tls.mode = "self" 时必填（64 位十六进制）
# token_file = "/var/lib/firelink/links/work.token"  # 可选，默认 <data_dir>/links/<name>.token
```

公司 hub 在内网、个人 hub 拨不到时，先按第 7.3 节建好 tailcat 隧道，再写：

```toml
[[links]]
name = "work"
transport = "tailcat"
tailcat_address_file = "/etc/firelink/work.tailcat"  # 必填，640/600 仅 firelink 可读
relay = true
# tailcat_port = 8443                                # 可选，默认 8443
# tailcat_bin = "tailcat"                            # 可选，默认从 PATH 查找
# pin = "sha256:…"                                   # 公司 hub 为 tls.mode = "self" 时必填
# token_file = "/var/lib/firelink/links/work.token"  # 可选
```

（用 tailcat 时记得按第 7.3 节给 `firelink.service` 放行 `AF_NETLINK`。）

3. 兑换一次性码、重启并检查状态：

```sh
sudo -u firelink firelink link add work <一次性码> -config /etc/firelink/config.toml
systemctl restart firelink
sudo -u firelink firelink link list -config /etc/firelink/config.toml
```

- 新加的 `[[links]]` 必须重启 `firelink` 才会建立连接；已有的条目重新运行 `link add` 时，运行中的 `firelink` 会在 1 分钟内换用新 token。
- `firelink link list` 关键列含义：
  - `RELAY`：配置了 `relay = true` 时为 `yes`，否则为空。
  - `WAITING`：公司空间当前等你回答的会话数（只有数目，没有正文）。
  - `STATE`：`connected` 表示链路正常；其余有 `offline`（断连重试中）、`dropped`（被 `link drop` 暂停）、`no token`（未执行 `link add`）、`not started`（配置未加载或未重启）、`revoked`（远端已吊销）、`rejected`（握手被拒）；失败细节看 `ERROR` 列。

### 9.3 客户端配对、中转与界面表现

先在个人 hub 和公司 hub 上各运行一次 `firelink kindle device <设备名>`（或从已配对 owner 设备里点「添加设备」出码），在客户端分别完成配对。

| 客户端 | 添加第二个空间的入口和方式 | 能不能经个人 hub 中转 |
| --- | --- | --- |
| iOS / iPadOS | 侧栏底部「管理 › 添加 Firelink」（或搜索「添加 Firelink」），选「扫描二维码」或粘贴/输入 `bonfire://kindle?…` 点「用这个链接」，核对地址点「配对」（自签 `pin` 随链接带入） | **有**（个人 hub 在线且 `RELAY = yes` 时在直连失败后自动切换） |
| Android | 「电脑」页底部「管理 › 添加 Firelink」（或「项目」页搜索「添加 Firelink」），点「扫码配对」或「粘贴配对链接」，核对地址点「配对」（自签 `pin` 随链接带入） | **有**（先直连，收到 `Welcome` 前失败且在线个人 hub 宣告 `relay = true` 时自动改走 `CONNECT`） |
| 桌面端（macOS / Windows） | 点顶栏「添加 Firelink」，填写 `Firelink 地址`、`设备配对码`和可选`证书指纹`，或在配对码栏粘贴 `bonfire://kindle?…` / 点「从二维码图片读入」（PNG/JPEG/WEBP），再点「配对」（最多 16 个） | **有**（先直连；连不上时，若另一个在线空间在 `LinkedSpace` 里宣告 `relay = true`，主进程经它的 `CONNECT` 中转，两段 TLS 各自校验） |
| 网页端（`apps/web`） | 先打开个人 hub 同源登录；在左下「设置」（窄屏在侧栏底部「管理」）→「空间」卡片点「添加空间」，填入公司地址与 `firelink kindle device` 的设备码（或贴 `bonfire://kindle?…`），点「配对并添加」 | **没有**（浏览器安全模型不允许为单条连接指定代理，只能直连） |

用户在界面上看到的状态：

- **切换器和红点**：
  - iOS / iPadOS：配对 2 个以上 hub 时侧栏顶部显示切换器（左边是当前空间图标和名字，右边是其余空间小图标；长按可在「空间外观」设本机图标和颜色），其它空间有待办（含个人 hub 报来的 `LinkedSpace.waiting`）时右上角亮红点，不显内容。只配 1 个时不显示。
  - Android：配对 2 个以上 hub 时主屏顶部显示横向胶囊切换条，其它空间有待办（含在线 hub 报来的 `LinkedSpace.waiting`）时亮红点；自定义图标和颜色 **还没做**。
  - 网页端：能直连的公司空间才出现在侧栏顶部切换器中，有待办时图标带红点（可点「外观」改本机图标和颜色）；连不上时自动从切换器隐藏，只在「设置 / 管理 › 空间」列表显示 `现在连不上 · <host>`。
  - 桌面端：侧栏最上面用和网页同一个切换组件；没连着的空间用在线空间报来的 `LinkedSpace.waiting` 亮红点。
- **中转记号**：iOS / iPadOS 与 Android 经个人 hub 中转连着时，空间名旁带分支图标，读屏读作「经<P 名>中转」（iOS 在空间名不以「空间」结尾时读作「经<P 名>空间中转」，副标题显示 `经<P 名>中转`；Android 状态副标题加上 `· 经<P 名>中转`）。桌面端经中转时空间名旁同样显示中转记号；网页端没有中转。
- **断连缓存**：
  - iOS / iPadOS 与 Android 直连和中转都连不上时，顶部显示 `连不上 <空间>，显示的是 HH:mm 的缓存`（跨天带日期，尚无缓存时间则显示 `连不上 <空间>，显示的是缓存`）与「重连」按钮。
  - 网页端正停在公司空间时中途断连，也会显示 `连不上 <空间>，显示的是 HH:mm 的缓存`，直到下一次可达性探测（每 2 分钟）仍连不上时自动切回主空间。

### 9.4 推送提醒

- 公司 hub 不用配 `[push]`。公司空间需要回答的会话数上升时，由个人 hub 向绑定的 **owner** 设备推送 `kind=space_waiting`（`limited` 设备不收，遵守设备的「免打扰」设置）。
- 手机收到的通知标题是公司空间名，正文只写 `有 N 件事要你回答`，不含任何对话、文件或命令内容。
- 在 iOS 和 Android 点击通知（深链 `bonfire://space/<hub_id>`）会打开 App 并先切换到公司空间。
- 桌面端在该空间打开了「优先桌面通知」、已握手、解锁且在后台时，按 `protocol.md` 第 13.6 节收这条空间的系统通知；投不出去再走手机。网页端没有离线系统推送。

### 9.5 日常管理

| 操作 | 在哪 | 命令 |
| --- | --- | --- |
| 查链路和待办计数 | 个人 hub | `sudo -u firelink firelink link list -config /etc/firelink/config.toml` |
| 暂停 / 恢复中转链路 | 个人 hub | `firelink link drop work` / `firelink link up work`（几秒内生效） |
| 撤销公司端中转授权 | 公司 hub | 先 `firelink devices` 查角色为 `hublink` 的设备 id，再 `firelink revoke <设备 id>`；并从个人 hub 删掉 `[[links]]` 后重启 `firelink` |

### 9.6 排查问题

| 现象 / HTTP 状态 | 原因（对应服务端与客户端逻辑） | 怎么查和改 |
| --- | --- | --- |
| 中转 `407`（`proxy authentication required`） | 缺 `Proxy-Authorization`、格式不对、非 `owner`/`limited` 角色（如机器、hublink token）、已吊销设备、token 无效或 `device_id` 对不上（没有 `this device may not relay` 和 `device revoked`；仅认 `Proxy-Authorization`，放 `Authorization` 头也回 `407`；认证失败太多次回 `429 too many attempts`） | 确认客户端在个人 hub 配对有效且未吊销（`firelink devices` 里仍在、角色为 `owner`/`limited`），或在 App 里去掉个人 hub 重配对 |
| 中转 `403`：`space not configured` | 个人 hub 找不到目标匹配（公司 hub 的 `url` `host:port` 或 `<hub_id>:443`）且写了 `relay = true` 的 `[[links]]`，或该链路已关闭、被 `link drop`、被吊销 | 核对个人 hub `[[links]]` 里的 `relay = true`、`url` 和链路状态（`firelink link list` / `link up`）；新增 `[[links]]` 后记得 `systemctl restart firelink` |
| 中转 `404`（或 `405`） | `internal/hub/relay.go` 自身不返回 `404`。常见于个人 hub 前面挂了只转普通 HTTP 的反代 / Cloudflare Tunnel（`tls.mode = "proxy"`），或个人 hub 仍是未支持 `CONNECT` 的旧版 `firelink` | 升级个人 hub 的 `firelink`；不要让支持 `CONNECT` 的入口经过会吞掉 `CONNECT` 的 HTTP 反代，客户端直接连个人 hub 自己的 TLS 端口 |
| 中转 `502`（`space unreachable`） | 匹配到 `relay = true` 链路，但拨公司 hub TCP 端口失败（`tailcat` 隧道未通、公司 hub 停服或端口被防火墙拦），或解析地址被拒（回环、链路本地、未指定、多播；tailcat 本机转发除外） | 在个人 hub 跑 `firelink link list` 看 `STATE` 和 `ERROR`；确认公司 hub 在跑、内网端口或 `firelink-tailcat` 通畅 |
| 中转 `429`（`too many relays`） | 并发隧道超限（默认每设备 `4` 条、每空间 `8` 条、全局 `64` 条；合计约 `2 MB/s`；空闲 `60s` 断开） | 稍等旧连接关闭再重连，或检查是否有异常客户端循环建连接 |
| 网页 `POST /v1/pair` 或 `OPTIONS` 回 `403`（`cross-origin request` / `origin not allowed`） | 公司 hub `[web] allowed_origins` 没写个人 hub 来源，或写了路径、末尾 `/`、端口不一致、通配符 `*` | 按浏览器地址栏精确填写 `scheme://host[:port]` 到公司 hub `[web] allowed_origins` 后重启 `firelink` |
| 网页 `POST /v1/ws-ticket` 回 `401` / `403` / `404` | `401`：本地存的公司 token 已失效或被吊销（网页提示「配对已失效」）；`403`：来源不在 `allowed_origins` 或使用了非 `web` 设备凭据；`404`/`405`：公司 hub 版本过旧还没有 `/v1/ws-ticket` 或地址路径有误 | `401` 在「设置 / 管理 › 空间」移除后重新「添加空间」；`403` 核对 `allowed_origins`；`404`/`405` 升级公司 hub 并核对输入地址 |
| 网页升级 `/v1/client?ticket=…` 回 `403` | 票据超过 `30s` 过期、已被用过一次、请求 `Origin` 与申请票据时不一致，或同设备待用票据超过 16 个挤掉了最早一张 | 关闭重开或让网页自动重试；若有前置反代，确认它原样透传 `Origin` 和 `Host` |
| 网页始终连不上或显示「现在连不上」 | 公司 hub 为未受浏览器信任的自签证书，或不在公司网络里（浏览器无中转） | 在公司 hub 换受信任证书（或安装公司根证书），或接入公司网络后重试 |
| 证书指纹不匹配（客户端报错 / `link list` 的 `ERROR` 报校验失败） | 公司 hub 的 `/var/lib/firelink/tls/` 证书已重签，导致个人 hub `[[links]]` 或客户端里保存的 `pin` 过期 | 到公司 hub 重跑 `firelink link token work -relay` 或查看启动日志 `pin`，更新个人 hub 的 `pin` 并重启；客户端删除公司空间后用新二维码重新配对 |

## 附录：手动装 hub

不用 `install.sh`、`firelink setup`，自己编译、一步步装。第 1.1、1.2 节的一行装做的就是这些。

### 准备

- **域名**：一条 A 记录指向服务器。
- **端口**：任选一个空闲端口。443 被占了就用 8443 之类。防火墙放行这个端口。
- **证书**（二选一）：
  - **ACME**（推荐）：用 Cloudflare 的 DNS-01 签 Let's Encrypt 证书，不需要 80、443 端口。要一个 Cloudflare API token，权限是这个域名所在 zone 的「DNS 编辑」。
  - **证书文件**：自己签好放到服务器上。文件变了 hub 会自动重新加载。

### 安装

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
