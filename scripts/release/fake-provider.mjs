#!/usr/bin/env node
// A stand-in for the Claude Code and Codex CLIs, used by
// test-packaged-journey.mjs. It speaks just enough of each native protocol for
// the packaged ACP adapters to hold a conversation, and signs every reply with
// the label it was installed under, so a reply proves which executable ran.
//
//   fake-provider.mjs claude|codex LABEL ARGUMENTS...
//
// Its behavior follows the prompt alone:
//   CALL <tool> <json>       calls that Chuck coordination tool
//   WHERE                    names the folder the conversation works in
//   an assigned Chuck task   reports success for it
//   anything else            is repeated back
import { randomUUID } from "node:crypto";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import path from "node:path";
import { createInterface } from "node:readline";

const [provider, label, ...args] = process.argv.slice(2);
const versions = label === "updated" ? { claude: "2.1.401", codex: "0.1.1" } : { claude: "2.1.400", codex: "0.1.0" };
const version = label === "unsupported-settings" ? "2.1.327" : versions[provider];
const lines = createInterface({ input: process.stdin });
const send = (message) => process.stdout.write(`${JSON.stringify(message)}\n`);

// Conversations survive the process, as they do for the real CLIs.
const conversations = path.join(process.env.HOME, `.fake-${provider}`);
const remember = (id) => { mkdirSync(conversations, { recursive: true }); writeFileSync(path.join(conversations, id), ""); };
const known = (id) => existsSync(path.join(conversations, id));

// callTool makes one call over MCP's streamable HTTP transport.
async function callTool(server, name, params) {
    let session;
    const post = async (body) => {
        const reply = await fetch(server.url, {
            method: "POST",
            headers: {
                "content-type": "application/json", accept: "application/json, text/event-stream",
                ...server.headers, ...(session ? { "mcp-session-id": session } : {}),
            },
            body: JSON.stringify({ jsonrpc: "2.0", ...body }),
        });
        session ??= reply.headers.get("mcp-session-id");
        const text = await reply.text();
        if (!reply.ok) throw new Error(`${body.method}: ${reply.status} ${text}`);
        if (body.id === undefined) return undefined;
        const json = text.startsWith("{") ? text : text.split("\n").find((line) => line.startsWith("data:"))?.slice(5);
        const message = JSON.parse(json);
        if (message.error || message.result?.isError) throw new Error(JSON.stringify(message));
        return message.result;
    };
    await post({ id: 1, method: "initialize", params: { protocolVersion: "2025-03-26", capabilities: {}, clientInfo: { name: "fake", version: "1" } } });
    await post({ method: "notifications/initialized" });
    return post({ id: 2, method: "tools/call", params: { name, arguments: params } });
}

async function answer(prompt, server, resumed, cwd) {
    const signature = `${provider} ${label}${resumed ? " resumed" : ""}`;
    try {
        const call = prompt.match(/CALL (\w+) (\{.*\})/);
        if (call) {
            await callTool(server, call[1], JSON.parse(call[2]));
            return `${signature} called ${call[1]}`;
        }
        const handle = prompt.match(/execution_handle\W+(ta_[0-9a-f]+)/);
        if (handle) {
            await callTool(server, "report_task_result", { outcome: "success", summary: `${signature} finished`, execution_handle: handle[1] });
            return `${signature} reported its task`;
        }
    } catch (error) {
        return `${signature} failed: ${error.message}`;
    }
    if (prompt.includes("WHERE")) return `${signature} is in ${cwd}`;
    return `${signature} heard: ${prompt}`;
}

const textOf = (content) => (typeof content === "string" ? content
    : content.filter((block) => block.type === "text").map((block) => block.text).join("\n"));

function claude() {
    if (label === "unsupported-settings") {
        process.stderr.write("error: unknown option '--initialize-fields=settings'\n");
        process.exit(2);
    }
    const option = (name) => {
        const at = args.findIndex((arg) => arg === name || arg.startsWith(`${name}=`));
        if (at < 0) return undefined;
        return args[at] === name ? args[at + 1] : args[at].slice(name.length + 1);
    };
    if (option("--input-format") !== "stream-json") {
        // Interactive: what an embedded terminal shows.
        process.stdout.write(`${provider} ${label} terminal ready\r\n`);
        lines.on("line", (line) => process.stdout.write(`${provider} ${label} heard: ${line}\r\n`));
        return;
    }
    const resumed = option("--resume");
    if (resumed && !known(resumed)) {
        process.stderr.write(`No conversation found with session ID: ${resumed}\n`);
        process.exit(1);
    }
    const session_id = resumed ?? option("--session-id") ?? randomUUID();
    let server;
    const model = "fake";
    const permissions = new Map();
    const emit = (message) => send({ session_id, uuid: randomUUID(), ...message });
    let turns = Promise.resolve();
    lines.on("line", (line) => {
        const message = JSON.parse(line);
        if (message.type === "control_request") {
            // The adapter sends servers and settings here and ends a session
            // whose CLI does not confirm them.
            if (message.request.subtype === "initialize") server = message.request.mcpServers?.["chuck-messaging"];
            if (label === "background" && message.request.subtype === "stop_task") {
                const taskID = message.request.task_id;
                assert.ok(["fixture-stoppable", "fixture-refused"].includes(taskID));
                const response = taskID === "fixture-stoppable"
                    ? { subtype: "success", response: {} }
                    : { subtype: "error", error: "Task cannot be stopped while it is finishing" };
                send({ type: "control_response", response: { ...response, request_id: message.request_id } });
                return;
            }
            const response = message.request.subtype === "initialize" ? {
                hooks_applied: true, settings_applied: true, mcp_servers_applied: true, plugins_applied: true,
                disallowed_tools_applied: true, additional_directories_applied: true,
                commands: [], agents: [], output_style: "default", available_output_styles: ["default"], account: { apiKeySource: "user" },
                models: [{ value: model, displayName: "Fake", description: "Fake model" }],
            } : {};
            send({ type: "control_response", response: { subtype: "success", request_id: message.request_id, response } });
        } else if (message.type === "control_response") {
            const response = message.response;
            const settle = permissions.get(response.request_id);
            permissions.delete(response.request_id);
            settle?.(response);
        } else if (message.type === "user") {
            turns = turns.then(async () => {
                remember(session_id);
                emit({ type: "system", subtype: "init", cwd: process.cwd(), tools: [], mcp_servers: [], model, permissionMode: "default", slash_commands: [], apiKeySource: "user", output_style: "default", skills: [], plugins: [], claude_code_version: version });
                emit({ type: "system", subtype: "session_state_changed", state: "running" });
                emit({ ...message, isReplay: true, uuid: message.uuid });
                if (label === "background") {
                    for (const behavior of ["allow", "deny"]) {
                        const requestID = randomUUID();
                        const toolID = randomUUID();
                        const reply = await new Promise((resolve) => {
                            permissions.set(requestID, resolve);
                            send({ type: "control_request", request_id: requestID, request: {
                                subtype: "can_use_tool", tool_name: "Bash", tool_use_id: toolID,
                                input: { command: `fixture-${behavior}` },
                            } });
                        });
                        assert.equal(reply.subtype, "success");
                        assert.equal(reply.response.behavior, behavior);
                        emit({ type: "user", parent_tool_use_id: null, message: { role: "user", content: [{
                            type: "tool_result", tool_use_id: toolID, content: `fixture ${behavior}`, is_error: behavior === "deny",
                        }] } });
                    }
                    for (const taskID of ["fixture-stoppable", "fixture-refused"]) {
                        emit({ type: "system", subtype: "task_started", task_id: taskID,
                            tool_use_id: `tool-${taskID}`, description: taskID, task_type: "local_bash", is_backgrounded: true });
                    }
                }
                const text = await answer(textOf(message.message.content), server, resumed !== undefined, process.cwd());
                const usage = { input_tokens: 1, output_tokens: 1, cache_creation_input_tokens: 0, cache_read_input_tokens: 0 };
                if (label === "steering" && textOf(message.message.content) === "start") {
                    emit({ type: "assistant", parent_tool_use_id: null, message: { id: `msg_${randomUUID()}`, type: "message", role: "assistant", model,
                        content: [{ type: "text", text: "waiting for the steering fixture" }], stop_reason: null, stop_sequence: null, usage } });
                    return;
                }
                if (label === "steering") {
                    assert.equal(message.priority, "now");
                    assert.equal(textOf(message.message.content), "correction");
                }
                emit({ type: "assistant", parent_tool_use_id: null, message: { id: `msg_${randomUUID()}`, type: "message", role: "assistant", model, content: [{ type: "text", text }], stop_reason: "end_turn", stop_sequence: null, usage } });
                emit({ type: "result", subtype: "success", is_error: false, duration_ms: 1, duration_api_ms: 1, num_turns: 1, result: text, stop_reason: "end_turn", total_cost_usd: 0, usage, modelUsage: {}, permission_denials: [], user_message_uuid: message.uuid });
                emit({ type: "system", subtype: "session_state_changed", state: "idle" });
            });
        }
    });
    lines.on("close", () => turns.then(() => process.exit(0)));
}

function codex() {
    if (args[0] !== "app-server") {
        process.stdout.write(`codex-cli ${version}\n`);
        return;
    }
    if (label === "missing-app-server") {
        process.stderr.write("error: unrecognized subcommand 'app-server'\n");
        process.exit(2);
    }
    const model = "fake";
    const threads = new Map();
    const terminals = new Map();
    const cancellableTurns = new Map();
    const modelRow = (id, efforts, additionalSpeedTiers) => ({
        id, model: id, displayName: id, description: "Fixture model", hidden: false, isDefault: id === model,
        inputModalities: ["text"], supportedReasoningEfforts: efforts.map((reasoningEffort) => ({ reasoningEffort, description: "" })),
        defaultReasoningEffort: "medium", supportsPersonality: false, additionalSpeedTiers,
    });
    const callbacks = new Map();
    let nextCallback = 0;
    let releaseSteeringFixture;
    const request = (method, params) => new Promise((resolve, reject) => {
        const id = `fixture-${++nextCallback}`;
        callbacks.set(id, { resolve, reject });
        send({ id, method, params });
    });
    const open = (id, params, resumed) => {
        const server = params.config?.mcp_servers?.["chuck-messaging"];
        threads.set(id, { server: server && { url: server.url, headers: server.http_headers }, resumed, cwd: params.cwd });
        remember(id);
        return {
            thread: { id, preview: "", ephemeral: false, modelProvider: "openai", createdAt: 0, updatedAt: 0, status: { type: "idle" }, path: null, cwd: params.cwd ?? process.cwd(), cliVersion: version, source: "appServer", turns: [] },
            model, modelProvider: "openai", serviceTier: null, cwd: params.cwd ?? process.cwd(), approvalPolicy: "never", approvalsReviewer: "user", sandbox: { type: "dangerFullAccess" }, reasoningEffort: "medium",
        };
    };
    const turn = async (threadId, turnId, input) => {
        const { server, resumed, cwd } = threads.get(threadId);
        const notify = (method, params) => send({ method, params: { threadId, ...params } });
        const state = (status) => ({ id: turnId, items: [], status, error: null });
        notify("turn/started", { turn: state("inProgress") });
        if (label === "updated" && textOf(input) === "cancel fixture") {
            cancellableTurns.set(threadId, turnId);
            const item = { type: "agentMessage", id: randomUUID(), text: "" };
            notify("item/started", { turnId, item });
            notify("item/agentMessage/delta", { turnId, itemId: item.id, delta: "waiting for cancellation" });
            return;
        }
        if (label === "unsupported-steering") {
            const waiting = new Promise((resolve) => { releaseSteeringFixture = resolve; });
            const item = { type: "agentMessage", id: randomUUID(), text: "waiting for the steering fixture" };
            notify("item/started", { turnId, item: { ...item, text: "" } });
            notify("item/agentMessage/delta", { turnId, itemId: item.id, delta: item.text });
            await waiting;
            notify("item/completed", { turnId, item });
        }
        if (label === "interactive" && !resumed) {
            for (const decision of ["accept", "decline"]) {
                const approval = await request("item/commandExecution/requestApproval", {
                    threadId, turnId, itemId: randomUUID(), command: "fixture-command",
                    cwd, availableDecisions: ["accept", "decline", "cancel"],
                });
                assert.deepEqual(approval, { decision });
            }
            const input = await request("item/tool/requestUserInput", {
                threadId, turnId, itemId: randomUUID(), autoResolutionMs: null,
                questions: [{ id: "branch", header: "Branch", question: "Which branch?", isOther: false, isSecret: false,
                    options: [{ label: "main", description: "Primary" }, { label: "test", description: "Test" }] }],
            });
            assert.deepEqual(input, { answers: { branch: { answers: ["test"] } } });
            const child = "fixture-native-child";
            notify("item/completed", { turnId, item: {
                type: "collabAgentToolCall", id: "fixture-spawn", tool: "spawnAgent", status: "completed",
                senderThreadId: threadId, receiverThreadIds: [child, "fixture-unobserved-child"],
                prompt: "Fixture child work", agentsStates: {},
            } });
            notify("item/completed", { turnId, item: {
                type: "subAgentActivity", id: "fixture-child-activity", agentThreadId: child,
                agentPath: "/root/worker", kind: "message", model: "fake",
            } });
            send({ method: "turn/completed", params: { threadId: child, turn: { ...state("completed"), id: "fixture-child-turn" } } });
            send({ method: "turn/completed", params: {
                threadId: "fixture-unobserved-child", turn: { ...state("failed"), id: "fixture-unobserved-turn" },
            } });
            for (const id of ["fixture-stoppable", "fixture-refused"]) {
                const terminal = { itemId: id, processId: id, command: id, cwd };
                terminals.set(id, terminal);
                notify("item/started", { turnId, item: { ...terminal, id, type: "commandExecution",
                    status: "inProgress", commandActions: [] } });
            }
            notify("turn/diff/updated", { turnId, diff: [
                "diff --git a/fixture.txt b/fixture.txt",
                "--- a/fixture.txt", "+++ b/fixture.txt", "@@ -1 +1 @@", "-old", "+new", "",
            ].join("\n") });
        }
        const text = await answer(textOf(input), server, resumed, cwd);
        const item = { type: "agentMessage", id: randomUUID(), text };
        notify("item/started", { turnId, item: { ...item, text: "" } });
        notify("item/agentMessage/delta", { turnId, itemId: item.id, delta: text });
        notify("item/completed", { turnId, item });
        notify("turn/completed", { turn: state("completed") });
    };
    const methods = {
        initialize: () => ({ userAgent: "fake", codexHome: process.env.CODEX_HOME ?? path.join(process.env.HOME, ".codex"), platformFamily: "unix", platformOs: "linux" }),
        "account/read": () => ({ account: null, requiresOpenaiAuth: false }),
        "config/read": () => ({ config: {}, origins: {}, layers: [] }),
        "skills/list": () => ({ data: [] }),
        "mcpServerStatus/list": () => ({ data: [], nextCursor: null }),
        "model/list": () => ({
            nextCursor: null, data: label === "interactive"
                ? [modelRow(model, ["medium"], []), modelRow("fake-fast", ["medium", "high"], ["fast"])]
                : [modelRow(model, ["medium"], [])],
        }),
        "thread/start": (params) => open(randomUUID(), params, false),
        "thread/resume": (params) => {
            if (!known(params.threadId)) throw new Error(`no rollout found for thread id ${params.threadId}`);
            return open(params.threadId, params, true);
        },
        "thread/read": (params) => ({ thread: { id: params.threadId, turns: [] } }),
        "thread/turns/list": () => ({ data: [], nextCursor: null }),
        "thread/items/list": () => ({ data: [], nextCursor: null }),
        "thread/goal/get": () => ({ goal: null }),
        "thread/backgroundTerminals/list": () => ({ data: [...terminals.values()], nextCursor: null }),
    };
    lines.on("line", (line) => {
        const { id, method, params, result, error } = JSON.parse(line);
        if (id === undefined) return;
        if (method === undefined) {
            const callback = callbacks.get(id);
            callbacks.delete(id);
            if (error) callback?.reject(new Error(error.message));
            else callback?.resolve(result);
            return;
        }
        if (method === "turn/steer" && label === "unsupported-steering") {
            send({ id, error: { code: -32601, message: "Method not found" } });
            releaseSteeringFixture?.();
            return;
        }
        if (method === "thread/backgroundTerminals/terminate" && label === "interactive") {
            assert.ok(threads.has(params.threadId));
            assert.ok(terminals.has(params.processId));
            if (params.processId === "fixture-refused") send({ id, error: { code: -32601, message: "Method not found" } });
            else {
                terminals.delete(params.processId);
                send({ id, result: { terminated: true } });
            }
            return;
        }
        if (method === "turn/interrupt" && label === "updated") {
            const { threadId, turnId } = params;
            assert.equal(turnId, cancellableTurns.get(threadId));
            assert.ok(cancellableTurns.delete(threadId));
            writeFileSync(path.join(process.env.HOME, "codex-interrupted"), threadId, { flag: "wx" });
            send({ id, result: {} });
            send({ method: "turn/completed", params: { threadId, turn: { id: turnId, items: [], status: "interrupted", error: null } } });
            return;
        }
        if (method === "turn/start") {
            if (label === "interactive") {
                assert.equal(params.model, "fake-fast");
                assert.equal(params.effort, "high");
                assert.equal(params.serviceTier, "fast");
            }
            const turnId = randomUUID();
            send({ id, result: { turn: { id: turnId, items: [], status: "inProgress", error: null } } });
            void turn(params.threadId, turnId, params.input);
            return;
        }
        try {
            send({ id, result: methods[method]?.(params ?? {}) ?? {} });
        } catch (error) {
            send({ id, error: { code: -32600, message: error.message } });
        }
    });
    lines.on("close", () => process.exit(0));
}

if (args.includes("--version")) {
    const identity = provider === "claude" ? `${version} (Claude Code)` : `codex-cli ${version}`;
    process.stdout.write(`${label === "unknown-version" ? "development snapshot" : identity}\n`);
} else if (provider === "claude") {
    claude();
} else {
    codex();
}
