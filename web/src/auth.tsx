import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { api, type AuthState } from "./api";

interface AuthContextValue {
  state: AuthState | null;
  loading: boolean;
  refresh: () => Promise<AuthState | null>;
  acceptState: (state: AuthState) => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<AuthState | null>(null);
  const [loading, setLoading] = useState(true);

  const refresh = useCallback(async () => {
    try {
      const next = await api.get<AuthState>("/api/auth/state", false);
      setState(next);
      return next;
    } catch {
      setState(null);
      return null;
    } finally {
      setLoading(false);
    }
  }, []);

  const acceptState = useCallback((next: AuthState) => {
    setState(next);
    setLoading(false);
  }, []);

  useEffect(() => {
    void refresh();
    const handler = () => {
      void refresh();
    };
    window.addEventListener("gateway:auth-changed", handler);
    return () => window.removeEventListener("gateway:auth-changed", handler);
  }, [refresh]);

  useEffect(() => {
    const expiresAt = state?.session_expires_at;
    if (!expiresAt || state.stage === "none") return;
    const delay = Math.max(0, expiresAt - Date.now()) + 500;
    const timer = window.setTimeout(() => {
      void refresh();
    }, Math.min(delay, 2_147_000_000));
    return () => window.clearTimeout(timer);
  }, [state?.session_expires_at, state?.stage, refresh]);

  const value = useMemo(() => ({ state, loading, refresh, acceptState }), [state, loading, refresh, acceptState]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}
