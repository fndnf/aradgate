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
const RedeemPage = lazy(() => import("./pages/RedeemPage").then((m) => ({ default: m.RedeemPage })));
const PlayersPage = lazy(() => import("./pages/players/PlayersPage").then((m) => ({ default: m.PlayersPage })));
const PlayerDetailPage = lazy(() => import("./pages/players/PlayerDetailPage").then((m) => ({ default: m.PlayerDetailPage })));
const MailPage = lazy(() => import("./pages/gm/MailPage").then((m) => ({ default: m.MailPage })));
const CdkPage = lazy(() => import("./pages/gm/CdkPage").then((m) => ({ default: m.CdkPage })));
const EventsPage = lazy(() => import("./pages/gm/EventsPage").then((m) => ({ default: m.EventsPage })));
const ItemsPage = lazy(() => import("./pages/gm/ItemsPage").then((m) => ({ default: m.ItemsPage })));
const BagPage = lazy(() => import("./pages/gm/BagPage").then((m) => ({ default: m.BagPage })));
const CeraPage = lazy(() => import("./pages/gm/CeraPage").then((m) => ({ default: m.CeraPage })));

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

              {/* Flat Player Operations */}
              <Route path="/players" element={<PlayersPage />} />
              <Route path="/players/:uid" element={<PlayerDetailPage />} />
              <Route path="/mail" element={<MailPage />} />
              <Route path="/cdk" element={<CdkPage />} />
              <Route path="/events" element={<EventsPage />} />
              <Route path="/items" element={<ItemsPage />} />

              {/* Server & Ops */}
              <Route path="/ops" element={<Navigate to="/ops/pvf" replace />} />
              <Route path="/ops/pvf" element={<PvfPage />} />
              <Route path="/ops/channel" element={<ChannelPage />} />
              <Route path="/ops/launcher" element={<LauncherPage />} />
              <Route path="/bot/*" element={<BotPage />} />

              {/* Settings & Audit */}
              <Route path="/tokens" element={<TokensPage />} />
              <Route path="/logs" element={<AuditPage />} />

              {/* Backward-compatible /gm/* redirects */}
              <Route path="/gm" element={<Navigate to="/players" replace />} />
              <Route path="/gm/players" element={<RedirectWithSearch to="/players" />} />
              <Route path="/gm/items" element={<RedirectWithSearch to="/items" />} />
              <Route path="/gm/mail" element={<RedirectWithSearch to="/mail" />} />
              <Route path="/gm/mailbox" element={<LegacyMailboxRedirect />} />
              <Route path="/gm/cdk" element={<RedirectWithSearch to="/cdk" />} />
              <Route path="/gm/events" element={<RedirectWithSearch to="/events" />} />
              <Route path="/gm/cera" element={<LegacyCeraRedirect />} />
              <Route path="/gm/bag" element={<BagPage />} />

              <Route path="*" element={<NotFoundPage />} />
            </Route>
          </Routes>
        </Suspense>
      </Gate>
    </AuthProvider>
  );
}

function RedirectWithSearch({ to }: { to: string }) {
  const { search } = useLocation();
  return <Navigate to={`${to}${search}`} replace />;
}

function LegacyMailboxRedirect() {
  const [params] = useSearchParams();
  const next = new URLSearchParams(params);
  next.set("mode", "mailbox");
  return <Navigate to={`/mail?${next.toString()}`} replace />;
}

function LegacyCeraRedirect() {
  const [params] = useSearchParams();
  const uid = params.get("uid");
  if (uid && /^\d+$/.test(uid)) {
    return <Navigate to={`/players/${uid}?tab=cera`} replace />;
  }
  return <CeraPage />;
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
