import { useEffect, useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router-dom";
import * as api from "../api/client";
import { SCOPES, type CliAuthRequestInfo, type Scope } from "../api/types";
import { AuthFrame } from "../components/AuthFrame";
import { TotpField } from "../components/ConfirmModal";
import { ExpirySelect, ScopePicker } from "../components/ScopePicker";
import { Button, Field, LoadError, Loading, Notice } from "../components/ui";
import { errorMessage } from "../lib/errors";
import { formatRelative, toDate } from "../lib/format";
import { useAsync } from "../lib/useAsync";
import { useAuth } from "../state/AuthContext";

function normalizeCode(raw: string): string {
  const chars = raw.toUpperCase().replace(/[^A-Z0-9]/g, "").slice(0, 8);
  return chars.length > 4 ? `${chars.slice(0, 4)}-${chars.slice(4)}` : chars;
}

export function CliAuthPage() {
  const [params, setParams] = useSearchParams();
  const code = normalizeCode(params.get("code") ?? "");
  return code.length === 9 ? (
    <ReviewRequest key={code} code={code} onReset={() => setParams({})} />
  ) : (
    <EnterCode initial={code} onSubmit={(next) => setParams({ code: next })} />
  );
}

function EnterCode({ initial, onSubmit }: { initial: string; onSubmit: (code: string) => void }) {
  const [value, setValue] = useState(initial);
  return (
    <AuthFrame title="授权命令行设备" description="输入终端里 aradgate login 显示的确认码。">
      <form
        className="stack"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onSubmit(value);
        }}
      >
        <Field label="确认码">
          {(p) => (
            <input
              {...p}
              className="input device-code-input"
              autoFocus
              autoComplete="off"
              spellCheck={false}
              placeholder="XXXX-XXXX"
              value={value}
              onChange={(e) => setValue(normalizeCode(e.target.value))}
            />
          )}
        </Field>
        <Button type="submit" variant="primary" disabled={value.length !== 9}>
          继续
        </Button>
        <Link to="/" className="center-link">
          返回管理台
        </Link>
      </form>
    </AuthFrame>
  );
}

function ReviewRequest({ code, onReset }: { code: string; onReset: () => void }) {
  const request = useAsync((signal) => api.inspectCliAuth(code, signal), code);

  if (request.loading && !request.data) {
    return (
      <AuthFrame title="授权命令行设备">
        <Loading label="正在查询设备" />
      </AuthFrame>
    );
  }
  if (!request.data) {
    return (
      <AuthFrame title="没有找到这个请求" description={`确认码 ${code} 可能已过期或输入有误。请在终端重新运行 aradgate login。`}>
        <div className="stack">
          <LoadError message={request.error ?? "未知错误"} onRetry={request.reload} />
          <Button onClick={onReset}>输入其他确认码</Button>
        </div>
      </AuthFrame>
    );
  }
  return <Decision info={request.data} onReset={onReset} />;
}

const CLOSED_STATUS: Record<string, string> = {
  approved: "这个请求已经批准过了。",
  denied: "这个请求已经被拒绝。",
  expired: "确认码已过期，请在终端重新运行 aradgate login。",
};

function Decision({ info, onReset }: { info: CliAuthRequestInfo; onReset: () => void }) {
  const { actor } = useAuth();
  const [name, setName] = useState(info.device_name);
  const [scopes, setScopes] = useState<Scope[]>(SCOPES.filter((s) => info.requested_scopes.includes(s)));
  const [days, setDays] = useState(30);
  const [needsTotp, setNeedsTotp] = useState(false);
  const [totp, setTotp] = useState("");
  const [busy, setBusy] = useState<"approve" | "deny" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<"approved" | "denied" | null>(null);
  const expired = useExpired(info.expires_at);

  const decide = async (approve: boolean) => {
    setBusy(approve ? "approve" : "deny");
    setError(null);
    try {
      await api.decideCliAuth(
        approve
          ? { user_code: info.user_code, approve, token_name: name.trim(), scopes, expires_in_days: days, totp_code: totp || undefined }
          : { user_code: info.user_code, approve },
      );
      setOutcome(approve ? "approved" : "denied");
    } catch (err) {
      const stepUp = err instanceof api.ApiError && err.code === "TOTP_REQUIRED";
      if (stepUp) setNeedsTotp(true);
      setTotp("");
      setError(stepUp ? "登录已超过 10 分钟，请输入动态码后再批准。" : errorMessage(err));
    }
    setBusy(null);
  };

  if (outcome) {
    return (
      <AuthFrame
        title={outcome === "approved" ? "已批准" : "已拒绝"}
        description={
          outcome === "approved"
            ? `${name.trim()} 会在几秒内完成登录。你可以关闭此页，回到终端继续。`
            : "终端不会获得任何访问权限。你可以关闭此页。"
        }
      >
        <div className="stack">
          {outcome === "approved" && (
            <Link to="/tokens" className="btn btn-secondary btn-md">
              管理已授权设备
            </Link>
          )}
          <Link to="/" className="center-link">
            返回管理台
          </Link>
        </div>
      </AuthFrame>
    );
  }

  const closed = expired ? CLOSED_STATUS.expired : CLOSED_STATUS[info.status.toLowerCase()];
  if (closed) {
    return (
      <AuthFrame title="请求已结束" description={closed}>
        <div className="stack">
          <Button onClick={onReset}>输入其他确认码</Button>
        </div>
      </AuthFrame>
    );
  }

  return (
    <AuthFrame wide title="授权命令行设备" description={`批准后，这台设备可以用 ${actor?.name} 授予的权限调用 AradGate。`}>
      <div className="stack">
        <div className="device">
          <span>确认码</span>
          <strong className="device-code">{info.user_code}</strong>
          <span>
            来自 <b>{info.device_name}</b>
            {info.ip && `（${info.ip}）`}
          </span>
          {toDate(info.expires_at) && <span>{formatRelative(info.expires_at)}过期</span>}
        </div>
        <Notice tone="warn">确认码必须与你终端里显示的一致。如果不是你本人在登录，请拒绝。</Notice>
        <ScopePicker value={scopes} onChange={setScopes} requested={info.requested_scopes} />
        <div className="grid-2">
          <Field label="设备名称">
            {(p) => <input {...p} className="input" value={name} onChange={(e) => setName(e.target.value)} />}
          </Field>
          <ExpirySelect value={days} onChange={setDays} />
        </div>
        {needsTotp && <TotpField value={totp} onChange={setTotp} />}
        {error && <Notice>{error}</Notice>}
        <div className="split-actions">
          <Button busy={busy === "deny"} disabled={busy !== null} onClick={() => void decide(false)}>
            拒绝
          </Button>
          <Button
            variant="primary"
            busy={busy === "approve"}
            disabled={busy !== null || scopes.length === 0 || !name.trim() || (needsTotp && totp.length !== 6)}
            onClick={() => void decide(true)}
          >
            批准
          </Button>
        </div>
        {scopes.length === 0 && <p className="field-hint">至少选择一项权限才能批准。</p>}
      </div>
    </AuthFrame>
  );
}

function useExpired(expiresAt: CliAuthRequestInfo["expires_at"]): boolean {
  const deadline = toDate(expiresAt)?.getTime();
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    if (deadline === undefined) return;
    const timer = window.setInterval(() => setExpired(Date.now() >= deadline), 1000);
    return () => window.clearInterval(timer);
  }, [deadline]);
  return expired;
}
