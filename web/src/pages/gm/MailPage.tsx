import { useState, type FormEvent, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import * as gm from "../../api/gm";
import type { BatchMailPreview, BatchMailRequest, BatchMailResult, MailContent, MailTargetMode } from "../../api/types";
import { AttachmentBuilder, attachmentProblem, describeAttachment, toWire } from "../../components/gm/AttachmentBuilder";
import { Segmented } from "../../components/gm/controls";
import { characterName, newAttachment, useGm, type CharacterRef, type MailDraft } from "../../components/gm/GmContext";
import { CharacterPicker, CharacterSearch } from "../../components/gm/SearchSelect";
import { ConfirmModal } from "../../components/ConfirmModal";
import { Button, Empty, Field, Notice, PageHeader, Panel, Pill, Switch } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatCount } from "../../lib/gm";
import { onceOnly } from "../../lib/unknownOutcome";
import { useToast } from "../../state/ToastContext";
import { MailboxContent } from "./MailboxPage";

type MailSection = "single" | "batch" | "mailbox";

export function MailPage() {
  const [params, setParams] = useSearchParams();
  const modeParam = params.get("mode");
  const section: MailSection =
    modeParam === "batch" ? "batch" : modeParam === "mailbox" || params.has("view") ? "mailbox" : "single";
  return (
    <>
      <PageHeader title="邮件" description="系统邮件可在角色在线时直接投递，也支持查看与清理已领取记录。" />
      <Segmented
        label="邮件功能"
        options={[
          { value: "single", label: "单发邮件" },
          { value: "batch", label: "批量邮件" },
          { value: "mailbox", label: "投递记录" },
        ]}
        value={section}
        onChange={(m) => setParams(m === "single" ? {} : { mode: m }, { replace: true })}
      />
      {section === "batch" ? <BatchMail /> : section === "mailbox" ? <MailboxContent /> : <SingleMail />}
    </>
  );
}

function draftProblem(d: MailDraft): string | null {
  if (!d.title.trim()) return "还没有填写标题";
  if (d.attachments.length === 0) return "还没有添加附件";
  const bad = d.attachments.findIndex(attachmentProblem);
  return bad < 0 ? null : `附件 ${bad + 1}：${attachmentProblem(d.attachments[bad]!)}`;
}

const toContent = (d: MailDraft): MailContent => ({
  title: d.title.trim(),
  body: d.body.trim(),
  attachments: d.attachments.map(toWire),
});

function ContentFields({ draft, onChange }: { draft: MailDraft; onChange: (next: Partial<MailDraft>) => void }) {
  return (
    <>
      <Panel title="邮件内容">
        <div className="stack">
          <Field label="标题">
            {(p) => (
              <input
                {...p}
                className="input"
                autoComplete="off"
                value={draft.title}
                onChange={(e) => onChange({ title: e.target.value })}
              />
            )}
          </Field>
          <Field label="正文">
            {(p) => (
              <textarea
                {...p}
                className="input"
                rows={3}
                value={draft.body}
                onChange={(e) => onChange({ body: e.target.value })}
              />
            )}
          </Field>
        </div>
      </Panel>
      <Panel
        title="附件"
        actions={
          draft.attachments.length > 0 && (
            <Button size="sm" variant="ghost" onClick={() => onChange({ attachments: [] })}>
              全部移除
            </Button>
          )
        }
      >
        <AttachmentBuilder value={draft.attachments} onChange={(attachments) => onChange({ attachments })} />
      </Panel>
    </>
  );
}

function AttachmentSummary({ draft }: { draft: MailDraft }) {
  if (draft.attachments.length === 0) return null;
  return (
    <ul className="summary-list">
      {draft.attachments.map((a) => (
        <li key={a.key}>{describeAttachment(a)}</li>
      ))}
    </ul>
  );
}

function SingleMail() {
  const { recipient, single, patch, setDraft } = useGm();
  const notify = useToast();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [lastSent, setLastSent] = useState<MailDraft | null>(null);
  const problem = recipient ? draftProblem(single) : "还没有选择收件角色";

  const submit = async () => {
    if (!recipient || problem) return;
    const sentDraft: MailDraft = {
      title: single.title,
      body: single.body,
      attachments: single.attachments.map((a) => ({ ...a })),
    };
    setBusy(true);
    setError(null);
    try {
      await onceOnly(() => gm.sendMail(recipient.cid, toContent(single)), "到投递记录核对");
      notify("ok", `已发送给 ${characterName(recipient)}，共 ${single.attachments.length} 件附件（已自动清空附件）`, {
        to: `/mail?mode=mailbox&view=char&cid=${recipient.cid}`,
        label: "查看投递记录",
      });
      setLastSent(sentDraft);
      patch({ recipient: null });
      setDraft("single", { attachments: [] });
    } catch (err) {
      setError(errorMessage(err));
    }
    setBusy(false);
  };

  return (
    <div className="launcher">
      <div className="stack">
        {lastSent && single.attachments.length === 0 && (
          <Notice
            tone="info"
            action={
              <div className="actions">
                <Button
                  size="sm"
                  onClick={() => {
                    setDraft("single", {
                      title: lastSent.title,
                      body: lastSent.body,
                      attachments: lastSent.attachments.map((a) => newAttachment(a)),
                    });
                    setLastSent(null);
                  }}
                >
                  复用上次附件（{lastSent.attachments.length} 件）
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setLastSent(null)}>
                  忽略
                </Button>
              </div>
            }
          >
            为防止误发给下一位玩家，上次发送后已自动清空附件。如需发送同一份奖励，可点击右侧恢复。
          </Notice>
        )}
        <Panel title="收件角色">
          <CharacterPicker value={recipient} onChange={(c) => patch({ recipient: c })} />
        </Panel>
        <ContentFields draft={single} onChange={(next) => setDraft("single", next)} />
      </div>
      <SendPanel
        problem={problem}
        busy={busy}
        label={recipient ? `发送给 ${characterName(recipient)}` : "发送"}
        error={error}
        onSubmit={() => void submit()}
      >
        <AttachmentSummary draft={single} />
      </SendPanel>
    </div>
  );
}

function SendPanel({
  problem,
  busy,
  label,
  error,
  onSubmit,
  children,
}: {
  problem: string | null;
  busy: boolean;
  label: string;
  error: string | null;
  onSubmit: () => void;
  children: ReactNode;
}) {
  return (
    <div className="send-panel">
      <Panel title="发送">
        <form
          className="stack"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            onSubmit();
          }}
        >
          {children}
          {error && <Notice>{error}</Notice>}
          <Button type="submit" variant="primary" icon="mail" busy={busy} disabled={problem !== null}>
            {label}
          </Button>
          {problem && <p className="field-hint">{problem}。</p>}
        </form>
      </Panel>
    </div>
  );
}

const TARGETS: { value: MailTargetMode; label: string }[] = [
  { value: "selected", label: "角色预选队列" },
  { value: "online", label: "当前在线角色" },
  { value: "all", label: "全服角色" },
];

function BatchMail() {
  const { queue, batch, setDraft, patch, enqueue } = useGm();
  const notify = useToast();
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState<{ request: BatchMailRequest; preview: BatchMailPreview } | null>(null);
  const [result, setResult] = useState<BatchMailResult | null>(null);

  const problem =
    batch.targetMode === "selected" && queue.length === 0 ? "预选队列是空的，请先添加角色" : draftProblem(batch);
  const target = TARGETS.find((t) => t.value === batch.targetMode)!;

  const preview = async () => {
    if (problem) return;
    const request: BatchMailRequest = {
      target_mode: batch.targetMode,
      ...(batch.targetMode === "selected" && { charac_nos: queue.map((c) => c.cid) }),
      exclude_bots: batch.excludeBots,
      ...toContent(batch),
    };
    setChecking(true);
    setError(null);
    setResult(null);
    try {
      setPending({ request, preview: await gm.previewBatchMail(request) });
    } catch (err) {
      setError(`预演失败，没有发送任何邮件：${errorMessage(err)}`);
    }
    setChecking(false);
  };

  return (
    <div className="launcher">
      <div className="stack">
        {result && <BatchResult result={result} onClose={() => setResult(null)} />}
        <Panel title="收件角色">
          <div className="stack">
            <Segmented
              label="收件范围"
              options={TARGETS}
              value={batch.targetMode}
              onChange={(targetMode) => setDraft("batch", { targetMode })}
            />
            {batch.targetMode === "selected" ? (
              <Queue queue={queue} onChange={(next) => patch({ queue: next })} onAdd={(c) => enqueue([c])} />
            ) : (
              <p className="dim">
                {batch.targetMode === "online"
                  ? "发送给点击确认时在线的角色，人数以预演结果为参考。"
                  : "发送给全服所有角色，包括长期未登录的角色。"}
              </p>
            )}
            <Switch
              label="排除假人"
              hint={batch.excludeBots ? "假人不会收到邮件" : "假人也会收到邮件"}
              checked={batch.excludeBots}
              onChange={(excludeBots) => setDraft("batch", { excludeBots })}
            />
          </div>
        </Panel>
        <ContentFields draft={batch} onChange={(next) => setDraft("batch", next)} />
      </div>
      <SendPanel problem={problem} busy={checking} label="预演并发送" error={error} onSubmit={() => void preview()}>
        <p>
          {target.label}
          {batch.targetMode === "selected" && `，${queue.length} 个`}
          {batch.excludeBots && "，排除假人"}
        </p>
        <AttachmentSummary draft={batch} />
        <p className="field-hint">会先统计影响人数和邮件数，确认后才发送。</p>
      </SendPanel>

      {pending && (
        <ConfirmModal
          title="确认批量发送"
          confirmLabel={`发送 ${formatCount(pending.preview.mails)} 封邮件`}
          tone="primary"
          blocked={pending.preview.players === 0}
          requireText={pending.request.target_mode === "all" ? "全服" : undefined}
          onClose={() => setPending(null)}
          onConfirm={() =>
            onceOnly(async () => {
              const done = await gm.sendBatchMail(pending.request);
              setResult(done);
              if (done.sent === undefined) notify("ok", "服务端已接受批量发送");
              else if (done.failed) notify("danger", `已发送 ${done.sent} 封，失败 ${done.failed} 封`);
              else notify("ok", `已发送 ${formatCount(done.sent)} 封邮件`);
            }, "到邮件管理核对")
          }
        >
          <dl className="balances">
            <div>
              <dt>收件角色</dt>
              <dd>{formatCount(pending.preview.players)}</dd>
            </div>
            <div>
              <dt>邮件总数</dt>
              <dd>{formatCount(pending.preview.mails)}</dd>
            </div>
          </dl>
          <p>
            范围：{TARGETS.find((t) => t.value === pending.request.target_mode)?.label}，
            {pending.request.exclude_bots ? "已排除假人" : <b>包含假人</b>}。标题：{pending.request.title}
          </p>
          <AttachmentSummary draft={batch} />
          {pending.preview.players === 0 && <Notice tone="warn">没有符合条件的收件角色。</Notice>}
          {pending.preview.warnings.length > 0 && (
            <Notice tone="warn">
              <ul>
                {pending.preview.warnings.map((w) => (
                  <li key={w}>{w}</li>
                ))}
              </ul>
            </Notice>
          )}
          <p className="field-hint">邮件发出后无法撤回。发送期间请不要关闭页面。</p>
        </ConfirmModal>
      )}
    </div>
  );
}

function Queue({
  queue,
  onChange,
  onAdd,
}: {
  queue: CharacterRef[];
  onChange: (next: CharacterRef[]) => void;
  onAdd: (c: CharacterRef) => void;
}) {
  const bots = queue.filter((c) => c.is_bot).length;
  return (
    <>
      <CharacterSearch onSelect={onAdd} />
      {queue.length === 0 ? (
        <Empty title="预选队列是空的">在上面查找添加，或在“账号与角色”中加入预选。</Empty>
      ) : (
        <div>
          <div className="queue-head">
            <span>
              已选 {queue.length} 个{bots > 0 && `，其中 ${bots} 个假人`}
            </span>
            <Button size="sm" variant="ghost" onClick={() => onChange([])}>
              清空队列
            </Button>
          </div>
          <ul className="chips">
            {queue.map((c) => (
              <li key={c.cid} title={`CID ${c.cid}`}>
                {characterName(c)}
                {c.is_bot && <Pill tone="info">假人</Pill>}
                <button
                  type="button"
                  aria-label={`移除 ${characterName(c)}`}
                  onClick={() => onChange(queue.filter((x) => x.cid !== c.cid))}
                >
                  ×
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  );
}

function BatchResult({ result, onClose }: { result: BatchMailResult; onClose: () => void }) {
  const { patch, setDraft } = useGm();
  const { failures } = result;
  const retryable = failures.filter((f) => f.cid > 0);
  return (
    <Panel
      title="发送结果"
      actions={
        <>
          {retryable.length > 0 && (
            <Button
              size="sm"
              onClick={() => {
                const unique = new Map(retryable.map((f) => [f.cid, f]));
                patch({
                  queue: [...unique.values()].map((f) => ({ cid: f.cid, name: f.name, uid: 0, account: "", is_bot: false })),
                });
                setDraft("batch", { targetMode: "selected" });
              }}
            >
              把失败角色设为预选队列
            </Button>
          )}
          <Button size="sm" variant="ghost" onClick={onClose}>
            关闭
          </Button>
        </>
      }
    >
      <div className="stack">
        {result.sent === undefined ? (
          <Notice tone="info">服务端已接受请求，但没有返回明细。请到邮件管理查看结果。</Notice>
        ) : (
          <Notice tone={result.failed ? "warn" : "ok"}>
            成功 {formatCount(result.sent)} 封，失败 {formatCount(result.failed ?? 0)} 封。
          </Notice>
        )}
        {failures.length > 0 && (
          <div className="table-wrap scroll-y">
            <table>
              <thead>
                <tr>
                  <th>角色</th>
                  <th>CID</th>
                  <th>失败原因</th>
                </tr>
              </thead>
              <tbody>
                {failures.map((f, i) => (
                  <tr key={i}>
                    <td>{f.name || "—"}</td>
                    <td>{f.cid || "—"}</td>
                    <td>{f.error || "未说明"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </Panel>
  );
}
