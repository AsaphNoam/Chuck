// TS-08.R189, FS-03.R81–R86: one ordered selection per agent, whatever changes it.
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import * as storage from "./attachments";
import { clearAttachmentDraftCacheForTests, removeAcceptedAttachments, touchAttachmentDraft, type DraftAttachment } from "./attachments";
import { chatDraftRevision, setChatDraft } from "./drafts";
import { useAttachmentDraft } from "./useAttachmentDraft";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  clearAttachmentDraftCacheForTests();
});

const file = (name: string) => new File([name], name, { type: "text/plain" });
const draft = (name: string): DraftAttachment => ({ id: name, name, type: "text/plain", size: 1, blob: new Blob([name]) });
const transfer = (...names: string[]) => ({ files: names.map(file) }) as unknown as DataTransfer;
const names = (files: DraftAttachment[]) => files.map((item) => item.name);
const mount = (agentId = "a_1", limits?: Parameters<typeof useAttachmentDraft>[1]) =>
  renderHook((id: string) => useAttachmentDraft(id, limits), { initialProps: agentId, wrapper: StrictMode });
const save = () => vi.spyOn(storage, "persistAttachments").mockResolvedValue(undefined);

function folder(name: string) {
  let finish!: () => void;
  const entry = { name, isDirectory: true, createReader: () => ({ readEntries: (done: (entries: unknown[]) => void) => { finish = () => done([]); } }) };
  return {
    transfer: { files: [new File([], name)], items: [{ kind: "file", getAsFile: () => null, webkitGetAsEntry: () => entry }] } as unknown as DataTransfer,
    finish: () => finish(),
    reading: () => typeof finish === "function",
  };
}

it("joins picks, a removal and another pick made before a render, each saved once", () => {
  const persist = save();
  const { result } = mount();
  const before = chatDraftRevision("a_1");
  act(() => {
    const api = result.current;
    api.add([file("one.txt")], "picker");
    api.add([file("two.txt")], "picker");
    api.remove(persist.mock.calls[0][1][0].id);
    api.add([file("three.txt")], "picker");
    api.remove("not-attached");
  });
  expect(names(result.current.files)).toEqual(["two.txt", "three.txt"]);
  expect(persist.mock.calls.map(([, files]) => names(files))).toEqual([["one.txt"], ["one.txt", "two.txt"], ["two.txt"], ["two.txt", "three.txt"]]);
  expect(chatDraftRevision("a_1") - before).toBe(4);
});

it("fills the remaining capacity and reports what did not fit", () => {
  save();
  const { result } = mount("a_1", { max_files: 2 } as Parameters<typeof useAttachmentDraft>[1]);
  act(() => result.current.add([file("one.txt")], "picker"));
  act(() => result.current.add([file("two.txt"), file("three.txt")], "picker"));
  expect(names(result.current.files)).toEqual(["one.txt", "two.txt"]);
  expect(result.current.error).toBe("A message can include up to 2 files.");
});

it("admits a folder prepared while the person typed and removed a file", async () => {
  save();
  const { result } = mount();
  act(() => result.current.add([file("old.txt"), file("kept.txt")], "picker"));
  const slow = folder("skill");
  act(() => result.current.drop(slow.transfer));
  await waitFor(() => expect(slow.reading()).toBe(true));
  act(() => { setChatDraft("a_1", "typed meanwhile"); result.current.remove(result.current.files[0].id); });
  slow.finish();
  await waitFor(() => expect(names(result.current.files)).toEqual(["kept.txt", "skill.zip"]));
  expect(result.current.readingDrops).toBe(false);
});

it("admits against files that an accepted Send has just removed", async () => {
  save();
  const { result } = mount();
  act(() => touchAttachmentDraft("a_1", [draft("sent.txt")]));
  await act(async () => {
    const cleanup = removeAcceptedAttachments("a_1", ["sent.txt"]).catch(() => undefined);
    await Promise.resolve();
    result.current.add([file("newer.txt")], "picker");
    await cleanup;
  });
  expect(names(result.current.files)).toEqual(["newer.txt"]);
});

it("keeps a change published while saved files were restoring", async () => {
  touchAttachmentDraft("a_1", [draft("saved.txt")]);
  let restore!: (files: DraftAttachment[]) => void;
  vi.spyOn(storage, "restoreAttachments").mockReturnValue(new Promise((resolve) => { restore = resolve; }));
  const { result } = mount();
  expect(result.current.ready).toBe(false);
  act(() => result.current.add([file("early.txt")], "picker"));
  expect(result.current.error).toBe(storage.ATTACHMENT_RESTORE_NOTICE);
  act(() => { touchAttachmentDraft("a_1", [draft("saved.txt"), draft("other-pane.txt")]); });
  await act(async () => restore([draft("saved.txt")]));
  expect(result.current.ready).toBe(true);
  expect(names(result.current.files)).toEqual(["saved.txt", "other-pane.txt"]);
});

it("keeps sending blocked after a failed restore", async () => {
  touchAttachmentDraft("a_1", [draft("saved.txt")]);
  vi.spyOn(storage, "restoreAttachments").mockRejectedValue(new Error("Unreadable"));
  const { result } = mount();
  await waitFor(() => expect(result.current.error).toMatch(/could not be restored/));
  act(() => result.current.add([file("new.txt")], "picker"));
  expect(result.current).toMatchObject({ ready: false, files: [], error: expect.stringMatching(/could not be restored/) });
});

it.each(["result", "error"])("ignores a restore %s for an agent that was replaced", async (kind) => {
  touchAttachmentDraft("a_1", [draft("first-agent.txt")]);
  let finish!: () => void;
  vi.spyOn(storage, "restoreAttachments").mockImplementation(() => new Promise((resolve, reject) => {
    finish = kind === "result" ? () => resolve([draft("first-agent.txt")]) : () => reject(new Error("Unreadable"));
  }));
  const { result, rerender } = mount();
  rerender("a_2");
  await act(async () => finish());
  expect(result.current).toMatchObject({ files: [], ready: true, error: null });
});

it("leaves a replaced agent's folder, files and save error with that agent", async () => {
  let failSave!: () => void;
  const persist = vi.spyOn(storage, "persistAttachments").mockImplementation(() => new Promise((_, reject) => { failSave = () => reject(new Error("Full")); }));
  const seen: [string, string[]][] = [];
  const { result, rerender } = renderHook((id: string) => {
    const api = useAttachmentDraft(id);
    seen.push([id, names(api.files)]);
    return api;
  }, { initialProps: "a_1" });
  act(() => result.current.add([file("first.txt")], "picker"));
  const slow = folder("late");
  act(() => result.current.drop(slow.transfer));
  await waitFor(() => expect(slow.reading()).toBe(true));
  rerender("a_2");
  await act(async () => { slow.finish(); failSave(); });
  expect(result.current).toMatchObject({ files: [], ready: true, error: null, readingDrops: false, dropErrors: [] });
  expect(seen.filter(([id, files]) => id === "a_2" && files.length)).toEqual([]);
  expect(persist).toHaveBeenCalledTimes(1);
  rerender("a_1");
  await waitFor(() => expect(names(result.current.files)).toEqual(["first.txt"]));
});

it("separates a storage failure from a file that could not be read", async () => {
  vi.spyOn(storage, "persistAttachments").mockRejectedValue(new Error("Full"));
  const { result } = mount();
  act(() => result.current.drop({ files: [], items: [{ kind: "file", getAsFile: () => null }] } as unknown as DataTransfer));
  await waitFor(() => expect(result.current.dropErrors).toEqual(["A dropped item could not be read, so it was not attached."]));
  expect(result.current.error).toBeNull();
  act(() => result.current.drop(transfer("kept.txt")));
  await waitFor(() => expect(result.current.error).toBe(storage.attachmentErrorForStorage()));
  expect(result.current.dropErrors).toEqual([]);
  expect(names(result.current.files)).toEqual(["kept.txt"]);
});

const indexKey = "chuck-chat-draft-index";
function rejectIndexWrites() {
  const write = Storage.prototype.setItem;
  return vi.spyOn(Storage.prototype, "setItem").mockImplementation(function (this: Storage, key, value) {
    if (key === indexKey) throw new DOMException("Full", "QuotaExceededError");
    write.call(this, key, value);
  });
}

// TS-08.R123/R189, INV §§1/8: the page keeps what the browser refused to index.
it("recovers files and their warning after returning when the draft index could not be saved", async () => {
  save();
  rejectIndexWrites();
  const first = mount();
  act(() => first.result.current.add([file("one.txt")], "picker"));
  expect(first.result.current.error).toBe(storage.attachmentErrorForStorage());
  first.unmount();
  const { result } = mount();
  await waitFor(() => expect(names(result.current.files)).toEqual(["one.txt"]));
  expect(result.current).toMatchObject({ ready: true, error: storage.attachmentErrorForStorage() });
  act(() => result.current.add([file("two.txt")], "paste"));
  act(() => result.current.add([file("two.txt")], "picker"));
  expect(names(result.current.files)).toEqual(["one.txt", "two.txt"]);
});

it("keeps the twenty newest drafts when the index cannot be saved", async () => {
  save();
  touchAttachmentDraft("a_saved", [draft("saved.txt")]);
  const blocked = rejectIndexWrites();
  for (let n = 1; n <= 20; n++) touchAttachmentDraft(`a_${n}`, [draft(`${n}.txt`)]);
  expect(storage.hasPersistedAttachmentDraft("a_saved")).toBe(false);
  expect(storage.hasPersistedAttachmentDraft("a_1")).toBe(true);
  touchAttachmentDraft("a_21", [draft("21.txt")]);
  const { result, rerender } = mount("a_1");
  expect(result.current).toMatchObject({ files: [], ready: true, error: null });
  rerender("a_2");
  await waitFor(() => expect(names(result.current.files)).toEqual(["2.txt"]));
  blocked.mockRestore();
  touchAttachmentDraft("a_21", [draft("21.txt")]);
  expect(Object.keys(JSON.parse(localStorage.getItem(indexKey)!)).sort()).toEqual(
    Array.from({ length: 20 }, (_, n) => `a_${n + 2}`).sort());
});

it("does not bring back a draft removed while the index could not be saved", () => {
  save();
  touchAttachmentDraft("a_1", [draft("one.txt")]);
  rejectIndexWrites();
  touchAttachmentDraft("a_1", []);
  const { result } = mount();
  expect(result.current).toMatchObject({ files: [], ready: true, error: null });
});

// TS-08.R189, INV §§1/5/23: a warning belongs to the selection that failed.
it("drops a failed write's warning once a later selection was saved", async () => {
  const writes: { resolve: () => void; reject: (reason: Error) => void }[] = [];
  vi.spyOn(storage, "persistAttachments").mockImplementation(() => new Promise((resolve, reject) => { writes.push({ resolve, reject }); }));
  const { result } = mount();
  act(() => result.current.add([file("one.txt")], "picker"));
  act(() => result.current.add([file("two.txt")], "picker"));
  await act(async () => { writes[0].reject(new Error("Full")); });
  expect(result.current.error).toBeNull();
  await act(async () => { writes[1].resolve(); });
  expect(result.current.error).toBeNull();
  await act(async () => { result.current.add([file("three.txt")], "picker"); writes[2].reject(new Error("Full")); });
  expect(result.current.error).toBe(storage.attachmentErrorForStorage());
  await act(async () => { result.current.remove(result.current.files[2].id); writes[3].resolve(); });
  expect(result.current.error).toBeNull();
});

it("shows a failed write only on the agent whose current files it left unsaved", async () => {
  const fail: (() => void)[] = [];
  vi.spyOn(storage, "persistAttachments").mockImplementation(() => new Promise((_, reject) => { fail.push(() => reject(new Error("Full"))); }));
  const { result, rerender } = mount();
  act(() => result.current.add([file("one.txt")], "picker"));
  rerender("a_2");
  rerender("a_1");
  await waitFor(() => expect(names(result.current.files)).toEqual(["one.txt"]));
  act(() => result.current.add([file("two.txt")], "picker"));
  await act(async () => fail[0]());
  expect(result.current.error).toBeNull();
  rerender("a_2");
  await act(async () => fail[1]());
  expect(result.current.error).toBeNull();
  rerender("a_1");
  await waitFor(() => expect(result.current.error).toBe(storage.attachmentErrorForStorage()));
});

it("reports a refused file together with a storage failure", () => {
  save();
  rejectIndexWrites();
  const { result } = mount("a_1", { max_files: 1 } as Parameters<typeof useAttachmentDraft>[1]);
  act(() => result.current.add([file("one.txt"), file("two.txt")], "picker"));
  expect(result.current.error).toBe(`A message can include up to 1 files. ${storage.attachmentErrorForStorage()}`);
});

it.each(["index", "bytes"])("flushes the draft index on typing after a failed %s write", async (failure) => {
  const persist = save();
  if (failure === "bytes") persist.mockRejectedValue(new Error("Full"));
  const blocked = rejectIndexWrites();
  const first = mount();
  await act(async () => first.result.current.add([file("kept.txt")], "picker"));
  expect(first.result.current.error).toBe(storage.attachmentErrorForStorage());

  blocked.mockRestore();
  act(() => { setChatDraft("a_1", "keep this text too"); });
  expect(JSON.parse(localStorage.getItem(indexKey)!).a_1).toMatchObject({ attachments: true, text: true });
  const warning = failure === "bytes" ? storage.attachmentErrorForStorage() : null;
  expect(first.result.current.error).toBe(warning);
  first.unmount();
  const { result } = mount();
  await waitFor(() => expect(names(result.current.files)).toEqual(["kept.txt"]));
  expect(result.current.error).toBe(warning);
});

it.each(["before", "after"])("clears the warning with its files when Send is accepted %s the write fails", async (order) => {
  let fail!: () => void;
  vi.spyOn(storage, "persistAttachments").mockImplementation(() => new Promise((_, reject) => { fail = () => reject(new Error("Full")); }));
  const { result } = mount();
  act(() => result.current.add([file("sent.txt")], "picker"));
  const accept = () => removeAcceptedAttachments("a_1", [result.current.files[0].id]).catch(() => undefined);
  await act(async () => { if (order === "before") await accept(); else fail(); });
  await act(async () => { if (order === "before") fail(); else await accept(); });
  expect(result.current).toMatchObject({ files: [], error: null });
});
