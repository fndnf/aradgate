import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import * as api from "../api/client";
import type { Actor, PublicStatus } from "../api/types";
import { errorMessage } from "../lib/errors";

export type AuthPhase = "loading" | "unreachable" | "setup" | "anonymous" | "authenticated";

interface AuthValue {
  phase: AuthPhase;
  actor: Actor | null;
  server: PublicStatus | null;
  error: string | null;
  refresh: () => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [phase, setPhase] = useState<AuthPhase>("loading");
  const [actor, setActor] = useState<Actor | null>(null);
  const [server, setServer] = useState<PublicStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const checking = useRef(false);

  const refresh = useCallback(async () => {
    try {
      const status = await api.getPublicStatus();
      setServer(status);
      if (status.needs_setup) {
        setActor(null);
        setPhase("setup");
        return;
      }
      setActor(await api.getMe());
      setPhase("authenticated");
    } catch (err) {
      if (err instanceof api.ApiError && (err.status === 401 || err.status === 403)) {
        setActor(null);
        setPhase("anonymous");
        return;
      }
      setError(errorMessage(err));
      setPhase((p) => (p === "loading" || p === "unreachable" ? "unreachable" : p));
      throw err;
    }
  }, []);

  useEffect(() => {
    refresh().catch(() => undefined);
  }, [refresh]);

  useEffect(() => {
    api.onUnauthorized(() => {
      if (checking.current) return;
      checking.current = true;
      refresh()
        .catch(() => undefined)
        .finally(() => {
          checking.current = false;
        });
    });
    return () => api.onUnauthorized(null);
  }, [refresh]);

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } catch (err) {
      if (!(err instanceof api.ApiError && err.status === 401)) throw err;
    }
    setActor(null);
    setPhase("anonymous");
  }, []);

  const value = useMemo(
    () => ({ phase, actor, server, error, refresh, logout }),
    [phase, actor, server, error, refresh, logout],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthValue {
  const value = useContext(AuthContext);
  if (!value) throw new Error("useAuth must be used inside AuthProvider");
  return value;
}
