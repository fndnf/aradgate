import type { AttachmentKind, BagContainer, GmCharacter, ItemCategory } from "../api/types";

export const ITEM_CATEGORIES: { value: ItemCategory; label: string }[] = [
  { value: "equipment", label: "装备" },
  { value: "stackable", label: "消耗品与材料" },
  { value: "avatar", label: "时装" },
  { value: "creature", label: "宠物" },
  { value: "creature_equip", label: "宠物装备" },
];
export function categoryLabel(category: string): string {
  return ITEM_CATEGORIES.find((c) => c.value === category)?.label ?? category;
}

export const RARITIES = ["普通", "高级", "稀有", "神器", "史诗", "勇者", "传说"];

export const ATTACHMENT_KINDS: { value: AttachmentKind; label: string }[] = [
  { value: "basic", label: "基础物品" },
  { value: "avatar", label: "时装" },
  { value: "creature", label: "宠物" },
  { value: "creature_equip", label: "宠物装备" },
  { value: "gold_only", label: "仅金币" },
];
export function kindForCategory(category: string): AttachmentKind {
  return category === "avatar" || category === "creature" || category === "creature_equip" ? category : "basic";
}
export function categoryForKind(kind: AttachmentKind): ItemCategory | undefined {
  return kind === "avatar" || kind === "creature" || kind === "creature_equip" ? kind : undefined;
}

export const AMPLIFY_OPTIONS = ["无", "体力", "精神", "力量", "智力"];

export const CONTAINER_LABELS: Record<BagContainer, string> = {
  equip: "穿戴栏",
  inventory: "背包",
  creature_equip: "宠物装备",
  cargo: "个人仓库",
  account_cargo: "账号金库",
  creatures: "宠物",
  avatars: "时装",
};

export const JOBS: { name: string; grows: string[] }[] = [
  { name: "鬼剑士", grows: ["剑魂", "鬼泣", "狂战士", "阿修罗"] },
  { name: "格斗家（女）", grows: ["气功师", "散打", "街霸", "柔道家"] },
  { name: "神枪手（男）", grows: ["漫游枪手", "枪炮师", "机械师", "弹药专家"] },
  { name: "魔法师（女）", grows: ["元素师", "召唤师", "战斗法师", "魔道学者"] },
  { name: "圣职者", grows: ["圣骑士", "蓝拳圣使", "驱魔师", "复仇者"] },
  { name: "神枪手（女）", grows: ["漫游枪手", "枪炮师", "机械师", "弹药专家"] },
  { name: "暗夜使者", grows: ["刺客", "死灵术士"] },
  { name: "格斗家（男）", grows: ["气功师", "散打", "街霸", "柔道家"] },
  { name: "魔法师（男）", grows: ["元素爆破师", "冰结师"] },
  { name: "黑暗武士", grows: [] },
  { name: "缔造者", grows: [] },
];
export const GROW_TYPE_PER_AWAKENING = 16;
export const AWAKENINGS = ["未觉醒", "一次觉醒", "二次觉醒"];

export function jobLabel(c: Pick<GmCharacter, "job" | "grow_type" | "job_name">): string {
  if (c.job_name) return c.job_name;
  if (c.job === undefined) return "—";
  const job = JOBS[c.job];
  if (!job) return `职业 ${c.job}`;
  const grow = c.grow_type ?? 0;
  const branch = job.grows[(grow % GROW_TYPE_PER_AWAKENING) - 1];
  const awakening = Math.floor(grow / GROW_TYPE_PER_AWAKENING);
  return `${branch ?? job.name}${awakening > 0 ? `，${AWAKENINGS[awakening] ?? `${awakening} 次觉醒`}` : ""}`;
}

export const formatCount = (n: number | undefined): string => (n === undefined ? "—" : n.toLocaleString("zh-CN"));
