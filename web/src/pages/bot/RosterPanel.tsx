import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import * as api from "../../api/bot";
import type { BotEntry, BotOutfit, BotStatus } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { BotBadge } from "../../components/gm/controls";
import { Button, Empty, Notice, Panel, Pill } from "../../components/ui";
import { useToast } from "../../state/ToastContext";
import { EntryModal } from "./EntryModal";
import { botName, StateDetail, StatePill } from "./shared";

function outfitSummary({ equipment, avatars, pet }: BotOutfit): string {
  const parts = [
    equipment.length > 0 && `装备 ${equipment.length}`,
    avatars.length > 0 && `时装 ${avatars.length}`,
    pet > 0 && "宠物",
  ].filter(Boolean);
  return parts.length ? parts.join("，") : "未设置";
}

export function RosterPanel({ status, onChanged }: { status: BotStatus; onChanged: () => void }) {
  const notify = useToast();
  const [params, setParams] = useSearchParams();
  const urlQuery = params.get("q") ?? "";
  const [query, setQuery] = useState(urlQuery);
  const [editing, setEditing] = useState<BotEntry | "new" | null>(null);
  const [removing, setRemoving] = useState<BotEntry | null>(null);

  useEffect(() => {
    setQuery(urlQuery);
  }, [urlQuery]);

  const onQueryChange = (next: string) => {
    setQuery(next);
    setParams(
      (p) => {
        if (next.trim()) p.set("q", next.trim());
        else p.delete("q");
        return p;
      },
      { replace: true },
    );
  };

  const q = query.trim().toLowerCase();
  const shown = status.bots.filter(
    (b) =>
      !q ||
      [b.charac_name, b.account_name, b.group].some((s) => s.toLowerCase().includes(q)) ||
      [b.uid, b.charac_no].some((n) => String(n) === q),
  );

  return (
    <Panel
      flush
      title="假人名单"
      actions={
        <>
          {status.total > 0 && (
            <input
              className="input bot-filter"
              type="search"
              aria-label="筛选名单"
              placeholder="角色、账号、分组或 UID"
              value={query}
              onChange={(e) => onQueryChange(e.target.value)}
            />
          )}
          <Button size="sm" icon="plus" onClick={() => setEditing("new")}>
            添加假人
          </Button>
        </>
      }
    >
      <div className="pad">
        <Notice tone="info">
          名单里的账号（包括离线和停用的）在 GM 控制台带有 <BotBadge /> 标记。勾选“过滤假人”时，玩家查询、在线统计和批量邮件会自动过滤它们。
        </Notice>
      </div>
      {status.total === 0 ? (
        <Empty title="名单是空的">
          先在游戏里或通过登录器准备好账号和角色，再点击“添加假人”。请使用专门的账号，不要添加真实玩家。
        </Empty>
      ) : shown.length === 0 ? (
        <Empty title="没有符合条件的假人" />
      ) : (
        <div className="table-wrap bot-roster">
          <table>
            <thead>
              <tr>
                <th>角色</th>
                <th>账号</th>
                <th>分组</th>
                <th>状态</th>
                <th>外观模板</th>
                <th>
                  <span className="visually-hidden">操作</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((b) => (
                <tr key={b.uid}>
                  <td>
                    <Link to={`/players/${b.uid}?cid=${b.charac_no}`} style={{ fontWeight: 600 }}>
                      {botName(b)}
                    </Link>
                    <small className="bot-detail">
                      CID {b.charac_no}，位置 {b.charac_slot + 1}
                    </small>
                  </td>
                  <td>
                    <Link to={`/players/${b.uid}`}>{b.account_name || `UID ${b.uid}`}</Link>
                    <small className="bot-detail">UID {b.uid}</small>
                  </td>
                  <td>{b.group || <span className="dim">未分组</span>}</td>
                  <td>
                    <span className="bot-channel">
                      <StatePill bot={b} />
                      {!b.enabled && <Pill tone="warn">已停用</Pill>}
                    </span>
                    <StateDetail bot={b} />
                  </td>
                  <td>{outfitSummary(b.outfit)}</td>
                  <td>
                    <div className="row-actions">
                      <Button size="sm" onClick={() => setEditing(b)}>
                        编辑
                      </Button>
                      <Button size="sm" variant="danger" onClick={() => setRemoving(b)}>
                        移除
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && (
        <EntryModal
          entry={editing === "new" ? null : editing}
          status={status}
          onSaved={onChanged}
          onClose={() => setEditing(null)}
        />
      )}
      {removing && (
        <ConfirmModal
          title="移除假人"
          confirmLabel="移除"
          onConfirm={async () => {
            await api.removeBotEntry(removing.uid);
            notify("ok", `${botName(removing)} 已移出名单`);
            onChanged();
          }}
          onClose={() => setRemoving(null)}
        >
          <p>
            {botName(removing)}（UID {removing.uid}）{removing.state !== "STOP" && "会立即下线，并"}从名单中移除。
          </p>
          <p>账号和角色不会删除，但 GM 控制台会把它当作普通玩家，批量邮件也会发给它。</p>
        </ConfirmModal>
      )}
    </Panel>
  );
}
