import { AMPLIFY_OPTIONS, formatCount } from "../../lib/gm";

export function ItemBadge({
  name,
  itemId,
  rarity,
  upgrade,
  amplifyOption,
  amplifyValue,
  seperateUpgrade,
  count,
  sealFlag,
}: {
  name?: string;
  itemId?: number;
  rarity?: number;
  upgrade?: number;
  amplifyOption?: number;
  amplifyValue?: number;
  seperateUpgrade?: number;
  count?: number;
  sealFlag?: boolean;
}) {
  const label = name || (itemId ? `未收录物品 ${itemId}` : "未命名");
  const rClass = rarity !== undefined ? `rarity-${rarity}` : undefined;
  const barClass = rarity !== undefined ? `item-rarity-bar r-${rarity}` : "item-rarity-bar";

  return (
    <span className="item-badge">
      <span className={barClass} aria-hidden="true" />
      <span className={rClass} style={{ fontWeight: 500 }}>
        {label}
      </span>
      {upgrade ? <span className="item-chip is-upgrade">+{upgrade}</span> : null}
      {amplifyOption ? (
        <span className="item-chip is-amp">
          {AMPLIFY_OPTIONS[amplifyOption] ?? "红字"}+{amplifyValue ?? 0}
        </span>
      ) : null}
      {seperateUpgrade ? <span className="item-chip">锻+{seperateUpgrade}</span> : null}
      {count !== undefined && count > 1 ? <span className="item-chip">×{formatCount(count)}</span> : null}
      {sealFlag ? <span className="item-chip">封装</span> : null}
    </span>
  );
}
