import { useState, type FormEvent } from "react";
import * as api from "../api/client";
import { AuthFrame } from "../components/AuthFrame";
import { Button, Field, Notice, TotpInput } from "../components/ui";
import { errorMessage } from "../lib/errors";
import { useAuth } from "../state/AuthContext";

export function LoginPage() {
  const { refresh } = useAuth();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [totp, setTotp] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await api.login({ username: username.trim(), password, totp_code: totp });
      await refresh();
    } catch (err) {
      setError(
        err instanceof api.ApiError && err.status === 401
          ? "用户名、密码或动态码不正确。动态码每 30 秒更换，且只能使用一次。"
          : errorMessage(err),
      );
      setTotp("");
    }
    setBusy(false);
  };

  return (
    <AuthFrame kicker="ADMIN · 2FA" title="登录管理台" description="使用管理员账号与验证器动态码进入 AradGate 运维台。">
      <form className="stack" onSubmit={submit}>
        <Field label="用户名">
          {(p) => (
            <input
              {...p}
              className="input"
              autoComplete="username"
              autoCapitalize="none"
              autoFocus
              required
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          )}
        </Field>
        <Field label="密码">
          {(p) => (
            <input
              {...p}
              className="input"
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          )}
        </Field>
        <Field label="验证器动态码" hint="打开验证器应用，输入 AradGate 对应的 6 位数字。">
          {(p) => <TotpInput {...p} value={totp} onChange={setTotp} />}
        </Field>
        {error && <Notice>{error}</Notice>}
        <Button type="submit" variant="primary" busy={busy} disabled={!username.trim() || !password || totp.length !== 6}>
          登录
        </Button>
      </form>
    </AuthFrame>
  );
}
