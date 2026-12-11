import React from "react";
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { FollowUpRevisitDialog } from "./FollowUpRevisitDialog";
import { useAgentStore } from "../../store/agentStore";
import type { FollowUp } from "../../api/followUps";
import type { AgentState } from "../../api/types";

const item = { item_id: "f", collection_id: "c", origin_agent_id: "a", title: "Follow-up", revision: 1, sources: [] } as unknown as FollowUp;
const show = (selected = item) => render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
  <FollowUpRevisitDialog project="p" items={[selected]} onClose={() => {}} />
</QueryClientProvider>);
const savedKey = (id: string) => `follow-up-revisit:c:request:${id}`;
afterEach(() => { cleanup(); localStorage.clear(); vi.unstubAllGlobals(); useAgentStore.setState({ agents: {} }); });

function setup() {
  useAgentStore.setState({ agents: { a: { agent_id: "a", name: "Source", project: "p", interface: "chat", state: "stopped", running: false, archived: false } as AgentState } });
  vi.stubGlobal("fetch", vi.fn(async (url: string) => new Response(JSON.stringify(url.includes("revisits")
    ? { collection_id: "c", revisits: [] }
    : { collection: { collection_id: "c", project: "p" }, items: [] }), { status: 200 })));
}

it("retains instructions when the composer is unmounted and allows a stopped source", async () => {
  setup();
  const first = show();
  expect(screen.getByRole("radio", { name: /Source agent/ })).toBeEnabled();
  fireEvent.change(screen.getByLabelText(/Instructions/), { target: { value: "Keep these instructions" } });
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  first.unmount();
  show();
  expect(screen.getByLabelText(/Instructions/)).toHaveValue("Keep these instructions");
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
});

it("recovers a delivered command after response loss without sending again", async () => {
  setup();
  const body = { request_id: "lost", collection_id: "c", items: [{ item_id: "f", expected_revision: 1 }], target: { kind: "new" }, selectedIds: ["f"] };
  localStorage.setItem(savedKey("lost"), JSON.stringify(body));
  const fetcher = vi.fn(async (url: string) => new Response(JSON.stringify(url.includes("revisits")
    ? { collection_id: "c", revisits: url.includes("request_id=lost") ? [{ collection_id: "c", request_id: "lost", item_ids: ["f"], target_kind: "new", state: "delivered" }] : [] }
    : { collection: { collection_id: "c", project: "p" }, items: [] }), { status: 200 }));
  vi.stubGlobal("fetch", fetcher);
  show();
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("was delivered"));
  expect(fetcher.mock.calls.some(([url]) => url.includes("collection=c&request_id=lost"))).toBe(true);
  expect(screen.queryByRole("button", { name: "Retry revisit" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Compose new revisit" }));
  expect(localStorage.getItem(savedKey("lost"))).toBeNull();
  expect(await screen.findByLabelText(/Instructions/)).toBeInTheDocument();
});

it("persists the submitted identity before transport loss and replays that body after reload", async () => {
  setup();
  const posts: { request_id: string }[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      posts.push(JSON.parse(String(init.body)));
      throw new Error("Connection lost");
    }
    return new Response(JSON.stringify(url.includes("revisits") ? { revisits: [] } : { collection: { collection_id: "c", project: "p" }, items: [] }));
  }));
  const first = show();
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await screen.findByText("Connection lost");
  expect(JSON.parse(localStorage.getItem(savedKey(posts[0].request_id))!)).toEqual({ ...posts[0], selectedIds: ["f"] });
  first.unmount();
  show();
  await waitFor(() => expect(screen.getByRole("button", { name: "Retry revisit" })).toBeEnabled());
  fireEvent.click(screen.getByRole("button", { name: "Retry revisit" }));
  await waitFor(() => expect(posts).toHaveLength(2));
  expect(posts[1]).toEqual(posts[0]);
});

// FOLLOWUP-DESIGN-2: an over-limit selection is refused visibly and the
// operator returns to an editable draft with the instructions kept.
it("shows an over-limit refusal and reopens the draft for editing", async () => {
  setup();
  const posts: unknown[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      posts.push(JSON.parse(String(init.body)));
      return new Response(JSON.stringify({ error: { code: "invalid", message: "These follow-ups and instructions need 9000 bytes, over the 8000-byte delivery limit." } }), { status: 422 });
    }
    return new Response(JSON.stringify(url.includes("revisits") ? { collection_id: "c", revisits: [] } : { collection: { collection_id: "c", project: "p" }, items: [] }));
  }));
  show();
  fireEvent.change(screen.getByLabelText(/Instructions/), { target: { value: "Too long" } });
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("8000-byte delivery limit");
  expect(screen.getByRole("status")).toHaveTextContent("was not sent");
  fireEvent.click(await screen.findByRole("button", { name: "Edit draft" }));
  expect(await screen.findByLabelText(/Instructions/)).toHaveValue("Too long");
  expect(posts).toHaveLength(1);
});

it("keeps the lost command when another tab sends a disjoint selection", async () => {
  setup();
  const lost = { request_id: "lost", collection_id: "c", selectedIds: ["f"] };
  localStorage.setItem(savedKey("lost"), JSON.stringify(lost));
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") return new Response(JSON.stringify({ state: "delivered" }));
    return new Response(JSON.stringify(url.includes("revisits") ? { revisits: [] } : { collection: { collection_id: "c", project: "p" }, items: [] }));
  });
  vi.stubGlobal("fetch", fetcher);
  const second = show({ ...item, item_id: "another" });
  await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(fetcher.mock.calls.some(([, init]) => init?.method === "POST")).toBe(true));
  await waitFor(() => expect(localStorage.length).toBe(1));
  second.unmount();
  show();
  await waitFor(() => expect(fetcher.mock.calls.some(([url]) => url.includes("request_id=lost"))).toBe(true));
  expect(JSON.parse(localStorage.getItem(savedKey("lost"))!)).toEqual(lost);
});
