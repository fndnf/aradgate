import { useState, type FormEvent } from "react";
import * as api from "../../api/bot";
import type { BotConfig, BotZone } from "../../api/types";
import { NumberField } from "../../components/gm/controls";
import { Button, Field, Notice, Panel, Pill, Switch } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { useToast } from "../../state/ToastContext";
import { MAX_CHAT } from "./SayPanel";

type Form = Omit<BotConfig, "enabled" | "phrases"> & { phrases: string };

const toForm = ({ enabled: _, phrases, ...rest }: BotConfig): Form => ({ ...rest, phrases: phrases.join("\n") });
const toLines = (text: string) =>
  text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

function problem(f: Form): string | null {
  if (!f.channel_host.trim()) return "请填写频道地址。";
  if (f.walk_interval_min_sec > f.walk_interval_max_sec) return "走动间隔的最小值不能大于最大值。";
  if (f.chat_interval_min_sec > f.chat_interval_max_sec) return "说话间隔的最小值不能大于最大值。";
  const zone = f.zones.findIndex((z) => z.x_min > z.x_max || z.y_min > z.y_max);
  if (zone >= 0) return `第 ${zone + 1} 个活动区域的坐标最小值大于最大值。`;
  const line = toLines(f.phrases).findIndex((l) => [...l].length > MAX_CHAT);
  if (line >= 0) return `第 ${line + 1} 句超过了 ${MAX_CHAT} 个字。`;
  return null;
}

export function ConfigForm({ current, onSaved }: { current: BotConfig; onSaved: () => void }) {
  const notify = useToast();
  const [draft, setDraft] = useState<Form | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const form = draft ?? toForm(current);
  const dirty = draft !== null && JSON.stringify(draft) !== JSON.stringify(toForm(current));
  const invalid = problem(form);
  const set = <K extends keyof Form>(key: K, value: Form[K]) => setDraft((d) => ({ ...(d ?? form), [key]: value }));
  const setZone = (index: number, changes: Partial<BotZone>) =>
    set(
      "zones",
      form.zones.map((z, i) => (i === index ? { ...z, ...changes } : z)),
    );

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (invalid) return;
    setBusy(true);
    setError(null);
    try {
      await api.saveBotConfig({ ...form, channel_host: form.channel_host.trim(), phrases: toLines(form.phrases) });
      notify("ok", "假人配置已保存");
      onSaved();
      setDraft(null);
    } catch (err) {
      setError(errorMessage(err));
    }
    setBusy(false);
  };

  return (
    <form onSubmit={submit}>
      <Panel
        title="引擎配置"
        description="活动区域、走动和说话的修改对在线假人立即生效，频道地址从下次登录开始使用。"
        actions={
          <>
            {dirty && <Pill tone="warn">有未保存的修改</Pill>}
            {dirty && (
              <Button variant="ghost" disabled={busy} onClick={() => setDraft(null)}>
                放弃修改
              </Button>
            )}
            <Button type="submit" busy={busy} disabled={!dirty || invalid !== null}>
              保存配置
            </Button>
          </>
        }
      >
        <div className="stack">
          {(error || (dirty && invalid)) && <Notice>{error || invalid}</Notice>}
          <div className="grid-2">
            <Field label="频道地址" hint="AradGate 服务端能访问到的游戏频道 IP 或域名。">
              {(p) => (
                <input
                  {...p}
                  className="input"
                  required
                  autoComplete="off"
                  value={form.channel_host}
                  onChange={(e) => set("channel_host", e.target.value)}
                />
              )}
            </Field>
            <NumberField
              label="频道端口"
              min={1}
              max={65535}
              value={form.channel_port}
              onChange={(v) => set("channel_port", v)}
            />
            <NumberField
              label="每秒上下线数量"
              hint="上线、重连和下线都按这个速率进行，1 到 50。"
              min={1}
              max={50}
              value={form.ramp_per_sec}
              onChange={(v) => set("ramp_per_sec", v)}
            />
            <NumberField
              label="自动恢复数量"
              hint="重启后自动上线的假人数量，0 表示全部。"
              max={100000}
              value={form.auto_online_count}
              onChange={(v) => set("auto_online_count", v)}
            />
          </div>
          <Switch
            label="重启后自动上线"
            hint="AradGate 重启后等频道就绪，再按速率逐个恢复。引擎总开关需要处于开启状态。"
            checked={form.auto_online_on_restart}
            onChange={(on) => set("auto_online_on_restart", on)}
          />

          <fieldset className="bot-zones">
            <legend>活动区域</legend>
            <p className="field-hint">假人登录时随机进入其中一个区域，并且只在坐标范围内走动。</p>
            {form.zones.map((z, i) => (
              <div className="bot-zone" key={i}>
                <div className="bot-zone-head">
                  <input
                    className="input"
                    aria-label={`第 ${i + 1} 个区域的名称`}
                    placeholder="名称"
                    maxLength={40}
                    value={z.name}
                    onChange={(e) => setZone(i, { name: e.target.value })}
                  />
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={form.zones.length === 1}
                    onClick={() =>
                      set(
                        "zones",
                        form.zones.filter((_, n) => n !== i),
                      )
                    }
                  >
                    删除
                  </Button>
                </div>
                <div className="field-grid">
                  <NumberField label="城镇编号" max={255} value={z.village} onChange={(v) => setZone(i, { village: v })} />
                  <NumberField label="区域编号" max={255} value={z.area} onChange={(v) => setZone(i, { area: v })} />
                  <NumberField label="X 最小" max={65535} value={z.x_min} onChange={(v) => setZone(i, { x_min: v })} />
                  <NumberField label="X 最大" max={65535} value={z.x_max} onChange={(v) => setZone(i, { x_max: v })} />
                  <NumberField label="Y 最小" max={65535} value={z.y_min} onChange={(v) => setZone(i, { y_min: v })} />
                  <NumberField label="Y 最大" max={65535} value={z.y_max} onChange={(v) => setZone(i, { y_max: v })} />
                </div>
              </div>
            ))}
            <div>
              <Button
                size="sm"
                icon="plus"
                disabled={form.zones.length >= 50}
                onClick={() => set("zones", [...form.zones, { ...form.zones[form.zones.length - 1]!, name: "" }])}
              >
                添加区域
              </Button>
            </div>
          </fieldset>

          <div className="grid-2">
            <div className="stack">
              <Switch label="随机走动" checked={form.walk_enabled} onChange={(on) => set("walk_enabled", on)} />
              <div className="field-grid">
                <NumberField
                  label="最短间隔（秒）"
                  min={1}
                  max={86400}
                  value={form.walk_interval_min_sec}
                  onChange={(v) => set("walk_interval_min_sec", v)}
                />
                <NumberField
                  label="最长间隔（秒）"
                  min={1}
                  max={86400}
                  value={form.walk_interval_max_sec}
                  onChange={(v) => set("walk_interval_max_sec", v)}
                />
              </div>
            </div>
            <div className="stack">
              <Switch label="随机说话" checked={form.chat_enabled} onChange={(on) => set("chat_enabled", on)} />
              <div className="field-grid">
                <NumberField
                  label="最短间隔（秒）"
                  min={5}
                  max={86400}
                  value={form.chat_interval_min_sec}
                  onChange={(v) => set("chat_interval_min_sec", v)}
                />
                <NumberField
                  label="最长间隔（秒）"
                  min={5}
                  max={86400}
                  value={form.chat_interval_max_sec}
                  onChange={(v) => set("chat_interval_max_sec", v)}
                />
              </div>
            </div>
          </div>
          <Field label="说话词库" hint={`每行一句，每句最多 ${MAX_CHAT} 个字，共 ${toLines(form.phrases).length} 句。词库为空时假人不会自己说话。`}>
            {(p) => (
              <textarea
                {...p}
                className="input"
                rows={6}
                value={form.phrases}
                onChange={(e) => set("phrases", e.target.value)}
              />
            )}
          </Field>
        </div>
      </Panel>
    </form>
  );
}
