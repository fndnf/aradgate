import { useState, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import * as gm from "../../api/gm";
import type { CharacterAction, GmCharacter } from "../../api/types";
import { errorMessage } from "../../lib/errors";
import { AWAKENINGS, GROW_TYPE_PER_AWAKENING, jobLabel, JOBS } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { ConfirmModal } from "../ConfirmModal";
import { Button, CopyButton, Field, Notice } from "../ui";
import { NumberField } from "./controls";
import { characterName, characterRef, useGm } from "./GmContext";
import { useOnlineGuard } from "./OnlineConflictModal";

export type ClearAction = "clear-inventory" | "clear-avatar" | "clear-creature";
export type InstantAction = "infinite-weight" | "unlock-slots" | "max-subjob";
type Open = ClearAction | "rename" | "change-job" | "set-pvp-level" | "set-level";

export const CLEAR: { action: ClearAction; label: string; what: string }[] = [
  { action: "clear-inventory", label: "清理背包", what: "背包里的全部物品" },
  { action: "clear-avatar", label: "清理时装", what: "全部时装" },
  { action: "clear-creature", label: "清理宠物", what: "全部宠物" },
];
export const INSTANT: { action: InstantAction; label: string; done: string }[] = [
  { action: "infinite-weight", label: "无限负重", done: "负重上限已提到最大" },
  { action: "unlock-slots", label: "一键左右槽", done: "左右槽已开启" },
  { action: "max-subjob", label: "副职业满级", done: "副职业已满级" },
];

export function CharacterActions({ character: c, onChanged }: { character: GmCharacter; onChanged: () => void }) {
  const notify = useToast();
  const navigate = useNavigate();
  const { queue, enqueue, dequeue, patch } = useGm();
  const guard = useOnlineGuard();
  const [open, setOpen] = useState<Open | null>(null);
  const [busy, setBusy] = useState<InstantAction | null>(null);
  const name = characterName(c);
  const queued = queue.some((x) => x.cid === c.cid);
  const clearing = CLEAR.find((x) => x.action === open);
  const close = () => setOpen(null);

  const write = (action: CharacterAction, done: string) =>
    guard.run(name, async (force) => {
      await gm.runCharacterAction(c.cid, action, force);
      notify("ok", `${name}：${done}`);
      onChanged();
    });

  return (
    <div className="action-bar" role="group" aria-label={`角色 ${name} 的操作`}>
      <p>
        角色 <b>{name}</b>
      </p>
      <div className="actions">
        <CopyButton label="复制角色名" text={c.name} disabled={!c.name} />
        <CopyButton label="复制 CID" text={String(c.cid)} />
        {queued ? (
          <Button size="sm" icon="check" onClick={() => dequeue(c.cid)}>
            移出批量邮件预选
          </Button>
        ) : (
          <Button
            size="sm"
            icon="plus"
            onClick={() => {
              enqueue([c]);
              notify("ok", `已把 ${name} 加入批量邮件预选`, { to: "/gm/mail?mode=batch", label: "去发送" });
            }}
          >
            加入批量邮件预选
          </Button>
        )}
        <Button
          size="sm"
          onClick={() => {
            patch({ recipient: characterRef(c) });
            navigate("/gm/mail");
          }}
        >
          发邮件
        </Button>
        <Button
          size="sm"
          onClick={() => {
            patch({ bagTarget: characterRef(c) });
            navigate("/gm/bag");
          }}
        >
          查看背包
        </Button>
      </div>
      <div className="actions">
        <Button size="sm" onClick={() => setOpen("rename")}>
          修改角色名
        </Button>
        <Button size="sm" onClick={() => setOpen("set-level")}>
          修改角色等级
        </Button>
        <Button size="sm" onClick={() => setOpen("change-job")}>
          一键转职
        </Button>
        <Button size="sm" onClick={() => setOpen("set-pvp-level")}>
          修改 PVP 等级
        </Button>
        {INSTANT.map((x) => (
          <Button
            key={x.action}
            size="sm"
            busy={busy === x.action}
            disabled={busy !== null}
            onClick={async () => {
              setBusy(x.action);
              try {
                await write({ action: x.action }, x.done);
              } catch (err) {
                notify("danger", `${x.label}失败：${errorMessage(err)}`);
              }
              setBusy(null);
            }}
          >
            {x.label}
          </Button>
        ))}
        {CLEAR.map((x) => (
          <Button key={x.action} size="sm" variant="danger" onClick={() => setOpen(x.action)}>
            {x.label}
          </Button>
        ))}
      </div>

      {clearing && (
        <ClearModal
          character={c}
          action={clearing.action}
          title={clearing.label}
          what={clearing.what}
          onClose={close}
          onConfirm={() => write({ action: clearing.action }, `${clearing.label}完成`)}
        />
      )}
      {open === "rename" && (
        <RenameModal
          character={c}
          onClose={close}
          onConfirm={(next) => write({ action: "rename", params: { name: next } }, `已改名为 ${next}`)}
        />
      )}
      {open === "change-job" && (
        <JobModal
          character={c}
          onClose={close}
          onConfirm={(job, grow_type) =>
            write({ action: "change-job", params: { job, grow_type } }, `已转职为${jobLabel({ job, grow_type })}`)
          }
        />
      )}
      {open === "set-level" && (
        <LevelModal
          title="修改角色等级"
          label="角色等级"
          initial={c.level ?? 1}
          min={1}
          max={255}
          hint="70 版本满级通常是 70，超过服务端上限可能导致角色异常。"
          name={name}
          onClose={close}
          onConfirm={(level) => write({ action: "set-level", params: { level } }, `等级已改为 ${level}`)}
        />
      )}
      {open === "set-pvp-level" && (
        <LevelModal
          title="修改 PVP 等级"
          label="PVP 等级"
          initial={c.pvp_grade ?? 0}
          min={0}
          max={255}
          hint="填写数据库中的 pvp_grade 数值，与列表里的 PVP 一列相同。"
          name={name}
          onClose={close}
          onConfirm={(level) => write({ action: "set-pvp-level", params: { level } }, `PVP 等级已改为 ${level}`)}
        />
      )}
      {guard.modal}
    </div>
  );
}

export function ClearModal({
  character,
  action,
  title,
  what,
  onConfirm,
  onClose,
}: {
  character: GmCharacter;
  action: ClearAction;
  title: string;
  what: string;
  onConfirm: () => Promise<void>;
  onClose: () => void;
}) {
  const preview = useAsync((signal) => gm.previewCharacterAction(character.cid, { action }, signal), action);
  let summary: ReactNode = <p className="dim">正在统计影响范围</p>;
  if (preview.data) {
    summary = (
      <Notice tone="warn">
        预计清除 {preview.data.affected_count} 项。
        {preview.data.warnings.map((w) => (
          <div key={w}>{w}</div>
        ))}
      </Notice>
    );
  } else if (preview.error) {
    summary = <Notice tone="warn">没能统计影响范围：{preview.error}</Notice>;
  }
  return (
    <ConfirmModal title={title} confirmLabel={title} blocked={preview.loading} onClose={onClose} onConfirm={onConfirm}>
      <p>
        会删除角色 <b>{characterName(character)}</b>（CID {character.cid}）{what}，无法恢复。如需留底，请先在背包管理中导出。
      </p>
      {summary}
    </ConfirmModal>
  );
}

export function RenameModal({
  character,
  onConfirm,
  onClose,
}: {
  character: GmCharacter;
  onConfirm: (name: string) => Promise<void>;
  onClose: () => void;
}) {
  const [name, setName] = useState(character.name);
  const next = name.trim();
  const illegal = /[\s'"`\\;%<>\u0000-\u001f]/.test(next);
  return (
    <ConfirmModal
      title="修改角色名"
      confirmLabel="修改"
      tone="primary"
      blocked={!next || illegal || next === character.name}
      onClose={onClose}
      onConfirm={() => onConfirm(next)}
    >
      <Field
        label="新角色名"
        hint="提交时服务端会检查重名和长度。"
        error={illegal ? "不能包含空格、引号、分号、百分号、反斜杠或尖括号。" : null}
      >
        {(p) => (
          <input {...p} className="input" data-autofocus autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} />
        )}
      </Field>
    </ConfirmModal>
  );
}

export function JobModal({
  character,
  onConfirm,
  onClose,
}: {
  character: GmCharacter;
  onConfirm: (job: number, growType: number) => Promise<void>;
  onClose: () => void;
}) {
  const current = character.grow_type ?? 0;
  const [job, setJob] = useState(character.job !== undefined && JOBS[character.job] ? character.job : 0);
  const [branch, setBranch] = useState(current % GROW_TYPE_PER_AWAKENING);
  const [awakening, setAwakening] = useState(Math.min(AWAKENINGS.length - 1, Math.floor(current / GROW_TYPE_PER_AWAKENING)));
  const grows = JOBS[job]!.grows;
  const jobHasNoBranches = grows.length === 0;
  const canAwaken = branch > 0 || jobHasNoBranches;
  const growType = branch + (canAwaken ? awakening * GROW_TYPE_PER_AWAKENING : 0);
  const unchanged = job === character.job && growType === character.grow_type;

  return (
    <ConfirmModal
      title="一键转职"
      confirmLabel="转职"
      tone="primary"
      blocked={unchanged}
      onClose={onClose}
      onConfirm={() => onConfirm(job, growType)}
    >
      <p>
        <b>{characterName(character)}</b> 当前是{jobLabel(character)}。
      </p>
      <div className="grid-2">
        <Field label="基础职业">
          {(p) => (
            <select
              {...p}
              className="input"
              value={job}
              onChange={(e) => {
                setJob(Number(e.target.value));
                setBranch(0);
                setAwakening(0);
              }}
            >
              {JOBS.map((j, i) => (
                <option key={j.name} value={i}>
                  {j.name}
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="转职方向">
          {(p) => (
            <select
              {...p}
              className="input"
              value={branch}
              disabled={grows.length === 0}
              onChange={(e) => setBranch(Number(e.target.value))}
            >
              <option value={0}>未转职</option>
              {grows.map((g, i) => (
                <option key={g} value={i + 1}>
                  {g}
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="觉醒阶段" hint={canAwaken ? undefined : "先选择转职方向。"}>
          {(p) => (
            <select
              {...p}
              className="input"
              value={canAwaken ? awakening : 0}
              disabled={!canAwaken}
              onChange={(e) => setAwakening(Number(e.target.value))}
            >
              {AWAKENINGS.map((a, i) => (
                <option key={a} value={i}>
                  {a}
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="写入数值">
          {(p) => <input {...p} className="input mono" readOnly value={`job ${job}, grow_type ${growType}`} />}
        </Field>
      </div>
      {job !== character.job && (
        <Notice tone="warn">更换基础职业后，已学技能和穿戴中的职业专属装备可能失效。</Notice>
      )}
    </ConfirmModal>
  );
}

export function LevelModal({
  title,
  label,
  name,
  initial,
  min,
  max,
  hint,
  onConfirm,
  onClose,
}: {
  title: string;
  label: string;
  name: string;
  initial: number;
  min: number;
  max: number;
  hint: string;
  onConfirm: (level: number) => Promise<void>;
  onClose: () => void;
}) {
  const [level, setLevel] = useState(initial);
  return (
    <ConfirmModal
      title={title}
      confirmLabel="修改"
      tone="primary"
      blocked={level === initial}
      onClose={onClose}
      onConfirm={() => onConfirm(level)}
    >
      <p>
        角色 <b>{name}</b>，当前为 {initial}。
      </p>
      <NumberField label={label} hint={hint} min={min} max={max} value={level} onChange={setLevel} />
    </ConfirmModal>
  );
}
