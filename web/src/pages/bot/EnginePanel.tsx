import { useState } from "react";
import * as api from "../../api/bot";
import type { BotStatus } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { NumberField, Segmented } from "../../components/gm/controls";
import { Button, Fact, Field, Notice, Panel, Pill } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatRelative } from "../../lib/format";
import { useToast } from "../../state/ToastContext";

type Scope = "all" | "count";

export function EnginePanel({ status, onChanged }: { status: BotStatus; onChanged: () => void }) {
  const notify = useToast();
  const [scope, setScope] = useState<Scope>("count");
  const [count, setCount] = useState(5);
  const [group, setGroup] = useState("");
  const [busy, setBusy] = useState<"start" | "stop" | null>(null);
  const [confirming, setConfirming] = useState(false);

  const picked = status.groups.includes(group) ? group : "";
  const target = { count: scope === "count" ? Math.max(1, count) : undefined, group: picked || undefined };
  const active = status.bots.filter((b) => b.state !== "STOP" && !b.stopping);
  const pending = status.bots.filter((b) => b.state === "INIT" || b.state === "LOGIN").length;
  const failed = status.bots.filter((b) => b.state === "WRONG").length;
  const leaving = status.bots.filter((b) => b.stopping || b.state === "CLEAN").length;

  const stop = async () => {
    const n = await api.stopBots(scope === "all" && !picked ? { all: true } : target);
    notify("ok", n ? `${n} 个假人正在下线` : "没有需要下线的假人");
    onChanged();
  };
  const run = async (kind: "start" | "stop", task: () => Promise<void>) => {
    setBusy(kind);
    try {
      await task();
    } catch (err) {
      notify("danger", errorMessage(err));
    }
    setBusy(null);
  };

  return (
    <Panel
      title="运行状态"
      actions={
        <>
          <Pill tone={status.enabled ? "ok" : "neutral"} dot>
            {status.enabled ? "引擎已开启" : "引擎已关闭"}
          </Pill>
          {pending > 0 && <Pill tone="info">{pending} 个正在上线</Pill>}
          {leaving > 0 && <Pill>{leaving} 个正在下线</Pill>}
          {failed > 0 && <Pill tone="danger">{failed} 个异常</Pill>}
        </>
      }
    >
      <div className="stack">
        <dl className="balances">
          <div>
            <dt>在线假人</dt>
            <dd>{status.online}</dd>
          </div>
          <div>
            <dt>名单总数</dt>
            <dd>{status.total}</dd>
          </div>
        </dl>
        <dl className="facts">
          <Fact label="频道">
            <span className="bot-channel">
              <span className="mono">
                {status.channel.host}:{status.channel.port}
              </span>
              {!status.channel.checked_at ? (
                <Pill>检测中</Pill>
              ) : status.channel.reachable ? (
                <Pill tone="ok">已就绪</Pill>
              ) : (
                <Pill tone="danger">未就绪</Pill>
              )}
            </span>
          </Fact>
          <Fact label="上下线速率">每秒 {status.config.ramp_per_sec} 个</Fact>
        </dl>
        {status.recovering_since ? (
          <Notice tone="info">
            服务端重启后正在等待频道就绪（{formatRelative(status.recovering_since)}开始），就绪后假人会自动逐个上线。点击“下线”并选择全部可以取消。
          </Notice>
        ) : (
          status.channel.checked_at &&
          !status.channel.reachable && (
            <Notice tone="warn">{api.explainBotError(status.channel.error ?? "")}假人会按间隔自动重试。</Notice>
          )
        )}
        <div className="bot-batch">
          <Segmented
            label="操作范围"
            options={[
              { value: "count", label: "指定数量" },
              { value: "all", label: "全部" },
            ]}
            value={scope}
            onChange={setScope}
          />
          <div className="grid-2">
            {scope === "count" && <NumberField label="数量" min={1} max={100000} value={count} onChange={setCount} />}
            <Field label="分组">
              {(p) => (
                <select {...p} className="input" value={picked} onChange={(e) => setGroup(e.target.value)}>
                  <option value="">所有分组</option>
                  {status.groups.map((g) => (
                    <option key={g}>{g}</option>
                  ))}
                </select>
              )}
            </Field>
          </div>
          <div className="actions">
            <Button
              variant="primary"
              icon="play"
              busy={busy === "start"}
              disabled={!status.enabled || status.total === 0 || busy !== null}
              onClick={() =>
                void run("start", async () => {
                  const n = await api.startBots(target);
                  notify("ok", n ? `${n} 个假人正在上线` : "符合条件的假人都已上线");
                  onChanged();
                })
              }
            >
              上线
            </Button>
            <Button
              icon="pause"
              busy={busy === "stop"}
              disabled={(active.length === 0 && !status.recovering_since) || busy !== null}
              onClick={() => (scope === "all" ? setConfirming(true) : void run("stop", stop))}
            >
              下线
            </Button>
            {!status.enabled && <span className="field-hint">先打开右上角的引擎总开关。</span>}
          </div>
        </div>
      </div>
      {confirming && (
        <ConfirmModal
          title={picked ? `下线分组“${picked}”` : "下线全部假人"}
          confirmLabel="下线"
          onConfirm={stop}
          onClose={() => setConfirming(false)}
        >
          <p>
            {picked
              ? `“${picked}”中的假人会按设定速率依次离开城镇。`
              : `${active.length} 个假人会按设定速率依次离开城镇，等待中的自动恢复也会取消。`}
          </p>
        </ConfirmModal>
      )}
    </Panel>
  );
}
