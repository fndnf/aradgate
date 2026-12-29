import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import * as gm from "../../api/gm";
import type { CeraRatio, DryRunPreview, GmAccountDetail, OnlineRewardConfig, OnlineRewardStatus } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { AsyncBody, BotBadge, NumberField, OnlinePill, Segmented } from "../../components/gm/controls";
import { AccountSearch } from "../../components/gm/SearchSelect";
import { Button, Empty, Fact, LoadError, Loading, Notice, PageHeader, Panel, Pill, Switch } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatRelative, formatTime } from "../../lib/format";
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
  const onlineReward = useAsync(gm.getOnlineReward, "", 15_000);

  return (
    <>
      <PageHeader title="点券与代币" description="给指定账号充值、恢复余额，或配置角色在线时定时自动赠送点券。" />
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
      <OnlineRewardPanel state={onlineReward} onGranted={() => uid !== null && account.reload()} />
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

export function RechargePanel({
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

export function RatioPanel({ ratio }: { ratio: AsyncState<CeraRatio | null> }) {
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

export function OnlineRewardPanel({
  state,
  onGranted,
}: {
  state: AsyncState<OnlineRewardStatus>;
  onGranted: () => void;
}) {
  const notify = useToast();
  const [draft, setDraft] = useState<OnlineRewardConfig | null>(null);
  const [saving, setSaving] = useState(false);
  const [previewing, setPreviewing] = useState(false);
  const [preview, setPreview] = useState<DryRunPreview | null>(null);

  const saved = state.data?.config;
  const value: OnlineRewardConfig = draft ??
    saved ?? { enabled: false, interval_minutes: 10, cera: 0, cera_point: 0, exclude_bots: true };
  const dirty =
    draft !== null &&
    saved !== undefined &&
    (draft.enabled !== saved.enabled ||
      draft.interval_minutes !== saved.interval_minutes ||
      draft.cera !== saved.cera ||
      draft.cera_point !== saved.cera_point ||
      draft.exclude_bots !== saved.exclude_bots);
  const invalidWhenEnabled = value.enabled && value.cera + value.cera_point === 0;
  const canRunNow = saved !== undefined && saved.cera + saved.cera_point > 0 && !dirty;

  const rewardLabel = (cera: number, point: number) =>
    [cera > 0 && `${formatCount(cera)} 点券`, point > 0 && `${formatCount(point)} 代币`].filter(Boolean).join("和 ");

  const openRunConfirm = async () => {
    setPreviewing(true);
    try {
      setPreview(await gm.previewOnlineRewardRun());
    } catch (err) {
      notify("danger", `查询在线角色失败：${errorMessage(err)}`);
    }
    setPreviewing(false);
  };

  return (
    <Panel
      title="在线自动赠送"
      description="按设定间隔自动给当前在线角色的所属账号赠送点券或代币（重启服务端后自动恢复）。"
      actions={
        state.data && (
          <>
            <Pill tone={state.data.running ? "ok" : "neutral"} dot={state.data.running}>
              {state.data.running ? `每 ${state.data.config.interval_minutes} 分钟运行中` : "已关闭"}
            </Pill>
            <Button
              size="sm"
              busy={previewing}
              disabled={!canRunNow}
              title={dirty ? "请先保存修改后的配置" : undefined}
              onClick={() => void openRunConfirm()}
            >
              立即发放一次
            </Button>
          </>
        )
      }
    >
      <AsyncBody state={state}>
        {(st) => (
          <div className="launcher">
            <form
              className="stack"
              onSubmit={async (e) => {
                e.preventDefault();
                setSaving(true);
                try {
                  await gm.saveOnlineReward(value);
                  setDraft(null);
                  notify(
                    "ok",
                    value.enabled
                      ? `已开启在线赠送：每 ${value.interval_minutes} 分钟赠送 ${rewardLabel(value.cera, value.cera_point)}`
                      : "在线自动赠送配置已保存",
                  );
                  state.reload();
                } catch (err) {
                  notify("danger", `保存失败：${errorMessage(err)}`);
                }
                setSaving(false);
              }}
            >
              <Switch
                checked={value.enabled}
                onChange={(enabled) => setDraft({ ...value, enabled })}
                label="开启在线定时赠送"
                hint="关闭后停止自动发放，已填写的间隔与数量仍会保留。"
              />
              <div className="field-grid">
                <NumberField
                  label="赠送间隔（分钟）"
                  hint="范围 1–1440 分钟。"
                  min={1}
                  max={1440}
                  value={value.interval_minutes}
                  onChange={(interval_minutes) => setDraft({ ...value, interval_minutes })}
                />
                <NumberField
                  label="每次赠送点券"
                  max={999_999_999}
                  value={value.cera}
                  onChange={(cera) => setDraft({ ...value, cera })}
                />
                <NumberField
                  label="每次赠送代币"
                  max={999_999_999}
                  value={value.cera_point}
                  onChange={(cera_point) => setDraft({ ...value, cera_point })}
                />
              </div>
              <Switch
                checked={value.exclude_bots}
                onChange={(exclude_bots) => setDraft({ ...value, exclude_bots })}
                label="排除假人账号"
                hint="默认开启，仅给真实在线玩家发放，不给已登记的假人赠送。"
              />
              {invalidWhenEnabled && <Notice>开启自动赠送时，点券或代币至少有一项需大于 0。</Notice>}
              <div className="actions">
                <Button type="submit" variant="primary" busy={saving} disabled={!dirty || invalidWhenEnabled}>
                  保存配置
                </Button>
                {dirty && (
                  <Button variant="ghost" onClick={() => setDraft(null)}>
                    还原
                  </Button>
                )}
              </div>
            </form>

            <div className="stack">
              <dl className="facts">
                <Fact label="当前状态">{st.running ? "运行中" : "未开启"}</Fact>
                <Fact label="下次发放">
                  {st.running && st.next_run_at ? (
                    <>
                      {formatTime(st.next_run_at)} <small className="dim">（{formatRelative(st.next_run_at)}）</small>
                    </>
                  ) : (
                    "—"
                  )}
                </Fact>
                <Fact label="上次发放">{st.last_run?.ran_at ? formatTime(st.last_run.ran_at) : "尚无记录"}</Fact>
                <Fact label="上次结果">
                  {st.last_run
                    ? `在线 ${formatCount(st.last_run.online_accounts)} 人，成功 ${formatCount(st.last_run.awarded)} 人${
                        st.last_run.failed > 0 ? `，失败 ${formatCount(st.last_run.failed)} 人` : ""
                      }`
                    : "—"}
                </Fact>
                <Fact label="本次启动累计">
                  {st.total_runs > 0
                    ? `${formatCount(st.total_runs)} 轮，共 ${formatCount(st.total_awards)} 人次（${
                        rewardLabel(st.total_cera, st.total_cera_point) || "0 点券"
                      }）`
                    : "尚未发放"}
                </Fact>
              </dl>
              {st.last_run?.error && <Notice>最近一次发放出现异常：{st.last_run.error}</Notice>}
            </div>
          </div>
        )}
      </AsyncBody>
      {preview && saved && (
        <ConfirmModal
          title="立即发放一次在线点券"
          confirmLabel="确认发放"
          tone="primary"
          onClose={() => setPreview(null)}
          onConfirm={async () => {
            let run: Awaited<ReturnType<typeof gm.runOnlineReward>> | undefined;
            await onceOnly(async () => {
              run = await gm.runOnlineReward();
            }, "刷新在线赠送状态核对");
            if (run) {
              const summary = rewardLabel(run.cera, run.cera_point);
              if (run.failed > 0) {
                notify("danger", `已给 ${run.awarded} 名在线玩家发放 ${summary}，${run.failed} 人失败`);
              } else {
                notify("ok", `已给 ${run.awarded} 名在线玩家发放 ${summary}`);
              }
            }
            state.reload();
            onGranted();
          }}
        >
          <p>
            当前符合条件的在线账号共 <b>{formatCount(preview.affected_count)}</b> 个，将每人发放{" "}
            <b>{rewardLabel(saved.cera, saved.cera_point)}</b>
            {saved.exclude_bots ? "（已排除假人）" : "（包含假人）"}。
          </p>
        </ConfirmModal>
      )}
    </Panel>
  );
}
