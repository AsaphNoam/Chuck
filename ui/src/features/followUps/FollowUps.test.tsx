import React from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import type { FollowUp, FollowUpRevisit } from "../../api/followUps";
import type { AgentState, TranscriptEvent } from "../../api/types";
import { useAgentStore } from "../../store/agentStore";
import { followUpCapture } from "../../components/chat/TranscriptView";
import { FollowUpsPanel, sourceConversationPath } from "./FollowUpsPanel";
import { FollowUpCaptureDialog } from "./FollowUpCaptureDialog";
import { FollowUpRevisitDialog } from "./FollowUpRevisitDialog";
import { RetainedFollowUps } from "./RetainedFollowUps";
import { ProjectFollowUpsDialog } from "./ProjectFollowUpsDialog";

// FS-23.R1–R5 / TS-16.R9–R10 desktop behaviour over the /api/follow-ups contract.

const item = (over: Partial<FollowUp>): FollowUp => ({
  item_id: "fu-1", collection_id: "col-1", origin_agent_id: "a1", origin_name: "Alpha", revision: 1,
  status: "open", title: "Decide the cache policy", description: "Why: eviction is unbounded.",
  created_by: "human", created_at: "2026-12-10T10:00:00Z", updated_at: "2026-12-10T10:00:00Z",
  generation: { state: "completed" }, sources: [], ...over,
});

let items: FollowUp[] = [];
let creates: Array<Record<string, unknown>> = [];
let patches: Array<{ id: string; body: Record<string, unknown> }> = [];
let createFailures = 0;
let patchConflict: FollowUp | null = null;
let revisits: Array<Record<string, unknown>> = [];
let unsettled: FollowUpRevisit[] = [];
let discarded: string[] = [];
let listQueries: string[] = [];
let roster: string[] | undefined;

const receipt = (over: Partial<FollowUpRevisit>): FollowUpRevisit => ({
  collection_id: "col-1", request_id: "rv-1", item_ids: ["fu-1"], instructions: "", target_kind: "new",
  target_agent_id: "a_new", body: "", state: "launched", created_at: "", updated_at: "", ...over,
});

const server = setupServer(
  http.get("/api/follow-ups/collections", () => HttpResponse.json({ collections: [
    { collection_id: "fc_now", project: "proj", title: "Proj", created_at: "2026-12-10T10:00:00Z", active: true, open_total: 0, item_total: 2 },
    { collection_id: "fc_old", project: "proj", title: "Old Proj", created_at: "2026-11-01T10:00:00Z", active: false, open_total: 1, item_total: 1 },
    { collection_id: "fc_empty", project: "gone", title: "Gone", created_at: "2026-10-01T10:00:00Z", active: false, open_total: 0, item_total: 0 },
  ] })),
  http.get("/api/follow-ups", ({ request }) => { listQueries.push(new URL(request.url).search); return HttpResponse.json({
    collection: { collection_id: "col-1", project: "proj", title: "Proj" }, items,
    open_counts: {}, open_total: items.filter((i) => i.status === "open").length,
    ...(roster ? { origin_agents: roster } : {}),
  }); }),
  http.post("/api/follow-ups", async ({ request }) => {
    const body = await request.json() as Record<string, unknown>;
    creates.push(body);
    if (createFailures > 0) {
      createFailures--;
      return HttpResponse.json({ error: { code: "internal", message: "Chuck could not save the follow-up." } }, { status: 503 });
    }
    return HttpResponse.json(item({ item_id: "fu-new", title: "", generation: { state: "pending" } }), { status: 201 });
  }),
  http.patch("/api/follow-ups/:id", async ({ request, params }) => {
    const body = await request.json() as Record<string, unknown>;
    patches.push({ id: String(params.id), body });
    if (patchConflict) {
      const current = patchConflict;
      patchConflict = null;
      return HttpResponse.json({ error: { code: "conflict", message: "This follow-up changed since you loaded it.", details: { code: "revision_conflict", current } } }, { status: 409 });
    }
    return HttpResponse.json(item({ revision: 2, ...body }));
  }),
  http.get("/api/follow-ups/revisits", () => HttpResponse.json({ collection_id: "col-1", revisits: unsettled })),
  http.post("/api/follow-ups/revisits", async ({ request }) => {
    const body = await request.json() as Record<string, unknown>;
    revisits.push(body);
    return HttpResponse.json(receipt({ state: "delivered", request_id: String(body.request_id) }));
  }),
  http.delete("/api/follow-ups/revisits/:id", ({ params }) => {
    discarded.push(String(params.id));
    unsettled = [];
    return HttpResponse.json(receipt({ state: "discarded" }));
  }),
  // The New agent settings form reads the catalogue; these tests never launch.
  http.get("/api/*", () => HttpResponse.json({ error: { code: "not_found", message: "not mocked" } }, { status: 404 })),
);

beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
  items = [];
  creates = [];
  patches = [];
  revisits = [];
  unsettled = [];
  discarded = [];
  listQueries = [];
  roster = undefined;
  createFailures = 0;
  patchConflict = null;
  useAgentStore.setState({ agents: {} });
});
afterAll(() => server.close());

const wrap = (node: React.ReactNode) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<MemoryRouter><QueryClientProvider client={client}>{node}</QueryClientProvider></MemoryRouter>);
};

const agent = (id: string, name: string, over: Partial<AgentState> = {}) =>
  ({ agent_id: id, name, project: "proj", interface: "chat", state: "idle", running: true, archived: false, ...over }) as AgentState;

describe("Follow-ups tab", () => {
  it("lists only this chat's items, shows formulation in progress, and keeps resolved items in history", async () => {
    items = [
      item({ item_id: "fu-1" }),
      item({ item_id: "fu-2", title: "", generation: { state: "running" }, capture_selection: "the pinned passage" }),
      item({ item_id: "fu-3", origin_agent_id: "a2", title: "Someone else's" }),
      item({ item_id: "fu-4", status: "resolved", title: "Settled earlier" }),
    ];
    wrap(<FollowUpsPanel project="proj" origin={{ agent_id: "a1", name: "Alpha" }} variant="tab" />);
    expect(await screen.findByText("Decide the cache policy")).toBeInTheDocument();
    expect(screen.getByText("open", { exact: false, selector: ".follow-ups-count" })).toHaveTextContent("2 open");
    expect(screen.queryByText("Someone else's")).toBeNull();
    expect(screen.getByText("Formulating…")).toBeInTheDocument();
    expect(screen.getByText("the pinned passage")).toBeInTheDocument();
    expect(screen.getByText("Resolved (1)")).toBeInTheDocument();
  });

  it("resolves with the expected revision and keeps an edit draft on conflict", async () => {
    items = [item({})];
    wrap(<FollowUpsPanel project="proj" origin={{ agent_id: "a1", name: "Alpha" }} variant="tab" />);
    fireEvent.click(await screen.findByRole("button", { name: "Resolve" }));
    await waitFor(() => expect(patches).toHaveLength(1));
    expect(patches[0].body).toMatchObject({ status: "resolved", expected_revision: 1 });

    patchConflict = item({ revision: 3, title: "Agent's newer title" });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "My title" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/Changed since you opened it.*Agent's newer title/)).toBeInTheDocument();
    expect(screen.getByLabelText("Title")).toHaveValue("My title");
    const firstRequest = patches[1].body.request_id;
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(patches).toHaveLength(3));
    expect(patches[2].body).toMatchObject({ title: "My title", expected_revision: 3 });
    expect(patches[2].body.request_id).not.toBe(firstRequest);
  });

  it("offers Retry on a failed formulation", async () => {
    items = [item({ title: "", generation: { state: "failed", error: "The provider is at its usage limit." } })];
    wrap(<FollowUpsPanel project="proj" origin={{ agent_id: "a1", name: "Alpha" }} variant="tab" />);
    expect(await screen.findByRole("alert")).toHaveTextContent(/usage limit\. The capture is saved\./);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(patches[0]?.body).toMatchObject({ retry: true, expected_revision: 1 }));
  });
});

describe("Project follow-ups", () => {
  // FS-23.A5: existing items only, grouped by origin with project-wide items first;
  // a running chat without items has no group.
  it("groups existing items by origin, with project-wide items first and no empty agent groups", async () => {
    items = [
      item({ item_id: "fu-1" }),
      item({ item_id: "fu-2", origin_agent_id: "gone", origin_name: "Retired chat", title: "Old thread" }),
      item({ item_id: "fu-3", origin_agent_id: "", origin_name: "", title: "Pick a licence", generation: { state: "none" } }),
    ];
    wrap(<FollowUpsPanel project="proj" origins={[{ agent_id: "a1", name: "Alpha" }, { agent_id: "a9", name: "Idle helper" }]} variant="project" />);
    expect(await screen.findByRole("heading", { name: "Retired chat" })).toBeInTheDocument();
    expect(screen.getAllByRole("heading").map((h) => h.textContent)).toEqual(["Project", "Alpha", "Retired chat"]);
    expect(screen.queryByRole("heading", { name: "Idle helper" })).toBeNull();
    // New follow-up inside a group is offered only where it can be attributed.
    const project = screen.getByRole("heading", { name: "Project" }).closest(".follow-ups-group")!;
    const retired = screen.getByRole("heading", { name: "Retired chat" }).closest(".follow-ups-group")!;
    expect(within(project as HTMLElement).getByRole("button", { name: "New follow-up" })).toBeInTheDocument();
    expect(within(retired as HTMLElement).queryByRole("button", { name: "New follow-up" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("says when the project has no follow-ups and still offers New follow-up", async () => {
    wrap(<FollowUpsPanel project="proj" origins={[]} variant="project" />);
    expect(await screen.findByText("No follow-ups in this project yet.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New follow-up" })).toBeEnabled();
  });

  it("attributes a new item explicitly to a running chat or the entire project", async () => {
    wrap(<FollowUpsPanel project="proj" origins={[{ agent_id: "a1", name: "Alpha" }]} variant="project" />);
    fireEvent.click(await screen.findByRole("button", { name: "New follow-up" }));
    const attribute = screen.getByLabelText("Attribute to");
    expect([...(attribute as HTMLSelectElement).options].map((o) => o.text)).toEqual(["Choose an agent or the project…", "Entire project", "Alpha"]);
    const create = screen.getByRole("button", { name: "Create follow-up" });
    expect(create).toBeDisabled();

    fireEvent.change(attribute, { target: { value: "a1" } });
    fireEvent.change(screen.getByLabelText("Thought"), { target: { value: "Check licence terms" } });
    fireEvent.click(create);
    await waitFor(() => expect(creates[0]).toMatchObject({ origin_agent_id: "a1", input: "Check licence terms", project: "proj" }));

    fireEvent.click(await screen.findByRole("button", { name: "New follow-up" }));
    fireEvent.change(screen.getByLabelText("Attribute to"), { target: { value: "" } });
    expect(screen.queryByLabelText("Thought")).toBeNull();
    expect(screen.getByRole("button", { name: "Create follow-up" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Pick a licence" } });
    fireEvent.click(screen.getByRole("button", { name: "Create follow-up" }));
    await waitFor(() => expect(creates[1]).toEqual({ request_id: expect.any(String), project: "proj", title: "Pick a licence" }));
  });

  // PROJECT-FU-1: eligibility changes while the form is open.
  it("blocks saving when the chosen chat stops while the form is open, keeping the text", async () => {
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha") } });
    wrap(<ProjectFollowUpsDialog projectId="proj" title="Proj" onClose={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "New follow-up" }));
    fireEvent.change(screen.getByLabelText("Attribute to"), { target: { value: "a1" } });
    fireEvent.change(screen.getByLabelText("Thought"), { target: { value: "Check licence terms" } });
    act(() => useAgentStore.setState({ agents: { a1: agent("a1", "Alpha", { running: false }) } }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Alpha can no longer take new follow-ups here");
    const attribute = screen.getByLabelText("Attribute to") as HTMLSelectElement;
    expect(attribute.value).toBe("a1");
    expect(attribute.selectedOptions[0].text).toBe("Alpha (not available)");
    expect(screen.getByLabelText("Thought")).toHaveValue("Check licence terms");
    const create = screen.getByRole("button", { name: "Create follow-up" });
    expect(create).toBeDisabled();
    fireEvent.submit(create.closest("form")!);
    expect(creates).toHaveLength(0);

    // Choosing Entire project explicitly keeps the text as its description.
    fireEvent.change(attribute, { target: { value: "" } });
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Pick a licence" } });
    fireEvent.click(screen.getByRole("button", { name: "Create follow-up" }));
    await waitFor(() => expect(creates[0]).toEqual({ request_id: expect.any(String), project: "proj", title: "Pick a licence", description: "Check licence terms" }));
  });

  it("asks for a new attribution when a group's chat stops while its form is open", async () => {
    items = [item({ item_id: "fu-1" })];
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha") } });
    wrap(<ProjectFollowUpsDialog projectId="proj" title="Proj" onClose={() => {}} />);
    const group = (await screen.findByRole("heading", { name: "Alpha" })).closest(".follow-ups-group") as HTMLElement;
    fireEvent.click(within(group).getByRole("button", { name: "New follow-up" }));
    expect(within(group).queryByLabelText("Attribute to")).toBeNull();
    fireEvent.change(within(group).getByLabelText("Thought"), { target: { value: "Group thought" } });
    act(() => useAgentStore.setState({ agents: { a1: agent("a1", "Alpha", { running: false }) } }));

    expect(await within(group).findByRole("alert")).toHaveTextContent("Alpha can no longer take new follow-ups here");
    expect(within(group).queryByRole("button", { name: "New follow-up" })).toBeNull();
    expect(within(group).getByRole("button", { name: "Create follow-up" })).toBeDisabled();
    expect(within(group).getByLabelText("Thought")).toHaveValue("Group thought");
    expect((within(group).getByLabelText("Attribute to") as HTMLSelectElement).value).toBe("a1");
  });

  // PROJECT-FU-2: a running chat retained from a replaced definition with the
  // same slug is not in this incarnation's roster.
  it("offers only running chats in the project's current roster", async () => {
    roster = ["a1"];
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha"), old: agent("old", "Old chat") } });
    wrap(<ProjectFollowUpsDialog projectId="proj" title="Proj" onClose={() => {}} />);
    await waitFor(() => expect(listQueries.length).toBeGreaterThan(0));
    fireEvent.click(await screen.findByRole("button", { name: "New follow-up" }));
    await waitFor(() => expect([...(screen.getByLabelText("Attribute to") as HTMLSelectElement).options].map((o) => o.text))
      .toEqual(["Choose an agent or the project…", "Entire project", "Alpha"]));
  });

  // PROJECT-FU-3: the draft belongs to its form, not to the group's items.
  it("keeps a group's unfinished draft when its last open item is resolved", async () => {
    items = [item({ item_id: "fu-1" })];
    server.use(http.patch("/api/follow-ups/:id", async ({ request }) => {
      const body = await request.json() as Record<string, unknown>;
      patches.push({ id: "fu-1", body });
      items = [item({ item_id: "fu-1", status: "resolved", revision: 2 })];
      return HttpResponse.json(items[0]);
    }));
    wrap(<FollowUpsPanel project="proj" origins={[{ agent_id: "a1", name: "Alpha" }]} variant="project" />);
    const group = (await screen.findByRole("heading", { name: "Alpha" })).closest(".follow-ups-group") as HTMLElement;
    fireEvent.click(within(group).getByRole("button", { name: "New follow-up" }));
    fireEvent.change(within(group).getByLabelText("Thought"), { target: { value: "Unfinished thought" } });
    fireEvent.click(within(group).getByRole("button", { name: "Resolve" }));

    expect(await screen.findByText("Resolved (1)")).toBeInTheDocument();
    expect(screen.getByLabelText("Thought")).toHaveValue("Unfinished thought");
    expect(screen.getByRole("button", { name: "Create follow-up" })).toBeEnabled();
  });

  it("opens a file source in its chat's reader", () => {
    const source = { source_id: "s", ordinal: 1, label: "File selection", kind: "file" as const, excerpt: "x", agent_id: "a2", path: "src/a b.ts", line_from: 4, line_to: 9 };
    expect(sourceConversationPath(item({}), source)).toBe("/agent/a2?file=src%2Fa+b.ts&fileLine=4");
  });
});

describe("Follow-up capture", () => {
  it("creates with Create focused, keeping selection, annotation instruction and note separate", async () => {
    wrap(<FollowUpCaptureDialog onClose={() => {}} request={{
      project: "proj", originAgentId: "a1", selection: "cache eviction is unbounded", annotationInstruction: "measure first",
      source: { kind: "annotation", label: "Annotation", excerpt: "cache eviction is unbounded", agent_id: "a1", seq_from: 7, seq_to: 7 },
    }} />);
    const create = screen.getByRole("button", { name: "Create follow-up" });
    expect(create).toHaveFocus();
    fireEvent.change(screen.getByLabelText("Instructions (optional)"), { target: { value: "after the release" } });
    createFailures = 1;
    fireEvent.click(create);
    expect(await screen.findByRole("alert")).toHaveTextContent(/selection and note are kept/);
    expect(screen.getByLabelText("Instructions (optional)")).toHaveValue("after the release");
    fireEvent.click(create);
    await waitFor(() => expect(creates).toHaveLength(2));
    expect(creates[1]).toEqual({
      request_id: creates[0].request_id, origin_agent_id: "a1", selection: "cache eviction is unbounded",
      instruction: "measure first", input: "after the release",
      sources: [{ kind: "annotation", label: "Annotation", excerpt: "cache eviction is unbounded", agent_id: "a1", seq_from: 7, seq_to: 7 }],
    });
  });

  it("adds the selection as another source of an existing item, keeping its original capture", async () => {
    items = [item({ revision: 4 })];
    const source = { kind: "file" as const, label: "File selection", excerpt: "maxEntries = 0", agent_id: "a2", path: "cache.go", line_from: 10, line_to: 12 };
    wrap(<FollowUpCaptureDialog onClose={() => {}} request={{ project: "proj", originAgentId: "a2", selection: "maxEntries = 0", source }} />);
    Element.prototype.scrollIntoView ??= () => undefined;
    fireEvent.click(await screen.findByLabelText("Add to"));
    fireEvent.click(await screen.findByRole("option", { name: /Decide the cache policy/ }));
    expect(screen.queryByLabelText("Instructions (optional)")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Add source" }));
    await waitFor(() => expect(patches).toHaveLength(1));
    expect(patches[0]).toMatchObject({ id: "fu-1", body: { expected_revision: 4, add_sources: [source] } });
    expect(creates).toHaveLength(0);
  });

  // ARCH-POST028-6 (FS-23.R4, TS-16.R5/R6): the chosen target is kept when it
  // leaves the open list; resolving it elsewhere is reported as a conflict and
  // never turns the capture into a new follow-up.
  it("keeps a chosen target that was resolved elsewhere and shows the conflict without creating", async () => {
    items = [item({ revision: 4 })];
    const source = { kind: "file" as const, label: "File selection", excerpt: "maxEntries = 0", agent_id: "a2", path: "cache.go", line_from: 10, line_to: 12 };
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<MemoryRouter><QueryClientProvider client={client}>
      <FollowUpCaptureDialog onClose={() => {}} request={{ project: "proj", originAgentId: "a2", selection: "maxEntries = 0", source }} />
    </QueryClientProvider></MemoryRouter>);
    Element.prototype.scrollIntoView ??= () => undefined;
    fireEvent.click(await screen.findByLabelText("Add to"));
    fireEvent.click(await screen.findByRole("option", { name: /Decide the cache policy/ }));
    // Resolved elsewhere: the refetched open list no longer has it.
    items = [];
    patchConflict = item({ revision: 5, status: "resolved" });
    await client.refetchQueries();
    await waitFor(() => expect(listQueries.length).toBeGreaterThan(1));
    fireEvent.click(screen.getByRole("button", { name: "Add source" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/no longer open/);
    expect(patches).toHaveLength(1);
    expect(patches[0]).toMatchObject({ id: "fu-1", body: { expected_revision: 4, add_sources: [source] } });
    expect(creates).toHaveLength(0);
    expect(screen.getByText("maxEntries = 0")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add source" })).toBeDisabled();
  });

  it("copies an annotation batch's instructions without consuming it", () => {
    const event = {
      seq: 12, kind: "annotation", overall_instruction: "Then summarize.",
      annotations: [{ excerpt: "line one", instruction: "Rename this" }, { excerpt: "line two", instruction: "" }],
    } as unknown as TranscriptEvent;
    const request = followUpCapture("proj", "a1", event, null);
    expect(request).toMatchObject({ selection: "line one\n\nline two", annotationInstruction: "Rename this\nThen summarize." });
    expect(request.source).toMatchObject({ kind: "annotation", seq_from: 12, agent_id: "a1" });
    const passage = followUpCapture("proj", "a1", { seq: 3, kind: "agent_message", text: "whole message" } as unknown as TranscriptEvent, "  part  ");
    expect(passage).toMatchObject({ selection: "  part  ", source: { kind: "passage", label: "Selected passage", excerpt: "  part  ", seq_from: 3 } });
  });

  it("preserves exact selected whitespace and passages beyond the annotation excerpt limit", () => {
    const selected = `  ${"x".repeat(2504)}  `;
    const request = followUpCapture("proj", "a1", { seq: 4, kind: "agent_message", text: "ignored message" } as unknown as TranscriptEvent, selected);
    expect(request.selection).toBe(selected);
    expect(request.source.excerpt).toBe(selected);
    expect(request.refusal).toBeUndefined();
  });

  it("refuses a passage beyond the persisted capture byte limit without clipping it", () => {
    const selected = "é".repeat(30_000) + "x";
    const request = followUpCapture("proj", "a1", { seq: 5, kind: "agent_message", text: "ignored message" } as unknown as TranscriptEvent, selected);
    expect(request.selection).toBe(selected);
    expect(request.source.excerpt).toBe(selected);
    expect(request.refusal).toMatch(/60,000-byte follow-up capture limit/);
  });

  it("shows an oversized exact capture and disables saving", () => {
    const selected = "x".repeat(60_001);
    const request = followUpCapture("proj", "a1", { seq: 5, kind: "agent_message", text: "ignored message" } as unknown as TranscriptEvent, selected);
    wrap(<FollowUpCaptureDialog onClose={() => {}} request={request} />);
    expect(screen.getByRole("alert")).toHaveTextContent(/60,000-byte follow-up capture limit/);
    expect(screen.getByRole("button", { name: "Create follow-up" })).toBeDisabled();
    expect(screen.getByText(selected)).toBeInTheDocument();
    expect(creates).toHaveLength(0);
  });
});

describe("Revisit", () => {
  it("requires one explicit recipient for items from several chats and sends one command without changing status", async () => {
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha"), a2: agent("a2", "Beta"), a3: agent("a3", "Gamma") } });
    let closed: boolean | null = null;
    wrap(<FollowUpRevisitDialog project="proj" items={[item({}), item({ item_id: "fu-2", origin_agent_id: "a2", origin_name: "Beta", revision: 4 })]}
      onClose={(sent) => { closed = sent; }} />);
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("radio", { name: /Source agent/ })).toBeDisabled();
    expect(within(dialog).getByText(/several chats/)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("radio", { name: /Another agent/ }));
    expect(within(dialog).getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Recipient"), { target: { value: "a3" } });
    fireEvent.change(within(dialog).getByLabelText(/Instructions/), { target: { value: "Pick one" } });
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.change(within(dialog).getByLabelText("Recipient"), { target: { value: "" } });
    expect(within(dialog).getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Recipient"), { target: { value: "a3" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(closed).toBe(true));
    expect(revisits).toHaveLength(1);
    expect(revisits[0]).toMatchObject({
      target: { kind: "agent", agent_id: "a3" }, instructions: "Pick one",
      items: [{ item_id: "fu-1", expected_revision: 1 }, { item_id: "fu-2", expected_revision: 4 }],
    });
    expect(patches).toHaveLength(0);
  });

  // ARCH-POST028-4 (TS-16.R11): a revision conflict shows the current items,
  // and Edit draft resends against their refreshed revisions.
  it("refreshes the selected items after a revision conflict so Edit draft sends the current revisions", async () => {
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha") } });
    let conflicts = 1;
    server.use(http.post("/api/follow-ups/revisits", async ({ request }) => {
      const body = await request.json() as Record<string, unknown>;
      revisits.push(body);
      if (conflicts-- > 0) {
        return HttpResponse.json({ error: { code: "conflict", message: "A selected follow-up changed since you opened Revisit.",
          details: { code: "revision_conflict", items: [item({ revision: 3, title: "Decide the cache policy, revised" })] } } }, { status: 409 });
      }
      return HttpResponse.json(receipt({ state: "delivered", request_id: String(body.request_id) }));
    }));
    let closed: boolean | null = null;
    wrap(<FollowUpRevisitDialog project="proj" items={[item({})]} onClose={(sent) => { closed = sent; }} />);
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Decide the cache policy, revised")).toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "Edit draft" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(closed).toBe(true));
    expect(revisits).toHaveLength(2);
    expect(revisits[0]).toMatchObject({ items: [{ item_id: "fu-1", expected_revision: 1 }] });
    expect(revisits[1]).toMatchObject({ items: [{ item_id: "fu-1", expected_revision: 3 }] });
    expect(revisits[1].request_id).not.toBe(revisits[0].request_id);
  });

  it("collects New agent settings and lets the server launch, keeping the selection when the launch is cancelled", async () => {
    let closed: boolean | null = null;
    wrap(<FollowUpRevisitDialog project="proj" items={[item({})]} onClose={(sent) => { closed = sent; }} />);
    const dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByRole("radio", { name: /New agent/ }));
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "Launch and send" })).toBeEnabled());
    fireEvent.click(within(dialog).getByRole("button", { name: "Launch and send" }));
    // The launch form is open; cancelling it sends nothing and returns to the composer.
    const launch = await screen.findByRole("dialog", { name: /New agent/ });
    fireEvent.click(within(launch).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.getByRole("dialog", { name: /Revisit follow-up/ })).toBeInTheDocument());
    expect(revisits).toHaveLength(0);
    expect(closed).toBeNull();
  });

  it("reopening finds an unsettled earlier revisit and retries it as recorded instead of composing a new one", async () => {
    useAgentStore.setState({ agents: { a_new: agent("a_new", "Revisitor") } });
    unsettled = [receipt({ request_id: "rv-lost", state: "launched" })];
    let closed: boolean | null = null;
    wrap(<FollowUpRevisitDialog project="proj" items={[item({})]} onClose={(sent) => { closed = sent; }} />);
    const status = await screen.findByRole("status");
    expect(status).toHaveTextContent("new agent Revisitor");
    expect(status).toHaveTextContent("has not delivered yet");
    expect(screen.queryByRole("button", { name: "Launch and send" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Retry revisit" }));
    await waitFor(() => expect(closed).toBe(true));
    expect(revisits).toEqual([{ request_id: "rv-lost", collection_id: "col-1", resume: true }]);
  });

  it("offers no retry for an uncertain delivery; discarding it frees the items for a new revisit", async () => {
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha") } });
    unsettled = [receipt({ request_id: "rv-unsure", state: "uncertain", target_kind: "source", target_agent_id: "a1" })];
    wrap(<FollowUpRevisitDialog project="proj" items={[item({})]} onClose={() => {}} />);
    expect(await screen.findByRole("status")).toHaveTextContent("may already have reached");
    expect(screen.queryByRole("button", { name: "Retry revisit" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Discard revisit" }));
    await waitFor(() => expect(discarded).toEqual(["rv-unsure"]));
    expect(await screen.findByRole("button", { name: "Send" })).toBeInTheDocument();
    expect(revisits).toHaveLength(0);
  });

  it("shows a confirmed delivery recovered by discarding a stranded revisit", async () => {
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha") } });
    const sending = receipt({ request_id: "rv-stranded", state: "sending", target_kind: "source", target_agent_id: "a1" });
    const delivered = { ...sending, state: "delivered" as const, delivery: "sent", effect_id: "accepted-prompt" };
    unsettled = [sending];
    server.use(http.delete("*/api/follow-ups/revisits/rv-stranded", () => {
      unsettled = [];
      return HttpResponse.json(delivered);
    }));
    const onClose = vi.fn();
    wrap(<FollowUpRevisitDialog project="proj" items={[item({})]} onClose={onClose} />);
    fireEvent.click(await screen.findByRole("button", { name: "Discard revisit" }));
    await waitFor(() => expect(onClose).toHaveBeenCalledWith(true, delivered));
    expect(revisits).toHaveLength(0);
  });

  // FS-23.A5: a project-wide item has no source agent to return to.
  it("offers no source agent for a project-wide item", async () => {
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha") } });
    wrap(<FollowUpRevisitDialog project="proj" items={[item({ origin_agent_id: "", origin_name: "" })]} onClose={() => {}} />);
    expect(await screen.findByText(/Project follow-ups have no source agent/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Source agent/ })).toBeDisabled();
    expect(screen.getByRole("radio", { name: /Another agent/ })).not.toBeChecked();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    // PROJECT-FU-4: a project item is not an origin chat.
    expect(screen.getByText("project-wide")).toBeInTheDocument();
    expect(screen.queryByText(/origin chat/)).toBeNull();
  });

  it("shows the delivered recipient and link inside the follow-up list", async () => {
    items = [item({ origin_agent_id: "", origin_name: "" })];
    useAgentStore.setState({ agents: { a2: agent("a2", "Beta") } });
    server.use(http.post("/api/follow-ups/revisits", () => HttpResponse.json(receipt({
      state: "delivered", target_kind: "agent", target_agent_id: "a2", target_name: "Beta",
    }))));
    wrap(<FollowUpsPanel project="proj" variant="project" />);
    fireEvent.click(await screen.findByRole("checkbox", { name: /Decide the cache policy/ }));
    fireEvent.click(screen.getByRole("button", { name: "Revisit (1)" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByRole("radio", { name: /Another agent/ }));
    fireEvent.change(within(dialog).getByLabelText("Recipient"), { target: { value: "a2" } });
    const send = within(dialog).getByRole("button", { name: "Send" });
    await waitFor(() => expect(send).toBeEnabled());
    fireEvent.click(send);
    const link = await screen.findByRole("link", { name: "Beta" });
    expect(link).toHaveAttribute("href", "/agent/a2");
    expect(link.closest('[role="status"]')).toHaveTextContent("Revisit delivered to Beta.");
  });

  it("counts origin chats separately from project-wide items in a mixed selection", async () => {
    useAgentStore.setState({ agents: { a1: agent("a1", "Alpha"), a2: agent("a2", "Beta") } });
    wrap(<FollowUpRevisitDialog project="proj" items={[item({}), item({ item_id: "fu-p", origin_agent_id: "", origin_name: "" })]} onClose={() => {}} />);
    expect(await screen.findByText("1 origin chat · project-wide")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Source agent/ })).toBeDisabled();
    expect(screen.getByText(/Project follow-ups have no source agent/)).toBeInTheDocument();
  });
});

describe("Retained follow-ups", () => {
  it("lists only collections no longer owned by a project definition and opens one by its id", async () => {
    items = [item({ collection_id: "fc_old", title: "From before the rename" })];
    wrap(<RetainedFollowUps />);
    const entry = await screen.findByRole("button", { name: /Old Proj/ });
    expect(entry).toHaveTextContent("fc_old");
    expect(entry).toHaveTextContent("1 open of 1");
    expect(screen.queryByText("fc_now")).toBeNull();
    expect(screen.queryByText("fc_empty")).toBeNull();
    fireEvent.click(entry);
    expect(await screen.findByText("From before the rename")).toBeInTheDocument();
    expect(listQueries).toContain("?collection=fc_old");
  });
});
