import * as Select from "@radix-ui/react-select";
import { CheckIcon, ExpandIcon } from "../ui/icons";

interface RuntimeSelectProps {
  label: string;
  value: string;
  /** `[value, label]`, in display order. */
  options: readonly (readonly [string, string])[];
  disabled?: boolean;
  onChange: (value: string) => void;
}

/** One labelled dropdown in the chat header's runtime band (FS-03.R140). */
export function RuntimeSelect({ label, value, options, disabled, onChange }: RuntimeSelectProps) {
  // A runtime the catalog no longer lists stays visible until another is chosen.
  const shown = !value || options.some(([id]) => id === value) ? options : [[value, value] as const, ...options];
  const text = shown.find(([id]) => id === value)?.[1] ?? "Not set";
  return (
    <Select.Root value={value} disabled={disabled} onValueChange={onChange}>
      <Select.Trigger className="chat-runtime-control" aria-label={`${label}: ${text}`} title={text}>
        <span className="chat-runtime-control-label">{label}</span>
        <span className="chat-runtime-control-value"><Select.Value>{text}</Select.Value></span>
        <ExpandIcon />
      </Select.Trigger>
      <Select.Portal>
        <Select.Content className="chat-runtime-menu" position="popper" sideOffset={4} collisionPadding={8}>
          <Select.Viewport>
            {shown.map(([id, name]) => (
              <Select.Item key={id} value={id} className="chat-runtime-option">
                <Select.ItemText>{name}</Select.ItemText>
                <Select.ItemIndicator><CheckIcon /></Select.ItemIndicator>
              </Select.Item>
            ))}
          </Select.Viewport>
        </Select.Content>
      </Select.Portal>
    </Select.Root>
  );
}
