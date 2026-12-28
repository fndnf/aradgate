import QRCode from "qrcode";
import { useEffect, useState, type FormEvent } from "react";
import * as api from "../api/client";
import type { SetupBeginResponse } from "../api/types";
import { AuthFrame } from "../components/AuthFrame";
import { Button, CopyButton, Field, Notice, TotpInput } from "../components/ui";
import { errorMessage } from "../lib/errors";
import { useAuth } from "../state/AuthContext";

const MIN_PASSWORD = 10;

const codePointCount = (s: string) => [...s].length;

function passwordProblem(password: string, username: string): string | null {
  if (codePointCount(password) < MIN_PASSWORD) return `密码至少需要 ${MIN_PASSWORD} 个字符。`;
  if (new Set(password).size < 5) return "密码里重复的字符太多，请换一个。";
  const name = username.trim().toLowerCase();
  if (name.length >= 3 && password.toLowerCase().includes(name)) return "密码不能包含用户名。";
  return null;
}

export function SetupPage() {
  const [binding, setBinding] = useState<SetupBeginResponse | null>(null);
  const [username, setUsername] = useState("");

  return (
    <AuthFrame
      title={binding ? "绑定验证器" : "创建管理员"}
      description={
        binding
          ? "用验证器应用扫描二维码，再输入它显示的 6 位动态码。"
          : "这是首次启动。先创建管理员账号，下一步绑定验证器。"
      }
    >
      <ol className="steps" aria-label="初始化进度">
        <li className={binding ? "is-done" : "is-current"} aria-current={binding ? undefined : "step"}>
          账号与密码
        </li>
        <li className={binding ? "is-current" : undefined} aria-current={binding ? "step" : undefined}>
          绑定验证器
        </li>
      </ol>
      {binding ? (
        <BindStep binding={binding} onBack={() => setBinding(null)} />
      ) : (
        <AccountStep username={username} onUsername={setUsername} onDone={setBinding} />
      )}
    </AuthFrame>
  );
}

function AccountStep({
  username,
  onUsername,
  onDone,
}: {
  username: string;
  onUsername: (v: string) => void;
  onDone: (binding: SetupBeginResponse) => void;
}) {
  const [password, setPassword] = useState("");
  const [repeat, setRepeat] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const problem = passwordProblem(password, username);
  const mismatch = repeat !== "" && repeat !== password;
  const ready = codePointCount(username.trim()) >= 3 && !problem && repeat === password;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!ready) return;
    setBusy(true);
    setError(null);
    try {
      onDone(await api.setupBegin({ username: username.trim(), password }));
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  };

  return (
    <form className="stack" onSubmit={submit}>
      <Field label="用户名" hint="至少 3 个字符。">
        {(p) => (
          <input
            {...p}
            className="input"
            autoComplete="username"
            autoCapitalize="none"
            autoFocus
            required
            minLength={3}
            value={username}
            onChange={(e) => onUsername(e.target.value)}
          />
        )}
      </Field>
      <Field
        label="密码"
        hint={`至少 ${MIN_PASSWORD} 个字符，建议用密码管理器生成。`}
        error={password !== "" ? problem : null}
      >
        {(p) => (
          <input
            {...p}
            className="input"
            type="password"
            autoComplete="new-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        )}
      </Field>
      <Field label="再次输入密码" error={mismatch ? "两次输入的密码不一致。" : null}>
        {(p) => (
          <input
            {...p}
            className="input"
            type="password"
            autoComplete="new-password"
            required
            value={repeat}
            onChange={(e) => setRepeat(e.target.value)}
          />
        )}
      </Field>
      {error && <Notice>{error}</Notice>}
      <Button type="submit" variant="primary" busy={busy} disabled={!ready}>
        下一步
      </Button>
    </form>
  );
}

function BindStep({ binding, onBack }: { binding: SetupBeginResponse; onBack: () => void }) {
  const { refresh } = useAuth();
  const [qr, setQr] = useState<string | null>(null);
  const [qrFailed, setQrFailed] = useState(false);
  const [totp, setTotp] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let stale = false;
    // Scanners fail on inverted codes and need a quiet zone, so ignore the dark theme here.
    QRCode.toDataURL(binding.otpauth_uri, { width: 440, margin: 3, errorCorrectionLevel: "M" })
      .then((url) => !stale && setQr(url))
      .catch(() => !stale && setQrFailed(true));
    return () => {
      stale = true;
    };
  }, [binding.otpauth_uri]);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await api.setupVerify({ setup_token: binding.setup_token, totp_code: totp });
      await refresh();
    } catch (err) {
      setError(
        err instanceof api.ApiError && err.status === 401
          ? "动态码不正确。请确认手机时间准确，然后输入最新的动态码。"
          : errorMessage(err),
      );
      setTotp("");
    }
    setBusy(false);
  };

  return (
    <form className="stack" onSubmit={submit}>
      <div className="qr">
        {qr && <img src={qr} width={220} height={220} alt="验证器绑定二维码" />}
        {qrFailed && <p>二维码生成失败，请在验证器中手动输入下面的密钥。</p>}
      </div>
      <div className="secret">
        <div>
          <span>无法扫码时，手动输入密钥</span>
          <code>{binding.totp_secret.replace(/(.{4})(?=.)/g, "$1 ")}</code>
        </div>
        <CopyButton text={binding.totp_secret} label="复制密钥" />
      </div>
      <Field label="验证器动态码">
        {(p) => <TotpInput {...p} autoFocus value={totp} onChange={setTotp} />}
      </Field>
      {error && <Notice>{error}</Notice>}
      <Button type="submit" variant="primary" busy={busy} disabled={totp.length !== 6}>
        验证并进入管理台
      </Button>
      <Button variant="ghost" disabled={busy} onClick={onBack}>
        返回修改账号
      </Button>
    </form>
  );
}
