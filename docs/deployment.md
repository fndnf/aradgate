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

## 2. 客户端目录结构、自动接管与可选 PVF 保护

### 2.1 纯净 ZIP 结构（v1.1+）
默认打包的客户端 ZIP 仅包含：
- `<自定义登录器名>.exe`（默认 `aradgate-launcher.exe`，位于客户端根目录）
- `aradgate/launcher.json`（网关地址、公告与运行参数）
- `aradgate/aradgate_assist.ini` 与 `aradgate/assist_x86.dll`（启用内辅或 PVF 透明加密时自动附带）

特性说明：
- **默认不暴露 `publickey.pem`**：登录器首次登录时自动从网关静默拉取并写入隐藏属性 `publickey.pem`（如离线分发需要，可在打包页手动勾选「包含 publickey.pem」）。
- **自动无损接管 `ijl15.dll`**：无需玩家手工重命名文件。启动游戏前，登录器会自动检测客户端原有的官方 Intel `ijl15.dll` 并备份为 `ijl15_orig.dll`，再部署代理 `ijl15.dll`；若关闭内辅且未开启 PVF 加密，会自动从 `ijl15_orig.dll` 无损还原。

### 2.2 可选三档 PVF 保护
在「运维中心 → PVF 发布与回滚 → 客户端 PVF 保护」中可按需切换：
- **`none`（默认）**：直读明文 `Script.pvf`，零侵入。
- **`verify`**：登录器启动游戏前校验本地 `Script.pvf` 的大小与 SHA-256，防止本地魔改。
- **`encrypt`**：服务端 `/game-data/Script.pvf` 始终保持明文，客户端分发版使用 RFC 8439 ChaCha20 原地流式加密（可在后台直接导出加密版或由热更新下发）；玩家登录时由内存下发密钥并由开源 `ijl15.dll` 透明解密（且自动兼容明文 PVF，不会误破坏明文文件）。

---

## 3. CDK 礼包兑换

- **后台管理**：在 Web GM 后台「CDK 礼包」（`/gm/cdk`）创建单码或通用码批次，支持物品（含强化/红字增幅/锻造/附魔/时装/宠物）、金币、点券与代币组合奖励，支持批量生成、TXT/CSV 导出、单码作废与兑换流水追踪。
- **玩家兑换入口**：
  1. **网页兑换**：直接把 `http://your-server-host:8080/redeem` 分享给玩家（免管理员权限，玩家输入游戏账号密码查询角色并输码领取）；
  2. **登录器内置兑换**：点击登录器主界面的「CDK 兑换」按钮即可在弹窗内选角领奖。

---

## 4. 验证器丢失紧急恢复

若管理员更换手机或丢失 TOTP 验证器，请在宿主机通过容器 CLI 重置（不提供公网免密重置接口）：

```bash
docker exec -it aradgate aradgate-server reset-totp --username admin
```

终端会打印新的 `otpauth://` 绑定链接与 Secret，并自动吊销旧 Web 会话。

---

## 5. CLI 与 AI Agent Skill 接入

### 5.1 交互式浏览器跳转登录（推荐）
```bash
aradgate login http://your-server-host:8080
```
- 桌面环境自动打开浏览器跳转 `/cli-auth?code=XXXX-XXXX`（SSH/无图形环境会打印链接与确认码）。
- 在浏览器通过 **账号 + 密码 + TOTP** 登录，核对确认码并勾选权限域（Scopes）与有效期后点击批准（登录超过 10 分钟时需再输入一枚动态码）。
- 凭证自动以 `0600` 权限保存到 `~/.config/aradgate/config.json`，支持 `--profile` 管理多套环境，并可在 Web 后台「API Token 与已授权设备」中随时一键吊销。

### 5.2 无头自动化 / `PvfForge` 推送
在 Web 后台（经 TOTP 二次验证）签发带 `ops:pvf` 或对应权限的 API Token 后，通过环境变量使用：
```bash
export ARADGATE_URL=http://your-server-host:8080
export ARADGATE_TOKEN=ag_pat_...
aradgate status --json
```

### 5.3 给 AI Agent 装载 Skill
将仓库中的 `skills/aradgate/SKILL.md` 放入你的 Agent Skill 目录，Agent 即可按内置安全 SOP（先 `item search` 查准物品 ID、尊重离线写库保护、默认过滤假人、破坏性操作先 `--dry-run` 再确认）执行 GM、CDK 与运维任务。
