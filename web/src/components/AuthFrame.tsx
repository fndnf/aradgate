import { useEffect, type ReactNode } from "react";
import { GateMark } from "./Icon";

export function AuthFrame({
  title,
  description,
  brand = "AradGate",
  wide = false,
  children,
}: {
  title: string;
  description?: ReactNode;
  brand?: string;
  wide?: boolean;
  children: ReactNode;
}) {
  useEffect(() => {
    document.title = `${title} - ${brand}`;
  }, [title, brand]);
  return (
    <main className="auth">
      <div className={wide ? "auth-card is-wide" : "auth-card"}>
        <div className="brand">
          <GateMark />
          <span>{brand}</span>
        </div>
        <h1>{title}</h1>
        {description && <p className="auth-lead">{description}</p>}
        {children}
      </div>
    </main>
  );
}
