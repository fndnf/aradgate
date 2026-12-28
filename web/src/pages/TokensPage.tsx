import { useState, type FormEvent } from "react";
import * as api from "../api/client";
import type { ApiToken, Scope } from "../api/types";
import { ConfirmModal, TotpField } from "../components/ConfirmModal";
import { Modal } from "../components/Modal";
import { ExpirySelect, ScopePicker } from "../components/ScopePicker";
import {
  Button,
  CopyButton,
  Empty,
  Field,
  LoadError,
  Loading,
  Notice,
  PageHeader,
  Panel,
  Pill,
  type Tone,
} from "../components/ui";
import { errorMessage } from "../lib/errors";
import { formatRelative, formatTime, toDate } from "../lib/format";
import { SCOPE_LABELS } from "../lib/labels";
import { useAsync } from "../lib/useAsync";
import { useToast } from "../state/ToastContext";

function tokenState(t: ApiToken): { label: string; tone: Tone; usable: boolean } {
  if (toDate(t.revoked_at)) return { label: "已吊销", tone: "neutral", usable: false };
  const expires = toDate(t.expires_at);
  if (expires && expires.getTime() <= Date.now()) return { label: "已过期", tone: "neutral", usable: false };
  return { label: "有效", tone: "ok", usable: true };
}

export function TokensPage() {
  const notify = useToast();
  const { data, error, reload } = useAsync(api.listTokens);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<ApiToken | null>(null);

  return (
    <>
      <PageHeader
        title="API Token 与已授权设备"
        description="命令行设备通过 aradgate login 授权。脚本和 CI 使用在这里创建的 Token。"
        actions={
          <Button variant="primary" icon="plus" onClick={() => setCreating(true)}>
            新建 API Token
          </Button>
        }
      />
      <Panel flush>
        {error && (
          <div className="pad">
            <LoadError message={error} onRetry={reload} />
          </div>
        )}
        {!data && !error && <Loading />}
        {data?.length === 0 && (
          <Empty title="还没有 Token 或设备">在终端运行 aradgate login，或在这里新建一个 API Token。</Empty>
        )}
        {data && data.length > 0 && (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>名称</th>
                  <th>权限</th>
                  <th>状态</th>
                  <th>最近使用</th>
                  <th>到期</th>
                  <th>
                    <span className="visually-hidden">操作</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {data.map((t) => {
                  const state = tokenState(t);
                  return (
                    <tr key={t.id} className={state.usable ? undefined : "is-inactive"}>
                      <td>
                        <div className="cell-title">{t.name || t.device_name || "未命名"}</div>
                        <small className="dim">
                          {t.kind === "cli" ? "命令行设备" : "API Token"}，创建于 {formatTime(t.created_at)}
                        </small>
                      </td>
                      <td>
                        <div className="scope-tags">
                          {t.scopes.map((s) => (
                            <code key={s} title={SCOPE_LABELS[s as Scope]?.name}>
                              {s}
                            </code>
                          ))}
                        </div>
                      </td>
                      <td>
                        <Pill tone={state.tone} dot>
                          {state.label}
                        </Pill>
                      </td>
                      <td className="nowrap" title={formatTime(t.last_used_at)}>
                        {formatRelative(t.last_used_at, "从未使用")}
                      </td>
                      <td className="nowrap" title={formatTime(t.expires_at)}>
                        {formatRelative(t.expires_at, "永不过期")}
                      </td>
                      <td>
                        {state.usable && (
                          <div className="row-actions">
                            <Button size="sm" variant="danger" onClick={() => setRevoking(t)}>
                              吊销
                            </Button>
                          </div>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {creating && <CreateTokenModal onClose={() => setCreating(false)} onCreated={reload} />}
      {revoking && (
        <ConfirmModal
          title={`吊销 ${revoking.name || "这个 Token"}`}
          confirmLabel="吊销"
          requireTotp
          onClose={() => setRevoking(null)}
          onConfirm={async (code) => {
            await api.revokeToken(revoking.id, code);
            notify("ok", `已吊销 ${revoking.name}`);
            reload();
          }}
        >
          <p>
            {revoking.kind === "cli"
              ? "这台设备会立即失去访问权限，需要重新运行 aradgate login。"
              : "使用这个 Token 的脚本会立即失去访问权限。"}
            吊销后无法恢复。
          </p>
        </ConfirmModal>
      )}
    </>
  );
}

function CreateTokenModal({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [name, setName] = useState("");
  const [scopes, setScopes] = useState<Scope[]>([]);
  const [days, setDays] = useState(90);
  const [totp, setTotp] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [plaintext, setPlaintext] = useState<string | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const created = await api.createToken({ name: name.trim(), scopes, expires_in_days: days, totp_code: totp });
      setPlaintext(created.token);
      onCreated();
    } catch (err) {
      setError(errorMessage(err));
      setTotp("");
    }
    setBusy(false);
  };

  if (plaintext) {
    return (
      <Modal title="Token 已创建" onClose={onClose} locked>
        <div className="modal-body">
          <Notice tone="warn">请现在复制保存。关闭后无法再次查看。</Notice>
          <div className="secret">
            <code>{plaintext}</code>
            <CopyButton text={plaintext} label="复制 Token" />
          </div>
          <p className="field-hint">
            命令行通过环境变量 <code>ARADGATE_TOKEN</code> 读取，服务地址用 <code>ARADGATE_URL</code> 指定。
          </p>
        </div>
        <div className="modal-foot">
          <Button variant="primary" onClick={onClose}>
            我已保存
          </Button>
        </div>
      </Modal>
    );
  }

  return (
    <Modal title="新建 API Token" onClose={onClose} locked={busy}>
      <form onSubmit={submit}>
        <div className="modal-body">
          <div className="grid-2">
            <Field label="名称">
              {(p) => (
                <input
                  {...p}
                  className="input"
                  autoFocus
                  required
                  maxLength={80}
                  placeholder="例如：PvfForge 推送"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              )}
            </Field>
            <ExpirySelect value={days} onChange={setDays} />
          </div>
          <ScopePicker value={scopes} onChange={setScopes} />
          <TotpField value={totp} onChange={setTotp} />
          {error && <Notice>{error}</Notice>}
        </div>
        <div className="modal-foot">
          <Button onClick={onClose} disabled={busy}>
            取消
          </Button>
          <Button
            type="submit"
            variant="primary"
            busy={busy}
            disabled={!name.trim() || scopes.length === 0 || totp.length !== 6}
          >
            创建 Token
          </Button>
        </div>
      </form>
    </Modal>
  );
}
