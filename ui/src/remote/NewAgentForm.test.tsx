import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { getRuntimeOptions } from "./api";
import { NewAgentForm } from "./NewAgentForm";
import { useConnection } from "./connection";

// FS-20.A33 — cycling runtime choices in the phone New agent form (FS-20.R61–R62, TS-08.R181).

const longName = "Gemini configured through a deliberately long operator label";
const catalog = { backends: [
  { id: "claude", name: "Claude", default_model: "opus", models: [
    { id: "opus", name: "Opus", efforts: ["low", "high"], default_effort: "high", fast: true },
    { id: "sonnet", name: "Sonnet", efforts: [], fast: false },
  ] },
  { id: "codex", name: "Codex", default: true, default_model: "gpt-b", models: [
    { id: "gpt-a", name: "GPT A", efforts: ["low", "medium", "high"], fast: false },
    { id: "gpt-b", name: "GPT B", efforts: ["low", "medium", "high"], default_effort: "medium", fast: true },
  ] },
  { id: "gemini", name: longName, default_model: "missing", models: [{ id: "only", name: "Only model", efforts: [], fast: false }] },
] };

const mocks = vi.hoisted(() => ({ launch: vi.fn() }));
vi.mock("../api/client", async (original) => ({ ...await original<object>(), launchAgent: mocks.launch }));
vi.mock("./api", async (original) => ({
  ...await original<object>(),
  phoneFetch: vi.fn(async (path: string) => path === "/api/roles" ? { implementer: { title: "Implementer" } } : path === "/api/projects" ? { app: { title: "App" } } : {}),
  getRuntimeOptions: vi.fn(async () => catalog),
}));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(getRuntimeOptions).mockImplementation(async () => catalog);
  mocks.launch.mockResolvedValue({ agent: { agent_id: "a9" } });
  useConnection.setState({ link: "connected", revision: 0, agents: {} });
  window.history.replaceState(null, "", "/");
});
afterEach(cleanup);

let client: QueryClient;
function renderForm(props: Partial<React.ComponentProps<typeof NewAgentForm>> = {}) {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><NewAgentForm project="app" onClose={() => {}} {...props} /></QueryClientProvider>);
}
// The live catalog changes on desktop and the phone refetches it, as on window focus.
async function replaceCatalog(next: typeof catalog) {
  vi.mocked(getRuntimeOptions).mockResolvedValue(next);
  await act(() => client.refetchQueries({ queryKey: ["runtime-options"] }));
}
const create = () => screen.getByRole("button", { name: "Create agent" });
const cycle = (name: string) => screen.getByRole("button", { name });
async function ready() {
  await screen.findByRole("button", { name: `Backend Codex; change to ${longName}` });
  await waitFor(() => expect(screen.getByRole("button", { name: "Create agent" })).toBeEnabled());
}
const fast = () => screen.queryByRole("checkbox", { name: "Fast mode" });

describe("NewAgentForm runtime cycling", () => {
  it("starts at the configured defaults with Advanced closed and cycles each field through wraparound", async () => {
    renderForm();
    await ready();
    expect(screen.getByRole("form", { name: "New agent" }).querySelector("details")).not.toHaveAttribute("open");
    expect(screen.getByText(/^Implementer · Chat$/)).toBeInTheDocument();
    expect(fast()).not.toBeChecked();

    // Effort wraps and keeps Fast mode.
    fireEvent.click(fast()!);
    const effort = cycle("Effort medium; change to high");
    effort.focus();
    fireEvent.click(effort);
    expect(cycle("Effort high; change to low")).toBe(effort);
    expect(document.activeElement).toBe(effort);
    fireEvent.click(effort);
    fireEvent.click(cycle("Effort low; change to medium"));
    expect(fast()).toBeChecked();

    // Model wraps to the first entry, resets effort to Model default (no configured default) and drops Fast mode.
    fireEvent.click(cycle("Model GPT B; change to GPT A"));
    expect(fast()).toBeNull();
    fireEvent.click(cycle("Effort Model default; change to low"));
    fireEvent.click(cycle("Effort low; change to medium"));
    fireEvent.click(cycle("Effort medium; change to high"));
    fireEvent.click(cycle("Effort high; change to Model default"));
    fireEvent.click(cycle("Model GPT A; change to GPT B"));
    expect(cycle("Effort medium; change to high")).toBeInTheDocument();
    expect(fast()).not.toBeChecked();

    // Backend change selects the default model (first when the default is unavailable) and its effort.
    fireEvent.click(fast()!);
    fireEvent.click(cycle(`Backend Codex; change to ${longName}`));
    const runtime = screen.getByRole("group", { name: "Runtime" });
    expect(within(runtime).getByText("Only model")).toBeInTheDocument();
    expect(within(runtime).queryByRole("button", { name: /^Model / })).toBeNull();
    expect(within(runtime).queryByRole("button", { name: /^Effort / })).toBeNull();
    expect(fast()).toBeNull();
    fireEvent.click(cycle(`Backend ${longName}; change to Claude`));
    expect(cycle("Model Opus; change to Sonnet")).toBeInTheDocument();
    expect(cycle("Effort high; change to low")).toBeInTheDocument();
    expect(fast()).not.toBeChecked();
    fireEvent.click(cycle("Model Opus; change to Sonnet"));
    expect(within(runtime).queryByRole("button", { name: /^Effort / })).toBeNull();
    fireEvent.click(cycle("Backend Claude; change to Codex"));
    expect(cycle("Model GPT B; change to GPT A")).toBeInTheDocument();
    expect(mocks.launch).not.toHaveBeenCalled();
  });

  it("leaves untouched defaults to the launch resolver", async () => {
    renderForm();
    await ready();
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
    await waitFor(() => expect(mocks.launch).toHaveBeenCalledWith({ project: "app", role: "implementer", name: "Implementer", backend: "", model: "", effort: "", fast: false }));
  });

  it("binds an effort or Fast mode override to the displayed runtime", async () => {
    renderForm();
    await ready();
    fireEvent.click(fast()!);
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
    await waitFor(() => expect(mocks.launch).toHaveBeenCalledWith(expect.objectContaining({ backend: "codex", model: "gpt-b", effort: "", fast: true })));
  });

  it("submits an overridden runtime, retains it on refusal and starts fresh on reopening", async () => {
    mocks.launch.mockRejectedValueOnce(new Error("unknown model"));
    const first = renderForm();
    await ready();
    fireEvent.click(cycle(`Backend Codex; change to ${longName}`));
    fireEvent.click(cycle(`Backend ${longName}; change to Claude`));
    fireEvent.click(cycle("Effort high; change to low"));
    fireEvent.click(fast()!);
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("unknown model");
    expect(mocks.launch).toHaveBeenCalledWith(expect.objectContaining({ backend: "claude", model: "opus", effort: "low", fast: true }));
    expect(cycle("Backend Claude; change to Codex")).toBeInTheDocument();
    expect(cycle("Effort low; change to high")).toBeInTheDocument();
    expect(fast()).toBeChecked();
    expect(window.location.pathname).toBe("/");

    first.unmount();
    renderForm();
    await ready();
    expect(cycle("Effort medium; change to high")).toBeInTheDocument();
    expect(fast()).not.toBeChecked();
  });

  it("surfaces a chosen model the refreshed catalog removed and launches only the corrected choice", async () => {
    renderForm();
    await ready();
    fireEvent.click(cycle("Model GPT B; change to GPT A"));
    fireEvent.click(cycle("Effort Model default; change to low"));
    const [claude, codex, gemini] = catalog.backends;
    await replaceCatalog({ backends: [claude, { ...codex, models: [codex.models[1]] }, gemini] });

    expect(await screen.findByRole("button", { name: "Model gpt-a (unavailable); change to GPT B" })).toBeInTheDocument();
    expect(screen.getByText("This model is unavailable. Choose another model.")).toBeInTheDocument();
    expect(create()).toBeDisabled();
    fireEvent.click(create());
    expect(mocks.launch).not.toHaveBeenCalled();

    fireEvent.click(cycle("Model gpt-a (unavailable); change to GPT B"));
    expect(screen.queryByText(/unavailable/)).toBeNull();
    expect(screen.getByText("GPT B")).toBeInTheDocument();
    expect(cycle("Effort medium; change to high")).toBeInTheDocument();
    fireEvent.click(create());
    await waitFor(() => expect(mocks.launch).toHaveBeenCalledWith(expect.objectContaining({ backend: "codex", model: "gpt-b", effort: "medium", fast: false })));
  });

  it("surfaces effort and Fast mode overrides the refreshed model no longer supports", async () => {
    renderForm();
    await ready();
    fireEvent.click(cycle(`Backend Codex; change to ${longName}`));
    fireEvent.click(cycle(`Backend ${longName}; change to Claude`));
    fireEvent.click(cycle("Effort high; change to low"));
    fireEvent.click(fast()!);
    const [claude, ...rest] = catalog.backends;
    const opus = { ...claude.models[0], efforts: ["high"], fast: false };
    await replaceCatalog({ backends: [{ ...claude, models: [opus, claude.models[1]] }, ...rest] });

    // The unavailable effort stays visible and cycles to the one offered effort.
    expect(await screen.findByText("This effort is unavailable for this model. Choose another effort.")).toBeInTheDocument();
    expect(create()).toBeDisabled();
    fireEvent.click(cycle("Effort low (unavailable); change to high"));
    expect(screen.getByText("high")).toBeInTheDocument();

    // Fast mode stays on screen until turned off, then disappears with the model's support.
    expect(screen.getByText("Fast mode is unavailable for this model. Turn it off.")).toBeInTheDocument();
    expect(create()).toBeDisabled();
    fireEvent.click(fast()!);
    expect(fast()).toBeNull();
    expect(screen.queryByText(/unavailable/)).toBeNull();
    fireEvent.click(create());
    await waitFor(() => expect(mocks.launch).toHaveBeenCalledWith(expect.objectContaining({ backend: "claude", model: "opus", effort: "high", fast: false })));
  });

  it("offers the same controls in annotation New agent without firing the launch", async () => {
    const onLaunched = vi.fn();
    renderForm({ chooseProject: true, onLaunched, summary: "Sends the annotations after launch." });
    await screen.findByRole("button", { name: `Backend Codex; change to ${longName}` });
    fireEvent.click(cycle("Model GPT B; change to GPT A"));
    fireEvent.click(cycle("Effort Model default; change to low"));
    expect(mocks.launch).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.getByRole("button", { name: "Launch and send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Launch and send" }));
    await waitFor(() => expect(onLaunched).toHaveBeenCalledWith("a9"));
    expect(mocks.launch).toHaveBeenCalledWith(expect.objectContaining({ backend: "codex", model: "gpt-a", effort: "low", fast: false }));
  });
});
