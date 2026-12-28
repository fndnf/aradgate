import type { ChannelStatus } from "../api/types";
import type { Tone } from "../components/ui";

const STATES: Record<string, { label: string; tone: Tone }> = {
  running: { label: "运行中", tone: "ok" },
  restarting: { label: "重启中", tone: "warn" },
  paused: { label: "已暂停", tone: "warn" },
  created: { label: "未启动", tone: "warn" },
  exited: { label: "已停止", tone: "danger" },
  dead: { label: "异常终止", tone: "danger" },
};

export function containerState(status: ChannelStatus | undefined): { label: string; tone: Tone } {
  const state = status?.container.state;
  if (!state) return { label: "未知", tone: "neutral" };
  return STATES[state] ?? { label: state, tone: "neutral" };
}

export function databaseState(status: ChannelStatus | undefined): { label: string; tone: Tone } {
  const connected = status?.database.connected;
  if (connected === undefined) return { label: "未知", tone: "neutral" };
  return connected ? { label: "已连接", tone: "ok" } : { label: "连接失败", tone: "danger" };
}

export function topologyLabel(topology: string | undefined): string {
  if (!topology) return "未上报";
  const t = topology.toLowerCase();
  if (/same|embedded|internal|integrated|all.?in.?one/.test(t)) return "与游戏同容器";
  if (/external|separate|split/.test(t)) return "外部独立数据库";
  return topology;
}

export function restartModeText(mode: string | undefined): string {
  if (mode === "exec") return "会在容器内执行频道重启命令，容器本身和同容器的 MySQL 保持运行。";
  if (mode === "restart") return "会重启整个游戏容器。如果 MySQL 也在这个容器里，会一起中断。";
  return "会按服务端配置的方式重启游戏频道。";
}
