import { useEffect, useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router-dom";
import * as cdk from "../../api/cdk";
import type { CdkBatch, CdkCodeStatus, CdkMode, CdkReward } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { AttachmentBuilder, attachmentProblem, toWire } from "../../components/gm/AttachmentBuilder";
import { AsyncBody, NumberField, Pager, Segmented } from "../../components/gm/controls";
import type { DraftAttachment } from "../../components/gm/GmContext";
import { Icon } from "../../components/Icon";
import { Modal } from "../../components/Modal";
import { Button, CopyButton, Empty, Field, Notice, PageHeader, Panel, Pill, type Tone } from "../../components/ui";
import { downloadBlob, isLoopback } from "../../lib/browser";
import { errorMessage } from "../../lib/errors";
import { formatTime, toDate } from "../../lib/format";
import { formatCount } from "../../lib/gm";
import { onceOnly } from "../../lib/unknownOutcome";
import { useAsync } from "../../lib/useAsync";
import { useDebounced } from "../../lib/useDebounced";
import { useToast } from "../../state/ToastContext";

const PAGE_SIZE = 50;
const MAX_CODES_PER_REQUEST = 5000;

const MODE_LABELS: Record<CdkMode, string> = { single_use: "一码一用", shared: "通用码" };

const normalizeCode = (text: string) => text.replace(/\s/g, "").toUpperCase();

function rewardSummary(r: CdkReward): string {
  const parts = [
    r.items.length > 0 ? `${r.items.length} 件附件` : "",
    r.gold > 0 ? `金币 ${formatCount(r.gold)}` : "",
    r.cera > 0 ? `点券 ${formatCount(r.cera)}` : "",
    r.cera_point > 0 ? `代币 ${formatCount(r.cera_point)}` : "",
  ];
  return parts.filter(Boolean).join("，") || "—";
}

const isExpired = (b: Pick<CdkBatch, "expires_at">) => {
  const d = toDate(b.expires_at);
  return d !== null && d.getTime() <= Date.now();
};

export function CdkPage() {
  const [params, setParams] = useSearchParams();
  const redemptions = params.get("tab") === "redemptions";
  return (
    <>
      <PageHeader title="CDK 礼包" description="创建礼包并生成兑换码，玩家凭游戏账号在网页上兑换。" />
      <RedeemLink />
      <Segmented
        label="内容"
        options={[
          { value: "batches", label: "礼包批次" },
          { value: "redemptions", label: "兑换记录" },
        ]}
        value={redemptions ? "redemptions" : "batches"}
        onChange={(tab) => setParams(tab === "redemptions" ? { tab } : {}, { replace: true })}
      />
      {redemptions ? <Redemptions initialBatch={params.get("batch") ?? ""} /> : <Batches />}
    </>
  );
}

function RedeemLink() {
  const url = `${window.location.origin}/redeem`;
  return (
    <div className="secret">
      <div>
        <span>玩家网页兑换地址：</span>
        <code>{url}</code>
        {isLoopback(url) && <span>这是本机地址，发给玩家前请换成玩家能访问的域名或 IP。</span>}
      </div>
      <CopyButton text={url} label="复制地址" />
    </div>
  );
}

function Batches() {
  const notify = useToast();
  const [pageNo, setPageNo] = useState(1);
  const state = useAsync((signal) => cdk.listCdkBatches({ page: pageNo, page_size: PAGE_SIZE }, signal), String(pageNo));
  const [draft, setDraft] = useState(newDraft);
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<{ name: string; codes: string[] } | null>(null);
  const [open, setOpen] = useState<CdkBatch | null>(null);
  const [deleting, setDeleting] = useState<CdkBatch | null>(null);
  const [toggling, setToggling] = useState<number | null>(null);

  const toggle = async (b: CdkBatch, enabled: boolean) => {
    setToggling(b.id);
    try {
      await cdk.patchCdkBatch(b.id, { enabled });
      notify("ok", `已${enabled ? "启用" : "停用"} ${b.name}`);
      state.reload();
    } catch (err) {
      notify("danger", `${enabled ? "启用" : "停用"}失败：${errorMessage(err)}`);
    }
    setToggling(null);
  };

  return (
    <>
      <Panel
        title="礼包批次"
        flush
        actions={
          <>
            <Button size="sm" icon="refresh" busy={state.loading && !!state.data} onClick={state.reload}>
              刷新
            </Button>
            <Button size="sm" variant="primary" icon="plus" onClick={() => setCreating(true)}>
              新建礼包
            </Button>
          </>
        }
      >
        <AsyncBody state={state}>
          {(data) =>
            data.items.length === 0 ? (
              <Empty title="还没有 CDK 礼包">点“新建礼包”设置奖励并生成兑换码。</Empty>
            ) : (
              <>
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>礼包</th>
                        <th>类型</th>
                        <th>奖励</th>
                        <th className="num">已用 / 总数</th>
                        <th>到期</th>
                        <th>启用</th>
                        <th>
                          <span className="visually-hidden">操作</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {data.items.map((b) => (
                        <tr key={b.id} className={b.enabled && !isExpired(b) ? undefined : "is-inactive"}>
                          <td className="cell-batch">
                            <b>{b.name}</b>
                            {b.description && <small className="dim cell-sub">{b.description}</small>}
                          </td>
                          <td>
                            <Pill tone={b.code_mode === "shared" ? "info" : "neutral"}>{MODE_LABELS[b.code_mode]}</Pill>
                          </td>
                          <td className="cell-reward">{rewardSummary(b.reward)}</td>
                          <td className="num">
                            <Link to={`/cdk?tab=redemptions&batch=${b.id}`} title="查看这个礼包的兑换记录">
                              {formatCount(b.used)} / {usageTotal(b)}
                            </Link>
                          </td>
                          <td className="nowrap">
                            {isExpired(b) ? (
                              <span title={formatTime(b.expires_at)}>
                                <Pill tone="warn">已过期</Pill>
                              </span>
                            ) : (
                              formatTime(b.expires_at, "永不过期")
                            )}
                          </td>
                          <td>
                            <label className="switch" title={b.enabled ? "停用" : "启用"}>
                              <span className="visually-hidden">启用 {b.name}</span>
                              <input
                                type="checkbox"
                                role="switch"
                                checked={b.enabled}
                                disabled={toggling !== null}
                                onChange={(e) => void toggle(b, e.target.checked)}
                              />
                              <span className="switch-track" aria-hidden="true" />
                            </label>
                          </td>
                          <td>
                            <div className="row-actions">
                              <Button size="sm" onClick={() => setOpen(b)}>
                                {b.code_mode === "shared" ? "查看兑换码" : "查看/生成兑换码"}
                              </Button>
                              <ExportLink batch={b} format="txt" />
                              <ExportLink batch={b} format="csv" />
                              <Button size="sm" variant="danger" onClick={() => setDeleting(b)}>
                                删除
                              </Button>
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
      </Panel>
      {creating && (
        <CreateBatchModal
          draft={draft}
          onChange={(next) => setDraft((d) => ({ ...d, ...next }))}
          onClose={() => setCreating(false)}
          onCreated={(name, codes) => {
            setCreating(false);
            setDraft(newDraft());
            notify("ok", `已创建 ${name}`);
            if (codes.length > 0) setCreated({ name, codes });
            if (pageNo === 1) state.reload();
            else setPageNo(1);
          }}
        />
      )}
      {created && <NewCodesModal {...created} onClose={() => setCreated(null)} />}
      {open && <CodesModal batch={open} onClose={() => setOpen(null)} onChanged={state.reload} />}
      {deleting && (
        <ConfirmModal
          title={`删除 ${deleting.name}`}
          confirmLabel="删除礼包"
          requireText="删除"
          onClose={() => setDeleting(null)}
          onConfirm={async () => {
            await cdk.deleteCdkBatch(deleting.id);
            notify("ok", `已删除 ${deleting.name}`);
            state.reload();
          }}
        >
          <p>
            礼包和它的全部兑换码会被删除，未使用的兑换码立即失效，无法恢复。已经发放的奖励不会收回。如果只是暂停兑换，请改用停用。
          </p>
        </ConfirmModal>
      )}
    </>
  );
}

function usageTotal(b: CdkBatch): string {
  if (b.total !== undefined) return formatCount(b.total);
  return b.code_mode === "shared" ? "不限" : "—";
}

function ExportLink({
  batch,
  format,
  scope = "active",
}: {
  batch: CdkBatch;
  format: "txt" | "csv";
  scope?: "active" | "all";
}) {
  return (
    <a
      className="btn btn-secondary btn-sm"
      href={cdk.exportCdkCodesUrl(batch.id, format, scope)}
      download
      title={scope === "active" ? "导出可用的兑换码" : "导出全部兑换码"}
    >
      <Icon name="download" size={16} />
      {format.toUpperCase()}
      <span className="visually-hidden">，导出 {batch.name} 的兑换码</span>
    </a>
  );
}

interface BatchDraft {
  name: string;
  description: string;
  mode: CdkMode;
  customCode: string;
  count: number;
  prefix: string;
  perAccount: number;
  totalLimit: number;
  expires: string;
  mailTitle: string;
  mailBody: string;
  gold: number;
  cera: number;
  ceraPoint: number;
  items: DraftAttachment[];
}

const newDraft = (): BatchDraft => ({
  name: "",
  description: "",
  mode: "single_use",
  customCode: "",
  count: 10,
  prefix: "AG",
  perAccount: 1,
  totalLimit: 0,
  expires: "",
  mailTitle: "CDK 礼包兑换",
  mailBody: "感谢游玩，请查收您的兑换奖励。",
  gold: 0,
  cera: 0,
  ceraPoint: 0,
  items: [],
});

function draftProblem(d: BatchDraft): string | null {
  if (!d.name.trim()) return "还没有填写礼包名称";
  if (d.mode === "shared" && !d.customCode) return "还没有填写通用码";
  if (d.expires && new Date(d.expires).getTime() <= Date.now()) return "到期时间要晚于现在";
  if (d.items.length === 0 && d.gold + d.cera + d.ceraPoint === 0) return "还没有设置奖励";
  const bad = d.items.findIndex(attachmentProblem);
  if (bad >= 0) return `附件 ${bad + 1}：${attachmentProblem(d.items[bad]!)}`;
  if ((d.items.length > 0 || d.gold > 0) && !d.mailTitle.trim()) return "还没有填写邮件标题";
  return null;
}

function CreateBatchModal({
  draft: d,
  onChange,
  onClose,
  onCreated,
}: {
  draft: BatchDraft;
  onChange: (next: Partial<BatchDraft>) => void;
  onClose: () => void;
  onCreated: (name: string, codes: string[]) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const problem = draftProblem(d);
  const shared = d.mode === "shared";

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (problem || busy) return;
    setBusy(true);
    setError(null);
    const name = d.name.trim();
    let codes: string[] = [];
    try {
      await onceOnly(async () => {
        const result = await cdk.createCdkBatch({
          name,
          description: d.description.trim(),
          code_mode: d.mode,
          reward: {
            mail_title: d.mailTitle.trim(),
            mail_body: d.mailBody.trim(),
            gold: d.gold,
            cera: d.cera,
            cera_point: d.ceraPoint,
            items: d.items.map(toWire),
          },
          max_uses_per_account: d.perAccount,
          expires_at: d.expires ? new Date(d.expires).toISOString() : null,
          ...(shared
            ? { custom_code: d.customCode, total_uses_limit: d.totalLimit }
            : { count: d.count, prefix: d.prefix }),
        });
        codes = result.codes.length > 0 || !shared ? result.codes : [d.customCode];
      }, "刷新礼包列表确认是否已创建");
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
      return;
    }
    onCreated(name, codes);
  };

  return (
    <Modal title="新建 CDK 礼包" wide locked={busy} onClose={onClose}>
      <form onSubmit={submit}>
        <div className="modal-body">
          <div className="grid-2">
            <Field label="礼包名称" hint="玩家兑换成功后会看到。">
              {(p) => (
                <input
                  {...p}
                  className="input"
                  data-autofocus
                  required
                  maxLength={80}
                  placeholder="例如：开服礼包"
                  value={d.name}
                  onChange={(e) => onChange({ name: e.target.value })}
                />
              )}
            </Field>
            <Field label="备注（可选）">
              {(p) => (
                <input
                  {...p}
                  className="input"
                  maxLength={200}
                  value={d.description}
                  onChange={(e) => onChange({ description: e.target.value })}
                />
              )}
            </Field>
          </div>

          <div className="field">
            <b>兑换码类型</b>
            <Segmented
              label="兑换码类型"
              options={[
                { value: "single_use", label: MODE_LABELS.single_use },
                { value: "shared", label: MODE_LABELS.shared },
              ]}
              value={d.mode}
              onChange={(mode) => onChange({ mode })}
            />
            <p className="field-hint">
              {shared ? "所有玩家使用同一个兑换码，适合公开发放。" : "生成一批兑换码，每个只能使用一次。"}
            </p>
          </div>
          <div className="grid-2">
            {shared ? (
              <>
                <Field label="通用码" hint="字母、数字和短横线，自动转为大写。">
                  {(p) => (
                    <input
                      {...p}
                      className="input mono"
                      autoComplete="off"
                      spellCheck={false}
                      maxLength={32}
                      placeholder="例如：ARAD2026"
                      value={d.customCode}
                      onChange={(e) => onChange({ customCode: normalizeCode(e.target.value).replace(/[^A-Z0-9-]/g, "") })}
                    />
                  )}
                </Field>
                <NumberField
                  label="总兑换次数上限"
                  hint="0 表示不限。"
                  value={d.totalLimit}
                  onChange={(totalLimit) => onChange({ totalLimit })}
                />
              </>
            ) : (
              <>
                <NumberField
                  label="生成数量"
                  hint={`最多 ${MAX_CODES_PER_REQUEST} 个，之后还可以继续生成。`}
                  max={MAX_CODES_PER_REQUEST}
                  value={d.count}
                  onChange={(count) => onChange({ count })}
                />
                <PrefixField value={d.prefix} onChange={(prefix) => onChange({ prefix })} />
              </>
            )}
            <NumberField
              label="每个账号可兑换次数"
              min={1}
              value={d.perAccount}
              onChange={(perAccount) => onChange({ perAccount })}
            />
            <Field label="到期时间（可选）" hint="留空表示永不过期。">
              {(p) => (
                <input
                  {...p}
                  className="input"
                  type="datetime-local"
                  value={d.expires}
                  onChange={(e) => onChange({ expires: e.target.value })}
                />
              )}
            </Field>
          </div>

          <h3 className="form-section">奖励</h3>
          <div className="field-grid">
            <NumberField label="金币" value={d.gold} onChange={(gold) => onChange({ gold })} />
            <NumberField label="点券" value={d.cera} onChange={(cera) => onChange({ cera })} />
            <NumberField label="代币" value={d.ceraPoint} onChange={(ceraPoint) => onChange({ ceraPoint })} />
          </div>
          <Field label="邮件标题" hint="物品和金币通过游戏内邮件发放，点券和代币直接到账。">
            {(p) => (
              <input
                {...p}
                className="input"
                maxLength={60}
                value={d.mailTitle}
                onChange={(e) => onChange({ mailTitle: e.target.value })}
              />
            )}
          </Field>
          <Field label="邮件正文">
            {(p) => (
              <textarea
                {...p}
                className="input"
                rows={2}
                maxLength={500}
                value={d.mailBody}
                onChange={(e) => onChange({ mailBody: e.target.value })}
              />
            )}
          </Field>
          <AttachmentBuilder value={d.items} onChange={(items) => onChange({ items })} />
          {error && <Notice>{error}</Notice>}
        </div>
        <div className="modal-foot">
          {problem && <span className="field-hint foot-note">{problem}</span>}
          <Button onClick={onClose} disabled={busy}>
            取消
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={problem !== null}>
            {!shared && d.count > 0 ? `创建并生成 ${d.count} 个兑换码` : "创建礼包"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function PrefixField({ value, onChange }: { value: string; onChange: (next: string) => void }) {
  return (
    <Field label="兑换码前缀" hint="字母和数字，最多 8 位。">
      {(p) => (
        <input
          {...p}
          className="input mono"
          autoComplete="off"
          spellCheck={false}
          maxLength={8}
          value={value}
          onChange={(e) => onChange(normalizeCode(e.target.value).replace(/[^A-Z0-9]/g, ""))}
        />
      )}
    </Field>
  );
}

function NewCodesModal({ name, codes, onClose }: { name: string; codes: string[]; onClose: () => void }) {
  const text = codes.join("\n");
  return (
    <Modal title={`${name}的兑换码`} onClose={onClose}>
      <div className="modal-body">
        <p>共 {formatCount(codes.length)} 个。关闭后仍可在“查看兑换码”里找到。</p>
        <textarea
          className="input mono"
          readOnly
          aria-label="新生成的兑换码"
          rows={Math.min(12, codes.length + 1)}
          value={text}
          onFocus={(e) => e.target.select()}
        />
        <div className="actions">
          <CopyButton text={text} label="一键复制全部" variant="primary" />
          <Button
            size="sm"
            icon="download"
            onClick={() => downloadBlob(new Blob([`${text}\n`], { type: "text/plain;charset=utf-8" }), `${name}-兑换码.txt`)}
          >
            导出 TXT
          </Button>
        </div>
      </div>
      <div className="modal-foot">
        <Button onClick={onClose}>完成</Button>
      </div>
    </Modal>
  );
}

const CODE_STATUS: Record<CdkCodeStatus, { label: string; tone: Tone }> = {
  active: { label: "可用", tone: "ok" },
  used: { label: "已使用", tone: "neutral" },
  revoked: { label: "已作废", tone: "danger" },
};

function CodesModal({ batch, onClose, onChanged }: { batch: CdkBatch; onClose: () => void; onChanged: () => void }) {
  const [status, setStatus] = useState<CdkCodeStatus | "all">("all");
  const [text, setText] = useState("");
  const q = useDebounced(normalizeCode(text));
  const [pageNo, setPageNo] = useState(1);
  useEffect(() => setPageNo(1), [status, q]);
  const state = useAsync(
    (signal) => cdk.listCdkCodes(batch.id, { status, q, page: pageNo, page_size: PAGE_SIZE }, signal),
    JSON.stringify([status, q, pageNo]),
  );
  const [count, setCount] = useState(10);
  const [prefix, setPrefix] = useState("AG");
  const [generating, setGenerating] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [generated, setGenerated] = useState<string[] | null>(null);
  const [revoking, setRevoking] = useState<string | null>(null);
  const filtered = status !== "all" || q !== "";

  const changed = () => {
    state.reload();
    onChanged();
  };

  const generate = async (e: FormEvent) => {
    e.preventDefault();
    if (count < 1 || generating) return;
    setGenerating(true);
    setError(null);
    try {
      await onceOnly(async () => {
        setGenerated(await cdk.generateCdkCodes(batch.id, { count, prefix }));
      }, "刷新列表确认是否已生成");
    } catch (err) {
      setError(errorMessage(err));
    }
    changed();
    setGenerating(false);
  };

  return (
    <Modal title={`${batch.name}的兑换码`} wide locked={generating} onClose={onClose}>
      {batch.code_mode === "single_use" && (
        <form className="modal-body" onSubmit={generate}>
          <div className="code-generate">
            <NumberField label="生成数量" min={1} max={MAX_CODES_PER_REQUEST} value={count} onChange={setCount} />
            <PrefixField value={prefix} onChange={setPrefix} />
            <Button type="submit" icon="plus" busy={generating}>
              继续生成
            </Button>
          </div>
          {error && <Notice>{error}</Notice>}
        </form>
      )}
      <div className="log-tools">
        <input
          className="input"
          type="search"
          aria-label="搜索兑换码"
          placeholder="搜索兑换码"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        <Segmented
          label="状态"
          options={[
            { value: "all", label: "全部" },
            { value: "active", label: "可用" },
            { value: "used", label: "已使用" },
            { value: "revoked", label: "已作废" },
          ]}
          value={status}
          onChange={setStatus}
        />
        <div className="log-tools-end">
          <span className="dim">导出{status === "active" ? "可用" : "全部"}</span>
          <ExportLink batch={batch} format="txt" scope={status === "active" ? "active" : "all"} />
          <ExportLink batch={batch} format="csv" scope={status === "active" ? "active" : "all"} />
        </div>
      </div>
      <AsyncBody state={state}>
        {(data) =>
          data.items.length === 0 ? (
            <Empty title={filtered ? "没有符合条件的兑换码" : "还没有兑换码"} />
          ) : (
            <>
              <div className={state.loading ? "table-wrap is-stale" : "table-wrap"}>
                <table>
                  <thead>
                    <tr>
                      <th>兑换码</th>
                      <th>状态</th>
                      {batch.code_mode === "shared" && <th className="num">已兑换</th>}
                      <th>生成时间</th>
                      <th>
                        <span className="visually-hidden">操作</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.items.map((c) => (
                      <tr key={c.code} className={c.status === "active" ? undefined : "is-inactive"}>
                        <td className="nowrap">
                          <code>{c.code}</code>
                        </td>
                        <td>
                          <Pill tone={CODE_STATUS[c.status].tone} dot>
                            {CODE_STATUS[c.status].label}
                          </Pill>
                        </td>
                        {batch.code_mode === "shared" && <td className="num">{formatCount(c.used_count)}</td>}
                        <td className="nowrap">{formatTime(c.created_at)}</td>
                        <td>
                          <div className="row-actions">
                            <CopyButton text={c.code} label="复制码" variant="ghost" />
                            <CopyButton
                              text={`${window.location.origin}/redeem?code=${encodeURIComponent(c.code)}`}
                              label="直达链接"
                              variant="ghost"
                            />
                            {c.status === "active" && (
                              <Button size="sm" variant="danger" onClick={() => setRevoking(c.code)}>
                                作废
                              </Button>
                            )}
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
      {generated && <NewCodesModal name={batch.name} codes={generated} onClose={() => setGenerated(null)} />}
      {revoking && (
        <ConfirmModal
          title="作废兑换码"
          confirmLabel="作废"
          onClose={() => setRevoking(null)}
          onConfirm={async () => {
            await cdk.revokeCdkCode(revoking);
            changed();
          }}
        >
          <p>
            <code>{revoking}</code> 会立即失效，玩家无法再用它兑换。已经发放的奖励不会收回。
          </p>
        </ConfirmModal>
      )}
    </Modal>
  );
}

const REDEMPTION_STATUS: Record<string, { label: string; tone: Tone }> = {
  ...Object.fromEntries(
    ["success", "succeeded", "ok", "delivered", "completed", "done"].map((s) => [s, { label: "成功", tone: "ok" }]),
  ),
  ...Object.fromEntries(["failed", "failure", "error"].map((s) => [s, { label: "失败", tone: "danger" }])),
  ...Object.fromEntries(["pending", "processing"].map((s) => [s, { label: "处理中", tone: "warn" }])),
  partial: { label: "部分发放", tone: "warn" },
};

function Redemptions({ initialBatch }: { initialBatch: string }) {
  const [batchId, setBatchId] = useState(initialBatch);
  const [code, setCode] = useState("");
  const [uid, setUid] = useState("");
  const [pageNo, setPageNo] = useState(1);
  const filter = useDebounced(JSON.stringify({ batchId, code: normalizeCode(code), uid }));
  useEffect(() => setPageNo(1), [filter]);

  const batches = useAsync((signal) => cdk.listCdkBatches({ page: 1, page_size: 100 }, signal));
  const state = useAsync((signal) => {
    const f = JSON.parse(filter) as { batchId: string; code: string; uid: string };
    return cdk.listCdkRedemptions(
      {
        batch_id: f.batchId ? Number(f.batchId) : undefined,
        code: f.code,
        uid: f.uid ? Number(f.uid) : undefined,
        page: pageNo,
        page_size: PAGE_SIZE,
      },
      signal,
    );
  }, `${pageNo} ${filter}`);
  const filtered = batchId !== "" || code !== "" || uid !== "";
  const options = batches.data?.items ?? [];

  return (
    <Panel flush>
      <div className="log-tools">
        <select className="input" aria-label="礼包" value={batchId} onChange={(e) => setBatchId(e.target.value)}>
          <option value="">全部礼包</option>
          {options.map((b) => (
            <option key={b.id} value={b.id}>
              {b.name}
            </option>
          ))}
          {batchId && !options.some((b) => String(b.id) === batchId) && <option value={batchId}>礼包 {batchId}</option>}
        </select>
        <input
          className="input"
          type="search"
          aria-label="兑换码"
          placeholder="兑换码"
          value={code}
          onChange={(e) => setCode(e.target.value)}
        />
        <input
          className="input module-input"
          type="search"
          inputMode="numeric"
          aria-label="UID"
          placeholder="UID"
          value={uid}
          onChange={(e) => setUid(e.target.value.replace(/\D/g, "").slice(0, 10))}
        />
        <div className="log-tools-end">
          {state.data && <span className="dim">共 {formatCount(state.data.total)} 条</span>}
          <Button size="sm" icon="refresh" busy={state.loading && !!state.data} onClick={state.reload}>
            刷新
          </Button>
        </div>
      </div>
      <AsyncBody state={state}>
        {(data) =>
          data.items.length === 0 ? (
            <Empty title={filtered ? "没有符合条件的兑换记录" : "还没有兑换记录"} />
          ) : (
            <>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>时间</th>
                      <th>兑换码</th>
                      <th>账号</th>
                      <th>角色</th>
                      <th>状态</th>
                      <th>错误信息</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.items.map((r, i) => {
                      const s = REDEMPTION_STATUS[r.status] ?? { label: r.status, tone: "neutral" as Tone };
                      const batchName = r.batch_name ?? options.find((b) => b.id === r.batch_id)?.name;
                      return (
                        <tr key={r.id || i}>
                          <td className="nowrap">{formatTime(r.created_at)}</td>
                          <td className="nowrap">
                            <code>{r.code}</code>
                            {batchName && <small className="dim cell-sub">{batchName}</small>}
                          </td>
                          <td>
                            {r.uid !== undefined ? (
                              <Link to={`/players/${r.uid}${r.cid ? `?cid=${r.cid}` : ""}`}>
                                {r.account ?? `UID ${r.uid}`}
                              </Link>
                            ) : (
                              r.account ?? "—"
                            )}
                            {r.uid !== undefined && <small className="dim cell-sub">UID {r.uid}</small>}
                          </td>
                          <td>
                            {r.uid !== undefined && r.cid ? (
                              <Link to={`/players/${r.uid}?cid=${r.cid}`}>
                                {r.character ?? `CID ${r.cid}`}
                              </Link>
                            ) : (
                              r.character ?? (r.cid ? `CID ${r.cid}` : "—")
                            )}
                            {r.character && r.cid && <small className="dim cell-sub">CID {r.cid}</small>}
                          </td>
                          <td>
                            <Pill tone={s.tone} dot>
                              {s.label}
                            </Pill>
                          </td>
                          <td>{r.error ?? "—"}</td>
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
    </Panel>
  );
}
