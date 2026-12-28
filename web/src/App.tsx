import { lazy, Suspense, type ReactNode } from "react";
import { Navigate, Route, Routes, useLocation, useSearchParams } from "react-router-dom";
import { AuthFrame } from "./components/AuthFrame";
import { Layout } from "./components/Layout";
import { LoadError, Loading } from "./components/ui";
import { safeReturnTo, withReturnTo } from "./lib/returnTo";
import { AuditPage } from "./pages/AuditPage";
import { BotPage } from "./pages/bot";
import { CliAuthPage } from "./pages/CliAuthPage";
import { DashboardPage } from "./pages/DashboardPage";
import { LoginPage } from "./pages/LoginPage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { ChannelPage } from "./pages/ops/ChannelPage";
import { LauncherPage } from "./pages/ops/LauncherPage";
import { PvfPage } from "./pages/ops/PvfPage";
import { TokensPage } from "./pages/TokensPage";
import { AuthProvider, useAuth } from "./state/AuthContext";
import { ToastProvider } from "./state/ToastContext";

const SetupPage = lazy(() => import("./pages/SetupPage").then((m) => ({ default: m.SetupPage })));

const GmPage = lazy(() => import("./pages/gm").then((m) => ({ default: m.GmPage })));

const RedeemPage = lazy(() => import("./pages/RedeemPage").then((m) => ({ default: m.RedeemPage })));

export function App() {
  return (
    <ToastProvider>
      <Suspense fallback={<Loading />}>
        <Routes>
          <Route path="/redeem" element={<RedeemPage />} />
          <Route path="*" element={<AdminApp />} />
        </Routes>
      </Suspense>
    </ToastProvider>
  );
}

function AdminApp() {
  return (
    <AuthProvider>
      <Gate>
        <Suspense fallback={<Loading />}>
          <Routes>
            <Route path="/setup" element={<OnlyDuring phase="setup"><SetupPage /></OnlyDuring>} />
            <Route path="/login" element={<OnlyDuring phase="anonymous"><LoginPage /></OnlyDuring>} />
            <Route path="/cli-auth" element={<RequireAuth><CliAuthPage /></RequireAuth>} />
            <Route element={<RequireAuth><Layout /></RequireAuth>}>
              <Route index element={<DashboardPage />} />
              <Route path="/ops" element={<Navigate to="/ops/pvf" replace />} />
              <Route path="/ops/pvf" element={<PvfPage />} />
              <Route path="/ops/channel" element={<ChannelPage />} />
              <Route path="/ops/launcher" element={<LauncherPage />} />
              <Route path="/gm/*" element={<GmPage />} />
              <Route path="/bot/*" element={<BotPage />} />
              <Route path="/tokens" element={<TokensPage />} />
              <Route path="/logs" element={<AuditPage />} />
              <Route path="*" element={<NotFoundPage />} />
            </Route>
          </Routes>
        </Suspense>
      </Gate>
    </AuthProvider>
  );
}

function Gate({ children }: { children: ReactNode }) {
  const { phase, error, refresh } = useAuth();
  if (phase === "loading") return <Loading label="正在连接 AradGate" />;
  if (phase === "unreachable") {
    return (
      <AuthFrame title="无法连接服务" description="管理台已加载，但读取服务状态时失败。">
        <LoadError message={error ?? "未知错误"} onRetry={() => void refresh().catch(() => undefined)} />
      </AuthFrame>
    );
  }
  return children;
}

function RequireAuth({ children }: { children: ReactNode }) {
  const { phase } = useAuth();
  const { pathname, search, hash } = useLocation();
  if (phase === "authenticated") return children;
  return <Navigate to={withReturnTo(phase === "setup" ? "/setup" : "/login", pathname + search + hash)} replace />;
}

function OnlyDuring({ phase: wanted, children }: { phase: "setup" | "anonymous"; children: ReactNode }) {
  const { phase } = useAuth();
  const [params] = useSearchParams();
  const returnTo = safeReturnTo(params.get("returnTo"));
  if (phase === wanted) return children;
  if (phase === "authenticated") return <Navigate to={returnTo} replace />;
  return <Navigate to={withReturnTo(phase === "setup" ? "/setup" : "/login", returnTo)} replace />;
}
