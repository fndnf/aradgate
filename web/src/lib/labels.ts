import type { AssistKey, PvfProtectionMode, Scope } from "../api/types";

export const SCOPE_LABELS: Record<Scope, { name: string; detail: string }> = {
  "gm:read": { name: "GM 查询", detail: "查看账号、角色、物品、邮件和背包" },
  "gm:write": { name: "GM 修改", detail: "修改账号与角色、充值、发送邮件、编辑背包" },
  "ops:pvf": { name: "PVF 发布", detail: "上传、下载、部署和回滚 Script.pvf" },
  "ops:channel": { name: "频道控制", detail: "查看状态、重启频道、读取日志" },
  "ops:launcher": { name: "登录器", detail: "修改登录器配置、生成安装包、管理密钥" },
  "bot:manage": { name: "假人管理", detail: "假人配置、批量上下线、喊话" },
  "audit:manage": { name: "审计管理", detail: "导出、导入和清空操作日志" },
};

export const ASSIST_LABELS: Record<AssistKey, string> = {
  enabled: "内辅总开关",
  allow_hotkeys: "允许热键",
  skip_room: "顺图",
  auto_pickup: "自动拾取",
  open_warehouse: "呼出仓库",
  repair_all: "修理",
  repair_equipped: "修理穿戴",
  disassemble: "分解",
  sell: "出售",
  epic_no_confirm: "史诗免确认",
  sss_rating: "评分开关",
};

export const PVF_PROTECTION_LABELS: Record<PvfProtectionMode, { name: string; detail: string }> = {
  none: { name: "不保护", detail: "默认。客户端直接读取明文 Script.pvf。" },
  verify: { name: "完整性校验", detail: "启动游戏前校验本地 Script.pvf 的哈希，防止玩家在本地魔改。" },
  encrypt: {
    name: "透明加密",
    detail:
      "服务端保留明文，分发给客户端的 Script.pvf 使用 ChaCha20 加密。登录时在内存中下发密钥，由开源的 ijl15.dll 无感解密。",
  },
};

export const EXPIRY_OPTIONS = [
  { days: 7, label: "7 天" },
  { days: 30, label: "30 天" },
  { days: 90, label: "90 天" },
  { days: 365, label: "1 年" },
  { days: 0, label: "永不过期" },
];
