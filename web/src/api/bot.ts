import { ApiError, requestJson } from "./http";
import { bool, list, num, obj, optStr, str, strings, time, type Obj } from "./mapping";
import type {
  BotChannelStatus,
  BotConfig,
  BotEntry,
  BotEntryPatch,
  BotOutfit,
  BotPosition,
  BotSayResult,
  BotStartRequest,
  BotState,
  BotStatus,
  BotStopRequest,
  BotZone,
} from "./types";

const STATES: readonly string[] = ["STOP", "INIT", "LOGIN", "RUN", "CLEAN", "WRONG"];

const numbers = (v: unknown): number[] => (Array.isArray(v) ? v.filter((x): x is number => typeof x === "number") : []);

function toZone(o: Obj): BotZone {
  return {
    name: str(o, "name"),
    village: num(o, "village") ?? 0,
    area: num(o, "area") ?? 0,
    x_min: num(o, "x_min") ?? 0,
    x_max: num(o, "x_max") ?? 0,
    y_min: num(o, "y_min") ?? 0,
    y_max: num(o, "y_max") ?? 0,
  };
}

function toConfig(raw: unknown): BotConfig {
  const o = obj(raw);
  return {
    enabled: bool(o, "enabled") ?? false,
    auto_online_on_restart: bool(o, "auto_online_on_restart") ?? false,
    auto_online_count: num(o, "auto_online_count") ?? 0,
    channel_host: str(o, "channel_host"),
    channel_port: num(o, "channel_port") ?? 0,
    ramp_per_sec: num(o, "ramp_per_sec") ?? 1,
    zones: list(o.zones).map(toZone),
    walk_enabled: bool(o, "walk_enabled") ?? false,
    walk_interval_min_sec: num(o, "walk_interval_min_sec") ?? 1,
    walk_interval_max_sec: num(o, "walk_interval_max_sec") ?? 1,
    chat_enabled: bool(o, "chat_enabled") ?? false,
    chat_interval_min_sec: num(o, "chat_interval_min_sec") ?? 5,
    chat_interval_max_sec: num(o, "chat_interval_max_sec") ?? 5,
    phrases: strings(o, "phrases"),
  };
}

function toOutfit(raw: unknown): BotOutfit {
  const o = obj(raw);
  return { equipment: numbers(o.equipment), avatars: numbers(o.avatars), pet: num(o, "pet") ?? 0 };
}

function toPosition(raw: unknown): BotPosition | undefined {
  if (!raw) return undefined;
  const o = obj(raw);
  return { village: num(o, "village") ?? 0, area: num(o, "area") ?? 0, x: num(o, "x") ?? 0, y: num(o, "y") ?? 0 };
}

function toEntry(o: Obj): BotEntry {
  const state = str(o, "state");
  return {
    uid: num(o, "uid") ?? 0,
    charac_no: num(o, "charac_no") ?? 0,
    account_name: str(o, "account_name"),
    charac_name: str(o, "charac_name"),
    group: str(o, "group"),
    charac_slot: num(o, "charac_slot") ?? 0,
    enabled: bool(o, "enabled") ?? false,
    outfit: toOutfit(o.outfit),
    state: STATES.includes(state) ? (state as BotState) : "STOP",
    stopping: bool(o, "stopping") ?? false,
    last_error: optStr(o, "last_error"),
    attempts: num(o, "attempts") ?? 0,
    retry_at: time(o, "retry_at"),
    online_since: time(o, "online_since"),
    position: toPosition(o.position),
  };
}

function toChannel(raw: unknown): BotChannelStatus {
  const o = obj(raw);
  return {
    host: str(o, "host"),
    port: num(o, "port") ?? 0,
    reachable: bool(o, "reachable") ?? false,
    error: optStr(o, "error"),
    checked_at: time(o, "checked_at"),
  };
}

const CODES: Record<string, string> = {
  BOT_ENGINE_DISABLED: "假人引擎未开启，请先打开总开关。",
  BOT_NONE_AVAILABLE: "没有可上线的假人，请检查名单、分组和“允许上线”开关。",
  BOT_NOT_ONLINE: "没有在线的假人，无法喊话。",
};

async function request(...args: Parameters<typeof requestJson>): Promise<unknown> {
  try {
    return await requestJson(...args);
  } catch (err) {
    const text = err instanceof ApiError ? CODES[err.code] : undefined;
    if (!(err instanceof ApiError) || !text) throw err;
    throw new ApiError(err.status, err.code, text, err.details);
  }
}

const REASONS: [RegExp, string][] = [
  [/reason 10\b/, "频道拒绝了登录凭据或角色位置，请检查 RSA 密钥是否与服务端一致，以及角色位置是否正确。"],
  [/reason 11\b/, "频道不认可这个账号 UID。"],
  [/reason 12\b/, "账号在别处登录。"],
  [/reason 26\b/, "账号已被封禁。"],
  [/anti-cheat/, "频道启用了防外挂封包，假人引擎不支持。"],
  [/did not accept the token/, "登录超时，频道没有接受登录凭据。"],
  [/did not enter the town/, "登录超时，角色未能进入城镇，请检查角色位置。"],
  [/no game channel|not a game channel|no cipher keys/, "端口已打开，但频道服务还没有就绪。"],
  [/not reachable|refused|no such host|i\/o timeout|no route/, "连接不上频道。"],
  [/connection was lost/, "与频道的连接中断。"],
];

export function explainBotError(text: string): string {
  return REASONS.find(([pattern]) => pattern.test(text))?.[1] ?? text;
}

export async function getBotStatus(signal?: AbortSignal): Promise<BotStatus> {
  const o = obj(await request("/bot/status", { signal }));
  return {
    enabled: bool(o, "enabled") ?? false,
    online: num(o, "online") ?? 0,
    total: num(o, "total") ?? 0,
    groups: strings(o, "groups"),
    recovering_since: time(o, "recovering_since"),
    channel: toChannel(o.channel),
    config: toConfig(o.config),
    bots: list(o.bots).map(toEntry),
  };
}

export async function saveBotConfig(changes: Partial<BotConfig>): Promise<BotConfig> {
  return toConfig(obj(await request("/bot/config", { method: "PUT", json: changes })).config);
}

export async function startBots(req: BotStartRequest): Promise<number> {
  return num(obj(await request("/bot/start", { method: "POST", json: req })), "started") ?? 0;
}

export async function stopBots(req: BotStopRequest): Promise<number> {
  return num(obj(await request("/bot/stop", { method: "POST", json: req })), "stopped") ?? 0;
}

export async function sayWithBots(text: string, botUids?: number[]): Promise<BotSayResult> {
  const o = obj(await request("/bot/say", { method: "POST", json: { text, bot_uids: botUids } }));
  return { sent: num(o, "sent") ?? 0, failed: list(o.failed).length };
}

export async function saveBotEntry(entry: BotEntryPatch): Promise<{ unverified: boolean }> {
  const o = obj(await request("/bot/roster", { method: "POST", json: entry }));
  return { unverified: str(o, "warning") !== "" };
}

export async function removeBotEntry(uid: number): Promise<void> {
  await request(`/bot/roster/${uid}`, { method: "DELETE" });
}
