import { useEffect } from "react";
import { Link, Navigate, NavLink, Route, Routes, useNavigate } from "react-router-dom";
import { GmProvider, useGm } from "../../components/gm/GmContext";
import { Icon, type IconName } from "../../components/Icon";
import { NotFoundPage } from "../NotFoundPage";
import { BagPage } from "./BagPage";
import { CdkPage } from "./CdkPage";
import { CeraPage } from "./CeraPage";
import { EventsPage } from "./EventsPage";
import { ItemsPage } from "./ItemsPage";
import { MailboxPage } from "./MailboxPage";
import { MailPage } from "./MailPage";
import { PlayersPage } from "./PlayersPage";

const TABS: { to: string; label: string; icon: IconName }[] = [
  { to: "/gm/players", label: "账号与角色", icon: "users" },
  { to: "/gm/items", label: "物品索引与查找", icon: "search" },
  { to: "/gm/cera", label: "点券与代币", icon: "coins" },
  { to: "/gm/mail", label: "发送邮件", icon: "mail" },
  { to: "/gm/mailbox", label: "邮件管理", icon: "inbox" },
  { to: "/gm/events", label: "活动管理", icon: "calendar" },
  { to: "/gm/bag", label: "背包管理", icon: "bag" },
  { to: "/gm/cdk", label: "CDK 礼包", icon: "gift" },
  { to: "/logs", label: "操作日志", icon: "scroll" },
];

export function GmPage() {
  return (
    <GmProvider>
      <GmBar />
      <Routes>
        <Route index element={<Navigate to="/gm/players" replace />} />
        <Route path="players" element={<PlayersPage />} />
        <Route path="items" element={<ItemsPage />} />
        <Route path="cera" element={<CeraPage />} />
        <Route path="mail" element={<MailPage />} />
        <Route path="mailbox" element={<MailboxPage />} />
        <Route path="events" element={<EventsPage />} />
        <Route path="bag" element={<BagPage />} />
        <Route path="cdk" element={<CdkPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Routes>
    </GmProvider>
  );
}

function GmBar() {
  const { queue, batch } = useGm();
  useShortcuts();
  return (
    <div className="gm-bar">
      <nav aria-label="GM 模块">
        {TABS.map((t, i) => (
          <NavLink key={t.to} to={t.to} title={`Alt+${i + 1}`} aria-keyshortcuts={`Alt+${i + 1}`}>
            <Icon name={t.icon} size={16} />
            {t.label}
          </NavLink>
        ))}
      </nav>
      <div className="gm-bar-foot">
        <span className="dim">
          <kbd>Alt</kbd> + <kbd>1</kbd>–<kbd>{TABS.length}</kbd> 切换模块，<kbd>/</kbd> 跳到搜索框
        </span>
        {(queue.length > 0 || batch.attachments.length > 0) && (
          <Link to="/gm/mail?mode=batch">
            批量邮件草稿：{queue.length} 个预选角色，{batch.attachments.length} 件附件
          </Link>
        )}
      </div>
    </div>
  );
}

function useShortcuts() {
  const navigate = useNavigate();
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || document.querySelector("dialog[open]")) return;
      if (e.altKey) {
        // Option+digit types a symbol on macOS, so match the physical key.
        const tab = TABS[Number(/^Digit(\d)$/.exec(e.code)?.[1]) - 1];
        if (!tab) return;
        e.preventDefault();
        navigate(tab.to);
      } else if (e.key === "/" && !(e.target as Element).closest("input, textarea, select")) {
        const search = document.querySelector<HTMLInputElement>("[data-gm-search]:not(:disabled)");
        if (!search) return;
        e.preventDefault();
        search.focus();
        search.select();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [navigate]);
}
