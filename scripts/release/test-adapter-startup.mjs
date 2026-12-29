#!/usr/bin/env node
// Exercises the packaged adapters against external provider fixtures
// (TS-04.R149, TS-06.R49). No credentials or model calls are needed.
//
//   node test-adapter-startup.mjs RUNTIME
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { createInterface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";

const [runtimeArg] = process.argv.slice(2);
const runtime = path.resolve(runtimeArg);
const home = await realpath(await mkdtemp(path.join(tmpdir(), "chuck-adapter-")));
const quote = (arg) => "'" + arg.replaceAll("'", "'\\''") + "'";
const fixture = fileURLToPath(new URL("./fake-provider.mjs", import.meta.url));

function permissionChoice(params, kind) {
    const option = params.options.find((item) => item.kind === kind);
    assert.ok(option, JSON.stringify(params.options));
    return { outcome: { outcome: "selected", optionId: option.optionId } };
}

async function launcher(provider, label = "installed") {
    const executable = path.join(home, `external-${provider}-${label}`);
    const command = [process.execPath, fixture, provider, label].map(quote).join(" ");
    await writeFile(executable, `#!/bin/sh\nexec ${command} "$@"\n`, { mode: 0o700 });
    return executable;
}

async function start(name, env, { steering, resume, exchange, onRequest, settings, background, reportPaths, nativeChild, cancel } = {}) {
    const child = spawn(process.execPath, [path.join(runtime, "node_modules/@agentclientprotocol", name, "dist/index.js")], {
        cwd: home,
        env: { PATH: "/usr/bin:/bin", HOME: home, ...env },
        stdio: ["pipe", "pipe", "pipe"],
    });
    let log = "";
    child.stderr.on("data", (chunk) => { log += chunk; });
    const exited = new Promise((resolve) => child.once("close", resolve));
    const lines = createInterface({ input: child.stdout });
    const requests = new Map();
    const updates = [];
    let updateArrived = () => {};
    const waitForUpdate = async (predicate) => {
        while (!predicate(updates)) await new Promise((resolve) => { updateArrived = resolve; });
    };
    const send = (message) => child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}\n`);
    let waitingForSteering;
    const steerable = new Promise((resolve) => { waitingForSteering = resolve; });
    const failed = new Promise((_, reject) => {
        child.once("error", reject);
        child.stdin.once("error", reject);
        child.once("exit", (code, signal) => reject(new Error(`exited with ${code ?? signal}\n${log}`)));
        lines.on("line", (line) => {
            try {
                const message = JSON.parse(line);
                if (message.method && message.id !== undefined) {
                    if (!onRequest) throw new Error(`unexpected adapter request: ${message.method}`);
                    send({ id: message.id, result: onRequest(message.method, message.params) });
                } else {
                    requests.get(message.id)?.(message);
                }
                if (message.method === "session/update") {
                    updates.push(message.params);
                    updateArrived();
                }
                if (message.method === "session/update" &&
                    message.params?.update?.content?.text === "waiting for the steering fixture") {
                    waitingForSteering();
                }
            } catch (error) {
                reject(error);
            }
        });
    });
    let timer;
    const request = (id, method, params) => Promise.race([
        failed,
        new Promise((resolve) => {
            requests.set(id, resolve);
            send({ id, method, params });
        }),
    ]);
    try {
        const startup = (async () => {
            const clientCapabilities = onRequest ? { elicitation: { form: {} } } : {};
            const capabilities = [];
            if (background) capabilities.push("asyncTasks");
            if (reportPaths) capabilities.push("agentFileChangeReport");
            if (nativeChild) {
                clientCapabilities.subagents = {};
                capabilities.push("nativeSubagentSessions");
            }
            if (capabilities.length) clientCapabilities._meta = { jetbrains: { air: { version: 1, capabilities } } };
            const init = await request(1, "initialize", { protocolVersion: 1, clientCapabilities });
            assert.equal(init.result?.protocolVersion, 1, JSON.stringify(init));
            const params = { cwd: home, mcpServers: [] };
            const session = resume
                ? await request(2, "session/load", { ...params, sessionId: resume })
                : await request(2, "session/new", params);
            assert.ok(session.result, JSON.stringify(session));
            const sessionId = session.result.sessionId ?? resume;
            assert.ok(sessionId, JSON.stringify(session));
            if (resume) assert.equal(sessionId, resume);
            let configOptions = session.result.configOptions;
            for (const [index, [configId, value]] of (settings ?? []).entries()) {
                assert.ok(configOptions.some(({ id }) => id === configId), `missing advertised ${configId}`);
                const config = await request(10 + index, "session/set_config_option", { sessionId, configId, value });
                configOptions = config.result?.configOptions;
                assert.equal(configOptions?.find(({ id }) => id === configId)?.currentValue, value, JSON.stringify(config));
            }
            if (steering) {
                assert.equal(init.result._meta?.steering?.supported, true, "adapter advertises Steer");
                const prompt = request(3, "session/prompt", { sessionId, prompt: [{ type: "text", text: "start" }] });
                await Promise.race([steerable, prompt.then((reply) => {
                    throw new Error(`the fixture prompt ended before the steering request: ${JSON.stringify(reply)}`);
                })]);
                const steered = await request(4, "_session/steering", {
                    sessionId,
                    prompt: [{ type: "text", text: "correction" }],
                    _meta: { steering: { idleBehavior: "promptRequired" } },
                });
                if (steering === "unsupported") {
                    assert.equal(steered.error?.code, -32601, JSON.stringify(steered));
                } else {
                    assert.equal(steered.result?.outcome, "injected", JSON.stringify(steered));
                }
                assert.equal((await prompt).result?.stopReason, "end_turn");
                if (steering === "injected") {
                    assert.ok(updates.some(({ update }) => update.content?.text === "claude steering heard: correction"));
                }
            }
            if (exchange) {
                const reportRequest = { version: 1, requestId: "fixture-file-report" };
                const reply = await request(5, "session/prompt", {
                    sessionId, prompt: [{ type: "text", text: exchange.input }],
                    ...(reportPaths && { _meta: { jetbrains: { air: { agentFileChangeReportRequest: reportRequest } } } }),
                });
                assert.equal(reply.result?.stopReason, "end_turn", JSON.stringify(reply));
                const text = updates.filter(({ sessionId: id, update }) =>
                    id === sessionId && update.sessionUpdate === "agent_message_chunk")
                    .map(({ update }) => update.content.text).join("");
                assert.ok(text.includes(exchange.expected), JSON.stringify(text));
                if (reportPaths) {
                    const reports = updates.filter(({ sessionId: id }) => id === sessionId)
                        .map(({ update }) => update._meta?.jetbrains?.air?.agentFileChangeReport).filter(Boolean);
                    assert.equal(reports.length, 1, JSON.stringify(reports));
                    const [report] = reports;
                    assert.equal(report.requestId, reportRequest.requestId);
                    assert.equal(report.status, "reported");
                    assert.equal(report.declaredComplete, false);
                    assert.deepEqual(report.paths, reportPaths.map((file) => path.join(home, file)));
                }
                if (nativeChild) {
                    const children = updates.filter(({ sessionId: id, update }) =>
                        id === sessionId && update.sessionUpdate === "subagent_spawned");
                    assert.deepEqual(children.map(({ update }) => update.subagentSessionId), [nativeChild]);
                    assert.ok(updates.some(({ update }) => update.sessionUpdate === "subagent_state_update" &&
                        update.subagentSessionId === nativeChild && update.state === "completed"));
                }
            }
            if (background) {
                const messages = () => updates.filter(({ sessionId: id }) => id === sessionId).map(({ update }) => update);
                await waitForUpdate(() => ["fixture-stoppable", "fixture-refused"].every((task) =>
                    messages().some(({ asyncTaskId }) => asyncTaskId === task)));
                const stop = (id, asyncTaskId) => request(id, "_session/async_task/stop", { sessionId, asyncTaskId });
                const stopped = await stop(20, "fixture-stoppable");
                assert.deepEqual(stopped.result, { stopped: true }, JSON.stringify(stopped));
                const refused = await stop(21, "fixture-refused");
                assert.ok(refused.error, JSON.stringify(refused));
                if (name === "codex-acp") {
                    assert.equal(refused.error.code, -32601, JSON.stringify(refused));
                    assert.deepEqual(refused.error.data, { method: "_session/async_task/stop", chuckReason: "codex_cli_method_unsupported" });
                }
                assert.deepEqual(messages().filter(({ sessionUpdate, state }) =>
                    sessionUpdate === "async_task_state_update" && state === "stopped").map(({ asyncTaskId }) => asyncTaskId),
                ["fixture-stoppable"]);
            }
            if (cancel) {
                const pending = request(22, "session/prompt", { sessionId, prompt: [{ type: "text", text: "cancel fixture" }] });
                await waitForUpdate((all) => all.some(({ update }) => update.content?.text === "waiting for cancellation"));
                send({ method: "session/cancel", params: { sessionId } });
                const cancelled = await pending;
                assert.equal(cancelled.result?.stopReason, "cancelled", JSON.stringify(cancelled));
                const marker = path.join(home, "codex-interrupted");
                let interrupted;
                for (let attempt = 0; attempt < 30 && !interrupted; attempt++) {
                    try { interrupted = await readFile(marker, "utf8"); }
                    catch (error) {
                        if (error.code !== "ENOENT") throw error;
                        await delay(50);
                    }
                }
                assert.equal(interrupted, sessionId, "cancellation reached the running native thread");
            }
            return sessionId;
        })();
        const timeout = new Promise((_, reject) => {
            timer = setTimeout(() => reject(new Error(`startup did not finish within 30 seconds\n${log}`)), 30_000);
        });
        const sessionId = await Promise.race([startup, timeout]);
        console.log(`${name}: started`);
        return sessionId;
    } catch (error) {
        throw new Error(`${name}: ${error.message}`);
    } finally {
        clearTimeout(timer);
        child.kill();
        await exited;
    }
}

try {
    // Codex refuses a CODEX_HOME that does not exist.
    await Promise.all(["claude", "codex"].map((name) => mkdir(path.join(home, name))));
    const claudeHome = { CLAUDE_CONFIG_DIR: path.join(home, "claude") };
    const codexHome = { CODEX_HOME: path.join(home, "codex") };
    const claude = await start("claude-agent-acp", { ...claudeHome, CLAUDE_CODE_EXECUTABLE: await launcher("claude", "unknown-version") }, {
        exchange: { input: "first", expected: "claude unknown-version heard: first" },
    });
    await start("claude-agent-acp", { ...claudeHome, CLAUDE_CODE_EXECUTABLE: await launcher("claude", "updated") }, {
        resume: claude, exchange: { input: "second", expected: "claude updated resumed heard: second" },
    });
    let claudePermissions = 0;
    await start("claude-agent-acp", { ...claudeHome, CLAUDE_CODE_EXECUTABLE: await launcher("claude", "background") }, {
        exchange: { input: "start tasks", expected: "claude background heard: start tasks" }, background: true,
        onRequest(method, params) {
            assert.equal(method, "session/request_permission");
            return permissionChoice(params, ++claudePermissions === 1 ? "allow_once" : "reject_once");
        },
    });
    assert.equal(claudePermissions, 2);
    await start("claude-agent-acp", { ...claudeHome, CLAUDE_CODE_EXECUTABLE: await launcher("claude", "steering") }, { steering: "injected" });
    await start("codex-acp", { ...codexHome, CODEX_PATH: await launcher("codex", "unsupported-steering") }, { steering: "unsupported" });

    const calls = [];
    const codex = await start("codex-acp", { ...codexHome, CODEX_PATH: await launcher("codex", "interactive") }, {
        exchange: { input: "first", expected: "codex interactive heard: first" },
        settings: [["model", "fake-fast"], ["reasoning_effort", "high"], ["fast-mode", "on"]],
        reportPaths: ["fixture.txt"],
        nativeChild: "fixture-native-child",
        background: true,
        onRequest(method, params) {
            calls.push(method);
            if (method === "session/request_permission") {
                return permissionChoice(params, calls.length === 1 ? "allow_once" : "reject_once");
            }
            assert.equal(method, "elicitation/create");
            assert.deepEqual(params.requestedSchema.properties.branch.oneOf.map((item) => item.const), ["main", "test"]);
            return { action: "accept", content: { branch: "test" } };
        },
    });
    assert.deepEqual(calls, ["session/request_permission", "session/request_permission", "elicitation/create"]);
    await start("codex-acp", { ...codexHome, CODEX_PATH: await launcher("codex", "updated") }, {
        resume: codex, exchange: { input: "second", expected: "codex updated resumed heard: second" },
        reportPaths: [], cancel: true,
    });
    await assert.rejects(start("claude-agent-acp", { CLAUDE_CODE_EXECUTABLE: path.join(home, "missing-claude"), CLAUDE_CONFIG_DIR: path.join(home, "claude") }),
        /Claude Code native binary not found at .*missing-claude/);
    await assert.rejects(start("claude-agent-acp", { CLAUDE_CODE_EXECUTABLE: await launcher("claude", "unsupported-settings"), CLAUDE_CONFIG_DIR: path.join(home, "claude") }),
        /too old: it cannot take a session's MCP servers and settings over stdin/);
    await assert.rejects(start("codex-acp", { CODEX_PATH: path.join(home, "missing-codex"), CODEX_HOME: path.join(home, "codex") }),
        /spawn .*missing-codex ENOENT/);
    await assert.rejects(start("codex-acp", { CODEX_PATH: await launcher("codex", "missing-app-server"), CODEX_HOME: path.join(home, "codex") }),
        /error: unrecognized subcommand 'app-server'/);
} finally {
    await rm(home, { recursive: true, force: true, maxRetries: 5 });
}
