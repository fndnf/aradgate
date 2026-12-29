import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { uploadPvf } from "../api/client";
import type { PvfVersion } from "../api/types";
import { errorMessage, isAbort } from "../lib/errors";
import { useToast } from "./ToastContext";

export interface UploadState {
  phase: "uploading" | "archiving" | "failed";
  filename: string;
  loaded: number;
  total: number;
  bytesPerSecond: number;
  error?: string;
}

interface UploadValue {
  upload: UploadState | null;
  completed: number;
  lastUploaded: PvfVersion | null;
  clearLastUploaded: () => void;
  start: (file: File, note: string) => void;
  cancel: () => void;
  dismiss: () => void;
}

const UploadContext = createContext<UploadValue | null>(null);

export function UploadProvider({ children }: { children: ReactNode }) {
  const notify = useToast();
  const [upload, setUpload] = useState<UploadState | null>(null);
  const [completed, setCompleted] = useState(0);
  const [lastUploaded, setLastUploaded] = useState<PvfVersion | null>(null);
  const abort = useRef<(() => void) | null>(null);

  const start = useCallback(
    (file: File, note: string) => {
      if (abort.current) return;
      let lastTime = performance.now();
      let lastLoaded = 0;
      let speed = 0;
      setLastUploaded(null);
      setUpload({ phase: "uploading", filename: file.name, loaded: 0, total: file.size, bytesPerSecond: 0 });

      const handle = uploadPvf(file, note, ({ loaded, total }) => {
        const now = performance.now();
        const elapsed = (now - lastTime) / 1000;
        if (elapsed >= 0.5) {
          const current = (loaded - lastLoaded) / elapsed;
          speed = speed === 0 ? current : speed * 0.7 + current * 0.3;
          lastTime = now;
          lastLoaded = loaded;
        }
        setUpload({
          phase: loaded >= total ? "archiving" : "uploading",
          filename: file.name,
          loaded,
          total,
          bytesPerSecond: speed,
        });
      });
      abort.current = handle.abort;

      handle.done
        .then((version) => {
          setUpload(null);
          setLastUploaded(version);
          setCompleted((n) => n + 1);
          notify("ok", `${file.name} 已归档，可立即部署`, { to: "/ops/pvf", label: "前往部署" });
        })
        .catch((err: unknown) => {
          if (isAbort(err)) setUpload(null);
          else setUpload((u) => u && { ...u, phase: "failed", error: errorMessage(err) });
        })
        .finally(() => {
          abort.current = null;
        });
    },
    [notify],
  );

  const cancel = useCallback(() => abort.current?.(), []);
  const dismiss = useCallback(() => setUpload(null), []);
  const clearLastUploaded = useCallback(() => setLastUploaded(null), []);

  useEffect(() => () => abort.current?.(), []);

  const active = upload !== null && upload.phase !== "failed";
  useEffect(() => {
    if (!active) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [active]);

  const value = useMemo(
    () => ({ upload, completed, lastUploaded, clearLastUploaded, start, cancel, dismiss }),
    [upload, completed, lastUploaded, clearLastUploaded, start, cancel, dismiss],
  );
  return <UploadContext.Provider value={value}>{children}</UploadContext.Provider>;
}

export function useUpload(): UploadValue {
  const value = useContext(UploadContext);
  if (!value) throw new Error("useUpload must be used inside UploadProvider");
  return value;
}
