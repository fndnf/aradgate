import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import * as gm from "../../api/gm";
import type { GmItem, ItemCategory } from "../../api/types";
import { categoryLabel, ITEM_CATEGORIES, RARITIES } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useDebounced } from "../../lib/useDebounced";
import { Modal } from "../Modal";
import { Empty, Hash } from "../ui";
import { AsyncBody, Pager, Segmented } from "./controls";

const PAGE_SIZE = 20;

export function RarityName({ name, rarity }: { name: string; rarity?: number }) {
  return <span className={rarity === undefined ? undefined : `rarity-${rarity}`}>{name || "未命名"}</span>;
}

export function ItemSearch({
  renderActions,
  onEnter,
  initialCategory,
  autoFocus,
  version = "",
}: {
  renderActions: (item: GmItem) => ReactNode;
  onEnter?: (item: GmItem) => void;
  initialCategory?: ItemCategory;
  autoFocus?: boolean;
  version?: string;
}) {
  const [text, setText] = useState("");
  const [category, setCategory] = useState<ItemCategory | "all">(initialCategory ?? "all");
  const [pageNo, setPageNo] = useState(1);
  const q = useDebounced(text.trim());
  useEffect(() => setPageNo(1), [q, category]);

  const key = JSON.stringify([q, category, pageNo, version]);
  const state = useAsync(async (signal) => {
    const result = await gm.searchItems(
      { q, category: category === "all" ? undefined : category, page: pageNo, page_size: PAGE_SIZE },
      signal,
    );
    return { key, ...result };
  }, key);
  const settled = state.data?.key === key && q === text.trim();

  return (
    <>
      <div className="log-tools">
        <input
          className="input item-query"
          type="search"
          aria-label="物品代码或名称"
          placeholder="输入物品代码，或名称的一部分"
          data-autofocus={autoFocus || undefined}
          data-gm-search
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            const top = state.data?.items[0];
            if (e.key !== "Enter" || !onEnter) return;
            e.preventDefault();
            if (settled && top) onEnter(top);
          }}
        />
        <Segmented
          label="物品分类"
          options={[{ value: "all", label: "全部" }, ...ITEM_CATEGORIES]}
          value={category}
          onChange={setCategory}
        />
      </div>
      <AsyncBody state={state}>
        {(data) =>
          data.items.length === 0 ? (
            <Empty title={q ? "没有找到物品" : "物品索引是空的"}>
              {q ? (
                "代码需要完整输入，名称可以只写一部分。也可以换个分类试试。"
              ) : (
                <>
                  请先在<Link to="/items">物品库</Link>或<Link to="/ops/pvf">PVF 发布</Link>导入本地 PVF 物品代码。
                </>
              )}
            </Empty>
          ) : (
            <>
              <div className={settled ? "table-wrap" : "table-wrap is-stale"}>
                <table>
                  <thead>
                    <tr>
                      <th>物品</th>
                      <th>代码</th>
                      <th>分类</th>
                      <th>品质</th>
                      <th className="num">等级</th>
                      <th>
                        <span className="visually-hidden">操作</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.items.map((item) => (
                      <tr key={`${item.category}-${item.item_id}`} title={item.pvf_path}>
                        <td>
                          <b>
                            <RarityName name={item.name} rarity={item.rarity} />
                          </b>
                        </td>
                        <td>
                          <Hash value={String(item.item_id)} />
                        </td>
                        <td>
                          {categoryLabel(item.category) || "—"}
                          {item.sub_category && <small className="dim"> {item.sub_category}</small>}
                        </td>
                        <td>{item.rarity === undefined ? "—" : (RARITIES[item.rarity] ?? item.rarity)}</td>
                        <td className="num">{item.level || "—"}</td>
                        <td>
                          <div className="row-actions">{renderActions(item)}</div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <Pager page={data} onPage={setPageNo} />
            </>
          )
        }
      </AsyncBody>
    </>
  );
}

export function ItemPickerModal({
  category,
  onPick,
  onClose,
}: {
  category?: ItemCategory;
  onPick: (item: GmItem) => void;
  onClose: () => void;
}) {
  const pick = (item: GmItem) => {
    onPick(item);
    onClose();
  };
  return (
    <Modal title="选择物品" wide onClose={onClose}>
      <ItemSearch
        autoFocus
        initialCategory={category}
        onEnter={pick}
        renderActions={(item) => (
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => pick(item)}>
            选择
          </button>
        )}
      />
      <p className="pad field-hint">按回车选择第一个结果。</p>
    </Modal>
  );
}
