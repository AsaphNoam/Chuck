#!/usr/bin/env node
// Uses an installed Chuck the way a person does, with stand-in providers under
// the packaged ACP adapters (TS-06.R44). verify-ubuntu.sh starts the dashboard
// and prepares external versions of fake-provider.mjs. Every reply carries its
// label, so each step also proves which executable Chuck selected.
//
//   node test-packaged-journey.mjs CHUCK DASHBOARD_URL FIXTURE_DIR PROVIDER_BIN
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";

const [chuck, base, fixtureDir, providerBin] = process.argv.slice(2);
const scratch = mkdtempSync(path.join(tmpdir(), "chuck-journey-"));
const types = { claude: "claude-acp", codex: "codex-acp" };
const providers = Object.keys(types);
const folder = path.join(process.env.HOME, "journey");

const chuckJSON = async (...args) => {
    try {
        return (await promisify(execFile)(chuck, [...args, "--json"], { maxBuffer: 64 << 20 })).stdout;
    } catch (error) {
        throw new Error(`chuck ${args.join(" ")}\n${error.stdout}${error.stderr}`);
    }
};
const ask = async (...args) => JSON.parse(await chuckJSON(...args));
let files = 0;
const scratchFile = () => path.join(scratch, String(++files));
const body = (value) => {
    const file = scratchFile();
    writeFileSync(file, JSON.stringify(value));
    return ["--request-file", file];
};

async function until(what, check) {
    const deadline = Date.now() + 30_000;
    for (;;) {
        const value = await check();
        if (value) return value;
        if (Date.now() > deadline) throw new Error(`no ${what} within 30 seconds`);
        await new Promise((resolve) => setTimeout(resolve, 250));
    }
}

const transcript = (agent) => chuckJSON("agent", "transcript", agent);
async function replied(agent, text) {
    try {
        await until(`"${text}"`, async () => {
            const conversation = await transcript(agent);
            // The stand-in's own word for a refused coordination call.
            if (/(claude|codex) \w+( resumed)? failed:/.test(conversation)) throw new Error("a coordination call was refused");
            return conversation.includes(text);
        });
    } catch (error) {
        throw new Error(`${error.message}; the conversation was\n${await transcript(agent)}`);
    }
}

// addProject types a path, as Ubuntu has no Browse control.
async function addProject() {
    const create = (title, cwd) => ask("project", "create", ...body({ title, cwd }));
    assert.match(JSON.stringify(await create("Missing", "~/no-such-folder")), /cwd_not_found/);
    mkdirSync(folder);
    const added = await create("Journey", "~/journey");
    assert.doesNotMatch(JSON.stringify(added), /cwd_not_found/);
    return added.project;
}

let project;
const launch = async (provider, ...options) =>
    (await ask("agent", "launch", "--role", "default", "--project", project, "--backend", provider, ...options)).agent.agent_id;

async function configureModels() {
    const etag = scratchFile();
    const { version, backends } = await ask("backend", "list", "--etag-output", etag);
    for (const provider of providers) {
        assert.equal(backends[provider].type, types[provider]);
        Object.assign(backends[provider], {
            default_model: "fake",
            models: { fake: { name: "Fake", model: "fake", efforts: [], fast: false } },
        });
    }
    await ask("backend", "replace", ...body({ version, backends }), "--etag", readFileSync(etag, "utf8").trim());
}

async function refreshProvider(provider) {
    const etag = scratchFile();
    await ask("backend", "list", "--etag-output", etag);
    return ask("backend", "refresh", "--id", provider, "--etag", readFileSync(etag, "utf8").trim());
}

function installFixture(provider, suffix = "") {
    const destination = path.join(providerBin, provider);
    const temp = destination + ".new";
    copyFileSync(path.join(fixtureDir, provider + suffix), temp);
    chmodSync(temp, 0o755);
    renameSync(temp, destination);
}

// chat covers one provider's lifecycle: launch, reply, Stop, Resume, reply.
async function chat(provider, label) {
    const agent = await launch(provider);
    await ask("agent", "send", agent, "--text", "WHERE");
    await replied(agent, `${provider} ${label} is in ${folder}`);
    await ask("agent", "stop", agent);
    await ask("agent", "resume", agent);
    await ask("agent", "send", agent, "--text", "second message");
    await replied(agent, `${provider} ${label} resumed heard: second message`);
    console.log(`${provider} ${label}: chat in the project folder, Stop and Resume`);
    return agent;
}

async function terminal() {
    const agent = await launch("claude", "--interface", "terminal", "--driver", "xterm");
    const socket = new WebSocket(`${base.replace("http", "ws")}/api/sessions/${agent}/terminal/ws`);
    socket.binaryType = "arraybuffer";
    let screen = "";
    socket.onmessage = ({ data }) => { screen += Buffer.from(data).toString(); };
    await new Promise((resolve, reject) => { socket.onopen = resolve; socket.onerror = () => reject(new Error("the terminal socket did not open")); });
    try {
        await until("terminal", () => screen.includes("claude installed terminal ready"));
        socket.send(Buffer.from("typed here\r"));
        await until("terminal reply", () => screen.includes("claude installed heard: typed here"));
    } catch (error) {
        throw new Error(`${error.message}; the terminal showed\n${screen}`);
    } finally {
        socket.close();
    }
    await ask("agent", "stop", agent);
    console.log("embedded terminal: output and typing");
}

async function message(sender, from, recipient, to) {
    await ask("agent", "send", sender, "--text", `CALL send_message ${JSON.stringify({ to: recipient, body: `note from ${from}` })}`);
    await replied(sender, "called send_message");
    await until("delivered message", async () => (await chuckJSON("agent", "messages", recipient)).includes(`note from ${from}`));
    await until("reply to the message", async () => (await transcript(recipient)).split("\n").some((line) => line.includes(`${to} installed`) && line.includes(`note from ${from}`)));
    console.log(`${from} to ${to}: message delivered`);
}

// dependentTasks has the second provider wait for the first one's report.
async function dependentTasks(first, second) {
    const create = (name, agent, more) => ask("task", "create", ...body({
        project, display_name: name, instruction: `Do ${name}.`, target_kind: "agent", target_agent_id: agent, ...more,
    }));
    const before = await create("the first step", first);
    const after = await create("the second step", second, {
        arms: [{ kind: "work_result", source_kind: "task", source_id: before.task_id, satisfying_outcomes: ["success"] }],
    });
    const finished = (id) => until(`result for ${id}`, async () => {
        const task = await ask("task", "show", id);
        return task.outcome && task;
    });
    const [one, two] = await Promise.all([finished(before.task_id), finished(after.task_id)]);
    assert.equal(one.outcome_summary, "claude installed resumed finished");
    assert.equal(two.outcome_summary, "codex installed resumed finished");
    assert.equal(two.arms[0].state, "satisfied");
    assert(Date.parse(two.started_at) >= Date.parse(one.finished_at), "the second task started before the first one finished");
    console.log("claude then codex: dependent task");
}

try {
    project = await addProject();
    await configureModels();
    for (const provider of providers) {
        assert.equal((await refreshProvider(provider)).runtime.state, "missing");
        await assert.rejects(launch(provider), /provider_executable_missing/);
        installFixture(provider);
        const { runtime } = await refreshProvider(provider);
        assert.equal(runtime.state, "available");
        assert.equal(runtime.version, provider === "claude" ? "2.1.400" : "0.1.0");
    }
    const [claude, codex] = await Promise.all(providers.map((provider) => chat(provider, "installed")));
    await terminal();
    await message(claude, "claude", codex, "codex");
    await message(codex, "codex", claude, "claude");
    await dependentTasks(claude, codex);
    for (const [provider, agent] of [["claude", claude], ["codex", codex]]) {
        installFixture(provider, ".updated");
        const { runtime } = await refreshProvider(provider);
        assert.equal(runtime.state, "available");
        assert.equal(runtime.version, provider === "claude" ? "2.1.401" : "0.1.1");
        await ask("agent", "send", agent, "--text", "still running");
        await replied(agent, `${provider} installed resumed heard: still running`);
        await chat(provider, "updated");
    }
} finally {
    rmSync(scratch, { recursive: true, force: true });
}
