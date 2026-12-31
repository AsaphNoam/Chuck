import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import React from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { AgentState } from "../../api/types";
import { SideChatControls } from "./SideChatControls";
import { SideChatPanel } from "./SideChatPanel";
import { StartSideChat } from "./StartSideChat";

const parent: AgentState = {
  agent_id: "parent", name: "Parent", role: "work", project: "demo", backend: "codex",
  model: "test", interface: "chat", state: "idle", detail: "", running: true, context_pct: 0,
};
const child = (id: string): AgentState => ({
  ...parent, agent_id: id, name: id, generation: "first",
  side_chat: {
    child_agent_id: id, parent_agent_id: "parent", project: "demo", route: "transcript",
    active: true, follow_enabled: true, link_version: 1, parent_revision: 0, covered_seq: 25,
  },
});
const a = child("Alpha");
const b = child("Beta");

beforeEach(() => { vi.stubGlobal("React", React); });
afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

it.each([
  ["Stop", { archived: true }],
  ["Archive", { archived: true }],
  ["Promote to agent", { archived: true }],
  ["Stop", { generation: "second" }],
  ["Promote to agent", { side_chat: { ...b.side_chat!, link_version: 2 } }],
] as const)("invalidates %s on replacement %j", async (action, change) => {
  const writes: string[] = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") writes.push(path);
    return Response.json(path.includes("/side-chats?") ? { children: [a.side_chat, b.side_chat] }
      : path.includes("/Beta/") ? b.side_chat : a.side_chat);
  });
  const client = new QueryClient();
  const panel = (beta: AgentState) => <QueryClientProvider client={client}>
    <SideChatPanel parent={parent} agents={{ parent, Alpha: a, Beta: beta }} initialChild="Beta"
      renderChat={(agent) => <p>Chat with {agent.name}</p>} openChat={vi.fn()} onClose={vi.fn()} />
  </QueryClientProvider>;
  const view = render(panel(b));
  await screen.findByText("Up to date");
  fireEvent.click(screen.getByRole("button", { name: "More" }));
  fireEvent.click(screen.getByRole("menuitem", { name: new RegExp(action) }));
  const dialog = screen.getByRole("dialog", { name: /Beta/ });
  const confirm = within(dialog).getByRole("button", { name: action });
  view.rerender(panel({ ...b, ...change }));
  fireEvent.click(confirm);
  expect(writes).toEqual([]);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByText("archived" in change ? "Chat with Alpha" : "Chat with Beta")).toBeVisible();
});

it("allows promoting an archived link but drops the decision on navigation to a sibling at the same version", async () => {
  const writes: string[] = [];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") writes.push(path);
    return Response.json(path.includes("/Beta/") ? b.side_chat : a.side_chat);
  });
  const client = new QueryClient();
  const archive = (agent: AgentState) => <QueryClientProvider client={client}>
    <SideChatControls agent={{ ...agent, archived: true, running: false }} parentPath={(id) => "/archive/" + id} />
  </QueryClientProvider>;
  const view = render(archive(b));
  fireEvent.click(screen.getByRole("button", { name: "Promote to agent" }));
  const dialog = screen.getByRole("dialog", { name: /Beta/ });
  const confirm = within(dialog).getByRole("button", { name: "Promote to agent" });
  view.rerender(archive(a));
  fireEvent.click(confirm);
  expect(writes).toEqual([]);
  expect(screen.queryByRole("dialog")).toBeNull();
});

it.each([
  ["panel", "Parent history is missing or incomplete. Last reliable point: event 25. Retry after it is restored, or turn Follow Parent off."],
  ["standalone and phone", "Parent history is temporarily unavailable."],
])("withholds freshness until history and refresh recover in %s controls", async (surface, reason) => {
  vi.stubGlobal("fetch", vi.fn()
    .mockResolvedValueOnce(Response.json({ ...b.side_chat, follow_state: "following" }))
    .mockResolvedValueOnce(Response.json({}, { status: 503 }))
    .mockResolvedValueOnce(Response.json({ ...b.side_chat, follow_state: "unavailable", reason }))
    .mockResolvedValueOnce(Response.json({ ...b.side_chat, follow_state: "following" })));
  const client = new QueryClient();
  render(<QueryClientProvider client={client}>
    <SideChatControls agent={b} parentPath={(id) => "/agent/" + id}
      promotion={surface === "panel" ? { onClose: vi.fn() } : undefined} />
  </QueryClientProvider>);
  await screen.findByText("Up to date");
  await act(() => client.refetchQueries());
  expect(await screen.findByRole("alert")).toHaveTextContent(/event 25/);
  expect(screen.queryByText(/Up to date/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  const status = await screen.findByRole("status");
  expect(screen.queryByText(/Up to date/)).toBeNull();
  expect(status).toHaveTextContent(/event 25/);
  fireEvent.click(within(status).getByRole("button", { name: "Check again" }));
  await screen.findByText("Up to date");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByRole("status")).toBeNull();
});

it("resumes the published child and replays the original annotation command only on explicit retry", async () => {
  const key = "chuck:side-chat-start:parent:annotation";
  const annotation = { annotations: [{ seq: 4, excerpt: "TODO", instruction: "Explain" }], omit_source_record: true };
  const command = { command_id: "saved", plan_id: "a".repeat(64), route: "transcript", annotation };
  localStorage.setItem(key, JSON.stringify({ text: "", command, publishedChild: "Beta" }));
  const posts: unknown[] = [];
  const result = { phase: "published", command_id: "saved", child_agent_id: "Beta", input_pending: false };
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") posts.push([path, JSON.parse(String(init.body))]);
    return Response.json(path.endsWith("/resume") ? { resumed: true } : result);
  });
  const created = vi.fn();
  render(<QueryClientProvider client={new QueryClient()}>
    <StartSideChat parent={parent} annotation={{ ...annotation, target: { kind: "self" } }} onCreated={created} />
  </QueryClientProvider>);
  expect(posts).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: "Resume side chat" }));
  fireEvent.click(await screen.findByRole("button", { name: "Send again" }));
  await screen.findByRole("button", { name: "Start and send annotations" });
  expect(posts).toEqual([["/api/sessions/Beta/resume", {}], ["/api/sessions/parent/side-chats", command]]);
  expect(created).toHaveBeenCalledWith(result, command);
  expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ text: "" });
});
