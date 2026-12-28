import { useState } from "react";
import type { MailAttachment } from "../../api/types";
import { AMPLIFY_OPTIONS, ATTACHMENT_KINDS, categoryForKind, formatCount } from "../../lib/gm";
import { Button, Checkbox, Empty, Field } from "../ui";
import { NumberField } from "./controls";
import { attachmentFromItem, newAttachment, type DraftAttachment } from "./GmContext";
import { ItemPickerModal } from "./ItemSearch";

function traits(a: DraftAttachment) {
  const basic = a.kind === "basic";
  return {
    item: a.kind !== "gold_only",
    stack: basic && a.category !== "equipment",
    gear: basic && a.category !== "stackable",
    seal: basic,
    gold: basic || a.kind === "gold_only",
  };
}

export function toWire(a: DraftAttachment): MailAttachment {
  const t = traits(a);
  return {
    kind: a.kind,
    item_id: t.item ? a.item_id : 0,
    count: t.stack ? a.count : 1,
    ...(t.gear && {
      upgrade: a.upgrade,
      amplify_option: a.amplify_option,
      amplify_value: a.amplify_option > 0 ? a.amplify_value : 0,
      seperate_upgrade: a.seperate_upgrade,
      grade: a.grade,
      enchant_card_id: a.enchant_card_id,
    }),
    ...(t.seal && { seal_flag: a.seal_flag }),
    ...(t.gold && { gold: a.gold }),
  };
}

export function attachmentProblem(a: DraftAttachment): string | null {
  const t = traits(a);
  if (t.item && a.item_id <= 0) return "还没有选择物品";
  if (!t.item && a.gold <= 0) return "金币数量要大于 0";
  if (t.gear && a.amplify_option > 0 && a.amplify_value <= 0) return "选择了红字属性，请填写红字数值";
  return null;
}

export function describeAttachment(a: DraftAttachment): string {
  const w = toWire(a);
  const parts = [
    a.kind === "gold_only"
      ? ""
      : `${a.name || `代码 ${a.item_id}`}${w.upgrade ? ` +${w.upgrade}` : ""}${(w.count ?? 1) > 1 ? ` × ${formatCount(w.count)}` : ""}`,
    w.amplify_option ? `红字${AMPLIFY_OPTIONS[w.amplify_option]} +${w.amplify_value}` : "",
    w.seperate_upgrade ? `锻造 +${w.seperate_upgrade}` : "",
    w.gold ? `金币 ${formatCount(w.gold)}` : "",
  ];
  return parts.filter(Boolean).join("，");
}

export function AttachmentBuilder({
  value,
  onChange,
}: {
  value: DraftAttachment[];
  onChange: (next: DraftAttachment[]) => void;
}) {
  const [picking, setPicking] = useState<string | null>(null);
  const pickTarget = value.find((a) => a.key === picking);
  const update = (key: string, next: Partial<DraftAttachment>) =>
    onChange(value.map((a) => (a.key === key ? { ...a, ...next } : a)));

  return (
    <div className="attachments">
      {value.length === 0 && <Empty title="还没有附件">搜索物品添加，或直接填写物品代码。</Empty>}
      {value.map((a, i) => (
        <AttachmentCard
          key={a.key}
          index={i}
          value={a}
          onChange={(next) => update(a.key, next)}
          onSearch={() => setPicking(a.key)}
          onDuplicate={() => onChange([...value.slice(0, i + 1), newAttachment(a), ...value.slice(i + 1)])}
          onRemove={() => onChange(value.filter((x) => x.key !== a.key))}
        />
      ))}
      <div className="actions">
        <Button icon="search" onClick={() => setPicking("")}>
          搜索添加物品
        </Button>
        <Button icon="plus" onClick={() => onChange([...value, newAttachment()])}>
          手动填写代码
        </Button>
        <Button icon="coins" onClick={() => onChange([...value, newAttachment({ kind: "gold_only" })])}>
          添加金币
        </Button>
      </div>
      {picking !== null && (
        <ItemPickerModal
          category={pickTarget && categoryForKind(pickTarget.kind)}
          onClose={() => setPicking(null)}
          onPick={(item) => {
            const picked = attachmentFromItem(item);
            if (!pickTarget) onChange([...value, picked]);
            else update(pickTarget.key, { item_id: picked.item_id, name: picked.name, category: picked.category, kind: picked.kind });
          }}
        />
      )}
    </div>
  );
}

function AttachmentCard({
  index,
  value: a,
  onChange,
  onSearch,
  onDuplicate,
  onRemove,
}: {
  index: number;
  value: DraftAttachment;
  onChange: (next: Partial<DraftAttachment>) => void;
  onSearch: () => void;
  onDuplicate: () => void;
  onRemove: () => void;
}) {
  const t = traits(a);
  const problem = attachmentProblem(a);
  return (
    <fieldset className="attachment">
      <legend className="visually-hidden">附件 {index + 1}</legend>
      <div className="attachment-head">
        <b>
          {index + 1}. {a.kind === "gold_only" ? "金币" : a.name || (a.item_id > 0 ? `物品 ${a.item_id}` : "未选择物品")}
        </b>
        <div className="row-actions">
          <Button size="sm" variant="ghost" onClick={onDuplicate}>
            复制一份
          </Button>
          <Button size="sm" variant="ghost" onClick={onRemove}>
            移除
          </Button>
        </div>
      </div>
      <div className="field-grid">
        <Field label="类型">
          {(p) => (
            <select
              {...p}
              className="input"
              value={a.kind}
              onChange={(e) =>
                onChange({ kind: e.target.value as DraftAttachment["kind"], item_id: 0, name: "", category: "" })
              }
            >
              {ATTACHMENT_KINDS.map((k) => (
                <option key={k.value} value={k.value}>
                  {k.label}
                </option>
              ))}
            </select>
          )}
        </Field>
        {t.item && (
          <div className="code-field">
            <NumberField
              label="物品代码"
              value={a.item_id}
              onChange={(item_id) => item_id !== a.item_id && onChange({ item_id, name: "", category: "" })}
            />
            <Button icon="search" aria-label="搜索物品" onClick={onSearch} />
          </div>
        )}
        {t.stack && <NumberField label="数量" min={1} value={a.count} onChange={(count) => onChange({ count })} />}
        {t.gear && (
          <>
            <NumberField label="强化等级" max={255} value={a.upgrade} onChange={(upgrade) => onChange({ upgrade })} />
            <Field label="红字属性">
              {(p) => (
                <select
                  {...p}
                  className="input"
                  value={a.amplify_option}
                  onChange={(e) => onChange({ amplify_option: Number(e.target.value) })}
                >
                  {AMPLIFY_OPTIONS.map((name, i) => (
                    <option key={name} value={i}>
                      {name}
                    </option>
                  ))}
                </select>
              )}
            </Field>
            {a.amplify_option > 0 && (
              <NumberField
                label="红字数值"
                max={65535}
                value={a.amplify_value}
                onChange={(amplify_value) => onChange({ amplify_value })}
              />
            )}
            <NumberField
              label="锻造等级"
              max={255}
              value={a.seperate_upgrade}
              onChange={(seperate_upgrade) => onChange({ seperate_upgrade })}
            />
            <NumberField label="品级值" value={a.grade} onChange={(grade) => onChange({ grade })} />
            <NumberField
              label="附魔卡片代码"
              value={a.enchant_card_id}
              onChange={(enchant_card_id) => onChange({ enchant_card_id })}
            />
          </>
        )}
        {t.gold && <NumberField label={t.item ? "附带金币" : "金币"} value={a.gold} onChange={(gold) => onChange({ gold })} />}
      </div>
      {t.seal && (
        <Checkbox checked={a.seal_flag} onChange={(seal_flag) => onChange({ seal_flag })}>
          封装
        </Checkbox>
      )}
      {problem && <p className="field-hint">{problem}</p>}
    </fieldset>
  );
}
