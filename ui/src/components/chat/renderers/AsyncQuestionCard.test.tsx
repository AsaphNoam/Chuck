import React, { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { expect, it } from "vitest";
import type { QuestionAnswerMode, TranscriptEvent } from "../../../api/types";
import { strictServer } from "../../../test/strictServer";
import { QuestionCard } from "./QuestionCard";

const server = strictServer();

it("keeps notes when Steer is refused and requires a new follow-up activation", async () => {
  const submissions: unknown[] = [];
  server.use(http.post("/api/sessions/a_async/question", async ({ request }) => {
    submissions.push(await request.json());
    return submissions.length === 1
      ? HttpResponse.json({ error: { message: "Your answer was not sent", details: { answer_mode: "follow_up" } } }, { status: 409 })
      : HttpResponse.json({ question_id: "q_async_mode", outcome: "answered" });
  }));
  function Card() {
    const [mode, setMode] = useState<QuestionAnswerMode>("steer");
    const event = {
      kind: "question_request", question_id: "q_async_mode", delivery: "async", answer_mode: mode, message: "Search preferences",
      fields: [
        { key: "place", kind: "single", title: "Where?", options: [{ value: "docs", title: "Docs" }] },
        { key: "scope", kind: "text", title: "Which files?" },
        { key: "place_note", kind: "text", note_for: "place" },
      ],
    } as TranscriptEvent;
    return <QuestionCard agentId="a_async" event={event} live={["q_async_mode"]} disabled={false}
      onConflict={() => setMode("follow_up")} onResolved={() => undefined} />;
  }
  render(<Card />);
  expect(screen.queryByText(/Skips in/)).not.toBeInTheDocument();
  expect(screen.getByText("Agent keeps working")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Send answer" })).toBeDisabled();
  fireEvent.change(screen.getByRole("textbox", { name: "Which files?" }), { target: { value: "   " } });
  expect(screen.getByRole("button", { name: "Send answer" })).toBeDisabled();
  fireEvent.change(screen.getByRole("textbox", { name: "Note for Where?" }), { target: { value: "Use the guide" } });
  fireEvent.click(screen.getByRole("button", { name: "Send answer" }));
  const followUp = await screen.findByRole("button", { name: "Answer and start follow-up" });
  expect(screen.getByRole("textbox", { name: "Note for Where?" })).toHaveValue("Use the guide");
  expect(submissions).toEqual([{ question_id: "q_async_mode", action: "answer", answers: { place_note: "Use the guide" }, answer_mode: "steer" }]);
  fireEvent.click(followUp);
  expect(await screen.findByText("Answered")).toBeInTheDocument();
  expect(submissions[1]).toMatchObject({ answer_mode: "follow_up", answers: { place_note: "Use the guide" } });
});
