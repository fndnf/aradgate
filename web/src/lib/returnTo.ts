// URL parsers read `//host` and `/\host` as another origin, so compare origins, not prefixes.
export function safeReturnTo(raw: string | null): string {
  if (!raw || !raw.startsWith("/")) return "/";
  try {
    const url = new URL(raw, window.location.origin);
    if (url.origin !== window.location.origin) return "/";
    if (url.pathname === "/login" || url.pathname === "/setup") return "/";
    return url.pathname + url.search + url.hash;
  } catch {
    return "/";
  }
}

export function withReturnTo(path: string, returnTo: string): string {
  return returnTo === "/" ? path : `${path}?returnTo=${encodeURIComponent(returnTo)}`;
}
