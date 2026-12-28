import { useState, type FormEvent } from "react";
import * as api from "../../api/bot";
import type { BotStatus } from "../../api/types";
import { Button, Field, Panel } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { useToast } from "../../state/ToastContext";
import { botName } from "./shared";

export const MAX_CHAT = 100;

export function SayPanel({ status }: { status: BotStatus }) {
  const notify = useToast();
  const [text, setText] = useState("");
  const [uid, setUid] = useState("");
  const [busy, setBusy] = useState(false);
  const online = status.bots.filter((b) => b.state === "RUN");
  const gone = uid !== "" && !online.some((b) => String(b.uid) === uid);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      const { sent, failed } = await api.sayWithBots(text, uid ? [Number(uid)] : undefined);
      notify(failed ? "danger" : "ok", failed ? `${sent} 个假人已喊话，${failed} 个失败` : `${sent} 个假人已喊话`);
      setText("");
    } catch (err) {
      notify("danger", errorMessage(err));
    }
    setBusy(false);
  };

  return (
    <Panel title="立即喊话/气泡" description="同一句话会出现在城镇聊天和假人头顶的气泡里。">
      <form className="stack" onSubmit={submit}>
        <Field label="说话的假人" error={gone ? "这个假人已经下线，请重新选择。" : null}>
          {(p) => (
            <select {...p} className="input" value={uid} onChange={(e) => setUid(e.target.value)}>
              <option value="">全部在线假人（{online.length}）</option>
              {gone && <option value={uid}>UID {uid}（已下线）</option>}
              {online.map((b) => (
                <option key={b.uid} value={b.uid}>
                  {botName(b)}
                </option>
              ))}
            </select>
          )}
        </Field>
        <Field label="内容" hint={`${[...text].length} / ${MAX_CHAT}`}>
          {(p) => (
            <textarea
              {...p}
              className="input"
              rows={3}
              maxLength={MAX_CHAT}
              value={text}
              onChange={(e) => setText(e.target.value.replace(/\n/g, " "))}
            />
          )}
        </Field>
        <div className="actions">
          <Button type="submit" variant="primary" busy={busy} disabled={!text.trim() || online.length === 0 || gone}>
            喊话
          </Button>
          {online.length === 0 && <span className="field-hint">还没有在线的假人。</span>}
        </div>
      </form>
    </Panel>
  );
}
