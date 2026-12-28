import { useEffect, useState } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router-dom";
import * as api from "../api/client";
import { errorMessage } from "../lib/errors";
import { useAsync } from "../lib/useAsync";
import { useAuth } from "../state/AuthContext";
import { useToast } from "../state/ToastContext";
import { UploadProvider, useUpload } from "../state/UploadContext";
import { GateMark, Icon, type IconName } from "./Icon";
import { Button, Pill } from "./ui";

interface NavItem {
  to: string;
  label: string;
  icon: IconName;
  note?: string;
  except?: string;
}
const NAV: { title?: string; items: NavItem[] }[] = [
  { items: [{ to: "/", label: "概览", icon: "gauge" }] },
  {
    title: "运维中心",
    items: [
      { to: "/ops/pvf", label: "PVF 发布与回滚", icon: "box" },
      { to: "/ops/channel", label: "频道与实时日志", icon: "terminal" },
      { to: "/ops/launcher", label: "登录器与密钥", icon: "package" },
    ],
  },
  {
    title: "游戏管理",
    items: [
      { to: "/gm", label: "GM 管理", icon: "sword", except: "/gm/cdk" },
      { to: "/gm/cdk", label: "CDK 礼包", icon: "gift" },
      { to: "/bot", label: "假人系统", icon: "users" },
    ],
  },
  {
    title: "安全与审计",
    items: [
      { to: "/tokens", label: "API Token 与已授权设备", icon: "key" },
      { to: "/logs", label: "操作日志", icon: "scroll" },
    ],
  },
];

export function Layout() {
  return (
    <UploadProvider>
      <Shell />
    </UploadProvider>
  );
}

function Shell() {
  const [navOpen, setNavOpen] = useState(false);
  const { pathname } = useLocation();
  useEffect(() => setNavOpen(false), [pathname]);

  return (
    <div className="shell">
      <a className="skip-link" href="#main">
        跳到主要内容
      </a>
      <aside className={navOpen ? "sidebar is-open" : "sidebar"} id="sidebar">
        <Link to="/" className="brand">
          <GateMark />
          <span>AradGate</span>
        </Link>
        <nav aria-label="主导航">
          {NAV.map((group, i) => (
            <div key={group.title ?? i} className="nav-group">
              {group.title && <h2>{group.title}</h2>}
              {group.items.map((item) => {
                const elsewhere = item.except !== undefined && pathname.startsWith(item.except);
                return (
                  <NavLink
                    key={item.to}
                    to={item.to}
                    end={item.to === "/"}
                    className={({ isActive }) => (isActive && !elsewhere ? "nav-item active" : "nav-item")}
                    aria-current={elsewhere ? "false" : "page"}
                  >
                    <Icon name={item.icon} />
                    <span>{item.label}</span>
                    {item.note && <small>{item.note}</small>}
                  </NavLink>
                );
              })}
            </div>
          ))}
        </nav>
      </aside>
      {navOpen && <button type="button" className="scrim" aria-label="关闭导航" onClick={() => setNavOpen(false)} />}
      <div className="main-col">
        <TopBar navOpen={navOpen} onToggleNav={() => setNavOpen((o) => !o)} />
        <main id="main" tabIndex={-1}>
          <Outlet />
        </main>
      </div>
    </div>
  );
}

function TopBar({ navOpen, onToggleNav }: { navOpen: boolean; onToggleNav: () => void }) {
  const { actor, server, logout } = useAuth();
  const notify = useToast();
  const [leaving, setLeaving] = useState(false);
  const health = useAsync(async (signal) => {
    await api.getHealth(signal);
    return true;
  }, "", 30_000);

  return (
    <header className="topbar">
      <button
        type="button"
        className="icon-btn nav-toggle"
        aria-label={navOpen ? "关闭导航" : "打开导航"}
        aria-expanded={navOpen}
        aria-controls="sidebar"
        onClick={onToggleNav}
      >
        <Icon name="menu" size={20} />
      </button>
      {health.error ? (
        <Pill tone="danger" dot>
          服务异常
        </Pill>
      ) : health.data ? (
        <Pill tone="ok" dot>
          服务正常
        </Pill>
      ) : (
        <Pill dot>正在检查服务</Pill>
      )}
      {server?.version && <span className="topbar-version">{server.version}</span>}
      <UploadIndicator />
      <div className="topbar-end">
        <span className="topbar-user">{actor?.name}</span>
        <Button
          size="sm"
          variant="ghost"
          icon="logout"
          busy={leaving}
          onClick={async () => {
            setLeaving(true);
            try {
              await logout();
            } catch (err) {
              setLeaving(false);
              notify("danger", `退出失败：${errorMessage(err)}`);
            }
          }}
        >
          退出登录
        </Button>
      </div>
    </header>
  );
}

function UploadIndicator() {
  const { upload } = useUpload();
  const { pathname } = useLocation();
  if (!upload || pathname === "/ops/pvf") return null;
  return (
    <Link to="/ops/pvf" className="topbar-upload">
      {upload.phase === "failed"
        ? "PVF 上传失败"
        : upload.phase === "archiving"
          ? "PVF 正在归档"
          : `PVF 上传中 ${Math.floor((upload.loaded / upload.total) * 100)}%`}
    </Link>
  );
}
