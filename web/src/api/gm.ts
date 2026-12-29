import { toDate } from "../lib/format";
import { ApiError, assertNotHtml, filenameFromDisposition, requestJson, send } from "./http";
import { bool, first, flag, list, num, obj, optStr, str, strings, time, toDryRunPreview, type Obj } from "./mapping";
import type {
  AccountMode,
  BagContainer,
  BagContents,
  BagImportPreview,
  BagImportRequest,
  BagSlotItem,
  BagUpdateRequest,
  BanRequest,
  BatchMailPreview,
  BatchMailRequest,
  BatchMailResult,
  CeraBalance,
  CeraRatio,
  CeraRechargeRequest,
  CharacterAction,
  CharacterMode,
  DownloadedFile,
  DryRunPreview,
  EventPreset,
  GameEvent,
  GameEventRequest,
  GmAccount,
  GmAccountDetail,
  GmCharacter,
  GmItem,
  GmMail,
  GmPage,
  GmQuery,
  ItemIndexStatus,
  ItemQuery,
  MailContent,
  MailQuery,
  OnlineRewardConfig,
  OnlineRewardRun,
  OnlineRewardStatus,
  Timestamp,
} from "./types";

export const ROWS = ["list", "data", "rows", "results", "records"];

export function page<T>(raw: unknown, items: T[], query: { page?: number; page_size?: number } = {}): GmPage<T> {
  const o = obj(raw);
  const meta = { ...o, ...obj(first(o, "meta", "pagination")) };
  const total = num(meta, "total", "total_count") ?? items.length;
  const size = num(meta, "page_size") ?? query.page_size ?? items.length;
  return {
    items,
    page: num(meta, "page") ?? query.page ?? 1,
    page_size: items.length >= total ? Math.max(size, items.length) : size,
    total,
  };
}

export function unwrap(raw: unknown, ...keys: string[]): Obj {
  const o = obj(raw);
  const inner = obj(first(o, ...keys));
  return Object.keys(inner).length > 0 ? { ...o, ...inner } : o;
}

const PERMANENT_BAN_MIN_YEAR = 2037;

function isPermanentBanEnd(until: Timestamp | undefined): boolean | undefined {
  const d = toDate(until);
  return d ? d.getFullYear() >= PERMANENT_BAN_MIN_YEAR : undefined;
}

function online(o: Obj): boolean | undefined {
  const status = str(o, "online_status").toLowerCase();
  return flag(o, "online", "is_online", "login_status") ?? (status ? status === "online" : undefined);
}

const channel = (o: Obj) => {
  const c = first(o, "channel", "channel_name", "online_channel", "channel_no", "login_channel");
  return typeof c === "object" ? optStr(obj(c), "name", "no", "id") : c === undefined || c === 0 ? undefined : String(c);
};

function toAccount(o: Obj): GmAccount {
  const nested = first(o, "ban", "punish", "ban_info");
  const ban = obj(nested);
  const cera = obj(first(o, "cera_info", "balance"));
  const banUntil = time(o, "ban_until", "ban_end_time", "banned_until") ?? time(ban, "end_time", "until", "expires_at");
  return {
    uid: num(o, "uid", "UID", "m_id", "account_id") ?? 0,
    name: str(o, "accountname", "account_name", "account", "username", "name"),
    ip: optStr(o, "last_login_ip", "login_ip", "last_ip", "ip"),
    online: online(o),
    channel: channel(o),
    is_bot: flag(o, "is_bot", "bot") ?? false,
    banned:
      flag(o, "banned", "is_banned") ??
      flag(ban, "active", "banned", "is_banned", "apply_flag") ??
      (typeof nested === "boolean" ? nested : str(o, "status").toLowerCase() === "banned"),
    ban_reason: optStr(o, "ban_reason") ?? optStr(ban, "reason", "ban_reason"),
    ban_until: banUntil,
    ban_permanent: flag(ban, "permanent") ?? flag(o, "ban_permanent", "permanent") ?? isPermanentBanEnd(banUntil),
    cera: num(o, "cera") ?? num(cera, "cera"),
    cera_point: num(o, "cera_point") ?? num(cera, "cera_point"),
    character_count:
      num(o, "character_count", "charac_count", "characters_count") ??
      (Array.isArray(o.characters) ? o.characters.length : undefined),
    qq: optStr(o, "qq"),
    created_at: time(o, "created_at", "reg_date", "create_time"),
    last_login_at: time(o, "last_login_at", "last_login_time", "login_time", "last_login"),
  };
}

export function toCharacter(o: Obj): GmCharacter {
  return {
    cid: num(o, "cid", "charac_no", "character_id") ?? 0,
    uid: num(o, "uid", "m_id", "account_id") ?? 0,
    account: str(o, "accountname", "account_name", "account"),
    name: str(o, "charac_name", "character_name", "name"),
    level: num(o, "level", "lev"),
    job: num(o, "job"),
    grow_type: num(o, "grow_type"),
    job_name: optStr(o, "job_name", "grow_type_name"),
    pvp_grade: num(o, "pvp_grade", "pvp_level"),
    online: online(o),
    channel: channel(o),
    is_bot: flag(o, "is_bot", "bot") ?? false,
  };
}

function toItem(o: Obj): GmItem {
  return {
    item_id: num(o, "item_id", "id", "code") ?? 0,
    name: str(o, "name", "item_name"),
    category: str(o, "category", "kind", "type"),
    sub_category: optStr(o, "sub_category", "subcategory"),
    rarity: num(o, "rarity"),
    level: num(o, "level", "minimum_level"),
    pvf_path: optStr(o, "pvf_path", "path"),
  };
}

const INDEX_STATES: Record<string, ItemIndexStatus["state"]> = {
  running: "running",
  indexing: "running",
  started: "running",
  pending: "running",
  queued: "running",
  done: "done",
  completed: "done",
  success: "done",
  failed: "failed",
  error: "failed",
};

function toIndexStatus(raw: unknown): ItemIndexStatus {
  const outer = obj(raw);
  const o = { ...outer, ...obj(first(outer, "job", "index")), ...obj(outer.stats) };
  const error = optStr(o, "error", "error_message", "last_error");
  const running = bool(o, "running", "in_progress");
  const state = running
    ? "running"
    : (INDEX_STATES[str(o, "status", "state").toLowerCase()] ?? (error ? "failed" : "idle"));
  const total = num(o, "total", "total_items", "item_count", "indexed");
  const processed = num(o, "processed", "current") ?? (state === "running" ? num(o, "indexed") : undefined);
  const percent = num(o, "percent", "progress_percent");
  const progress = num(o, "progress");
  const ratio =
    percent !== undefined
      ? percent / 100
      : progress !== undefined
        ? progress > 1
          ? progress / 100
          : progress
        : processed !== undefined && total
          ? processed / total
          : null;
  const counts = first(o, "categories", "by_category", "category_counts");
  return {
    state,
    progress: ratio === null ? null : Math.min(1, Math.max(0, ratio)),
    phase: optStr(o, "phase", "stage", "message"),
    processed,
    total,
    added: num(o, "added", "inserted", "new"),
    updated: num(o, "updated", "changed"),
    removed: num(o, "removed", "deleted"),
    skipped: bool(o, "skipped") ?? false,
    pvf_sha256: optStr(o, "pvf_sha256", "pvf_hash", "sha256", "hash"),
    categories: Array.isArray(counts)
      ? counts.map(obj).map((c) => ({ name: str(c, "category", "name"), count: num(c, "count", "total") ?? 0 }))
      : Object.entries(obj(counts)).flatMap(([name, count]) => (typeof count === "number" ? [{ name, count }] : [])),
    started_at: time(o, "started_at"),
    finished_at: time(o, "finished_at", "completed_at", "indexed_at", "updated_at"),
    error,
  };
}

function toMail(o: Obj, filter: MailQuery["filter"]): GmMail {
  const status = str(o, "status").toLowerCase();
  const received = time(o, "receive_time", "received_at", "claimed_at", "read_at");
  const read =
    flag(o, "read", "is_read", "claimed", "is_claimed", "received") ??
    (status ? ["read", "claimed", "received"].includes(status) : filter === "all" ? undefined : filter === "read");
  return {
    id: str(o, "postal_id", "id", "mail_id"),
    cid: num(o, "charac_no", "receive_charac_no", "receiver_charac_no", "cid") ?? 0,
    character: str(o, "charac_name", "receive_charac_name", "receiver_name", "recipient", "receiver"),
    sender: optStr(o, "send_charac_name", "sender_name", "sender"),
    title: optStr(o, "title", "letter_title", "subject"),
    item_id: num(o, "item_id"),
    item_name: optStr(o, "item_name"),
    item_rarity: num(o, "item_rarity", "rarity"),
    count: num(o, "count", "item_count", "quantity"),
    upgrade: num(o, "upgrade"),
    amplify_option: num(o, "amplify_option"),
    amplify_value: num(o, "amplify_value"),
    seperate_upgrade: num(o, "seperate_upgrade", "separate_upgrade"),
    seal_flag: flag(o, "seal_flag"),
    gold: num(o, "gold"),
    read,
    sent_at: time(o, "sent_at", "occ_time", "send_time", "created_at", "reg_date"),
    received_at: received,
  };
}

function toEventFields(o: Obj) {
  return {
    event_type: num(o, "event_type", "type", "code") ?? 0,
    parameter1: num(o, "parameter1", "param1") ?? 0,
    parameter2: num(o, "parameter2", "param2") ?? 0,
    expl: str(o, "expl", "description", "detail", "explain"),
  };
}

function toBagItem(o: Obj): BagSlotItem {
  return {
    slot: num(o, "slot", "slot_index") ?? 0,
    ui_id: num(o, "ui_id"),
    item_id: num(o, "item_id", "it_id") ?? 0,
    item_name: optStr(o, "item_name", "name"),
    item_rarity: num(o, "item_rarity", "rarity"),
    item_type: num(o, "item_type"),
    count: num(o, "count") ?? 1,
    upgrade: num(o, "upgrade"),
    amplify_option: num(o, "amplify_option"),
    amplify_value: num(o, "amplify_value"),
    seperate_upgrade: num(o, "seperate_upgrade", "separate_upgrade"),
    endurance: num(o, "endurance"),
    enchant_card_id: num(o, "enchant_card_id"),
    seal_flag: flag(o, "seal_flag"),
    raw_hex: optStr(o, "raw_hex"),
  };
}

export interface OnlineConflict {
  message: string;
  channel?: string;
  character?: string;
}

export function onlineConflict(err: unknown): OnlineConflict | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null;
  const d = obj(err.details);
  const hasNoErrorCode = err.code === "HTTP_409";
  if (!/ONLINE/i.test(err.code) && !hasNoErrorCode && flag(d, "online") !== true) return null;
  return {
    message: err.message,
    channel: channel(d),
    character: optStr(d, "charac_name", "character_name", "name"),
  };
}

export function outcomeUnknown(err: unknown): boolean {
  return err instanceof ApiError && [0, 502, 504].includes(err.status);
}

export async function startItemIndex(): Promise<void> {
  await requestJson("/gm/items/index", { method: "POST", json: {} });
}

export async function getItemIndex(signal?: AbortSignal): Promise<ItemIndexStatus> {
  return toIndexStatus(await requestJson("/gm/items/index", { signal }));
}

export async function searchItems(query: ItemQuery, signal?: AbortSignal): Promise<GmPage<GmItem>> {
  const raw = await requestJson("/gm/items/search", { query: { ...query }, signal });
  return page(raw, list(raw, ...ROWS).map(toItem), query);
}

export async function listAccounts(query: GmQuery<AccountMode>, signal?: AbortSignal): Promise<GmPage<GmAccount>> {
  const raw = await requestJson("/gm/accounts", { query: { ...query }, signal });
  return page(raw, list(raw, "accounts", ...ROWS).map(toAccount), query);
}

export async function getAccount(uid: number, signal?: AbortSignal): Promise<GmAccountDetail> {
  const o = unwrap(await requestJson(`/gm/accounts/${uid}`, { signal }), "account");
  const account = toAccount(o);
  const characters = list(first(o, "characters", "characs") ?? []).map((c) => {
    const character = toCharacter(c);
    return { ...character, uid: character.uid || uid, account: character.account || account.name };
  });
  return { ...account, uid: account.uid || uid, characters };
}

export async function setAccountPassword(uid: number, password: string): Promise<void> {
  await requestJson(`/gm/accounts/${uid}/password`, { method: "POST", json: { password } });
}

export async function setAccountBan(uid: number, body: BanRequest): Promise<void> {
  await requestJson(`/gm/accounts/${uid}/ban`, { method: "POST", json: body });
}

export async function resetCreateLimit(uid: number): Promise<void> {
  await requestJson(`/gm/accounts/${uid}/reset-create-limit`, { method: "POST", json: {} });
}

export async function unlockNightmare(uid: number): Promise<void> {
  await requestJson(`/gm/accounts/${uid}/unlock-nightmare`, { method: "POST", json: {} });
}

export async function listCharacters(
  query: GmQuery<CharacterMode>,
  signal?: AbortSignal,
): Promise<GmPage<GmCharacter>> {
  const raw = await requestJson("/gm/characters", { query: { ...query }, signal });
  return page(raw, list(raw, "characters", ...ROWS).map(toCharacter), query);
}

export async function runCharacterAction(
  cid: number,
  { action, params }: CharacterAction,
  forceOnline: boolean,
): Promise<void> {
  await requestJson(`/gm/characters/${cid}/actions/${action}`, {
    method: "POST",
    json: { force_online: forceOnline, dry_run: false, params: params ?? {} },
  });
}

export async function previewCharacterAction(
  cid: number,
  { action, params }: CharacterAction,
  signal?: AbortSignal,
): Promise<DryRunPreview> {
  return toDryRunPreview(
    await requestJson(`/gm/characters/${cid}/actions/${action}`, {
      method: "POST",
      json: { force_online: false, dry_run: true, params: params ?? {} },
      signal,
    }),
  );
}

export async function getCeraRatio(signal?: AbortSignal): Promise<CeraRatio | null> {
  const o = unwrap(await requestJson("/gm/cera/ratio", { signal }), "ratio", "config");
  const cera = num(o, "cera_per_unit", "cera_ratio", "cera");
  const point = num(o, "cera_point_per_unit", "cera_point_ratio", "cera_point");
  return cera === undefined && point === undefined ? null : { cera_per_unit: cera ?? 0, cera_point_per_unit: point ?? 0 };
}

export async function saveCeraRatio(ratio: CeraRatio): Promise<void> {
  await requestJson("/gm/cera/ratio", { method: "PUT", json: ratio });
}

export async function rechargeCera(body: CeraRechargeRequest): Promise<void> {
  await requestJson("/gm/cera/recharge", { method: "POST", json: body });
}

export async function initCera(uid: number): Promise<CeraBalance> {
  const o = unwrap(await requestJson("/gm/cera/init", { method: "POST", json: { uid } }), "balance", "account");
  return { cera: num(o, "cera"), cera_point: num(o, "cera_point") };
}

function toOnlineRewardRun(o: Obj): OnlineRewardRun {
  return {
    ran_at: time(o, "ran_at"),
    online_accounts: num(o, "online_accounts") ?? 0,
    awarded: num(o, "awarded") ?? 0,
    failed: num(o, "failed") ?? 0,
    cera: num(o, "cera") ?? 0,
    cera_point: num(o, "cera_point") ?? 0,
    error: optStr(o, "error"),
  };
}

function toOnlineRewardStatus(raw: unknown): OnlineRewardStatus {
  const o = obj(raw);
  const cfg = obj(o.config);
  const last = o.last_run && typeof o.last_run === "object" ? toOnlineRewardRun(obj(o.last_run)) : null;
  return {
    config: {
      enabled: bool(cfg, "enabled") ?? false,
      interval_minutes: num(cfg, "interval_minutes") ?? 10,
      cera: num(cfg, "cera") ?? 0,
      cera_point: num(cfg, "cera_point") ?? 0,
      exclude_bots: bool(cfg, "exclude_bots") ?? true,
    },
    running: bool(o, "running") ?? false,
    next_run_at: time(o, "next_run_at"),
    last_run: last,
    total_runs: num(o, "total_runs") ?? 0,
    total_awards: num(o, "total_awards") ?? 0,
    total_cera: num(o, "total_cera") ?? 0,
    total_cera_point: num(o, "total_cera_point") ?? 0,
  };
}

export async function getOnlineReward(signal?: AbortSignal): Promise<OnlineRewardStatus> {
  return toOnlineRewardStatus(await requestJson("/gm/cera/online-reward", { signal }));
}

export async function saveOnlineReward(config: Partial<OnlineRewardConfig>): Promise<OnlineRewardStatus> {
  return toOnlineRewardStatus(await requestJson("/gm/cera/online-reward", { method: "PUT", json: config }));
}

export async function previewOnlineRewardRun(signal?: AbortSignal): Promise<DryRunPreview> {
  return toDryRunPreview(
    await requestJson("/gm/cera/online-reward/run", { method: "POST", json: { dry_run: true }, signal }),
  );
}

export async function runOnlineReward(): Promise<OnlineRewardRun> {
  return toOnlineRewardRun(obj(await requestJson("/gm/cera/online-reward/run", { method: "POST", json: {} })));
}

export async function sendMail(cid: number, mail: MailContent): Promise<void> {
  await requestJson("/gm/mail/send", { method: "POST", json: { charac_no: cid, ...mail } });
}

export async function previewBatchMail(body: BatchMailRequest): Promise<BatchMailPreview> {
  const raw = await requestJson("/gm/mail/batch", { method: "POST", json: { ...body, dry_run: true } });
  const o = obj(raw);
  const all = { ...o, ...obj(o.preview) };
  const affected = num(o, "affected_count");
  const players =
    num(all, "player_count", "players", "character_count", "characters", "recipient_count", "recipients", "target_count") ??
    affected;
  if (players === undefined) {
    throw new ApiError(200, "BAD_RESPONSE", "预演没有返回影响人数，已停止发送。");
  }
  return {
    players,
    mails: num(all, "mail_count", "mails", "total_mails", "mails_count") ?? players * body.attachments.length,
    warnings: strings(o, "warnings"),
  };
}

export async function sendBatchMail(body: BatchMailRequest): Promise<BatchMailResult> {
  const raw = await requestJson("/gm/mail/batch", { method: "POST", json: { ...body, dry_run: false } });
  const o = { ...obj(raw), ...obj(first(obj(raw), "summary", "result")) };
  const rows = first(o, "failures", "errors", "failed_items", "failed");
  const failures = (Array.isArray(rows) ? rows : []).map((row) => {
    const f = obj(row);
    return {
      cid: num(f, "charac_no", "cid") ?? 0,
      name: str(f, "charac_name", "name"),
      error: typeof row === "string" ? row : str(f, "error", "message", "reason"),
    };
  });
  return {
    sent: num(o, "sent", "succeeded", "success_count", "sent_count", "success"),
    failed: num(o, "failed_count", "failed", "failure_count") ?? (failures.length > 0 ? failures.length : undefined),
    failures,
  };
}

export async function listMail(query: MailQuery, signal?: AbortSignal): Promise<GmPage<GmMail>> {
  const raw = await requestJson("/gm/mail", { query: { ...query }, signal });
  return page(raw, list(raw, "mails", ...ROWS).map((o) => toMail(o, query.filter)), query);
}

export async function previewPruneMail(signal?: AbortSignal): Promise<DryRunPreview> {
  return toDryRunPreview(
    await requestJson("/gm/mail/prune-claimed", { method: "POST", json: { dry_run: true }, signal }),
  );
}

export async function pruneMail(): Promise<number | undefined> {
  const o = obj(await requestJson("/gm/mail/prune-claimed", { method: "POST", json: { dry_run: false } }));
  return num(o, "pruned", "pruned_count", "deleted", "deleted_count", "affected_count", "count");
}

export async function listEventPresets(signal?: AbortSignal): Promise<EventPreset[]> {
  return list(await requestJson("/gm/events/presets", { signal }), "presets", ...ROWS).map((o, i) => ({
    ...toEventFields(o),
    id: str(o, "id", "key", "preset") || String(i),
    name: str(o, "name", "title", "label") || str(o, "expl", "description"),
    server_id: num(o, "server_id"),
  }));
}

export async function listEvents(signal?: AbortSignal): Promise<GameEvent[]> {
  return list(await requestJson("/gm/events", { signal }), "events", ...ROWS).map((o) => ({
    ...toEventFields(o),
    log_id: num(o, "log_id", "id") ?? 0,
    name: optStr(o, "name", "event_name", "title"),
    server_id: num(o, "server_id") ?? 0,
    active: flag(o, "active", "is_active", "enabled", "event_flag") ?? true,
    started_at: time(o, "start_time", "started_at", "occ_time", "created_at"),
    ends_at: time(o, "end_time", "ends_at"),
  }));
}

export async function addEvent(body: GameEventRequest): Promise<void> {
  await requestJson("/gm/events", { method: "POST", json: body });
}

export async function removeEvent(logId: number): Promise<void> {
  await requestJson(`/gm/events/${logId}`, { method: "DELETE" });
}

export async function getBag(cid: number, container: BagContainer, signal?: AbortSignal): Promise<BagContents> {
  const raw = await requestJson(`/gm/characters/${cid}/bag/${container}`, { signal });
  const o = unwrap(raw, "container");
  return {
    items: list(Array.isArray(raw) ? raw : o, "slots", ...ROWS)
      .map(toBagItem)
      .filter((i) => i.item_id !== 0),
    capacity: num(o, "capacity", "slot_count", "total_slots"),
  };
}

export async function updateBag(cid: number, container: BagContainer, body: BagUpdateRequest): Promise<void> {
  await requestJson(`/gm/characters/${cid}/bag/${container}`, { method: "PUT", json: body });
}

export async function exportBag(cid: number, container: BagContainer | "all"): Promise<DownloadedFile> {
  const res = await send(`/gm/characters/${cid}/bag/export`, { query: { container } });
  assertNotHtml(res);
  return {
    blob: await res.blob(),
    filename: filenameFromDisposition(
      res.headers.get("Content-Disposition"),
      `aradgate-bag-${cid}-${container}.json`,
    ),
  };
}

export async function previewBagImport(
  cid: number,
  bundle: Record<string, unknown>,
  forceOnline: boolean,
): Promise<BagImportPreview> {
  const raw = await requestJson(`/gm/characters/${cid}/bag/import`, {
    method: "POST",
    json: { bundle, dry_run: true, force_online: forceOnline } satisfies BagImportRequest,
  });
  const o = obj(raw);
  const errors = [...strings(o, "errors"), ...strings(obj(o.preview), "errors")];
  if (errors.length === 0 && bool(o, "valid") === false) errors.push("服务端判定这份文件无效，但没有给出原因。");
  return { ...toDryRunPreview(raw), errors };
}

export async function importBag(cid: number, bundle: Record<string, unknown>, forceOnline: boolean): Promise<void> {
  await requestJson(`/gm/characters/${cid}/bag/import`, {
    method: "POST",
    json: { bundle, dry_run: false, force_online: forceOnline } satisfies BagImportRequest,
  });
}
