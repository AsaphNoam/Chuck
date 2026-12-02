import React from "react";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QuestionCard } from "./QuestionCard";
import type { QuestionField } from "../../../api/types";
import { useTranscriptStore } from "../../../store/transcriptStore";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});
beforeEach(() => useTranscriptStore.setState({ byAgent: {}, liveQuestions: {} }));

const fields: QuestionField[] = [
  { key: "db", kind: "single", title: "Database", required: true, secret: false,
    options: [{ value: "pg", title: "Postgres", description: "relational" }, { value: "redis", title: "Redis" }] },
  { key: "tags", kind: "multi", title: "Features", required: false, secret: false, options: [{ value: "auth", title: "Auth" }, { value: "search", title: "Search" }] },
  { key: "token", kind: "text", title: "API token", required: false, secret: true },
  { key: "n", kind: "integer", title: "Replicas", required: false, secret: false, minimum: 1, maximum: 5, default: 2 },
];

function question(overrides: Record<string, unknown> = {}) {
  return { kind: "question_request", question_id: "q_1", message: "Which database?", fields,
    expires_at: new Date(Date.now() + 5 * 60_000).toISOString(), ...overrides };
}

function okResponse(outcome: string) {
  return new Response(JSON.stringify({ question_id: "q_1", outcome }), { status: 200 });
}

describe("QuestionCard", () => {
  // FS-03.A98/TS-08.R183: one fieldset per field, Submit gated by validity,
  // a masked secret, defaults applied, and the answer posted once.
  it("renders every field kind and submits valid answers", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(okResponse("answered"));
    render(<QuestionCard agentId="a_1" event={question()} />);
    expect(screen.getByText("Which database?")).toBeInTheDocument();
    expect(screen.getAllByRole("group")).toHaveLength(4);
    expect(screen.getByText("relational")).toBeInTheDocument();
    const secret = screen.getByLabelText("API token");
    expect(secret).toHaveAttribute("type", "password");
    expect(secret).toHaveAttribute("autocomplete", "off");
    expect(screen.getByLabelText("Replicas")).toHaveValue(2);
    const submit = screen.getByRole("button", { name: "Submit" });
    expect(submit).toBeDisabled();

    fireEvent.click(screen.getByLabelText(/Postgres/));
    fireEvent.click(screen.getByLabelText("Search"));
    fireEvent.change(secret, { target: { value: "s3cret" } });
    expect(submit).toBeEnabled();
    fireEvent.click(submit);
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(fetchMock.mock.calls[0][0]).toBe("/api/sessions/a_1/question");
    expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({
      question_id: "q_1", action: "answer", answers: { db: "pg", tags: ["search"], token: "s3cret", n: 2 },
    });
  });

  it("blocks out-of-range input and submits with Cmd/Ctrl+Enter", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(okResponse("answered"));
    render(<QuestionCard agentId="a_1" event={question()} />);
    fireEvent.click(screen.getByLabelText(/Postgres/));
    fireEvent.change(screen.getByLabelText("Replicas"), { target: { value: "9" } });
    expect(screen.getByText("Use 5 or less.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Submit" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Replicas"), { target: { value: "3" } });
    fireEvent.keyDown(screen.getByLabelText("Replicas"), { key: "Enter", metaKey: true });
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  });

  it("skips without answers and stays usable while the request fails", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockRejectedValueOnce(new TypeError("offline")).mockResolvedValue(okResponse("skipped"));
    render(<QuestionCard agentId="a_1" event={question()} />);
    fireEvent.click(screen.getByRole("button", { name: "Skip" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("not sent");
    fireEvent.click(screen.getByRole("button", { name: "Skip" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({ question_id: "q_1", action: "skip" });
  });

  it("marks the field the server names on 422", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ error: { code: "invalid_answer", message: "db: not an offered option", details: { field: "db" } } }), { status: 422 }));
    render(<QuestionCard agentId="a_1" event={question()} />);
    fireEvent.click(screen.getByLabelText(/Postgres/));
    fireEvent.click(screen.getByRole("button", { name: "Submit" }));
    expect(await screen.findByText("not an offered option")).toBeInTheDocument();
  });

  // QUESTION-DATETIME-1 (FS-03.R125/A98): an RFC 3339 default with any offset
  // is visible in the datetime-local input and submits the same instant.
  it("shows a date-time default and submits its instant", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(okResponse("answered"));
    const when: QuestionField[] = [
      { key: "at", kind: "text", title: "When", required: true, secret: false, format: "date-time", default: "2026-12-02T10:30:00Z" },
      { key: "until", kind: "text", title: "Until", required: false, secret: false, format: "date-time", default: "2026-12-02T12:00:15+02:00" },
    ];
    render(<QuestionCard agentId="a_1" event={question({ question_id: "q_dt", fields: when })} />);
    const at = screen.getByLabelText("When") as HTMLInputElement;
    expect(at).toHaveAttribute("type", "datetime-local");
    expect(at.value).not.toBe("");
    expect(new Date(at.value).toISOString()).toBe("2026-12-02T10:30:00.000Z");
    expect(new Date((screen.getByLabelText("Until") as HTMLInputElement).value).toISOString()).toBe("2026-12-02T10:00:15.000Z");
    fireEvent.click(screen.getByRole("button", { name: "Submit" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body)).answers).toEqual({ at: "2026-12-02T10:30:00Z", until: "2026-12-02T10:00:15Z" });
  });

  // QUESTION-OPTIONAL-BOOL-1 (FS-03.R125): an untouched optional yes/no is
  // omitted, an explicit No sends false, and a supplied false default is kept.
  it("distinguishes an unanswered yes/no from an explicit or default No", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(okResponse("answered"));
    const flags: QuestionField[] = [
      { key: "opt_in", kind: "boolean", title: "Opt in", required: false, secret: false },
      { key: "keep", kind: "boolean", title: "Keep", required: false, secret: false, default: false },
    ];
    const body = (call: number) => JSON.parse(String(fetchMock.mock.calls[call][1]?.body)).answers;
    const view = render(<QuestionCard agentId="a_1" event={question({ question_id: "q_b1", fields: flags })} />);
    const optIn = screen.getByRole("group", { name: "Opt in" });
    expect(optIn.querySelector<HTMLInputElement>("input:checked")?.parentElement).toHaveTextContent("No answer");
    fireEvent.click(screen.getByRole("button", { name: "Submit" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(body(0)).toEqual({ keep: false });
    view.unmount();

    render(<QuestionCard agentId="a_1" event={question({ question_id: "q_b2", fields: flags })} />);
    const group = screen.getByRole("group", { name: "Opt in" });
    fireEvent.click(group.querySelectorAll<HTMLInputElement>("input")[1]);
    fireEvent.click(screen.getByRole("button", { name: "Submit" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(body(1)).toEqual({ opt_in: false, keep: false });
  });

  it("requires a choice for a required yes/no without a default", () => {
    render(<QuestionCard agentId="a_1" event={question({ question_id: "q_go", fields: [{ key: "go", kind: "boolean", title: "Go", required: true, secret: false }] })} />);
    expect(screen.queryByLabelText("No answer")).toBeNull();
    expect(screen.getByRole("button", { name: "Submit" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("No"));
    expect(screen.getByRole("button", { name: "Submit" })).toBeEnabled();
  });

  // FS-03.R126/R129: resolved cards show the outcome and read-only values,
  // with Hidden in place of a secret.
  it("shows resolved outcomes read-only", () => {
    const { rerender } = render(<QuestionCard agentId="a_1" event={question({ resolved: "answered", answers: { db: "pg", tags: ["auth", "search"], token: { hidden: true } } })} />);
    expect(screen.getByText("Answered")).toBeInTheDocument();
    expect(screen.getByText("Postgres")).toBeInTheDocument();
    expect(screen.getByText("Auth, Search")).toBeInTheDocument();
    expect(screen.getByText("Hidden")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    rerender(<QuestionCard agentId="a_1" event={question({ resolved: "timed_out" })} />);
    expect(screen.getByText("Skipped — no answer in 5 minutes")).toBeInTheDocument();
    rerender(<QuestionCard agentId="a_1" event={question({ resolved: "withdrawn" })} />);
    expect(screen.getByText("Withdrawn")).toBeInTheDocument();
  });

  // TS-03.R97: a request the runtime no longer holds folds as Cancelled.
  it("folds a request missing from the live set as cancelled", () => {
    useTranscriptStore.setState({ liveQuestions: { a_1: [] } });
    render(<QuestionCard agentId="a_1" event={question()} />);
    expect(screen.getByText("Cancelled")).toBeInTheDocument();
  });

  it("counts down from expires_at and announces the last minute once", () => {
    vi.useFakeTimers();
    render(<QuestionCard agentId="a_1" event={question({ expires_at: new Date(Date.now() + 62_000).toISOString() })} />);
    expect(screen.getByText("1:02")).toBeInTheDocument();
    act(() => { vi.advanceTimersByTime(3_000); });
    expect(screen.getByText("0:59")).toBeInTheDocument();
    expect(screen.getByText("One minute left to answer.")).toBeInTheDocument();
  });

  it("keeps unsaved input across a remount and drops it on resolution", () => {
    const { unmount } = render(<QuestionCard agentId="a_1" event={question({ question_id: "q_keep" })} />);
    fireEvent.click(screen.getByLabelText(/Redis/));
    unmount();
    const second = render(<QuestionCard agentId="a_1" event={question({ question_id: "q_keep" })} />);
    expect(screen.getByLabelText(/Redis/)).toBeChecked();
    second.rerender(<QuestionCard agentId="a_1" event={question({ question_id: "q_keep", resolved: "skipped" })} />);
    second.unmount();
    render(<QuestionCard agentId="a_1" event={question({ question_id: "q_keep" })} />);
    expect(screen.getByLabelText(/Redis/)).not.toBeChecked();
  });
});
