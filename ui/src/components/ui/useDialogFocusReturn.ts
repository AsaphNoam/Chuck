import { useRef } from "react";

/** Radix can restore a Dialog.Trigger. Programmatically opened dialogs
 *  remember their opener at the same focus boundary. */
export function useDialogFocusReturn(open: boolean) {
  const opener = useRef<HTMLElement | null>(null);
  const wasOpen = useRef(false);
  if (open && !wasOpen.current) {
    const active = document.activeElement;
    opener.current = active instanceof HTMLElement && active !== document.body ? active : null;
  }
  wasOpen.current = open;
  return {
    onCloseAutoFocus: (event: Event) => {
      if (!opener.current?.isConnected) return;
      event.preventDefault();
      opener.current.focus({ preventScroll: true });
      opener.current = null;
    },
  };
}
