import { useState } from "react";
import { useNavigate } from "react-router-dom";
import * as gm from "../../api/gm";
import type { GmAccount } from "../../api/types";
import { errorMessage } from "../../lib/errors";
import { formatTime } from "../../lib/format";
import { formatCount, jobLabel } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { ConfirmModal } from "../ConfirmModal";
import { Modal } from "../Modal";
import { Button, CopyButton, Empty, Fact, Field, Pill } from "../ui";
import { AsyncBody, BotBadge, NumberField, OnlinePill } from "./controls";
import { characterName } from "./GmContext";

type Open = "password" | "ban" | "unban" | "nightmare" | "detail";

export function AccountActions({
  account,
  onChanged,
  onShowCharacters,
}: {
  account: GmAccount;
  onChanged: () => void;
  onShowCharacters?: () => void;
}) {
  const notify = useToast();
  const navigate = useNavigate();
  const [open, setOpen] = useState<Open | null>(null);
  const [resetting, setResetting] = useState(false);
  const close = () => setOpen(null);

  return (
    <div className="action-bar" role="group" aria-label={`账号 ${account.name} 的操作`}>
      <p>
        账号 <b>{account.name}</b>
      </p>
      <div className="actions">
        <CopyButton label="复制账号" text={account.name} />
        <CopyButton label="复制 UID" text={String(account.uid)} />
        <CopyButton label="复制 IP" text={account.ip ?? ""} disabled={!account.ip} />
        <Button size="sm" onClick={() => setOpen("detail")}>
          账号详情
        </Button>
        {onShowCharacters && (
          <Button size="sm" onClick={onShowCharacters}>
            只看名下角色
          </Button>
        )}
        <Button size="sm" onClick={() => navigate(`/gm/cera?uid=${account.uid}`)}>
          充值点券
        </Button>
      </div>
      <div className="actions">
        <Button size="sm" onClick={() => setOpen("password")}>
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
          重置角色创建
        </Button>
        <Button size="sm" onClick={() => setOpen("nightmare")}>
          开启全图噩梦级
        </Button>
        {account.banned ? (
          <Button size="sm" onClick={() => setOpen("unban")}>
            解封账号
          </Button>
        ) : (
          <Button size="sm" variant="danger" onClick={() => setOpen("ban")}>
            封禁账号
          </Button>
        )}
      </div>

      {open === "detail" && <AccountDetailModal uid={account.uid} onClose={close} />}
      {open === "password" && <PasswordModal account={account} onClose={close} />}
      {open === "ban" && <BanModal account={account} onClose={close} onChanged={onChanged} />}
      {open === "unban" && <UnbanModal account={account} onClose={close} onChanged={onChanged} />}
      {open === "nightmare" && (
        <ConfirmModal
          title="开启全图噩梦级"
          confirmLabel="开启"
          tone="primary"
          onClose={close}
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
    </div>
  );
}

export function UnbanModal({ account, onClose, onChanged }: { account: GmAccount; onClose: () => void; onChanged: () => void }) {
  const notify = useToast();
  const detail = useAsync((signal) => gm.getAccount(account.uid, signal), String(account.uid));
  const a = detail.data;
  return (
    <ConfirmModal
      title="解封账号"
      confirmLabel="解封"
      tone="primary"
      onClose={onClose}
      onConfirm={async () => {
        await gm.setAccountBan(account.uid, { banned: false });
        notify("ok", `已解封 ${account.name}`);
        onChanged();
      }}
    >
      <p>
        账号 <b>{account.name}</b> 解封后可以立即登录。
      </p>
      {a && (
        <dl className="facts">
          <Fact label="封禁原因">{a.ban_reason ?? "未填写"}</Fact>
          <Fact label="封禁期限">{banTerm(a) || "未知"}</Fact>
        </dl>
      )}
    </ConfirmModal>
  );
}

export function banTerm(a: GmAccount): string {
  if (a.ban_permanent) return "永久";
  return a.ban_until === undefined ? "" : `至 ${formatTime(a.ban_until)}`;
}

export function PasswordModal({ account, onClose }: { account: GmAccount; onClose: () => void }) {
  const notify = useToast();
  const [password, setPassword] = useState("");
  const valid = /^[\x21-\x7e]{6,32}$/.test(password);
  return (
    <ConfirmModal
      title="修改账号密码"
      confirmLabel="修改密码"
      tone="primary"
      blocked={!valid}
      onClose={onClose}
      onConfirm={async () => {
        await gm.setAccountPassword(account.uid, password);
        notify("ok", `已修改 ${account.name} 的密码`);
      }}
    >
      <p>
        账号 <b>{account.name}</b> 的旧密码会立即失效。
      </p>
      <Field
        label="新密码"
        hint="6 到 32 位字母、数字或符号，不能有空格。"
        error={password && !valid ? "需要 6 到 32 位字母、数字或符号，不能有空格。" : null}
      >
        {(p) => (
          <input
            {...p}
            className="input mono"
            type="text"
            data-autofocus
            autoComplete="off"
            spellCheck={false}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        )}
      </Field>
    </ConfirmModal>
  );
}

const BAN_REASON_COLUMN_BYTES = 100;
const BAN_PRESETS = [
  { value: "1", label: "1 天" },
  { value: "3", label: "3 天" },
  { value: "7", label: "7 天" },
  { value: "30", label: "30 天" },
  { value: "custom", label: "自定义天数" },
  { value: "permanent", label: "永久" },
];

export function BanModal({ account, onClose, onChanged }: { account: GmAccount; onClose: () => void; onChanged: () => void }) {
  const notify = useToast();
  const [reason, setReason] = useState("");
  const [preset, setPreset] = useState("7");
  const [custom, setCustom] = useState(14);
  const permanent = preset === "permanent";
  const days = preset === "custom" ? custom : Number(preset);
  const tooLong = new TextEncoder().encode(reason.trim()).length > BAN_REASON_COLUMN_BYTES;
  return (
    <ConfirmModal
      title="封禁账号"
      confirmLabel={permanent ? "永久封禁" : `封禁 ${days} 天`}
      blocked={!reason.trim() || tooLong}
      onClose={onClose}
      onConfirm={async () => {
        await gm.setAccountBan(
          account.uid,
          permanent
            ? { banned: true, reason: reason.trim(), permanent: true }
            : { banned: true, reason: reason.trim(), permanent: false, duration_days: days },
        );
        notify("ok", `已封禁 ${account.name}`);
        onChanged();
      }}
    >
      <p>
        账号 <b>{account.name}</b>（UID {account.uid}）封禁期间无法登录。
      </p>
      <Field
        label="封禁原因"
        hint="会写入封禁记录和操作日志。"
        error={tooLong ? "原因太长，最多约 33 个汉字或 100 个字母。" : null}
      >
        {(p) => (
          <input
            {...p}
            className="input"
            data-autofocus
            maxLength={200}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        )}
      </Field>
      <div className="grid-2">
        <Field label="封禁时长">
          {(p) => (
            <select {...p} className="input" value={preset} onChange={(e) => setPreset(e.target.value)}>
              {BAN_PRESETS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          )}
        </Field>
        {preset === "custom" && <NumberField label="天数" min={1} max={3650} value={custom} onChange={setCustom} />}
      </div>
    </ConfirmModal>
  );
}

function AccountDetailModal({ uid, onClose }: { uid: number; onClose: () => void }) {
  const state = useAsync((signal) => gm.getAccount(uid, signal), String(uid));
  return (
    <Modal title="账号详情" wide onClose={onClose}>
      <AsyncBody state={state}>
        {(a) => (
          <div className="modal-body">
            <dl className="facts facts-2">
              <Fact label="账号">
                {a.name} {a.is_bot && <BotBadge />}
              </Fact>
              <Fact label="UID">{a.uid}</Fact>
              <Fact label="在线状态">
                <OnlinePill online={a.online} channel={a.channel} />
              </Fact>
              <Fact label="账号状态">
                {a.banned ? (
                  <>
                    <Pill tone="danger">已封禁</Pill>{" "}
                    {banTerm(a)}
                    {a.ban_reason && `，${a.ban_reason}`}
                  </>
                ) : (
                  "正常"
                )}
              </Fact>
              <Fact label="点券">{formatCount(a.cera)}</Fact>
              <Fact label="代币">{formatCount(a.cera_point)}</Fact>
              <Fact label="名下角色">{a.character_count ?? a.characters.length}</Fact>
              <Fact label="QQ">{a.qq ?? "—"}</Fact>
              <Fact label="登录 IP">{a.ip ?? "—"}</Fact>
              <Fact label="最近登录">{formatTime(a.last_login_at)}</Fact>
              <Fact label="创建时间">{formatTime(a.created_at)}</Fact>
            </dl>
            {a.characters.length === 0 ? (
              <Empty title="这个账号还没有角色" />
            ) : (
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>角色名</th>
                      <th>CID</th>
                      <th>职业</th>
                      <th className="num">等级</th>
                      <th>在线状态</th>
                    </tr>
                  </thead>
                  <tbody>
                    {a.characters.map((c) => (
                      <tr key={c.cid}>
                        <td>{characterName(c)}</td>
                        <td>{c.cid}</td>
                        <td>{jobLabel(c)}</td>
                        <td className="num">{c.level ?? "—"}</td>
                        <td>
                          <OnlinePill online={c.online} channel={c.channel} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </AsyncBody>
    </Modal>
  );
}
