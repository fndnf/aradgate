import { useState, type FormEvent } from "react";
import { useSearchParams } from "react-router-dom";
import { gatewayCharacters, gatewayRedeemCdk, getGatewayServerName } from "../api/gateway";
import { outcomeUnknown } from "../api/gm";
import { ApiError } from "../api/http";
import type { GatewayPlayer, GatewayRedeemResult } from "../api/types";
import { AuthFrame } from "../components/AuthFrame";
import { Button, Field, Notice, Pill } from "../components/ui";
import { errorMessage } from "../lib/errors";
import { formatCount, jobLabel } from "../lib/gm";
import { useAsync } from "../lib/useAsync";

const REASONS: [code: RegExp, text: string][] = [
  [/CREDENTIAL|PASSWORD/, "账号或密码不正确。"],
  [/BANNED/, "这个账号已被封禁，无法兑换。"],
  [/EXPIRED/, "这个兑换码已经过期。"],
  [/REVOKED|DISABLED|INACTIVE/, "这个兑换码已经停用。"],
  [/EXHAUST|TOTAL|SOLD_OUT/, "这个兑换码已经被领完了。"],
  [/ALREADY|REDEEMED|USED|ACCOUNT_LIMIT|PER_ACCOUNT/, "这个兑换码已经使用过，或你的账号已达到兑换次数上限。"],
  [/CHARAC/, "这份礼包需要发到角色邮箱，请选择一个角色。没有角色时，请先进游戏创建。"],
  [/(CODE|CDK).*(INVALID|NOT_FOUND)|INVALID_(CODE|CDK)/, "兑换码不正确，请检查后重新输入。"],
];

function playerError(err: unknown): string {
  if (!(err instanceof ApiError) || err.status === 0) return errorMessage(err);
  if (err.status === 429) {
    const wait = err.retryAfterSeconds;
    return `尝试次数过多，请${wait ? ` ${Math.ceil(wait / 60)} 分钟后` : "稍后"}再试。`;
  }
  if (err.status === 401) return "账号或密码不正确。";
  const known = REASONS.find(([code]) => code.test(err.code.toUpperCase()));
  if (known) return known[1];
  if (err.status === 403) return "这个账号暂时无法使用兑换功能。";
  if (!err.code.startsWith("HTTP_") && /[\u4e00-\u9fff]/.test(err.message)) return err.message;
  if (err.status === 400) return "兑换码无效或已过期。如果礼包包含物品或金币，还需要选择角色。";
  if (err.status === 404) return "兑换码不正确，请检查后重新输入。";
  if (err.status === 409) return "这个兑换码已经使用过，或已经被领完了。";
  return "服务暂时不可用，请稍后再试。";
}

export function RedeemPage() {
  const [params] = useSearchParams();
  const initialCode = (params.get("code") ?? "").replace(/\s/g, "").toUpperCase();
  const server = useAsync(getGatewayServerName);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [player, setPlayer] = useState<GatewayPlayer | null>(null);

  return (
    <AuthFrame
      brand={server.data || "AradGate"}
      kicker="REDEEM · 礼包兑换"
      title="礼包兑换"
      description={player ? "选择领取角色，确认兑换码后奖励将直接发放到游戏内。" : "先用游戏账号验证身份，再领取专属礼包。"}
    >
      {!player && initialCode && (
        <div className="redeem-prefill">
          <Pill tone="gold" dot>
            已预填兑换码
          </Pill>
          <code className="mono">{initialCode}</code>
        </div>
      )}
      {player ? (
        <RedeemForm
          player={player}
          password={password}
          initialCode={initialCode}
          onSwitch={() => {
            setPlayer(null);
            setPassword("");
          }}
        />
      ) : (
        <AccountForm
          username={username}
          password={password}
          onUsername={setUsername}
          onPassword={setPassword}
          onFound={setPlayer}
        />
      )}
    </AuthFrame>
  );
}

function AccountForm({
  username,
  password,
  onUsername,
  onPassword,
  onFound,
}: {
  username: string;
  password: string;
  onUsername: (next: string) => void;
  onPassword: (next: string) => void;
  onFound: (player: GatewayPlayer) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      onFound(await gatewayCharacters(username.trim(), password));
    } catch (err) {
      setError(playerError(err));
      setBusy(false);
    }
  };

  return (
    <form className="stack" onSubmit={submit}>
      <Field label="游戏账号">
        {(p) => (
          <input
            {...p}
            className="input"
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            required
            value={username}
            onChange={(e) => onUsername(e.target.value)}
          />
        )}
      </Field>
      <Field label="密码">
        {(p) => (
          <input
            {...p}
            className="input"
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => onPassword(e.target.value)}
          />
        )}
      </Field>
      {error && <Notice>{error}</Notice>}
      <Button type="submit" variant="primary" busy={busy} disabled={!username.trim() || !password}>
        查询角色
      </Button>
    </form>
  );
}

function RedeemForm({
  player,
  password,
  initialCode,
  onSwitch,
}: {
  player: GatewayPlayer;
  password: string;
  initialCode: string;
  onSwitch: () => void;
}) {
  const { characters } = player;
  const [cid, setCid] = useState(characters[0] ? String(characters[0].cid) : "");
  const [code, setCode] = useState(initialCode);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<GatewayRedeemResult | null>(null);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !code) return;
    setBusy(true);
    setError(null);
    setResult(null);
    try {
      setResult(
        await gatewayRedeemCdk({
          username: player.username,
          password,
          code,
          ...(cid && { charac_no: Number(cid) }),
        }),
      );
      setCode("");
    } catch (err) {
      setError(
        outcomeUnknown(err)
          ? "没有收到兑换结果，礼包可能已经发放。请先进游戏查看邮箱和点券，不要直接重试。"
          : playerError(err),
      );
    }
    setBusy(false);
  };

  return (
    <form className="stack" onSubmit={submit}>
      <div className="picked">
        <div>
          <b>{player.username}</b>
          {player.uid !== undefined && <small className="dim">UID {player.uid}</small>}
        </div>
        <Button size="sm" variant="ghost" disabled={busy} onClick={onSwitch}>
          换个账号
        </Button>
      </div>
      <Field
        label="领取角色"
        hint={
          characters.length === 0
            ? "这个账号还没有角色。包含物品或金币的礼包，需要先进游戏创建角色再兑换。"
            : "物品和金币会发到这个角色的邮箱。"
        }
      >
        {(p) => (
          <select {...p} className="input" value={cid} disabled={busy} onChange={(e) => setCid(e.target.value)}>
            {characters.map((c) => (
              <option key={c.cid} value={c.cid}>
                {c.name || `角色 ${c.cid}`} (Lv.{c.level ?? "?"} {jobLabel(c)})
              </option>
            ))}
            {characters.length === 0 && <option value="">仅领取点券/代币（无需角色）</option>}
          </select>
        )}
      </Field>
      <Field label="兑换码">
        {(p) => (
          <input
            {...p}
            className="input redeem-code"
            autoComplete="off"
            autoCapitalize="characters"
            autoCorrect="off"
            spellCheck={false}
            enterKeyHint="go"
            autoFocus
            required
            maxLength={64}
            readOnly={busy}
            value={code}
            onChange={(e) => setCode(e.target.value.replace(/\s/g, "").toUpperCase())}
          />
        )}
      </Field>
      {error && <Notice>{error}</Notice>}
      <div aria-live="polite">{result && <RedeemSuccess result={result} />}</div>
      <Button type="submit" variant="primary" busy={busy} disabled={!code}>
        立即兑换
      </Button>
    </form>
  );
}

function RedeemSuccess({ result: r }: { result: GatewayRedeemResult }) {
  const rewards = [
    r.item_count > 0 ? { label: "物品", value: `${formatCount(r.item_count)} 件`, hint: "角色邮箱" } : null,
    r.gold > 0 ? { label: "金币", value: formatCount(r.gold), hint: "角色邮箱" } : null,
    r.cera > 0 ? { label: "点券", value: formatCount(r.cera), hint: "已到账" } : null,
    r.cera_point > 0 ? { label: "代币", value: formatCount(r.cera_point), hint: "已到账" } : null,
  ].filter(Boolean) as { label: string; value: string; hint: string }[];

  return (
    <div className="redeem-reward-card" role="status">
      <div className="redeem-reward-head">
        <Pill tone="gold" dot>
          兑换成功
        </Pill>
        {r.batch_name && <b>{r.batch_name}</b>}
      </div>
      {rewards.length > 0 ? (
        <dl className="redeem-reward-grid">
          {rewards.map((rw) => (
            <div key={rw.label}>
              <dt>
                {rw.label} <small className="dim">· {rw.hint}</small>
              </dt>
              <dd>{rw.value}</dd>
            </div>
          ))}
        </dl>
      ) : (
        <p className="dim">奖励已发放到账，请进入游戏查收。</p>
      )}
    </div>
  );
}
