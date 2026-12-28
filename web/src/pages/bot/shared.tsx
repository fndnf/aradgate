import { explainBotError } from "../../api/bot";
import type { BotEntry, BotState } from "../../api/types";
import { Pill, type Tone } from "../../components/ui";
import { formatRelative } from "../../lib/format";

export const botName = (b: Pick<BotEntry, "charac_name" | "charac_no">) => b.charac_name || `CID ${b.charac_no}`;

const STATES: Record<BotState, { label: string; tone: Tone }> = {
  STOP: { label: "离线", tone: "neutral" },
  INIT: { label: "排队中", tone: "info" },
  LOGIN: { label: "登录中", tone: "info" },
  RUN: { label: "在线", tone: "ok" },
  CLEAN: { label: "清理中", tone: "neutral" },
  WRONG: { label: "异常", tone: "danger" },
};

export function StatePill({ bot }: { bot: BotEntry }) {
  if (bot.stopping) return <Pill>等待下线</Pill>;
  const { label, tone } = STATES[bot.state];
  return (
    <Pill tone={tone} dot={bot.state !== "STOP"}>
      {label}
    </Pill>
  );
}

export function StateDetail({ bot }: { bot: BotEntry }) {
  if (bot.last_error && bot.state !== "RUN") {
    return (
      <small className="bot-detail" title={bot.last_error}>
        {explainBotError(bot.last_error)}
        {bot.state === "WRONG" &&
          (bot.retry_at ? `已失败 ${bot.attempts} 次，将自动重试。` : "不会自动重试，处理后请重新上线。")}
      </small>
    );
  }
  if (bot.state === "RUN" && bot.position) {
    const { village, area, x, y } = bot.position;
    return (
      <small className="bot-detail">
        城镇 {village} 区域 {area}（{x}, {y}），{formatRelative(bot.online_since)}上线
      </small>
    );
  }
  return null;
}
