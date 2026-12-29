import { useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import * as api from "../../api/bot";
import type { BotEntry, BotOutfit, BotStatus, ItemCategory } from "../../api/types";
import { ItemPickerModal } from "../../components/gm/ItemSearch";
import { NumberField } from "../../components/gm/controls";
import { CharacterSearch } from "../../components/gm/SearchSelect";
import { Modal } from "../../components/Modal";
import { Button, Field, Notice, Switch } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { useToast } from "../../state/ToastContext";
import { botName } from "./shared";

const MAX_ITEMS = 24;
const MAX_SLOT = 24;

type Part = "equipment" | "avatars" | "pet";
const PARTS: { key: Part; label: string; category: ItemCategory }[] = [
  { key: "equipment", label: "装备", category: "equipment" },
  { key: "avatars", label: "时装", category: "avatar" },
  { key: "pet", label: "宠物", category: "creature" },
];

const partIds = (outfit: BotOutfit, part: Part): number[] =>
  part === "pet" ? (outfit.pet ? [outfit.pet] : []) : outfit[part];

export function EntryModal({
  entry,
  status,
  onSaved,
  onClose,
}: {
  entry: BotEntry | null;
  status: BotStatus;
  onSaved: () => void;
  onClose: () => void;
}) {
  const notify = useToast();
  const [uid, setUid] = useState(entry?.uid ?? 0);
  const [cid, setCid] = useState(entry?.charac_no ?? 0);
  const [slot, setSlot] = useState((entry?.charac_slot ?? 0) + 1);
  const [group, setGroup] = useState(entry?.group ?? "");
  const [enabled, setEnabled] = useState(entry?.enabled ?? true);
  const [outfit, setOutfit] = useState<BotOutfit>(entry?.outfit ?? { equipment: [], avatars: [], pet: 0 });
  const [names, setNames] = useState<Record<number, string>>({});
  const [picking, setPicking] = useState<(typeof PARTS)[number] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const existing = entry ? undefined : status.bots.find((b) => b.uid === uid);
  const relogin =
    entry && entry.state !== "STOP" && (!enabled || cid !== entry.charac_no || slot - 1 !== entry.charac_slot);

  const setPart = (part: Part, ids: number[]) =>
    setOutfit((o) => (part === "pet" ? { ...o, pet: ids[ids.length - 1] ?? 0 } : { ...o, [part]: ids }));

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (picking) return;
    setBusy(true);
    setError(null);
    try {
      const { unverified } = await api.saveBotEntry({
        uid,
        charac_no: entry && cid === entry.charac_no ? undefined : cid,
        charac_slot: slot - 1,
        group: group.trim(),
        enabled,
        outfit,
      });
      notify("ok", unverified ? "已保存，但游戏数据库连接不上，没有核对角色" : "假人已保存");
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
      return;
    }
    onSaved();
    onClose();
  };

  return (
    <>
      <Modal title={entry ? `编辑 ${botName(entry)}` : "添加假人"} onClose={onClose} locked={busy}>
        <form onSubmit={submit}>
          <div className="modal-body">
            {!entry && (
              <CharacterSearch
                onSelect={(c) => {
                  if (c.uid) setUid(c.uid);
                  setCid(c.cid);
                }}
              />
            )}
            <div className="grid-2">
              {entry ? (
                <Field label="账号 UID">{(p) => <input {...p} className="input" value={uid} readOnly />}</Field>
              ) : (
                <NumberField label="账号 UID" value={uid} onChange={setUid} />
              )}
              <NumberField label="角色 CID" value={cid} onChange={setCid} />
              <NumberField
                label="角色位置"
                hint="角色在选择界面里排第几个，从 1 开始。填错会登录成同账号的其他角色。"
                min={1}
                max={MAX_SLOT}
                value={slot}
                onChange={setSlot}
              />
              <Field label="分组" hint="可以按分组批量上下线，可留空。">
                {(p) => (
                  <>
                    <input
                      {...p}
                      className="input"
                      list="bot-groups"
                      maxLength={50}
                      value={group}
                      onChange={(e) => setGroup(e.target.value)}
                    />
                    <datalist id="bot-groups">
                      {status.groups.map((g) => (
                        <option key={g} value={g} />
                      ))}
                    </datalist>
                  </>
                )}
              </Field>
            </div>
            <Switch label="允许上线" hint="停用后不会上线，但仍会被 GM 控制台过滤。" checked={enabled} onChange={setEnabled} />
            {existing && (
              <Notice tone="warn">这个账号已经在名单里（{botName(existing)}），保存会覆盖原来的设置。每个账号只能有一个假人。</Notice>
            )}
            {relogin && <Notice tone="warn">{enabled ? "这个假人会立即下线，再用新的角色登录。" : "这个假人会立即下线。"}</Notice>}
            <fieldset className="bot-outfit">
              <legend>外观模板</legend>
              <p className="field-hint">
                模板目前只保存在 AradGate 中，不会改动角色身上的物品。要让其他玩家看到实际穿戴效果：
                {uid > 0 && cid > 0 ? (
                  <>
                    装备可在{" "}
                    <Link to={`/players/${uid}?cid=${cid}&tab=bag`} onClick={onClose}>
                      玩家工作台 → 背包管理
                    </Link>{" "}
                    写入空槽穿戴；时装与宠物请通过{" "}
                    <Link to={`/players/${uid}?cid=${cid}&tab=mail`} onClick={onClose}>
                      邮件发放
                    </Link>
                    。
                  </>
                ) : (
                  "装备可在玩家工作台的背包管理中写入空槽穿戴，时装与宠物需通过邮件发放。"
                )}
              </p>
              {PARTS.map((part) => {
                const ids = partIds(outfit, part.key);
                return (
                  <div className="bot-part" key={part.key}>
                    <span>{part.label}</span>
                    <ul className="chips">
                      {ids.map((id) => (
                        <li key={id}>
                          {names[id] ?? id}
                          <button
                            type="button"
                            aria-label={`移除 ${names[id] ?? id}`}
                            onClick={() => setPart(part.key, ids.filter((x) => x !== id))}
                          >
                            ×
                          </button>
                        </li>
                      ))}
                    </ul>
                    <Button
                      size="sm"
                      disabled={part.key !== "pet" && ids.length >= MAX_ITEMS}
                      onClick={() => setPicking(part)}
                    >
                      {part.key === "pet" && ids.length ? "更换" : "添加"}
                    </Button>
                  </div>
                );
              })}
            </fieldset>
            {error && <Notice>{error}</Notice>}
          </div>
          <div className="modal-foot">
            <Button onClick={onClose} disabled={busy}>
              取消
            </Button>
            <Button type="submit" variant="primary" busy={busy} disabled={uid <= 0 || cid <= 0}>
              保存
            </Button>
          </div>
        </form>
      </Modal>
      {picking && (
        <ItemPickerModal
          category={picking.category}
          onPick={(item) => {
            setNames((n) => ({ ...n, [item.item_id]: item.name || String(item.item_id) }));
            setPart(picking.key, [...partIds(outfit, picking.key).filter((id) => id !== item.item_id), item.item_id]);
          }}
          onClose={() => setPicking(null)}
        />
      )}
    </>
  );
}
