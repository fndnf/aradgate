import { page, ROWS, unwrap } from "./gm";
import { ApiError, buildUrl, requestJson } from "./http";
import { first, flag, list, num, obj, optStr, str, time, type Obj } from "./mapping";
import type {
  CdkBatch,
  CdkBatchCreateRequest,
  CdkBatchPatch,
  CdkCode,
  CdkCodeQuery,
  CdkCodeStatus,
  CdkGenerateRequest,
  CdkRedemption,
  CdkRedemptionQuery,
  CdkReward,
  GmPage,
  MailAttachment,
} from "./types";

function toReward(raw: unknown): CdkReward {
  let v = raw;
  if (typeof v === "string") {
    try {
      v = JSON.parse(v);
    } catch {
      v = {};
    }
  }
  const o = obj(v);
  return {
    mail_title: str(o, "mail_title", "title"),
    mail_body: str(o, "mail_body", "body"),
    gold: num(o, "gold") ?? 0,
    cera: num(o, "cera") ?? 0,
    cera_point: num(o, "cera_point") ?? 0,
    items: list(first(o, "items", "attachments") ?? []) as unknown as MailAttachment[],
  };
}

function toBatch(raw: Obj): CdkBatch {
  const o = { ...raw, ...obj(first(raw, "stats", "statistics")) };
  const shared = str(o, "code_mode", "mode") === "shared";
  const limit = num(o, "total_uses_limit") ?? 0;
  return {
    id: num(o, "id", "batch_id") ?? 0,
    name: str(o, "name", "batch_name"),
    description: optStr(o, "description"),
    code_mode: shared ? "shared" : "single_use",
    reward: toReward(first(o, "reward", "reward_json")),
    max_uses_per_account: num(o, "max_uses_per_account") ?? 1,
    total_uses_limit: limit,
    used:
      (shared
        ? num(o, "redemption_count", "redemptions", "redeemed_count", "used_count", "total_used", "used")
        : num(o, "used_codes", "codes_used", "used_count", "redeemed_count", "redemption_count", "used")) ?? 0,
    total: shared
      ? limit || undefined
      : num(o, "total_codes", "codes_total", "code_count", "codes_count", "total"),
    enabled: flag(o, "enabled", "is_enabled") ?? true,
    expires_at: time(o, "expires_at"),
    created_at: time(o, "created_at"),
  };
}

function toCodeStrings(raw: unknown): string[] {
  const o = obj(raw);
  const v = Array.isArray(raw) ? raw : first(o, "codes", "generated_codes", "items");
  if (Array.isArray(v)) return v.map((c) => (typeof c === "string" ? c : str(obj(c), "code"))).filter(Boolean);
  const single = str(o, "code", "custom_code");
  return single ? [single] : [];
}

const CODE_STATES: Record<string, CdkCodeStatus> = {
  used: "used",
  redeemed: "used",
  exhausted: "used",
  revoked: "revoked",
  disabled: "revoked",
};

function toCode(o: Obj): CdkCode {
  const revoked = flag(o, "revoked", "is_revoked") ?? time(o, "revoked_at") !== undefined;
  const used = flag(o, "used", "is_used") ?? false;
  const status = str(o, "status", "state").toLowerCase();
  return {
    code: str(o, "code"),
    status: status ? (CODE_STATES[status] ?? "active") : revoked ? "revoked" : used ? "used" : "active",
    used_count: num(o, "used_count", "use_count", "uses", "redemption_count"),
    created_at: time(o, "created_at"),
  };
}

function toRedemption(o: Obj): CdkRedemption {
  const error = optStr(o, "error", "error_msg", "error_message", "last_error");
  const ok = flag(o, "ok", "success");
  return {
    id: str(o, "id", "redemption_id"),
    created_at: time(o, "redeemed_at", "created_at", "time"),
    code: str(o, "code", "cdk"),
    batch_id: num(o, "batch_id"),
    batch_name: optStr(o, "batch_name"),
    uid: num(o, "uid", "m_id"),
    account: optStr(o, "account_name", "accountname", "account", "username"),
    cid: num(o, "charac_no", "cid") || undefined,
    character: optStr(o, "charac_name", "character_name"),
    status: str(o, "status", "result").toLowerCase() || ((ok ?? !error) ? "success" : "failed"),
    error,
  };
}

export async function listCdkBatches(
  query: { page?: number; page_size?: number } = {},
  signal?: AbortSignal,
): Promise<GmPage<CdkBatch>> {
  const raw = await requestJson("/gm/cdk/batches", { query, signal });
  return page(raw, list(raw, "batches", ...ROWS).map(toBatch), query);
}

export async function createCdkBatch(body: CdkBatchCreateRequest): Promise<{ batch: CdkBatch; codes: string[] }> {
  const raw = await requestJson("/gm/cdk/batches", { method: "POST", json: body });
  return { batch: { ...toBatch(unwrap(raw, "batch")), name: body.name }, codes: toCodeStrings(raw) };
}

export async function getCdkBatch(batchId: number, signal?: AbortSignal): Promise<CdkBatch> {
  return toBatch(unwrap(await requestJson(`/gm/cdk/batches/${batchId}`, { signal }), "batch"));
}

export async function patchCdkBatch(batchId: number, body: CdkBatchPatch): Promise<void> {
  await requestJson(`/gm/cdk/batches/${batchId}`, { method: "PATCH", json: body });
}

export async function deleteCdkBatch(batchId: number): Promise<void> {
  await requestJson(`/gm/cdk/batches/${batchId}`, { method: "DELETE", query: { confirm: true } });
}

export async function listCdkCodes(
  batchId: number,
  query: CdkCodeQuery,
  signal?: AbortSignal,
): Promise<GmPage<CdkCode>> {
  const raw = await requestJson(`/gm/cdk/batches/${batchId}/codes`, { query: { ...query }, signal });
  return page(raw, list(raw, "codes", ...ROWS).map(toCode), query);
}

export async function generateCdkCodes(batchId: number, body: CdkGenerateRequest): Promise<string[]> {
  const raw = await requestJson(`/gm/cdk/batches/${batchId}/codes/generate`, { method: "POST", json: body });
  const codes = toCodeStrings(raw);
  if (codes.length === 0) {
    throw new ApiError(201, "BAD_RESPONSE", "服务端没有返回新的兑换码。请刷新列表确认是否已经生成。");
  }
  return codes;
}

export const exportCdkCodesUrl = (batchId: number, format: "txt" | "csv", status: "active" | "all" = "active"): string =>
  buildUrl(`/gm/cdk/batches/${batchId}/codes/export`, { format, status });

export async function revokeCdkCode(code: string): Promise<void> {
  await requestJson(`/gm/cdk/codes/${encodeURIComponent(code)}/revoke`, { method: "POST", json: {} });
}

export async function listCdkRedemptions(
  query: CdkRedemptionQuery,
  signal?: AbortSignal,
): Promise<GmPage<CdkRedemption>> {
  const raw = await requestJson("/gm/cdk/redemptions", { query: { ...query }, signal });
  return page(raw, list(raw, "redemptions", ...ROWS).map(toRedemption), query);
}
