import { useState } from "react";

export type Pair = { id: number; key: string; value: string; sensitive: boolean };

const sensitiveName = (key: string) => /KEY|TOKEN|SECRET/i.test(key);
let nextId = 0;

export function envPair(key: string, value: string): Pair {
  return { id: nextId++, key, value, sensitive: sensitiveName(key) };
}

export function toPairs(env: Record<string, string> | undefined): Pair[] {
  return Object.entries(env ?? {}).map(([key, value]) => envPair(key, value));
}

export function fromPairs(pairs: Pair[]): Record<string, string> {
  return Object.fromEntries(pairs.flatMap(({ key, value }) => key.trim() ? [[key.trim(), value]] : []));
}

export function duplicateName(pairs: Pair[]): string | undefined {
  const seen = new Set<string>();
  for (const { key } of pairs) {
    const name = key.trim();
    if (!name) continue;
    if (seen.has(name)) return name;
    seen.add(name);
  }
}

function EnvRow({ pair, onChange, onRemove }: {
  pair: Pair;
  onChange: (pair: Pair) => void;
  onRemove: () => void;
}) {
  const [revealed, setRevealed] = useState(false);
  const masked = pair.sensitive || !pair.key.trim();
  return (
    <div className="env-row">
      <input
        value={pair.key}
        placeholder="KEY"
        aria-label="Variable name"
        onChange={(event) => {
          const key = event.target.value;
          onChange({ ...pair, key, sensitive: pair.sensitive || sensitiveName(key) });
        }}
        className="env-key"
      />
      <span className="sensitive-wrap">
        <input
          type={masked && !revealed ? "password" : "text"}
          value={pair.value}
          aria-label="Variable value"
          onChange={(event) => onChange({ ...pair, value: event.target.value })}
          className="env-value"
        />
        {masked && (
          <button type="button" className="btn-link" onClick={() => setRevealed((value) => !value)}>
            {revealed ? "hide" : "show"}
          </button>
        )}
      </span>
      <button type="button" className="ad-button-icon" aria-label="Remove variable" onClick={onRemove}>×</button>
    </div>
  );
}

export function EnvEditor({ pairs, onChange }: { pairs: Pair[]; onChange: (pairs: Pair[]) => void }) {
  const duplicate = duplicateName(pairs);
  return (
    <div className="env-editor">
      {pairs.map((pair) => (
        <EnvRow
          key={pair.id}
          pair={pair}
          onChange={(next) => onChange(pairs.map((row) => row.id === pair.id ? next : row))}
          onRemove={() => onChange(pairs.filter((row) => row.id !== pair.id))}
        />
      ))}
      {duplicate && <p className="form-error" role="alert">{duplicate} is already in this environment.</p>}
      <button type="button" className="btn-link" onClick={() => onChange([...pairs, envPair("", "")])}>
        + Env var
      </button>
    </div>
  );
}
