import { useEffect, useId, useState, type KeyboardEvent, type ReactNode } from "react";
import * as gm from "../../api/gm";
import type { AccountMode, CharacterMode, GmAccount, GmCharacter } from "../../api/types";
import { jobLabel } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useDebounced } from "../../lib/useDebounced";
import { Button, Checkbox, Notice } from "../ui";
import { BotBadge, OnlinePill } from "./controls";
import { characterName, characterRef, type CharacterRef } from "./GmContext";

const MAX_OPTIONS = 50;

interface SearchSelectProps<M extends string, T> {
  label: string;
  modes: { value: M; label: string }[];
  search: (mode: M, q: string, excludeBots: boolean, signal: AbortSignal) => Promise<T[]>;
  optionKey: (item: T) => number;
  renderOption: (item: T) => ReactNode;
  onSelect: (item: T) => void;
  direct?: (mode: M, q: string) => { item: T; label: string } | null;
}

function SearchSelect<M extends string, T>({
  label,
  modes,
  search,
  optionKey,
  renderOption,
  onSelect,
  direct,
}: SearchSelectProps<M, T>) {
  const listId = useId();
  const [mode, setMode] = useState(modes[0]!.value);
  const [text, setText] = useState("");
  const [excludeBots, setExcludeBots] = useState(true);
  const [active, setActive] = useState(0);
  const typed = mode === "online" ? "" : text.trim();
  const q = useDebounced(typed);
  const key = JSON.stringify([mode, q, excludeBots]);
  const { data, error } = useAsync(async (signal) => {
    const items = mode === "online" || q ? await search(mode, q, excludeBots, signal) : [];
    return { key, items };
  }, key);

  const current = data?.key === key && q === typed ? data.items : undefined;
  const extra = typed ? direct?.(mode, typed) : null;
  const options: { id: string; item: T; content: ReactNode }[] = [
    ...(current ?? []).slice(0, MAX_OPTIONS).map((item) => ({
      id: `${listId}-${optionKey(item)}`,
      item,
      content: renderOption(item),
    })),
    ...(extra ? [{ id: `${listId}-direct`, item: extra.item, content: extra.label }] : []),
  ];
  const at = Math.min(active, options.length - 1);
  useEffect(() => setActive(0), [key]);

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = Math.max(0, Math.min(options.length - 1, at + (e.key === "ArrowDown" ? 1 : -1)));
      setActive(next);
      document.getElementById(options[next]?.id ?? "")?.scrollIntoView({ block: "nearest" });
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (current && options[at]) onSelect(options[at].item);
    }
  };

  const waiting = !error && current === undefined;
  return (
    <div className="search-select">
      <div className="search-select-bar">
        <select className="input" aria-label="查找方式" value={mode} onChange={(e) => setMode(e.target.value as M)}>
          {modes.map((m) => (
            <option key={m.value} value={m.value}>
              {m.label}
            </option>
          ))}
        </select>
        <input
          className="input"
          type="search"
          role="combobox"
          aria-label={label}
          aria-expanded={options.length > 0}
          aria-controls={listId}
          aria-activedescendant={options[at]?.id}
          autoComplete="off"
          data-gm-search
          disabled={mode === "online"}
          placeholder={mode === "online" ? "列出当前在线" : label}
          value={mode === "online" ? "" : text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKeyDown}
        />
        <Checkbox checked={excludeBots} onChange={setExcludeBots}>
          过滤假人
        </Checkbox>
      </div>
      {error && <Notice>{error}</Notice>}
      <ul id={listId} role="listbox" aria-label={label} hidden={options.length === 0}>
        {options.map((o, i) => (
          <li
            key={o.id}
            id={o.id}
            role="option"
            aria-selected={i === at}
            onMouseMove={() => setActive(i)}
            onClick={() => onSelect(o.item)}
          >
            {o.content}
          </li>
        ))}
      </ul>
      {(typed || mode === "online") && (waiting || current?.length === 0 || (current?.length ?? 0) >= MAX_OPTIONS) && (
        <p className="field-hint" role="status">
          {waiting
            ? "正在查找"
            : current?.length === 0
              ? `没有找到${excludeBots ? "，已过滤假人" : ""}`
              : `只列出前 ${MAX_OPTIONS} 个，请输入更完整的关键词`}
        </p>
      )}
    </div>
  );
}

const CHARACTER_MODES: { value: CharacterMode; label: string }[] = [
  { value: "char", label: "角色名" },
  { value: "account", label: "账号" },
  { value: "uid", label: "UID" },
  { value: "online", label: "在线角色" },
];

export function CharacterSearch({ onSelect }: { onSelect: (c: CharacterRef) => void }) {
  return (
    <SearchSelect<CharacterMode, GmCharacter>
      label="查找角色，或直接输入 CID"
      modes={CHARACTER_MODES}
      search={async (mode, q, exclude_bots, signal) => (await gm.listCharacters({ mode, q, exclude_bots, page_size: MAX_OPTIONS }, signal)).items}
      optionKey={(c) => c.cid}
      renderOption={(c) => (
        <>
          <b>{characterName(c)}</b>
          {c.is_bot && <BotBadge />}
          <span className="dim">
            Lv.{c.level ?? "?"} {jobLabel(c)}，账号 {c.account || c.uid}
          </span>
          {c.online && <OnlinePill online channel={c.channel} />}
        </>
      )}
      onSelect={(c) => onSelect(characterRef(c))}
      direct={(mode, q) =>
        mode === "char" && /^[1-9]\d{0,9}$/.test(q)
          ? { item: { cid: Number(q), uid: 0, name: "", account: "", is_bot: false }, label: `直接使用 CID ${q}` }
          : null
      }
    />
  );
}

const ACCOUNT_MODES: { value: AccountMode; label: string }[] = [
  { value: "account", label: "账号" },
  { value: "uid", label: "UID" },
  { value: "char", label: "角色名" },
  { value: "online", label: "在线账号" },
];

export function AccountSearch({ onSelect }: { onSelect: (a: GmAccount) => void }) {
  return (
    <SearchSelect<AccountMode, GmAccount>
      label="查找账号"
      modes={ACCOUNT_MODES}
      search={async (mode, q, exclude_bots, signal) => (await gm.listAccounts({ mode, q, exclude_bots, page_size: MAX_OPTIONS }, signal)).items}
      optionKey={(a) => a.uid}
      renderOption={(a) => (
        <>
          <b>{a.name}</b>
          {a.is_bot && <BotBadge />}
          <span className="dim">UID {a.uid}</span>
          {a.online && <OnlinePill online channel={a.channel} />}
        </>
      )}
      onSelect={onSelect}
    />
  );
}

export function CharacterPicker({
  value,
  onChange,
}: {
  value: CharacterRef | null;
  onChange: (c: CharacterRef | null) => void;
}) {
  if (!value) return <CharacterSearch onSelect={onChange} />;
  return (
    <div className="picked">
      <div>
        <b>{characterName(value)}</b>
        {value.is_bot && <BotBadge />}
        <small className="dim">
          CID {value.cid}
          {value.account && `，账号 ${value.account}`}
        </small>
      </div>
      <Button size="sm" onClick={() => onChange(null)}>
        更换角色
      </Button>
    </div>
  );
}
