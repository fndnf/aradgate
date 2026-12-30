# AradGate

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](./LICENSE)

开源、全容器化、零授权门禁、零报毒的 **DNF 70 一体化服务端网关与运维平台**，配套干净的原生 Windows 登录器与开源 0725 客户端内辅。

---

## 界面预览

<table>
  <tr>
    <td align="center" width="50%">
      <img src="./landing/assets/aradgate/01-players-workbench.png" alt="玩家分栏工作台与右侧检查栏" /><br />
      <sub><b>玩家分栏工作台</b> · 列表与右侧检查栏联动，就地充点券 / 发邮件 / 切角色</sub>
    </td>
    <td align="center" width="50%">
      <img src="./landing/assets/aradgate/02-player-bag.png" alt="角色背包编辑与 DNF 品级色" /><br />
      <sub><b>角色背包管理</b> · DNF 品级色与强化/红字芯片、支持空槽添加物品</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="./landing/assets/aradgate/03-pvf-release.png" alt="PVF 发布与物品索引同步" /><br />
      <sub><b>PVF 发布闭环</b> · 归档部署、物品索引同步状态与持久待重启提醒</sub>
    </td>
    <td align="center" width="50%">
      <img src="./landing/assets/aradgate/04-redeem.png" alt="玩家 CDK 礼包兑换页" /><br />
      <sub><b>玩家礼包兑换页（/redeem）</b> · 支持 URL 预填兑换码与奖励明细反馈</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="./landing/assets/aradgate/05-launcher.jpg" alt="Windows 登录器主界面" /><br />
      <sub><b>原生 Windows 登录器</b> · 登录、公告、热更新、CDK 与内辅设置，单文件不加壳</sub>
    </td>
    <td align="center" width="50%">
      <img src="./landing/assets/aradgate/06-launcher-background.png" alt="在网页上更换登录器背景" /><br />
      <sub><b>自定义登录器背景</b> · 网页上裁剪预览，已分发的登录器自动换图</sub>
    </td>
  </tr>
</table>

---

## 核心特性

- **开源登录网关**：账号注册（自动补齐 9 张基础表）、登录、改密、RSA-2048 凭证签发；零云端授权校验、永不过期、无心跳误封号。
- **浏览器 Web 运维台（免 SSH）**：
  - 账号密码 + RFC 6238 TOTP（2FA）强鉴权，支持宿主机紧急重置 `reset-totp`；
  - `Script.pvf` 流式上传、版本归档、原子部署、一键回滚与实时 Docker 频道重启/SSE 日志流（同时兼容「同容器 DB」与「外部独立 DB」双拓扑）；
  - **可选三档客户端 PVF 保护**：默认不加密（`none`），按需开启启动完整性校验（`verify`）或透明 ChaCha20 流式加密（`encrypt`，服务端始终保留明文，客户端登录时内存下发密钥由开源 `ijl15.dll` 无感解密）；
  - **纯净登录器一键打包（免改 `hosts`）**：镜像内置交叉编译的 Windows x64 / ARM64 原生登录器，默认不暴露 `publickey.pem`（登录时静默拉取并隐藏）、配置与内辅收口至 `aradgate/` 子目录、自动无损备份原版 `ijl15.dll` 为 `ijl15_orig.dll`；配置 `game_host` 后可在进程内透明重定向 `start.dnf.tw` 到自定义域名/IP，玩家无需手动修改系统 `hosts`；登录器背景图可在网页上随时更换，已分发的登录器下次打开时自动生效；
  - **开箱即用 Caddy 自动 HTTPS**：提供 [docker/docker-compose.caddy.yml](./docker/docker-compose.caddy.yml) 与 [docker/Caddyfile](./docker/Caddyfile)，填上域名即可自动签发证书并安全反代 Web、SSE 日志流与大文件 PVF 上传；另提供可选的第三方 `1995chen/dnf` 对接示例 [docker/examples/docker-compose.1995chen.yml](./docker/examples/docker-compose.1995chen.yml)（默认自动禁用其内置网关，由 AradGate 完整替代）；
  - 可选非阻塞热更新（默认关闭，秒进登录界面）。
- **完整 Web GM 后台 + CDK 礼包系统**：
  - 本地直读 `Script.pvf` 构建 SQLite FTS5 物品代码索引（无需重复上传）；
  - 账号/角色管理（默认过滤假人）、三级在线写库保护、点券/代币充值与比例设置、单发与批量邮件、活动管理、6 大容器可视背包编辑与 JSON 导入导出、实时操作审计日志；
  - **CDK 礼包兑换**：支持一码一用与通用码、多物品/金币/点券/代币组合奖励、防并发刷单与限流、TXT/CSV 导出；配套独立玩家兑换页 `/redeem` 与登录器内置「CDK 兑换」弹窗。
- **假人系统**：纯 Go 实现 DNF 协议加解密与城镇假人状态机（批量上下线、重启自恢复、站街行走、喊话气泡），与 GM 过滤名单深度打通。
- **`aradgate` CLI + 内置 AI Agent Skill**：支持 `aradgate login` 浏览器跳转 TOTP 设备码授权、多环境 Profile、`--json`、`--dry-run`，开箱即用 [skills/aradgate/SKILL.md](./skills/aradgate/SKILL.md)。
- **干净客户端套件**：不加壳原生 Rust Win32 登录器（Windows x64 / ARM64）+ 纯 C 开源 0725 Win32 x86 `ijl15.dll` 内辅（带特征码保护，支持顺图、自动拾取、仓库、修理、分解、出售、史诗免确认、评分等核心便利功能）。

---

## 3 步快速开始（Docker Compose）

```bash
# 1. 复制并按需修改环境变量（游戏容器名、MySQL 连接、PVF 路径）
cp .env.example .env

# 2. 启动 AradGate（首次构建会自动编译 Web 与双架构 Windows 客户端产物）
GAME_DATA_DIR=/path/to/game/data docker compose -f docker/docker-compose.yml up -d --build
```

3. 浏览器打开 `http://<你的服务器地址>:8080`：
   - **首次初始化**：创建管理员账号并扫码绑定 TOTP（Google Authenticator / 1Password / Bitwarden）；
   - **运维闭环**：在网页上传/部署 `Script.pvf`、查看实时频道日志、触发本地物品索引；
   - **分发客户端**：在「登录器打包」一键生成 Windows x64 / ARM64 ZIP，解压到游戏客户端目录即可开玩（玩家兑换页面位于 `/redeem`）。

完整配置说明（含一体化容器与外部 DB 两种拓扑、CLI 登录与 Agent Skill 接入、TOTP 紧急恢复）请查阅 [部署与使用指南](./docs/deployment.md)。

---

## 文档索引

- 部署与使用指南：[docs/deployment.md](./docs/deployment.md)
- 游戏客户端兼容性：[docs/client-compatibility.md](./docs/client-compatibility.md)
- 在 Mac 上玩（CrossOver）：[docs/mac-crossover.md](./docs/mac-crossover.md)
- 系统技术架构：[docs/architecture.md](./docs/architecture.md)
- OpenAPI 3.1 接口契约：[docs/openapi.yaml](./docs/openapi.yaml)
- AI Agent Skill：[skills/aradgate/SKILL.md](./skills/aradgate/SKILL.md)
- 安全策略与生产加固：[SECURITY.md](./SECURITY.md)

---

## 开源协议与免责声明

- **开源协议**：本项目基于 **[Apache License 2.0](./LICENSE)** 开源（商业友好、附带明确专利授权；二次分发或修改须保留原始版权声明、协议文本及修改说明）。
- **免责声明**：本仓库仅包含开源网关、运维工具与客户端启动器/内辅源码，**不包含任何游戏服务端、客户端本体、数据库文件或版权素材**。本项目仅供技术研究、协议学习与个人单机/好友怀旧交流使用，请勿用于任何商业盈利或侵权用途。
