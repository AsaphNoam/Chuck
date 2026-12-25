import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// Two browser tabs share localStorage and the IndexedDB draft record but not
// module state. Each tab here is a fresh module graph over one in-memory
// record store standing in for the shared IndexedDB object store.
type Shared = {
  records: Map<string, unknown>;
  failWrite?: boolean;
  dispatch?: (request: RequestInit) => Promise<unknown>;
  admission?: "accepted" | "refused";
  acknowledge?: (requestId: string, token: string) => Promise<unknown>;
};
const shared = (globalThis as unknown as { __sharedDrafts: Shared }).__sharedDrafts ??= { records: new Map() };

vi.mock("./attachments", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./attachments")>();
  const store = (globalThis as unknown as { __sharedDrafts: Shared }).__sharedDrafts;
  const clone = <T,>(value: T): T => value === undefined ? value : structuredClone(value);
  return {
    ...actual,
    readChatDraftRecord: async (agentId: string) => clone(store.records.get(`chat:${agentId}`)),
    updateChatDraftRecord: async <T,>(agentId: string, update: (record: T | undefined) => T) => {
      if (store.failWrite) {
        store.failWrite = false;
        throw new Error("Injected draft transaction failure");
      }
      const next = update(clone(store.records.get(`chat:${agentId}`) as T | undefined));
      if (next !== undefined) store.records.set(`chat:${agentId}`, clone(next));
      return next;
    },
    removeAcceptedAttachments: async () => undefined,
    deleteChatDraftRecord: async (agentId: string) => { store.records.delete(`chat:${agentId}`); },
  };
});

vi.mock("../../api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/client")>()),
  dispatchPrompt: async (_agentId: string, request: RequestInit) =>
    (globalThis as unknown as { __sharedDrafts: Shared }).__sharedDrafts.dispatch!(request),
  getDraftAdmission: async () =>
    (globalThis as unknown as { __sharedDrafts: Shared }).__sharedDrafts.admission ?? "unresolved",
  settleDraftHandoff: async (_agentId: string, requestId: string, token: string) =>
    (globalThis as unknown as { __sharedDrafts: Shared }).__sharedDrafts.acknowledge?.(requestId, token),
}));

type Tab = {
  drafts: typeof import("./drafts");
  queue: typeof import("./queueDraft");
  useInputDelivery: typeof import("./useInputDelivery").useInputDelivery;
  shown: string[];
};

async function openTab(agentId?: string): Promise<Tab> {
  vi.resetModules();
  const tab = {
    drafts: await import("./drafts"),
    queue: await import("./queueDraft"),
    useInputDelivery: (await import("./useInputDelivery")).useInputDelivery,
    shown: [] as string[],
  };
  if (agentId) {
    tab.drafts.subscribeChatDraft(agentId, (text) => tab.shown.push(text));
    tab.drafts.activateQueueDraftStorage(agentId, (error) => { throw error; });
    await settle(tab, agentId);
  }
  return tab;
}

// Waits for the tab's queued draft writes to finish.
async function settle(tab: Tab, agentId: string) {
  await tab.queue.refreshTrackedSends(agentId);
}

const stored = (agentId: string) => shared.records.get(`chat:${agentId}`) as
  { pieces: { text: string }[]; sends: unknown[]; slots: unknown[] } | undefined;
const storedText = (agentId: string) => stored(agentId)?.pieces.map((piece) => piece.text).join("") ?? "";

beforeEach(() => {
  localStorage.clear();
  shared.records.clear();
  shared.failWrite = false;
  shared.dispatch = undefined;
  shared.admission = undefined;
  shared.acknowledge = undefined;
});
afterEach(() => vi.restoreAllMocks());

describe("shared chat draft ownership (FS-03.R36/R133, TS-08.R186)", () => {
  function mountDelivery(tab: Tab, agentId: string) {
    const setAttachmentError = vi.fn();
    const hook = renderHook(() => tab.useInputDelivery(agentId, {
      acceptSteer: vi.fn(), refreshRecovery: vi.fn(),
    }, { clearDraft: vi.fn(), setError: vi.fn(), setNotice: vi.fn(), setAttachmentError }));
    return { ...hook, setAttachmentError };
  }

  it("keeps another tab's save when ordinary acceptance cleanup fails", async () => {
    const id = "cleanup-failure";
    const a = await openTab(id);
    const b = await openTab(id);
    a.drafts.setChatDraft(id, "Original");
    await settle(a, id);
    const { result, setAttachmentError } = mountDelivery(a, id);
    shared.dispatch = async () => {
      b.drafts.setChatDraft(id, "Another tab's edit");
      await settle(b, id);
      shared.failWrite = true;
      return { delivery: "sent" };
    };
    await act(async () => result.current.deliver("Original", []));
    expect(setAttachmentError).toHaveBeenLastCalledWith(expect.stringContaining("draft could not be cleared"));
    expect(storedText(id)).toBe("Another tab's edit");
    expect((await openTab(id)).drafts.getChatDraft(id)).toBe("Another tab's edit");
  });

  it.each([false, true])("retries a managed attachment Send with its original draft revision, newer draft=%s", async (newer) => {
    const id = "retry-revision";
    const a = await openTab(id);
    a.drafts.setChatDraft(id, "Original");
    await settle(a, id);
    const { result } = mountDelivery(a, id);
    const files = [{ id: "note", name: "note.txt", type: "text/plain", size: 4, blob: new Blob(["note"]) }];
    shared.dispatch = async () => { throw new Error("Lost response"); };
    await act(async () => result.current.deliver("Original", files));
    const pending = result.current.retry!;
    expect(pending.draftMark).toBeDefined();
    if (newer) {
      const b = await openTab(id);
      b.drafts.setChatDraft(id, "Original!");
      await settle(b, id);
      b.drafts.setChatDraft(id, "Original");
      await settle(b, id);
    }
    const dispatch = vi.fn(async (_request: RequestInit) => ({ delivery: "sent", attachment_delivery: "submitted" }));
    shared.dispatch = dispatch;
    const restored = { ...pending, revision: -1 };
    await act(async () => result.current.deliver(restored.text, restored.files, restored.steer, { retry: restored }));
    const body = dispatch.mock.calls[0][0].body as FormData;
    expect(JSON.parse(String(body.get("message"))).request_id).toBe(pending.requestId);
    expect(result.current.retry).toBeNull();
    expect(storedText(id)).toBe(newer ? "Original" : "");
  });

  // TRACKED-QUEUE-NOTICE-1 (FS-03.R48/R50): resent withdrawn text is
  // acknowledged like any other accepted Send, on its first try or a retry.
  it.each([
    { phone: false, retried: false }, { phone: false, retried: true },
    { phone: true, retried: false }, { phone: true, retried: true },
  ])("acknowledges withdrawn text that waits for the assignment (phone=$phone, retried=$retried)", async ({ phone, retried }) => {
    const id = "withdrawn-resend";
    const tab = await openTab(id);
    const { useUiStore } = await import("../../store/uiStore");
    await tab.queue.storeWithdrawnDraft(id, {
      handoff_token: "hand_1", handoff_expires_at: new Date(Date.now() + 60_000).toISOString(),
      message: { request_id: "original", text: "Withdrawn text" },
    } as Parameters<typeof tab.queue.storeWithdrawnDraft>[1]);
    const setQueuedNotice = vi.fn();
    const { result } = renderHook(() => tab.useInputDelivery(id, {
      acceptSteer: vi.fn(), refreshRecovery: vi.fn(),
    }, { phone, clearDraft: vi.fn(), setError: vi.fn(), setNotice: vi.fn(), setQueuedNotice, setAttachmentError: vi.fn() }));
    let sentId = "";
    const queued = async (request: RequestInit) => {
      sentId = JSON.parse(String(request.body)).request_id;
      return { delivery: "queued", request_id: sentId };
    };
    shared.dispatch = retried ? async () => { throw new Error("Lost response"); } : queued;
    await act(async () => result.current.deliver("Withdrawn text", []));
    if (retried) {
      expect(result.current.trackedSends).toHaveLength(1);
      expect(setQueuedNotice).not.toHaveBeenCalled();
      shared.dispatch = queued;
      await act(async () => result.current.retryTracked(result.current.trackedSends[0]));
    }
    expect(storedText(id)).toBe("");
    expect(stored(id)?.sends).toEqual([]);
    if (phone) expect(setQueuedNotice.mock.calls).toEqual([[sentId]]);
    else await vi.waitFor(() => expect(useUiStore.getState().toasts.map((toast) => toast.title))
      .toEqual(["Queued — it will be delivered when the agent's assignment continues."]));
    if (!phone) expect(setQueuedNotice).not.toHaveBeenCalled();
  });

  // CHAT-QUEUE-1: tab A's accepted ordinary Send clears only what it sent.
  it("keeps another tab's newer draft and later withdrawal when an ordinary Send is accepted", async () => {
    const a = await openTab("a_x");
    a.drafts.setChatDraft("a_x", "First tab sends this.");
    await settle(a, "a_x");
    const prepared = await a.queue.reserveQueuedSend("a_x", "First tab sends this.", [], "tracked-id", "ordinary-id");
    expect(prepared?.send).toBeUndefined();
    expect(prepared?.mark).toBeDefined();

    // While A's reply is held, tab B saves newer text.
    const b = await openTab("a_x");
    b.drafts.setChatDraft("a_x", "Second tab writes this after admission.");
    await settle(b, "a_x");
    expect(storedText("a_x")).toBe("Second tab writes this after admission.");

    // A's reply arrives; A had not edited since its Send.
    await expect(a.drafts.clearSentChatDraft("a_x", "First tab sends this.", prepared!.mark)).resolves.toBe(false);
    expect(storedText("a_x")).toBe("Second tab writes this after admission.");
    // A's composer follows the surviving shared draft instead of clearing it.
    expect(a.shown.at(-1)).toBe("Second tab writes this after admission.");

    // A later withdrawal joins it once, and both survive a reload.
    await b.queue.storeWithdrawnDraft("a_x", {
      handoff_token: "hand_1", handoff_expires_at: new Date(Date.now() + 60_000).toISOString(),
      message: { request_id: "later", text: "Withdrawn later." },
    } as Parameters<typeof b.queue.storeWithdrawnDraft>[1]);
    expect(storedText("a_x")).toBe("Withdrawn later.\n\nSecond tab writes this after admission.");
    const reloaded = await openTab("a_x");
    expect(reloaded.shown.at(-1)).toBe("Withdrawn later.\n\nSecond tab writes this after admission.");
  });

  it("clears the sent draft when no other tab changed it", async () => {
    const a = await openTab("a_solo");
    a.drafts.setChatDraft("a_solo", "Only tab sends this.");
    await settle(a, "a_solo");
    const prepared = await a.queue.reserveQueuedSend("a_solo", "Only tab sends this.", [], "tracked-id", "ordinary-id");
    await expect(a.drafts.clearSentChatDraft("a_solo", "Only tab sends this.", prepared!.mark)).resolves.toBe(true);
    expect(storedText("a_solo")).toBe("");
    expect(a.shown.at(-1)).toBe("");
    const reloaded = await openTab("a_solo");
    expect(reloaded.drafts.getChatDraft("a_solo")).toBe("");
  });

  // CHAT-QUEUE-4: eviction from a tab that never opened the draft.
  it("evicts durable text from a tab that never opened it, keeping unresolved Sends and slots", async () => {
    const first = await openTab("a_old");
    first.drafts.setChatDraft("a_old", "This oldest draft should be evicted.");
    await settle(first, "a_old");
    shared.records.set("chat:a_old", {
      ...(stored("a_old") as object),
      sends: [{ requestId: "unresolved-send", draftId: "d", revision: 1, pieces: [{ text: "pending" }], files: [] }],
      slots: [{ token: "hand_2", requestId: "withdrawn", expires: Date.now() + 60_000, text: "slot text", draftId: "d" }],
    });

    const other = await openTab();
    for (let i = 1; i <= 20; i++) {
      other.drafts.setChatDraft(`a_new${i}`, `Newer draft ${i}`);
    }
    await vi.waitFor(() => expect(storedText("a_old")).toBe(""));
    expect(stored("a_old")?.sends).toHaveLength(1);
    expect(stored("a_old")?.slots).toHaveLength(1);

    const reopened = await openTab();
    reopened.queue.openQueuedDraft("a_old", reopened.drafts.getChatDraft("a_old"), (text) => reopened.shown.push(text), () => undefined);
    await vi.waitFor(() => expect(stored("a_old")?.slots).toHaveLength(0));
    expect(reopened.shown.join("|")).not.toContain("This oldest draft should be evicted.");
  });

  it("keeps a same-text newer revision and a withdrawal committed before the reply", async () => {
    const a = await openTab("a_same");
    a.drafts.setChatDraft("a_same", "Same words.");
    await settle(a, "a_same");
    const prepared = await a.queue.reserveQueuedSend("a_same", "Same words.", [], "tracked-id", "ordinary-id");
    const b = await openTab("a_same");
    b.drafts.setChatDraft("a_same", "Same words!");
    await settle(b, "a_same");
    b.drafts.setChatDraft("a_same", "Same words.");
    await settle(b, "a_same");
    await b.queue.storeWithdrawnDraft("a_same", {
      handoff_token: "hand_3", handoff_expires_at: new Date(Date.now() + 60_000).toISOString(),
      message: { request_id: "withdrawn", text: "Withdrawn first." },
    } as Parameters<typeof b.queue.storeWithdrawnDraft>[1]);
    await expect(a.drafts.clearSentChatDraft("a_same", "Withdrawn first.\n\nSame words.", prepared!.mark)).resolves.toBe(false);
    await expect(a.drafts.clearSentChatDraft("a_same", "Same words.", prepared!.mark)).resolves.toBe(false);
    expect(storedText("a_same")).toBe("Withdrawn first.\n\nSame words.");
  });

  it("never clears a managed draft without the submitted identity", async () => {
    const a = await openTab("a_nomark");
    a.drafts.setChatDraft("a_nomark", "Steered text.");
    await settle(a, "a_nomark");
    await expect(a.drafts.clearSentChatDraft("a_nomark", "Steered text.", undefined)).resolves.toBe(false);
    const mark = await a.queue.markQueuedDraft("a_nomark", "Steered text.");
    const b = await openTab("a_nomark");
    b.drafts.setChatDraft("a_nomark", "Steered text. More");
    await settle(b, "a_nomark");
    b.drafts.setChatDraft("a_nomark", "Steered text.");
    await settle(b, "a_nomark");
    await expect(a.drafts.clearSentChatDraft("a_nomark", "Steered text.", mark)).resolves.toBe(false);
    expect(storedText("a_nomark")).toBe("Steered text.");
  });

  // A stale tab's Send must not write its old view over another tab's save,
  // an eviction or a clear; it shows the durable draft instead.
  it("refuses a Send from a stale view without writing it back", async () => {
    const a = await openTab("a_stale");
    a.drafts.setChatDraft("a_stale", "Old view X.");
    await settle(a, "a_stale");
    const b = await openTab("a_stale");
    b.drafts.setChatDraft("a_stale", "Newer Y.");
    await settle(b, "a_stale");
    const prepared = await a.queue.reserveQueuedSend("a_stale", "Old view X.", [], "tracked-id", "ordinary-id");
    expect(prepared?.request).toBeUndefined();
    expect(storedText("a_stale")).toBe("Newer Y.");
    expect(a.shown.at(-1)).toBe("Newer Y.");
  });

  it("keeps a real edit saved last from a stale tab, as required by FS-03.A103", async () => {
    const a = await openTab("a_edit");
    a.drafts.setChatDraft("a_edit", "Original");
    await settle(a, "a_edit");
    const b = await openTab("a_edit");
    b.drafts.setChatDraft("a_edit", "Other tab's save");
    await settle(b, "a_edit");
    a.drafts.setChatDraft("a_edit", "My last edit");
    await settle(a, "a_edit");
    expect((await openTab("a_edit")).drafts.getChatDraft("a_edit")).toBe("My last edit");
  });

  it("does not resurrect text evicted while another tab still shows it", async () => {
    const a = await openTab("a_open");
    a.drafts.setChatDraft("a_open", "Evicted while open.");
    await settle(a, "a_open");
    const b = await openTab();
    for (let i = 1; i <= 20; i++) b.drafts.setChatDraft(`a_more${i}`, `More ${i}`);
    await vi.waitFor(() => expect(storedText("a_open")).toBe(""));
    const prepared = await a.queue.reserveQueuedSend("a_open", "Evicted while open.", [], "tracked-id", "ordinary-id");
    expect(prepared?.request).toBeUndefined();
    expect(storedText("a_open")).toBe("");
    expect(a.shown.at(-1)).toBe("");
  });

  it("removes a deleted conversation's shared draft from a tab that never opened it", async () => {
    const a = await openTab("a_gone");
    a.drafts.setChatDraft("a_gone", "Draft of a deleted chat.");
    await settle(a, "a_gone");
    const other = await openTab();
    other.drafts.removeChatDraft("a_gone");
    await vi.waitFor(() => expect(stored("a_gone")).toBeUndefined());
  });

  it("does not recreate a deleted conversation through a queued save", async () => {
    const a = await openTab("a_removed");
    a.drafts.setChatDraft("a_removed", "Saved text");
    await settle(a, "a_removed");
    a.drafts.setChatDraft("a_removed", "Pending save");
    a.drafts.removeChatDraft("a_removed");
    await vi.waitFor(() => expect(stored("a_removed")).toBeUndefined());
    expect(a.drafts.getChatDraft("a_removed")).toBe("");
  });

  const withdrawn = {
    handoff_token: "hand_1", handoff_expires_at: new Date(Date.now() + 600_000).toISOString(),
    message: { request_id: "original", text: "Withdrawn text" },
  } as Parameters<Tab["queue"]["storeWithdrawnDraft"]>[1];

  // TS-08.R186/R188: a lost reply is not a refusal, even after a reload.
  it.each(["accepted", "refused"] as const)("holds an unresolved tracked Send across reload until it is %s", async (admission) => {
    const id = "tracked-reload";
    const tab = await openTab(id);
    await tab.queue.storeWithdrawnDraft(id, withdrawn);
    const dispatch = vi.fn(async (_request: RequestInit) => { throw new Error("Lost response"); });
    shared.dispatch = dispatch;
    const first = mountDelivery(tab, id);
    await act(async () => first.result.current.deliver("Withdrawn text", []));
    const sentId = JSON.parse(String(dispatch.mock.calls[0][0].body)).request_id;
    first.unmount();

    const reloaded = await openTab(id);
    const second = mountDelivery(reloaded, id);
    expect(second.result.current.trackedSends.map((send) => send.requestId)).toEqual([sentId]);
    expect(reloaded.drafts.getChatDraft(id)).toBe("");
    expect(dispatch).toHaveBeenCalledTimes(1);

    shared.admission = admission;
    await act(async () => second.result.current.checkTracked());
    expect(second.result.current.trackedSends).toEqual([]);
    expect(storedText(id)).toBe(admission === "refused" ? "Withdrawn text" : "");
    await act(async () => second.result.current.checkTracked());
    expect(reloaded.drafts.getChatDraft(id)).toBe(admission === "refused" ? "Withdrawn text" : "");
    expect(dispatch).toHaveBeenCalledTimes(1);
  });

  it("applies withdrawn text once when the acknowledgement reply is lost or late", async () => {
    const id = "late-acknowledgement";
    const acknowledged: string[][] = [];
    let answerLate!: () => void;
    shared.acknowledge = (...exact) => {
      acknowledged.push(exact);
      return new Promise<void>((resolve) => { answerLate = resolve; });
    };
    const first = await openTab(id);
    const late = first.queue.storeWithdrawnDraft(id, withdrawn);
    await vi.waitFor(() => expect(acknowledged).toHaveLength(1));
    expect(storedText(id)).toBe("");
    expect(stored(id)?.slots).toHaveLength(1);

    shared.acknowledge = async (...exact) => { acknowledged.push(exact); };
    const reloaded = await openTab(id);
    await vi.waitFor(() => expect(storedText(id)).toBe("Withdrawn text"));
    expect(acknowledged).toEqual([["original", "hand_1"], ["original", "hand_1"]]);
    reloaded.drafts.setChatDraft(id, "Withdrawn text, edited");
    await settle(reloaded, id);

    answerLate();
    await late;
    expect(storedText(id)).toBe("Withdrawn text, edited");
  });
});
