import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { useNavigate } from "react-router-dom";
import * as gm from "../api/gm";
import type { GmCharacter, GmItem } from "../api/types";
import { copyText } from "../lib/browser";
import { categoryLabel, jobLabel } from "../lib/gm";
import { useAsync } from "../lib/useAsync";
import { useDebounced } from "../lib/useDebounced";
import { useToast } from "../state/ToastContext";
import { characterName } from "./gm/GmContext";
import { ItemBadge } from "./gm/ItemBadge";
import { Icon, type IconName } from "./Icon";
import { Pill } from "./ui";

interface PageEntry {
  to: string;
  label: string;
  keywords: string;
  icon: IconName;
  group: string;
}

const PAGES: PageEntry[] = [
  { to: "/", label: "值班台", keywords: "dashboard overview home 概览 首页", icon: "gauge", group: "页面" },
  { to: "/players", label: "玩家", keywords: "players characters accounts gm 账号 角色 在线", icon: "users", group: "页面" },
  { to: "/mail", label: "邮件", keywords: "mail batch mailbox send 发邮件 批量邮件 投递记录", icon: "mail", group: "页面" },
  { to: "/cdk", label: "CDK 礼包", keywords: "cdk redeem gift code 兑换码 礼包", icon: "gift", group: "页面" },
  { to: "/events", label: "活动与赠送", keywords: "events online cera reward 活动 在线赠送 点券比例", icon: "calendar", group: "页面" },
  { to: "/items", label: "物品库", keywords: "items search pvf index 物品 代码 搜索", icon: "search", group: "页面" },
  { to: "/ops/pvf", label: "PVF 发布", keywords: "pvf upload deploy rollback protection 发布 上传 加密", icon: "box", group: "页面" },
  { to: "/ops/launcher", label: "登录器与密钥", keywords: "launcher rsa zip hosts 登录器 打包 密钥", icon: "package", group: "页面" },
  { to: "/ops/channel", label: "频道与日志", keywords: "channel docker restart logs 频道 重启 日志", icon: "terminal", group: "页面" },
  { to: "/bot", label: "假人系统", keywords: "bot roster town 假人 站街 喊话", icon: "shield", group: "页面" },
  { to: "/tokens", label: "API Token 与设备", keywords: "token cli device auth 授权 令牌", icon: "key", group: "页面" },
  { to: "/logs", label: "操作日志", keywords: "audit logs history 审计 记录", icon: "scroll", group: "页面" },
];

type PaletteRow =
  | { kind: "page"; id: string; page: PageEntry }
  | { kind: "char"; id: string; char: GmCharacter }
  | { kind: "item"; id: string; item: GmItem };

export function QuickJumpModal({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate();
  const notify = useToast();
  const inputRef = useRef<HTMLInputElement>(null);
  const [text, setText] = useState("");
  const [active, setActive] = useState(0);
  const q = useDebounced(text.trim(), 180);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const matchedPages = useMemo(() => {
    const kw = text.trim().toLowerCase();
    if (!kw) return PAGES.slice(0, 8);
    return PAGES.filter((p) => p.label.toLowerCase().includes(kw) || p.keywords.toLowerCase().includes(kw));
  }, [text]);

  const players = useAsync(
    async (signal) => {
      if (!q) return [];
      const mode = /^\d+$/.test(q) ? "uid" : "char";
      const res = await gm.listCharacters({ mode, q, exclude_bots: false, page: 1, page_size: 6 }, signal);
      return res.items;
    },
    `qj-char:${q}`,
  );

  const items = useAsync(
    async (signal) => {
      if (!q) return [];
      const res = await gm.searchItems({ q, page: 1, page_size: 6 }, signal);
      return res.items;
    },
    `qj-item:${q}`,
  );

  const rows = useMemo<PaletteRow[]>(() => {
    const out: PaletteRow[] = [];
    for (const c of players.data ?? []) out.push({ kind: "char", id: `c-${c.cid}`, char: c });
    for (const it of items.data ?? []) out.push({ kind: "item", id: `i-${it.category}-${it.item_id}`, item: it });
    for (const p of matchedPages) out.push({ kind: "page", id: `p-${p.to}`, page: p });
    return out;
  }, [players.data, items.data, matchedPages]);

  const idx = rows.length === 0 ? -1 : Math.min(active, rows.length - 1);
  useEffect(() => setActive(0), [q, text]);

  const runRow = async (row: PaletteRow) => {
    if (row.kind === "page") {
      onClose();
      navigate(row.page.to);
    } else if (row.kind === "char") {
      onClose();
      navigate(`/players/${row.char.uid}?cid=${row.char.cid}`);
    } else {
      const ok = await copyText(String(row.item.item_id));
      notify("ok", ok ? `已复制物品代码 ${row.item.item_id}（${row.item.name}）` : `物品代码：${row.item.item_id}`);
      onClose();
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      if (rows.length > 0) setActive((i) => (i + 1) % rows.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      if (rows.length > 0) setActive((i) => (i - 1 + rows.length) % rows.length);
    } else if (e.key === "Enter" && idx >= 0 && rows[idx]) {
      e.preventDefault();
      void runRow(rows[idx]!);
    }
  };

  return (
    <div
      className="qj-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="快速跳转"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="qj-box" onKeyDown={onKeyDown}>
        <div className="qj-input-row">
          <Icon name="search" size={16} />
          <input
            ref={inputRef}
            className="qj-input"
            type="search"
            placeholder="搜索玩家角色、UID、物品名称/代码，或跳转页面…"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          <kbd>ESC</kbd>
        </div>
        <div className="qj-list" role="listbox">
          {rows.length === 0 ? (
            <div className="qj-empty">没有匹配的玩家、物品或页面</div>
          ) : (
            rows.map((row, i) => (
              <button
                key={row.id}
                type="button"
                role="option"
                aria-selected={i === idx}
                className={i === idx ? "qj-row is-active" : "qj-row"}
                onMouseMove={() => setActive(i)}
                onClick={() => void runRow(row)}
              >
                {row.kind === "page" && (
                  <>
                    <Icon name={row.page.icon} size={15} />
                    <span className="qj-label">{row.page.label}</span>
                    <span className="qj-meta">页面</span>
                  </>
                )}
                {row.kind === "char" && (
                  <>
                    <Icon name="users" size={15} />
                    <span className="qj-label">
                      <b>{characterName(row.char)}</b>{" "}
                      <small className="dim">
                        {row.char.account} · {jobLabel(row.char)} Lv.{row.char.level ?? "—"}
                      </small>
                    </span>
                    <span className="qj-meta">
                      {row.char.online && <Pill tone="ok" dot>在线</Pill>}
                      <span className="mono">UID {row.char.uid}</span>
                    </span>
                  </>
                )}
                {row.kind === "item" && (
                  <>
                    <Icon name="bag" size={15} />
                    <span className="qj-label">
                      <ItemBadge name={row.item.name} itemId={row.item.item_id} rarity={row.item.rarity} />
                    </span>
                    <span className="qj-meta">
                      <span>{categoryLabel(row.item.category)}</span>
                      <code className="mono">{row.item.item_id}</code>
                    </span>
                  </>
                )}
              </button>
            ))
          )}
        </div>
        <div className="qj-foot">
          <span>
            <kbd>↑</kbd> <kbd>↓</kbd> 选择 · <kbd>Enter</kbd> 打开/复制物品代码
          </span>
          <span className="dim">仅检索与导航，不执行写操作</span>
        </div>
      </div>
    </div>
  );
}
