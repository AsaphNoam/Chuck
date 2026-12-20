import React from "react";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import { listFollowUps, type FollowUp, type FollowUpSource } from "../../api/followUps";
import { FollowUpsPanel, matchingSourceLine, sourceConversationPath } from "./FollowUpsPanel";
import { FollowUpCaptureDialog } from "./FollowUpCaptureDialog";
import { useAgentStore } from "../../store/agentStore";
import { MemoryRouter } from "react-router-dom";
import { useFollowUpSource } from "./useFollowUpSource";
import type { TranscriptEvent } from "../../api/types";

const source: FollowUpSource = { source_id: "source-1", ordinal: 0, label: "Evidence", kind: "passage", excerpt: "exact saved passage", seq_from: 9 };
const item = (id: string, origin = "other", status: "open" | "resolved" = "open"): FollowUp => ({
  item_id: id, collection_id: "collection", origin_agent_id: origin, origin_name: origin,
  revision: 1, status, title: id, description: "", created_by: "human", created_at: "", updated_at: "",
  generation: { state: "completed" }, sources: [source],
});
const server = setupServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { cleanup(); server.resetHandlers(); useAgentStore.setState({ agents: {}, hydrated: false }); });
afterAll(() => server.close());

it("loads the 201st item and resolved history before filtering a chat", async () => {
  const cursors: Array<string | null> = [];
  server.use(http.get("/api/follow-ups", ({ request }) => {
    const after = new URL(request.url).searchParams.get("after");
    cursors.push(after);
    return HttpResponse.json({ collection: { collection_id: "collection", project: "proj", title: "Proj" }, open_total: 201, open_counts: { other: 200, target: 1 },
      items: after ? [item("item-201", "target"), item("past decision", "target", "resolved")] : Array.from({ length: 200 }, (_, i) => item(`item-${i}`)),
      ...(after ? {} : { next_after: "item-199" }),
    });
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><FollowUpsPanel project="proj" origin={{ agent_id: "target", name: "Target" }} variant="tab" /></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "Load more follow-ups" }));
  expect(await screen.findByText("item-201")).toBeTruthy();
  expect(screen.getByText("open", { exact: false, selector: ".follow-ups-count" })).toHaveTextContent("1 open");
  expect(screen.getByText("Resolved (1)")).toBeTruthy();
  expect(screen.getByText("past decision")).toBeTruthy();
  expect(cursors).toEqual([null, "item-199"]);
});

it("keeps the retained collection scope on every page", async () => {
  const scopes: string[] = [];
  server.use(http.get("/api/follow-ups", ({ request }) => {
    const params = new URL(request.url).searchParams;
    scopes.push(params.get("collection") || "");
    return HttpResponse.json({ collection: {}, open_counts: {}, open_total: 0, items: [], ...(params.has("after") ? {} : { next_after: "last" }) });
  }));
  const first = await listFollowUps("collection:retained");
  await listFollowUps("collection:retained", { after: first.next_after });
  expect(scopes).toEqual(["retained", "retained"]);
});

it("offers later open items as targets for adding evidence", async () => {
  const statuses: Array<string | null> = [];
  server.use(http.get("/api/follow-ups", ({ request }) => {
    const params = new URL(request.url).searchParams;
    statuses.push(params.get("status"));
    return HttpResponse.json({
      collection: {}, open_counts: { other: 2 }, open_total: 2,
      ...(params.has("after") ? { items: [item("later")] } : { items: [item("first")], next_after: "first" }),
    });
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}>
    <FollowUpCaptureDialog onClose={() => {}} request={{ project: "proj", originAgentId: "other", selection: source.excerpt, source }} />
  </QueryClientProvider>);
  Element.prototype.scrollIntoView ??= () => undefined;
  fireEvent.click(await screen.findByRole("combobox", { name: "Add to" }));
  fireEvent.click(await screen.findByRole("button", { name: "Load more follow-ups" }));
  expect(await screen.findByRole("option", { name: /later/ })).toBeInTheDocument();
  expect(statuses).toEqual(["open", "open"]);
});

it("retains a pinned event locator when opening an archived origin", () => {
  useAgentStore.setState({ hydrated: true, agents: {} });
  const path = sourceConversationPath(item("item-1"), source);
  expect(path).toContain("/archive/other?");
  expect(new URL(path, "http://localhost").searchParams.get("followUpSeq")).toBe("9");
});

it("relocates an edited file only when the saved excerpt has a unique match", () => {
  const file = { ...source, kind: "file" as const, path: "notes.md", line_from: 1, line_to: 1 };
  expect(matchingSourceLine("inserted\nexact saved passage\n", file)).toBe(2);
  expect(matchingSourceLine("inserted\nexact saved passage\n", { ...file, line_to: 2 })).toBe(2);
  expect(matchingSourceLine("changed passage\n", file)).toBeUndefined();
  expect(matchingSourceLine("inserted\nexact saved passage\nexact saved passage", file)).toBeUndefined();
});

it("shows saved evidence instead of jumping to an edited file's stale line", async () => {
  const open = vi.fn();
  server.use(
    http.get("/api/follow-ups", () => HttpResponse.json({ collection: {}, open_counts: { other: 1 }, open_total: 1, items: [{ ...item("file follow-up"), sources: [{ ...source, kind: "file", path: "notes.md", line_from: 1 }] }] })),
    http.get("/api/sessions/other/file", () => HttpResponse.json({ content: "replacement content" })),
    http.get("/api/follow-ups/:item/sources/:source/match", () => HttpResponse.json({ source_id: "source-1", state: "unverified" })),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><FollowUpsPanel project="proj" variant="project" onOpenSource={open} /></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "Evidence · notes.md:1" }));
  expect(await screen.findByText("exact saved passage")).toBeTruthy();
  expect(open).not.toHaveBeenCalled();
});

function RetainedReader({ events }: { events: TranscriptEvent[] }) {
  const reference = useFollowUpSource(events, true);
  return <>{reference.notice}<p>Revealed event: {reference.reveal?.seq ?? "none"}</p><div data-seq="9">exact saved passage</div></>;
}

const matchRoute = (state: string) => http.get("/api/follow-ups/item-1/sources/source-1/match", () => HttpResponse.json({ source_id: "source-1", state }));

function renderReader(url: string, events: TranscriptEvent[], sourceOverride: FollowUpSource = source) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  server.use(http.get("/api/follow-ups/item-1", () => HttpResponse.json({ ...item("item-1"), sources: [sourceOverride] })));
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[url]}>
    <RetainedReader events={events} />
  </MemoryRouter></QueryClientProvider>);
}

it("reveals a pinned event in the retained reader only after an exact source match", async () => {
  server.use(matchRoute("exact"));
  renderReader("/archive/other?followUpSeq=9&followUpItem=item-1&followUpSource=source-1", [{ seq: 9 } as TranscriptEvent]);
  expect(screen.getByText("Revealed event: none")).toBeTruthy();
  expect(await screen.findByText("Revealed event: 9")).toBeTruthy();
  expect(screen.queryByRole("status")).toBeNull();
});

it("loads the retained excerpt when a pinned event is missing", async () => {
  server.use(matchRoute("missing"));
  renderReader("/archive/other?followUpSeq=10&followUpItem=item-1&followUpSource=source-1", []);
  expect(await screen.findByRole("blockquote")).toHaveTextContent("exact saved passage");
  expect(screen.getByText("The saved passage could not be matched in this conversation.")).toBeTruthy();
});

// ARCH-POST028-8: an Edit removed part of a multi-event passage while its first
// event survives. Both the live and archived readers keep the saved evidence
// instead of claiming the surviving first event as the source.
for (const route of ["/agent/other", "/archive/other"]) {
  it(`keeps saved evidence for a partly superseded passage in ${route}`, async () => {
    server.use(matchRoute("superseded"));
    renderReader(`${route}?followUpSeq=9&followUpItem=item-1&followUpSource=source-1`, [{ seq: 9 } as TranscriptEvent], { ...source, seq_to: 11 });
    expect(await screen.findByRole("blockquote")).toHaveTextContent("exact saved passage");
    expect(screen.getByText(/replaced by an Edit/)).toBeTruthy();
    expect(screen.getByText("Revealed event: none")).toBeTruthy();
  });
}

it("refuses a link whose event is not the saved source's start", async () => {
  server.use(matchRoute("exact"));
  renderReader("/agent/other?followUpSeq=10&followUpItem=item-1&followUpSource=source-1", [{ seq: 9 } as TranscriptEvent, { seq: 10 } as TranscriptEvent]);
  expect(await screen.findByRole("blockquote")).toHaveTextContent("exact saved passage");
  expect(screen.getByText("Revealed event: none")).toBeTruthy();
});

it("shows saved evidence when a file source's path now names another file", async () => {
  const open = vi.fn();
  const read = vi.fn();
  server.use(
    http.get("/api/follow-ups", () => HttpResponse.json({ collection: {}, open_counts: { other: 1 }, open_total: 1, items: [{ ...item("file follow-up"), sources: [{ ...source, kind: "file", path: "notes.md", line_from: 1 }] }] })),
    http.get("/api/follow-ups/:item/sources/:source/match", () => HttpResponse.json({ source_id: "source-1", state: "moved" })),
    http.get("/api/sessions/other/file", () => { read(); return HttpResponse.json({ content: "exact saved passage" }); }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><FollowUpsPanel project="proj" variant="project" onOpenSource={open} /></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "Evidence · notes.md:1" }));
  expect(await screen.findByText(/no longer names the file/)).toBeTruthy();
  expect(open).not.toHaveBeenCalled();
  expect(read).not.toHaveBeenCalled();
});

// ARCH-POST028-17 (TS-16.R4): while loaded items formulate, progress reads
// select at most 50 of exactly those items, rotating through them, instead of
// re-reading every loaded page; the pages are read once more when one settles,
// even if it is the 51st formulating item.
it("polls the loaded formulating items in bounded rotating selections instead of every loaded page", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    let settled = false;
    const reads = { first: 0, later: 0, progress: [] as string[][] };
    const formulating = Array.from({ length: 51 }, (_, i) => `f-${String(i).padStart(2, "0")}`);
    const current = (id: string): FollowUp => ({ ...item(id), generation: { state: settled && id === "f-50" ? "completed" : "running" } });
    server.use(http.get("/api/follow-ups", ({ request }) => {
      const params = new URL(request.url).searchParams;
      const page = { collection: {}, open_counts: { other: 201 }, open_total: 201 };
      const selected = params.get("items");
      if (selected) {
        const ids = selected.split(",");
        reads.progress.push(ids);
        return HttpResponse.json({ ...page, items: ids.map(current) });
      }
      if (params.has("after")) {
        reads.later++;
        return HttpResponse.json({ ...page, items: [item("later item")] });
      }
      reads.first++;
      return HttpResponse.json({ ...page, items: formulating.map(current), next_after: "f-50" });
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><FollowUpsPanel project="proj" variant="project" /></QueryClientProvider>);
    fireEvent.click(await screen.findByRole("button", { name: "Load more follow-ups" }));
    expect(await screen.findByText("later item")).toBeTruthy();
    await vi.advanceTimersByTimeAsync(4000);
    expect(reads.progress.length).toBeGreaterThanOrEqual(2);
    expect(reads.progress.every((ids) => ids.length <= 50)).toBe(true);
    expect(new Set(reads.progress.flat())).toEqual(new Set(formulating));
    expect({ first: reads.first, later: reads.later }).toEqual({ first: 1, later: 1 });
    settled = true;
    await vi.advanceTimersByTimeAsync(4000);
    await vi.waitFor(() => expect(reads.first).toBe(2));
    expect(reads.later).toBe(2);
  } finally {
    vi.useRealTimers();
  }
});

it("reads the item's exact evidence to show sources beyond the list's first ones", async () => {
  const listed = Array.from({ length: 20 }, (_, i) => ({ ...source, source_id: `s${i}`, ordinal: i, seq_from: i + 1, label: `Source ${i}` }));
  const all = [...listed, { ...source, source_id: "s20", ordinal: 20, seq_from: 21, label: "Source 20" }];
  server.use(
    http.get("/api/follow-ups", () => HttpResponse.json({ collection: {}, open_counts: { other: 1 }, open_total: 1, items: [{ ...item("many sources"), item_id: "item-1", source_count: 21, sources: listed }] })),
    http.get("/api/follow-ups/item-1", () => HttpResponse.json({ ...item("many sources"), item_id: "item-1", source_count: 21, sources: all })),
  );
  const open = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><FollowUpsPanel project="proj" variant="project" onOpenSource={open} /></QueryClientProvider>);
  expect(screen.queryByRole("button", { name: /Source 20 ·/ })).toBeNull();
  fireEvent.click(await screen.findByRole("button", { name: "Show all 21 sources" }));
  fireEvent.click(await screen.findByRole("button", { name: /^Source 20 ·/ }));
  expect(open).toHaveBeenCalledWith(expect.objectContaining({ item_id: "item-1" }), expect.objectContaining({ source_id: "s20" }));
  expect(screen.queryByRole("button", { name: /Show all/ })).toBeNull();
});

it("matches a listed file source against the item's exact excerpt, not its shortened list copy", async () => {
  const open = vi.fn();
  const exact = "line one\nline two of the exact saved passage";
  server.use(
    http.get("/api/follow-ups", () => HttpResponse.json({ collection: {}, open_counts: { other: 1 }, open_total: 1, items: [{ ...item("file follow-up"), item_id: "item-1", source_count: 1,
      sources: [{ ...source, kind: "file", path: "notes.md", line_from: 1, excerpt: "line one\nline", excerpt_truncated: true }] }] })),
    http.get("/api/follow-ups/item-1", () => HttpResponse.json({ ...item("file follow-up"), item_id: "item-1", source_count: 1, sources: [{ ...source, kind: "file", path: "notes.md", line_from: 1, excerpt: exact }] })),
    http.get("/api/follow-ups/:item/sources/:source/match", () => HttpResponse.json({ source_id: "source-1", state: "exact" })),
    http.get("/api/sessions/other/file", () => HttpResponse.json({ content: `preface\n${exact}\nafter` })),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><FollowUpsPanel project="proj" variant="project" onOpenSource={open} /></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "Evidence · notes.md:1" }));
  await vi.waitFor(() => expect(open).toHaveBeenCalled());
  expect(open.mock.calls[0][1]).toMatchObject({ excerpt: exact, line_from: 2, line_to: 3 });
});
