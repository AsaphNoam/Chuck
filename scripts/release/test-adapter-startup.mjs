#!/usr/bin/env node
// Starts each packaged ACP adapter with an external provider fixture and completes the
// ACP initialize and session/new handshakes (TS-06.R49). No credentials or
// model calls are needed.
//
//   node test-adapter-startup.mjs RUNTIME
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";

const [runtimeArg] = process.argv.slice(2);
const runtime = path.resolve(runtimeArg);
const home = await mkdtemp(path.join(tmpdir(), "chuck-adapter-"));
const quote = (arg) => "'" + arg.replaceAll("'", "'\\''") + "'";
const fixture = fileURLToPath(new URL("./fake-provider.mjs", import.meta.url));

async function launcher(provider) {
    const executable = path.join(home, `external-${provider}`);
    const command = [process.execPath, fixture, provider, "installed"].map(quote).join(" ");
    await writeFile(executable, `#!/bin/sh\nexec ${command} "$@"\n`, { mode: 0o700 });
    return executable;
}

async function start(name, env) {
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
    const failed = new Promise((_, reject) => {
        child.once("error", reject);
        child.once("exit", (code, signal) => reject(new Error(`exited with ${code ?? signal}\n${log}`)));
        lines.on("line", (line) => {
            try {
                const message = JSON.parse(line);
                requests.get(message.id)?.(message);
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
            child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", id, method, params })}\n`);
        }),
    ]);
    try {
        const startup = (async () => {
            const init = await request(1, "initialize", { protocolVersion: 1, clientCapabilities: {} });
            assert.equal(init.result?.protocolVersion, 1, JSON.stringify(init));
            const session = await request(2, "session/new", { cwd: home, mcpServers: [] });
            assert.ok(session.result?.sessionId, JSON.stringify(session));
        })();
        const timeout = new Promise((_, reject) => {
            timer = setTimeout(() => reject(new Error(`startup did not finish within 30 seconds\n${log}`)), 30_000);
        });
        await Promise.race([startup, timeout]);
        console.log(`${name}: started`);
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
    await start("claude-agent-acp", { CLAUDE_CODE_EXECUTABLE: await launcher("claude"), CLAUDE_CONFIG_DIR: path.join(home, "claude") });
    await start("codex-acp", { CODEX_PATH: await launcher("codex"), CODEX_HOME: path.join(home, "codex") });
    await assert.rejects(start("claude-agent-acp", { CLAUDE_CODE_EXECUTABLE: path.join(home, "missing-claude"), CLAUDE_CONFIG_DIR: path.join(home, "claude") }),
        /Claude Code native binary not found at .*missing-claude/);
    await assert.rejects(start("codex-acp", { CODEX_PATH: path.join(home, "missing-codex"), CODEX_HOME: path.join(home, "codex") }),
        /spawn .*missing-codex ENOENT/);
} finally {
    await rm(home, { recursive: true, force: true, maxRetries: 5 });
}
