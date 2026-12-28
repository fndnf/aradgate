import { ApiError } from "../api/client";

export function isAbort(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 429 && err.retryAfterSeconds) {
      return `尝试次数过多，请在 ${Math.ceil(err.retryAfterSeconds / 60)} 分钟后重试。`;
    }
    return err.message;
  }
  return err instanceof Error ? err.message : "发生未知错误。";
}
