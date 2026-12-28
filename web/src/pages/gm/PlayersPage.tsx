import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import * as gm from "../../api/gm";
import type { AccountMode, CharacterMode, GmAccount, GmCharacter, GmPage as GmPageData } from "../../api/types";
import { AccountActions, banTerm } from "../../components/gm/AccountActions";
import { CharacterActions } from "../../components/gm/CharacterActions";
import { AsyncBody, BotBadge, OnlinePill, Pager, Segmented } from "../../components/gm/controls";
import { characterName, useGm } from "../../components/gm/GmContext";
import { Button, Empty, PageHeader, Panel, Pill, Switch } from "../../components/ui";
import { formatRelative, formatTime } from "../../lib/format";
import { jobLabel } from "../../lib/gm";
import { useAsync, type AsyncState } from "../../lib/useAsync";
import { useDebounced } from "../../lib/useDebounced";
import { useToast } from "../../state/ToastContext";

const PAGE_SIZE = 50;

type Mode = "account" | "char" | "uid" | "online-accounts" | "online-chars";
const MODES: { value: Mode; label: string; placeholder?: string }[] = [
  { value: "account", label: "按账号", placeholder: "输入账号名" },
  { value: "char", label: "按角色名", placeholder: "输入角色名" },
  { value: "uid", label: "按 UID", placeholder: "输入账号 UID" },
  { value: "online-accounts", label: "在线账号" },
  { value: "online-chars", label: "在线角色" },
];

export function PlayersPage() {
  const [params, setParams] = useSearchParams();
  const mode = MODES.find((m) => m.value === params.get("mode")) ?? MODES[0]!;
  const excludeBots = params.get("bots") !== "1";
  const [text, setText] = useState(params.get("q") ?? "");
  const q = useDebounced(text.trim());
  const [uid, setUid] = useState<number | null>(null);
  const [cid, setCid] = useState<number | null>(null);
  const [onlyUid, setOnlyUid] = useState<number | null>(null);

  const setParam = (name: string, value: string) =>
    setParams(
      (p) => {
        if (value) p.set(name, value);
        else p.delete(name);
        return p;
      },
      { replace: true },
    );
  useEffect(() => {
    if (q !== (params.get("q") ?? "")) setParam("q", q);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q]);
  useEffect(() => setOnlyUid(null), [mode.value, q]);

  const keyword = mode.placeholder ? q : "";
  const idle = !!mode.placeholder && !q;
  const invalidUid = mode.value === "uid" && q !== "" && !/^\d+$/.test(q);
  const skip = idle || invalidUid;

  const accountsFollow = mode.value === "online-chars";
  const charactersFollow = mode.value === "online-accounts" || onlyUid !== null;

  const leadKey = JSON.stringify([mode.value, keyword, excludeBots]);
  const [accountPage, setAccountPage] = usePageOf(leadKey);
  const [characterPage, setCharacterPage] = usePageOf(leadKey);

  const leadAccounts = useAsync<Results<GmAccount>>(
    async (signal) => {
      if (skip || accountsFollow) return NOTHING;
      const m = mode.value === "online-accounts" ? "online" : (mode.value as AccountMode);
      return gm.listAccounts(
        { mode: m, q: keyword, exclude_bots: excludeBots, page: accountPage, page_size: PAGE_SIZE },
        signal,
      );
    },
    `${leadKey}#${accountPage}`,
  );
  const leadCharacters = useAsync<Results<GmCharacter>>(
    async (signal) => {
      if (skip || mode.value === "online-accounts") return NOTHING;
      const m = mode.value === "online-chars" ? "online" : (mode.value as CharacterMode);
      return gm.listCharacters(
        { mode: m, q: keyword, exclude_bots: excludeBots, page: characterPage, page_size: PAGE_SIZE },
        signal,
      );
    },
    `${leadKey}#${characterPage}`,
  );

  const leadAccount = pick(leadAccounts.data?.items, (a) => a.uid === uid);
  const leadCharacter = pick(leadCharacters.data?.items, (c) => c.cid === cid);
  const followUid = accountsFollow ? leadCharacter?.uid : (onlyUid ?? (charactersFollow ? leadAccount?.uid : undefined));

  const followedAccounts = useAsync<Results<GmAccount>>(
    async (signal) =>
      accountsFollow && followUid
        ? gm.listAccounts({ mode: "uid", q: String(followUid), exclude_bots: false }, signal)
        : NOTHING,
    `${accountsFollow}:${followUid ?? ""}`,
  );
  const followedCharacters = useAsync<Results<GmCharacter>>(
    async (signal) =>
      charactersFollow && followUid
        ? gm.listCharacters({ mode: "uid", q: String(followUid), exclude_bots: false }, signal)
        : NOTHING,
    `${charactersFollow}:${followUid ?? ""}`,
  );

  const accounts = accountsFollow ? followedAccounts : leadAccounts;
  const characters = charactersFollow ? followedCharacters : leadCharacters;
  const account = accountsFollow ? accounts.data?.items[0] : leadAccount;
  const character = pick(characters.data?.items, (c) => c.cid === cid);
  const reload = () => {
    accounts.reload();
    characters.reload();
  };

  const accountPanel = (
    <AccountPanel
      key="accounts"
      state={accounts}
      selected={account}
      onSelect={setUid}
      onReload={reload}
      onPage={setAccountPage}
      onShowCharacters={
        mode.value.startsWith("online") || onlyUid === account?.uid ? undefined : () => setOnlyUid(account?.uid ?? null)
      }
    />
  );
  const characterPanel = (
    <CharacterPanel
      key="characters"
      state={characters}
      selected={character}
      onSelect={setCid}
      onReload={reload}
      onPage={setCharacterPage}
      scope={onlyUid !== null ? { uid: onlyUid, clear: () => setOnlyUid(null) } : undefined}
    />
  );

  return (
    <>
      <PageHeader title="账号与角色" description="选中一行后，在列表下方执行操作。" />
      <Panel>
        <div className="stack">
          <Segmented label="查询方式" options={MODES} value={mode.value} onChange={(m) => setParam("mode", m)} />
          <div className="query-row">
            {mode.placeholder ? (
              <input
                className="input"
                type="search"
                aria-label={mode.placeholder}
                placeholder={mode.placeholder}
                autoFocus
                data-gm-search
                value={text}
                onChange={(e) => setText(e.target.value)}
              />
            ) : (
              <Button icon="refresh" busy={accounts.loading || characters.loading} onClick={reload}>
                刷新在线列表
              </Button>
            )}
            <Switch label="过滤假人" checked={excludeBots} onChange={(on) => setParam("bots", on ? "" : "1")} />
          </div>
        </div>
      </Panel>
      {idle ? (
        <Empty title="输入关键词开始查询">也可以切换到“在线账号”或“在线角色”，直接列出当前在线。</Empty>
      ) : invalidUid ? (
        <Empty title="UID 只包含数字">如果要按名字查找，请切换到“按账号”或“按角色名”。</Empty>
      ) : accountsFollow ? (
        [characterPanel, accountPanel]
      ) : (
        [accountPanel, characterPanel]
      )}
    </>
  );
}

function pick<T>(items: T[] | undefined, isChosen: (item: T) => boolean): T | undefined {
  return items?.find(isChosen) ?? items?.[0];
}

type Results<T> = GmPageData<T>;
const NOTHING: Results<never> = { items: [], page: 1, page_size: PAGE_SIZE, total: 0 };

function usePageOf(key: string): [number, (page: number) => void] {
  const [at, setAt] = useState({ key, page: 1 });
  return [at.key === key ? at.page : 1, (page) => setAt({ key, page })];
}

function ResultCount({ data }: { data?: Results<unknown> }) {
  if (!data) return null;
  return (
    <span className="dim">
      共 {data.total} 个
    </span>
  );
}

function AccountPanel({
  state,
  selected,
  onSelect,
  onReload,
  onPage,
  onShowCharacters,
}: {
  state: AsyncState<Results<GmAccount>>;
  selected?: GmAccount;
  onSelect: (uid: number) => void;
  onReload: () => void;
  onPage: (page: number) => void;
  onShowCharacters?: () => void;
}) {
  return (
    <Panel title="账号" actions={<ResultCount data={state.data} />} flush>
      <AsyncBody state={state}>
        {(data) =>
          data.items.length === 0 ? (
            <Empty title="没有符合条件的账号" />
          ) : (
            <>
              <div className="table-wrap result-table">
                <table>
                  <thead>
                    <tr>
                      <th>账号</th>
                      <th>UID</th>
                      <th>在线状态</th>
                      <th>账号状态</th>
                      <th>最近登录 IP</th>
                      <th>最近登录</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.items.map((a) => (
                      <tr
                        key={a.uid}
                        className={a.uid === selected?.uid ? "is-selected" : undefined}
                        onClick={() => onSelect(a.uid)}
                      >
                        <td>
                          <label className="row-pick">
                            <input
                              type="radio"
                              name="gm-account"
                              checked={a.uid === selected?.uid}
                              onChange={() => onSelect(a.uid)}
                            />
                            {a.name}
                            {a.is_bot && <BotBadge />}
                          </label>
                        </td>
                        <td>{a.uid}</td>
                        <td>
                          <OnlinePill online={a.online} channel={a.channel} />
                        </td>
                        <td>
                          {a.banned ? (
                            <Pill tone="danger">
                              {banTerm(a) ? `封禁${banTerm(a)}` : "已封禁"}
                            </Pill>
                          ) : (
                            "正常"
                          )}
                        </td>
                        <td>{a.ip ?? "—"}</td>
                        <td className="nowrap" title={formatTime(a.last_login_at)}>
                          {formatRelative(a.last_login_at)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <Pager page={data} onPage={onPage} />
              {selected && (
                <AccountActions
                  key={selected.uid}
                  account={selected}
                  onChanged={onReload}
                  onShowCharacters={onShowCharacters}
                />
              )}
            </>
          )
        }
      </AsyncBody>
    </Panel>
  );
}

function CharacterPanel({
  state,
  selected,
  onSelect,
  onReload,
  onPage,
  scope,
}: {
  state: AsyncState<Results<GmCharacter>>;
  selected?: GmCharacter;
  onSelect: (cid: number) => void;
  onReload: () => void;
  onPage: (page: number) => void;
  scope?: { uid: number; clear: () => void };
}) {
  const { queue, enqueue } = useGm();
  const notify = useToast();
  const queued = new Set(queue.map((c) => c.cid));
  const items = state.data?.items ?? [];

  return (
    <Panel
      title="角色"
      actions={
        <>
          {scope && (
            <Button size="sm" variant="ghost" icon="close" onClick={scope.clear}>
              只看 UID {scope.uid}
            </Button>
          )}
          <ResultCount data={state.data} />
          {items.length > 1 && (
            <Button
              size="sm"
              icon="plus"
              onClick={() =>
                notify("ok", `已加入 ${enqueue(items)} 个角色到批量邮件预选`, {
                  to: "/gm/mail?mode=batch",
                  label: "去发送",
                })
              }
            >
              本页全部加入邮件预选
            </Button>
          )}
        </>
      }
      flush
    >
      <AsyncBody state={state}>
        {(data) =>
          items.length === 0 ? (
            <Empty title="没有符合条件的角色" />
          ) : (
            <>
              <div className="table-wrap result-table">
                <table>
                  <thead>
                    <tr>
                      <th>角色名</th>
                      <th>CID</th>
                      <th>账号</th>
                      <th>职业</th>
                      <th className="num">等级</th>
                      <th className="num">PVP</th>
                      <th>在线状态</th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((c) => (
                      <tr
                        key={c.cid}
                        className={c.cid === selected?.cid ? "is-selected" : undefined}
                        onClick={() => onSelect(c.cid)}
                      >
                        <td>
                          <label className="row-pick">
                            <input
                              type="radio"
                              name="gm-character"
                              checked={c.cid === selected?.cid}
                              onChange={() => onSelect(c.cid)}
                            />
                            {characterName(c)}
                            {c.is_bot && <BotBadge />}
                            {queued.has(c.cid) && <Pill>已预选</Pill>}
                          </label>
                        </td>
                        <td>{c.cid}</td>
                        <td>{c.account || c.uid || "—"}</td>
                        <td>{jobLabel(c)}</td>
                        <td className="num">{c.level ?? "—"}</td>
                        <td className="num">{c.pvp_grade ?? "—"}</td>
                        <td>
                          <OnlinePill online={c.online} channel={c.channel} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <Pager page={data} onPage={onPage} />
              {selected && <CharacterActions key={selected.cid} character={selected} onChanged={onReload} />}
            </>
          )
        }
      </AsyncBody>
    </Panel>
  );
}
