import { useId, useRef, type ReactNode } from "react";
import { useGlide } from "../../components/ui/useGlide";

/** `[value, label]`, in display order. */
export type Choice = readonly [value: string, label: string];

/** Keeps a selection that is no longer offered visible instead of showing nothing selected. */
export function withSelected(choices: readonly Choice[], value: string): readonly Choice[] {
  return !value || choices.some(([id]) => id === value) ? choices : [...choices, [value, `${value} (unavailable)`]];
}

interface ChoiceTrackProps {
  label: string;
  choices: readonly Choice[];
  value: string;
  onChange: (value: string) => void;
  className?: string;
}

/** Native radios drawn as one segmented toggle whose highlight glides (FS-01.R65). */
export function ChoiceTrack({ label, choices, value, onChange, className = "launch-track" }: ChoiceTrackProps) {
  const name = useId();
  const track = useRef<HTMLDivElement>(null);
  useGlide(track, value);
  return (
    <div ref={track} className={className} role="radiogroup" aria-label={label}>
      {choices.map(([id, text]) => (
        <label key={id} data-choice={id}>
          {id === value && <span className="choice-pill" />}
          <input type="radio" name={name} value={id} checked={id === value} onChange={() => onChange(id)} />
          <span>{text}</span>
        </label>
      ))}
    </div>
  );
}

interface LaunchRuntimePickerProps {
  backends: readonly Choice[];
  backend: string;
  onBackend: (id: string) => void;
  models: readonly Choice[];
  model: string;
  onModel: (id: string) => void;
  /** Effort and Fast mode for the chosen model; rendered on its row only. */
  modelControls: ReactNode;
}

/** The "Runs with" panel: a backend toggle over one row per model (FS-01.R65). */
export function LaunchRuntimePicker({ backends, backend, onBackend, models, model, onModel, modelControls }: LaunchRuntimePickerProps) {
  const name = useId();
  return (
    <div className="launch-runtime">
      <ChoiceTrack className="launch-backends" label="Backend" choices={backends} value={backend} onChange={onBackend} />
      <div role="group" aria-label="Model">
        {models.map(([id, text]) => (
          <div key={id} className="launch-model" data-selected={id === model || undefined}>
            <label>
              <input type="radio" name={name} value={id} checked={id === model} onChange={() => onModel(id)} />
              <span>{text}</span>
            </label>
            {id === model && modelControls}
          </div>
        ))}
      </div>
    </div>
  );
}
