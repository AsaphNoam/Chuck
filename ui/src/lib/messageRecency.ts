/** One stream envelope as the server writes it for recency (TS-08.R118). */
export interface RecencyEnvelope {
  agent_id?: string | null;
  data?: unknown;
  last_message_at?: number;
  last_user_message?: string;
}

/** The person's last message after an event: a history read replaces it, a live message only sets it. */
export function nextUserMessage(type: string, envelope: RecencyEnvelope, current: string | undefined): string | undefined {
  return type === "message_recency" ? envelope.last_user_message : envelope.last_user_message ?? current;
}

/**
 * The conversation message time an event leaves for its agent, or undefined when
 * the event does not change it. `message_recency` carries folded history merged
 * with newer live messages and replaces the value. A live message only advances
 * it. A conversation revision clears it until the server's next history read.
 * Desktop and phone order stopped cards by this one value (FS-02.R45).
 */
export function nextMessageRecency(type: string, envelope: RecencyEnvelope, current: number | undefined): number | undefined {
  const at = typeof envelope.last_message_at === "number" ? envelope.last_message_at : undefined;
  if (type === "message_recency") return at;
  if (type !== "new_message") return undefined;
  const data = envelope.data as { type?: string; kind?: string } | undefined;
  if (data?.type === "conversation_revision" || data?.kind === "conversation_revision") return at ?? 0;
  return at === undefined ? undefined : Math.max(at, current ?? 0);
}
