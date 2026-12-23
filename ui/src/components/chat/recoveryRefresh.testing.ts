import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import type { SetupServerApi } from "msw/node";
import { expect, vi } from "vitest";
import * as api from "../../api/client";

export async function checkRecoveryRefresh(server: SetupServerApi, agentId: string, mount: () => void, refresh: () => Promise<void>) {
  const offer = (id: number) => ({ request_id: `r${id}`, text: `Recovered #${id}`, delivery: "released" });
  let offers = Array.from({ length: 21 }, (_, index) => offer(index + 1));
  let queue = [{ held_id: "q", request_id: "q", revision: 1, delivery: "held", text: "Saved queue input", attachments: [] }];
  let delayPage = false;
  let releasePage!: () => void;
  const delayed = new Promise<void>(resolve => { releasePage = resolve; });
  let startPage!: () => void;
  const pageStarted = new Promise<void>(resolve => { startPage = resolve; });
  const reads = vi.spyOn(api, "getHeldPrompt");
  server.use(http.get(`/api/sessions/${agentId}/prompt`, async ({ request }) => {
    const cursor = new URL(request.url).searchParams.get("recoveries_cursor");
    const start = cursor ? offers.findIndex(item => item.request_id === cursor) + 1 : 0;
    const recoveries = offers.slice(start, start + 20);
    const next = start + 20 < offers.length ? recoveries[recoveries.length - 1].request_id : undefined;
    if (cursor && delayPage) {
      startPage();
      await delayed;
    }
    return HttpResponse.json({ agent_id: "a1", text: "", after_seq: 0, chat_queue: queue, recoveries, recoveries_cursor: next });
  }));

  const load = () => screen.getByRole("button", { name: "Load more recovered messages" });
  const editor = () => screen.getByRole("textbox", { name: "Queued message text" });
  try {
    mount();
    await refresh();
    await screen.findByText("Recovered #1");
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.change(editor(), { target: { value: "My unsaved changes" } });
    fireEvent.click(load());
    await screen.findByText("Recovered #21");

    offers = [...offers, offer(22)];
    await refresh();
    await waitFor(() => expect(screen.queryByText("Recovered #21")).not.toBeInTheDocument());
    expect(editor()).toHaveValue("My unsaved changes");
    expect(screen.queryByText("Recovered #22")).not.toBeInTheDocument();
    fireEvent.click(load());
    await screen.findByText("Recovered #22");
    expect(screen.getByText("Recovered #21")).toBeInTheDocument();

    // Dismiss only the latest offer. The first page and cursor are identical.
    offers = offers.slice(0, 21);
    await refresh();
    await waitFor(() => expect(screen.queryByText("Recovered #21")).not.toBeInTheDocument());

    delayPage = true;
    fireEvent.click(load());
    expect(reads.mock.lastCall).toEqual([agentId, "r20"]);
    const pending = reads.mock.results[reads.mock.results.length - 1].value;
    await pageStarted;
    offers = [];
    queue = [];
    await refresh();
    await screen.findByText(/Your unsaved edit is below/);
    await act(async () => { releasePage(); await pending; });
    expect(screen.queryByText("Recovered #21")).not.toBeInTheDocument();
    expect(screen.queryByText("Recovered #22")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more recovered messages" })).not.toBeInTheDocument();
    expect(editor()).toHaveValue("My unsaved changes");

    expect(screen.queryByRole("button", { name: "Send recovered message" })).not.toBeInTheDocument();
  } finally {
    releasePage();
    reads.mockRestore();
  }
}
