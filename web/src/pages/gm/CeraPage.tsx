import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import * as gm from "../../api/gm";
import type { CeraRatio, GmAccountDetail } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { AsyncBody, BotBadge, NumberField, OnlinePill, Segmented } from "../../components/gm/controls";
import { AccountSearch } from "../../components/gm/SearchSelect";
import { Button, Empty, Fact, LoadError, Loading, Notice, PageHeader, Panel, Pill } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatCount } from "../../lib/gm";
import { onceOnly } from "../../lib/unknownOutcome";
import { useAsync, type AsyncState } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";

export function CeraPage() {
  const [params, setParams] = useSearchParams();
  const uid = /^\d+$/.test(params.get("uid") ?? "") ? Number(params.get("uid")) : null;
  const choose = (next: number | null) => setParams(next === null ? {} : { uid: String(next) }, { replace: true });
  const account = useAsync(
    async (signal) => (uid === null ? null : gm.getAccount(uid, signal)),
    String(uid),
  );
  const ratio = useAsync(gm.getCeraRatio);

  return (
    <>
      <PageHeader title="点券与代币" description="给指定账号充值，或把余额恢复到初始值。" />
      <div className="launcher">
        <div className="stack">
          <Panel title="目标账号">
            {uid === null ? (
              <AccountSearch onSelect={(a) => choose(a.uid)} />
            ) : (
              <TargetAccount state={account} uid={uid} onChange={() => choose(null)} />
            )}
          </Panel>
          <RechargePanel
            key={uid}
            account={account.data?.uid === uid ? account.data : null}
            ratio={ratio}
            onDone={account.reload}
          />
        </div>
        <RatioPanel ratio={ratio} />
      </div>
    </>
  );
}

function TargetAccount({
  state,
  uid,
  onChange,
}: {
  state: AsyncState<GmAccountDetail | null>;
  uid: number;
  onChange: () => void;
}) {
  const a = state.data?.uid === uid ? state.data : null;
  return (
    <div className="stack">
      <div className="picked">
        <div>
          <b>{a?.name ?? `UID ${uid}`}</b>
          {a?.is_bot && <BotBadge />}
          {a?.banned && <Pill tone="danger">已封禁</Pill>}
          <small className="dim">UID {uid}</small>
          {a && <OnlinePill online={a.online} channel={a.channel} />}
        </div>
        <Button size="sm" onClick={onChange}>
          更换账号
        </Button>
      </div>
      {state.error && <LoadError message={state.error} onRetry={state.reload} />}
      {!a && !state.error && <Loading />}
      {a && (
        <dl className="balances">
          <div>
            <dt>点券余额</dt>
            <dd>{formatCount(a.cera)}</dd>
          </div>
          <div>
            <dt>代币余额</dt>
            <dd>{formatCount(a.cera_point)}</dd>
          </div>
        </dl>
      )}
    </div>
  );
}

function RechargePanel({
  account,
  ratio,
  onDone,
}: {
  account: GmAccountDetail | null;
  ratio: AsyncState<CeraRatio | null>;
  onDone: () => void;
}) {
  const notify = useToast();
  const [mode, setMode] = useState<"direct" | "ratio">("direct");
  const [cera, setCera] = useState(0);
  const [point, setPoint] = useState(0);
  const [units, setUnits] = useState(1);
  const [confirming, setConfirming] = useState<"recharge" | "init" | null>(null);

  const saved = ratio.data;
  const amount =
    mode === "direct"
      ? { cera, cera_point: point }
      : { cera: units * (saved?.cera_per_unit ?? 0), cera_point: units * (saved?.cera_point_per_unit ?? 0) };
  const tooLarge = amount.cera > 2_147_483_647 || amount.cera_point > 2_147_483_647;
  const summary = [
    amount.cera > 0 && `${formatCount(amount.cera)} 点券`,
    amount.cera_point > 0 && `${formatCount(amount.cera_point)} 代币`,
  ]
    .filter(Boolean)
    .join("和 ");

  return (
    <Panel
      title="充值"
      actions={
        <Button size="sm" variant="danger" disabled={!account} onClick={() => setConfirming("init")}>
          初始化点券和代币
        </Button>
      }
    >
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault();
          if (account && summary && !tooLarge) setConfirming("recharge");
        }}
      >
        <Segmented
          label="充值方式"
          options={[
            { value: "direct", label: "直接输入数量" },
            { value: "ratio", label: "按固定比例换算" },
          ]}
          value={mode}
          onChange={setMode}
        />
        {mode === "direct" ? (
          <div className="grid-2">
            <NumberField label="点券" value={cera} onChange={setCera} />
            <NumberField label="代币" value={point} onChange={setPoint} />
          </div>
        ) : saved ? (
          <div className="grid-2">
            <NumberField
              label="基准数值"
              hint={`每 1 份换算 ${formatCount(saved.cera_per_unit)} 点券、${formatCount(saved.cera_point_per_unit)} 代币。`}
              min={1}
              max={10_000_000}
              value={units}
              onChange={setUnits}
            />
            <dl className="balances">
              <div>
                <dt>点券</dt>
                <dd>{formatCount(amount.cera)}</dd>
              </div>
              <div>
                <dt>代币</dt>
                <dd>{formatCount(amount.cera_point)}</dd>
              </div>
            </dl>
          </div>
        ) : ratio.error ? (
          <LoadError message={ratio.error} onRetry={ratio.reload} />
        ) : (
          <Notice tone="info">{ratio.loading ? "正在读取换算比例。" : "还没有保存固定比例，请先在“固定换算比例”中设置。"}</Notice>
        )}
        {tooLarge && <Notice>单次充值不能超过 {formatCount(2_147_483_647)}。</Notice>}
        <div>
          <Button type="submit" variant="primary" icon="coins" disabled={!account || !summary || tooLarge}>
            {!account ? "先选择账号" : summary ? `充值 ${summary}` : "填写充值数量"}
          </Button>
        </div>
      </form>
      {account && confirming === "recharge" && (
        <ConfirmModal
          title="确认充值"
          confirmLabel="充值"
          tone="primary"
          onClose={() => setConfirming(null)}
          onConfirm={async () => {
            await onceOnly(() => gm.rechargeCera({ uid: account.uid, ...amount }), "刷新账号余额核对");
            notify("ok", `已给 ${account.name} 充值 ${summary}`);
            setCera(0);
            setPoint(0);
            setUnits(1);
            onDone();
          }}
        >
          <p>
            给账号 <b>{account.name}</b>（UID {account.uid}）充值 <b>{summary}</b>。
          </p>
          <dl className="change">
            <Balance label="点券" from={account.cera} add={amount.cera} />
            <Balance label="代币" from={account.cera_point} add={amount.cera_point} />
          </dl>
        </ConfirmModal>
      )}
      {account && confirming === "init" && (
        <ConfirmModal
          title="初始化点券和代币"
          confirmLabel="初始化"
          requireText={account.name || String(account.uid)}
          onClose={() => setConfirming(null)}
          onConfirm={async () => {
            const after = await gm.initCera(account.uid);
            notify(
              "ok",
              after.cera === undefined
                ? `已初始化 ${account.name} 的点券和代币`
                : `已初始化 ${account.name}：点券 ${formatCount(after.cera)}，代币 ${formatCount(after.cera_point)}`,
            );
            onDone();
          }}
        >
          <p>
            账号 <b>{account.name}</b> 的点券和代币会恢复到服务端的初始值，现有余额无法找回。
          </p>
          <dl className="facts">
            <Fact label="当前点券">{formatCount(account.cera)}</Fact>
            <Fact label="当前代币">{formatCount(account.cera_point)}</Fact>
          </dl>
        </ConfirmModal>
      )}
    </Panel>
  );
}

function Balance({ label, from, add }: { label: string; from?: number; add: number }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{from === undefined ? `增加 ${formatCount(add)}` : `${formatCount(from)} → ${formatCount(from + add)}`}</dd>
    </div>
  );
}

function RatioPanel({ ratio }: { ratio: AsyncState<CeraRatio | null> }) {
  const notify = useToast();
  const [draft, setDraft] = useState<CeraRatio | null>(null);
  const [saving, setSaving] = useState(false);
  const saved = ratio.data;
  useEffect(() => setDraft(null), [saved]);
  const value = draft ?? saved ?? { cera_per_unit: 0, cera_point_per_unit: 0 };
  const dirty =
    draft !== null &&
    (draft.cera_per_unit !== saved?.cera_per_unit || draft.cera_point_per_unit !== saved?.cera_point_per_unit);

  return (
    <Panel title="固定换算比例" description="保存在服务端，所有管理员共用。">
      <AsyncBody state={ratio}>
        {() => (
          <form
            className="stack"
            onSubmit={async (e) => {
              e.preventDefault();
              setSaving(true);
              try {
                await gm.saveCeraRatio(value);
                notify("ok", "换算比例已保存");
                ratio.reload();
              } catch (err) {
                notify("danger", `保存失败：${errorMessage(err)}`);
              }
              setSaving(false);
            }}
          >
            <NumberField
              label="每 1 份的点券"
              value={value.cera_per_unit}
              onChange={(cera_per_unit) => setDraft({ ...value, cera_per_unit })}
            />
            <NumberField
              label="每 1 份的代币"
              value={value.cera_point_per_unit}
              onChange={(cera_point_per_unit) => setDraft({ ...value, cera_point_per_unit })}
            />
            <div>
              <Button type="submit" busy={saving} disabled={!dirty || value.cera_per_unit + value.cera_point_per_unit === 0}>
                保存比例
              </Button>
            </div>
          </form>
        )}
      </AsyncBody>
      {ratio.data === null && <Empty title="还没有保存比例">保存后即可按份数自动换算。</Empty>}
    </Panel>
  );
}
