import { useState, type FormEvent, type ReactNode } from "react";
import { errorMessage } from "../lib/errors";
import { Modal } from "./Modal";
import { Button, Field, Notice, TotpInput } from "./ui";

interface ConfirmModalProps {
  title: string;
  children: ReactNode;
  confirmLabel: string;
  tone?: "danger" | "primary";
  requireText?: string;
  requireTotp?: boolean;
  blocked?: boolean;
  onConfirm: (totpCode: string) => Promise<void>;
  onClose: () => void;
}

export function ConfirmModal({
  title,
  children,
  confirmLabel,
  tone = "danger",
  requireText,
  requireTotp = false,
  blocked = false,
  onConfirm,
  onClose,
}: ConfirmModalProps) {
  const [typed, setTyped] = useState("");
  const [totp, setTotp] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const ready = !blocked && (!requireText || typed.trim() === requireText) && (!requireTotp || totp.length === 6);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!ready || busy) return;
    setBusy(true);
    setError(null);
    try {
      await onConfirm(totp);
    } catch (err) {
      setError(errorMessage(err));
      setTotp("");
      setBusy(false);
      return;
    }
    onClose();
  };

  return (
    <Modal title={title} onClose={onClose} locked={busy}>
      <form onSubmit={submit}>
        <div className="modal-body">
          {children}
          {requireText && (
            <Field label={`输入“${requireText}”以确认`}>
              {(p) => (
                <input {...p} className="input" autoComplete="off" value={typed} onChange={(e) => setTyped(e.target.value)} />
              )}
            </Field>
          )}
          {requireTotp && <TotpField value={totp} onChange={setTotp} />}
          {error && <Notice>{error}</Notice>}
        </div>
        <div className="modal-foot">
          <Button onClick={onClose} disabled={busy}>
            取消
          </Button>
          <Button type="submit" variant={tone} busy={busy} disabled={!ready}>
            {confirmLabel}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

export function TotpField({ value, onChange }: { value: string; onChange: (code: string) => void }) {
  return (
    <Field label="验证器动态码" hint="每个动态码只能使用一次。如果刚用它登录过，请等下一个。">
      {(p) => <TotpInput {...p} value={value} onChange={onChange} />}
    </Field>
  );
}
