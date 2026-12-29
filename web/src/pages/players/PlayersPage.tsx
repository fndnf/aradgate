import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import * as gm from "../../api/gm";
import type { GmAccount, GmCharacter, GmPage as GmPageData } from "../../api/types";
import { banTerm } from "../../components/gm/AccountActions";
import { AsyncBody, BotBadge, OnlinePill, Pager, Segmented } from "../../components/gm/controls";
import { characterName, characterRef, useGm } from "../../components/gm/GmContext";
import { Button, Empty, PageHeader, Panel, Pill, Switch } from "../../components/ui";
import { formatRelative, formatTime } from "../../lib/format";
import { jobLabel } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useDebounced } from "../../lib/useDebounced";
import { useToast } from "../../state/ToastContext";
import { PlayerInspector } from "./PlayerInspector";

const PAGE_SIZE = 50;

type EntityView = "chars" | "accounts";
type SearchMode = "online" | "name" | "uid";

export function PlayersPage() {
  const [params, setParams] = useSearchParams();
  const notify = useToast();
  const { queue, enqueue, dequeue, patch } = useGm();

  const view: EntityView = params.get("view") === "accounts" ? "accounts" : "chars";
  const urlMode = params.get("mode");
  const mode: SearchMode =
    urlMode === "uid"
      ? "uid"
      : urlMode === "name" || urlMode === "char" || urlMode === "account"
        ? "name"
        : params.get("q")
          ? "name"
          : "online";
  const excludeBots = params.get("bots") !== "1";

  const [text, setText] = useState(params.get("q") ?? "");
  const q = useDebounced(text.trim());

  const uidParam = Number(params.get("uid"));
  const cidParam = Number(params.get("cid"));
  const selectedUid = Number.isInteger(uidParam) && uidParam > 0 ? uidParam : null;
  const selectedCid = Number.isInteger(cidParam) && cidParam > 0 ? cidParam : null;

  const updateParams = (updates: Record<string, string | null>) =>
    setParams(
      (p) => {
        for (const [k, v] of Object.entries(updates)) {
          if (v === null || v === "") p.delete(k);
          else p.set(k, v);
        }
        return p;
      },
      { replace: true },
    );

  useEffect(() => {
    const currentQ = params.get("q") ?? "";
    if (q === currentQ) return;
    const next: Record<string, string | null> = { q: q || null };
    if (q && mode === "online") {
      next.mode = /^\d+$/.test(q) ? "uid" : "name";
    }
    updateParams(next);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q]);

  const keyword = mode === "online" ? "" : q;
  const idle = mode !== "online" && !q;
  const invalidUid = mode === "uid" && q !== "" && !/^\d+$/.test(q);
  const skip = idle || invalidUid;

  const queryKey = JSON.stringify([view, mode, keyword, excludeBots]);
  const [pageState, setPageState] = useState({ key: queryKey, page: 1 });
  const pageNo = pageState.key === queryKey ? pageState.page : 1;
  const setPageNo = (page: number) => setPageState({ key: queryKey, page });

  const charsState = useAsync<GmPageData<GmCharacter>>(
    async (signal) => {
      if (skip || view !== "chars") return EMPTY_PAGE;
      const apiMode = mode === "online" ? "online" : mode === "uid" ? "uid" : "char";
      return gm.listCharacters({ mode: apiMode, q: keyword, exclude_bots: excludeBots, page: pageNo, page_size: PAGE_SIZE }, signal);
    },
    `chars:${queryKey}#${pageNo}`,
  );

  const accountsState = useAsync<GmPageData<GmAccount>>(
    async (signal) => {
      if (skip || view !== "accounts") return EMPTY_PAGE;
      const apiMode = mode === "online" ? "online" : mode === "uid" ? "uid" : "account";
      return gm.listAccounts({ mode: apiMode, q: keyword, exclude_bots: excludeBots, page: pageNo, page_size: PAGE_SIZE }, signal);
    },
    `accounts:${queryKey}#${pageNo}`,
  );

  const activeState = view === "chars" ? charsState : accountsState;
  const queuedSet = new Set(queue.map((c) => c.cid));

  const openInspector = (uid: number, cid?: number | null) => {
    updateParams({ uid: String(uid), cid: cid ? String(cid) : null });
  };
  const closeInspector = () => updateParams({ uid: null, cid: null });

  const toggleQueueChar = (c: GmCharacter) => {
    if (queuedSet.has(c.cid)) dequeue(c.cid);
    else enqueue([characterRef(c)]);
  };

  const pageChars = charsState.data?.items ?? [];
  const allPageQueued = pageChars.length > 0 && pageChars.every((c) => queuedSet.has(c.cid));
  const toggleAllPageChars = () => {
    if (allPageQueued) {
      const ids = new Set(pageChars.map((c) => c.cid));
      patch({ queue: queue.filter((c) => !ids.has(c.cid)) });
    } else {
      const added = enqueue(pageChars);
      if (added > 0) notify("ok", `已加入 ${added} 个角色到批量邮件队列`);
    }
  };

  return (
    <>
      <PageHeader
        title="玩家"
        description="点击任意行在右侧检查栏直接处理；勾选角色用于批量邮件，默认不预选。"
        actions={
          <Button icon="refresh" busy={activeState.loading && !!activeState.data} onClick={activeState.reload}>
            刷新
          </Button>
        }
      />

      <div className={selectedUid ? "players-layout has-inspector" : "players-layout"}>
        <div className="stack">
          <Panel flush>
            <div className="players-toolbar">
              <Segmented
                label="查看对象"
                options={[
                  { value: "chars", label: "角色" },
                  { value: "accounts", label: "账号" },
                ]}
                value={view}
                onChange={(v) => updateParams({ view: v === "chars" ? null : v })}
              />
              <Segmented
                label="查询范围"
                options={[
                  { value: "online", label: "当前在线" },
                  { value: "name", label: view === "chars" ? "按角色名" : "按账号名" },
                  { value: "uid", label: "按 UID" },
                ]}
                value={mode}
                onChange={(m) => {
                  if (m === "online") setText("");
                  updateParams({ mode: m === "online" ? null : m, q: m === "online" ? null : q || null });
                }}
              />
              <input
                className="input players-search"
                type="search"
                aria-label="搜索玩家"
                placeholder={
                  mode === "uid"
                    ? "输入账号 UID（按 / 聚焦）"
                    : view === "chars"
                      ? "输入角色名或 UID 搜索（按 / 聚焦）"
                      : "输入账号名或 UID 搜索（按 / 聚焦）"
                }
                data-gm-search
                value={text}
                onChange={(e) => setText(e.target.value)}
              />
              <div className="players-toolbar-end">
                <Switch
                  label="过滤假人"
                  checked={excludeBots}
                  onChange={(on) => updateParams({ bots: on ? null : "1" })}
                />
                {activeState.data && !skip && (
                  <span className="dim nowrap">共 {activeState.data.total} 条</span>
                )}
              </div>
            </div>

            {idle ? (
              <Empty title="输入关键词开始查找">也可以切换到“当前在线”直接查看在线玩家。</Empty>
            ) : invalidUid ? (
              <Empty title="UID 只能包含数字">如果要按名称搜索，请切换到按名称查找。</Empty>
            ) : view === "chars" ? (
              <AsyncBody state={charsState}>
                {(data) =>
                  data.items.length === 0 ? (
                    <Empty title={mode === "online" ? "当前没有在线角色" : "没有找到匹配的角色"}>
                      {excludeBots ? "已过滤假人，可关闭“过滤假人”查看全部。" : undefined}
                    </Empty>
                  ) : (
                    <>
                      <div className="table-wrap players-table-wrap">
                        <table>
                          <thead>
                            <tr>
                              <th className="col-check">
                                <input
                                  type="checkbox"
                                  aria-label="全选本页加入批量邮件"
                                  checked={allPageQueued}
                                  onChange={toggleAllPageChars}
                                />
                              </th>
                              <th>角色</th>
                              <th>所属账号</th>
                              <th>职业</th>
                              <th className="num">等级</th>
                              <th>在线状态</th>
                              <th>
                                <span className="visually-hidden">操作</span>
                              </th>
                            </tr>
                          </thead>
                          <tbody>
                            {data.items.map((c) => {
                              const isSelected = selectedCid === c.cid || (selectedUid === c.uid && selectedCid === null);
                              return (
                                <tr
                                  key={c.cid}
                                  className={isSelected ? "is-selected" : undefined}
                                  onClick={() => openInspector(c.uid, c.cid)}
                                >
                                  <td className="col-check" onClick={(e) => e.stopPropagation()}>
                                    <input
                                      type="checkbox"
                                      aria-label={`勾选 ${characterName(c)}`}
                                      checked={queuedSet.has(c.cid)}
                                      onChange={() => toggleQueueChar(c)}
                                    />
                                  </td>
                                  <td>
                                    <div className="cell-title">
                                      <span>{characterName(c)}</span>
                                      {c.is_bot && <BotBadge uid={c.uid} />}
                                    </div>
                                    <small className="dim mono">CID {c.cid}</small>
                                  </td>
                                  <td>
                                    <span>{c.account || "—"}</span>
                                    <small className="dim cell-sub mono">UID {c.uid}</small>
                                  </td>
                                  <td>{jobLabel(c)}</td>
                                  <td className="num">Lv.{c.level ?? "—"}</td>
                                  <td>
                                    <OnlinePill online={c.online} channel={c.channel} />
                                  </td>
                                  <td onClick={(e) => e.stopPropagation()}>
                                    <div className="row-actions">
                                      <Link
                                        to={`/players/${c.uid}?cid=${c.cid}`}
                                        className="btn btn-ghost btn-sm"
                                      >
                                        工作台
                                      </Link>
                                    </div>
                                  </td>
                                </tr>
                              );
                            })}
                          </tbody>
                        </table>
                      </div>
                      <Pager page={data} onPage={setPageNo} />
                    </>
                  )
                }
              </AsyncBody>
            ) : (
              <AsyncBody state={accountsState}>
                {(data) =>
                  data.items.length === 0 ? (
                    <Empty title={mode === "online" ? "当前没有在线账号" : "没有找到匹配的账号"} />
                  ) : (
                    <>
                      <div className="table-wrap players-table-wrap">
                        <table>
                          <thead>
                            <tr>
                              <th>账号</th>
                              <th>UID</th>
                              <th>在线状态</th>
                              <th>账号状态</th>
                              <th>最近登录 IP</th>
                              <th>最近登录</th>
                              <th>
                                <span className="visually-hidden">操作</span>
                              </th>
                            </tr>
                          </thead>
                          <tbody>
                            {data.items.map((a) => (
                              <tr
                                key={a.uid}
                                className={selectedUid === a.uid ? "is-selected" : undefined}
                                onClick={() => openInspector(a.uid)}
                              >
                                <td>
                                  <div className="cell-title">
                                    <span>{a.name}</span>
                                    {a.is_bot && <BotBadge uid={a.uid} />}
                                  </div>
                                </td>
                                <td className="mono">{a.uid}</td>
                                <td>
                                  <OnlinePill online={a.online} channel={a.channel} />
                                </td>
                                <td>
                                  {a.banned ? (
                                    <Pill tone="danger">{banTerm(a) ? `封禁${banTerm(a)}` : "已封禁"}</Pill>
                                  ) : (
                                    <span className="dim">正常</span>
                                  )}
                                </td>
                                <td className="mono">{a.ip ?? "—"}</td>
                                <td className="nowrap" title={formatTime(a.last_login_at)}>
                                  {formatRelative(a.last_login_at)}
                                </td>
                                <td onClick={(e) => e.stopPropagation()}>
                                  <div className="row-actions">
                                    <Link to={`/players/${a.uid}`} className="btn btn-ghost btn-sm">
                                      工作台
                                    </Link>
                                  </div>
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                      <Pager page={data} onPage={setPageNo} />
                    </>
                  )
                }
              </AsyncBody>
            )}
          </Panel>

          {queue.length > 0 && (
            <div className="batch-dock" role="region" aria-label="批量邮件队列">
              <span>
                已勾选 <b>{queue.length}</b> 个角色加入批量邮件队列
              </span>
              <div className="actions">
                <Button size="sm" variant="ghost" onClick={() => patch({ queue: [] })}>
                  清空
                </Button>
                <Link to="/mail?mode=batch" className="btn btn-primary btn-sm">
                  去发批量邮件 →
                </Link>
              </div>
            </div>
          )}
        </div>

        {selectedUid && (
          <>
            <button
              type="button"
              className="inspector-scrim"
              aria-label="关闭检查栏"
              onClick={closeInspector}
            />
            <PlayerInspector
              uid={selectedUid}
              cid={selectedCid}
              onSelectCid={(nextCid) => updateParams({ cid: String(nextCid) })}
              onClose={closeInspector}
              onChanged={activeState.reload}
            />
          </>
        )}
      </div>
    </>
  );
}

const EMPTY_PAGE: GmPageData<never> = { items: [], page: 1, page_size: PAGE_SIZE, total: 0 };
