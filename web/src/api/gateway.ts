import { toCharacter } from "./gm";
import { requestJson } from "./http";
import { first, list, num, obj, optStr, str } from "./mapping";
import type { GatewayPlayer, GatewayRedeemRequest, GatewayRedeemResult } from "./types";

export async function getGatewayServerName(signal?: AbortSignal): Promise<string> {
  return str(obj(await requestJson("/gateway/config", { signal, anonymous: true })), "server_name");
}

export async function gatewayCharacters(username: string, password: string): Promise<GatewayPlayer> {
  const raw = await requestJson("/gateway/characters", {
    method: "POST",
    json: { username, password },
    anonymous: true,
  });
  const o = obj(raw);
  return {
    uid: num(o, "uid"),
    username: str(o, "username") || username,
    characters: list(first(o, "characters", "items") ?? [])
      .map(toCharacter)
      .filter((c) => c.cid > 0),
  };
}

export async function gatewayRedeemCdk(body: GatewayRedeemRequest): Promise<GatewayRedeemResult> {
  const o = obj(await requestJson("/gateway/cdk/redeem", { method: "POST", json: body, anonymous: true }));
  const reward = { ...o, ...obj(first(o, "reward", "rewards")), ...obj(first(o, "delivered", "result")) };
  const items = first(reward, "items", "attachments");
  return {
    batch_name: optStr(o, "batch_name", "name") ?? optStr(obj(o.batch), "name"),
    item_count:
      num(reward, "item_count", "items_count", "items_delivered", "mail_count", "mails_sent", "items") ??
      (Array.isArray(items) ? items.length : 0),
    gold: num(reward, "gold") ?? 0,
    cera: num(reward, "cera") ?? 0,
    cera_point: num(reward, "cera_point") ?? 0,
  };
}
