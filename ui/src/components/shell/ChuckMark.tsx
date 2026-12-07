export function ChuckMark({ compact = false }: { compact?: boolean }) {
  return (
    <span className="app-mark" data-slot="mark" aria-hidden="true">
      <svg viewBox="0 0 36 36" role="img">
        <path d="M4 10h11v11H4zM4 23h11v11H4zM17 23h11v11H17z" fill="currentColor" />
        <g className="app-mark-thrown" transform="rotate(-18 24.5 10.5)">
          <path d="M19 5h11v11H19z" fill="none" stroke="currentColor" strokeWidth="2.75" />
          <path d="M22.67 8.67h3.67v3.67h-3.67z" fill="currentColor" />
        </g>
      </svg>
      {!compact && <strong data-slot="wordmark">Chuck</strong>}
    </span>
  );
}
