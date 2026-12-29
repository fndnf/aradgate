import { useEffect, useState } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router-dom";
import * as api from "../api/client";
import * as gm from "../api/gm";
import { GmProvider, useGm } from "./gm/GmContext";
import { errorMessage } from "../lib/errors";
import { useAsync } from "../lib/useAsync";
import { useAuth } from "../state/AuthContext";
import { useToast } from "../state/ToastContext";
import { UploadProvider, useUpload } from "../state/UploadContext";
import { GateMark, Icon, type IconName } from "./Icon";
import { QuickJumpModal } from "./QuickJumpModal";
import { Button, Pill } from "./ui";

interface NavItem {
  to: string;
  label: string;
  icon: IconName;
  badgeKey?: "mail";
}
interface NavGroup {
  title?: string;
  bottom?: boolean;
  items: NavItem[];
}

const NAV: NavGroup[] = [
  { items: [{ to: "/", label: "值班台", icon: "gauge" }] },
  {
    title: "玩家运营",
    items: [
      { to: "/players", label: "玩家", icon: "users" },
      { to: "/mail", label: "邮件", icon: "mail", badgeKey: "mail" },
      { to: "/cdk", label: "CDK 礼包", icon: "gift" },
      { to: "/events", label: "活动与赠送", icon: "calendar" },
      { to: "/items", label: "物品库", icon: "search" },
    ],
  },
  {
    title: "服务器",
    items: [
      { to: "/ops/pvf", label: "PVF 发布", icon: "box" },
      { to: "/ops/launcher", label: "登录器与密钥", icon: "package" },
      { to: "/ops/channel", label: "频道与日志", icon: "terminal" },
      { to: "/bot", label: "假人系统", icon: "shield" },
    ],
  },
  {
    title: "设置",
    bottom: true,
    items: [
      { to: "/tokens", label: "API Token 与设备", icon: "key" },
      { to: "/logs", label: "操作日志", icon: "scroll" },
    ],
  },
];

export function Layout() {
  return (
    <UploadProvider>
      <GmProvider>
        <Shell />
      </GmProvider>
    </UploadProvider>
  );
}

function Shell() {
  const [navOpen, setNavOpen] = useState(false);
  const [quickJump, setQuickJump] = useState(false);
  const { pathname } = useLocation();
  const { queue, batch } = useGm();
  useEffect(() => setNavOpen(false), [pathname]);

  // Global keyboard shortcuts: Cmd/Ctrl+K opens Quick Jump, "/" focuses in-page search.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setQuickJump((open) => !open);
        return;
      }
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
      if (quickJump || document.querySelector("dialog[open]")) return;
      if ((e.target as Element | null)?.closest("input, textarea, select, [contenteditable]")) return;
      const search = document.querySelector<HTMLInputElement>(
        "[data-gm-search]:not(:disabled), [data-page-search]:not(:disabled)",
      );
      if (!search) return;
      e.preventDefault();
      search.focus();
      search.select();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [quickJump]);

  const mailBadge = queue.length > 0 ? queue.length : batch.attachments.length > 0 ? batch.attachments.length : 0;
  const isFluid = pathname.startsWith("/players") || pathname.startsWith("/logs") || pathname.startsWith("/items");

  return (
    <div className="shell">
      <a className="skip-link" href="#main">
        跳到主要内容
      </a>
      <aside className={navOpen ? "sidebar is-open" : "sidebar"} id="sidebar">
        <Link to="/" className="brand">
          <GateMark size={24} />
          <span>AradGate</span>
        </Link>
        <nav aria-label="主导航">
          {NAV.map((group, i) => (
            <div key={group.title ?? i} className={group.bottom ? "nav-group is-bottom" : "nav-group"}>
              {group.title && <h2>{group.title}</h2>}
              {group.items.map((item) => {
                const count = item.badgeKey === "mail" ? mailBadge : 0;
                return (
                  <NavLink
                    key={item.to}
                    to={item.to}
                    end={item.to === "/"}
                    className={({ isActive }) => (isActive ? "nav-item active" : "nav-item")}
                  >
                    <Icon name={item.icon} size={16} />
                    <span>{item.label}</span>
                    {count > 0 && (
                      <span className="nav-badge" title="批量邮件队列/草稿">
                        {count}
                      </span>
                    )}
                  </NavLink>
                );
              })}
            </div>
          ))}
        </nav>
      </aside>
      {navOpen && <button type="button" className="scrim" aria-label="关闭导航" onClick={() => setNavOpen(false)} />}
      <div className="main-col">
        <TopBar
          navOpen={navOpen}
          onToggleNav={() => setNavOpen((o) => !o)}
          onOpenQuickJump={() => setQuickJump(true)}
        />
        <main id="main" tabIndex={-1} className={isFluid ? "is-fluid" : undefined}>
          <Outlet />
        </main>
      </div>
      {quickJump && <QuickJumpModal onClose={() => setQuickJump(false)} />}
    </div>
  );
}

function TopBar({
  navOpen,
  onToggleNav,
  onOpenQuickJump,
}: {
  navOpen: boolean;
  onToggleNav: () => void;
  onOpenQuickJump: () => void;
}) {
  const { actor, server, logout } = useAuth();
  const notify = useToast();
  const [leaving, setLeaving] = useState(false);

  const health = useAsync(async (signal) => {
    await api.getHealth(signal);
    return true;
  }, "", 30_000);

  const channel = useAsync(api.getChannelStatus, "", 30_000);
  const launcher = useAsync(api.getLauncherConfig, "", 60_000);
  const online = useAsync(
    async (signal) => {
      const res = await gm.listAccounts({ mode: "online", exclude_bots: true, page: 1, page_size: 1 }, signal);
      return res.total;
    },
    "",
    30_000,
  );

  const dbDown = channel.data?.database.connected === false;
  const channelStopped = channel.data !== undefined && channel.data.container.state !== "running";
  const restartNeeded = channel.data?.restart_needed === true;
  const rebuildNeeded = launcher.data?.rebuild_recommended === true;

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
      ) : dbDown ? (
        <Link to="/ops/channel">
          <Pill tone="danger" dot>
            数据库异常
          </Pill>
        </Link>
      ) : channelStopped ? (
        <Link to="/ops/channel">
          <Pill tone="warn" dot>
            频道未运行
          </Pill>
        </Link>
      ) : health.data ? (
        <Pill tone="ok" dot>
          服务正常
        </Pill>
      ) : (
        <Pill dot>检查中</Pill>
      )}

      <span className="topbar-sep" aria-hidden="true" />
      <Link to="/players?mode=online" className="topbar-metric" title="查看当前在线真实玩家">
        在线 <b>{online.error ? "—" : online.data === undefined ? "…" : online.data}</b>
      </Link>

      {/* Anomaly-first operational alerts: only appear when attention is needed */}
      {restartNeeded && (
        <Link to="/ops/channel" className="topbar-alert" title="新 PVF 已部署，重启频道后生效">
          <Pill tone="warn" dot>
            PVF 待重启
          </Pill>
        </Link>
      )}
      {rebuildNeeded && (
        <Link to="/ops/launcher" className="topbar-alert" title={launcher.data?.rebuild_reasons?.join("、")}>
          <Pill tone="warn" dot>
            登录器待更新
          </Pill>
        </Link>
      )}
      <UploadIndicator />

      {server?.version && <span className="topbar-version">{server.version}</span>}

      <div className="topbar-end">
        <button
          type="button"
          className="qj-trigger"
          aria-label="快速跳转（Cmd+K）"
          onClick={onOpenQuickJump}
        >
          <Icon name="search" size={14} />
          <span>快速跳转</span>
          <kbd>⌘K</kbd>
        </button>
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
          退出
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
      <Pill tone={upload.phase === "failed" ? "danger" : "info"} dot>
        {upload.phase === "failed"
          ? "PVF 上传失败"
          : upload.phase === "archiving"
            ? "PVF 正在归档"
            : `PVF 上传中 ${Math.floor((upload.loaded / upload.total) * 100)}%`}
      </Pill>
    </Link>
  );
}
