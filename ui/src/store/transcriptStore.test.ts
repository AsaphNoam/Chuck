import { beforeEach, describe, expect, it } from "vitest";
import { foldTranscript } from "../lib/conversation";
import { useTranscriptStore } from "./transcriptStore";

beforeEach(() => {
  useTranscriptStore.setState({ byAgent: {}, rawByAgent: {}, pending: {}, appliedSeq: {} });
});

it("settles a pending Steer at its original position in live and replay history", () => {
  const pending = { kind: "user_text", seq: 1, text: "redirect", steer_pending: true };
  const reply = { kind: "assistant_text", seq: 2, text: "working" };
  const resolution = { kind: "steer_resolution", seq: 3, prompt_seq: 1 };
  const store = useTranscriptStore.getState();
  store.appendMessage("a", pending);
  store.appendMessage("a", reply);
  expect(useTranscriptStore.getState().byAgent.a[0]).toMatchObject({ steer_pending: true });
  store.appendMessage("a", { ...resolution, outcome: "retracted" });
  expect(useTranscriptStore.getState().byAgent.a.map((event) => event.seq)).toEqual([2]);
  const confirmed = foldTranscript([pending, reply, { ...resolution, outcome: "accepted" }]);
  expect(confirmed.map((event) => event.seq)).toEqual([1, 2]);
  expect(confirmed[0]).toMatchObject({ steer_pending: false });
  const before = { kind: "assistant_text", seq: 0, text: "still " };
  const retracted = foldTranscript([before, pending, reply, { ...resolution, outcome: "retracted" }]);
  expect(retracted).toHaveLength(1);
  expect(retracted[0].text).toBe("still working");
});

describe("card preview clipping", () => {
  it("preserves spaces where a replayed reply continues after the transcript is released", () => {
    const store = useTranscriptStore.getState();
    store.setTranscript("a_space", [{ kind: "assistant_text", seq: 1, text: "Sure, " }]);
    store.discardAgent("a_space");
    store.updatePreview("a_space", { kind: "assistant_text", seq: 2, text: "I'll " });
    store.updatePreview("a_space", { kind: "assistant_text", seq: 3, text: "do that." });
    expect(useTranscriptStore.getState().previewByAgent.a_space).toBe("Sure, I'll do that.");
  });
  // FS-02.R9 / INV §2: the live preview and the server's reconcile sweep build
  // the same card artifact, so they must keep the same end of a long message.
  // The server keeps the last 120 runes (clipPreview, internal/server/reconcile.go);
  // if this path kept the head, one agent's card would show the start of its last
  // message after a reload and the end of it while streaming.
  it("keeps the end of a long streamed message", () => {
    const long = "h".repeat(200) + "the tail the reader wants";
    useTranscriptStore.getState().updatePreview("a_clip", {
      agent_id: "a_clip", seq: 1, type: "assistant_text", ts: "t1", data: { delta: long },
    });
    const preview = useTranscriptStore.getState().previewByAgent.a_clip;
    expect(preview.endsWith("the tail the reader wants")).toBe(true);
    expect([...preview].length).toBe(120);
  });

  // A plain `.slice(-120)` cuts UTF-16 code units, so a boundary landing inside a
  // surrogate pair rendered a replacement character on the card — exactly what the
  // server helper documents itself as avoiding.
  it("clips by code point so a surrogate pair is never split", () => {
    const long = "😀".repeat(200);
    useTranscriptStore.getState().updatePreview("a_emoji", {
      agent_id: "a_emoji", seq: 1, type: "assistant_text", ts: "t1", data: { delta: long },
    });
    const preview = useTranscriptStore.getState().previewByAgent.a_emoji;
    expect([...preview].length).toBe(120);
    expect(preview).toBe("😀".repeat(120));
    expect(preview).not.toContain("\uFFFD");
  });

  // The replay path folds the same events and must land on the same preview, or a
  // refetch would flip the card between the two ends (INV §2).
  it("derives the same preview from a replayed transcript", () => {
    const long = "h".repeat(200) + "the tail the reader wants";
    useTranscriptStore.getState().setTranscript("a_replay", [
      { agent_id: "a_replay", seq: 1, type: "assistant_text", ts: "t1", data: { delta: long } },
    ]);
    const preview = useTranscriptStore.getState().previewByAgent.a_replay;
    expect(preview.endsWith("the tail the reader wants")).toBe(true);
    expect([...preview].length).toBe(120);
  });
});

// FS-03.A49: a notice is not a reply. Live and replay paths both leave the
// preview and its kind on the agent's text, and a notice never splits it.
describe("notices and the card preview", () => {
  const notice = { agent_id: "a_n", type: "notice", ts: "t", data: { severity: "warning", title: "Usage limit" } };

  it("live notices neither replace nor split the streamed reply", () => {
    const store = useTranscriptStore.getState();
    store.updatePreview("a_n", { agent_id: "a_n", seq: 1, type: "assistant_text", ts: "t", data: { delta: "Hel" } });
    store.updatePreview("a_n", { ...notice, seq: 2 });
    store.updatePreview("a_n", { agent_id: "a_n", seq: 3, type: "assistant_text", ts: "t", data: { delta: "lo" } });
    expect(useTranscriptStore.getState().previewByAgent.a_n).toBe("Hello");
    expect(useTranscriptStore.getState().previewKindByAgent.a_n).toBe("assistant_text");
  });

  it("a replayed trailing notice keeps the reply's preview kind", () => {
    useTranscriptStore.getState().setTranscript("a_n", [
      { agent_id: "a_n", seq: 1, type: "assistant_text", ts: "t", data: { delta: "Done." } },
      { ...notice, seq: 2 },
    ]);
    expect(useTranscriptStore.getState().previewByAgent.a_n).toBe("Done.");
    expect(useTranscriptStore.getState().previewKindByAgent.a_n).toBe("assistant_text");
  });
});

describe("tool call updates (TS-04.R98)", () => {
  const wire = [
    { agent_id: "a", seq: 1, type: "tool_call", ts: "", data: { tool_call_id: "t1", name: "edit", title: "edit", args: {} } },
    { agent_id: "a", seq: 2, type: "tool_call_update", ts: "", data: { tool_call_id: "t1", name: "edit", title: "Edit a.go", args: { file_path: "a.go" } } },
    { agent_id: "a", seq: 3, type: "tool_call_update", ts: "", data: { tool_call_id: "t9", title: "Orphan", args: { x: 1 } } },
    { agent_id: "a", seq: 4, type: "tool_call_update", ts: "", data: { tool_call_id: "t1", title: "", args: {} } },
  ];
  const expectFolded = (events: Record<string, unknown>[]) => {
    expect(events.map((event) => event.kind)).toEqual(["tool_call"]);
    expect(events[0]).toMatchObject({ seq: 1, title: "Edit a.go", args: { file_path: "a.go" } });
  };

  it("folds live updates into the matching call and never renders them alone", () => {
    for (const event of wire) useTranscriptStore.getState().appendMessage("a", event);
    expectFolded(useTranscriptStore.getState().byAgent.a);
  });

  it("folds the same way on replay", () => {
    expectFolded(foldTranscript(wire));
  });
});

describe("transcriptStore", () => {
  it("concatenates assistant text deltas with the same message_id", () => {
    useTranscriptStore.getState().appendMessage("a_1", {
      kind: "assistant_text",
      message_id: "m_1",
      text: "hel",
    });
    useTranscriptStore.getState().appendMessage("a_1", {
      kind: "assistant_text",
      message_id: "m_1",
      text: "lo",
    });
    expect(useTranscriptStore.getState().byAgent.a_1).toEqual([
      { kind: "assistant_text", message_id: "m_1", text: "hello" },
    ]);
  });

  it("normalizes the nested runtime wire shape and merges consecutive deltas", () => {
    // The real wire shape: payload lives under `data`, not at the top level.
    useTranscriptStore.getState().appendMessage("a_2", {
      agent_id: "a_2",
      seq: 1,
      type: "assistant_text",
      ts: "t1",
      data: { delta: "hel" },
    });
    useTranscriptStore.getState().appendMessage("a_2", {
      agent_id: "a_2",
      seq: 2,
      type: "assistant_text",
      ts: "t2",
      data: { delta: "lo" },
    });
    const events = useTranscriptStore.getState().byAgent.a_2;
    expect(events).toHaveLength(1);
    expect(events[0].kind).toBe("assistant_text");
    expect(events[0].text).toBe("hello");
  });

  it("surfaces tool_call payload fields at the top level after normalization", () => {
    useTranscriptStore.getState().appendMessage("a_3", {
      agent_id: "a_3",
      seq: 1,
      type: "tool_call",
      ts: "t1",
      data: { tool_call_id: "tc_1", name: "Edit", args: { path: "x" } },
    });
    const event = useTranscriptStore.getState().byAgent.a_3[0];
    expect(event.kind).toBe("tool_call");
    expect(event.name).toBe("Edit");
    expect(event.tool_call_id).toBe("tc_1");
  });

  it("folds permission_resolved into the matching prompt instead of rendering it", () => {
    useTranscriptStore.getState().appendMessage("a_4", {
      agent_id: "a_4",
      seq: 1,
      type: "permission_request",
      ts: "t1",
      data: { tool_call_id: "tc_9", name: "Bash", reason: "run" },
    });
    useTranscriptStore.getState().appendMessage("a_4", {
      agent_id: "a_4",
      seq: 2,
      type: "permission_resolved",
      ts: "t2",
      data: { tool_call_id: "tc_9", decision: "approve" },
    });
    const events = useTranscriptStore.getState().byAgent.a_4;
    expect(events).toHaveLength(1);
    expect(events[0].kind).toBe("permission_request");
    expect(events[0].resolved).toBe("approve");
    expect(useTranscriptStore.getState().pending.a_4).toBeNull();
  });

  it("normalizes the nested shape in setTranscript (REST refetch path)", () => {
    useTranscriptStore.getState().setTranscript("a_5", [
      { agent_id: "a_5", seq: 1, type: "assistant_text", ts: "t1", data: { delta: "hi" } },
    ]);
    const event = useTranscriptStore.getState().byAgent.a_5[0];
    expect(event.kind).toBe("assistant_text");
    expect(event.text ?? event.delta).toBe("hi");
  });

  // FS-03.A23 — a transcript request held open while newer deltas arrive still
  // leaves every delivered event and every resolved permission chip on screen.
  it("retains delivered events newer than a transcript response", () => {
    useTranscriptStore.getState().beginReconciliation("a_6");
    useTranscriptStore.getState().appendMessage("a_6", {
      agent_id: "a_6", seq: 2, type: "assistant_text", ts: "t2", data: { delta: "new" },
    });
    useTranscriptStore.getState().setTranscript("a_6", [
      { agent_id: "a_6", seq: 1, type: "user_text", ts: "t1", data: { text: "old" } },
    ]);
    expect(useTranscriptStore.getState().byAgent.a_6.map((event) => event.seq)).toEqual([1, 2]);
  });

  it("retains the exact newer assistant delta without duplicating the fetched prefix", () => {
    useTranscriptStore.getState().beginReconciliation("a_7");
    useTranscriptStore.getState().appendMessage("a_7", { seq: 1, kind: "assistant_text", text: "old" });
    useTranscriptStore.getState().appendMessage("a_7", { seq: 2, kind: "assistant_text", text: "new" });
    useTranscriptStore.getState().setTranscript("a_7", [{ seq: 1, kind: "assistant_text", text: "old" }]);
    expect(useTranscriptStore.getState().byAgent.a_7).toMatchObject([{ text: "oldnew" }]);
  });

  // TS-01.R39 — the read can include seq N before SSE delivers N on its own hop.
  it("does not apply a streamed event the transcript read already included", () => {
    useTranscriptStore.getState().setTranscript("a_dup", [
      { seq: 1, kind: "assistant_text", text: "hello" },
      { seq: 2, kind: "assistant_text", text: " world" },
    ]);
    useTranscriptStore.getState().appendMessage("a_dup", { seq: 2, kind: "assistant_text", text: " world" });
    useTranscriptStore.getState().appendMessage("a_dup", { seq: 3, kind: "assistant_text", text: "!" });
    expect(useTranscriptStore.getState().byAgent.a_dup).toMatchObject([{ text: "hello world!" }]);
  });

  it("retains raw deltas only while a reconciliation is in flight", () => {
    for (let seq = 1; seq <= 2_000; seq++) {
      useTranscriptStore.getState().appendMessage("a_stream", { seq, kind: "assistant_text", text: "x" });
    }
    expect(useTranscriptStore.getState().rawByAgent.a_stream).toBeUndefined();

    useTranscriptStore.getState().beginReconciliation("a_stream");
    useTranscriptStore.getState().appendMessage("a_stream", { seq: 2_001, kind: "assistant_text", text: "y" });
    expect(useTranscriptStore.getState().rawByAgent.a_stream).toHaveLength(1);
    useTranscriptStore.getState().endReconciliation("a_stream");
    expect(useTranscriptStore.getState().rawByAgent.a_stream).toBeUndefined();
  });

  it("merges consecutive assistant deltas on transcript replay", () => {
    useTranscriptStore.getState().setTranscript("a_replay", [
      { agent_id: "a_replay", seq: 1, type: "assistant_text", ts: "t1", data: { delta: "Sure, " } },
      { agent_id: "a_replay", seq: 2, type: "assistant_text", ts: "t2", data: { delta: "I'll " } },
      { agent_id: "a_replay", seq: 3, type: "assistant_text", ts: "t3", data: { delta: "do that." } },
      { agent_id: "a_replay", seq: 4, type: "turn_end", ts: "t4", data: { reason: "completed" } },
    ]);

    const events = useTranscriptStore.getState().byAgent.a_replay;
    expect(events).toHaveLength(2);
    expect(events[0]).toMatchObject({ kind: "assistant_text", text: "Sure, I'll do that." });
    expect(events[1]).toMatchObject({ kind: "turn_end" });
  });

  it("replaces an optimistic user bubble with its durable SSE event", () => {
    useTranscriptStore.getState().appendMessage("a_5", {
      kind: "user_text", text: "persist this", message_id: "local-1",
    });
    useTranscriptStore.getState().appendMessage("a_5", {
      agent_id: "a_5", seq: 1, type: "user_text", ts: "t1", data: { text: "persist this" },
    });
    const events = useTranscriptStore.getState().byAgent.a_5;
    expect(events).toHaveLength(1);
    expect(events[0]).toMatchObject({ kind: "user_text", seq: 1, text: "persist this" });
  });

  it("keeps the durable user event when it arrives before the optimistic bubble", () => {
    useTranscriptStore.getState().appendMessage("a_5", {
      agent_id: "a_5", seq: 2, type: "user_text", ts: "t2", data: { text: "already persisted" },
    });
    useTranscriptStore.getState().appendMessage("a_5", {
      kind: "user_text", text: "already persisted", message_id: "local-2",
    });
    const events = useTranscriptStore.getState().byAgent.a_5;
    expect(events).toHaveLength(1);
    expect(events[0]).toMatchObject({ kind: "user_text", seq: 2, text: "already persisted" });
  });

  it("leaves an identical pending echo alone until its own sequenced event arrives", () => {
    const store = useTranscriptStore.getState();
    store.appendMessage("a_5", { kind: "user_text", text: "repeat", message_id: "second" });
    store.appendMessage("a_5", { seq: 1, type: "user_text", data: { text: "repeat", request_id: "first" } });
    expect(useTranscriptStore.getState().byAgent.a_5).toHaveLength(2);
    store.appendMessage("a_5", { seq: 2, type: "user_text", data: { text: "repeat", request_id: "second" } });
    expect(useTranscriptStore.getState().byAgent.a_5.map((event) => event.seq)).toEqual([1, 2]);
  });

  // PROMPT-1: a replayed acceptance repeats the request ID; one delivery must
  // leave one bubble, live and through a refetch.
  it("keeps one echo per request ID across replayed acknowledgments", () => {
    const store = useTranscriptStore.getState();
    store.appendMessage("a_5", { kind: "user_text", text: "same", message_id: "other" });
    store.appendMessage("a_5", { kind: "user_text", text: "same", message_id: "replayed" });
    store.appendMessage("a_5", { kind: "user_text", text: "same", message_id: "replayed" });
    expect(useTranscriptStore.getState().byAgent.a_5).toHaveLength(2);
    store.appendMessage("a_5", { seq: 1, type: "user_text", data: { text: "same", request_id: "replayed" } });
    expect(useTranscriptStore.getState().byAgent.a_5.map((event) => [event.seq, event.message_id])).toEqual([
      [undefined, "other"], [1, undefined],
    ]);
  });

  it("keeps one echo per request ID through a refetch", () => {
    const store = useTranscriptStore.getState();
    store.appendMessage("a_5", { kind: "user_text", text: "same", message_id: "replayed" });
    store.beginReconciliation("a_5");
    store.appendMessage("a_5", { kind: "user_text", text: "same", message_id: "replayed" });
    store.setTranscript("a_5", []);
    expect(useTranscriptStore.getState().byAgent.a_5).toHaveLength(1);
    store.appendMessage("a_5", { seq: 1, type: "user_text", data: { text: "same", request_id: "replayed" } });
    expect(useTranscriptStore.getState().byAgent.a_5.map((event) => event.seq)).toEqual([1]);
  });

  it("reconciles a pending echo against the transcript read after its turn has ended", () => {
    const store = useTranscriptStore.getState();
    store.appendMessage("a_5", { kind: "user_text", text: "repeat", message_id: "second" });
    store.beginReconciliation("a_5");
    store.setTranscript("a_5", [
      { seq: 1, type: "user_text", data: { text: "repeat", request_id: "first" } },
      { seq: 2, type: "user_text", data: { text: "repeat", request_id: "second" } },
      { seq: 3, type: "turn_end" },
    ]);
    expect(useTranscriptStore.getState().byAgent.a_5.map((event) => event.seq)).toEqual([1, 2, 3]);
  });

  it("folds permission_resolved on setTranscript (refetch/archive replay)", () => {
    useTranscriptStore.getState().setTranscript("a_6", [
      { agent_id: "a_6", seq: 1, type: "permission_request", ts: "t1", data: { tool_call_id: "tc_7", name: "Bash", reason: "run" } },
      { agent_id: "a_6", seq: 2, type: "permission_resolved", ts: "t2", data: { tool_call_id: "tc_7", decision: "deny" } },
    ]);
    const events = useTranscriptStore.getState().byAgent.a_6;
    // The resolution event is folded into the request, not rendered on its own.
    expect(events).toHaveLength(1);
    expect(events[0].kind).toBe("permission_request");
    expect(events[0].resolved).toBe("deny");
  });

  it("resolves only the newest permission request when a tool-call id is reused", () => {
    const request = (seq: number) => ({
      agent_id: "a_repeat", seq, type: "permission_request", ts: `t${seq}`,
      data: { tool_call_id: "tc_repeat", name: "Bash", reason: "run" },
    });
    const resolution = (seq: number, decision: "approve" | "deny") => ({
      agent_id: "a_repeat", seq, type: "permission_resolved", ts: `t${seq}`,
      data: { tool_call_id: "tc_repeat", decision },
    });

    useTranscriptStore.getState().appendMessage("a_repeat", request(1));
    useTranscriptStore.getState().appendMessage("a_repeat", resolution(2, "approve"));
    useTranscriptStore.getState().appendMessage("a_repeat", request(3));
    useTranscriptStore.getState().appendMessage("a_repeat", resolution(4, "deny"));
    expect(useTranscriptStore.getState().byAgent.a_repeat.map((event) => event.resolved)).toEqual(["approve", "deny"]);

    useTranscriptStore.getState().setTranscript("a_action", [request(1), request(3)]);
    useTranscriptStore.getState().resolvePermission("a_action", "tc_repeat", "approve");
    expect(useTranscriptStore.getState().byAgent.a_action.map((event) => event.resolved)).toEqual([undefined, "approve"]);
  });

  it("preserves cancelled and timed-out permission outcomes live and on replay", () => {
    useTranscriptStore.getState().appendMessage("a_cancel", {
      agent_id: "a_cancel", seq: 1, type: "permission_request", ts: "t1",
      data: { tool_call_id: "tc_cancel", name: "Bash", reason: "run" },
    });
    useTranscriptStore.getState().appendMessage("a_cancel", {
      agent_id: "a_cancel", seq: 2, type: "permission_resolved", ts: "t2",
      data: { tool_call_id: "tc_cancel", decision: "cancelled" },
    });
    expect(useTranscriptStore.getState().byAgent.a_cancel[0].resolved).toBe("cancelled");

    useTranscriptStore.getState().setTranscript("a_timeout", [
      { agent_id: "a_timeout", seq: 1, type: "permission_request", ts: "t1", data: { tool_call_id: "tc_timeout", name: "Edit", reason: "write" } },
      { agent_id: "a_timeout", seq: 2, type: "permission_resolved", ts: "t2", data: { tool_call_id: "tc_timeout", decision: "timeout" } },
    ]);
    expect(useTranscriptStore.getState().byAgent.a_timeout[0].resolved).toBe("timeout");
  });
  // FS-03.A20: a streamed diagram fence and its replay must fold to the identical text, so the
  // rendered message is the same live, after a reload, and in an archived transcript.
  it("folds a streamed diagram fence into the same text a replay produces", () => {
    const deltas = ["Here it is:\n\n```mer", "maid\ngraph TD;\n  Start-->Fin", "ish;\n```\n"];
    deltas.forEach((delta, index) => {
      useTranscriptStore.getState().appendMessage("a_diagram", {
        agent_id: "a_diagram", seq: index + 1, type: "assistant_text", ts: `t${index + 1}`,
        data: { message_id: "m_diagram", delta },
      });
    });

    useTranscriptStore.getState().setTranscript("a_replay", deltas.map((delta, index) => ({
      agent_id: "a_replay", seq: index + 1, type: "assistant_text", ts: `t${index + 1}`,
      data: { message_id: "m_diagram", delta },
    })));

    const live = useTranscriptStore.getState().byAgent.a_diagram;
    const replayed = useTranscriptStore.getState().byAgent.a_replay;
    expect(live).toHaveLength(1);
    expect(live[0].text).toBe("Here it is:\n\n```mermaid\ngraph TD;\n  Start-->Finish;\n```\n");
    expect(replayed.map((event) => ({ ...event, agent_id: undefined }))).toEqual(live.map((event) => ({ ...event, agent_id: undefined })));
  });
});

// TS-03.R97: a question_resolved folds into its request on live append and
// replay alike, and the live set follows requests and resolutions.
describe("question folding", () => {
  const request = { type: "question_request", seq: 5, data: { question_id: "q_1", message: "Pick", fields: [], expires_at: "t" } };
  const resolution = { type: "question_resolved", seq: 6, data: { question_id: "q_1", outcome: "answered", answers: { a: "x" } } };

  it("folds on replay and on live append", () => {
    const replayed = foldTranscript([request, resolution]);
    expect(replayed).toHaveLength(1);
    expect(replayed[0]).toMatchObject({ kind: "question_request", resolved: "answered", answers: { a: "x" } });

    useTranscriptStore.setState({ liveQuestions: { a_1: [] } });
    const store = useTranscriptStore.getState();
    store.appendMessage("a_1", request);
    expect(useTranscriptStore.getState().liveQuestions.a_1).toEqual(["q_1"]);
    store.appendMessage("a_1", resolution);
    expect(useTranscriptStore.getState().byAgent.a_1).toEqual(replayed);
    expect(useTranscriptStore.getState().liveQuestions.a_1).toEqual([]);
  });

  it("records the live set from a transcript read", () => {
    useTranscriptStore.getState().setTranscript("a_2", [request], ["q_1"]);
    expect(useTranscriptStore.getState().liveQuestions.a_2).toEqual(["q_1"]);
  });

  // QUESTION-LIVE-1: events streamed while a read is outstanding are newer
  // than its liveness snapshot, in either order.
  it("keeps a request streamed during an outstanding read live", () => {
    const store = useTranscriptStore.getState();
    store.beginReconciliation("a_3");
    store.appendMessage("a_3", request);
    store.setTranscript("a_3", [{ type: "assistant_text", seq: 4, data: { delta: "hi" } }], []);
    expect(useTranscriptStore.getState().liveQuestions.a_3).toEqual(["q_1"]);
    expect(useTranscriptStore.getState().byAgent.a_3.at(-1)).toMatchObject({ kind: "question_request", question_id: "q_1" });
    expect(useTranscriptStore.getState().byAgent.a_3.at(-1)?.resolved).toBeUndefined();
  });

  it("drops a question resolved during an outstanding read from the live set", () => {
    const store = useTranscriptStore.getState();
    store.beginReconciliation("a_4");
    store.appendMessage("a_4", resolution);
    store.setTranscript("a_4", [request], ["q_1"]);
    expect(useTranscriptStore.getState().liveQuestions.a_4).toEqual([]);
    expect(useTranscriptStore.getState().byAgent.a_4).toHaveLength(1);
    expect(useTranscriptStore.getState().byAgent.a_4[0]).toMatchObject({ resolved: "answered" });
  });

  // ARCH-POST027-8: a bounded window can hold a resolution whose request fell
  // before it. A request the reader already knows as pending keeps its outcome.
  it("keeps the outcome of a known request that falls before the window", () => {
    const before = { type: "assistant_text", seq: 4, data: { text: "Working." } };
    expect(foldTranscript([before, resolution])).toEqual([expect.objectContaining({ kind: "assistant_text" })]);
    const known = new Map([["q_1", { question_id: "q_1", message: "Pick", fields: [], expires_at: "t" }]]);
    const folded = foldTranscript([before, resolution], known);
    expect(folded).toHaveLength(2);
    expect(folded[1]).toMatchObject({ kind: "question_request", question_id: "q_1", message: "Pick", seq: 6, resolved: "answered", answers: { a: "x" } });
    // A request inside the window still takes its own resolution, once.
    expect(foldTranscript([request, resolution], known)).toEqual(foldTranscript([request, resolution]));
  });
});
