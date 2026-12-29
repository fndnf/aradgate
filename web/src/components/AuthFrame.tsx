import { useEffect, type ReactNode } from "react";
import { GateMark } from "./Icon";

export function AuthFrame({
  title,
  description,
  brand = "AradGate",
  kicker,
  wide = false,
  children,
}: {
  title: string;
  description?: ReactNode;
  brand?: string;
  kicker?: string;
  wide?: boolean;
  children: ReactNode;
}) {
  useEffect(() => {
    document.title = `${title} - ${brand}`;
  }, [title, brand]);
  return (
    <main className="auth">
      <div className={wide ? "auth-card is-wide" : "auth-card"}>
        <div className="auth-brand-row">
          <div className="brand">
            <span className="auth-gate-slot">
              <GateMark size={22} />
            </span>
            <span>{brand}</span>
          </div>
          {kicker && <span className="auth-kicker mono">{kicker}</span>}
        </div>
        <h1 className="auth-title">{title}</h1>
        {description && <p className="auth-lead">{description}</p>}
        {children}
      </div>
    </main>
  );
}
