import { useEffect, useId, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import type { GmPage } from "../../api/types";
import type { AsyncState } from "../../lib/useAsync";
import { Button, Field, LoadError, Loading, Pill } from "../ui";

export function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: { value: T; label: ReactNode }[];
  value: T;
  onChange: (next: T) => void;
}) {
  const name = useId();
  return (
    <fieldset className="segmented">
      <legend className="visually-hidden">{label}</legend>
      {options.map((o) => (
        <label key={o.value} className={o.value === value ? "is-selected" : undefined}>
          <input type="radio" name={name} checked={o.value === value} onChange={() => onChange(o.value)} />
          {o.label}
        </label>
      ))}
    </fieldset>
  );
}

export function NumberField({
  label,
  hint,
  value,
  onChange,
  min = 0,
  max = 2_147_483_647,
}: {
  label: string;
  hint?: ReactNode;
  value: number;
  onChange: (next: number) => void;
  min?: number;
  max?: number;
}) {
  const [text, setText] = useState(String(value));
  const parse = (t: string) => (t === "" ? min : Math.min(max, Number(t)));
  useEffect(() => {
    setText((t) => (parse(t) === value ? t : String(value)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);
  return (
    <Field label={label} hint={hint}>
      {(p) => (
        <input
          {...p}
          className="input"
          type="text"
          inputMode="numeric"
          autoComplete="off"
          value={text}
          onFocus={(e) => e.target.select()}
          onChange={(e) => {
            const next = e.target.value.replace(/\D/g, "");
            setText(next);
            onChange(parse(next));
          }}
          onBlur={() => {
            const clamped = Math.max(min, parse(text));
            setText(String(clamped));
            if (clamped !== value) onChange(clamped);
          }}
        />
      )}
    </Field>
  );
}

export function BotBadge({ uid }: { uid?: number }) {
  if (uid !== undefined && uid > 0) {
    return (
      <Link
        to={`/bot?q=${uid}`}
        title="在假人系统中查看"
        onClick={(e) => e.stopPropagation()}
        style={{ textDecoration: "none" }}
      >
        <Pill tone="info">假人</Pill>
      </Link>
    );
  }
  return <Pill tone="info">假人</Pill>;
}

export function OnlinePill({ online, channel }: { online?: boolean; channel?: string }) {
  if (online === undefined) return <span className="dim">未知</span>;
  if (!online) return <span className="dim">离线</span>;
  return (
    <Pill tone="ok" dot>
      在线{channel && ` ${channel}`}
    </Pill>
  );
}

export function Pager({ page, onPage }: { page: Pick<GmPage<unknown>, "page" | "page_size" | "total">; onPage: (n: number) => void }) {
  const pages = Math.max(1, Math.ceil(page.total / Math.max(1, page.page_size)));
  if (pages <= 1) return null;
  return (
    <div className="pager">
      <Button size="sm" disabled={page.page <= 1} onClick={() => onPage(page.page - 1)}>
        上一页
      </Button>
      <span>
        第 {page.page} 页，共 {pages} 页
      </span>
      <Button size="sm" disabled={page.page >= pages} onClick={() => onPage(page.page + 1)}>
        下一页
      </Button>
    </div>
  );
}

export function AsyncBody<T>({ state, children }: { state: AsyncState<T>; children: (data: T) => ReactNode }) {
  return (
    <>
      {state.error && (
        <div className="pad">
          <LoadError message={state.error} onRetry={state.reload} />
        </div>
      )}
      {state.data === undefined ? state.loading && <Loading /> : children(state.data)}
    </>
  );
}
