import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import React, { type ReactNode } from "react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { AgentState } from "../../api/types";
import { AgentCard } from "../../components/grid/AgentCard";
import { SideChatControls } from "./SideChatControls";
import { SideChatPanel } from "./SideChatPanel";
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
const other: AgentState = {
  ...child, agent_id: "a_other", name: "Other", state: "waiting_input", detail: "Permission: rm x",
  side_chat: { ...child.side_chat!, child_agent_id: "a_other" },
};
const plan = { plan_id: "fresh", project: "demo", backend: "claude", model: "sonnet", cwd: "/tmp/demo", available: true };
const key = "chuck:side-chat-start:a_parent:chat";
const command = { command_id: "saved", plan_id: "old", route: "transcript", message: "Keep my question" };
const reply = (value: unknown, status = 200) => Response.json(value, { status });
const mount = (node: ReactNode) => {
  const client = new QueryClient();
  return render(<QueryClientProvider client={client}><MemoryRouter>{node}</MemoryRouter></QueryClientProvider>);
};
const box = () => screen.findByRole("textbox", { name: "First message" });

beforeEach(() => { vi.stubGlobal("React", React); });
afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

it("sends the first message as the whole start command, with no context choice", async () => {
  const sent: unknown[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
    if (path.endsWith("/preflight")) return reply(plan);
    sent.push(JSON.parse(String(init?.body)));
    return reply({ phase: "published", command_id: "x", child_agent_id: "a_child" });
  }));
  const onCreated = vi.fn();
  mount(<StartSideChat parent={parent} onCreated={onCreated} />);
  const input = await box();
  expect(screen.queryByRole("radio")).toBeNull();
  expect(screen.queryByRole("checkbox")).toBeNull();
  fireEvent.change(input, { target: { value: "Which folders are slow?" } });
  await waitFor(() => expect(screen.getByRole("button", { name: "Start" })).toBeEnabled());
  fireEvent.keyDown(input, { key: "Enter", shiftKey: true });
  expect(sent).toEqual([]);
  fireEvent.keyDown(input, { key: "Enter" });
  await waitFor(() => expect(onCreated).toHaveBeenCalledOnce());
  expect(sent).toEqual([{ command_id: expect.any(String), plan_id: "fresh", message: "Which folders are slow?" }]);
  expect(JSON.parse(localStorage.getItem(key)!)).toEqual({ text: "" });
});

it("only looks up a saved start on open, then restores the draft when resending is refused", async () => {
  localStorage.setItem(key, JSON.stringify({ text: command.message, command }));
  const posts: unknown[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
    if (path.endsWith("/preflight")) return reply(plan);
    if (init?.method !== "POST") return reply({ error: { message: "Command is unavailable" } }, 404);
    posts.push(JSON.parse(String(init.body)));
    return reply({ error: {
      code: "conflict", message: "The plan changed", details: { creation_not_accepted: true },
    } }, 409);
  }));
  const view = mount(<StartSideChat parent={parent} onCreated={vi.fn()} />);
  await screen.findByText("This message didn't reach Chuck.");
  expect(posts).toEqual([]);
  expect(screen.queryByRole("textbox")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Send again" }));
  expect(await box()).toHaveValue(command.message);
  expect(posts).toEqual([command]);
  view.unmount();
  mount(<StartSideChat parent={parent} onCreated={vi.fn()} />);
  expect(await box()).toHaveValue(command.message);
});

it("keeps an uncertain start until it is dismissed, without sending it again", async () => {
  localStorage.setItem(key, JSON.stringify({ text: command.message, command }));
  const fetch = vi.fn(async (path: string) => path.endsWith("/preflight") ? reply(plan)
    : reply({ phase: path.endsWith("/dismiss") ? "dismissed" : "uncertain", command_id: "saved", child_agent_id: "a_child" }));
  vi.stubGlobal("fetch", fetch);
  mount(<StartSideChat parent={parent} onCreated={vi.fn()} />);
  await screen.findByText("Chuck can't tell whether this side chat started.");
  expect(screen.queryByRole("textbox")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
  expect(await box()).toHaveValue(command.message);
  expect(fetch.mock.calls.map(([path]) => path).filter((path) => !path.endsWith("/preflight"))).toEqual([
    "/api/sessions/a_parent/side-chats/commands/saved", "/api/sessions/a_parent/side-chats/commands/saved/dismiss",
  ]);
});

it("distinguishes pending parent context from delivered coverage and offers no Status", async () => {
  const fetch = vi.fn()
    .mockResolvedValueOnce(reply({
      ...child.side_chat, follow_state: "continuity_changed", context_pending: true,
      reason: "The child conversation changed.",
    }))
    .mockResolvedValue(reply({ ...child.side_chat, follow_state: "following", covered_seq: 25 }));
  vi.stubGlobal("fetch", fetch);
  const controls = <SideChatControls agent={child} parentPath={(id) => "/agent/" + id} />;
  const view = mount(controls);
  await screen.findByText("The child conversation changed.");
  expect(screen.getByText("Updating…")).toBeInTheDocument();
  view.unmount();
  mount(controls);
  await screen.findByText("Up to date");
  expect(screen.queryByRole("button", { name: "Status" })).toBeNull();
});

const directory = (children: AgentState[]) => vi.fn(async (path: string) =>
  path.endsWith("/preflight") ? reply(plan)
    : path.includes("/side-chats?") ? reply({ children: children.map((agent) => ({ ...agent.side_chat, agent })) })
    : reply(child.side_chat));
const panel = (agents: AgentState[], openChat = vi.fn()) => <SideChatPanel parent={parent} agents={Object.fromEntries([parent, ...agents].map((agent) => [agent.agent_id, agent]))}
  renderChat={(chat) => <p>Conversation of {chat.name}</p>} openChat={openChat} onClose={vi.fn()} />;

it("opens on the start screen when there is no side chat", async () => {
  vi.stubGlobal("fetch", directory([]));
  mount(panel([]));
  expect(await box()).toHaveFocus();
  expect(screen.queryByRole("button", { name: "More" })).toBeNull();
});

it("switches chats by keyboard, remembers the choice and offers a new one", async () => {
  vi.stubGlobal("fetch", directory([child, other]));
  const view = mount(panel([child, other]));
  await screen.findByText("Conversation of Child");
  fireEvent.click(screen.getByRole("button", { name: "Child" }));
  const menu = screen.getByRole("menu", { name: "Side chats" });
  expect(within(menu).getByRole("menuitemradio", { name: /Child/ })).toHaveFocus();
  fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
  expect(document.activeElement).toHaveTextContent("OtherNeeds permission");
  fireEvent.click(document.activeElement!);
  await screen.findByText("Conversation of Other");
  expect(screen.queryByRole("menu")).toBeNull();
  view.unmount();
  mount(panel([child, other]));
  await screen.findByText("Conversation of Other");
  fireEvent.click(screen.getByRole("button", { name: "New side chat" }));
  await box();
});

it("promotes from the panel's menu and opens the promoted agent", async () => {
  const fetch = directory([child]);
  vi.stubGlobal("fetch", fetch);
  const openChat = vi.fn();
  mount(panel([child], openChat));
  await screen.findByText("Conversation of Child");
  await waitFor(() => expect(screen.getByRole("switch")).toBeEnabled());
  fireEvent.click(screen.getByRole("button", { name: "More" }));
  fireEvent.click(screen.getByRole("menuitem", { name: /Promote to agent/ }));
  fireEvent.click(await screen.findByRole("button", { name: "Promote to agent" }));
  await waitFor(() => expect(openChat).toHaveBeenCalledWith("a_child"));
  expect(fetch.mock.calls.map(([path]) => path)).toContain("/api/sessions/a_child/side-chat/promote");
});

it("names what the card's side chats need", () => {
  const card = (sideChats: AgentState[]) => mount(<AgentCard agent={parent} sideChats={sideChats} />);
  const name = () => screen.getByRole("link", { name: /side chat/i }).textContent;
  let view = card([]);
  expect(name()).toBe("Side chat");
  view.unmount();
  view = card([child, { ...child, agent_id: "a_third", name: "Third" }]);
  expect(name()).toBe("2 side chats");
  view.unmount();
  card([child, other]);
  expect(name()).toBe("Side chat needs you");
  expect(screen.getByRole("link", { name: /side chat/i })).toHaveAttribute("href", "/agent/a_parent?sideChat=a_other");
});
