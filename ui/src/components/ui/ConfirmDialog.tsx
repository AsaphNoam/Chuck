import type { ReactNode, RefObject } from "react";
import { useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";

interface ConfirmDialogProps {
  open: boolean;
  title: string;
  confirmLabel: string;
  onCancel: () => void;
  onConfirm: () => void;
  alternateConfirm?: { label: string; onConfirm: () => void };
  children: ReactNode;
  pending?: boolean;
  confirmDisabled?: boolean;
  /** Shown inside the dialog while confirmDisabled, so the reason stays reachable in the focus trap. */
  confirmDisabledReason?: string;
  destructive?: boolean;
  layout?: "readable" | "wide" | "split";
  returnFocus?: RefObject<HTMLElement | null>;
}

export function ConfirmDialog({
  open,
  title,
  confirmLabel,
  onCancel,
  onConfirm,
  alternateConfirm,
  children,
  pending = false,
  confirmDisabled = false,
  confirmDisabledReason,
  destructive = false,
  layout,
  returnFocus,
}: ConfirmDialogProps) {
  const restoreFocusRef = useRef<HTMLElement | null>(null);
  // The choice the pending request belongs to carries the progress label.
  const [chosen, setChosen] = useState<"confirm" | "alternate">("confirm");
  const actionsDisabled = !open || pending || confirmDisabled;
  const confirmClass = destructive ? "btn-danger" : "ad-button-primary";
  return (
    <Dialog.Root open={open} onOpenChange={(next) => { if (!next) onCancel(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content
          className={layout ? `dialog-content dialog-layout dialog-layout-${layout}` : "dialog-content"}
          data-ui="dialog"
          data-slot="content"
          data-variant="default"
          onKeyDown={layout ? (event) => {
            if (event.key !== "Escape" || event.defaultPrevented) return;
            event.preventDefault();
            event.stopPropagation();
            onCancel();
          } : undefined}
          onOpenAutoFocus={() => {
            setChosen("confirm");
            restoreFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
          }}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            (returnFocus?.current ?? restoreFocusRef.current)?.focus();
            restoreFocusRef.current = null;
          }}
        >
          <Dialog.Title data-slot="title">{title}</Dialog.Title>
          <Dialog.Description asChild>
            <div data-slot="body">
              {children}
              {confirmDisabled && confirmDisabledReason && <p className="form-hint" role="status">{confirmDisabledReason}</p>}
            </div>
          </Dialog.Description>
          <div className={alternateConfirm ? "form-actions form-actions-wrap" : "form-actions"} data-slot="actions">
            <button type="button" onClick={onCancel} disabled={pending}>Cancel</button>
            <button type="button" className={confirmClass} onClick={() => { setChosen("confirm"); onConfirm(); }} disabled={actionsDisabled}>
              {pending && chosen === "confirm" ? "Working…" : confirmLabel}
            </button>
            {alternateConfirm && (
              <button type="button" className={confirmClass} onClick={() => { setChosen("alternate"); alternateConfirm.onConfirm(); }} disabled={actionsDisabled}>
                {pending && chosen === "alternate" ? "Working…" : alternateConfirm.label}
              </button>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
