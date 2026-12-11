#!/usr/bin/env node
// Contract test for the reviewed Codex ACP ephemeral-fork patch (TS-15.R3).
// The adapter entrypoint starts a server on import, so this executes the patched
// source's own initialize `_meta` literal, SessionFork module and session/fork
// response glue against a stubbed app-server client; it does not start Codex.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const runtime = path.resolve(process.argv[2] ?? path.dirname(fileURLToPath(import.meta.url)));
const source = await readFile(path.join(runtime, "node_modules/@agentclientprotocol/codex-acp/dist/index.js"), "utf8");
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
const between = (from, to, label) => {
    const start = source.indexOf(from);
    assert.ok(start > 0, `${label} start exists`);
    const end = source.indexOf(to, start);
    assert.ok(end > start, `${label} end exists`);
    return source.slice(start, end);
};

const metaSource = between("steering: {\n        supported: true\n      },\n      chuck:", "[SESSION_READ_META_KEY]", "initialize _meta");
const meta = new Function(`return ({ ${metaSource} });`)();
assert.deepEqual(meta.chuck, { quotaRead: { version: 1 }, completeTurnForkVersion: 1, ephemeralForkVersion: 1 },
    "initialize advertises ephemeralForkVersion 1 beside the earlier Chuck capabilities");

class RequestError extends Error { static invalidParams(_data, message) { return new RequestError(message); } }
const forkModule = between("// src/SessionFork.ts\n", "// src/StoredSessionSettings.ts", "SessionFork module")
    .replace('import { createHash as createHash3 } from "node:crypto";', "");
const { forkSession } = new Function("RequestError", "createHash3", "isRewindableThread", `${forkModule}\nreturn { forkSession };`)(RequestError, createHash, () => false);

const run = async (meta3, ephemeralThread) => {
    const forks = [];
    const created = [];
    const codexClient = {
        threadReadWithHistory: async () => ({ thread: { turns: [] } }),
        threadFork: async (params) => {
            forks.push(params);
            return { thread: { id: "fork-1", path: null, ephemeral: ephemeralThread }, model: "m", reasoningEffort: null, modelProvider: "openai" };
        },
    };
    const result = await forkSession({ sessionId: "src", cwd: "/w", ...(meta3 && { _meta: meta3 }) }, [], {
        codexClient,
        refreshSkills: async () => {},
        createSessionConfig: async () => ({}),
        getResumeModelProvider: async () => "openai",
        fetchAvailableModels: async () => [],
        createCurrentModelId: () => "m",
        getCollaborationMode: () => null,
        forkCreated: (id) => created.push(id),
        releaseFailedFork: async () => {},
    });
    assert.equal(forks.length, 1, "one native fork");
    return { result, fork: forks[0], created };
};

let { result, fork, created } = await run({ chuck: { ephemeralFork: 1 } }, true);
assert.equal(fork.ephemeral, true, "the opt-in asks Codex for an ephemeral thread");
assert.deepEqual(created, [], "an ephemeral fork is never recorded in the session index");
assert.deepEqual(result.chuckEphemeralFork, { version: 1, ephemeral: true }, "the response reports what Codex created");

({ result, fork, created } = await run({ chuck: { ephemeralFork: 1 } }, false));
assert.deepEqual(result.chuckEphemeralFork, { version: 1, ephemeral: false }, "a persisted thread is reported, never claimed ephemeral");

({ result, fork, created } = await run({ chuck: { ephemeralFork: true } }, true));
assert.equal("ephemeral" in fork, false, "only the versioned opt-in selects an ephemeral fork");

({ result, fork, created } = await run(undefined, false));
assert.equal("ephemeral" in fork, false, "a plain fork is unchanged");
assert.deepEqual(created, ["fork-1"], "a plain fork is still indexed");
assert.equal("chuckEphemeralFork" in result, false, "a plain fork carries no ephemeral report");

assert.ok(source.includes("return [sessionId, sessionModelState, sessionModeState, sessionMetadata.chuckCompleteTurn, sessionMetadata.chuckEphemeralFork];"),
    "session creation hands the ephemeral report to the response");

// The agent's session/fork response carries each Chuck proof it has, and nothing otherwise.
const method = between("  async createFork(params) {\n    if (this.providerUpdate", "\n  async forkSessionV2(params)", "agent createFork");
const body = method.slice(method.indexOf("{") + 1, method.lastIndexOf("}"));
const respond = new AsyncFunction("logger", "params", body);
const agent = (completeTurn, ephemeralFork) => ({
    providerUpdate: null,
    ensureAppServer: () => null,
    tryCreateSession: async () => ["fork-1", {}, { currentModeId: "read-only" }, completeTurn, ephemeralFork],
    createSessionConfigOptionsResponse: () => ({ configOptions: [] }),
    getSessionState: () => ({}),
    handleError: async () => {},
});
const logger = { log() {} };
const proof = { version: 1, sourceMessageId: "a1", complete: true };
const base = { sessionId: "fork-1", modes: { currentModeId: "read-only" }, configOptions: [] };
assert.deepEqual(await respond.call(agent(undefined, { version: 1, ephemeral: true }), logger, { sessionId: "src" }),
    { ...base, _meta: { chuck: { ephemeralFork: { version: 1, ephemeral: true } } } }, "fork response carries the ephemeral report");
assert.deepEqual(await respond.call(agent(proof, undefined), logger, { sessionId: "src" }),
    { ...base, _meta: { chuck: { completeTurn: proof } } }, "the complete-turn proof is unchanged");
assert.deepEqual(await respond.call(agent(undefined, undefined), logger, { sessionId: "src" }), base, "a plain fork response is unchanged");
console.log("Codex ephemeral fork patch contract checks passed (stubbed app-server client).");
