
import type { DryRunPreview, Timestamp } from "./types";

export type Obj = Record<string, unknown>;

export const obj = (v: unknown): Obj => (v && typeof v === "object" && !Array.isArray(v) ? (v as Obj) : {});

// openapi.yaml has almost no response schemas, so readers take the first present of several key names.
export function first(o: Obj, ...keys: string[]): unknown {
  for (const k of keys) if (o[k] !== undefined && o[k] !== null) return o[k];
  return undefined;
}
export function str(o: Obj, ...keys: string[]): string {
  const v = first(o, ...keys);
  return typeof v === "string" || typeof v === "number" ? String(v) : "";
}
export const optStr = (o: Obj, ...keys: string[]): string | undefined => str(o, ...keys) || undefined;
export function num(o: Obj, ...keys: string[]): number | undefined {
  for (const k of keys) {
    const v = o[k];
    const n = typeof v === "string" && v.trim() ? Number(v) : v;
    if (typeof n === "number" && Number.isFinite(n)) return n;
  }
  return undefined;
}
export function bool(o: Obj, ...keys: string[]): boolean | undefined {
  const v = first(o, ...keys);
  return typeof v === "boolean" ? v : undefined;
}
export function flag(o: Obj, ...keys: string[]): boolean | undefined {
  const v = first(o, ...keys);
  if (typeof v === "boolean") return v;
  return typeof v === "number" ? v !== 0 : undefined;
}
export function time(o: Obj, ...keys: string[]): Timestamp | undefined {
  const v = first(o, ...keys);
  return typeof v === "string" || typeof v === "number" ? v || undefined : undefined;
}
export function strings(o: Obj, ...keys: string[]): string[] {
  const v = first(o, ...keys);
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
}
export function list(raw: unknown, ...keys: string[]): Obj[] {
  const v = Array.isArray(raw) ? raw : first(obj(raw), "items", ...keys);
  return Array.isArray(v) ? v.map(obj) : [];
}

export function toDryRunPreview(raw: unknown): DryRunPreview {
  const o = obj(raw);
  return {
    dry_run: true,
    action: str(o, "action"),
    affected_count: num(o, "affected_count", "affected", "count") ?? 0,
    warnings: strings(o, "warnings"),
    preview: o.preview ? obj(o.preview) : undefined,
  };
}
