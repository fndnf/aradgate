# AradGate — 部署与使用指南

> 零授权门禁 · 全 Docker 交付 · 双 DB 拓扑兼容 · 账号密码 + TOTP 2FA · CDK 兑换 · 可选 PVF 保护 · CLI + Agent Skill

---

## 1. 快速开始（Docker Compose）

### 1.1 准备环境变量
```bash
cp .env.example .env
```

按你的服务端部署拓扑修改 `.env`：

#### 拓扑 A：游戏服务端与 MySQL 在同一 Docker 容器（如一体化 `dnf70` 容器）
```dotenv
ARADGATE_LISTEN_ADDR=:8080
ARADGATE_PUBLIC_URL=http://your-server-host:8080

# Docker 频道控制：同容器模式下推荐 exec 模式，仅同步 PVF 并重启游戏频道，不中断同容器内 MySQL
ARADGATE_DOCKER_CONTAINER=dnf70
ARADGATE_CHANNEL_RESTART_MODE=exec
ARADGATE_CHANNEL_RESTART_CMD=cp -f /data/Script.pvf /home/neople/game/Script.pvf && chmod 644 /home/neople/game/Script.pvf && supervisorctl restart dnf_channel:*
ARADGATE_GAME_PVF_PATH=/game-data/Script.pvf

# MySQL 连接（容器映射端口或同 Docker 网络地址）
ARADGATE_MYSQL_HOST=host.docker.internal
ARADGATE_MYSQL_PORT=12206
ARADGATE_MYSQL_USER=game
ARADGATE_MYSQL_PASSWORD=your_db_password
```

#### 拓扑 B：游戏频道在 Docker 容器，MySQL 位于外部独立容器或主机
```dotenv
ARADGATE_DOCKER_CONTAINER=dnf_game
ARADGATE_CHANNEL_RESTART_MODE=restart
ARADGATE_GAME_PVF_PATH=/game-data/Script.pvf

ARADGATE_MYSQL_HOST=db.example.internal
ARADGATE_MYSQL_PORT=3306
ARADGATE_MYSQL_USER=game
ARADGATE_MYSQL_PASSWORD=your_db_password
```

> **提示（复用服务端已有 RSA 密钥）**：如果你的游戏服务端已存在 `privatekey.pem` / `publickey.pem`，可在首次启动前将服务端 `privatekey.pem` 复制到 AradGate 数据目录的 `keys/privatekey.pem`（权限 `0600`），或在初始化完成后于「登录器与密钥 → RSA 密钥对」中直接导入，确保登录器签发与游戏频道验签一致。

### 1.2 启动服务
```bash
GAME_DATA_DIR=/path/to/game/data docker compose -f docker/docker-compose.yml up -d --build
```

打开浏览器访问 `http://your-server-host:8080`：
1. **首次初始化**：设置管理员账号、强密码（≥10 位），使用 Google Authenticator / 1Password / Bitwarden 扫描 TOTP 二维码并输入首枚 6 位动态码激活。
2. **上传与发布 PVF**：在「运维中心 → PVF 发布与回滚」上传 `Script.pvf` → 一键部署（自动留存备份并触发本地物品代码索引）→ 在「频道与实时日志」重启频道并观察实时启动日志，发现异常一键回滚。
3. **一键生成客户端登录器**：在「运维中心 → 登录器打包」填写服务器名、网关地址、公告与内辅默认开关，选择 **Windows x64** 或 **Windows ARM64**，下载 ZIP 后直接解压到客户端根目录双击即可注册/登录游玩。

---

## 2. 域名 + Caddy 自动 HTTPS 部署（生产外网推荐）

外网开服或给外部玩家使用时，推荐用仓库自带的 Caddy 编排叠加文件，**零手配证书**即可开启自动 HTTPS（Let's Encrypt / ZeroSSL），并隐藏原始 `8080` 明文端口：

### 2.1 DNS 与防火墙准备
1. 将你的网关域名（如 `gate.example.com`）的 **A / AAAA 记录**解析到服务器公网 IP。
2. 若使用 **Cloudflare** 等 CDN：
   - 网关 HTTP/HTTPS（`gate.example.com`）可开代理（小黄云），或直接纯 DNS（灰云）；
   - **游戏频道 TCP/UDP 端口（如 `7001`、`7300`、`30012`、`30056`）不能走 CDN 代理**——若网关走了 CDN，请另配一条纯 DNS 灰云记录（如 `game.example.com`）或直接填游戏服 IP 作为「游戏服地址（`game_host`）」。
3. 放行服务器防火墙入站 `80/tcp`、`443/tcp`、`443/udp`（供 Caddy 自动申请与续期 TLS 证书）。

### 2.2 一键启动（Docker Compose Overlay）
在 `.env` 中配置你的域名：
```dotenv
ARADGATE_DOMAIN=gate.example.com
```

使用主编排 + Caddy 叠加文件一起启动：
```bash
GAME_DATA_DIR=/path/to/game/data docker compose --env-file .env \
  -f docker/docker-compose.yml \
  -f docker/docker-compose.caddy.yml \
  up -d --build
```

叠加文件 [docker-compose.caddy.yml](../docker/docker-compose.caddy.yml) 与 [Caddyfile](../docker/Caddyfile) 会自动完成：
- 关闭宿主机 `8080` 端口暴露，仅由 `aradgate-caddy` 在 Docker 内网反代 `aradgate:8080`；
- 自动向 `aradgate` 注入 `ARADGATE_PUBLIC_URL=https://${ARADGATE_DOMAIN}`、`ARADGATE_TRUST_PROXY=true`、`ARADGATE_COOKIE_SECURE=true`；
- 对 `/api/v1/ops/channel/logs` 实时 SSE 日志关闭响应缓冲（`flush_interval -1`），且放开大文件 `Script.pvf` 上传超时限制。

启动后直接访问 `https://gate.example.com`（后台）与 `https://gate.example.com/redeem`（玩家兑换页）。

### 2.3 可选：搭配 `1995chen/dnf` 第三方游戏容器（禁用默认网关，由 AradGate 完全接管）

> **说明**：AradGate 自身保持 100% 开源纯净，**不内置也不分发任何 DNF 游戏服务端镜像**。如果你选择自行使用社区的 `1995chen/dnf` 容器作为游戏服务端，可以直接叠加可选示例编排 [docker-compose.1995chen.yml](../docker/examples/docker-compose.1995chen.yml)，由 AradGate 彻底替代其内置网关，无需 `tongyi_gate` 或第三方 `888_gate` / 暴雨网关。

1. 在 `.env` 中补齐以下变量：
```dotenv
GAME_DATA_DIR=/path/to/dnf70/data
DNF_SERVER_IMAGE=1995chen/dnf:centos7-latest
DNF_DB_ROOT_PASSWORD=请替换为高强度密码
DNF_PUBLIC_IP=你的服务器公网或局域网IP
DNF_OPEN_CHANNEL=12,56
# 若同时启用 Caddy 自动 HTTPS，额外配置：
# ARADGATE_DOMAIN=gate.example.com
```

2. 按需启动（局域网 HTTP 或外网 Caddy 自动 HTTPS 二选一）：
```bash
# 方式 A：局域网 / HTTP
docker compose --env-file .env \
  -f docker/docker-compose.yml \
  -f docker/examples/docker-compose.1995chen.yml \
  up -d --build

# 方式 B：外网域名 + Caddy 自动 HTTPS + 零 hosts
docker compose --env-file .env \
  -f docker/docker-compose.yml \
  -f docker/docker-compose.caddy.yml \
  -f docker/examples/docker-compose.1995chen.yml \
  up -d --build
```

该叠加编排会自动完成以下加固与替代：
- **彻底禁用默认网关（`tongyi_gate` / `DnfGateServer`）**：将 [disable-default-gate.conf](../docker/examples/1995chen/disable-default-gate.conf) 以只读方式挂载覆盖容器内 `/etc/supervisor/conf.d/gate.conf`（`autostart=false`、`autorestart=false`），默认网关进程永远不会拉起，也不会监听 `7600` / `881`。
- **不暴露危险端口**：仅对外映射实际游戏协议端口（`7000`、`7001`、`7300`、`2311-2313/udp` 以及 `OPEN_CHANNEL` 对应的 `30000+N/tcp`、`31000+N/udp`）；MySQL（`4000`/`3306`）、Supervisor Web（`180`）与旧网关端口（`7600`/`881`/`8188`）均**不暴露到宿主机**，AradGate 通过 Docker 内网直连 `dnf70:4000`。
- **若复用已有 `1995chen/dnf` 数据目录**：请删除 `${GAME_DATA_DIR}/conf.d/` 下旧的第三方网关配置（如 `888_gate*.conf`、`starsky`、`by-gate` 等），避免 Supervisor 继续拉起旧闭源网关。
- **同步 RSA 密钥（首次部署执行一次）**：在 AradGate 后台「登录器与密钥 → RSA 密钥对」导入 `${GAME_DATA_DIR}/privatekey.pem`（或将 AradGate 导出的 `publickey.pem` 覆盖到 `${GAME_DATA_DIR}/publickey.pem` 后重启 `dnf70`），即可完成登录器与频道验签对齐。
- **自定义替换 `df_game_r` / DP2**：直接替换宿主机 `${GAME_DATA_DIR}/df_game_r`（加可执行权限）或向 `${GAME_DATA_DIR}/dp/` 放入插件后重启频道即可生效。

---

## 3. 客户端目录结构、免改 hosts 与可选 PVF 保护

### 3.1 纯净 ZIP 结构（v1.1+）
默认打包的客户端 ZIP 仅包含：
- `<自定义登录器名>.exe`（默认 `aradgate-launcher.exe`，位于客户端根目录）
- `aradgate/launcher.json`（网关地址、游戏服地址、公告与运行参数）
- `aradgate/aradgate_assist.ini` 与 `aradgate/assist_x86.dll`（启用内辅、PVF 透明加密或「免改 hosts 游戏服重定向」时自动附带）
- `aradgate/background.img`（仅在后台设置了自定义登录器背景时附带）

特性说明：
- **自定义登录器背景**：在后台「登录器与密钥 → 登录器背景」选一张 JPG / PNG / WebP，拖动和缩放后点「应用背景」。登录器每次打开都会向网关核对背景，有变化就下载并缓存到 `aradgate/background.img`，所以**不需要重新打包分发**；点「恢复内置背景」后同样自动换回。旧版登录器没有这个功能，需要重新分发一次。用脚本上传时调用 `PUT /api/v1/ops/launcher/background`，请求体直接放图片（JPEG 或 PNG，不超过 3 MiB，推荐 1040×968）。
- **玩家免改 `hosts`（内置进程级域名重定向）**：在后台「登录器打包」填写 **游戏服地址（`game_host`）**（可填域名如 `game.example.com` 或 IPv4，也可一键填入网关主机名）。开源 `ijl15.dll` 在 `DNF.exe` 进程内通过标准 Winsock IAT Hook 把 `start.dnf.tw` 透明重定向到 `game_host`，**不碰系统 `hosts` 文件、无需管理员权限、不触发杀软误报**，动态 DDNS 域名同样实时生效。
- **默认不暴露 `publickey.pem`**：登录器首次登录时自动从网关静默拉取并写入隐藏属性 `publickey.pem`（如离线分发需要，可在打包页手动勾选「包含 publickey.pem」）。
- **自动无损接管 `ijl15.dll`**：无需玩家手工重命名文件。启动游戏前，登录器会自动检测客户端原有的官方 Intel `ijl15.dll` 并备份为 `ijl15_orig.dll`，再部署代理 `ijl15.dll`；若关闭内辅且未开启 PVF 加密或免改 hosts，会自动从 `ijl15_orig.dll` 无损还原。

### 3.2 可选三档 PVF 保护
在「运维中心 → PVF 发布与回滚 → 客户端 PVF 保护」中可按需切换：
- **`none`（默认）**：直读明文 `Script.pvf`，零侵入。
- **`verify`**：登录器启动游戏前校验本地 `Script.pvf` 的大小与 SHA-256，防止本地魔改。
- **`encrypt`**：服务端 `/game-data/Script.pvf` 始终保持明文，客户端分发版使用 RFC 8439 ChaCha20 原地流式加密（可在后台直接导出加密版或由热更新下发）；玩家登录时由内存下发密钥并由开源 `ijl15.dll` 透明解密（且自动兼容明文 PVF，不会误破坏明文文件）。

### 3.3 `DNF.exe` 版本提示
登录器会在主界面底部提示当前 `DNF.exe` 是候选推荐、未测试还是已知有兼容问题的版本。该检查只作提示，不拦截登录；各版本的哈希与说明见 [游戏客户端兼容性](./client-compatibility.md)。

### 3.4 Mac 玩家
客户端可以通过 CrossOver 在 Mac 上运行，打包时必须填写 `game_host`。安装步骤与已知限制见 [在 Mac 上玩](./mac-crossover.md)。

---

## 4. CDK 礼包兑换

- **后台管理**：在 Web GM 后台「CDK 礼包」（`/gm/cdk`）创建单码或通用码批次，支持物品（含强化/红字增幅/锻造/附魔/时装/宠物）、金币、点券与代币组合奖励，支持批量生成、TXT/CSV 导出、单码作废与兑换流水追踪。
- **玩家兑换入口**：
  1. **网页兑换**：直接把 `http://your-server-host:8080/redeem` 分享给玩家（免管理员权限，玩家输入游戏账号密码查询角色并输码领取）；
  2. **登录器内置兑换**：点击登录器主界面的「CDK 兑换」按钮即可在弹窗内选角领奖。

---

## 5. 验证器丢失紧急恢复

若管理员更换手机或丢失 TOTP 验证器，请在宿主机通过容器 CLI 重置（不提供公网免密重置接口）：

```bash
docker exec -it aradgate aradgate-server reset-totp --username admin
```

终端会打印新的 `otpauth://` 绑定链接与 Secret，并自动吊销旧 Web 会话。

---

## 6. CLI 与 AI Agent Skill 接入

### 6.1 交互式浏览器跳转登录（推荐）
```bash
aradgate login http://your-server-host:8080
```
- 桌面环境自动打开浏览器跳转 `/cli-auth?code=XXXX-XXXX`（SSH/无图形环境会打印链接与确认码）。
- 在浏览器通过 **账号 + 密码 + TOTP** 登录，核对确认码并勾选权限域（Scopes）与有效期后点击批准（登录超过 10 分钟时需再输入一枚动态码）。
- 凭证自动以 `0600` 权限保存到 `~/.config/aradgate/config.json`，支持 `--profile` 管理多套环境，并可在 Web 后台「API Token 与已授权设备」中随时一键吊销。

### 6.2 无头自动化 / `PvfForge` 推送
在 Web 后台（经 TOTP 二次验证）签发带 `ops:pvf` 或对应权限的 API Token 后，通过环境变量使用：
```bash
export ARADGATE_URL=http://your-server-host:8080
export ARADGATE_TOKEN=ag_pat_...
aradgate status --json
```

### 6.3 给 AI Agent 装载 Skill
将仓库中的 `skills/aradgate/SKILL.md` 放入你的 Agent Skill 目录，Agent 即可按内置安全 SOP（先 `item search` 查准物品 ID、尊重离线写库保护、默认过滤假人、破坏性操作先 `--dry-run` 再确认）执行 GM、CDK 与运维任务。
