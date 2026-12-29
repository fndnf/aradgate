import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import * as gm from "../../api/gm";
import type { GameEvent, GameEventRequest } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { AsyncBody, NumberField, Segmented } from "../../components/gm/controls";
import { Button, Empty, Fact, Field, Notice, PageHeader, Panel, Pill } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatTime } from "../../lib/format";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { OnlineRewardPanel, RatioPanel } from "./CeraPage";

const EMPTY: GameEventRequest = { event_type: 0, parameter1: 0, parameter2: 0, server_id: 0, expl: "" };

export function EventsPage() {
  const [params, setParams] = useSearchParams();
  const tab = params.get("tab") === "online-reward" ? "online-reward" : "events";
  const onlineReward = useAsync(gm.getOnlineReward, tab === "online-reward" ? "on" : "", tab === "online-reward" ? 15_000 : undefined);
  const ratio = useAsync(gm.getCeraRatio);

  return (
    <>
      <PageHeader title="活动与赠送" description="配置游戏内活动，或开启角色在线定时赠送点券与代币。" />
      <Segmented
        label="活动与赠送分类"
        options={[
          { value: "events", label: "游戏活动" },
          { value: "online-reward", label: "在线自动赠送与点券比例" },
        ]}
        value={tab}
        onChange={(next) => setParams(next === "events" ? {} : { tab: next }, { replace: true })}
      />
      {tab === "online-reward" ? (
        <div className="stack">
          <OnlineRewardPanel state={onlineReward} onGranted={() => undefined} />
          <RatioPanel ratio={ratio} />
        </div>
      ) : (
        <GameEventsSection />
      )}
    </>
  );
}

function GameEventsSection() {
  const notify = useToast();
  const presets = useAsync(gm.listEventPresets);
  const events = useAsync(gm.listEvents);
  const [form, setForm] = useState(EMPTY);
  const [presetId, setPresetId] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<GameEvent | null>(null);
  const set = (next: Partial<GameEventRequest>) => setForm((f) => ({ ...f, ...next }));

  const nameOf = (e: GameEvent) =>
    e.name || e.expl || presets.data?.find((p) => p.event_type === e.event_type)?.name || `活动 ${e.event_type}`;
  const duplicate = events.data?.find((e) => e.active && e.event_type === form.event_type);

  return (
    <>
      <div className="launcher">
        <Panel title="添加活动">
          <form
            className="stack"
            onSubmit={async (e) => {
              e.preventDefault();
              if (form.event_type <= 0) return;
              setAdding(true);
              try {
                await gm.addEvent({ ...form, expl: form.expl.trim() });
                notify("ok", `已添加活动：${form.expl.trim() || form.event_type}`);
                setForm(EMPTY);
                setPresetId(null);
                events.reload();
              } catch (err) {
                notify("danger", `添加失败：${errorMessage(err)}`);
              }
              setAdding(false);
            }}
          >
            <div className="grid-2">
              <NumberField
                label="活动编码"
                hint="对应 event_type。"
                value={form.event_type}
                onChange={(event_type) => set({ event_type })}
              />
              <NumberField
                label="服务器编号"
                hint="对应 server_id。"
                value={form.server_id}
                onChange={(server_id) => set({ server_id })}
              />
              <NumberField label="参数 1" hint="对应 parameter1。" value={form.parameter1} onChange={(parameter1) => set({ parameter1 })} />
              <NumberField label="参数 2" hint="对应 parameter2。" value={form.parameter2} onChange={(parameter2) => set({ parameter2 })} />
            </div>
            <Field label="活动说明">
              {(p) => (
                <input {...p} className="input" maxLength={200} value={form.expl} onChange={(e) => set({ expl: e.target.value })} />
              )}
            </Field>
            {duplicate && form.event_type > 0 && (
              <Notice tone="warn">编码 {form.event_type} 已经有一条生效中的活动：{nameOf(duplicate)}。</Notice>
            )}
            <div>
              <Button type="submit" variant="primary" icon="plus" busy={adding} disabled={form.event_type <= 0}>
                添加活动
              </Button>
            </div>
          </form>
        </Panel>
        <Panel title="常用预设" flush>
          <AsyncBody state={presets}>
            {(all) =>
              all.length === 0 ? (
                <Empty title="服务端没有提供预设" />
              ) : (
                <ul className="preset-list">
                  {all.map((p) => (
                    <li key={p.id}>
                      <button
                        type="button"
                        aria-pressed={p.id === presetId}
                        onClick={() => {
                          setPresetId(p.id);
                          setForm({
                            event_type: p.event_type,
                            parameter1: p.parameter1,
                            parameter2: p.parameter2,
                            server_id: p.server_id ?? form.server_id,
                            expl: p.expl || p.name,
                          });
                        }}
                      >
                        <b>{p.name}</b>
                        <small className="dim">
                          编码 {p.event_type}，参数 {p.parameter1} / {p.parameter2}
                        </small>
                      </button>
                    </li>
                  ))}
                </ul>
              )
            }
          </AsyncBody>
        </Panel>
      </div>
      <Panel
        title="已配置的活动"
        description={
          <>
            如果添加或停用后游戏内没有变化，请<Link to="/ops/channel">重启频道</Link>。
          </>
        }
        actions={
          <Button size="sm" icon="refresh" busy={events.loading && !!events.data} onClick={events.reload}>
            刷新
          </Button>
        }
        flush
      >
        <AsyncBody state={events}>
          {(all) =>
            all.length === 0 ? (
              <Empty title="现在没有活动">从上面选择一个预设，或填写自定义编码。</Empty>
            ) : (
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>活动</th>
                      <th>状态</th>
                      <th className="num">编码</th>
                      <th className="num">参数 1</th>
                      <th className="num">参数 2</th>
                      <th className="num">服务器</th>
                      <th>开始时间</th>
                      <th>
                        <span className="visually-hidden">操作</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {all.map((e) => (
                      <tr key={e.log_id} className={e.active ? undefined : "is-inactive"}>
                        <td>
                          <b>{nameOf(e)}</b>
                        </td>
                        <td>
                          <Pill tone={e.active ? "ok" : "neutral"} dot>
                            {e.active ? "生效中" : "已停用"}
                          </Pill>
                        </td>
                        <td className="num">{e.event_type}</td>
                        <td className="num">{e.parameter1}</td>
                        <td className="num">{e.parameter2}</td>
                        <td className="num">{e.server_id}</td>
                        <td className="nowrap">{formatTime(e.started_at)}</td>
                        <td>
                          <div className="row-actions">
                            <Button size="sm" variant="danger" onClick={() => setRemoving(e)}>
                              {e.active ? "停用" : "删除"}
                            </Button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )
          }
        </AsyncBody>
      </Panel>
      {removing && (
        <ConfirmModal
          title={removing.active ? "停用活动" : "删除活动"}
          confirmLabel={removing.active ? "停用" : "删除"}
          onClose={() => setRemoving(null)}
          onConfirm={async () => {
            await gm.removeEvent(removing.log_id);
            notify("ok", `已${removing.active ? "停用" : "删除"}活动：${nameOf(removing)}`);
            events.reload();
          }}
        >
          <p>{removing.active ? "停用后可以用下面的参数重新添加。" : "会移除这条已停用的活动记录。"}</p>
          <dl className="facts">
            <Fact label="活动">{nameOf(removing)}</Fact>
            <Fact label="编码">{removing.event_type}</Fact>
            <Fact label="参数">
              {removing.parameter1} / {removing.parameter2}
            </Fact>
            <Fact label="服务器">{removing.server_id}</Fact>
          </dl>
        </ConfirmModal>
      )}
    </>
  );
}
