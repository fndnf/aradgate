import { useState } from "react";
import * as api from "../../api/bot";
import type { BotStatus } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { LoadError, Loading, PageHeader, Switch } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { ConfigForm } from "./ConfigForm";
import { EnginePanel } from "./EnginePanel";
import { RosterPanel } from "./RosterPanel";
import { SayPanel } from "./SayPanel";
import "./bot.css";

const POLL_MS = 3000;

export function BotPage() {
  const state = useAsync(api.getBotStatus, "", POLL_MS);
  const status = state.data;
  return (
    <>
      <PageHeader
        title="假人系统"
        description="让假人账号登录频道，在城镇里走动和说话。"
        actions={status && <MasterSwitch status={status} onChanged={state.reload} />}
      />
      {state.error && <LoadError message={state.error} onRetry={state.reload} />}
      {status ? (
        <div className="bot-page">
          <div className="launcher">
            <EnginePanel status={status} onChanged={state.reload} />
            <SayPanel status={status} />
          </div>
          <RosterPanel status={status} onChanged={state.reload} />
          <ConfigForm current={status.config} onSaved={state.reload} />
        </div>
      ) : (
        !state.error && <Loading />
      )}
    </>
  );
}

function MasterSwitch({ status, onChanged }: { status: BotStatus; onChanged: () => void }) {
  const notify = useToast();
  const [busy, setBusy] = useState(false);
  const [confirming, setConfirming] = useState(false);

  const apply = async (enabled: boolean) => {
    await api.saveBotConfig({ enabled });
    notify("ok", enabled ? "假人引擎已开启" : "假人引擎已关闭");
    onChanged();
  };
  const toggle = async (enabled: boolean) => {
    if (!enabled && status.bots.some((b) => b.state !== "STOP")) {
      setConfirming(true);
      return;
    }
    setBusy(true);
    try {
      await apply(enabled);
    } catch (err) {
      notify("danger", errorMessage(err));
    }
    setBusy(false);
  };

  return (
    <>
      <Switch label="引擎总开关" checked={status.enabled} disabled={busy} onChange={(on) => void toggle(on)} />
      {confirming && (
        <ConfirmModal
          title="关闭假人引擎"
          confirmLabel="关闭引擎"
          onConfirm={() => apply(false)}
          onClose={() => setConfirming(false)}
        >
          <p>所有假人会按设定速率依次下线，重新开启前无法上线。名单和配置会保留。</p>
        </ConfirmModal>
      )}
    </>
  );
}
