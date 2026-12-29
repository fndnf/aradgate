import { useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import * as gm from "../../api/gm";
import {
  BAG_CONTAINERS,
  type BagContainer,
  type BagImportPreview,
  type BagSlotItem,
  type GmItem,
} from "../../api/types";
import { ConfirmModal } from "../ConfirmModal";
import { Button, Checkbox, Empty, Fact, Field, Hash, Notice, Panel } from "../ui";
import { downloadBlob } from "../../lib/browser";
import { errorMessage } from "../../lib/errors";
import { formatBytes } from "../../lib/format";
import { AMPLIFY_OPTIONS, CONTAINER_LABELS, formatCount } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { AsyncBody, NumberField, Segmented } from "./controls";
import { characterName, type CharacterRef } from "./GmContext";
import { ItemBadge } from "./ItemBadge";
import { ItemPickerModal } from "./ItemSearch";
import { useOnlineGuard } from "./OnlineConflictModal";

const RELATIONAL: BagContainer[] = ["creatures", "avatars"];
const MAX_IMPORT_BYTES = 1024 * 1024;
const EQUIPMENT_TYPE = 1;

const slotName = (i: BagSlotItem) => i.item_name || `未收录物品 ${i.item_id}`;

function itemTypeForCategory(category?: string): number | undefined {
  if (category === "equipment") return 1;
  if (category === "stackable") return 2;
  if (category === "creature_equip") return 8;
  return undefined;
}

export function BagWorkspace({
  character,
  onOpenMail,
}: {
  character: CharacterRef;
  onOpenMail?: () => void;
}) {
  const notify = useToast();
  const guard = useOnlineGuard();
  const [container, setContainer] = useState<BagContainer>("equip");
  const [filter, setFilter] = useState("");
  const [editing, setEditing] = useState<BagSlotItem | null>(null);
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<BagSlotItem | null>(null);
  const [exporting, setExporting] = useState<"one" | "all" | null>(null);
  const name = characterName(character);
  const label = CONTAINER_LABELS[container];
  const relational = RELATIONAL.includes(container);

  const state = useAsync(
    async (signal) => ({ container, ...(await gm.getBag(character.cid, container, signal)) }),
    container,
  );
  const bag = state.data?.container === container ? state.data : undefined;
  const items = useMemo(() => {
    const q = filter.trim().toLowerCase();
    const all = bag?.items ?? [];
    return q ? all.filter((i) => slotName(i).toLowerCase().includes(q) || String(i.item_id) === q) : all;
  }, [bag, filter]);

  const emptySlots = useMemo(() => {
    if (relational || !bag?.capacity) return [];
    const used = new Set(bag.items.map((i) => i.slot));
    const free: number[] = [];
    for (let s = 0; s < bag.capacity; s++) {
      if (!used.has(s)) free.push(s);
    }
    return free;
  }, [bag, relational]);

  const save = (item: BagSlotItem, done: string) => {
    const at = container;
    return guard.run(name, async (force) => {
      await gm.updateBag(character.cid, at, { items: [item], force_online: force });
      notify("ok", done);
      state.reload();
    });
  };

  const runExport = async (which: "one" | "all") => {
    setExporting(which);
    try {
      const file = await gm.exportBag(character.cid, which === "all" ? "all" : container);
      downloadBlob(file.blob, file.filename);
    } catch (err) {
      notify("danger", `导出失败：${errorMessage(err)}`);
    }
    setExporting(null);
  };

  const mailUrl = character.uid ? `/players/${character.uid}?cid=${character.cid}&tab=mail` : "/mail";

  return (
    <>
      <Segmented
        label="容器"
        options={BAG_CONTAINERS.map((c) => ({ value: c, label: CONTAINER_LABELS[c] }))}
        value={container}
        onChange={setContainer}
      />
      {relational && (
        <Notice
          tone="info"
          action={
            onOpenMail ? (
              <Button size="sm" onClick={onOpenMail}>
                去发邮件发放
              </Button>
            ) : (
              <Link className="btn btn-secondary btn-sm" to={mailUrl}>
                去发邮件发放
              </Link>
            )
          }
        >
          {label}使用独立关系表存储，支持编辑或删除已有条目；新增{label}请通过系统邮件发放给角色。
        </Notice>
      )}
      <Panel
        title={label}
        description={
          container === "account_cargo"
            ? "账号金库由同一账号下的所有角色共用。"
            : !relational && bag?.capacity !== undefined
              ? `已用 ${bag.items.length} / ${bag.capacity} 格，空槽 ${emptySlots.length} 个`
              : undefined
        }
        actions={
          <>
            {!relational && (
              <Button
                size="sm"
                variant="primary"
                icon="plus"
                disabled={!bag || emptySlots.length === 0}
                title={emptySlots.length === 0 ? "当前容器已满，没有空槽位" : undefined}
                onClick={() => setAdding(true)}
              >
                添加物品
              </Button>
            )}
            <Button size="sm" icon="refresh" busy={state.loading && !!bag} onClick={state.reload}>
              刷新
            </Button>
            <Button size="sm" icon="download" busy={exporting === "one"} disabled={exporting !== null} onClick={() => void runExport("one")}>
              导出{label}
            </Button>
            <Button size="sm" icon="download" busy={exporting === "all"} disabled={exporting !== null} onClick={() => void runExport("all")}>
              导出全部
            </Button>
            <ImportButton character={character} guard={guard} onDone={state.reload} />
          </>
        }
        flush
      >
        <AsyncBody state={{ ...state, data: bag, loading: state.loading || (!bag && !state.error) }}>
          {(data) =>
            data.items.length === 0 ? (
              <Empty title={`${label}是空的`}>
                {!relational && emptySlots.length > 0 ? (
                  <Button size="sm" variant="primary" icon="plus" onClick={() => setAdding(true)}>
                    向空槽添加物品
                  </Button>
                ) : null}
              </Empty>
            ) : (
              <>
                <div className="log-tools">
                  <input
                    className="input"
                    type="search"
                    aria-label="筛选物品"
                    placeholder="按名称或代码筛选"
                    data-gm-search
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                  />
                  <span className="log-tools-end dim">
                    {filter.trim() ? `${items.length} / ` : ""}
                    {data.items.length} 件物品
                    {data.capacity !== undefined && `，共 ${data.capacity} 格`}
                  </span>
                </div>
                {items.length === 0 ? (
                  <Empty title="没有符合筛选条件的物品" />
                ) : (
                  <div className="table-wrap">
                    <table>
                      <thead>
                        <tr>
                          <th className="num">槽位</th>
                          <th>物品</th>
                          <th>代码</th>
                          {!relational && (
                            <>
                              <th className="num">数量</th>
                              <th>附魔</th>
                            </>
                          )}
                          <th>
                            <span className="visually-hidden">操作</span>
                          </th>
                        </tr>
                      </thead>
                      <tbody>
                        {items.map((i) => (
                          <tr key={i.ui_id ?? i.slot}>
                            <td className="num mono">{i.slot}</td>
                            <td>
                              <ItemBadge
                                name={i.item_name}
                                itemId={i.item_id}
                                rarity={i.item_rarity}
                                upgrade={i.upgrade}
                                amplifyOption={i.amplify_option}
                                amplifyValue={i.amplify_value}
                                seperateUpgrade={i.seperate_upgrade}
                                sealFlag={i.seal_flag}
                              />
                            </td>
                            <td>
                              <Hash value={String(i.item_id)} />
                            </td>
                            {!relational && (
                              <>
                                <td className="num">{i.item_type === EQUIPMENT_TYPE ? 1 : formatCount(i.count)}</td>
                                <td>{i.enchant_card_id ? <Hash value={String(i.enchant_card_id)} /> : "—"}</td>
                              </>
                            )}
                            <td>
                              <div className="row-actions">
                                <Button size="sm" onClick={() => setEditing(i)}>
                                  编辑
                                </Button>
                                <Button size="sm" variant="danger" onClick={() => setDeleting(i)}>
                                  删除
                                </Button>
                              </div>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </>
            )
          }
        </AsyncBody>
      </Panel>
      {adding && emptySlots.length > 0 && (
        <AddSlotModal
          containerLabel={label}
          emptySlots={emptySlots}
          onClose={() => setAdding(false)}
          onConfirm={(next) => save(next, `已向${label}槽位 ${next.slot} 添加 ${slotName(next)}`)}
        />
      )}
      {editing && (
        <SlotModal
          item={editing}
          relational={relational}
          title={`编辑${label}槽位 ${editing.slot}`}
          onClose={() => setEditing(null)}
          onConfirm={(next) => save(next, `已修改${label}槽位 ${next.slot}`)}
        />
      )}
      {deleting && (
        <ConfirmModal
          title="删除物品"
          confirmLabel="删除"
          onClose={() => setDeleting(null)}
          onConfirm={() =>
            save(
              { slot: deleting.slot, ui_id: deleting.ui_id, item_id: 0, count: 0 },
              `已从${label}删除 ${slotName(deleting)}`,
            )
          }
        >
          <p>
            从 <b>{name}</b> 的{label}中删除下面的物品，无法恢复。如需留底，请先导出。
          </p>
          <dl className="facts">
            <Fact label="物品">{slotName(deleting)}</Fact>
            <Fact label="代码">{deleting.item_id}</Fact>
            <Fact label="槽位">{deleting.slot}</Fact>
          </dl>
        </ConfirmModal>
      )}
      {guard.modal}
    </>
  );
}

function AddSlotModal({
  containerLabel,
  emptySlots,
  onConfirm,
  onClose,
}: {
  containerLabel: string;
  emptySlots: number[];
  onConfirm: (next: BagSlotItem) => Promise<void>;
  onClose: () => void;
}) {
  const [draft, setDraft] = useState<BagSlotItem>({
    slot: emptySlots[0]!,
    item_id: 0,
    count: 1,
    upgrade: 0,
    amplify_option: 0,
    amplify_value: 0,
    seperate_upgrade: 0,
    enchant_card_id: 0,
    endurance: 0,
    seal_flag: false,
  });
  const [pickedMeta, setPickedMeta] = useState<GmItem | null>(null);
  const [picking, setPicking] = useState(false);

  const set = (next: Partial<BagSlotItem>) => setDraft((d) => ({ ...d, ...next }));
  const isEquip = draft.item_type === EQUIPMENT_TYPE || pickedMeta?.category === "equipment";
  const amplify = draft.amplify_option ?? 0;

  return (
    <>
      <ConfirmModal
        title={`向${containerLabel}空槽添加物品`}
        confirmLabel="写入空槽"
        tone="primary"
        blocked={draft.item_id <= 0}
        onClose={onClose}
        onConfirm={() =>
          onConfirm({
            ...draft,
            count: isEquip ? 1 : Math.max(1, draft.count),
            amplify_value: amplify ? draft.amplify_value : 0,
          })
        }
      >
        <div className="picked">
          <div>
            {draft.item_id > 0 ? (
              <ItemBadge name={draft.item_name} itemId={draft.item_id} rarity={pickedMeta?.rarity} />
            ) : (
              <span className="dim">尚未选择物品，点击右侧从物品库搜索或手动输入代码</span>
            )}
          </div>
          <Button size="sm" icon="search" onClick={() => setPicking(true)}>
            搜索物品
          </Button>
        </div>
        <div className="grid-2">
          <Field label="目标空槽位" hint={`共 ${emptySlots.length} 个空槽可用`}>
            {(p) => (
              <select
                {...p}
                className="input mono"
                value={draft.slot}
                onChange={(e) => set({ slot: Number(e.target.value) })}
              >
                {emptySlots.slice(0, 200).map((s) => (
                  <option key={s} value={s}>
                    槽位 {s}
                  </option>
                ))}
              </select>
            )}
          </Field>
          <NumberField
            label="物品代码"
            value={draft.item_id}
            onChange={(item_id) => {
              set({ item_id, item_name: undefined, item_type: undefined });
              setPickedMeta(null);
            }}
          />
          {!isEquip && <NumberField label="数量" min={1} value={draft.count} onChange={(count) => set({ count })} />}
          <NumberField label="强化等级" max={31} value={draft.upgrade ?? 0} onChange={(upgrade) => set({ upgrade })} />
          <NumberField
            label="锻造等级"
            max={31}
            value={draft.seperate_upgrade ?? 0}
            onChange={(seperate_upgrade) => set({ seperate_upgrade })}
          />
          <Field label="红字属性">
            {(p) => (
              <select
                {...p}
                className="input"
                value={amplify}
                onChange={(e) => set({ amplify_option: Number(e.target.value) })}
              >
                {AMPLIFY_OPTIONS.map((o, i) => (
                  <option key={o} value={i}>
                    {o}
                  </option>
                ))}
              </select>
            )}
          </Field>
          {amplify > 0 && (
            <NumberField
              label="红字数值"
              max={65535}
              value={draft.amplify_value ?? 0}
              onChange={(amplify_value) => set({ amplify_value })}
            />
          )}
          <NumberField
            label="附魔卡片代码"
            value={draft.enchant_card_id ?? 0}
            onChange={(enchant_card_id) => set({ enchant_card_id })}
          />
        </div>
        <Checkbox checked={draft.seal_flag ?? false} onChange={(seal_flag) => set({ seal_flag })}>
          封装
        </Checkbox>
      </ConfirmModal>
      {picking && (
        <ItemPickerModal
          onClose={() => setPicking(false)}
          onPick={(picked) => {
            setPickedMeta(picked);
            set({
              item_id: picked.item_id,
              item_name: picked.name,
              item_type: itemTypeForCategory(picked.category),
              count: picked.category === "equipment" ? 1 : draft.count,
            });
          }}
        />
      )}
    </>
  );
}

function SlotModal({
  item,
  relational,
  title,
  onConfirm,
  onClose,
}: {
  item: BagSlotItem;
  relational: boolean;
  title: string;
  onConfirm: (next: BagSlotItem) => Promise<void>;
  onClose: () => void;
}) {
  const [draft, setDraft] = useState(item);
  const [picking, setPicking] = useState(false);
  const set = (next: Partial<BagSlotItem>) => setDraft((d) => ({ ...d, ...next }));
  const equipment = item.item_type === EQUIPMENT_TYPE;
  const swapped = draft.item_id !== item.item_id;
  const amplify = draft.amplify_option ?? 0;

  return (
    <>
      <ConfirmModal
        title={title}
        confirmLabel="保存"
        tone="primary"
        blocked={draft.item_id <= 0 || JSON.stringify(draft) === JSON.stringify(item)}
        onClose={onClose}
        onConfirm={() =>
          onConfirm({ ...draft, raw_hex: swapped ? undefined : item.raw_hex, amplify_value: amplify ? draft.amplify_value : 0 })
        }
      >
        <div className="picked">
          <div>
            <b>{slotName(draft)}</b>
          </div>
          <Button size="sm" icon="search" onClick={() => setPicking(true)}>
            换成其他物品
          </Button>
        </div>
        <div className="grid-2">
          <NumberField
            label="物品代码"
            value={draft.item_id}
            onChange={(item_id) =>
              item_id !== draft.item_id &&
              set({ item_id, item_name: item_id === item.item_id ? item.item_name : undefined })
            }
          />
          {!relational && (
            <>
              {!equipment && <NumberField label="数量" min={1} value={draft.count} onChange={(count) => set({ count })} />}
              <NumberField label="强化等级" max={255} value={draft.upgrade ?? 0} onChange={(upgrade) => set({ upgrade })} />
              <NumberField
                label="锻造等级"
                max={255}
                value={draft.seperate_upgrade ?? 0}
                onChange={(seperate_upgrade) => set({ seperate_upgrade })}
              />
              <Field label="红字属性">
                {(p) => (
                  <select
                    {...p}
                    className="input"
                    value={amplify}
                    onChange={(e) => set({ amplify_option: Number(e.target.value) })}
                  >
                    {AMPLIFY_OPTIONS.map((o, i) => (
                      <option key={o} value={i}>
                        {o}
                      </option>
                    ))}
                  </select>
                )}
              </Field>
              {amplify > 0 && (
                <NumberField
                  label="红字数值"
                  max={65535}
                  value={draft.amplify_value ?? 0}
                  onChange={(amplify_value) => set({ amplify_value })}
                />
              )}
              <NumberField
                label="附魔卡片代码"
                value={draft.enchant_card_id ?? 0}
                onChange={(enchant_card_id) => set({ enchant_card_id })}
              />
              <NumberField label="耐久度" max={65535} value={draft.endurance ?? 0} onChange={(endurance) => set({ endurance })} />
            </>
          )}
        </div>
        {!relational && (
          <Checkbox checked={draft.seal_flag ?? false} onChange={(seal_flag) => set({ seal_flag })}>
            封装
          </Checkbox>
        )}
        {swapped && <Notice tone="warn">请换成同类物品，例如装备换装备。类型不符时，角色可能无法登录。</Notice>}
      </ConfirmModal>
      {picking && (
        <ItemPickerModal
          onClose={() => setPicking(false)}
          onPick={(picked) => set({ item_id: picked.item_id, item_name: picked.name })}
        />
      )}
    </>
  );
}

interface PendingImport {
  file: File;
  bundle: Record<string, unknown>;
  preview: BagImportPreview;
  forced: boolean;
}

function ImportButton({
  character,
  guard,
  onDone,
}: {
  character: CharacterRef;
  guard: ReturnType<typeof useOnlineGuard>;
  onDone: () => void;
}) {
  const notify = useToast();
  const input = useRef<HTMLInputElement>(null);
  const [checking, setChecking] = useState(false);
  const [pending, setPending] = useState<PendingImport | null>(null);
  const name = characterName(character);

  const choose = async (file: File) => {
    setChecking(true);
    try {
      const bundle = await readBundle(file);
      await guard.run(name, async (forced) => {
        setPending({ file, bundle, forced, preview: await gm.previewBagImport(character.cid, bundle, forced) });
      });
    } catch (err) {
      notify("danger", `没有导入：${errorMessage(err)}`);
    }
    setChecking(false);
  };

  return (
    <>
      <Button size="sm" icon="upload" busy={checking} onClick={() => input.current?.click()}>
        导入 JSON
      </Button>
      <input
        ref={input}
        type="file"
        hidden
        accept=".json,application/json"
        aria-label="选择背包文件"
        onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = "";
          if (file) void choose(file);
        }}
      />
      {pending && (
        <ConfirmModal
          title="导入背包数据"
          confirmLabel={pending.forced ? "强制导入并覆盖" : "导入并覆盖"}
          requireText={pending.preview.errors.length > 0 ? undefined : "覆盖"}
          blocked={pending.preview.errors.length > 0}
          onClose={() => setPending(null)}
          onConfirm={() => {
            const write = async (force: boolean) => {
              await gm.importBag(character.cid, pending.bundle, force);
              notify("ok", `已把 ${pending.file.name} 导入 ${name}`);
              onDone();
            };
            return pending.forced ? write(true) : guard.run(name, write);
          }}
        >
          <dl className="facts">
            <Fact label="文件">
              {pending.file.name}，{formatBytes(pending.file.size)}
            </Fact>
            <Fact label="目标角色">
              {name}（CID {character.cid}）
            </Fact>
            <Fact label="影响数量">{formatCount(pending.preview.affected_count)}</Fact>
          </dl>
          {pending.preview.errors.length > 0 ? (
            <Notice>
              文件没有通过校验，不能导入。
              <ul>
                {pending.preview.errors.map((e) => (
                  <li key={e}>{e}</li>
                ))}
              </ul>
            </Notice>
          ) : (
            <p>文件已通过校验，尚未写入。导入会覆盖文件中包含的容器，现有物品会丢失，建议先导出备份。</p>
          )}
          {pending.preview.warnings.length > 0 && (
            <Notice tone="warn">
              <ul>
                {pending.preview.warnings.map((w) => (
                  <li key={w}>{w}</li>
                ))}
              </ul>
            </Notice>
          )}
          {pending.preview.preview && (
            <details>
              <summary>查看预演明细</summary>
              <pre className="json">{JSON.stringify(pending.preview.preview, null, 2)}</pre>
            </details>
          )}
        </ConfirmModal>
      )}
    </>
  );
}

async function readBundle(file: File): Promise<Record<string, unknown>> {
  if (file.size > MAX_IMPORT_BYTES) {
    throw new Error(`${file.name} 超过 ${formatBytes(MAX_IMPORT_BYTES)}，请改为按单个容器导出和导入。`);
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(await file.text());
  } catch {
    throw new Error(`${file.name} 不是有效的 JSON 文件。`);
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(`${file.name} 不是 AradGate 导出的背包文件。`);
  }
  const bundle = parsed as Record<string, unknown>;
  const format = Object.values(bundle).find((v) => typeof v === "string" && v.startsWith("aradgate.bag"));
  if (!format) throw new Error(`${file.name} 缺少 aradgate.bag 格式标记，不是 AradGate 导出的背包文件。`);
  if (format !== "aradgate.bag" && format !== "aradgate.bag.v1") {
    throw new Error(`暂不支持 ${String(format)} 格式，只能导入 aradgate.bag.v1。`);
  }
  return bundle;
}
