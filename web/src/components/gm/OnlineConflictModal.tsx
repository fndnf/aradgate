import { useCallback, useState, type ReactNode } from "react";
import { onlineConflict, type OnlineConflict } from "../../api/gm";
import { errorMessage } from "../../lib/errors";
import { Modal } from "../Modal";
import { Button, Checkbox, Fact, Notice } from "../ui";

type Write = (force: boolean) => Promise<void>;

export function OnlineConflictModal({
  target,
  conflict,
  write,
  onClose,
}: {
  target: string;
  conflict: OnlineConflict;
  write: Write;
  onClose: () => void;
}) {
  const [accepted, setAccepted] = useState(false);
  const [busy, setBusy] = useState<"retry" | "force" | null>(null);
  const [error, setError] = useState<string | null>(null);

  const attempt = async (force: boolean) => {
    setBusy(force ? "force" : "retry");
    setError(null);
    try {
      await write(force);
    } catch (err) {
      setError(onlineConflict(err) ? "角色仍然在线，没有写入。" : errorMessage(err));
      setBusy(null);
      return;
    }
    onClose();
  };

  return (
    <Modal title="角色在线，已拦截写入" onClose={onClose} locked={busy !== null}>
      <div className="modal-body">
        <dl className="facts">
          <Fact label="角色">{conflict.character || target}</Fact>
          <Fact label="在线频道">{conflict.channel ?? "服务端未提供"}</Fact>
          <Fact label="服务端说明">{conflict.message}</Fact>
        </dl>
        <Notice tone="warn">
          DNF 频道会把在线角色保存在内存里，并定期写回数据库。现在修改，内容很可能在角色下线或换图时被旧数据覆盖，还可能造成物品丢失。
        </Notice>
        <p>建议先让角色下线，再点“已下线，重试”。尚未写入任何内容。</p>
        <Checkbox checked={accepted} disabled={busy !== null} onChange={setAccepted}>
          我已了解回写风险，仍强制写入
          <small>这次操作会在操作日志中标记为强制写入。</small>
        </Checkbox>
        {error && <Notice>{error}</Notice>}
      </div>
      <div className="modal-foot">
        <Button variant="danger" disabled={!accepted || busy !== null} busy={busy === "force"} onClick={() => void attempt(true)}>
          强制写入
        </Button>
        <Button disabled={busy !== null} busy={busy === "retry"} onClick={() => void attempt(false)}>
          已下线，重试
        </Button>
        <Button variant="primary" data-autofocus disabled={busy !== null} onClick={onClose}>
          取消
        </Button>
      </div>
    </Modal>
  );
}

export function useOnlineGuard(): { run: (target: string, write: Write) => Promise<void>; modal: ReactNode } {
  const [blocked, setBlocked] = useState<{ target: string; conflict: OnlineConflict; write: Write } | null>(null);
  const run = useCallback(async (target: string, write: Write) => {
    try {
      await write(false);
    } catch (err) {
      const conflict = onlineConflict(err);
      if (!conflict) throw err;
      setBlocked({ target, conflict, write });
    }
  }, []);
  return { run, modal: blocked && <OnlineConflictModal {...blocked} onClose={() => setBlocked(null)} /> };
}
