import type { AuditLog } from "../api/types";
import { Pill } from "./ui";

export function ActorBadge({ log }: { log: AuditLog }) {
  const type = log.actor_type.toLowerCase();
  const kind = type.includes("token") || type.includes("cli") ? "Token" : type === "admin" ? "管理员" : "系统";
  return (
    <span className="actor">
      <Pill tone={kind === "Token" ? "info" : "neutral"}>{kind}</Pill>
      {log.actor_name}
    </span>
  );
}
