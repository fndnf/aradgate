import { Icon } from "./Icon";
import { Notice } from "./ui";

export interface PlannedModule {
  name: string;
  detail: string;
}

export function PluginSlot({ notice, modules }: { notice: string; modules: PlannedModule[] }) {
  return (
    <>
      <Notice tone="info">{notice}</Notice>
      <ul className="modules">
        {modules.map((m) => (
          <li key={m.name}>
            <Icon name="box" />
            <div>
              <h2>{m.name}</h2>
              <p>{m.detail}</p>
            </div>
          </li>
        ))}
      </ul>
    </>
  );
}
