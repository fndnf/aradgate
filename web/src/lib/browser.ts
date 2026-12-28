// navigator.clipboard is missing outside secure contexts, such as plain HTTP on a LAN address.
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {}
  }
  const active = document.activeElement;
  // Everything outside an open modal dialog is inert, so the textarea must go inside it.
  const host = active?.closest("dialog") ?? document.body;
  const area = document.createElement("textarea");
  area.value = text;
  area.readOnly = true;
  area.style.cssText = "position:fixed;top:0;left:0;opacity:0";
  host.appendChild(area);
  area.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {
    ok = false;
  }
  area.remove();
  if (active instanceof HTMLElement) active.focus();
  return ok;
}

export function isLoopback(value: string): boolean {
  try {
    return /^(localhost|127\.|\[::1\])/.test(new URL(value).hostname);
  } catch {
    return false;
  }
}

export function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  // Revoking immediately cancels the download in some browsers.
  window.setTimeout(() => URL.revokeObjectURL(url), 60_000);
}
