import { useEffect, useId, useRef, type ReactNode } from "react";
import { Icon } from "./Icon";

export function Modal({
  title,
  onClose,
  locked = false,
  wide = false,
  children,
}: {
  title: string;
  onClose: () => void;
  locked?: boolean;
  wide?: boolean;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  useEffect(() => {
    const dialog = ref.current;
    if (dialog && !dialog.open) dialog.showModal();
    // React applies autoFocus while the dialog is still closed, where it has no effect.
    dialog?.querySelector<HTMLElement>("[data-autofocus]")?.focus();
    return () => dialog?.close();
  }, []);

  return (
    <dialog
      ref={ref}
      className={wide ? "modal is-wide" : "modal"}
      aria-labelledby={titleId}
      onKeyDown={(e) => {
        // Chrome lets a second Escape close the dialog without firing `cancel`.
        if (e.key !== "Escape") return;
        e.preventDefault();
        e.stopPropagation();
        if (!locked) onClose();
      }}
      onCancel={(e) => {
        // A nested file input also fires a bubbling `cancel`.
        if (e.target !== ref.current) return;
        e.preventDefault();
        if (!locked) onClose();
      }}
    >
      <div className="modal-head">
        <h2 id={titleId}>{title}</h2>
        <button type="button" className="icon-btn" aria-label="关闭" disabled={locked} onClick={onClose}>
          <Icon name="close" />
        </button>
      </div>
      {children}
    </dialog>
  );
}
