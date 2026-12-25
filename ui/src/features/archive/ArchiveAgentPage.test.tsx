import React from "react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import { useTranscriptStore } from "../../store/transcriptStore";
import { sseClient } from "../../api/sse";
import { ArchiveAgentPage } from "./ArchiveAgentPage";

const server = setupServer(
  http.get("/api/projects", () => HttpResponse.json({ chuck: { title: "Chuck Project" } })),
  http.get("/api/sessions/:id/think-tank-results", () => HttpResponse.json({
    version: 1, complete: true, results: [],
  })),
  http.get("/api/sessions/a_archive/transcript", ({ request }) => {
    expect(new URL(request.url).searchParams.get("include_meta")).toBe("true");
    return HttpResponse.json({
      agent_id: "a_archive",
      events: [
        { seq: 1, type: "session_meta", ts: "t1", data: { name: "Atlas", project: "chuck", backend: "codex", model: "gpt-5.6-sol", interface: "chat", created_at: "2026-07-24T12:30:00Z" } },
        { seq: 2, type: "assistant_text", ts: "t2", data: { delta: "Sure, " } },
        { seq: 3, type: "assistant_text", ts: "t3", data: { delta: "I'll " } },
        { seq: 4, type: "assistant_text", ts: "t4", data: { delta: "do that." } },
      ],
    });
  }),
);

function renderArchive(id: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/archive/${id}`]}>
        <Routes>
          <Route path="/archive/:id" element={<ArchiveAgentPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { client, ...view };
}

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
beforeEach(() => useTranscriptStore.setState({ byAgent: {}, pending: {}, settled: {}, appliedSeq: {}, liveQuestions: {} }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
});
afterAll(() => server.close());

// FS-05.R31/A15: a switched or resumed session appends newer metadata, and the
// read-only header must show the identity Resume will actually restore.
describe("ArchiveAgentPage switched session identity", () => {
  it("shows the newest recorded backend/model, not the original", async () => {
    server.use(http.get("/api/sessions/a_switched/transcript", () => HttpResponse.json({
      agent_id: "a_switched",
      events: [
        { seq: 1, type: "session_meta", ts: "t1", data: { name: "Atlas", project: "chuck", backend: "codex", model: "gpt-5.6-sol", interface: "chat", created_at: "2026-07-24T12:30:00Z" } },
        { seq: 2, type: "assistant_text", ts: "t2", data: { delta: "working" } },
        { seq: 3, type: "session_meta", ts: "t3", data: { name: "Atlas", project: "chuck", backend: "claude", model: "sonnet", interface: "chat", created_at: "2026-07-24T12:30:00Z", resumed_at: "2026-07-25T09:00:00Z" } },
      ],
    })));

    renderArchive("a_switched");

    await waitFor(() => expect(document.querySelector(".agent-heading-details")).toHaveTextContent(/^Chuck Project · claude · sonnet · Normal speed$/));
    expect(document.querySelector(".agent-heading-details")).not.toHaveTextContent("codex");
    expect(screen.getByRole("heading", { name: "Atlas" })).toBeInTheDocument();
    expect(document.querySelector("time")?.getAttribute("datetime")).toBe("2026-07-24T12:30:00Z");
  });
});

describe("ArchiveAgentPage", () => {
  it("waits for the archived terminal's catalog item and its saved driver receipt before Resume", async () => {
    let catalogAvailable = false;
    let resumeCalls = 0;
    server.use(
      http.get("/api/backends", () => catalogAvailable ? HttpResponse.json({
        version: 2,
        backends: { agy: { name: "Antigravity", type: "antigravity-acp", default_model: "flash", models: { flash: { name: "Flash", model: "flash" } } } },
        terminal_selections: { agy: { flash: {
          tmux: { resume: { available: true } },
          xterm: { resume: { available: false, reason: "No xterm receipt." } },
        } } },
      }) : HttpResponse.error()),
      http.get("/api/sessions/a_term/transcript", () => HttpResponse.json({
        agent_id: "a_term",
        events: [
          { seq: 1, type: "session_meta", ts: "t1", data: {
            name: "Saved terminal", interface: "terminal", backend: "agy", model: "flash", terminal_driver: "tmux",
          } },
        ],
      })),
      http.post("/api/sessions/a_term/resume", () => {
        resumeCalls += 1;
        return HttpResponse.json({ resumed: true });
      }),
    );
    const { client } = renderArchive("a_term");
    const resume = screen.getByRole("button", { name: "Resume" });
    expect(resume).toBeDisabled();
    await screen.findByRole("heading", { name: "Saved terminal" });
    expect(resume).toBeDisabled();
    expect(resume).toHaveAttribute("title", expect.stringMatching(/backend is missing from the catalog/));
    fireEvent.click(resume);

    catalogAvailable = true;
    await act(() => client.refetchQueries());
    await waitFor(() => expect(resume).toBeEnabled());
    fireEvent.click(resume);
    await waitFor(() => expect(resumeCalls).toBe(1));
  });

  // MEM-2, INV §16: full history belongs to a mounted reader, so visiting
  // archived sessions must not turn the page-lifetime store into a history cache.
  it("releases its full transcript after leaving the archived session", async () => {
    const view = renderArchive("a_archive");
    expect(await screen.findByText("Sure, I'll do that.")).toBeInTheDocument();
    view.unmount();
    expect(useTranscriptStore.getState().byAgent.a_archive).toBeUndefined();
  });

  it("keeps the transcript while another reader of the same conversation is open", async () => {
    const release = sseClient.holdTranscript("a_archive");
    const view = renderArchive("a_archive");
    expect(await screen.findByText("Sure, I'll do that.")).toBeInTheDocument();
    view.unmount();
    expect(useTranscriptStore.getState().byAgent.a_archive).toBeDefined();
    release();
    expect(useTranscriptStore.getState().byAgent.a_archive).toBeUndefined();
  });

  it("does not write a transcript that resolves after leaving", async () => {
    let answer: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => { answer = resolve; });
    server.use(http.get("/api/sessions/a_late/transcript", async () => {
      await gate;
      return HttpResponse.json({ agent_id: "a_late", events: [{ seq: 1, type: "assistant_text", ts: "t1", data: { delta: "late" } }] });
    }));
    const view = renderArchive("a_late");
    view.unmount();
    answer();
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(useTranscriptStore.getState().byAgent.a_late).toBeUndefined();
  });

  // QUESTION-ARCHIVE-1 (FS-03.R129, TS-03.R97): a request left open by a
  // crash is Cancelled in the archive, beside an answered one.
  it("shows an orphan question as cancelled, never answerable", async () => {
    const field = { key: "choice", kind: "single", title: "Choice", required: true, options: [{ value: "a", title: "A" }] };
    server.use(http.get("/api/sessions/a_orphan/transcript", () => HttpResponse.json({
      agent_id: "a_orphan",
      pending_questions: [],
      events: [
        { seq: 1, type: "question_request", ts: "t1", data: { question_id: "q_done", message: "First?", fields: [field], expires_at: "2026-01-01T00:00:00Z" } },
        { seq: 2, type: "question_resolved", ts: "t2", data: { question_id: "q_done", outcome: "answered", answers: { choice: "a" } } },
        { seq: 3, type: "question_request", ts: "t3", data: { question_id: "q_orphan", message: "Second?", fields: [field], expires_at: "2026-01-01T00:00:00Z" } },
      ],
    })));
    renderArchive("a_orphan");
    expect(await screen.findByText("Second?")).toBeInTheDocument();
    const cards = [...document.querySelectorAll("[data-ui=question-card]")];
    expect(cards.map((card) => card.getAttribute("data-state"))).toEqual(["answered", "cancelled"]);
    expect(screen.queryByRole("button", { name: "Submit" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Skip" })).toBeNull();
  });

  it("renders a stored assistant stream as one message", async () => {
    renderArchive("a_archive");

    expect(await screen.findByText("Sure, I'll do that.")).toBeInTheDocument();
    expect(document.querySelectorAll("article.assistant-message")).toHaveLength(1);
    expect(screen.getByRole("heading", { name: "Atlas" })).toBeInTheDocument();
    await waitFor(() => expect(document.querySelector(".agent-heading-details")).toHaveTextContent(/^Chuck Project · codex · gpt-5\.6-sol · Normal speed$/));
    expect(document.querySelector(".agent-heading-details")).not.toHaveTextContent(/^chuck ·/);
    expect(screen.getByRole("link", { name: "Back to Archive" })).toHaveAttribute("href", "/archive");
    expect(screen.getByText(/Archived · read-only/)).toBeInTheDocument();
    expect(document.querySelector("time")?.getAttribute("datetime")).toBe("2026-07-24T12:30:00Z");
  });
});

// FS-21.A37, TS-14.R26: an archived judge shows its retained synthesis once,
// with its exact body and a room link, before the completing turn's end —
// not the incidental provider reply.
describe("ArchiveAgentPage judge result", () => {
  it("renders the retained synthesis at its completion anchor", async () => {
    server.use(
      http.get("/api/sessions/a_judge/transcript", () => HttpResponse.json({
        agent_id: "a_judge",
        events: [
          { seq: 1, type: "session_meta", ts: "t1", data: { name: "Judge", project: "chuck", backend: "codex", model: "m", interface: "chat", created_at: "2026-07-24T12:30:00Z" } },
          { seq: 2, type: "assistant_text", ts: "t2", data: { delta: "Submitted." } },
          { seq: 3, type: "turn_end", ts: "t3", data: { stop_reason: "end_turn" } },
        ],
      })),
      http.get("/api/sessions/a_judge/think-tank-results", () => HttpResponse.json({
        version: 1, complete: true,
        results: [{ result_id: 1, room_id: "tt_1", room_title: "Cache choice", room_available: true, entry_seq: 9,
          attempt_id: "att", body: "Exact synthesis: keep LRU", generation: "g", turn_id: "t", event_seq: 3, completed_at: "2026-10-07T00:00:00Z" }],
      })),
    );
    renderArchive("a_judge");
    expect(await screen.findByText("Exact synthesis: keep LRU")).toBeInTheDocument();
    expect(screen.getAllByText("Exact synthesis: keep LRU")).toHaveLength(1);
    expect(screen.getByRole("link", { name: "Cache choice" }).getAttribute("href")).toBe("/think-tank/tt_1");
    const result = document.querySelector("[data-slot='result']")!;
    const end = document.querySelector("hr.turn-end")!;
    expect(result.compareDocumentPosition(end) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  // TS-14.R26: an empty provider transcript (missing file) or a failed Archive
  // read still shows the retained synthesis, framed as source-unavailable.
  it.each([
    ["an empty transcript", () => HttpResponse.json({ agent_id: "a_judge", events: [] })],
    ["a failed transcript read", () => HttpResponse.json({ error: "gone" }, { status: 500 })],
  ])("shows the synthesis after %s", async (_name, transcript) => {
    server.use(
      http.get("/api/sessions/a_judge/transcript", transcript),
      http.get("/api/sessions/a_judge/think-tank-results", () => HttpResponse.json({
        version: 1, complete: true,
        results: [{ result_id: 1, room_id: "tt_1", room_title: "Cache choice", room_available: true, entry_seq: 9,
          attempt_id: "att", body: "Exact synthesis: keep LRU", generation: "g", turn_id: "t", event_seq: 3, completed_at: "2026-10-07T00:00:00Z" }],
      })),
    );
    renderArchive("a_judge");
    expect(await screen.findByText("Exact synthesis: keep LRU")).toBeInTheDocument();
    expect(screen.getByText("Its originating turn is not in this transcript.")).toBeInTheDocument();
  });
});

// FS-05.R42/A25, INV §7/§8: a failed or empty transcript read is visible, and
// an unknown id offers no Resume/Restore.
describe("ArchiveAgentPage unavailable transcript", () => {
  it("says an unknown id was not found and offers no lifecycle action", async () => {
    server.use(http.get("/api/sessions/a_bogus/transcript", () =>
      HttpResponse.json({ error: { code: "not_found", message: "no such agent: a_bogus" } }, { status: 404 })));

    renderArchive("a_bogus");

    expect(await screen.findByRole("alert")).toHaveTextContent("No session with this id exists.");
    expect(screen.getByRole("heading", { name: "Session not found" })).toBeInTheDocument();
    expect(screen.queryByText(/Archived · read-only/)).toBeNull();
    expect(screen.queryByRole("button", { name: /Resume|Restore/ })).toBeNull();
  });

  it("says a known session's transcript is unavailable and keeps Resume", async () => {
    server.use(http.get("/api/sessions/a_missing/transcript", () => HttpResponse.json({ agent_id: "a_missing", events: [] })));

    renderArchive("a_missing");

    expect(await screen.findByRole("status")).toHaveTextContent("This session's transcript is unavailable");
    expect(screen.getByRole("button", { name: "Resume" })).toBeEnabled();
  });

  it("surfaces a failed read with a retry", async () => {
    let fail = true;
    server.use(http.get("/api/sessions/a_flaky/transcript", () => fail
      ? HttpResponse.json({ error: { code: "internal", message: "disk unreadable" } }, { status: 500 })
      : HttpResponse.json({ agent_id: "a_flaky", events: [{ seq: 1, type: "assistant_text", ts: "t1", data: { delta: "Recovered." } }] })));

    renderArchive("a_flaky");

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load the transcript: disk unreadable");
    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("Recovered.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
