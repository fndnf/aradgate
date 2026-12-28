import { useMemo, useRef, useState } from "react";
import * as gm from "../../api/gm";
import {
  BAG_CONTAINERS,
  type BagContainer,
  type BagImportPreview,
  type BagSlotItem,
} from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { AsyncBody, NumberField, Segmented } from "../../components/gm/controls";
import { characterName, useGm, type CharacterRef } from "../../components/gm/GmContext";
import { ItemPickerModal } from "../../components/gm/ItemSearch";
import { useOnlineGuard } from "../../components/gm/OnlineConflictModal";
import { CharacterPicker } from "../../components/gm/SearchSelect";
import { Button, Checkbox, Empty, Fact, Field, Hash, Notice, PageHeader, Panel, Pill } from "../../components/ui";
import { downloadBlob } from "../../lib/browser";
import { errorMessage } from "../../lib/errors";
import { formatBytes } from "../../lib/format";
import { AMPLIFY_OPTIONS, CONTAINER_LABELS, formatCount } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";

const RELATIONAL: BagContainer[] = ["creatures", "avatars"];
const MAX_IMPORT_BYTES = 1024 * 1024;
const EQUIPMENT_TYPE = 1;

const slotName = (i: BagSlotItem) => i.item_name || `未收录物品 ${i.item_id}`;

export function BagPage() {
  const { bagTarget, patch } = useGm();
  return (
    <>
      <PageHeader title="背包管理" description="查看和修改角色的 7 类容器。修改前请让角色下线。" />
      <Panel title="角色">
        <CharacterPicker value={bagTarget} onChange={(c) => patch({ bagTarget: c })} />
      </Panel>
      {bagTarget ? (
        <BagWorkspace key={bagTarget.cid} character={bagTarget} />
      ) : (
        <Empty title="先选择一个角色">选择后可以查看、编辑、导出和导入它的容器。</Empty>
      )}
    </>
  );
}

function BagWorkspace({ character }: { character: CharacterRef }) {
  const notify = useToast();
  const guard = useOnlineGuard();
  const [container, setContainer] = useState<BagContainer>("equip");
  const [filter, setFilter] = useState("");
  const [editing, setEditing] = useState<BagSlotItem | null>(null);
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

  return (
    <>
      <Segmented
        label="容器"
        options={BAG_CONTAINERS.map((c) => ({ value: c, label: CONTAINER_LABELS[c] }))}
        value={container}
        onChange={setContainer}
      />
      <Panel
        title={label}
        description={container === "account_cargo" ? "账号金库由同一账号下的所有角色共用。" : undefined}
        actions={
          <>
            <Button size="sm" icon="refresh" busy={state.loading && !!bag} onClick={state.reload}>
              刷新
            </Button>
            <Button size="sm" icon="download" busy={exporting === "one"} disabled={exporting !== null} onClick={() => void runExport("one")}>
              导出{label}
            </Button>
            <Button size="sm" icon="download" busy={exporting === "all"} disabled={exporting !== null} onClick={() => void runExport("all")}>
              导出全部容器
            </Button>
            <ImportButton character={character} guard={guard} onDone={state.reload} />
          </>
        }
        flush
      >
        <AsyncBody state={{ ...state, data: bag, loading: state.loading || (!bag && !state.error) }}>
          {(data) =>
            data.items.length === 0 ? (
              <Empty title={`${label}是空的`} />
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
                              <th className="num">强化</th>
                              <th>红字</th>
                              <th className="num">锻造</th>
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
                            <td className="num">{i.slot}</td>
                            <td>
                              <div className="cell-title">
                                {slotName(i)}
                                {i.seal_flag && <Pill>封装</Pill>}
                              </div>
                            </td>
                            <td>
                              <Hash value={String(i.item_id)} />
                            </td>
                            {!relational && (
                              <>
                                <td className="num">{i.item_type === EQUIPMENT_TYPE ? 1 : formatCount(i.count)}</td>
                                <td className="num">{i.upgrade ? `+${i.upgrade}` : "—"}</td>
                                <td className="nowrap">
                                  {i.amplify_option
                                    ? `${AMPLIFY_OPTIONS[i.amplify_option] ?? i.amplify_option} +${i.amplify_value ?? 0}`
                                    : "—"}
                                </td>
                                <td className="num">{i.seperate_upgrade ? `+${i.seperate_upgrade}` : "—"}</td>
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
  if (format !== "aradgate.bag" && format !== "aradgate.bag.v1") throw new Error(`暂不支持 ${String(format)} 格式，只能导入 aradgate.bag.v1。`);
  return bundle;
}
