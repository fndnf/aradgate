export const API_BASE = "/api/v1";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly details?: Record<string, unknown>,
    readonly retryAfterSeconds?: number,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

let unauthorizedListener: (() => void) | null = null;

// A wrong TOTP code also answers 401, so listeners must re-check the session, not assume it ended.
export function onUnauthorized(listener: (() => void) | null) {
  unauthorizedListener = listener;
}

const STATUS_MESSAGES: Record<number, string> = {
  400: "请求内容有误，请检查填写项。",
  401: "登录已失效，请重新登录。",
  403: "当前账号没有执行此操作的权限。",
  404: "服务端没有找到对应的内容或接口。",
  409: "操作与当前状态冲突，请刷新后重试。",
  413: "文件超过了服务端或反向代理允许的大小。",
  429: "尝试次数过多，请稍后再试。",
  502: "网关无法连接到 AradGate 服务。",
  503: "服务暂不可用，请稍后重试。",
  504: "服务端响应超时。",
};

export function errorFromBody(status: number, body: string, retryAfter: string | null): ApiError {
  let code = `HTTP_${status}`;
  let message = "";
  let details: Record<string, unknown> | undefined;
  try {
    const parsed: unknown = JSON.parse(body);
    if (parsed && typeof parsed === "object") {
      const o = parsed as Record<string, unknown>;
      if (typeof o.code === "string") code = o.code;
      if (typeof o.message === "string") message = o.message;
      if (o.details && typeof o.details === "object") details = o.details as Record<string, unknown>;
    }
  } catch {}
  const seconds = retryAfter ? Number(retryAfter) : NaN;
  return new ApiError(
    status,
    code,
    message || STATUS_MESSAGES[status] || `服务端返回错误（HTTP ${status}）。`,
    details,
    Number.isFinite(seconds) ? seconds : undefined,
  );
}

export function networkError(): ApiError {
  return new ApiError(0, "NETWORK", "无法连接到 AradGate 服务，请检查网络或服务是否在运行。");
}

export interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  query?: Record<string, string | number | boolean | undefined>;
  json?: unknown;
  form?: FormData;
  blob?: Blob;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  anonymous?: boolean;
}

export function buildUrl(path: string, query?: RequestOptions["query"]): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query ?? {})) {
    if (value !== undefined && value !== "") params.set(key, String(value));
  }
  const qs = params.toString();
  return `${path.startsWith("/healthz") ? "" : API_BASE}${path}${qs ? `?${qs}` : ""}`;
}

export async function send(path: string, opts: RequestOptions = {}): Promise<Response> {
  const headers: Record<string, string> = { Accept: "application/json", ...opts.headers };
  let body: BodyInit | undefined = opts.form ?? opts.blob;
  if (opts.json !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(opts.json);
  }
  let res: Response;
  try {
    res = await fetch(buildUrl(path, opts.query), {
      method: opts.method ?? "GET",
      headers,
      body,
      signal: opts.signal,
      credentials: "same-origin",
      cache: "no-store",
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw networkError();
  }
  if (!res.ok) {
    if (res.status === 401 && !opts.anonymous) unauthorizedListener?.();
    throw errorFromBody(res.status, await res.text().catch(() => ""), res.headers.get("Retry-After"));
  }
  return res;
}

export function assertNotHtml(res: Response) {
  if (res.headers.get("Content-Type")?.includes("text/html")) {
    throw new ApiError(res.status, "NOT_IMPLEMENTED", "当前服务端版本尚未提供此接口。");
  }
}

export async function requestJson(path: string, opts: RequestOptions = {}): Promise<unknown> {
  const res = await send(path, opts);
  assertNotHtml(res);
  return parseJson(res.status, await res.text());
}

export function parseJson(status: number, text: string): unknown {
  if (!text.trim()) return {};
  try {
    return JSON.parse(text);
  } catch {
    throw new ApiError(status, "BAD_RESPONSE", "服务端返回了无法识别的内容。");
  }
}

export function filenameFromDisposition(header: string | null, fallback: string): string {
  if (!header) return fallback;
  const encoded = /filename\*\s*=\s*UTF-8''([^;]+)/i.exec(header)?.[1];
  if (encoded) {
    try {
      return decodeURIComponent(encoded.trim());
    } catch {}
  }
  return /filename\s*=\s*"?([^";]+)"?/i.exec(header)?.[1]?.trim() || fallback;
}
