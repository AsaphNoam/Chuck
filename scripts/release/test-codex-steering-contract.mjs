#!/usr/bin/env node
// Contract test for Codex ACP's upstream idle-safe steering (TS-04.R120), which
// replaces Chuck's former version-locked patch. The entrypoint starts a server on
// import, so this executes the bundle's own steering methods against a stubbed
// app-server client and session state; it does not start Codex.
//
// Contract: with `_meta.steering.idleBehavior:"promptRequired"` a steer either
// joins the running turn (`injected`) or leaves the input host-owned
// (`promptRequired`, or `failed`) — it never reserves or starts a turn.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const runtime = path.resolve(process.argv[2] ?? path.dirname(fileURLToPath(import.meta.url)));
const source = await readFile(path.join(runtime, "node_modules/@agentclientprotocol/codex-acp/dist/index.js"), "utf8");

// A class method of the adapter, from its two-space-indented header to its close.
const method = (header) => {
    const start = source.indexOf(`\n  ${header}`);
    assert.ok(start > 0, `${header} exists`);
    const end = source.indexOf("\n  }\n", start);
    assert.ok(end > start, `${header} ends`);
    return source.slice(start + 1, end + 4);
};
const fn = (header) => {
    const start = source.indexOf(`\n${header}`);
    assert.ok(start > 0, `${header} exists`);
    return source.slice(start + 1, source.indexOf("\n}\n", start) + 2);
};
const methods = [
    "async executeOrQueueSteeringRequest(",
    "async performSteeringRequest(",
    "async tryInjectSteeringRequest(",
    "async injectSteerIntoActiveTurn(",
    "async sendSteerToActiveTurn(",
    "async getSteerableTurnId(",
    "isNoActiveTurnToSteerError(",
    "parseSessionSteerParams(",
].map(method).join("\n");

class RequestError extends Error {
    static invalidParams(_data, message) { return new RequestError(message ?? "invalid params"); }
    static methodNotFound(method) { return Object.assign(new RequestError(method), { code: -32601 }); }
    static requestCancelled() { return new RequestError("cancelled"); }
    static internalError(_data, message) { return new RequestError(message); }
}
class SteerLanding {
    constructor() { this.hasLanded = false; this.result = new Promise(() => {}); }
    ended() {}
}
const Steering = new Function(
    "RequestError", "SteerLanding", "logger", "randomUUID5", "assertPromptContentSupported", "isRecord2",
    `${fn("function codexRunningTurnId(")}
     ${fn("function errorText(")}
     ${fn("function isNonSteerableTurnError(")}
     return class Steering { ${methods} };`,
)(RequestError, SteerLanding, { log() {}, error() {} }, () => "uuid-1", () => {},
    (v) => typeof v === "object" && v !== null && !Array.isArray(v));

// One session with a controllable app-server. steerTurn may reject, and may
// end the running turn first, to schedule the completion race.
function agent({ currentTurnId = null, pendingTurn, activePrompt, steer = async () => {}, notify = async () => {} } = {}) {
    const a = new Steering();
    const sessionState = { sessionId: "s1", currentTurnId, interruptTurnId: null, supportedInputModalities: ["text"] };
    const effects = { steers: 0, reservations: 0, newTurns: 0 };
    Object.assign(a, {
        activePrompts: new Map(activePrompt ? [["s1", activePrompt]] : []),
        pendingTurnStarts: new Map(pendingTurn ? [["s1", { promise: Promise.resolve(pendingTurn) }]] : []),
        pendingSteerLandings: new Map(),
        codexAcpClient: {
            steerTurn: async (req) => { effects.steers++; return steer(req, sessionState); },
            waitForSessionNotifications: notify,
        },
        runWithProcessCheck: (operation) => operation(),
        assertInstructionsReady() {},
        assertSteerInputSupported() {},
        sessionIsClosing: () => false,
        getSessionState: () => sessionState,
        getSteeringQueue: () => ({ enqueue: (params, insertion, reservation) => a.performSteeringRequest(params, insertion, reservation) }),
        acquireTurnStartReservation() { effects.reservations++; return { wait: Promise.resolve(), release() {} }; },
        async startNewTurnFromSteering() { effects.newTurns++; return { outcome: "startedNewTurn" }; },
    });
    return { a, effects, sessionState };
}
const steer = (a, idle = true) => a.executeOrQueueSteeringRequest({
    sessionId: "s1", prompt: [{ type: "text", text: "hi" }],
    ...(idle ? { _meta: { steering: { idleBehavior: "promptRequired" } } } : {}),
});
const promptRequired = { outcome: "promptRequired", reason: "noRunningTurn" };
const hostOwned = (effects, label) => {
    assert.equal(effects.reservations, 0, `${label}: no turn-start reservation`);
    assert.equal(effects.newTurns, 0, `${label}: no adapter-owned turn`);
};

{ // Idle: nothing runs, so the host keeps the input.
    const { a, effects } = agent();
    assert.deepEqual(await steer(a), promptRequired, "idle steer is promptRequired");
    assert.equal(effects.steers, 0, "idle: no app-server steer");
    hostOwned(effects, "idle");
}
{ // Running: the steer joins the executing turn.
    const { a, effects } = agent({ currentTurnId: "t1" });
    assert.deepEqual(await steer(a), { outcome: "injected" }, "running steer is injected");
    assert.equal(effects.steers, 1, "running: one app-server steer");
    hostOwned(effects, "running");
}
{ // Starting: a turn that is still opening is steerable once it starts.
    const { a } = agent({ pendingTurn: "t2" });
    assert.deepEqual(await steer(a), { outcome: "injected" }, "steer waits for a starting turn");
}
{ // Completion race: the turn ends while the steer is in flight.
    const { a, effects } = agent({
        currentTurnId: "t1",
        steer: async (_req, state) => { state.currentTurnId = null; throw new Error("no active turn to steer"); },
    });
    assert.deepEqual(await steer(a), promptRequired, "a steer that loses the race is promptRequired");
    hostOwned(effects, "race");
}
{ // The app-server reports no active turn before the session state catches up.
    const { a, effects } = agent({ currentTurnId: "t1", steer: async () => { throw new Error("No active turn to steer"); } });
    assert.deepEqual(await steer(a), promptRequired, "a stale running turn is promptRequired");
    hostOwned(effects, "stale running turn");
}
for (const [label, activePrompt] of [
    ["cancel requested", { cancelRequested: true, inputKind: { kind: "prompt" } }],
    ["compact", { cancelRequested: false, inputKind: { kind: "codexTurnCommand", name: "compact" } }],
    ["review", { cancelRequested: false, inputKind: { kind: "codexTurnCommand", name: "review" } }],
]) {
    const { a, effects } = agent({ currentTurnId: "t1", activePrompt });
    assert.deepEqual(await steer(a), promptRequired, `${label}: promptRequired`);
    assert.equal(effects.steers, 0, `${label}: no app-server steer`);
    hostOwned(effects, label);
}
{ // A refusal while the turn still runs (e.g. a turn awaiting plan approval
  // the app-server will not steer) answers `failed`; it does not start a turn.
    const { a, effects } = agent({ currentTurnId: "t1", steer: async () => { throw new Error("turn is awaiting approval"); } });
    assert.deepEqual(await steer(a), { outcome: "failed" }, "refused running steer fails");
    hostOwned(effects, "refused running steer");
}
for (const endsBeforeRefusal of [false, true]) {
    const { a, effects } = agent({
        currentTurnId: "t1",
        steer: async (_req, state) => {
            if (endsBeforeRefusal) state.currentTurnId = null;
            throw Object.assign(new Error("Method not found"), { code: -32601 });
        },
    });
    await assert.rejects(steer(a), { code: -32601, message: "_session/steering" });
    hostOwned(effects, "installed CLI does not implement turn/steer");
}
{ // Without the member, upstream still starts a detached turn: the request
  // member, not the general steering advertisement, carries the contract.
    const { a, effects } = agent();
    assert.deepEqual(await steer(a, false), { outcome: "startedNewTurn" }, "legacy idle steer starts a turn");
    assert.equal(effects.reservations, 1, "legacy idle steer reserves a turn");
}
{ // Only the reviewed member value is accepted.
    const a = new Steering();
    assert.throws(() => a.parseSessionSteerParams({ sessionId: "s1", prompt: [], _meta: { steering: { idleBehavior: "queue" } } }),
        /unsupported steering idleBehavior/, "unknown idleBehavior is rejected");
    assert.deepEqual(a.parseSessionSteerParams({ sessionId: "s1", prompt: [], _meta: { steering: { idleBehavior: "promptRequired" }, other: 1 } }),
        { sessionId: "s1", prompt: [], _meta: { steering: { idleBehavior: "promptRequired" } } }, "promptRequired is forwarded");
}
console.log("Codex steering contract checks passed (stubbed app-server client).");
