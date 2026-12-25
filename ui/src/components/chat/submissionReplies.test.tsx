// TS-08.R188: the reviewed wire examples, read through the real client by both
// shells. The Go writers are checked against the same file (TS-01.R83). The
// expectations below are written from FS-03 and FS-20, never from the examples.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import React from "react";
import { afterEach, expect, it, vi } from "vitest";
import examples from "../../../../internal/server/testdata/submission_replies.json";
import type { ChatQueueEntry } from "../../api/client";
import { clearQueuedNoticesForTests } from "../../lib/queuedNotice";
import { useUiStore } from "../../store/uiStore";
import { strictServer } from "../../test/strictServer";
import { ChatQueue } from "./ChatQueue";
import { RecoveryOffer } from "./RecoveryOffer";
import { chatDraftRequestId, clearAttachmentDraftCacheForTests, rememberAttachments, restoreAttachments, type DraftAttachment } from "./attachments";
import { getChatDraft, setChatDraft } from "./drafts";
import { useInputDelivery } from "./useInputDelivery";

// jsdom has no IndexedDB, whose absence would hide the queue's own errors.
vi.mock("./drafts", async (original) => ({
  ...await original<typeof import("./drafts")>(),
  activateQueueDraftStorage: () => undefined,
}));

const agentId = "agent-1";
const requestId = "req-1";
const text = "Check the deploy";
const path = `/api/sessions/${agentId}`;
const QUEUED = "Queued — it will be delivered when the agent's assignment continues.";
const HELD = "Held — it will be sent when the current turn ends.";
const STEERED = "Delivered into the running turn.";
const NEW_TURN = "That turn had already ended — sent as a new turn.";
const RELEASED = /released for recovery/;
const UNCERTAIN = /may (already )?have reached the agent/;

const server = strictServer();
afterEach(() => {
  clearQueuedNoticesForTests();
  localStorage.clear();
  clearAttachmentDraftCacheForTests();
  useUiStore.setState({ toasts: [] });
  vi.restoreAllMocks();
});

const named = (operations: string[]) => examples.filter((example) => operations.includes(example.operation));
const reply = (example: (typeof examples)[number]) => () => HttpResponse.json(example.body, { status: example.status });

// Gives the draft the examples' request ID.
function composeDraft(files: DraftAttachment[]) {
  const uuid = vi.spyOn(crypto, "randomUUID").mockReturnValue(requestId as ReturnType<Crypto["randomUUID"]>);
  if (files.length) rememberAttachments(agentId, files);
  setChatDraft(agentId, text);
  uuid.mockRestore();
}

type Expected = {
  /** The composer draft and its files after settlement. */
  draft: "cleared" | "kept";
  /** Desktop projects the accepted message. The phone never does (R163). */
  projected?: boolean;
  error?: RegExp;
  /** Phone notice, and desktop toast for the outcomes desktop announces. */
  phone?: string;
  desktop?: string;
  recoveryRead?: boolean;
  /** `exact` may resend the same ID. `blocked` waits for the recovery offer. */
  retry?: "exact" | "blocked";
  /** A definite Steer refusal burned its ID, so the next try needs another. */
  newId?: boolean;
};
const accepted: Expected = { draft: "cleared", projected: true };
const quota: Expected = { draft: "cleared", recoveryRead: true };
const recoverable = (error: RegExp): Expected => ({ draft: "kept", error, recoveryRead: true, retry: "blocked" });

const composerCases: Record<string, Expected> = {
  "send-claimed": accepted,
  "send-replay-writing": accepted,
  "send-replay-submitted": accepted,
  "send-held": { ...accepted, phone: HELD },
  "send-queued": { ...accepted, phone: QUEUED, desktop: QUEUED, recoveryRead: true },
  "send-quota-pending": quota,
  "send-replay-released": recoverable(RELEASED),
  "send-replay-withdrawing": recoverable(RELEASED),
  "send-uncertain": recoverable(UNCERTAIN),
  "send-replay-refused": { draft: "kept", error: /was refused and was not delivered/ },
  "send-id-conflict": { draft: "kept", error: /already belongs to different content/ },
  "send-queue-full": { draft: "kept", error: /Queue full \(5 of 5\)/ },
  "send-acceptance-unverified": { draft: "kept", error: /cannot verify message acceptance/ },
  "send-files-claimed": accepted,
  "send-files-held": { ...accepted, phone: HELD },
  "send-files-queued": { ...accepted, phone: QUEUED, desktop: QUEUED, recoveryRead: true },
  "send-files-quota-pending": quota,
  "send-files-released": recoverable(RELEASED),
  "send-files-uncertain": recoverable(UNCERTAIN),
  "send-files-unsupported": { draft: "kept", error: /does not support native image input/ },
  "steer-running-turn": { draft: "cleared", phone: STEERED, desktop: STEERED },
  "steer-new-turn": { draft: "cleared", phone: NEW_TURN, desktop: NEW_TURN },
  "steer-replay-without-outcome": { draft: "cleared" },
  "steer-files-running-turn": { draft: "cleared", phone: STEERED, desktop: STEERED },
  "steer-uncertain": recoverable(UNCERTAIN),
  "steer-refused": { draft: "kept", error: /refused this steered message/, newId: true },
  "steer-files-refused": { draft: "kept", error: /refused this steered message/, newId: true },
};

function postedMessage(body: BodyInit) {
  return JSON.parse(String(body instanceof FormData ? body.get("message") : body));
}

function mountDelivery(phone: boolean) {
  const view = { error: null as string | null, notice: null as string | null };
  const spies = { acceptPrompt: vi.fn(), acceptSteer: vi.fn(async () => undefined), refreshRecovery: vi.fn() };
  // Stable across renders, like the state setters both shells pass.
  const shell = {
    phone, clearDraft: vi.fn(), setAttachmentError: vi.fn(),
    setError: (value: string | null) => { view.error = value; }, setNotice: (value: string | null) => { view.notice = value; },
  };
  const hook = renderHook(() => useInputDelivery(agentId, {
    ...spies, acceptPrompt: phone ? undefined : spies.acceptPrompt,
  }, shell));
  return { ...hook, ...spies, view };
}

const toasts = () => useUiStore.getState().toasts.map((toast) => toast.title);
const shells = [false, true];

it("has an expectation for every composer example", () => {
  expect(named(["send", "send_files", "steer", "steer_files"]).map((example) => example.name)).toEqual(Object.keys(composerCases));
});

it.each(named(["send", "send_files", "steer", "steer_files"]).flatMap((example) => shells.map((phone) => ({ name: example.name, phone, example }))))(
  "$name in the composer, phone=$phone",
  async ({ name, phone, example }) => {
    const expected = composerCases[name];
    const steer = example.operation.startsWith("steer");
    const files: DraftAttachment[] = example.operation.endsWith("_files")
      ? [{ id: "draft-file", name: "notes.txt", type: "text/plain", size: 5, blob: new Blob(["notes"]) }] : [];
    composeDraft(files);
    const post = vi.spyOn(globalThis, "fetch");
    server.use(http.post(`${path}/${steer ? "steer" : "prompt"}`, reply(example), { once: true }));

    const { result, view, acceptPrompt, acceptSteer, refreshRecovery, unmount } = mountDelivery(phone);
    await act(async () => result.current.deliver(text, files, steer));

    // A second submission has no handler, so the strict server reports it.
    expect(post).toHaveBeenCalledTimes(1);
    expect(postedMessage(post.mock.calls[0][1]!.body!)).toMatchObject({ request_id: requestId, text });
    expect(getChatDraft(agentId)).toBe(expected.draft === "kept" ? text : "");
    expect(await restoreAttachments(agentId)).toHaveLength(expected.draft === "kept" ? files.length : 0);
    if (expected.error) expect(view.error).toMatch(expected.error);
    else expect(view.error).toBeNull();
    expect(acceptPrompt).toHaveBeenCalledTimes(expected.projected && !phone ? 1 : 0);
    if (expected.projected && !phone) expect(acceptPrompt.mock.calls[0][0]).toEqual(example.body);
    expect(acceptSteer).toHaveBeenCalledTimes(steer && !expected.error ? 1 : 0);
    expect(refreshRecovery).toHaveBeenCalledTimes(expected.recoveryRead ? 1 : 0);
    if (phone) expect(view.notice).toBe(expected.phone ?? null);
    else if (expected.desktop) await waitFor(() => expect(toasts()).toEqual([expected.desktop]));
    else expect(toasts()).toEqual([]);
    const retry = result.current.retry;
    expect(retry ? (retry.retryable === false ? "blocked" : "exact") : undefined).toBe(expected.retry);
    if (expected.draft === "kept") {
      if (!expected.newId) expect(chatDraftRequestId(agentId)).toBe(requestId);
    }
    if (expected.newId) {
      // Reopen before retrying so an old saved receipt cannot mask the new ID.
      unmount();
      const reopened = mountDelivery(phone);
      server.use(http.post(`${path}/steer`, reply(example), { once: true }));
      await act(async () => reopened.result.current.deliver(text, await restoreAttachments(agentId), true));
      expect(post).toHaveBeenCalledTimes(2);
      const secondBody = post.mock.calls[1][1]!.body!;
      const message = postedMessage(secondBody);
      expect(message).toMatchObject({ request_id: expect.any(String), text });
      expect(message.request_id).not.toBe(requestId);
      if (files.length) expect((secondBody as FormData).get("file_0")).toMatchObject({ name: files[0].name, size: files[0].size });
    }
  },
);

it.each(shells.flatMap(phone => [408, 500, 504].map(status => ({ phone, status }))))(
  "reuses the text Steer ID after HTTP $status, phone=$phone",
  async ({ phone, status }) => {
    composeDraft([]);
    const post = vi.spyOn(globalThis, "fetch");
    server.use(http.post(`${path}/steer`, () => HttpResponse.json({
      error: { code: "internal", message: "cannot verify message acceptance" },
    }, { status })));
    const { result } = mountDelivery(phone);
    await act(async () => result.current.deliver(text, [], true));
    await act(async () => result.current.deliver(text, [], true));
    expect(post.mock.calls.map(([, init]) => postedMessage(init!.body!))).toEqual([
      { request_id: requestId, text }, { request_id: requestId, text },
    ]);
  },
);

it.each(shells)("preserves the newer draft's Steer ID after a late refusal, phone=%s", async phone => {
  composeDraft([]);
  const post = vi.spyOn(globalThis, "fetch");
  const refused = examples.find(example => example.name === "steer-refused")!;
  let newerId = "";
  server.use(http.post(`${path}/steer`, () => {
    setChatDraft(agentId, "A newer thought");
    newerId = chatDraftRequestId(agentId);
    return reply(refused)();
  }, { once: true }));
  const { result } = mountDelivery(phone);
  await act(async () => result.current.deliver(text, [], true));
  expect(getChatDraft(agentId)).toBe("A newer thought");
  expect(newerId).toBeTruthy();
  expect(newerId).not.toBe(requestId);
  server.use(http.post(`${path}/steer`, reply(refused), { once: true }));
  await act(async () => result.current.deliver("A newer thought", [], true));
  expect(post.mock.calls.map(([, init]) => postedMessage(init!.body!))).toEqual([
    { request_id: requestId, text }, { request_id: newerId, text: "A newer thought" },
  ]);
});

// Client-only: these are not server replies, so they have no shared example.
it.each(shells.flatMap((phone) => [
  { phone, name: "a lost reply", respond: () => HttpResponse.error() },
  { phone, name: "a server fault", respond: () => HttpResponse.json({ error: { code: "internal", message: "Unavailable" } }, { status: 500 }) },
  { phone, name: "a request timeout", respond: () => HttpResponse.json({}, { status: 408 }) },
  { phone, name: "files accepted without evidence", respond: () => HttpResponse.json({ accepted: true, agent_id: agentId, delivery: "sent", after_seq: 0 }, { status: 202 }) },
]))("keeps the exact retry after $name, phone=$phone", async ({ phone, respond }) => {
  const files = [{ id: "draft-file", name: "notes.txt", type: "text/plain", size: 5, blob: new Blob(["notes"]) }];
  composeDraft(files);
  server.use(http.post(`${path}/prompt`, respond, { once: true }));
  const { result, view, acceptPrompt } = mountDelivery(phone);
  await act(async () => result.current.deliver(text, files));
  expect(result.current.retry).toMatchObject({ requestId, text });
  expect(result.current.retry?.retryable).not.toBe(false);
  expect(getChatDraft(agentId)).toBe(text);
  expect(view.error).not.toBeNull();
  expect(acceptPrompt).not.toHaveBeenCalled();
});

it("keeps text typed while an accepted reply was on its way", async () => {
  setChatDraft(agentId, text);
  server.use(http.post(`${path}/prompt`, () => {
    setChatDraft(agentId, "A newer thought");
    return reply(examples.find((example) => example.name === "send-claimed")!)();
  }, { once: true }));
  const { result } = mountDelivery(true);
  await act(async () => result.current.deliver(text, []));
  expect(getChatDraft(agentId)).toBe("A newer thought");
});

const promotions: Record<string, { released?: boolean; refresh?: [string | undefined]; error?: RegExp; notice?: string }> = {
  "promote-running-turn": { released: true, notice: STEERED },
  "promote-new-turn": { released: true, notice: NEW_TURN },
  "promote-still-held": { refresh: [undefined], notice: HELD },
  "promote-stale-hold": { refresh: [undefined], error: /held message changed/ },
  "promote-uncertain": { refresh: ["held-1"], error: UNCERTAIN },
};

it.each(named(["promote"]).flatMap((example) => shells.map((phone) => ({ name: example.name, phone, example }))))(
  "$name from the held row, phone=$phone",
  async ({ name, phone, example }) => {
    const expected = promotions[name];
    setChatDraft(agentId, "Unrelated draft");
    const bodies: unknown[] = [];
    server.use(http.post(`${path}/steer`, async ({ request }) => {
      bodies.push(await request.json());
      return reply(example)();
    }, { once: true }));
    const { result, view, acceptSteer, refreshRecovery } = mountDelivery(phone);
    await act(async () => result.current.deliver("", [], true, { held: { id: "held-1", requestId, revision: 1 } }));
    expect(bodies).toEqual([{ text: "", request_id: requestId, held_id: "held-1", expected_revision: 1 }]);
    expect(getChatDraft(agentId)).toBe("Unrelated draft");
    expect(result.current.retry).toBeNull();
    if (expected.released) expect(acceptSteer).toHaveBeenCalledWith(example.body, "held-1");
    else expect(acceptSteer).not.toHaveBeenCalled();
    expect(refreshRecovery.mock.calls.map(([heldId]) => [heldId])).toEqual(
      expected.refresh && !(phone && name === "promote-stale-hold") ? [expected.refresh] : []);
    if (expected.error) expect(view.error).toMatch(expected.error);
    else expect(view.error).toBeNull();
    const notice = phone || name === "promote-still-held" ? view.notice : toasts()[0];
    expect(notice ?? undefined).toBe(expected.notice);
  },
);

function wrap(children: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}>{children}</QueryClientProvider>);
}

const RECOVERY = "Check recovery for this message’s delivery outcome.";
const queueCases: Record<string, string | undefined> = {
  "send-now-claimed": undefined,
  "send-now-waiting": undefined,
  "send-now-quota-pending": undefined,
  "send-now-released": RECOVERY,
  "send-now-uncertain": "This message may already have reached the agent. Inspect history; recover it only with a deliberate new Send.",
  "send-now-turn-active": "A turn is running. The oldest queued message sends when it ends, or Steer it in.",
  "send-now-stale-hold": "This queued message changed or is no longer pending. Refresh the queue and try again.",
  "promote-running-turn": undefined,
  "promote-new-turn": undefined,
  "promote-still-held": "This message was not steered. It is still queued.",
  "promote-stale-hold": "held message changed; reload before steering",
  "promote-uncertain": "This message may already have reached the agent. Inspect history; recover it only with a deliberate new Send.",
};

it.each(named(["send_now", "promote"]).flatMap((example) =>
  // Desktop steers the head from its own held row, tested above.
  (example.operation === "promote" ? [true] : shells).map((phone) => ({ name: example.name, phone, example }))))(
  "$name from the queue, phone=$phone",
  async ({ name, phone, example }) => {
    expect(Object.keys(queueCases)).toContain(name);
    const steer = example.operation === "promote";
    const entry: ChatQueueEntry = { held_id: "held-1", request_id: requestId, revision: 1, after_seq: 12, text, attachments: [], delivery: "held" };
    const snapshot = { agent_id: agentId, text, after_seq: 12, chat_queue: [entry] };
    setChatDraft(agentId, "Unrelated draft");
    const bodies: Record<string, unknown>[] = [];
    server.use(
      http.get(`${path}/prompt`, () => HttpResponse.json(snapshot)),
      http.post(`${path}/${steer ? "steer" : "prompt"}`, async ({ request }) => {
        bodies.push(await request.json() as Record<string, unknown>);
        return reply(example)();
      }, { once: true }),
    );
    wrap(<ChatQueue agentId={agentId} snapshot={snapshot} phone={phone} busy={steer} steerable={steer} quotaBlocked={!steer} />);
    const button = screen.getByRole("button", { name: steer ? "Steer" : "Send now" });
    fireEvent.click(button);
    await waitFor(() => expect(bodies).toHaveLength(1));
    await waitFor(() => expect(button).toBeEnabled());
    expect(bodies[0]).toMatchObject({ text: "", held_id: "held-1", expected_revision: 1, ...(!steer && { admit: "head" }) });
    expect(screen.queryByRole("alert")?.textContent).toBe(queueCases[name]);
    expect(getChatDraft(agentId)).toBe("Unrelated draft");
  },
);

const recoveryCases: Record<string, string | undefined> = {
  "recovery-claimed": undefined,
  "recovery-quota-pending": undefined,
  "recovery-released": "This send was released for recovery. Review the current offer.",
  "recovery-changed": "This recovered message is no longer available for this action. Refresh its delivery status.",
  "recovery-uncertain": "This message may already have reached the agent. Inspect history; recover it only with a deliberate new Send.",
};

it.each(named(["send_recovery"]).flatMap((example) => shells.map((phone) => ({ name: example.name, phone, example }))))(
  "$name from the recovery offer, phone=$phone",
  async ({ name, phone, example }) => {
    expect(Object.keys(recoveryCases)).toContain(name);
    const bodies: Record<string, unknown>[] = [];
    const onSettled = vi.fn();
    server.use(
      http.get(`${path}/prompt`, () => HttpResponse.json({ agent_id: agentId, text: "", after_seq: 0, recovery_status: "offered" })),
      http.post(`${path}/prompt`, async ({ request }) => {
        bodies.push(await request.json() as Record<string, unknown>);
        return reply(example)();
      }, { once: true }),
    );
    wrap(<RecoveryOffer agentId={agentId} recovery={{ text, request_id: "source-1", attachments: [] }} phone={phone} onSettled={onSettled} />);
    const button = screen.getByRole("button", { name: "Send recovered message" });
    fireEvent.click(button);
    await waitFor(() => expect(bodies).toHaveLength(1));
    await waitFor(() => expect(button).toBeEnabled());
    expect(bodies[0]).toMatchObject({ text, recovery_request_id: "source-1", attachment_ids: [] });
    expect(bodies[0].request_id).not.toBe("source-1");
    expect(screen.queryByRole("alert")?.textContent).toBe(recoveryCases[name]);
    expect(onSettled).toHaveBeenCalledTimes(recoveryCases[name] ? 0 : 1);
  },
);
