import { useEffect, useRef, useState } from "react";
import { IconButton } from "../ui";
import { GridIcon } from "../ui/icons";
import { DensityControl } from "./DensityControl";

// The grid's Columns and Gap live behind one quiet control on the project
// header (FS-02.R85). Outside press or Escape closes it; Escape returns focus.
export function DensityMenu() {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return undefined;
    const press = (event: PointerEvent) => { if (!root.current?.contains(event.target as Node)) setOpen(false); };
    const key = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setOpen(false);
      trigger.current?.focus();
    };
    document.addEventListener("pointerdown", press);
    document.addEventListener("keydown", key);
    return () => { document.removeEventListener("pointerdown", press); document.removeEventListener("keydown", key); };
  }, [open]);
  return (
    <div className="density-menu" ref={root} onBlur={(event) => {
      if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setOpen(false);
    }}>
      <IconButton ref={trigger} type="button" aria-label="Grid layout" title="Grid layout" aria-expanded={open} aria-haspopup="dialog" onClick={() => setOpen(!open)}><GridIcon /></IconButton>
      {open && <div className="density-menu-panel" role="dialog" aria-label="Grid layout"><DensityControl /></div>}
    </div>
  );
}
