import {
  ApiError,
  assertNotHtml,
  buildUrl,
  errorFromBody,
  filenameFromDisposition,
  networkError,
  parseJson,
  requestJson,
  send,
} from "./http";
import { bool, first, list, num, obj, optStr, str, strings, time, toDryRunPreview, type Obj } from "./mapping";
import {
  ASSIST_KEYS,
  PVF_PROTECTION_MODES,
  type Actor,
  type ApiToken,
  type AssistDefaults,
  type AuditLog,
  type AuditPage,
  type AuditQuery,
  type ChannelStatus,
  type CliAuthDecision,
  type CliAuthRequestInfo,
  type CreatedToken,
  type CreateTokenRequest,
  type DeployRequest,
  type DownloadedFile,
  type DryRunPreview,
  type LauncherBuildRequest,
  type LauncherConfig,
  type LogLine,
  type LoginRequest,
  type PublicStatus,
  type PvfProtection,
  type PvfProtectionMode,
  type PvfVersion,
  type PvfVersionList,
  type RollbackRequest,
  type RsaStatus,
  type RsaUpdateRequest,
  type SetupBeginRequest,
  type SetupBeginResponse,
  type SetupVerifyRequest,
  type UploadProgress,
} from "./types";

export { ApiError, onUnauthorized } from "./http";

function toActor(raw: unknown): Actor {
  const o = obj(raw);
  const nested = obj(first(o, "actor", "admin", "user"));
  const src = Object.keys(nested).length > 0 ? { ...o, ...nested } : o;
  return {
    type: str(src, "type", "actor_type") || "admin",
    name: str(src, "username", "name", "actor_name") || (typeof o.actor === "string" ? o.actor : "") || "admin",
    scopes: strings(src, "scopes"),
  };
}

function toToken(o: Obj): ApiToken {
  const kind = str(o, "kind", "source", "type").toLowerCase();
  const device = optStr(o, "device_name");
  return {
    id: str(o, "id"),
    name: str(o, "name", "token_name"),
    kind: kind.includes("cli") || kind.includes("device") || (!kind && device) ? "cli" : "api",
    device_name: device,
    scopes: strings(o, "scopes"),
    created_at: time(o, "created_at"),
    expires_at: time(o, "expires_at"),
    last_used_at: time(o, "last_used_at"),
    revoked_at: time(o, "revoked_at"),
  };
}

function toPvfVersion(v: Obj, liveSha = ""): PvfVersion {
  const sha256 = str(v, "sha256").toLowerCase();
  return {
    id: str(v, "id", "version_id"),
    filename: str(v, "filename", "file_name") || "Script.pvf",
    sha256,
    size: num(v, "size", "size_bytes", "file_size") ?? 0,
    note: str(v, "note", "remark"),
    is_live: bool(v, "is_live", "live", "is_active") ?? (liveSha !== "" && sha256 === liveSha),
    created_at: time(v, "created_at", "uploaded_at"),
  };
}

function toPvfVersions(raw: unknown): PvfVersionList {
  const o = obj(raw);
  const live = obj(first(o, "live", "live_pvf", "active"));
  const liveSha = (str(o, "live_sha256", "active_sha256", "live_hash") || str(live, "sha256")).toLowerCase();
  const versions = list(raw, "versions").map((v) => toPvfVersion(v, liveSha));
  return { versions, live_sha256: liveSha || (versions.find((v) => v.is_live)?.sha256 ?? "") };
}

function toChannelStatus(raw: unknown): ChannelStatus {
  const o = obj(raw);
  const c = typeof o.container === "object" && o.container ? obj(o.container) : o;
  const d = obj(first(o, "database", "db", "mysql"));
  const running = bool(c, "running");
  return {
    container: {
      name: str(c, "name", "container_name") || (typeof o.container === "string" ? o.container : ""),
      id: optStr(c, "id", "container_id"),
      image: optStr(c, "image"),
      state: (str(c, "state") || (running === undefined ? str(c, "status") : running ? "running" : "exited")).toLowerCase(),
      status_text: optStr(c, "status_text", "status"),
      health: optStr(c, "health"),
      started_at: time(c, "started_at"),
      error: optStr(c, "error"),
    },
    database: {
      connected: bool(d, "connected", "ok", "healthy") ?? bool(o, "db_connected", "db_ok"),
      topology: optStr(d, "topology", "mode") ?? optStr(o, "topology", "db_topology"),
      latency_ms: num(d, "latency_ms", "ping_ms"),
      error: optStr(d, "error") ?? optStr(o, "db_error"),
    },
    restart_mode: optStr(o, "restart_mode") ?? optStr(obj(o.topology), "restart_mode"),
    pvf_deployed_at: time(o, "pvf_deployed_at"),
    channel_restarted_at: time(o, "channel_restarted_at"),
    restart_needed: bool(o, "restart_needed") ?? false,
  };
}

export const DEFAULT_ASSIST = Object.fromEntries(ASSIST_KEYS.map((k) => [k, true])) as AssistDefaults;

export const DEFAULT_LAUNCHER_EXE = "aradgate-launcher.exe";

function protectionMode(o: Obj, ...keys: string[]): PvfProtectionMode | undefined {
  const mode = str(o, ...keys).toLowerCase();
  return PVF_PROTECTION_MODES.find((m) => m === mode);
}

function toPvfProtection(raw: unknown): PvfProtection {
  const outer = obj(raw);
  const o = { ...outer, ...obj(outer.protection) };
  const mode = protectionMode(o, "mode", "pvf_protection");
  if (!mode) throw new ApiError(200, "BAD_RESPONSE", "服务端没有返回可识别的 PVF 保护模式。");
  const fingerprint = str(o, "key_fingerprint", "fingerprint");
  return {
    mode,
    has_key: bool(o, "has_key") ?? fingerprint !== "",
    key_fingerprint: fingerprint,
    live_plain_sha256: str(o, "live_plain_sha256", "plain_sha256", "live_sha256").toLowerCase(),
    live_encrypted_sha256: str(o, "live_encrypted_sha256", "encrypted_sha256").toLowerCase(),
    live_size_bytes: num(o, "live_size_bytes", "size_bytes", "size"),
  };
}

function toLauncherConfig(raw: unknown): LauncherConfig {
  const outer = obj(raw);
  const o = outer.config ? obj(outer.config) : outer;
  const assist = obj(o.assist_defaults);
  return {
    server_name: str(o, "server_name"),
    gateway_url: str(o, "gateway_url"),
    game_host: str(o, "game_host"),
    announcement: str(o, "announcement"),
    hot_update_enabled: bool(o, "hot_update_enabled") ?? false,
    include_assist: bool(o, "include_assist") ?? true,
    include_publickey: bool(o, "include_publickey") ?? false,
    launcher_exe_name: str(o, "launcher_exe_name") || DEFAULT_LAUNCHER_EXE,
    pvf_protection: protectionMode(o, "pvf_protection"),
    assist_defaults: Object.fromEntries(ASSIST_KEYS.map((k) => [k, bool(assist, k) ?? true])) as AssistDefaults,
    last_built_at: time(o, "last_built_at"),
    rebuild_recommended: bool(o, "rebuild_recommended") ?? false,
    rebuild_reasons: strings(o, "rebuild_reasons"),
  };
}

const FAILED_RESULTS = new Set(["error", "failed", "failure", "fail", "denied", "blocked"]);

function toAuditLog(o: Obj): AuditLog {
  const actor = obj(o.actor);
  const result = str(o, "result", "status");
  const error = optStr(o, "error", "error_message");
  let params = first(o, "params", "params_json", "params_summary", "details");
  if (typeof params === "string") {
    try {
      params = JSON.parse(params);
    } catch {}
  }
  return {
    id: str(o, "id"),
    created_at: time(o, "created_at", "time", "timestamp"),
    actor_type: str(o, "actor_type") || str(actor, "type"),
    actor_name: str(o, "actor_name") || str(actor, "name") || (typeof o.actor === "string" ? o.actor : ""),
    module: str(o, "module"),
    action: str(o, "action"),
    target: str(o, "target"),
    params,
    ok: bool(o, "ok", "success") ?? (!FAILED_RESULTS.has(result.toLowerCase()) && !error),
    result,
    error,
  };
}

function toRsaStatus(raw: unknown): RsaStatus {
  const o = obj(raw);
  const fingerprint = str(o, "fingerprint", "public_key_fingerprint", "publickey_fingerprint");
  return {
    configured: bool(o, "configured", "ready", "exists") ?? fingerprint !== "",
    fingerprint,
    public_key_pem: optStr(o, "public_key_pem", "publickey_pem", "public_key"),
    bits: num(o, "bits", "key_bits", "key_size"),
    updated_at: time(o, "updated_at", "created_at"),
  };
}

const id = encodeURIComponent;

export async function getHealth(signal?: AbortSignal): Promise<void> {
  await send("/healthz", { signal, anonymous: true });
}

export async function getPublicStatus(signal?: AbortSignal): Promise<PublicStatus> {
  const o = obj(await requestJson("/public/status", { signal, anonymous: true }));
  return {
    name: str(o, "name") || "AradGate",
    version: str(o, "version"),
    needs_setup: bool(o, "needs_setup") ?? false,
    restart_mode: optStr(o, "restart_mode"),
  };
}

export async function setupBegin(body: SetupBeginRequest): Promise<SetupBeginResponse> {
  const o = obj(await requestJson("/auth/setup/begin", { method: "POST", json: body, anonymous: true }));
  const res = {
    setup_token: str(o, "setup_token"),
    totp_secret: str(o, "totp_secret"),
    otpauth_uri: str(o, "otpauth_uri"),
  };
  if (!res.setup_token || !res.otpauth_uri) {
    throw new ApiError(200, "BAD_RESPONSE", "服务端没有返回验证器绑定信息，请重试。");
  }
  return res;
}

export async function setupVerify(body: SetupVerifyRequest): Promise<void> {
  await requestJson("/auth/setup/verify", { method: "POST", json: body, anonymous: true });
}

export async function login(body: LoginRequest): Promise<void> {
  await requestJson("/auth/login", { method: "POST", json: body, anonymous: true });
}

export async function logout(): Promise<void> {
  await requestJson("/auth/logout", { method: "POST", anonymous: true });
}

export async function getMe(signal?: AbortSignal): Promise<Actor> {
  return toActor(await requestJson("/auth/me", { signal, anonymous: true }));
}

export async function inspectCliAuth(code: string, signal?: AbortSignal): Promise<CliAuthRequestInfo> {
  const o = obj(await requestJson("/cli-auth/inspect", { query: { code }, signal }));
  return {
    user_code: str(o, "user_code", "code") || code,
    device_name: str(o, "device_name") || "未命名设备",
    requested_scopes: strings(o, "requested_scopes", "scopes"),
    status: str(o, "status") || "pending",
    ip: optStr(o, "ip", "client_ip"),
    created_at: time(o, "created_at"),
    expires_at: time(o, "expires_at"),
  };
}

export async function decideCliAuth(body: CliAuthDecision): Promise<void> {
  await requestJson("/cli-auth/approve", { method: "POST", json: body });
}

export async function listTokens(signal?: AbortSignal): Promise<ApiToken[]> {
  return list(await requestJson("/tokens", { signal }), "tokens").map(toToken);
}

export async function createToken(body: CreateTokenRequest): Promise<CreatedToken> {
  const o = obj(await requestJson("/tokens", { method: "POST", json: body }));
  const token = str(o, "token", "plaintext", "plaintext_token", "secret");
  if (!token) {
    throw new ApiError(201, "BAD_RESPONSE", "Token 已创建，但服务端没有返回明文。请吊销后重新创建。");
  }
  return { token };
}

export async function revokeToken(tokenId: string, totpCode: string): Promise<void> {
  await requestJson(`/tokens/${id(tokenId)}`, {
    method: "DELETE",
    headers: { "X-AradGate-TOTP": totpCode },
  });
}

export async function getRsa(signal?: AbortSignal): Promise<RsaStatus> {
  return toRsaStatus(await requestJson("/ops/rsa", { signal }));
}

export async function updateRsa(body: RsaUpdateRequest): Promise<void> {
  await requestJson("/ops/rsa", { method: "PUT", json: body });
}

export async function getPublicKeyPem(): Promise<string> {
  const res = await send("/gateway/publickey", { anonymous: true, headers: { Accept: "*/*" } });
  assertNotHtml(res);
  return res.text();
}

export async function listPvfVersions(signal?: AbortSignal): Promise<PvfVersionList> {
  return toPvfVersions(await requestJson("/ops/pvf/versions", { signal }));
}

export interface UploadHandle {
  done: Promise<PvfVersion | null>;
  abort: () => void;
}

// XMLHttpRequest because fetch does not report upload progress.
export function uploadPvf(file: File, note: string, onProgress: (p: UploadProgress) => void): UploadHandle {
  const xhr = new XMLHttpRequest();
  const done = new Promise<PvfVersion | null>((resolve, reject) => {
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress({ loaded: e.loaded, total: e.total });
    };
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          const parsed = parseJson(xhr.status, xhr.responseText);
          const v = toPvfVersion(obj(parsed));
          resolve(v.id ? v : null);
        } catch (err) {
          reject(err);
        }
      } else {
        reject(errorFromBody(xhr.status, xhr.responseText, xhr.getResponseHeader("Retry-After")));
      }
    };
    xhr.onerror = () => reject(networkError());
    xhr.onabort = () => reject(new DOMException("Upload aborted", "AbortError"));
  });
  const form = new FormData();
  form.append("note", note);
  form.append("file", file, file.name);
  xhr.open("POST", buildUrl("/ops/pvf/versions"));
  xhr.setRequestHeader("Accept", "application/json");
  xhr.send(form);
  return { done, abort: () => xhr.abort() };
}

export const downloadPvfUrl = (versionId: string): string => buildUrl(`/ops/pvf/versions/${id(versionId)}/download`);

export async function deployPvf(versionId: string, body: Omit<DeployRequest, "dry_run">): Promise<void> {
  await requestJson(`/ops/pvf/versions/${id(versionId)}/deploy`, {
    method: "POST",
    json: { ...body, dry_run: false } satisfies DeployRequest,
  });
}

export async function previewDeployPvf(versionId: string, restartChannel: boolean): Promise<DryRunPreview> {
  return toDryRunPreview(
    await requestJson(`/ops/pvf/versions/${id(versionId)}/deploy`, {
      method: "POST",
      json: { restart_channel: restartChannel, dry_run: true } satisfies DeployRequest,
    }),
  );
}

export async function rollbackPvf(versionId: string, body: RollbackRequest): Promise<void> {
  await requestJson(`/ops/pvf/versions/${id(versionId)}/rollback`, { method: "POST", json: body });
}

export async function getPvfProtection(signal?: AbortSignal): Promise<PvfProtection> {
  return toPvfProtection(await requestJson("/ops/pvf/protection", { signal }));
}

export async function setPvfProtection(mode: PvfProtectionMode): Promise<void> {
  await requestJson("/ops/pvf/protection", { method: "PUT", json: { mode } });
}

export async function rotatePvfKey(): Promise<void> {
  await requestJson("/ops/pvf/protection/rotate-key", { method: "POST", json: { confirm: true } });
}

export const exportEncryptedPvfUrl = (): string => buildUrl("/ops/pvf/export-encrypted");

export async function getChannelStatus(signal?: AbortSignal): Promise<ChannelStatus> {
  return toChannelStatus(await requestJson("/ops/channel/status", { signal }));
}

export async function restartChannel(): Promise<void> {
  await requestJson("/ops/channel/restart", { method: "POST" });
}

function toLogLines(data: string): LogLine[] {
  if (data.startsWith("{")) {
    try {
      const o = obj(JSON.parse(data));
      const text = first(o, "line", "text", "message", "log");
      if (typeof text === "string") return splitLines(text, optStr(o, "stream"));
    } catch {}
  }
  return splitLines(data);
}

const ANSI = /\u001b\[[0-9;?]*[ -/]*[@-~]/g;

function splitLines(text: string, stream?: string): LogLine[] {
  return text
    .replace(ANSI, "")
    .replace(/\r?\n$/, "")
    .split(/\r?\n/)
    .map((t) => ({ text: t, stream }));
}

export async function getChannelLogs(tail = 200, signal?: AbortSignal): Promise<LogLine[]> {
  const res = await send("/ops/channel/logs", {
    query: { follow: false, tail },
    headers: { Accept: "application/json, text/plain" },
    signal,
  });
  assertNotHtml(res);
  const text = await res.text();
  if (res.headers.get("Content-Type")?.includes("json")) {
    const raw = parseJson(res.status, text);
    const lines = Array.isArray(raw) ? raw : first(obj(raw), "lines", "logs", "items");
    if (Array.isArray(lines)) {
      return lines.flatMap((l) => toLogLines(typeof l === "string" ? l : JSON.stringify(l)));
    }
    if (typeof lines === "string") return splitLines(lines);
    return [];
  }
  return text ? splitLines(text) : [];
}

export type LogStreamState = "connecting" | "live" | "reconnecting";

export interface LogStreamHandlers {
  onLines: (lines: LogLine[]) => void;
  onState: (state: LogStreamState, error?: string) => void;
  onResume: () => void;
}

export function streamChannelLogs(tail: number, handlers: LogStreamHandlers): () => void {
  let source: EventSource | null = null;
  let retryTimer: number | undefined;
  let closed = false;
  let openedBefore = false;
  let failures = 0;

  const receive = (e: MessageEvent<unknown>) => {
    if (typeof e.data === "string") handlers.onLines(toLogLines(e.data));
  };

  const connect = () => {
    source = new EventSource(buildUrl("/ops/channel/logs", { follow: true, tail }));
    source.onmessage = receive;
    source.addEventListener("log", receive);
    source.onopen = () => {
      failures = 0;
      handlers.onState("live");
      if (openedBefore) handlers.onResume();
      openedBefore = true;
    };
    source.onerror = () => {
      if (closed) return;
      if (source?.readyState !== EventSource.CLOSED) {
        handlers.onState("reconnecting");
        return;
      }
      // EventSource hides why a stream was refused, so ask the plain endpoint for the reason.
      failures += 1;
      handlers.onState("reconnecting");
      getChannelLogs(1).catch((err: unknown) => {
        if (!closed && err instanceof ApiError) handlers.onState("reconnecting", err.message);
      });
      retryTimer = window.setTimeout(connect, Math.min(30_000, 1000 * 2 ** failures));
    };
  };

  handlers.onState("connecting");
  connect();

  return () => {
    closed = true;
    window.clearTimeout(retryTimer);
    source?.close();
  };
}

export async function getLauncherConfig(signal?: AbortSignal): Promise<LauncherConfig> {
  return toLauncherConfig(await requestJson("/ops/launcher/config", { signal }));
}

export async function saveLauncherConfig({
  pvf_protection: _p,
  last_built_at: _lb,
  rebuild_recommended: _rr,
  rebuild_reasons: _rs,
  ...config
}: LauncherConfig): Promise<void> {
  await requestJson("/ops/launcher/config", { method: "PUT", json: config });
}

/** SHA-256 of the custom launcher background, or "" for the built-in one. */
export async function getLauncherBackground(signal?: AbortSignal): Promise<string> {
  return str(obj(await requestJson("/gateway/config", { signal, anonymous: true })), "background_sha256");
}

export const launcherBackgroundUrl = (sha256: string): string => buildUrl("/gateway/background", { v: sha256 });

export async function setLauncherBackground(image: Blob): Promise<void> {
  await requestJson("/ops/launcher/background", { method: "PUT", blob: image });
}

export async function resetLauncherBackground(): Promise<void> {
  await requestJson("/ops/launcher/background", { method: "DELETE" });
}

export async function buildLauncher(body: LauncherBuildRequest): Promise<DownloadedFile> {
  const res = await send("/ops/launcher/build", {
    method: "POST",
    json: body,
    headers: { Accept: "application/zip, application/json" },
  });
  assertNotHtml(res);
  const blob = await res.blob();
  if (blob.size === 0) throw new ApiError(res.status, "BAD_RESPONSE", "服务端返回了空的安装包。");
  return {
    blob,
    filename: filenameFromDisposition(
      res.headers.get("Content-Disposition"),
      `aradgate-launcher-windows-${body.arch}.zip`,
    ),
  };
}

export async function listAuditLogs(query: AuditQuery, signal?: AbortSignal): Promise<AuditPage> {
  const raw = await requestJson("/audit/logs", { query: { ...query }, signal });
  const o = obj(raw);
  const meta = { ...o, ...obj(first(o, "meta", "pagination")) };
  const items = list(raw, "logs").map(toAuditLog);
  return {
    items,
    page: num(meta, "page") ?? query.page ?? 1,
    page_size: num(meta, "page_size") ?? query.page_size ?? items.length,
    total: num(meta, "total") ?? items.length,
  };
}

export async function exportAuditLogs(query: Pick<AuditQuery, "module" | "target" | "q">): Promise<DownloadedFile> {
  const res = await send("/audit/logs/export", { query, headers: { Accept: "*/*" } });
  assertNotHtml(res);
  return {
    blob: await res.blob(),
    filename: filenameFromDisposition(res.headers.get("Content-Disposition"), "aradgate-audit.jsonl"),
  };
}

export async function importAuditLogs(file: File): Promise<number | undefined> {
  const form = new FormData();
  form.append("file", file, file.name);
  const o = obj(await requestJson("/audit/logs/import", { method: "POST", form }));
  return num(o, "imported", "count", "imported_count");
}

export async function clearAuditLogs(): Promise<void> {
  await requestJson("/audit/logs", { method: "DELETE", query: { confirm: true } });
}

