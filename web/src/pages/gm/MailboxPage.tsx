import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import * as gm from "../../api/gm";
import type { MailFilter } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { AsyncBody, Pager, Segmented } from "../../components/gm/controls";
import type { CharacterRef } from "../../components/gm/GmContext";
import { ItemBadge } from "../../components/gm/ItemBadge";
import { CharacterPicker } from "../../components/gm/SearchSelect";
import { Button, Empty, Hash, Notice, PageHeader, Panel, Pill } from "../../components/ui";
import { formatTime } from "../../lib/format";
import { formatCount } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";

const PAGE_SIZE = 20;
type View = "all" | "char" | "read" | "unread";
const VIEWS: { value: View; label: string }[] = [
  { value: "all", label: "全部邮件" },
  { value: "char", label: "单角色邮件" },
  { value: "read", label: "已读邮件" },
  { value: "unread", label: "未读邮件" },
];

export function MailboxPage() {
  return (
    <>
      <PageHeader title="邮件管理" description="查看已投递的邮件，清理玩家已经领取的记录。" />
      <MailboxContent />
    </>
  );
}

export function MailboxContent() {
  const [params, setParams] = useSearchParams();
  const view = VIEWS.find((v) => v.value === params.get("view"))?.value ?? "all";
  const cidParam = Number(params.get("cid"));
  const [character, setCharacter] = useState<CharacterRef | null>(
    Number.isInteger(cidParam) && cidParam > 0 ? { cid: cidParam, uid: 0, name: "", account: "", is_bot: false } : null,
  );
  const [charFilter, setCharFilter] = useState<MailFilter>("all");
  const [pageNo, setPageNo] = useState(1);
  const [pruning, setPruning] = useState(false);

  const waiting = view === "char" && !character;
  const filter = view === "char" ? charFilter : view;
  const cid = view === "char" ? character?.cid : undefined;
  useEffect(() => setPageNo(1), [filter, cid]);

  const state = useAsync(
    async (signal) =>
      waiting ? null : gm.listMail({ filter, charac_no: cid, page: pageNo, page_size: PAGE_SIZE }, signal),
    JSON.stringify([waiting, filter, cid, pageNo]),
  );

  return (
    <>
      <div className="toolbar-row">
        <Segmented
          label="邮件范围"
          options={VIEWS}
          value={view}
          onChange={(v) =>
            setParams(
              (p) => {
                p.set("mode", "mailbox");
                if (v === "all") p.delete("view");
                else p.set("view", v);
                if (v !== "char") p.delete("cid");
                return p;
              },
              { replace: true },
            )
          }
        />
        <Button size="sm" variant="danger" onClick={() => setPruning(true)}>
          清空全部已领取邮件
        </Button>
      </div>
      {view === "char" && (
        <Panel title="收件角色">
          <div className="stack">
            <CharacterPicker value={character} onChange={setCharacter} />
            {character && (
              <Segmented
                label="邮件状态"
                options={[
                  { value: "all", label: "全部状态" },
                  { value: "unread", label: "未读" },
                  { value: "read", label: "已读" },
                ]}
                value={charFilter}
                onChange={setCharFilter}
              />
            )}
          </div>
        </Panel>
      )}
      {!waiting && (
        <Panel
          title={VIEWS.find((v) => v.value === view)?.label}
          actions={
            <>
              {state.data && <span className="dim">共 {formatCount(state.data.total)} 封</span>}
              <Button size="sm" icon="refresh" busy={state.loading && !!state.data} onClick={state.reload}>
                刷新
              </Button>
            </>
          }
          flush
        >
          <AsyncBody state={state}>
            {(data) =>
              !data || data.items.length === 0 ? (
                <Empty title="没有符合条件的邮件" />
              ) : (
                <>
                  <div className={state.loading ? "table-wrap is-stale" : "table-wrap"}>
                    <table>
                      <thead>
                        <tr>
                          <th>收件角色</th>
                          <th>物品</th>
                          <th>代码</th>
                          <th className="num">数量</th>
                          <th className="num">金币</th>
                          <th>状态</th>
                          <th>发送时间</th>
                          <th>领取时间</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.items.map((m, i) => (
                          <tr key={m.id || i} title={m.title}>
                            <td>
                              <b>{m.character || "—"}</b>
                              <small className="dim"> {m.cid || ""}</small>
                            </td>
                            <td>
                              {m.item_id ? (
                                <ItemBadge
                                  name={m.item_name}
                                  itemId={m.item_id}
                                  rarity={m.item_rarity}
                                  upgrade={m.upgrade}
                                  amplifyOption={m.amplify_option}
                                  amplifyValue={m.amplify_value}
                                  seperateUpgrade={m.seperate_upgrade}
                                  sealFlag={m.seal_flag}
                                />
                              ) : m.gold ? (
                                "金币"
                              ) : (
                                "无附件"
                              )}
                            </td>
                            <td>{m.item_id ? <Hash value={String(m.item_id)} /> : "—"}</td>
                            <td className="num">{m.item_id ? formatCount(m.count) : "—"}</td>
                            <td className="num">{m.gold ? formatCount(m.gold) : "—"}</td>
                            <td>
                              {m.read === undefined ? (
                                <span className="dim">未知</span>
                              ) : (
                                <Pill tone={m.read ? "neutral" : "ok"} dot>
                                  {m.read ? "已读" : "未读"}
                                </Pill>
                              )}
                            </td>
                            <td className="nowrap">{formatTime(m.sent_at)}</td>
                            <td className="nowrap">{formatTime(m.received_at)}</td>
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
        </Panel>
      )}
      {pruning && (
        <PruneModal
          onClose={() => setPruning(false)}
          onDone={() => {
            setPageNo(1);
            state.reload();
          }}
        />
      )}
    </>
  );
}

function PruneModal({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const notify = useToast();
  const preview = useAsync(gm.previewPruneMail);
  const count = preview.data?.affected_count;
  return (
    <ConfirmModal
      title="清空全部已领取邮件"
      confirmLabel={count === undefined ? "清空" : `清空 ${formatCount(count)} 封`}
      blocked={!count}
      onClose={onClose}
      onConfirm={async () => {
        const deleted = await gm.pruneMail();
        notify("ok", deleted === undefined ? "已清空已领取邮件" : `已清空 ${formatCount(deleted)} 封已领取邮件`);
        onDone();
      }}
    >
      <p>会删除全服所有角色已经领取的邮件记录，无法恢复。未领取的邮件不受影响。</p>
      {preview.loading && <p className="dim">正在统计数量</p>}
      {preview.error && (
        <Notice
          action={
            <Button size="sm" onClick={preview.reload}>
              重试
            </Button>
          }
        >
          没能统计数量：{preview.error}
        </Notice>
      )}
      {count !== undefined && (
        <Notice tone={count === 0 ? "ok" : "warn"}>
          {count === 0 ? "没有需要清理的邮件。" : `共 ${formatCount(count)} 封已领取邮件会被删除。`}
          {preview.data?.warnings.map((w) => (
            <div key={w}>{w}</div>
          ))}
        </Notice>
      )}
    </ConfirmModal>
  );
}
