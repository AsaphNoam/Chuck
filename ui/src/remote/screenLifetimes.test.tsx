import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { beforeEach, expect, it, vi } from "vitest";
import type { AgentState } from "../api/types";
import { strictServer } from "../test/strictServer";
import { AgentScreen } from "./AgentScreen";
import { useConnection } from "./connection";

// TS-08.R191: what stays mounted, focused and typed while the phone screen
// changes around it. The same checks passed before the screen was divided.
const server = strictServer();
const agent = {
  agent_id: "a1", name: "One", role: "implementer", project: "p", backend: "claude", model: "m", fast: false, fast_available: false, steering_available: true,
  interface: "chat", created_at: "", running: true, state: "idle", detail: "", context_pct: 0, updated_at: 0, archived: false, clone: { available: true },
} as unknown as AgentState;
const line = (id: string, seq: number) => ({ agent_id: id, seq, type: "user_text", ts: "", data: { text: `${id} message ${seq}` } });
let count = 2;

beforeEach(() => {
  localStorage.clear();
  count = 2;
  useConnection.setState({ link: "connected", agents: { a1: agent, a2: { ...agent, agent_id: "a2", name: "Two" } }, transcriptRev: {}, revisionEpoch: {} });
  window.scrollTo = vi.fn();
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  server.use(
    http.get("/api/sessions/:id/transcript", ({ params }) => HttpResponse.json({ agent_id: params.id, events: Array.from({ length: count }, (_, index) => line(String(params.id), index + 1)), has_more: false, pending_permission: null, latest_assistant: "" })),
    http.get("/api/sessions/:id/prompt", ({ params }) => HttpResponse.json({ agent_id: params.id, text: "", queued: [] })),
    http.get("/api/sessions/:id/files", ({ params }) => HttpResponse.json({ agent_id: params.id, files: [] })),
    http.get("/api/sessions/:id/available-commands", () => HttpResponse.json({ commands: [] })),
    http.get("/api/roles", () => HttpResponse.json({})),
    http.get("/api/projects", () => HttpResponse.json({})),
    http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [{ id: "claude", name: "Claude", default_model: "m", models: [{ id: "m", name: "M", efforts: [], default_effort: "" }] }] })),
  );
});

const composer = () => screen.getByLabelText("Message") as HTMLTextAreaElement;
const tab = (name: string) => fireEvent.click(screen.getByRole("tab", { name }));

async function open() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const tree = (id: string) => <QueryClientProvider client={client}><AgentScreen agentId={id} /></QueryClientProvider>;
  const view = render(tree("a1"));
  await screen.findByText("a1 message 2");
  return (id: string) => view.rerender(tree(id));
}

function type(value: string, caret: number) {
  const field = composer();
  field.focus();
  fireEvent.change(field, { target: { value } });
  field.setSelectionRange(caret, caret);
  return field;
}

it("keeps the composer, its caret and focus and the read rows through a reconnect", async () => {
  await open();
  const field = type("first\nsecond", 3);
  const row = screen.getByText("a1 message 1");
  act(() => useConnection.setState({ link: "reconnecting" }));
  expect(composer()).toBe(field);
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  count = 3;
  act(() => useConnection.setState({ link: "connected", transcriptRev: { a1: 1 } }));
  await screen.findByText("a1 message 3");
  expect(composer()).toBe(field);
  expect(document.activeElement).toBe(field);
  expect([field.value, field.selectionStart]).toEqual(["first\nsecond", 3]);
  expect(screen.getByText("a1 message 1")).toBe(row);
});

it("keeps the composer behind the runtime sheet and discards nothing on close", async () => {
  await open();
  const field = type("half a thought", 4);
  fireEvent.click(screen.getByRole("button", { name: /Switch model/ }));
  await screen.findByRole("button", { name: "Switch runtime" });
  expect(composer()).toBe(field);
  fireEvent.click(screen.getByRole("button", { name: "Close dialog" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Switch runtime" })).toBeNull());
  expect(composer()).toBe(field);
  expect([field.value, field.selectionStart]).toEqual(["half a thought", 4]);
});

it("restores the draft after a tab visit and keeps an entered name across tabs and a reconnect", async () => {
  await open();
  const field = type("kept text", 4);
  tab("Manage");
  const manage = within(screen.getByRole("region", { name: "Agent management" }));
  const name = manage.getByLabelText("Name");
  name.focus();
  fireEvent.change(name, { target: { value: "Later" } });
  act(() => useConnection.setState({ link: "reconnecting" }));
  act(() => useConnection.setState({ link: "connected", transcriptRev: { a1: 1 } }));
  expect(manage.getByLabelText("Name")).toBe(name);
  expect(document.activeElement).toBe(name);
  tab("Chat");
  expect(composer()).not.toBe(field);
  expect(composer().value).toBe("kept text");
  tab("Manage");
  expect(screen.getByLabelText("Name")).toHaveValue("Later");
});

it("gives each agent its own draft in the same composer", async () => {
  const show = await open();
  const field = type("for one", 3);
  show("a2");
  await screen.findByText("a2 message 2");
  expect(screen.queryByText("a1 message 1")).toBeNull();
  expect(composer()).toBe(field);
  expect(field.value).toBe("");
  fireEvent.change(field, { target: { value: "for two" } });
  show("a1");
  await screen.findByText("a1 message 2");
  expect(composer().value).toBe("for one");
});
