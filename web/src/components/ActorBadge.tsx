import type { AuditLog } from "../api/types";
import { Pill, type Tone } from "./ui";

export function ActorBadge({ log }: { log: AuditLog }) {
  const type = log.actor_type.toLowerCase();
  let kind: string;
  let tone: Tone = "neutral";
  if (type.includes("token") || type.includes("cli")) {
    kind = "Token";
    tone = "info";
  } else if (type === "admin") {
    kind = "管理员";
  } else if (type === "player" || type === "gateway") {
    kind = "玩家";
    tone = "ok";
  } else {
    kind = "系统";
  }
  return (
    <span className="actor">
      <Pill tone={tone}>{kind}</Pill>
      {log.actor_name}
    </span>
  );
}
