#!/usr/bin/env node
// Starts each packaged ACP adapter with its bundled provider and completes the
// ACP initialize handshake (TS-06.R41). It needs no credentials: nothing signs
// in, opens a session or sends a prompt.
//
//   node test-adapter-startup.mjs RUNTIME CLAUDE_RELATIVE_PATH CODEX_RELATIVE_PATH
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdir, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { createInterface } from "node:readline";

const [runtimeArg, claude, codex] = process.argv.slice(2);
const runtime = path.resolve(runtimeArg);
const home = await mkdtemp(path.join(tmpdir(), "chuck-adapter-"));

async function start(name, env) {
    const child = spawn(process.execPath, [path.join(runtime, "node_modules/@agentclientprotocol", name, "dist/index.js")], {
        cwd: home,
        env: { PATH: "/usr/bin:/bin", HOME: home, ...env },
        stdio: ["pipe", "pipe", "pipe"],
    });
    let log = "";
    child.stderr.on("data", (chunk) => { log += chunk; });
    const exited = new Promise((resolve) => child.once("exit", resolve));
    let timer;
    try {
        const reply = await new Promise((resolve, reject) => {
            timer = setTimeout(() => reject(new Error(`no initialize reply within 30 seconds\n${log}`)), 30_000);
            child.once("error", reject);
            child.once("exit", (code, signal) => reject(new Error(`exited with ${code ?? signal}\n${log}`)));
            createInterface({ input: child.stdout }).on("line", (line) => {
                const message = JSON.parse(line);
                if (message.id === 1) resolve(message);
            });
            child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: 1, clientCapabilities: {} } })}\n`);
        });
        assert.equal(reply.result?.protocolVersion, 1, JSON.stringify(reply));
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
    await start("claude-agent-acp", { CLAUDE_CODE_EXECUTABLE: path.join(runtime, claude), CLAUDE_CONFIG_DIR: path.join(home, "claude") });
    await start("codex-acp", { CODEX_PATH: path.join(runtime, codex), CODEX_HOME: path.join(home, "codex") });
} finally {
    await rm(home, { recursive: true, force: true, maxRetries: 5 });
}
