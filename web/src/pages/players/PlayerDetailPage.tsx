import { useState, type FormEvent } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import * as api from "../../api/client";
import * as gm from "../../api/gm";
import type { CharacterAction, GmAccountDetail, GmCharacter } from "../../api/types";
import { ActorBadge } from "../../components/ActorBadge";
import { ConfirmModal } from "../../components/ConfirmModal";
import { BanModal, banTerm, PasswordModal, UnbanModal } from "../../components/gm/AccountActions";
import { AttachmentBuilder, attachmentProblem, toWire } from "../../components/gm/AttachmentBuilder";
import { BagWorkspace } from "../../components/gm/BagWorkspace";
import {
  CLEAR,
  ClearModal,
  INSTANT,
  JobModal,
  LevelModal,
  RenameModal,
  type ClearAction,
  type InstantAction,
} from "../../components/gm/CharacterActions";
import { AsyncBody, BotBadge, OnlinePill } from "../../components/gm/controls";
import { characterName, characterRef, useGm, type DraftAttachment } from "../../components/gm/GmContext";
import { ItemBadge } from "../../components/gm/ItemBadge";
import { useOnlineGuard } from "../../components/gm/OnlineConflictModal";
import { Icon, type IconName } from "../../components/Icon";
import { Button, CopyButton, Empty, Fact, Field, Hash, LoadError, Loading, Notice, Panel, Pill } from "../../components/ui";
import { auditActionLabel, auditModuleLabel } from "../../lib/audit";
import { errorMessage } from "../../lib/errors";
import { formatRelative, formatTime } from "../../lib/format";
import { formatCount, jobLabel } from "../../lib/gm";
import { onceOnly } from "../../lib/unknownOutcome";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { RechargePanel } from "../gm/CeraPage";

type Tab = "overview" | "bag" | "cera" | "mail" | "audit";

const TABS: { id: Tab; label: string; icon: IconName }[] = [
  { id: "overview", label: "概况与操作", icon: "users" },
  { id: "bag", label: "背包管理", icon: "bag" },
  { id: "cera", label: "点券与代币", icon: "coins" },
  { id: "mail", label: "邮件", icon: "mail" },
  { id: "audit", label: "操作记录", icon: "scroll" },
];

export function PlayerDetailPage() {
  const { uid: uidRaw } = useParams();
  const [params, setParams] = useSearchParams();
  const uid = /^\d+$/.test(uidRaw ?? "") ? Number(uidRaw) : null;
  const tabParam = params.get("tab");
  const tab: Tab = TABS.some((t) => t.id === tabParam) ? (tabParam as Tab) : "overview";
  const cidParam = Number(params.get("cid"));

  const accountState = useAsync(
    async (signal) => (uid === null ? null : gm.getAccount(uid, signal)),
    String(uid ?? ""),
  );
  const ratio = useAsync(gm.getCeraRatio);

  if (uid === null) {
    return (
      <Empty title="无效的玩家 UID">
        <Link to="/players">返回玩家列表</Link>
      </Empty>
    );
  }

  const account = accountState.data;
  const activeChar: GmCharacter | undefined =
    account?.characters.find((c) => c.cid === cidParam) ?? account?.characters[0];

  const setParam = (updates: Record<string, string | null>) =>
    setParams(
      (p) => {
        for (const [k, v] of Object.entries(updates)) {
          if (v === null || v === "") p.delete(k);
          else p.set(k, v);
        }
        return p;
      },
      { replace: true },
    );

  return (
    <>
      <div className="toolbar-row">
        <Link to={`/players?uid=${uid}${activeChar ? `&cid=${activeChar.cid}` : ""}`} className="back-link">
          ← 返回玩家列表
        </Link>
        <Button size="sm" icon="refresh" busy={accountState.loading && !!account} onClick={accountState.reload}>
          刷新玩家状态
        </Button>
      </div>

      {accountState.error && !account && <LoadError message={accountState.error} onRetry={accountState.reload} />}
      {!account && !accountState.error && <Loading label="正在加载玩家档案" />}

      {account && (
        <>
          <section className="player-hero" aria-label="玩家档案头">
            <div className="player-hero-top">
              <div className="player-hero-id">
                <div className="player-hero-name">
                  <h1>{account.name || `UID ${account.uid}`}</h1>
                  <OnlinePill online={account.online} channel={account.channel} />
                  {account.is_bot && <BotBadge uid={account.uid} />}
                  {account.banned && <Pill tone="danger">封禁{banTerm(account)}</Pill>}
                </div>
                <div className="player-hero-meta">
                  <span className="mono">UID {account.uid}</span>
                  {account.ip && <span className="mono">IP {account.ip}</span>}
                  <span title={formatTime(account.last_login_at)}>
                    最近登录：{formatRelative(account.last_login_at)}
                  </span>
                  <CopyButton text={account.name} label="复制账号" variant="ghost" />
                  <CopyButton text={String(account.uid)} label="复制 UID" variant="ghost" />
                </div>
              </div>

              <dl className="player-hero-balances">
                <div className="stat-box">
                  <dt>点券余额</dt>
                  <dd>{formatCount(account.cera)}</dd>
                </div>
                <div className="stat-box">
                  <dt>代币余额</dt>
                  <dd>{formatCount(account.cera_point)}</dd>
                </div>
              </dl>
            </div>

            {account.characters.length > 0 && (
              <div style={{ display: "grid", gap: 6 }}>
                <div className="inspector-section-label">
                  <span>当前操作角色（切换下方角色将同步更新背包与邮件）</span>
                  {activeChar && (
                    <span className="mono">
                      CID {activeChar.cid} · {jobLabel(activeChar)} · Lv.{activeChar.level ?? "—"}
                    </span>
                  )}
                </div>
                <div className="char-strip" role="tablist" aria-label="角色列表">
                  {account.characters.map((c) => (
                    <button
                      key={c.cid}
                      type="button"
                      role="tab"
                      aria-selected={c.cid === activeChar?.cid}
                      className={c.cid === activeChar?.cid ? "char-pill is-active" : "char-pill"}
                      onClick={() => setParam({ cid: String(c.cid) })}
                    >
                      {c.online && <span className="dot dot-ok" aria-label="在线" />}
                      <span>{characterName(c)}</span>
                      <small className="dim">
                        {jobLabel(c)} Lv.{c.level ?? "—"}
                      </small>
                    </button>
                  ))}
                </div>
              </div>
            )}
          </section>

          <nav className="workbench-tabs" aria-label="玩家工作台模块">
            {TABS.map((t) => (
              <button
                key={t.id}
                type="button"
                className={tab === t.id ? "is-active" : undefined}
                onClick={() => setParam({ tab: t.id === "overview" ? null : t.id })}
              >
                <Icon name={t.icon} size={15} />
                {t.label}
              </button>
            ))}
          </nav>

          {tab === "overview" && (
            <OverviewTab
              account={account}
              character={activeChar}
              onChanged={accountState.reload}
              onJumpTab={(next) => setParam({ tab: next })}
            />
          )}

          {tab === "bag" &&
            (activeChar ? (
              <BagWorkspace
                key={activeChar.cid}
                character={characterRef(activeChar)}
                onOpenMail={() => setParam({ tab: "mail" })}
              />
            ) : (
              <Empty title="该账号还没有角色">角色创建后可在此查看和编辑背包。</Empty>
            ))}

          {tab === "cera" && (
            <div className="stack">
              <RechargePanel account={account} ratio={ratio} onDone={accountState.reload} />
              <p className="field-hint">
                需要调整全局换算比例或在线自动赠送？请前往 <Link to="/events?tab=online-reward">活动与赠送</Link>。
              </p>
            </div>
          )}

          {tab === "mail" && <PlayerMailTab character={activeChar} />}

          {tab === "audit" && <PlayerAuditTab uid={account.uid} cid={activeChar?.cid} />}
        </>
      )}
    </>
  );
}

type OverviewModal =
  | "password"
  | "ban"
  | "unban"
  | "nightmare"
  | "rename"
  | "change-job"
  | "set-level"
  | "set-pvp-level"
  | ClearAction;

function OverviewTab({
  account,
  character,
  onChanged,
  onJumpTab,
}: {
  account: GmAccountDetail;
  character?: GmCharacter;
  onChanged: () => void;
  onJumpTab: (tab: Tab) => void;
}) {
  const notify = useToast();
  const { queue, enqueue, dequeue } = useGm();
  const guard = useOnlineGuard();
  const [modal, setModal] = useState<OverviewModal | null>(null);
  const [busyInstant, setBusyInstant] = useState<InstantAction | null>(null);
  const [resetting, setResetting] = useState(false);

  const queued = character ? queue.some((x) => x.cid === character.cid) : false;
  const clearing = CLEAR.find((x) => x.action === modal);

  const writeChar = (action: CharacterAction, done: string) => {
    if (!character) return Promise.resolve();
    const name = characterName(character);
    return guard.run(name, async (force) => {
      await gm.runCharacterAction(character.cid, action, force);
      notify("ok", `${name}：${done}`);
      onChanged();
    });
  };

  return (
    <div className="grid-2">
      <Panel title="账号操作" description={`作用于账号 ${account.name}（UID ${account.uid}）`}>
        <div className="stack">
          <dl className="facts">
            <Fact label="账号状态">
              {account.banned ? (
                <>
                  <Pill tone="danger">已封禁</Pill> {banTerm(account)}
                  {account.ban_reason && `，${account.ban_reason}`}
                </>
              ) : (
                "正常"
              )}
            </Fact>
            <Fact label="名下角色">{account.characters.length} 个</Fact>
            <Fact label="QQ">{account.qq ?? "—"}</Fact>
            <Fact label="登录 IP">{account.ip ?? "—"}</Fact>
            <Fact label="最近登录">{formatTime(account.last_login_at)}</Fact>
            <Fact label="创建时间">{formatTime(account.created_at)}</Fact>
          </dl>

          <div className="actions">
            <Button size="sm" variant="primary" icon="coins" onClick={() => onJumpTab("cera")}>
              充值点券/代币
            </Button>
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
                  notify("ok", `已清除 ${account.name} 今天的建号次数限制`);
                } catch (err) {
                  notify("danger", `重置失败：${errorMessage(err)}`);
                }
                setResetting(false);
              }}
            >
              重置建号限制
            </Button>
            <Button size="sm" onClick={() => setModal("nightmare")}>
              开启全图噩梦级
            </Button>
          </div>

          <div className="danger-zone">
            <h3>危险操作（账号级）</h3>
            <div className="actions">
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
          </div>
        </div>
      </Panel>

      <Panel
        title="角色操作"
        description={
          character
            ? `当前角色：${characterName(character)}（CID ${character.cid}）`
            : "该账号尚未创建角色"
        }
      >
        {!character ? (
          <Empty title="没有可操作的角色" />
        ) : (
          <div className="stack">
            <dl className="facts">
              <Fact label="角色名">{characterName(character)}</Fact>
              <Fact label="CID">
                <Hash value={String(character.cid)} />
              </Fact>
              <Fact label="职业">{jobLabel(character)}</Fact>
              <Fact label="等级">Lv.{character.level ?? "—"}</Fact>
              <Fact label="PVP 等级">{character.pvp_grade ?? "—"}</Fact>
              <Fact label="在线状态">
                <OnlinePill online={character.online} channel={character.channel} />
              </Fact>
            </dl>

            <div className="actions">
              <Button size="sm" icon="bag" onClick={() => onJumpTab("bag")}>
                编辑背包
              </Button>
              <Button size="sm" icon="mail" onClick={() => onJumpTab("mail")}>
                发邮件
              </Button>
              {queued ? (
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
              )}
            </div>

            <div className="actions">
              <Button size="sm" onClick={() => setModal("rename")}>
                修改角色名
              </Button>
              <Button size="sm" onClick={() => setModal("set-level")}>
                修改等级
              </Button>
              <Button size="sm" onClick={() => setModal("change-job")}>
                一键转职
              </Button>
              <Button size="sm" onClick={() => setModal("set-pvp-level")}>
                修改 PVP 等级
              </Button>
              {INSTANT.map((x) => (
                <Button
                  key={x.action}
                  size="sm"
                  busy={busyInstant === x.action}
                  disabled={busyInstant !== null}
                  onClick={async () => {
                    setBusyInstant(x.action);
                    try {
                      await writeChar({ action: x.action }, x.done);
                    } catch (err) {
                      notify("danger", `${x.label}失败：${errorMessage(err)}`);
                    }
                    setBusyInstant(null);
                  }}
                >
                  {x.label}
                </Button>
              ))}
            </div>

            <div className="danger-zone">
              <h3>危险操作（角色级，清空后不可恢复）</h3>
              <div className="actions">
                {CLEAR.map((x) => (
                  <Button key={x.action} size="sm" variant="danger" onClick={() => setModal(x.action)}>
                    {x.label}
                  </Button>
                ))}
              </div>
            </div>
          </div>
        )}
      </Panel>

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
      {character && clearing && (
        <ClearModal
          character={character}
          action={clearing.action}
          title={clearing.label}
          what={clearing.what}
          onClose={() => setModal(null)}
          onConfirm={() => writeChar({ action: clearing.action }, `${clearing.label}完成`)}
        />
      )}
      {character && modal === "rename" && (
        <RenameModal
          character={character}
          onClose={() => setModal(null)}
          onConfirm={(next) => writeChar({ action: "rename", params: { name: next } }, `已改名为 ${next}`)}
        />
      )}
      {character && modal === "change-job" && (
        <JobModal
          character={character}
          onClose={() => setModal(null)}
          onConfirm={(job, grow_type) =>
            writeChar({ action: "change-job", params: { job, grow_type } }, `已转职为${jobLabel({ job, grow_type })}`)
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
          onConfirm={(level) => writeChar({ action: "set-level", params: { level } }, `等级已改为 ${level}`)}
        />
      )}
      {character && modal === "set-pvp-level" && (
        <LevelModal
          title="修改 PVP 等级"
          label="PVP 等级"
          initial={character.pvp_grade ?? 0}
          min={0}
          max={255}
          hint="填写数据库中的 pvp_grade 数值。"
          name={characterName(character)}
          onClose={() => setModal(null)}
          onConfirm={(level) => writeChar({ action: "set-pvp-level", params: { level } }, `PVP 等级已改为 ${level}`)}
        />
      )}
      {guard.modal}
    </div>
  );
}

function PlayerMailTab({ character }: { character?: GmCharacter }) {
  const notify = useToast();
  const [title, setTitle] = useState("系统补偿");
  const [body, setBody] = useState("");
  const [attachments, setAttachments] = useState<DraftAttachment[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const mailbox = useAsync(
    async (signal) =>
      character ? gm.listMail({ filter: "all", charac_no: character.cid, page: 1, page_size: 20 }, signal) : null,
    String(character?.cid ?? ""),
  );

  if (!character) {
    return <Empty title="该账号还没有角色">创建角色后可发送邮件和查看投递记录。</Empty>;
  }

  const badIdx = attachments.findIndex(attachmentProblem);
  const problem = !title.trim()
    ? "还没有填写标题"
    : attachments.length === 0
      ? "还没有添加附件或金币"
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
        "刷新下方邮件列表核对",
      );
      notify("ok", `已发送给 ${characterName(character)}（${attachments.length} 件附件）`);
      setAttachments([]);
      mailbox.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
    setBusy(false);
  };

  return (
    <div className="stack">
      <Panel title={`给 ${characterName(character)} 发邮件`} description="系统投递，角色在线时也可发送。">
        <form className="stack" onSubmit={submit}>
          <div className="grid-2">
            <Field label="标题">
              {(p) => <input {...p} className="input" value={title} onChange={(e) => setTitle(e.target.value)} />}
            </Field>
            <Field label="正文（可选）">
              {(p) => <input {...p} className="input" value={body} onChange={(e) => setBody(e.target.value)} />}
            </Field>
          </div>
          <AttachmentBuilder value={attachments} onChange={setAttachments} />
          {error && <Notice>{error}</Notice>}
          <div className="actions">
            <Button type="submit" variant="primary" icon="mail" busy={busy} disabled={problem !== null}>
              发送给 {characterName(character)}
            </Button>
            {problem && <span className="field-hint">{problem}</span>}
          </div>
        </form>
      </Panel>

      <Panel
        title="该角色投递记录"
        flush
        actions={
          <Button size="sm" icon="refresh" busy={mailbox.loading && !!mailbox.data} onClick={mailbox.reload}>
            刷新
          </Button>
        }
      >
        <AsyncBody state={mailbox}>
          {(data) =>
            !data || data.items.length === 0 ? (
              <Empty title="暂无投递记录" />
            ) : (
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>物品</th>
                      <th>代码</th>
                      <th className="num">数量</th>
                      <th className="num">金币</th>
                      <th>状态</th>
                      <th>发送时间</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.items.map((m, i) => (
                      <tr key={m.id || i} title={m.title}>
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
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )
          }
        </AsyncBody>
      </Panel>
    </div>
  );
}

function PlayerAuditTab({ uid, cid }: { uid: number; cid?: number }) {
  const target = `uid:${uid}`;
  const state = useAsync(
    (signal) => api.listAuditLogs({ target, page: 1, page_size: 30 }, signal),
    target,
  );

  return (
    <Panel
      title="相关操作记录"
      description={`已精确筛选目标 ${target}${cid ? `（也可按 cid:${cid} 查单角色记录）` : ""}。`}
      flush
      actions={
        <>
          {cid && (
            <Link to={`/logs?target=cid:${cid}`} className="btn btn-secondary btn-sm">
              按 CID {cid} 查全部日志
            </Link>
          )}
          <Link to={`/logs?target=${encodeURIComponent(target)}`} className="btn btn-secondary btn-sm">
            在操作日志中打开
          </Link>
        </>
      }
    >
      <AsyncBody state={state}>
        {(data) =>
          data.items.length === 0 ? (
            <Empty title="还没有与该账号相关的记录" />
          ) : (
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>时间</th>
                    <th>操作人</th>
                    <th>模块</th>
                    <th>操作</th>
                    <th>目标</th>
                    <th>结果</th>
                  </tr>
                </thead>
                <tbody>
                  {data.items.map((log, i) => (
                    <tr key={log.id || i}>
                      <td className="nowrap">{formatTime(log.created_at)}</td>
                      <td>
                        <ActorBadge log={log} />
                      </td>
                      <td>
                        <Pill>{auditModuleLabel(log.module)}</Pill>
                      </td>
                      <td title={log.action}>{auditActionLabel(log.module, log.action)}</td>
                      <td className="cell-target" title={log.target}>
                        {log.target || "—"}
                      </td>
                      <td>
                        <Pill tone={log.ok ? "ok" : "danger"} dot>
                          {log.ok ? "成功" : "失败"}
                        </Pill>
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
  );
}
