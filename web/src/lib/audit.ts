export const AUDIT_MODULE_LABELS: Record<string, string> = {
  ops: "运维",
  gm: "GM",
  bot: "假人",
  cdk: "CDK",
  auth: "认证",
  audit: "审计",
};

export const AUDIT_ACTION_LABELS: Record<string, string> = {
  // ops
  "pvf.upload": "上传 PVF",
  "pvf.deploy": "部署 PVF",
  "pvf.rollback": "回滚 PVF",
  "pvf.download": "下载 PVF",
  "pvf.protection": "切换 PVF 保护模式",
  "pvf.key_generate": "生成 PVF 加密密钥",
  "pvf.rotate_key": "轮换 PVF 加密密钥",
  "pvf.export_encrypted": "导出加密 PVF",
  "channel.restart": "重启游戏频道",
  "launcher.config": "保存登录器配置",
  "launcher.background": "更换登录器背景",
  "launcher.build": "生成登录器安装包",
  "rsa.import": "导入 RSA 密钥",
  "rsa.regenerate": "重新生成 RSA 密钥",

  // auth
  setup: "初始化管理员",
  login: "登录管理台",
  logout: "退出管理台",
  "token.create": "创建 API Token",
  "token.revoke": "吊销 API Token",
  "cli.approve": "批准命令行授权",
  "cli.deny": "拒绝命令行授权",

  // gm - accounts
  "account.password": "修改账号密码",
  "account.ban": "封禁账号",
  "account.unban": "解封账号",
  "account.reset-create-limit": "重置建号限制",
  "account.unlock-nightmare": "开启全图噩梦级",

  // gm - characters
  "character.rename": "修改角色名",
  "character.change-job": "角色转职",
  "character.set-level": "修改角色等级",
  "character.set-pvp-level": "修改 PVP 等级",
  "character.infinite-weight": "开启无限负重",
  "character.unlock-slots": "开启左右槽",
  "character.max-subjob": "副职业满级",
  "character.clear-inventory": "清理角色背包",
  "character.clear-avatar": "清理角色时装",
  "character.clear-creature": "清理角色宠物",

  // gm - cera / mail / events / bag / items
  "cera.ratio": "设置点券换算比例",
  "cera.recharge": "充值点券/代币",
  "cera.init": "初始化点券/代币",
  "cera.online-reward.config": "修改在线自动赠送",
  "cera.online-reward.run": "手动触发在线赠送",
  "cera.online-reward.grant": "定时发放在线点券",
  "mail.send": "发送单人邮件",
  "mail.batch.start": "开始批量发信",
  "mail.batch": "批量发送邮件",
  "mail.prune-claimed": "清空已领取邮件",
  "event.add": "添加游戏活动",
  "event.remove": "停用/删除活动",
  "bag.update": "修改角色背包",
  "bag.import": "导入角色背包",
  "items.index": "构建 PVF 物品索引",

  // cdk
  "batch.create": "新建 CDK 礼包",
  "batch.update": "更新 CDK 礼包",
  "batch.delete": "删除 CDK 礼包",
  "codes.generate": "生成兑换码",
  "codes.export": "导出兑换码",
  "code.revoke": "作废兑换码",
  redeem: "兑换 CDK 礼包",

  // bot
  "config.update": "保存假人配置",
  "roster.save": "保存假人名单",
  "roster.remove": "移除假人",
  start: "假人上线",
  stop: "假人下线",
  say: "假人喊话",

  // audit
  export: "导出操作日志",
  import: "导入操作日志",
  clear: "清空操作日志",
};

export function auditModuleLabel(module: string): string {
  return AUDIT_MODULE_LABELS[module.toLowerCase()] ?? (module || "—");
}

export function auditActionLabel(module: string, action: string): string {
  if (!action) return auditModuleLabel(module);
  const direct = AUDIT_ACTION_LABELS[action];
  if (direct) return direct;
  const scoped = AUDIT_ACTION_LABELS[`${module}.${action}`];
  if (scoped) return scoped;
  return action;
}

/**
 * Parse a player route from audit target text like "uid:18000001 (player00)" or "cid:1001".
 */
export function auditTargetLink(target: string): string | null {
  if (!target) return null;
  const uidMatch = /\buid:(\d+)\b/i.exec(target);
  if (uidMatch) return `/players/${uidMatch[1]}`;
  return null;
}
