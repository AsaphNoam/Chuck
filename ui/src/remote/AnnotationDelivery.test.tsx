import React, { useState } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { AgentState } from "../api/types";
import { useAnnotationStore } from "../store/annotationStore";
import { useAnnotationDelivery } from "../components/chat/annotationDelivery";
import { PhoneAnnotations, usePhoneAnnotationDelivery } from "./AnnotationForm";
import { useConnection } from "./connection";
import { AgentScreen } from "./AgentScreen";
import { getHeldPrompt } from "../api/client";

// Deferred launch/delivery races for the shared annotation owner
// (FS-13.R29–R30, TS-08.R134–R135, INV §1).

const mocks = vi.hoisted(() => ({ send: vi.fn(), validate: vi.fn(), launch: vi.fn() }));
vi.mock("../api/client", async (original) => ({
  ...await original<object>(), sendAnnotations: mocks.send, validateAnnotations: mocks.validate, launchAgent: mocks.launch,
  getHeldPrompt: vi.fn(async () => ({ text: "" })),
  getTranscriptWindow: vi.fn(async () => ({ agent_id: "a1", has_more: false, events: [
    { agent_id: "a1", seq: 1, type: "user_text", ts: "", data: { text: "first" } },
    { agent_id: "a1", seq: 2, type: "assistant_text", ts: "", data: { text: "second response" } },
  ] })),
}));
vi.mock("../api/config", () => ({
  useRoles: () => ({ data: { implementer: { title: "Implementer" } } }),
  useProjects: () => ({ data: { project: { title: "Project" } } }),
}));
vi.mock("./api", async (original) => ({ ...await original<object>(), phoneFetch: vi.fn(async (path: string) => path === "/api/roles" ? { implementer: { title: "Implementer" } } : path === "/api/projects" ? { project: { title: "Project" } } : {}), getRuntimeOptions: vi.fn(async () => ({ backends: [] })) }));

const agent = { agent_id: "a1", name: "Source", role: "implementer", project: "project", interface: "chat", running: true, state: "idle" } as AgentState;
const draft = { seq: 1, excerpt: "first", instruction: "review first" };
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail; });
  return { promise, resolve, reject };
}
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(getHeldPrompt).mockResolvedValue({ agent_id: "a1", text: "", after_seq: 0 });
  mocks.validate.mockResolvedValue({ valid: true });
  mocks.send.mockResolvedValue({ accepted: true });
  useAnnotationStore.setState({ bySource: { a1: [draft] }, overallBySource: {}, editedAt: {}, collapsedBySource: {}, commandBySource: {}, launchedBySource: {}, targetBySource: {}, recipientBySource: {}, recordSourceBySource: {}, launchBatchBySource: {} });
  useConnection.setState({ link: "connected", agents: { a1: agent } });
  window.history.replaceState(null, "", "/agent/a1");
  window.scrollTo = vi.fn();
});
afterEach(cleanup);
function TrayHarness() {
  const delivery = usePhoneAnnotationDelivery("a1", agent);
  const [open, setOpen] = useState(true);
  return <PhoneAnnotations delivery={delivery} open={open} focusNewest={0} onClose={() => setOpen(false)} />;
}
function renderTray() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><TrayHarness /></QueryClientProvider>);
}
async function startPendingLaunch() {
  fireEvent.click(screen.getByRole("radio", { name: "New agent" }));
  fireEvent.click(screen.getByRole("button", { name: "Continue to launch" }));
  const form = await screen.findByRole("form", { name: "New agent" });
  await waitFor(() => expect(within(form).getByRole("button", { name: "Launch and send" })).toBeEnabled());
  fireEvent.click(within(form).getByRole("button", { name: "Launch and send" }));
  expect(within(form).getByRole("button", { name: "Cancel" })).toBeDisabled();
  // Neither Close nor Escape returns to a tray that could launch again.
  fireEvent.click(screen.getByRole("button", { name: "Close dialog" }));
  fireEvent.keyDown(form, { key: "Escape" });
  expect(screen.getByRole("form", { name: "New agent" })).toBe(form);
  expect(screen.queryByRole("button", { name: "Continue to launch" })).toBeNull();
  return form;
}

it("keeps a pending launch open and delivers its batch once", async () => {
  const pending = deferred<{ agent: { agent_id: string } }>();
  mocks.launch.mockReturnValue(pending.promise);
  renderTray();
  await startPendingLaunch();
  await act(async () => { pending.resolve({ agent: { agent_id: "a3" } }); await pending.promise; });
  await waitFor(() => expect(window.location.pathname).toBe("/agent/a3"));
  expect(mocks.launch).toHaveBeenCalledTimes(1);
  expect(mocks.send).toHaveBeenCalledTimes(1);
  expect(mocks.send.mock.calls[0][1].target).toEqual({ kind: "agent", agent_id: "a3" });
  expect(useAnnotationStore.getState().bySource.a1).toBeUndefined();
});

it("lets a refused pending launch close back to the intact tray", async () => {
  const pending = deferred<{ agent: { agent_id: string } }>();
  mocks.launch.mockReturnValue(pending.promise);
  renderTray();
  const form = await startPendingLaunch();
  await act(async () => { pending.reject(new Error("no capacity")); await pending.promise.catch(() => {}); });
  expect(await within(form).findByRole("alert")).toHaveTextContent("no capacity");
  fireEvent.click(within(form).getByRole("button", { name: "Cancel" }));
  expect(await screen.findByRole("button", { name: "Continue to launch" })).toBeEnabled();
  expect(mocks.launch).toHaveBeenCalledTimes(1);
  expect(mocks.send).not.toHaveBeenCalled();
  expect(useAnnotationStore.getState().bySource.a1).toEqual([draft]);
});

it("shows the phone recording choice for assignment and retains it across cancelled launch", async () => {
  renderTray();
  expect(screen.queryByLabelText("Include in current agent's transcript")).toBeNull();
  fireEvent.click(screen.getByRole("radio", { name: "New agent" }));
  expect(screen.getByLabelText("Include in current agent's transcript")).toBeChecked();
  fireEvent.click(screen.getByLabelText("Include in current agent's transcript"));
  fireEvent.click(screen.getByRole("button", { name: "Continue to launch" }));
  const form = await screen.findByRole("form", { name: "New agent" });
  fireEvent.click(within(form).getByRole("button", { name: "Cancel" }));
  expect(await screen.findByLabelText("Include in current agent's transcript")).not.toBeChecked();
  fireEvent.click(screen.getByRole("radio", { name: "Another agent" }));
  expect(screen.getByLabelText("Include in current agent's transcript")).not.toBeChecked();
  fireEvent.click(screen.getByRole("radio", { name: "This agent" }));
  expect(screen.queryByLabelText("Include in current agent's transcript")).toBeNull();
});

it("clears an acknowledged batch but does not navigate after its owner unmounted", async () => {
  const pending = deferred<{ accepted: boolean }>();
  mocks.send.mockReturnValue(pending.promise);
  const { result, unmount } = renderHook(() => usePhoneAnnotationDelivery("a1", agent));
  act(() => result.current.onLaunched("a3"));
  expect(mocks.send).toHaveBeenCalledTimes(1);
  unmount();
  window.history.replaceState(null, "", "/agent/a2");
  await act(async () => { pending.resolve({ accepted: true }); await pending.promise; });
  expect(window.location.pathname).toBe("/agent/a2");
  expect(useAnnotationStore.getState().bySource.a1).toBeUndefined();
});

it("ignores a late launch callback from a previous source", async () => {
  const callback = vi.fn();
  const { result, rerender } = renderHook(({ sourceId }) => useAnnotationDelivery({ sourceId, sourceActive: true, source: agent, recipients: [], onLaunchDelivered: callback }), { initialProps: { sourceId: "a1" } });
  const oldLaunchCallback = result.current.onLaunched;
  rerender({ sourceId: "a2" });
  await act(async () => { oldLaunchCallback("a3"); });
  expect(mocks.send).not.toHaveBeenCalled();
  expect(callback).not.toHaveBeenCalled();
  expect(useAnnotationStore.getState().bySource.a1).toEqual([draft]);
});

it("keeps a late delivery for a previous source out of the new source", async () => {
  const pending = deferred<{ accepted: boolean }>();
  mocks.send.mockReturnValue(pending.promise);
  const callback = vi.fn();
  const { result, rerender } = renderHook(({ sourceId }) => useAnnotationDelivery({ sourceId, sourceActive: true, source: agent, recipients: [], onLaunchDelivered: callback }), { initialProps: { sourceId: "a1" } });
  act(() => result.current.onLaunched("a3"));
  rerender({ sourceId: "a2" });
  await act(async () => { pending.resolve({ accepted: true }); await pending.promise; });
  expect(callback).not.toHaveBeenCalled();
  expect(result.current.launchedAgentId).toBeNull();
  expect(useAnnotationStore.getState().bySource.a1).toBeUndefined();
});

it("keeps a new event capture made while an earlier send is pending", async () => {
  const pending = deferred<{ accepted: boolean }>();
  mocks.send.mockReturnValue(pending.promise);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
  await screen.findByText("second response");
  fireEvent.click(screen.getByRole("button", { name: /Pending annotations/ }));
  fireEvent.click(screen.getByRole("button", { name: "Send annotations" }));
  expect(mocks.send).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByRole("button", { name: "Close dialog" }));
  const reply = screen.getByText("second response");
  const range = document.createRange();
  range.selectNodeContents(reply);
  window.getSelection()!.removeAllRanges();
  window.getSelection()!.addRange(range);
  fireEvent(document, new Event("selectionchange"));
  fireEvent.click(await screen.findByRole("button", { name: "Annotate selected text" }));
  expect(useAnnotationStore.getState().bySource.a1).toHaveLength(2);
  await act(async () => { pending.resolve({ accepted: true }); await pending.promise; });
  expect(mocks.send.mock.calls[0][1].annotations).toHaveLength(1);
  expect(useAnnotationStore.getState().bySource.a1).toEqual([expect.objectContaining({ seq: 2, excerpt: "second response" })]);
});

it.each([
  ["steered", "Delivered into the running turn."],
  ["new_turn", "That turn had already ended — sent as a new turn."],
])("keeps phone annotation Steer feedback after %s clears the sheet", async (delivery, wording) => {
  useConnection.setState({ agents: { a1: { ...agent, state: "busy", steering_available: true } } });
  mocks.send.mockResolvedValue({ accepted: true, delivery });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: /Pending annotations/ }));
  const sheet = screen.getByRole("dialog");
  fireEvent.click(within(sheet).getByRole("button", { name: "Steer" }));
  expect(await screen.findByText(wording)).toBeInTheDocument();
  expect(useAnnotationStore.getState().bySource.a1).toBeUndefined();
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("shows assignment-queued annotations on the phone without a state-change event", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
  await screen.findByText("second response");
  await waitFor(() => expect(getHeldPrompt).toHaveBeenCalled());
  mocks.send.mockResolvedValue({ accepted: true, delivery: "queued" });
  vi.mocked(getHeldPrompt).mockResolvedValue({ agent_id: "a1", text: "", after_seq: 0, queued: [
    { request_id: "annotation-1", text: "retained annotation instruction", assignment_task_id: "task-1", attachments: [] },
  ] });
  fireEvent.click(screen.getByRole("button", { name: /Pending annotations/ }));
  fireEvent.click(screen.getByRole("button", { name: "Send annotations" }));
  expect(await screen.findByRole("region", { name: "Queued for this assignment" })).toHaveTextContent("retained annotation instruction");
});

it("reuses the persisted command id after a lost delivery response", async () => {
  mocks.send.mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce({ accepted: true });
  const { result } = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] }));
  await act(async () => { await result.current.send(); });
  await act(async () => { await result.current.send(); });
  expect(mocks.send).toHaveBeenCalledTimes(2);
  expect(mocks.send.mock.calls[0][1].command_id).toBeTruthy();
  expect(mocks.send.mock.calls[1][1].command_id).toBe(mocks.send.mock.calls[0][1].command_id);
});

// FS-13.R35 / TS-08.R148: inspect the actual request at the shared send boundary.
it("retains opt-out through cancelled launch, reload and same-agent retry with zero-sequence success", async () => {
  const first = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] }));
  act(() => { first.result.current.setTarget("new"); first.result.current.setRecordSource(false); });
  await act(async () => { await first.result.current.send(); });
  expect(mocks.validate.mock.calls[0][1]).toMatchObject({ omit_source_record: true, target: { kind: "self" } });
  act(() => first.result.current.setShowLaunch(false));
  expect(first.result.current.recordSource).toBe(false);
  first.unmount();
  await useAnnotationStore.persist.rehydrate();
  mocks.send.mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce({ accepted: true, seq: 0 });
  const second = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] }));
  expect(second.result.current.recordSource).toBe(false);
  await act(async () => second.result.current.onLaunched("a3"));
  await act(async () => { await second.result.current.send(); });
  expect(mocks.send).toHaveBeenCalledTimes(2);
  const sent = mocks.send.mock.calls[0][1];
  expect(sent).toMatchObject({ omit_source_record: true, target: { kind: "agent", agent_id: "a3" } });
  expect(mocks.send.mock.calls[1][1]).toEqual(sent);
  expect(useAnnotationStore.getState().bySource.a1).toBeUndefined();
  act(() => useAnnotationStore.getState().add("a1", draft));
  expect(second.result.current.recordSource).toBe(true);
});

it("records self delivery regardless of the hidden batch choice", async () => {
  const { result } = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] }));
  act(() => result.current.setRecordSource(false));
  await act(async () => { await result.current.send(); });
  expect(mocks.send.mock.calls[0][1]).not.toHaveProperty("omit_source_record");
  expect(mocks.send.mock.calls[0][1].target).toEqual({ kind: "self" });
});

it.each([false, true])("retries the exact launch snapshot after capture during preflight (reload=%s)", async (reload) => {
  const validation = deferred<{ valid: boolean }>();
  mocks.validate.mockReturnValueOnce(validation.promise);
  // Model the server receipt boundary: acceptance survives a lost HTTP response.
  const accepted = new Map<string, unknown>();
  mocks.send.mockImplementation(async (_source, submitted) => {
    if (!accepted.has(submitted.command_id)) accepted.set(submitted.command_id, submitted);
    if (mocks.send.mock.calls.length === 1) throw new Error("response lost");
    return { accepted: true, seq: 0 };
  });
  const first = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] }));
  let { result } = first;
  act(() => { result.current.setTarget("new"); result.current.setRecordSource(false); });
  let preflight!: Promise<void>;
  act(() => { preflight = result.current.send(); });
  const next = { seq: 2, excerpt: "next", instruction: "review next" };
  act(() => useAnnotationStore.getState().add("a1", next));
  await act(async () => { validation.resolve({ valid: true }); await preflight; });
  expect(result.current.sending).toBe(true);
  await act(async () => result.current.onLaunched("a3"));
  const submitted = mocks.send.mock.calls[0][1];
  expect(submitted).toMatchObject({ annotations: [draft], omit_source_record: true });
  if (reload) {
    first.unmount();
    await useAnnotationStore.persist.rehydrate();
    result = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] })).result;
  }
  await act(async () => { await result.current.send(); });
  expect(mocks.send.mock.calls[1][1]).toEqual(submitted);
  expect(accepted.size).toBe(1);
  expect(useAnnotationStore.getState().bySource.a1).toEqual([next]);
  expect(result.current.launchedAgentId).toBeNull();
  expect(result.current.recordSource).toBe(true);
});

it("rehydrates a launched recipient after the delivery owner remounts", async () => {
  const pending = deferred<{ accepted: boolean }>();
  mocks.send.mockReturnValue(pending.promise);
  const first = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] }));
  act(() => { first.result.current.setTarget("new"); first.result.current.onLaunched("a3"); });
  first.unmount();
  const second = renderHook(() => useAnnotationDelivery({ sourceId: "a1", sourceActive: true, source: agent, recipients: [] }));
  expect(second.result.current.launchedAgentId).toBe("a3");
  const retry = second.result.current.send();
  expect(mocks.launch).not.toHaveBeenCalled();
  expect(mocks.send).toHaveBeenCalledWith("a1", expect.objectContaining({ target: { kind: "agent", agent_id: "a3" } }));
  await act(async () => { pending.resolve({ accepted: true }); await retry; });
});
