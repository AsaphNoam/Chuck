import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import React, { type ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import type { AgentState } from "../../api/types";
import { SideChatControls } from "./SideChatControls";
import { StartSideChat } from "./StartSideChat";

const parent: AgentState = {
  agent_id: "a_parent", name: "Parent", role: "work", project: "demo", backend: "claude",
  model: "sonnet", interface: "chat", state: "idle", detail: "", running: true, context_pct: 0,
};
const child: AgentState = {
  ...parent, agent_id: "a_child", name: "Child",
  side_chat: {
    child_agent_id: "a_child", parent_agent_id: "a_parent", project: "demo", route: "transcript",
    active: true, follow_enabled: true, link_version: 1, parent_revision: 0, covered_seq: 0,
  },
};
const key = "chuck:side-chat-start:a_parent:chat";
const command = { command_id: "saved", plan_id: "old", route: "transcript", message: "Keep my question" };
const reply = (value: unknown, status = 200) => Response.json(value, { status });
const mount = (node: ReactNode) => {
  vi.stubGlobal("React", React);
  const client = new QueryClient();
  return render(<QueryClientProvider client={client}>{node}</QueryClientProvider>);
};

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

it("restores the draft after lookup misses and the saved POST definitively refuses the old plan", async () => {
  localStorage.setItem(key, JSON.stringify({ text: command.message, command }));
  vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
    if (path.endsWith("/preflight")) return reply({
      plan_id: "fresh", project: "demo", backend: "claude", model: "sonnet", cwd: "/tmp/demo",
      native: { available: false }, transcript: { available: true },
    });
    if (init?.method !== "POST") return reply({ error: { message: "Command is unavailable" } }, 404);
    expect(JSON.parse(String(init.body))).toEqual(command);
    return reply({ error: {
      code: "conflict", message: "The plan changed", details: { creation_not_accepted: true },
    } }, 409);
  }));
  const view = mount(<StartSideChat parent={parent} onCreated={vi.fn()} />);
  fireEvent.click(screen.getByRole("button", { name: "Check creation" }));
  await screen.findByText("Command is unavailable");
  expect(screen.queryByRole("textbox")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Retry saved command" }));
  const box = await screen.findByRole("textbox", { name: "Question or task" });
  expect(box).toHaveValue(command.message);
  expect(screen.getByRole("button", { name: "Create Side Chat" })).toBeDisabled();
  view.unmount();
  mount(<StartSideChat parent={parent} onCreated={vi.fn()} />);
  expect(await screen.findByRole("textbox", { name: "Question or task" })).toHaveValue(command.message);
});

it("rehydrates the same uncertain command after a temporary conflict", async () => {
  localStorage.setItem(key, JSON.stringify({ text: command.message, command }));
  const fetch = vi.fn(async (_path: string, init?: RequestInit) => init?.method === "POST"
    ? reply({ error: { code: "conflict", message: "The parent is changing" } }, 409)
    : reply({ phase: "uncertain", command_id: "saved", child_agent_id: "a_child" }));
  vi.stubGlobal("fetch", fetch);
  const view = mount(<StartSideChat parent={parent} onCreated={vi.fn()} />);
  fireEvent.click(screen.getByRole("button", { name: "Retry saved command" }));
  await screen.findByText("The parent is changing");
  view.unmount();
  mount(<StartSideChat parent={parent} onCreated={vi.fn()} />);
  fireEvent.click(screen.getByRole("button", { name: "Check creation" }));
  await screen.findByText("Creation outcome is uncertain.");
  expect(fetch.mock.calls.map(([path]) => path)).toEqual([
    "/api/sessions/a_parent/side-chats", "/api/sessions/a_parent/side-chats/commands/saved",
  ]);
  expect(screen.queryByRole("textbox")).toBeNull();
});

it("shows a durable cancellation on a promoted chat and distinguishes context pending from rebuilt coverage", async () => {
  const fetch = vi.fn()
    .mockResolvedValueOnce(reply({
      ...child.side_chat, follow_state: "continuity_changed", context_pending: true,
      reason: "The child conversation changed.",
    }))
    .mockResolvedValueOnce(reply({
      ...child.side_chat, active: false, follow_enabled: false, link_version: 2,
      status: { phase: "cancelled", request_id: "queued", reason: "Status was cancelled when the link changed." },
    }))
    .mockResolvedValue(reply({
      ...child.side_chat, follow_state: "following", covered_seq: 25,
    }));
  vi.stubGlobal("fetch", fetch);
  const controls = (agent: AgentState) => <SideChatControls agent={agent} parentPath={(id) => "/agent/" + id} reveal={vi.fn()} />;
  let view = mount(controls(child));
  await screen.findByText("The child conversation changed.");
  expect(screen.getByText(/Parent context is pending/)).toBeInTheDocument();
  view.unmount();
  view = mount(controls({ ...child, side_chat: { ...child.side_chat!, active: false, link_version: 2 } }));
  await screen.findByText("Status was cancelled when the link changed.");
  expect(screen.queryByRole("button", { name: "Cancel Status" })).toBeNull();
  view.unmount();
  mount(controls(child));
  await screen.findByText("Parent evidence through event 25");
  expect(screen.queryByText(/Parent context is pending/)).toBeNull();
});
