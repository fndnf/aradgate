import { useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import * as gm from "../../api/gm";
import type { BagContainer, CharacterAction, GmAccountDetail, GmCharacter } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { BanModal, banTerm, PasswordModal, UnbanModal } from "../../components/gm/AccountActions";
import { AttachmentBuilder, attachmentProblem, toWire } from "../../components/gm/AttachmentBuilder";
import { JobModal, LevelModal, RenameModal } from "../../components/gm/CharacterActions";
import { AsyncBody, BotBadge, NumberField, OnlinePill, Segmented } from "../../components/gm/controls";
import { characterName, characterRef, useGm, type DraftAttachment } from "../../components/gm/GmContext";
import { ItemBadge } from "../../components/gm/ItemBadge";
import { useOnlineGuard } from "../../components/gm/OnlineConflictModal";
import { Icon } from "../../components/Icon";
import { Button, CopyButton, Empty, Fact, Field, Notice, Pill } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatRelative, formatTime } from "../../lib/format";
import { CONTAINER_LABELS, formatCount, jobLabel } from "../../lib/gm";
import { onceOnly } from "../../lib/unknownOutcome";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";

type InspectorTab = "overview" | "cera" | "mail" | "bag";
type ModalKind = "password" | "ban" | "unban" | "nightmare" | "rename" | "set-level" | "change-job";

export function PlayerInspector({
  uid,
  cid,
  onSelectCid,
  onClose,
  onChanged,
}: {
  uid: number;
  cid: number | null;
  onSelectCid: (cid: number) => void;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [tab, setTab] = useState<InspectorTab>("overview");
  const accountState = useAsync((signal) => gm.getAccount(uid, signal), String(uid));
  const account = accountState.data;
  const activeChar: GmCharacter | undefined =
    account?.characters.find((c) => c.cid === cid) ?? account?.characters[0];

  const workbenchUrl = `/players/${uid}${activeChar ? `?cid=${activeChar.cid}` : ""}`;

  const reloadAll = () => {
    accountState.reload();
    onChanged();
  };

  return (
    <aside className="inspector" aria-label="玩家检查栏">
      <div className="inspector-head">
        <div style={{ minWidth: 0 }}>
          <div className="inspector-title">
            <h2>{account?.name ?? `UID ${uid}`}</h2>
            {account?.is_bot && <BotBadge uid={account.uid} />}
            {account?.banned && <Pill tone="danger">封禁{banTerm(account)}</Pill>}
          </div>
          <div className="inspector-sub">
            <span className="mono">UID {uid}</span>
            {account && <OnlinePill online={account.online} channel={account.channel} />}
            {account?.ip && <span className="mono">{account.ip}</span>}
          </div>
        </div>
        <button type="button" className="icon-btn" aria-label="关闭检查栏" onClick={onClose}>
          <Icon name="close" size={16} />
        </button>
      </div>

      {account && (
        <div className="inspector-chars">
          <div className="inspector-section-label">
            <span>名下角色（{account.characters.length}）</span>
            {activeChar && <span className="mono">CID {activeChar.cid}</span>}
          </div>
          {account.characters.length === 0 ? (
            <span className="dim" style={{ fontSize: 12.5 }}>
              该账号尚未创建角色
            </span>
          ) : (
            <div className="char-strip" role="tablist" aria-label="切换角色">
              {account.characters.map((c) => (
                <button
                  key={c.cid}
                  type="button"
                  role="tab"
                  aria-selected={c.cid === activeChar?.cid}
                  className={c.cid === activeChar?.cid ? "char-pill is-active" : "char-pill"}
                  onClick={() => onSelectCid(c.cid)}
                >
                  {c.online && <span className="dot dot-ok" aria-label="在线" />}
                  <span>{characterName(c)}</span>
                  {c.level !== undefined && <small className="dim">Lv.{c.level}</small>}
                </button>
              ))}
            </div>
          )}
        </div>
      )}

      <div className="inspector-tabs" role="tablist" aria-label="检查栏视图">
        {(
          [
            ["overview", "概览"],
            ["cera", "充点券"],
            ["mail", "发邮件"],
            ["bag", "背包预览"],
          ] as [InspectorTab, string][]
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={tab === id}
            className={tab === id ? "is-active" : undefined}
            onClick={() => setTab(id)}
          >
            {label}
          </button>
        ))}
      </div>

      <div className="inspector-body">
        <AsyncBody state={accountState}>
          {(acc) => (
            <>
              {tab === "overview" && (
                <InspectorOverview
                  account={acc}
                  character={activeChar}
                  onQuickTab={setTab}
                  onChanged={reloadAll}
                />
              )}
              {tab === "cera" && <QuickCeraForm account={acc} onDone={reloadAll} />}
              {tab === "mail" && <QuickMailForm character={activeChar} />}
              {tab === "bag" && (
                <QuickBagPreview
                  character={activeChar}
                  workbenchBagUrl={`/players/${uid}${activeChar ? `?cid=${activeChar.cid}&tab=bag` : "?tab=bag"}`}
                />
              )}
            </>
          )}
        </AsyncBody>
      </div>

      <div className="inspector-foot">
        <Link to={`/logs?target=uid:${uid}`} className="btn btn-ghost btn-sm">
          操作记录
        </Link>
        <Link to={workbenchUrl} className="btn btn-primary btn-sm">
          进入完整工作台 →
        </Link>
      </div>
    </aside>
  );
}

function InspectorOverview({
  account,
  character,
  onQuickTab,
  onChanged,
}: {
  account: GmAccountDetail;
  character?: GmCharacter;
  onQuickTab: (tab: InspectorTab) => void;
  onChanged: () => void;
}) {
  const notify = useToast();
  const { queue, enqueue, dequeue } = useGm();
  const guard = useOnlineGuard();
  const [modal, setModal] = useState<ModalKind | null>(null);
  const [resetting, setResetting] = useState(false);

  const queued = character ? queue.some((x) => x.cid === character.cid) : false;

  const runCharWrite = (action: CharacterAction, done: string) => {
    if (!character) return Promise.resolve();
    const name = characterName(character);
    return guard.run(name, async (force) => {
      await gm.runCharacterAction(character.cid, action, force);
      notify("ok", `${name}：${done}`);
      onChanged();
    });
  };

  return (
    <>
      <dl className="stat-row">
        <div className="stat-box">
          <dt>账号点券</dt>
          <dd>{formatCount(account.cera)}</dd>
        </div>
        <div className="stat-box">
          <dt>账号代币</dt>
          <dd>{formatCount(account.cera_point)}</dd>
        </div>
      </dl>

      <div className="actions">
        <Button size="sm" icon="coins" onClick={() => onQuickTab("cera")}>
          充点券
        </Button>
        <Button size="sm" icon="mail" disabled={!character} onClick={() => onQuickTab("mail")}>
          发邮件
        </Button>
        {character && (
          queued ? (
            <Button size="sm" icon="check" onClick={() => dequeue(character.cid)}>
              移出批量邮件
            </Button>
          ) : (
            <Button
              size="sm"
              icon="plus"
              onClick={() => {
                enqueue([characterRef(character)]);
                notify("ok", `已加入 ${characterName(character)} 到批量邮件队列`, {
                  to: "/mail?mode=batch",
                  label: "去发送",
                });
              }}
            >
              加入批量邮件
            </Button>
          )
        )}
      </div>

      {character && (
        <div className="action-group">
          <div className="inspector-section-label">
            <span>当前角色（角色级）</span>
            <CopyButton text={String(character.cid)} label={`CID ${character.cid}`} variant="ghost" />
          </div>
          <dl className="facts">
            <Fact label="职业">{jobLabel(character)}</Fact>
            <Fact label="等级">Lv.{character.level ?? "—"}</Fact>
            <Fact label="PVP">{character.pvp_grade ?? "—"}</Fact>
            <Fact label="状态">
              <OnlinePill online={character.online} channel={character.channel} />
            </Fact>
          </dl>
          <div className="actions">
            <Button size="sm" onClick={() => setModal("set-level")}>
              改等级
            </Button>
            <Button size="sm" onClick={() => setModal("change-job")}>
              转职
            </Button>
            <Button size="sm" onClick={() => setModal("rename")}>
              改名
            </Button>
          </div>
        </div>
      )}

      <div className="action-group">
        <div className="inspector-section-label">
          <span>账号信息（账号级）</span>
          <CopyButton text={String(account.uid)} label={`UID ${account.uid}`} variant="ghost" />
        </div>
        <dl className="facts">
          <Fact label="最近登录">
            <span title={formatTime(account.last_login_at)}>{formatRelative(account.last_login_at)}</span>
          </Fact>
          <Fact label="创建时间">{formatTime(account.created_at)}</Fact>
          {account.qq && <Fact label="QQ">{account.qq}</Fact>}
        </dl>

        <details className="action-menu">
          <summary className="btn btn-ghost btn-sm">更多账号操作 ▾</summary>
          <div className="action-menu-list">
            <CopyButton label="复制账号" text={account.name} />
            <CopyButton label="复制 IP" text={account.ip ?? ""} disabled={!account.ip} />
            <Button size="sm" onClick={() => setModal("password")}>
              修改密码
            </Button>
            <Button
              size="sm"
              busy={resetting}
              onClick={async () => {
                setResetting(true);
                try {
                  await gm.resetCreateLimit(account.uid);
                  notify("ok", `已清除 ${account.name} 今日建号限制`);
                } catch (err) {
                  notify("danger", `重置失败：${errorMessage(err)}`);
                }
                setResetting(false);
              }}
            >
              重置建号限制
            </Button>
            <Button size="sm" onClick={() => setModal("nightmare")}>
              全图噩梦级
            </Button>
            {account.banned ? (
              <Button size="sm" onClick={() => setModal("unban")}>
                解封账号
              </Button>
            ) : (
              <Button size="sm" variant="danger" onClick={() => setModal("ban")}>
                封禁账号
              </Button>
            )}
          </div>
        </details>
      </div>

      {modal === "password" && <PasswordModal account={account} onClose={() => setModal(null)} />}
      {modal === "ban" && <BanModal account={account} onClose={() => setModal(null)} onChanged={onChanged} />}
      {modal === "unban" && <UnbanModal account={account} onClose={() => setModal(null)} onChanged={onChanged} />}
      {modal === "nightmare" && (
        <ConfirmModal
          title="开启全图噩梦级"
          confirmLabel="开启"
          tone="primary"
          onClose={() => setModal(null)}
          onConfirm={async () => {
            await gm.unlockNightmare(account.uid);
            notify("ok", `已为 ${account.name} 开启全图噩梦级`);
          }}
        >
          <p>
            会把账号 <b>{account.name}</b> 的全部副本难度解锁到噩梦级，控制台不提供撤销。
          </p>
        </ConfirmModal>
      )}
      {character && modal === "rename" && (
        <RenameModal
          character={character}
          onClose={() => setModal(null)}
          onConfirm={(next) => runCharWrite({ action: "rename", params: { name: next } }, `已改名为 ${next}`)}
        />
      )}
      {character && modal === "change-job" && (
        <JobModal
          character={character}
          onClose={() => setModal(null)}
          onConfirm={(job, grow_type) =>
            runCharWrite({ action: "change-job", params: { job, grow_type } }, `已转职为${jobLabel({ job, grow_type })}`)
          }
        />
      )}
      {character && modal === "set-level" && (
        <LevelModal
          title="修改角色等级"
          label="角色等级"
          initial={character.level ?? 1}
          min={1}
          max={255}
          hint="70 版本满级通常是 70，超过服务端上限可能导致角色异常。"
          name={characterName(character)}
          onClose={() => setModal(null)}
          onConfirm={(level) => runCharWrite({ action: "set-level", params: { level } }, `等级已改为 ${level}`)}
        />
      )}
      {guard.modal}
    </>
  );
}

function QuickCeraForm({ account, onDone }: { account: GmAccountDetail; onDone: () => void }) {
  const notify = useToast();
  const [cera, setCera] = useState(0);
  const [point, setPoint] = useState(0);
  const [confirming, setConfirming] = useState(false);

  const summary = [
    cera > 0 && `${formatCount(cera)} 点券`,
    point > 0 && `${formatCount(point)} 代币`,
  ]
    .filter(Boolean)
    .join("和 ");

  return (
    <>
      <dl className="stat-row">
        <div className="stat-box">
          <dt>当前点券</dt>
          <dd>{formatCount(account.cera)}</dd>
        </div>
        <div className="stat-box">
          <dt>当前代币</dt>
          <dd>{formatCount(account.cera_point)}</dd>
        </div>
      </dl>
      <p className="field-hint">
        作用于账号 <b>{account.name}</b>（UID {account.uid}），同账号下所有角色共享。
      </p>
      <form
        className="stack"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          if (summary) setConfirming(true);
        }}
      >
        <NumberField label="充值点券" value={cera} onChange={setCera} />
        <NumberField label="充值代币" value={point} onChange={setPoint} />
        <div className="actions">
          <Button type="submit" variant="primary" icon="coins" disabled={!summary}>
            {summary ? `充值 ${summary}` : "输入充值数量"}
          </Button>
          <Link to={`/players/${account.uid}?tab=cera`} className="btn btn-ghost btn-sm">
            按比例换算 / 初始化
          </Link>
        </div>
      </form>
      {confirming && (
        <ConfirmModal
          title="确认充值"
          confirmLabel="确认充值"
          tone="primary"
          onClose={() => setConfirming(false)}
          onConfirm={async () => {
            await onceOnly(() => gm.rechargeCera({ uid: account.uid, cera, cera_point: point }), "刷新余额核对");
            notify("ok", `已给 ${account.name} 充值 ${summary}`);
            setCera(0);
            setPoint(0);
            onDone();
          }}
        >
          <p>
            给账号 <b>{account.name}</b>（UID {account.uid}）充值 <b>{summary}</b>。
          </p>
        </ConfirmModal>
      )}
    </>
  );
}

function QuickMailForm({ character }: { character?: GmCharacter }) {
  const notify = useToast();
  const [title, setTitle] = useState("系统补偿");
  const [body, setBody] = useState("");
  const [attachments, setAttachments] = useState<DraftAttachment[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!character) {
    return <Empty title="该账号暂无角色">邮件需要发到具体角色邮箱。</Empty>;
  }

  const badIdx = attachments.findIndex(attachmentProblem);
  const problem = !title.trim()
    ? "请填写邮件标题"
    : attachments.length === 0
      ? "请至少添加 1 件附件或金币"
      : badIdx >= 0
        ? `附件 ${badIdx + 1}：${attachmentProblem(attachments[badIdx]!)}`
        : null;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (problem || busy) return;
    setBusy(true);
    setError(null);
    try {
      await onceOnly(
        () =>
          gm.sendMail(character.cid, {
            title: title.trim(),
            body: body.trim(),
            attachments: attachments.map(toWire),
          }),
        "到投递记录核对",
      );
      notify("ok", `已发送给 ${characterName(character)}（${attachments.length} 件附件）`);
      setAttachments([]);
    } catch (err) {
      setError(errorMessage(err));
    }
    setBusy(false);
  };

  return (
    <form className="stack" onSubmit={submit}>
      <p className="field-hint">
        收件角色：<b>{characterName(character)}</b>（CID {character.cid}）
      </p>
      <Field label="标题">
        {(p) => <input {...p} className="input" value={title} onChange={(e) => setTitle(e.target.value)} />}
      </Field>
      <Field label="正文（可选）">
        {(p) => <textarea {...p} className="input" rows={2} value={body} onChange={(e) => setBody(e.target.value)} />}
      </Field>
      <AttachmentBuilder value={attachments} onChange={setAttachments} />
      {error && <Notice>{error}</Notice>}
      <Button type="submit" variant="primary" icon="mail" busy={busy} disabled={problem !== null}>
        发送给 {characterName(character)}
      </Button>
      {problem && <p className="field-hint">{problem}</p>}
    </form>
  );
}

const PREVIEW_CONTAINERS: BagContainer[] = ["equip", "inventory", "cargo", "avatars", "creatures"];

function QuickBagPreview({
  character,
  workbenchBagUrl,
}: {
  character?: GmCharacter;
  workbenchBagUrl: string;
}) {
  const [container, setContainer] = useState<BagContainer>("equip");
  const state = useAsync(
    async (signal) => (character ? gm.getBag(character.cid, container, signal) : null),
    `${character?.cid ?? ""}:${container}`,
  );

  if (!character) {
    return <Empty title="该账号暂无角色" />;
  }

  return (
    <>
      <div className="toolbar-row">
        <Segmented
          label="预览容器"
          options={PREVIEW_CONTAINERS.map((c) => ({ value: c, label: CONTAINER_LABELS[c] }))}
          value={container}
          onChange={setContainer}
        />
      </div>
      <p className="field-hint">
        检查栏为只读预览。如需编辑、向空槽添加物品或清理，请进入{" "}
        <Link to={workbenchBagUrl}>完整工作台背包</Link>。
      </p>
      <AsyncBody state={state}>
        {(data) =>
          !data || data.items.length === 0 ? (
            <Empty title={`${CONTAINER_LABELS[container]}是空的`} />
          ) : (
            <div className="bag-preview-list">
              {data.items.slice(0, 40).map((it) => (
                <div key={it.ui_id ?? it.slot} className="bag-preview-row">
                  <ItemBadge
                    name={it.item_name}
                    itemId={it.item_id}
                    rarity={it.item_rarity}
                    upgrade={it.upgrade}
                    amplifyOption={it.amplify_option}
                    amplifyValue={it.amplify_value}
                    seperateUpgrade={it.seperate_upgrade}
                    count={it.item_type === 1 ? undefined : it.count}
                    sealFlag={it.seal_flag}
                  />
                  <span className="dim mono">#{it.slot}</span>
                </div>
              ))}
              {data.items.length > 40 && (
                <Link to={workbenchBagUrl} className="btn btn-secondary btn-sm">
                  查看全部 {data.items.length} 件物品 →
                </Link>
              )}
            </div>
          )
        }
      </AsyncBody>
    </>
  );
}
