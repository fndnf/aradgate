import { SCOPES, type Scope } from "../api/types";
import { EXPIRY_OPTIONS, SCOPE_LABELS } from "../lib/labels";
import { Checkbox, Field } from "./ui";

export function ScopePicker({
  value,
  onChange,
  requested,
}: {
  value: Scope[];
  onChange: (next: Scope[]) => void;
  requested?: string[];
}) {
  return (
    <fieldset className="scopes">
      <legend>权限范围</legend>
      {SCOPES.map((scope) => (
        <Checkbox
          key={scope}
          checked={value.includes(scope)}
          onChange={(on) => onChange(SCOPES.filter((s) => (s === scope ? on : value.includes(s))))}
        >
          <span className="scope-name">
            {SCOPE_LABELS[scope].name}
            <code>{scope}</code>
            {requested?.includes(scope) && <em>设备请求</em>}
          </span>
          <small>{SCOPE_LABELS[scope].detail}</small>
        </Checkbox>
      ))}
    </fieldset>
  );
}

export function ExpirySelect({ value, onChange }: { value: number; onChange: (days: number) => void }) {
  return (
    <Field label="有效期">
      {(p) => (
        <select {...p} className="input" value={value} onChange={(e) => onChange(Number(e.target.value))}>
          {EXPIRY_OPTIONS.map((o) => (
            <option key={o.days} value={o.days}>
              {o.label}
            </option>
          ))}
        </select>
      )}
    </Field>
  );
}
