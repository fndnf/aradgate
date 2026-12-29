import { Link } from "react-router-dom";
import * as api from "../api/client";
import { ActorBadge } from "../components/ActorBadge";
import { Icon } from "../components/Icon";
import { Empty, Fact, Hash, LoadError, Loading, PageHeader, Panel, Pill } from "../components/ui";
import { auditActionLabel, auditTargetLink } from "../lib/audit";
import { containerState, databaseState, topologyLabel } from "../lib/channel";
import { formatBytes, formatRelative, formatTime } from "../lib/format";
import { useAsync, type AsyncState } from "../lib/useAsync";
import { useAuth } from "../state/AuthContext";

type StageState = "done" | "attention" | "unknown";

export function DashboardPage() {
  const { server } = useAuth();
  const rsa = useAsync(api.getRsa);
  const pvf = useAsync(api.listPvfVersions);
  const channel = useAsync(api.getChannelStatus, "", 15_000);
  const launcher = useAsync(api.getLauncherConfig);
  const logs = useAsync((signal) => api.listAuditLogs({ page: 1, page_size: 8 }, signal));

  const live = pvf.data?.versions.find((v) => v.is_live);
  const container = containerState(channel.data);
  const database = databaseState(channel.data);

  return (
    <>
      <PageHeader title="值班台" description="玩家能进游戏，需要下面四个环节都就绪。" />

      <ol className="chain" aria-label="开服链路">
        <Stage
          title="登录密钥"
          to="/ops/launcher#rsa"
          source={rsa}
          state={(d) => (d.configured ? "done" : "attention")}
          value={(d) => (d.configured ? "已就绪" : "未生成")}
          detail={(d) => (d.configured ? "公钥会随登录器一起打包" : "没有密钥，玩家无法登录")}
        />
        <Stage
          title="现网 PVF"
          to="/ops/pvf"
          source={pvf}
          state={(d) => (d.live_sha256 ? "done" : "attention")}
          value={(d) => (live ? live.note || live.filename : d.live_sha256 ? "未归档的版本" : "未部署")}
          detail={(d) =>
            live
              ? `${formatBytes(live.size)}，${formatRelative(live.created_at)}归档`
              : d.live_sha256
                ? "服务器上的 PVF 不在版本列表里"
                : "上传一个版本并部署"
          }
        />
        <Stage
          title="游戏频道"
          to="/ops/channel"
          source={channel}
          state={(d) =>
            d.container.state === "running" && d.database.connected !== false && !d.restart_needed
              ? "done"
              : "attention"
          }
          value={(d) => (d.restart_needed ? "待重启生效" : container.label)}
          detail={(d) =>
            d.database.connected === false
              ? "数据库连接失败"
              : d.restart_needed
                ? `PVF ${formatRelative(d.pvf_deployed_at)}已部署，重启频道后生效`
                : d.container.started_at
                  ? `${formatRelative(d.container.started_at)}启动`
                  : d.container.name || "容器信息未上报"
          }
        />
        <Stage
          title="玩家登录器"
          to="/ops/launcher"
          source={launcher}
          state={(d) => (d.server_name && d.gateway_url && !d.rebuild_recommended ? "done" : "attention")}
          value={(d) =>
            d.rebuild_recommended
              ? "建议重新打包"
              : d.server_name && d.gateway_url
                ? d.server_name
                : "待配置"
          }
          detail={(d) =>
            d.rebuild_recommended
              ? d.rebuild_reasons?.join("、") || "配置或密钥已变化，请重新生成登录器"
              : d.gateway_url || "填写服务器名称和网关地址"
          }
        />
      </ol>

      <div className="dash-grid">
        <Panel title="最近操作" flush actions={<Link to="/logs">全部日志</Link>}>
          {logs.error && !logs.data ? (
            <div className="pad">
              <LoadError message={logs.error} onRetry={logs.reload} />
            </div>
          ) : !logs.data ? (
            <Loading />
          ) : logs.data.items.length === 0 ? (
            <Empty title="还没有操作记录">部署、重启和密钥变更都会记录在这里。</Empty>
          ) : (
            <ul className="activity">
              {logs.data.items.map((log, i) => {
                const targetTo = auditTargetLink(log.target);
                return (
                  <li key={log.id || i}>
                    <span className={log.ok ? "dot dot-ok" : "dot dot-danger"} aria-label={log.ok ? "成功" : "失败"} role="img" />
                    <div>
                      <b title={log.action}>{auditActionLabel(log.module, log.action)}</b>
                      {log.target && (
                        <span className="dim">
                          {" "}
                          {targetTo ? <Link to={targetTo}>{log.target}</Link> : log.target}
                        </span>
                      )}
                      <div className="activity-meta">
                        <ActorBadge log={log} />
                      </div>
                    </div>
                    <time title={formatTime(log.created_at)}>{formatRelative(log.created_at)}</time>
                  </li>
                );
              })}
            </ul>
          )}
        </Panel>

        <Panel title="运行环境">
          <dl className="facts">
            <Fact label="AradGate 版本">{server?.version || "—"}</Fact>
            <Fact label="游戏容器">
              <Pill tone={container.tone} dot>
                {container.label}
              </Pill>
            </Fact>
            <Fact label="容器名称">{channel.data?.container.name || "—"}</Fact>
            <Fact label="数据库">
              <Pill tone={database.tone} dot>
                {database.label}
              </Pill>
            </Fact>
            <Fact label="数据库部署">{topologyLabel(channel.data?.database.topology)}</Fact>
            <Fact label="公钥指纹">
              <Hash value={rsa.data?.fingerprint ?? ""} length={18} />
            </Fact>
          </dl>
        </Panel>
      </div>
    </>
  );
}

function Stage<T>({
  title,
  to,
  source,
  state,
  value,
  detail,
}: {
  title: string;
  to: string;
  source: AsyncState<T>;
  state: (data: T) => StageState;
  value: (data: T) => string;
  detail: (data: T) => string;
}) {
  const { data, error } = source;
  const current: StageState = data && !error ? state(data) : "unknown";
  const labels: Record<StageState, string> = {
    done: "就绪",
    attention: "需要处理",
    unknown: error ? "读取失败" : "读取中",
  };
  return (
    <li className={`stage stage-${current}`}>
      <Link to={to}>
        <span className="stage-mark" aria-hidden="true">
          {current === "done" ? <Icon name="check" /> : current === "attention" ? <Icon name="alert" /> : null}
        </span>
        <span className="stage-title">{title}</span>
        <strong>{data ? value(data) : error ? "读取失败" : "…"}</strong>
        <span className="stage-detail">{error ?? (data ? detail(data) : "")}</span>
        <span className="visually-hidden">{labels[current]}</span>
      </Link>
    </li>
  );
}
