import { useState } from "react";
import * as api from "../../api/client";
import { ConfirmModal } from "../../components/ConfirmModal";
import { LogViewer } from "../../components/LogViewer";
import { Button, Fact, LoadError, Loading, Notice, PageHeader, Panel, Pill } from "../../components/ui";
import { containerState, databaseState, restartModeText, topologyLabel } from "../../lib/channel";
import { formatRelative, formatTime } from "../../lib/format";
import { useAsync } from "../../lib/useAsync";
import { useAuth } from "../../state/AuthContext";
import { useToast } from "../../state/ToastContext";

export function ChannelPage() {
  const { server } = useAuth();
  const notify = useToast();
  const { data, error, reload } = useAsync(api.getChannelStatus, "", 5_000);
  const [confirming, setConfirming] = useState(false);
  const container = containerState(data);
  const database = databaseState(data);
  const mode = data?.restart_mode ?? server?.restart_mode;

  return (
    <>
      <PageHeader
        title="频道与实时日志"
        description="重启后留意下方日志，确认频道正常启动。"
        actions={
          <Button variant="primary" icon="refresh" onClick={() => setConfirming(true)}>
            重启频道
          </Button>
        }
      />
      {data?.restart_needed && (
        <Notice
          tone="warn"
          action={
            <Button size="sm" variant="primary" icon="refresh" onClick={() => setConfirming(true)}>
              立即重启频道
            </Button>
          }
        >
          现网 PVF 于 {formatTime(data.pvf_deployed_at)} 更新，频道尚未重启。重启后新 PVF 才会生效。
        </Notice>
      )}
      {error && <LoadError message={error} onRetry={reload} />}
      {!data ? (
        !error && <Loading />
      ) : (
        <div className="grid-2">
          <Panel
            title="游戏容器"
            actions={
              <Pill tone={container.tone} dot>
                {container.label}
              </Pill>
            }
          >
            <dl className="facts">
              <Fact label="名称">{data.container.name || "—"}</Fact>
              <Fact label="镜像">{data.container.image || "—"}</Fact>
              <Fact label="启动时间">
                <span title={formatTime(data.container.started_at)}>{formatRelative(data.container.started_at)}</span>
              </Fact>
              {data.container.health && <Fact label="健康检查">{data.container.health}</Fact>}
              <Fact label="重启方式">
                {mode === "exec" ? "容器内执行命令" : mode === "restart" ? "重启整个容器" : (mode ?? "—")}
              </Fact>
            </dl>
            {data.container.error && <Notice>{data.container.error}</Notice>}
          </Panel>
          <Panel
            title="游戏数据库"
            actions={
              <Pill tone={database.tone} dot>
                {database.label}
              </Pill>
            }
          >
            <dl className="facts">
              <Fact label="部署方式">{topologyLabel(data.database.topology)}</Fact>
              <Fact label="响应时间">
                {data.database.latency_ms === undefined ? "—" : `${Math.round(data.database.latency_ms)} 毫秒`}
              </Fact>
            </dl>
            {data.database.error && <Notice>{data.database.error}</Notice>}
          </Panel>
        </div>
      )}
      <LogViewer />
      {confirming && (
        <ConfirmModal
          title="重启游戏频道"
          confirmLabel="重启频道"
          onClose={() => setConfirming(false)}
          onConfirm={async () => {
            await api.restartChannel();
            notify("ok", "已发出重启指令，启动过程见日志");
            reload();
          }}
        >
          <p>所有在线玩家会断开连接，直到频道重新启动完成。</p>
          <p>{restartModeText(mode)}</p>
        </ConfirmModal>
      )}
    </>
  );
}
