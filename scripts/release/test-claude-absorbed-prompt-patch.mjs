#!/usr/bin/env node
// Contract test for the reviewed Claude ACP absorbed-prompt patch (TS-04.R114).
// Drives the patched adapter's real runConsumer with scripted SDK frames; it does
// not start Claude Code or call a provider. Session-title lookup and stream
// teardown are stubbed so only turn lifecycle runs.
import assert from "node:assert/strict";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const runtime = path.resolve(process.argv[2] ?? path.dirname(fileURLToPath(import.meta.url)));
const dist = path.join(runtime, "node_modules/@agentclientprotocol/claude-agent-acp/dist");
const { ClaudeAcpAgent } = await import(pathToFileURL(path.join(dist, "v1/acp-agent.js")));

const sessionId = "absorbed-prompt-contract";
const lifecycle = (uuid, state) => ({ type: "command_lifecycle", command_uuid: uuid, state });
const idle = { type: "system", subtype: "session_state_changed", state: "idle" };
const result = (extra = {}) => ({
    type: "result", subtype: "success", result: "Finished", is_error: false, num_turns: 1,
    stop_reason: "end_turn", session_id: sessionId,
    usage: { input_tokens: 3, output_tokens: 5, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 },
    modelUsage: {}, total_cost_usd: 0, ...extra,
});
const autonomous = { origin: { kind: "task-notification" } };
// `--replay-user-messages` replays an absorbed queued_command under its own uuid.
const echo = (uuid) => ({
    type: "user", uuid, isReplay: true, session_id: sessionId, parent_tool_use_id: null,
    message: { role: "user", content: [{ type: "text", text: "mail" }] },
});
const answer = {
    type: "assistant", uuid: "answer", session_id: sessionId, parent_tool_use_id: null,
    message: { id: "m1", role: "assistant", model: "claude", content: [{ type: "text", text: "answer" }],
        usage: { input_tokens: 1, output_tokens: 1, cache_read_input_tokens: 0, cache_creation_input_tokens: 0 } },
};

// Runs `frames` through runConsumer with one Turn per uuid queued in order and
// returns each turn's outcome once the stream has drained.
async function run(uuids, frames, prepare = () => {}) {
    const agent = new ClaudeAcpAgent({ sessionUpdate: async () => {} }, { log() {}, error: (...a) => { if (process.env.DEBUG_FRAMES) console.error(...a); } });
    agent.maybeUpdateSessionTitle = async () => {};
    agent.closeQueryStream = () => {};
    const outcomes = {};
    const turns = uuids.map((promptUuid) => {
        outcomes[promptUuid] = "pending";
        return {
            promptUuid, settled: false, isLocalOnlyCommand: false,
            // 0.115.1: turns report lifecycle through a per-turn event sink.
            events: new Proxy({}, { get: () => () => {} }),
            resolve: (value) => { outcomes[promptUuid] = value; },
            reject: (error) => { outcomes[promptUuid] = `rejected: ${error.message}`; },
        };
    });
    const pending = [...frames];
    const session = {
        query: { next: async () => pending.length ? { value: pending.shift(), done: false } : await new Promise(() => {}) },
        turnQueue: [...turns], cancelled: false, cancelController: new AbortController(),
        accumulatedUsage: { inputTokens: 0, outputTokens: 0, cachedReadTokens: 0, cachedWriteTokens: 0 },
        liveBackgroundTasks: new Map(), toolUseCache: {}, emittedToolCalls: new Set(),
        messageIdToUuid: new Map(), configOptions: [], owedTrailingIdles: 0,
        contextWindowSize: 200000, emittedAssistantText: true,
        titles: new Proxy({}, { get: () => async () => {} }),
    };
    prepare(session, turns);
    agent.sessions[sessionId] = session;
    const consumer = agent.runConsumer(session, { sessionId });
    for (let i = 0; i < 2000 && pending.length; i++) await new Promise((resolve) => setImmediate(resolve));
    await new Promise((resolve) => setImmediate(resolve));
    assert.equal(pending.length, 0, "every scripted frame was consumed");
    const queued = session.turnQueue.map((turn) => turn.promptUuid);
    // Snapshot before teardown, which settles whatever is still open as cancelled.
    const observed = { ...outcomes };
    delete agent.sessions[sessionId];
    session.cancelController.abort();
    await consumer;
    return { outcomes: observed, queued };
}

// The incident: a queued prompt dispatched into a task-notification cycle, with
// and without its replay echo activating it first.
for (const [name, frames] of Object.entries({
    "echo-less": [lifecycle("absorbed", "started"), result(autonomous), lifecycle("absorbed", "completed"), idle],
    // 0.115.1: a result stamped with `user_message_uuids` now answers the prompt natively
    // (answersPendingPrompt), so the unstamped result is the case this patch still owns.
    "echoed": [lifecycle("absorbed", "started"), echo("absorbed"), answer,
        result(autonomous), lifecycle("absorbed", "completed"), idle],
    "echo before started": [echo("absorbed"), lifecycle("absorbed", "started"), answer,
        result(autonomous), lifecycle("absorbed", "completed"), idle],
})) {
    const { outcomes, queued } = await run(["absorbed"], frames);
    assert.equal(outcomes.absorbed.stopReason, "end_turn", `${name}: absorbed prompt settles at its completed frame`);
    assert.equal(outcomes.absorbed.usage.totalTokens, 0, `${name}: autonomous cost is not attributed to the prompt`);
    assert.deepEqual(queued, [], `${name}: absorbed prompt leaves the queue`);
}

// Upstream (0.115.1) settles a folded prompt itself when the CLI stamps the
// result with user_message_uuids: its own result, its own usage, no double settle.
{
    const { outcomes, queued } = await run(["absorbed"], [
        lifecycle("absorbed", "started"), echo("absorbed"), answer,
        result({ ...autonomous, user_message_uuids: ["absorbed"] }), lifecycle("absorbed", "completed"), idle]);
    assert.equal(outcomes.absorbed.stopReason, "end_turn", "stamped result settles the absorbed prompt");
    assert.equal(outcomes.absorbed.usage.totalTokens, 8, "stamped result carries the prompt's own usage");
    assert.deepEqual(queued, []);
}

// A turn held open for its background subagent keeps its hold through its own
// completed frame; the subagent's followup or drain idle settles it.
{
    const { outcomes } = await run(["held"], [lifecycle("held", "completed")], (session, [turn]) => {
        session.activeTurn = turn;
        turn.deferredSettle = { stopReason: "end_turn", usage: {} };
        turn.spawnedTaskIds = new Set(["task"]);
        session.liveBackgroundTasks.set("task", { isSubagent: true });
    });
    assert.equal(outcomes.held, "pending", "a held turn is not settled by its completed frame");
}

// Control: an ordinary echo-less prompt still settles at its own result with its usage.
{
    const { outcomes } = await run(["normal"], [
        lifecycle("normal", "started"), result(), lifecycle("normal", "completed"), idle,
    ]);
    assert.equal(outcomes.normal.stopReason, "end_turn");
    assert.equal(outcomes.normal.usage.totalTokens, 8, "the result's usage belongs to its own prompt");
}

// An unrelated autonomous result and its idle never settle a newer queued prompt.
{
    const { outcomes, queued } = await run(["newer"], [
        lifecycle("newer", "queued"), result(autonomous), idle,
    ]);
    assert.equal(outcomes.newer, "pending", "only the prompt's own completed frame ends it");
    assert.deepEqual(queued, ["newer"]);
}

// A prompt folded into a running user turn completes before that turn's result,
// and the running turn keeps its own outcome.
{
    const { outcomes, queued } = await run(["running", "folded"], [
        echo("running"), lifecycle("running", "started"), lifecycle("folded", "started"),
        lifecycle("folded", "completed"), result({ user_message_uuid: "running" }),
        lifecycle("running", "completed"), idle,
    ]);
    assert.equal(outcomes.folded.stopReason, "end_turn", "the folded prompt settles at its completed frame");
    assert.equal(outcomes.running.usage.totalTokens, 8, "the running turn settles at its own result");
    assert.deepEqual(queued, []);
}

// A cancelled terminal frame is not success: cancel() owns that settlement.
{
    const { outcomes } = await run(["dropped"], [lifecycle("dropped", "started"), lifecycle("dropped", "cancelled")]);
    assert.equal(outcomes.dropped, "pending", "a cancelled frame never reports end_turn");
}

console.log("claude absorbed-prompt patch: ok");
