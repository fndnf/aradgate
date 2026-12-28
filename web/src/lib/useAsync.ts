import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage, isAbort } from "./errors";

export interface AsyncState<T> {
  data: T | undefined;
  error: string | null;
  loading: boolean;
  reload: () => void;
}

export function useAsync<T>(
  load: (signal: AbortSignal) => Promise<T>,
  key: string = "",
  pollMs?: number,
): AsyncState<T> {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [generation, setGeneration] = useState(0);
  const loadRef = useRef(load);
  loadRef.current = load;

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;

    const run = async (background: boolean) => {
      if (!background) setLoading(true);
      try {
        const next = await loadRef.current(controller.signal);
        if (controller.signal.aborted) return;
        setData(next);
        setError(null);
      } catch (err) {
        if (controller.signal.aborted || isAbort(err)) return;
        setError(errorMessage(err));
      }
      setLoading(false);
      schedule();
    };
    const schedule = () => {
      if (!pollMs) return;
      timer = window.setTimeout(() => {
        if (document.visibilityState === "visible") void run(true);
        else schedule();
      }, pollMs);
    };

    void run(false);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [key, generation, pollMs]);

  const reload = useCallback(() => setGeneration((g) => g + 1), []);
  return { data, error, loading, reload };
}
