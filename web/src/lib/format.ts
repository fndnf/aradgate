import type { Timestamp } from "../api/types";

export function toDate(t: Timestamp | undefined): Date | null {
  if (t === undefined || t === "" || t === 0) return null;
  const d = typeof t === "number" ? new Date(t < 1e12 ? t * 1000 : t) : new Date(t);
  // Go's zero time serialises as year 1.
  return Number.isNaN(d.getTime()) || d.getFullYear() < 2000 ? null : d;
}

const dateTime = new Intl.DateTimeFormat("zh-CN", {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

export function formatTime(t: Timestamp | undefined, empty = "—"): string {
  const d = toDate(t);
  return d ? dateTime.format(d) : empty;
}

const relative = new Intl.RelativeTimeFormat("zh-CN", { numeric: "auto" });

export function formatRelative(t: Timestamp | undefined, empty = "—"): string {
  const d = toDate(t);
  if (!d) return empty;
  const s = (d.getTime() - Date.now()) / 1000;
  const abs = Math.abs(s);
  if (abs < 60) return s <= 0 ? "刚刚" : "1 分钟内";
  if (abs < 3600) return relative.format(Math.trunc(s / 60), "minute");
  if (abs < 86400) return relative.format(Math.trunc(s / 3600), "hour");
  return relative.format(Math.trunc(s / 86400), "day");
}

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  const v = n / 1024 ** i;
  return `${v.toFixed(i === 0 || v >= 100 ? 0 : 1)} ${units[i]}`;
}

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "—";
  const s = Math.ceil(seconds);
  if (s < 60) return `${s} 秒`;
  if (s < 3600) return `${Math.floor(s / 60)} 分 ${s % 60} 秒`;
  return `${Math.floor(s / 3600)} 小时 ${Math.floor((s % 3600) / 60)} 分`;
}
