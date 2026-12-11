// Renders the phone app's agent conversation at iPhone size and writes a
// screenshot, so phone UI work can be checked against the real view (jsdom
// tests cannot see layout, INV §13). Every /api call and the event stream are
// stubbed; no Chuck server or paired device is needed.
//
//   node scripts/phone-render.mjs [transcript.json] [out.png]
//
// transcript.json is a transcript window ({events, has_more}) for agent "a1";
// without one (or with ""), a streamed reply plus a tool call is shown. The
// screenshot defaults to the system temp directory.
// Pass --markdown-overflow-check with an empty fixture path to check wide Markdown.
// Pass --quota-check with an empty fixture path to check project and chat quota at 360 px.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium, devices } from "playwright";

const [fixturePath, out = join(tmpdir(), "phone-render.png")] = process.argv.slice(2);
const historyCheck = process.argv.includes("--history-check");
const detailsCheck = process.argv.includes("--details-check");
const quotaCheck = process.argv.includes("--quota-check");
const quotaFixture = detailsCheck || quotaCheck;
const spinnerCheck = process.argv.includes("--spinner-check");
const parityCheck = process.argv.includes("--parity-check");
const scrollCheck = process.argv.includes("--scroll-check");
const markdownOverflowCheck = process.argv.includes("--markdown-overflow-check");
const refreshCheck = process.argv.includes("--refresh-check");
const inputCheck = process.argv.includes("--input-check");
const recoveryCheck = process.argv.includes("--recovery-check");
// FS-13.A19–A21/FS-20.A27: phone capture, tray, launch and cards (stubbed API).
const annotationCheck = process.argv.includes("--annotation-check");
const longPath = "docs/features/a-very-long-directory-name/with-nested-folders/release-notes-for-the-phone.md";
const fileReads = [];
const annotationPosts = [];
const launches = [];
let failAnnotationDelivery = false;
let recovery = inputCheck ? { text: "Recover this message.", request_id: "recover-1", delivery: "unknown" } : undefined;
let settledRecoveryId;
let healthCount = 0;
let healthDown = false;
let skin = "";
let slowPages = false;
const activeRuns = Array.from({ length: 20 }, (_, i) => ({ kind: "run", id: `r${i}`, title: `Pipeline ${i}`, project: "my-app", state: "running", reason: "Stage in progress", stage_number: 1, stage_count: 3, since: "" }));

const agent = {
  agent_id: "a1", name: "phone-render", role: "implementer", project: "my-app", backend: "claude", model: "m",
  fast: false, fast_available: false, steering_available: true, interface: "chat", created_at: "", running: true,
  state: "idle", detail: "", group: detailsCheck ? "Feature Changes" : undefined, context_pct: detailsCheck ? 0.22 : 0, context_used: detailsCheck ? 44000 : undefined, context_size: detailsCheck ? 200000 : undefined, updated_at: 0, archived: false,
  // FS-20.A36/A38: a known 5-hour value draws the phone quota line and project ring.
  subscription_quota: quotaFixture ? { provider: "claude", availability: "complete", checked_at: "2026-12-01T10:00:00Z", windows: { five_hour: { used_percent: 38, reset_at: new Date(Date.now() + 2 * 3600_000).toISOString(), observed_at: "2026-12-01T10:00:00Z" }, weekly: { used_percent: 12, observed_at: "2026-12-01T10:00:00Z" } } } : undefined,
};
const event = (seq, type, data) => ({ agent_id: "a1", seq, type, ts: "", data });
const wideMarkdown = [
  "| Provider | Normal continuation | Rewind, next turn | Clone, first turn | Clone, second turn |",
  "| --- | --- | --- | --- | --- |",
  "| Claude | 100% | 98% | 98% | 97% |",
  "",
  "This paragraph stays in place while the table above it scrolls.",
  "",
  "```text",
  "long command ".repeat(20).trimEnd(),
  "```",
  "",
  "```mermaid",
  "flowchart LR",
  "  A[Start] --> B[Continue] --> C[Finish]",
  "```",
].join("\n");
const words = "Done. **All tests** pass now, and the build is `green` again after the fix.".split(/(?<= )/);
const history = historyCheck || scrollCheck || recoveryCheck || refreshCheck ? Array.from({ length: 1500 }, (_, index) => event(index + 1, "user_text", { text: `History ${index + 1}` })) : null;
const transcript = fixturePath
  ? JSON.parse(readFileSync(fixturePath, "utf8"))
  : {
      agent_id: "a1",
      has_more: false,
      events: markdownOverflowCheck ? [
        event(1, "assistant_text", { text: wideMarkdown }),
        event(2, "turn_end", { stop_reason: "end_turn" }),
      ] : [
        event(1, "user_text", { text: "Run the tests and tell me the status." }),
        event(2, "tool_call", { tool_call_id: "t1", name: "Bash", args: { command: "make test" } }),
        event(3, "tool_result", { tool_call_id: "t1", output: "ok  github.com/AsaphNoam/Chuck/internal/server" }),
        ...words.map((text, i) => event(4 + i, "assistant_text", { delta: text })),
        ...(annotationCheck ? [
          event(40, "annotation", {
            annotations: [
              { seq: 1, excerpt: "Run the tests", instruction: "Also run the race tests." },
              { anchor_kind: "file", path: longPath, start_line: 3, end_line: 4, excerpt: "The phone can now annotate files.\nEach selection keeps its lines.", instruction: "Shorten this." },
              { anchor_kind: "file", path: longPath, excerpt: "Release notes", instruction: "Rename the heading." },
            ],
            overall_instruction: "Keep it to one commit.",
            target: { kind: "self" },
          }),
          event(41, "user_text", { text: "[Chuck annotations]\nTranscript event 1\nmachine prompt that must stay hidden" }),
        ] : []),
      ],
    };

const server = await createServer({ server: { host: "127.0.0.1", port: 5199, strictPort: true }, logLevel: "error" });
await server.listen();
const browser = await chromium.launch();
try {
  const context = await browser.newContext({ ...devices["iPhone 13"] });
  // Replace the event stream with one that hydrates the single agent and stays open.
  await context.addInitScript((hydrated) => {
    window.EventSource = class extends EventTarget {
      constructor() {
        super();
        window.__phoneRenderSource = this;
        window.__phoneRenderStreams = (window.__phoneRenderStreams ?? 0) + 1;
        setTimeout(() => {
          this.onopen?.();
          for (const data of hydrated) this.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify(data) }));
        });
      }
      close() {}
    };
  }, [{ agent_id: "a1", data: agent }, ...(annotationCheck ? [{ agent_id: "a2", data: { ...agent, agent_id: "a2", name: "Existing recipient" } }] : []), { agent_id: "__hydrated__", data: { hydrated: true } }]);
  // A URL predicate, not "**/api/**", which would also catch Vite's /src/api modules.
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (slowPages && ["/api/projects", "/api/remote/home"].includes(path)) await new Promise((resolve) => setTimeout(resolve, 400));
    if ((quotaFixture || scrollCheck) && path === "/api/projects") return route.fulfill({ json: { "my-app": { title: "My App", color: [50, 120, 180] } } });
    if (detailsCheck && path === "/api/roles") return route.fulfill({ json: { implementer: { title: "Implementer" } } });
    if ((quotaFixture || spinnerCheck || parityCheck || refreshCheck) && path === "/api/config") {
      if (route.request().method() === "PUT") skin = route.request().postDataJSON().appearance_skin;
      return route.fulfill({ json: { appearance_skin: skin } });
    }
    if (parityCheck && path === "/api/remote/self") return route.fulfill({ json: { id: "d1", name: "iPhone", notifications: "off", vapid_public_key: "" } });
    if (quotaFixture && path === "/api/remote/runtime-options") return route.fulfill({ json: { backends: [
      { id: "claude", name: "Claude", default_model: "m", models: [{ id: "m", name: "Sonnet", efforts: ["low", "medium", "high"], default_effort: "medium" }] },
      { id: "codex", name: "Codex", default_model: "", models: [] },
    ] } });
    if (detailsCheck && path === "/api/sessions/a1/files") return route.fulfill({ json: { agent_id: "a1", files: ["src/main.go", "src/another-file-with-a-long-name.go"].map((path) => ({ path, edit_count: 2, last_ts: "2026-10-10T00:00:00Z", has_diff: false, diff_refs: [] })) } });
    if (detailsCheck && path === "/api/sessions/a1/file") return route.fulfill({ json: { path: new URL(route.request().url()).searchParams.get("path"), content: "package main\n\nfunc main() {\n    println(\"hello\")\n}\n", truncated: false, line_count: 5, language: "go" } });
    if (annotationCheck) {
      const method = route.request().method();
      if (path === "/api/projects") return route.fulfill({ json: { "my-app": { title: "My App", color: [50, 120, 180] }, other: { title: "Other App", color: [180, 120, 50] } } });
      if (path === "/api/roles") return route.fulfill({ json: { implementer: { title: "Implementer" }, reviewer: { title: "Reviewer" } } });
      if (path === "/api/config") return route.fulfill({ json: { appearance_skin: skin } });
      if (path === "/api/remote/runtime-options") return route.fulfill({ json: { backends: [{ id: "claude", name: "Claude", default: true, default_model: "m", models: [{ id: "m", name: "Sonnet", efforts: [], default_effort: "" }] }] } });
      if (path === "/api/sessions/a1/files") return route.fulfill({ json: { agent_id: "a1", files: [{ path: longPath, edit_count: 3, last_ts: "2026-10-10T00:00:00Z", has_diff: false, diff_refs: [] }] } });
      if (path === "/api/sessions/a1/file") {
        fileReads.push(new URL(route.request().url()).searchParams.get("path"));
        return route.fulfill({ json: { agent_id: "a1", path: longPath, size: 1, mod_time: "", line_count: 6, truncated: false, language: "markdown", content: "# Release notes\n\nThe phone can now annotate files.\nEach selection keeps its lines.\n\nDone." } });
      }
      if (path === "/api/sessions/a3/transcript") return route.fulfill({ json: { agent_id: "a3", events: [], has_more: false } });
      if (path === "/api/sessions/a1/annotations/validate") return route.fulfill({ json: { valid: true } });
      if (path === "/api/sessions/a1/annotations" && method === "POST") {
        annotationPosts.push(route.request().postDataJSON());
        if (failAnnotationDelivery) {
          failAnnotationDelivery = false;
          return route.fulfill({ status: 503, json: { error: "Journey delivery failure" } });
        }
        return route.fulfill({ status: 202, json: { accepted: true, seq: annotationPosts.at(-1).omit_source_record ? 0 : 99 } });
      }
      if (path === "/api/sessions" && method === "POST") {
        launches.push(route.request().postDataJSON());
        return route.fulfill({ status: 201, json: { agent: { ...agent, agent_id: "a3", name: "fresh" } } });
      }
    }
    if (path === "/api/health") {
      healthCount++;
      if (healthDown) return route.abort();
    }
    if (path === "/api/sessions/a1/transcript") {
      if (!history) return route.fulfill({ json: transcript });
      const url = new URL(route.request().url());
      const before = Number(url.searchParams.get("before_seq"));
      const since = Number(url.searchParams.get("since_seq"));
      const eligible = history.filter((item) => (!before || item.seq < before) && item.seq > since);
      return route.fulfill({ json: { agent_id: "a1", events: eligible.slice(-750), has_more: eligible.length > 750, pending_permission: null, latest_assistant: "" } });
    }
    if (path === "/api/remote/home") return route.fulfill({ json: { needs_you: scrollCheck ? activeRuns : [], active_runs: scrollCheck ? activeRuns : [] } });
    if (inputCheck && path === "/api/sessions/a1/prompt") {
      const method = route.request().method();
      const exact = new URL(route.request().url()).searchParams.get("recovery_request_id");
      if (method === "POST") {
        if (route.request().headers()["content-type"]?.startsWith("multipart/form-data")) {
          const requestId = route.request().postData()?.match(/"request_id":"([^"]+)"/)?.[1];
          if (!requestId) throw new Error("attachment send lost its request ID");
          recovery = { text: "Review the attachment.", request_id: requestId, delivery: "unknown", attachments: [
            { id: "receipt-attachment", kind: "file", name: "notes.txt", mime_type: "text/plain", size: 7 },
          ] };
          return route.fulfill({ status: 409, json: { error: { code: "delivery_uncertain", message: "Delivery uncertain" } } });
        }
        const body = route.request().postDataJSON();
        if (body.text !== recovery?.text || !body.request_id || body.recovery_request_id !== recovery.request_id) {
          throw new Error("recovered send lost its text, command ID or source ID");
        }
        settledRecoveryId = recovery.request_id;
        recovery = undefined;
        return route.fulfill({ json: { accepted: true, agent_id: "a1", delivery: "sent", after_seq: 20 } });
      }
      if (method === "DELETE") {
        if (!exact || exact !== recovery?.request_id) throw new Error("Dismiss used the wrong receipt");
        settledRecoveryId = exact;
        recovery = undefined;
        return route.fulfill({ json: { accepted: true, agent_id: "a1", delivery: "dismissed" } });
      }
      if (exact) return route.fulfill({ json: { recovery_status: exact === settledRecoveryId ? "settled" : "offered" } });
      return route.fulfill({ json: { agent_id: "a1", text: "", after_seq: 20, recovery } });
    }
    if (path === "/api/sessions/a1/prompt") return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "none" } } });
    return route.fulfill({ json: {} });
  });
  const page = await context.newPage();
  page.on("pageerror", (error) => console.error(`page error: ${error.message}`));
  const openConversation = async () => {
    await page.goto("http://localhost:5199/remote.html");
    // Vite serves the desktop entry for deep links, so route inside the phone app.
    await page.evaluate(() => {
      history.pushState(null, "", "/agent/a1");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
  };
  await openConversation();
  // Screenshot even when the conversation never appears; that view is the evidence.
  const shown = await page.getByRole("list", { name: "Conversation" }).waitFor({ timeout: 10_000 }).then(() => true, () => false);
  if (inputCheck) {
    const offer = page.getByRole("region", { name: "Message available to restore" });
    const composer = page.getByPlaceholder("Ask for changes…");
    const recoveredSend = offer.getByRole("button", { name: "Send recovered message" });
    await recoveredSend.waitFor();
    await composer.waitFor();
    for (const element of [offer, composer, recoveredSend]) {
      const box = await element.boundingBox();
      if (!box || box.width <= 0 || box.x < 0 || box.x + box.width > 390) {
        throw new Error("input delivery controls do not fit the 390px phone viewport");
      }
    }
    await page.screenshot({ path: out, fullPage: true });
    await recoveredSend.click();
    await offer.waitFor({ state: "hidden" });
    if (await page.getByRole("list", { name: "Conversation" }).getByText("Recover this message.").count()) {
      throw new Error("phone echoed a recovered send before a sequenced transcript event");
    }
    await composer.fill("Review the attachment.");
    await page.getByLabel("Choose files to attach").setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("keep me") });
    const send = page.getByRole("button", { name: "Send", exact: true });
    const pending = page.getByText(/Previous message was not confirmed/);
    await send.click();
    await offer.waitFor();
    await pending.waitFor();
    await openConversation();
    await offer.waitFor();
    await pending.waitFor();
    if (await send.isEnabled()) throw new Error("reload made the uncertain attachment send retryable");
    await offer.getByRole("button", { name: "Dismiss" }).click();
    await pending.waitFor({ state: "hidden" });
    await page.waitForFunction(() => new Promise((resolve, reject) => {
      const open = indexedDB.open("chuck-chat-attachments");
      open.onerror = () => reject(open.error);
      open.onsuccess = () => {
        const db = open.result;
        const tx = db.transaction("drafts", "readonly");
        const keys = tx.objectStore("drafts").getAllKeys();
        tx.oncomplete = () => {
          db.close();
          resolve(!keys.result.includes("pending:a1") && !keys.result.includes("a1"));
        };
        tx.onerror = () => reject(tx.error);
      };
    }));
    await openConversation();
    await composer.waitFor();
    if (await composer.inputValue() || await pending.count() || await page.getByText("notes.txt", { exact: true }).count()) {
      throw new Error("dismissed attachment receipt returned after reload");
    }
    console.log("390px phone input fit, recovered Send had no local echo, and Dismiss cleared the attachment retry across reload");
  }
  if (shown && historyCheck) {
    const anchor = page.getByText("History 751", { exact: true });
    await anchor.waitFor();
    await page.evaluate(() => window.scrollTo(0, 300));
    const before = await anchor.boundingBox();
    await page.evaluate(() => window.scrollTo(0, 100));
    await page.getByText("History 1", { exact: true }).waitFor();
    const after = await anchor.boundingBox();
    const drift = Math.abs((after?.y ?? 0) - (before?.y ?? 0) - 200);
    if (!before || !after || drift > 2) throw new Error(`upward history load moved the anchor by ${drift}px`);
    console.log(`automatic upward load kept the visible anchor within ${drift}px`);
  }
  if (shown && scrollCheck) {
    // FS-20.A26: chats and other screens return to where the person left them.
    const go = async (to) => {
      await page.evaluate((path) => { history.pushState(null, "", path); window.dispatchEvent(new PopStateEvent("popstate")); }, to);
      await page.waitForTimeout(150);
    };
    const settle = () => page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const atNewest = () => page.evaluate(() => window.scrollY + innerHeight >= document.documentElement.scrollHeight - 2);
    const topTurn = () => page.evaluate(() => {
      const top = document.querySelector(".phone-header").getBoundingClientRect().bottom;
      const turn = [...document.querySelectorAll("[data-place]")].find((item) => item.getBoundingClientRect().bottom > top);
      return { key: turn.dataset.place, top: turn.getBoundingClientRect().top };
    });
    await page.getByText("History 1500", { exact: true }).waitFor();
    await settle();
    if (!(await atNewest())) throw new Error("first open did not show the newest message");
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight / 2));
    await settle();
    const before = await topTurn();
    await go("/project/my-app");
    await page.getByRole("button", { name: "New agent", exact: true }).waitFor();
    await go("/agent/a1");
    await settle();
    const after = await topTurn();
    if (after.key !== before.key || Math.abs(after.top - before.top) > 2) throw new Error(`chat reopened at ${JSON.stringify(after)}, left at ${JSON.stringify(before)}`);
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await settle();
    await go("/");
    await go("/agent/a1");
    await settle();
    if (!(await atNewest())) throw new Error("chat left at newest did not reopen at newest");
    await page.setViewportSize({ width: 390, height: 360 });
    await go("/project/my-app");
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await settle();
    const projectY = await page.evaluate(() => window.scrollY);
    if (projectY < 50) throw new Error(`project page too short to check scroll (${projectY}px)`);
    await go("/agent/a1");
    await go("/project/my-app");
    await settle();
    const projectAfter = await page.evaluate(() => window.scrollY);
    if (Math.abs(projectAfter - projectY) > 1) throw new Error(`project page returned at ${projectAfter}px, left at ${projectY}px`);
    await page.setViewportSize({ width: 390, height: 844 });
    // A live update while away re-keys these pages' queries, so they reload
    // empty and slowly; the saved place must still be restored.
    const revisited = [];
    for (const route of ["/project/my-app", "/"]) {
      await go(route);
      await page.getByText("Pipeline 19", { exact: true }).first().waitFor();
      await page.evaluate(() => window.scrollTo(0, 1000));
      await settle();
      const left = await page.evaluate(() => window.scrollY);
      if (left < 500) throw new Error(`${route} too short to check live-update scroll (${left}px)`);
      await go("/agent/a1");
      slowPages = true;
      await page.evaluate((data) => window.__phoneRenderSource.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify(data) })), { agent_id: "a1", data: agent });
      await go(route);
      await page.getByText("Pipeline 19", { exact: true }).first().waitFor();
      await settle();
      slowPages = false;
      const back = await page.evaluate(() => window.scrollY);
      if (Math.abs(back - left) > 1) throw new Error(`${route} returned at ${back}px after a live update, left at ${left}px`);
      revisited.push(`${route} ${back}px`);
    }
    console.log(`scroll memory: chat row ${before.key} within ${Math.abs(after.top - before.top)}px, newest kept, project at ${projectAfter}px, after live update ${revisited.join(", ")}`);
  }
  if (shown && recoveryCheck) {
    // FS-20.A23/A25 at phone width: a healthy stream survives return signals;
    // a lost one recovers in place; an outage waits for capped backoff.
    const settle = () => page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const streams = () => page.evaluate(() => window.__phoneRenderStreams);
    const topTurn = () => page.evaluate(() => {
      const top = document.querySelector(".phone-header").getBoundingClientRect().bottom;
      const turn = [...document.querySelectorAll("[data-place]")].find((item) => item.getBoundingClientRect().bottom > top);
      return { key: turn.dataset.place, top: turn.getBoundingClientRect().top };
    });
    const draft = "Unsent while the Mac reconnects";
    await page.getByText("History 1500", { exact: true }).waitFor();
    // iOS Safari has no CSS scroll anchoring; without this Chromium hides a shift.
    await page.addStyleTag({ content: "* { overflow-anchor: none !important; }" });
    await page.getByRole("textbox").fill(draft);
    await page.getByLabel("Choose files to attach").setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("keep me") });
    await page.getByText("notes.txt").first().waitFor();
    await page.evaluate(() => { window.__samePage = true; window.scrollTo(0, document.documentElement.scrollHeight / 2); });
    await settle();
    await page.waitForTimeout(100);
    const before = await topTurn();
    const [healthy, healthyStreams] = [healthCount, await streams()];
    for (let i = 0; i < 3; i++) {
      await page.evaluate(() => {
        for (const type of ["pageshow", "online"]) window.dispatchEvent(new Event(type));
        document.dispatchEvent(new Event("visibilitychange"));
        window.__phoneRenderSource.dispatchEvent(new MessageEvent("ping", { data: "{}" }));
      });
    }
    await page.waitForTimeout(500);
    if (healthCount !== healthy || (await streams()) !== healthyStreams) throw new Error(`healthy stream was replaced: ${healthCount - healthy} health reads, ${(await streams()) - healthyStreams} streams`);
    // New messages slide the window while the stream is lost.
    for (let index = 1500; index < 1530; index++) history.push(event(index + 1, "user_text", { text: `History ${index + 1}` }));
    await page.evaluate(() => window.__phoneRenderSource.onerror());
    await page.getByText("History 1530", { exact: true }).waitFor({ state: "attached" });
    await settle();
    const after = await topTurn();
    if (after.key !== before.key || Math.abs(after.top - before.top) > 2) throw new Error(`recovery moved the reading position to ${JSON.stringify(after)} from ${JSON.stringify(before)}`);
    if (await page.getByRole("textbox").inputValue() !== draft) throw new Error("recovery lost the unsent text");
    if (!(await page.evaluate(() => window.__samePage && location.pathname === "/agent/a1"))) throw new Error("recovery reloaded or navigated");
    if ((await streams()) !== healthyStreams + 1 || healthCount !== healthy + 1) throw new Error("recovery did not use one health read and one stream");
    // Outage: one immediate attempt, then nothing until the 5-second retry.
    healthDown = true;
    const [down, downStreams] = [healthCount, await streams()];
    await page.evaluate(() => window.__phoneRenderSource.onerror());
    await page.getByRole("alert").filter({ hasText: "Mac unreachable" }).waitFor();
    await page.waitForTimeout(4500);
    if (healthCount !== down + 1 || (await streams()) !== downStreams) throw new Error(`outage made ${healthCount - down} health reads and ${(await streams()) - downStreams} streams in 4.5s`);
    healthDown = false;
    await page.getByRole("alert").filter({ hasText: "Mac unreachable" }).waitFor({ state: "detached", timeout: 3000 });
    if (healthCount !== down + 2 || (await streams()) !== downStreams + 1) throw new Error("outage retry was not a single attempt");
    if (await page.getByRole("textbox").inputValue() !== draft) throw new Error("outage lost the unsent text");
    if (!(await page.getByText("notes.txt").first().isVisible())) throw new Error("recovery lost the selected attachment");
    console.log(`recovery: healthy stream kept, row ${after.key} within ${Math.abs(after.top - before.top)}px, text and attachment kept, outage retried once after 5s`);
  }
  if (await page.locator('[data-slot="running-indicator"], [data-slot="task-list"]').count()) throw new Error("Phone must not show desktop background-work controls (FS-03.R107)");
  if (markdownOverflowCheck) {
    const conversation = page.getByRole("list", { name: "Conversation" });
    const message = conversation.getByRole("listitem").filter({ has: page.getByRole("table") });
    await message.locator(".mermaid-diagram-figure svg").waitFor();
    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 844 });
      const geometry = await message.evaluate((row) => {
        const prose = row.querySelector("p");
        const table = row.querySelector(".markdown-table");
        const code = row.querySelector("pre");
        const diagram = row.querySelector(".mermaid-diagram-figure");
        const page = document.documentElement;
        const initialLeft = prose.getBoundingClientRect().left;
        row.scrollLeft = 100;
        table.scrollLeft = 100;
        code.scrollLeft = 100;
        return {
          pageOverflow: page.scrollWidth - page.clientWidth,
          rowOverflow: row.scrollWidth - row.clientWidth,
          rowScroll: row.scrollLeft,
          proseShift: prose.getBoundingClientRect().left - initialLeft,
          tableScroll: table.scrollLeft,
          codeScroll: code.scrollLeft,
          diagramOverflow: diagram.scrollWidth - diagram.clientWidth,
        };
      });
      assert.equal(geometry.pageOverflow, 0, `${width}px page overflow`);
      assert.equal(geometry.rowOverflow, 0, `${width}px message overflow`);
      assert.equal(geometry.rowScroll, 0, `${width}px whole-message scroll`);
      assert.equal(geometry.proseShift, 0, `${width}px prose moved while scrolling`);
      assert.ok(geometry.tableScroll > 0, `${width}px table must scroll locally`);
      assert.ok(geometry.codeScroll > 0, `${width}px code must scroll locally`);
      assert.equal(geometry.diagramOverflow, 0, `${width}px diagram should fit in its frame`);
    }
    console.log("Markdown overflow: table and code scroll inside the message at 320px and 390px");
  }
  if (!inputCheck) await page.screenshot({ path: out, fullPage: !historyCheck && !scrollCheck && !recoveryCheck && !refreshCheck });
  if (refreshCheck) {
    assert.ok(shown, "the phone conversation did not render for the refresh check");
    const touch = await context.newCDPSession(page);
    const sendTouch = async (type, clientY) => {
      await touch.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x: 195, y: clientY }] });
      await page.waitForTimeout(40);
    };
    const indicator = page.locator(".phone-pull-refresh");
    const indicatorPosition = () => indicator.evaluate((element) => {
      const { top, height } = element.getBoundingClientRect();
      return { center: innerHeight - top - height / 2, height, viewport: innerHeight };
    });
    const atBottom = async () => {
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await page.waitForTimeout(100);
      return page.evaluate(() => window.scrollY);
    };
    const frozenAt = async (expected) => {
      const actual = await page.evaluate(() => window.scrollY);
      if (Math.abs(actual - expected) > 1) throw new Error(`refresh pull moved thread from ${expected}px to ${actual}px`);
    };
    let reloads = 0;
    await page.route("**/agent/a1", async (route) => {
      if (!route.request().isNavigationRequest()) return route.continue();
      reloads++;
      await route.abort();
    });
    // FS-20.R60: a full pull takes 40% of the viewport height of finger travel.
    const start = 450;
    const threshold = await page.evaluate(() => innerHeight * 0.4);
    const at = (fraction) => Math.round(start - fraction * threshold);
    for (const theme of ["", "sky-grove", "studio", "boring-night"]) {
      skin = theme;
      await openConversation();
      await page.getByText("History 1500", { exact: true }).waitFor();
      await page.waitForFunction((expected) => (document.documentElement.dataset.skin || "") === expected, theme);
      const bottom = await atBottom();
      const composerTop = await page.locator(".phone-composer").first().evaluate((element) => element.getBoundingClientRect().top);
      if (start >= composerTop) throw new Error(`refresh gesture would start on the composer at ${composerTop}px`);
      await sendTouch("touchStart", start);
      await sendTouch("touchMove", at(0.225));
      const entering = await indicatorPosition();
      if (Math.abs(entering.center) >= entering.height / 2) throw new Error("refresh indicator did not enter across the bottom edge");
      await sendTouch("touchMove", at(0.5));
      await indicator.waitFor();
      await frozenAt(bottom);
      const rotation = await indicator.locator("g").getAttribute("transform");
      const halfway = await indicatorPosition();
      if (!theme) await page.screenshot({ path: out.replace(/\.png$/, "-refresh-pulling.png") });
      await sendTouch("touchMove", at(1));
      const stopped = await indicatorPosition();
      const stopRatio = stopped.center / stopped.viewport;
      if (stopRatio < 0.10 || stopRatio > 0.15 || halfway.center <= entering.center || halfway.center >= stopped.center || stopped.center - halfway.center >= halfway.center + halfway.height / 2) {
        throw new Error("refresh indicator did not slow to a stop 10–15% above the bottom");
      }
      await sendTouch("touchMove", at(1.25));
      if (await indicator.getAttribute("data-state") !== "armed") throw new Error("refresh did not arm above threshold");
      if (Math.abs((await indicatorPosition()).center - stopped.center) > 1) throw new Error("refresh indicator moved past its stop");
      await frozenAt(bottom);
      await page.screenshot({ path: out.replace(/\.png$/, `-refresh-${theme || "core"}.png`) });
      await sendTouch("touchMove", at(0.375));
      if (await indicator.getAttribute("data-state") !== "pulling") throw new Error("reversing did not disarm refresh");
      const reversed = await indicator.locator("g").getAttribute("transform");
      const angle = (transform) => Number(transform.match(/rotate\(([-\d.]+)/)?.[1]);
      if (!(angle(reversed) < angle(rotation))) throw new Error(`refresh rotation did not reverse: ${rotation} -> ${reversed}`);
      await frozenAt(bottom);
      await sendTouch("touchMove", at(-0.25));
      const reversedBelow = await indicatorPosition();
      if (reversedBelow.center + reversedBelow.height / 2 > 1) throw new Error("reversing the pull did not return the indicator below the edge");
      await frozenAt(bottom);
      await sendTouch("touchEnd");
      await indicator.waitFor({ state: "detached" });
      if (reloads) throw new Error("cancelled refresh reloaded");
      await sendTouch("touchStart", 180);
      for (const clientY of [210, 250, 300]) await sendTouch("touchMove", clientY);
      await sendTouch("touchEnd");
      if (await page.evaluate(() => window.scrollY) >= bottom - 20) throw new Error("ordinary downward gesture did not resume scrolling");
    }
    const releases = [];
    page.on("console", (message) => {
      if (message.text().startsWith("phone-refresh-state:")) releases.push(JSON.parse(message.text().slice("phone-refresh-state:".length)));
    });
    for (const reducedMotion of ["no-preference", "reduce"]) {
      await openConversation();
      await page.getByText("History 1500", { exact: true }).waitFor();
      await page.emulateMedia({ reducedMotion });
      await atBottom();
      await page.evaluate(() => window.addEventListener("touchend", () => {
        const element = document.querySelector(".phone-pull-refresh");
        console.log("phone-refresh-state:" + JSON.stringify({ state: element?.getAttribute("data-state"), animations: element ? [element, ...element.querySelectorAll("*")].map((node) => getComputedStyle(node).animationName) : [] }));
      }, { once: true }));
      // An idle focused composer does not block the pull (FS-20.R59).
      if (reducedMotion === "no-preference") await page.locator(".phone-composer textarea").first().focus();
      await sendTouch("touchStart", start);
      await sendTouch("touchMove", at(0.9));
      if (await indicator.getAttribute("data-state") === "armed") throw new Error("refresh armed before 40% of the viewport");
      await sendTouch("touchMove", at(1.25));
      if (await indicator.getAttribute("data-state") !== "armed") throw new Error("final refresh gesture did not arm");
      const before = reloads;
      await sendTouch("touchEnd");
      if (reloads !== before + 1) throw new Error(`armed release made ${reloads - before} reload requests`);
      const refreshing = releases.at(-1);
      if (refreshing?.state !== "refreshing") throw new Error(`armed release showed ${refreshing?.state}`);
      if (reducedMotion === "no-preference" && !refreshing.animations.includes("phone-refresh-spin")) throw new Error("refreshing indicator did not spin");
      if (reducedMotion === "reduce" && refreshing.animations.some((name) => name !== "none")) throw new Error("reduced-motion refresh still animates");
      await page.waitForTimeout(250);
    }
    await touch.detach();
    console.log("refresh: four themes, native touch freeze/reverse/cancel, resumed scrolling, 40% viewport threshold, idle focused composer, one reload per release and reduced motion pass (stubbed API)");
  }
  if (shown && parityCheck) {
    const openAgent = async () => {
      await page.evaluate(() => {
        history.pushState(null, "", "/agent/a1");
        window.dispatchEvent(new PopStateEvent("popstate"));
      });
      await page.getByRole("textbox").waitFor();
    };
    const draft = "  Keep this draft\nwhen moving screens.  ";
    await page.getByRole("textbox").fill(draft);
    await page.getByRole("button", { name: "Chuck Home", exact: true }).click();
    await openAgent();
    if (await page.getByRole("textbox").inputValue() !== draft) throw new Error("navigation lost draft");
    await page.goto("http://localhost:5199/remote.html");
    await openAgent();
    if (await page.getByRole("textbox").inputValue() !== draft) throw new Error("reload lost draft");
    await page.getByRole("button", { name: "Send", exact: true }).click();
    await page.getByText("none", { exact: true }).waitFor();
    if (await page.getByRole("textbox").inputValue() !== draft) throw new Error("refused send lost draft");
    for (const width of [360, 390, 430]) {
      await page.setViewportSize({ width, height: 844 });
      await page.getByRole("button", { name: "Open navigation" }).click();
      await page.getByRole("button", { name: "This phone", exact: true }).click();
      const select = page.getByRole("combobox", { name: "Theme" });
      await select.waitFor();
      for (const choice of ["sky-grove", "studio", "core"]) {
        await select.selectOption(choice);
        await page.waitForFunction((expected) => (document.documentElement.dataset.skin || "") === expected, choice === "core" ? "" : choice);
        const metrics = await select.evaluate((el) => ({ width: el.getBoundingClientRect().width, height: el.getBoundingClientRect().height, overflow: document.documentElement.scrollWidth > innerWidth }));
        if (metrics.height < 44 || metrics.overflow) throw new Error(`theme layout ${width}/${choice}: ${JSON.stringify(metrics)}`);
        await page.screenshot({ path: out.replace(/\.png$/, `-theme-${width}-${choice}.png`), fullPage: true });
      }
      await openAgent();
      if (await page.getByRole("textbox").inputValue() !== draft) throw new Error("settings navigation lost draft");
    }
    await page.evaluate(() => window.__phoneRenderSource.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify({ data: { agent_id: "a1", removed: true } }) })));
    await page.getByText("This agent is not on the Mac any more.", { exact: false }).waitFor();
    const retained = await page.evaluate(() => JSON.parse(localStorage.getItem("chuck-chat-drafts")).drafts.a1);
    if (retained) throw new Error("deleted agent retained draft");
    console.log("mobile parity: navigation/reload/refused-send/deletion and all themes at 360/390/430px pass");
  }
  if (shown && spinnerCheck) {
    for (const theme of ["", "sky-grove", "studio"]) {
      skin = theme;
      await page.goto("http://localhost:5199/remote.html");
      await page.evaluate(() => {
        history.pushState(null, "", "/agent/a1");
        window.dispatchEvent(new PopStateEvent("popstate"));
      });
      await page.getByRole("list", { name: "Conversation" }).waitFor();
      await page.waitForFunction((theme) => (document.documentElement.dataset.skin || "") === theme, theme);
      const update = (data) => page.evaluate((data) => {
        window.__phoneRenderSource.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify({ agent_id: "a1", data }) }));
      }, data);
      await update({ ...agent, state: "busy" });
      await page.getByText("Working…", { exact: true }).waitFor();
      await page.locator(".transcript-pending").scrollIntoViewIfNeeded();
      const metrics = await page.locator(".spinner").evaluate((el) => ({ duration: getComputedStyle(el).animationDuration, animation: getComputedStyle(el).animationName, overflow: document.documentElement.scrollWidth > innerWidth }));
      if (metrics.duration !== "0.7s" || metrics.animation !== "ad-spin" || metrics.overflow) throw new Error(JSON.stringify(metrics));
      await page.screenshot({ path: out.replace(/\.png$/, `-${theme || "core"}-busy.png`) });
      await page.emulateMedia({ reducedMotion: "reduce" });
      const reduced = await page.locator(".spinner").evaluate((el) => getComputedStyle(el).animationDuration);
      if (reduced !== "2.4s") throw new Error(`reduced motion: ${reduced}`);
      await page.emulateMedia({ reducedMotion: "no-preference" });
      for (const state of ["idle", "waiting_input", "error"]) {
        await update({ ...agent, state });
        await page.getByText("Working…", { exact: true }).waitFor({ state: "hidden" });
      }
      await update({ ...agent, state: "busy", running: false });
      await page.getByText("Working…", { exact: true }).waitFor({ state: "hidden" });
      console.log(`${theme || "core"} spinner: ${JSON.stringify(metrics)}, reduced=${reduced}; busy → idle/waiting/error/stopped passed`);
    }
  }
  if (shown && quotaFixture) {
    for (const theme of quotaCheck ? ["", "sky-grove", "studio", "boring-night"] : ["", "sky-grove", "studio"]) {
      skin = theme;
      if (quotaCheck) await page.setViewportSize({ width: 360, height: 844 });
      await page.goto("http://localhost:5199/remote.html", { waitUntil: "domcontentloaded" });
      await page.evaluate(() => {
        history.pushState(null, "", "/agent/a1");
        window.dispatchEvent(new PopStateEvent("popstate"));
      });
      await page.getByRole("tab", { name: "Chat", exact: true }).waitFor();
      await page.getByRole("button", { name: /^Effort .*; change to/ }).waitFor();
      await page.waitForFunction((theme) => (document.documentElement.dataset.skin || "") === theme, theme);
      const prefix = out.replace(/\.png$/, `-${theme || "core"}`);
      await page.getByRole("textbox").fill("Keep typing without a blue highlight.");
      await page.getByRole("textbox").focus();
      await page.screenshot({ path: `${prefix}-chat.png`, fullPage: true, animations: "disabled" });
      const metrics = await page.evaluate(() => {
        const footer = getComputedStyle(document.querySelector(".phone-composer-actions"));
        const button = document.querySelector(".phone-send-icon");
        const send = button.getBoundingClientRect();
        const circle = getComputedStyle(button, "::before");
        const box = document.querySelector(".phone-composer-box").getBoundingClientRect();
        const field = document.querySelector(".phone-composer-box textarea");
        const metadata = document.querySelector(".phone-model-switch");
        const metaStyle = getComputedStyle(metadata, "::before");
        const metaBox = metadata.getBoundingClientRect();
        const effort = document.querySelector(".phone-effort-cycle")?.getBoundingClientRect();
        return { footerBorder: footer.borderWidth, sendWidth: send.width, sendHeight: send.height, circleWidth: send.width - parseFloat(circle.left) - parseFloat(circle.right), circleHeight: send.height - parseFloat(circle.top) - parseFloat(circle.bottom), overflow: document.documentElement.scrollWidth > innerWidth, typingOutline: getComputedStyle(field).outlineStyle, textboxBorder: getComputedStyle(field).borderWidth, metadataAboveTextbox: metaBox.bottom <= box.top && !document.querySelector(".phone-composer-box").contains(metadata), modelLeft: Math.abs(metaBox.left - box.left) <= 1, effortRight: !!effort && Math.abs(effort.right - box.right) <= 1 && Math.abs(effort.top - metaBox.top) <= 1, metadataBordered: metaStyle.borderTopWidth !== "0px" && metaStyle.boxShadow !== "none", sendInside: send.bottom <= box.bottom && send.right <= box.right };
      });
      if (metrics.footerBorder !== "0px" || metrics.sendWidth !== 44 || metrics.sendHeight !== 44 || metrics.circleWidth !== 44 || metrics.circleHeight !== 28 || metrics.overflow) throw new Error(`${theme}: ${JSON.stringify(metrics)}`);
      const hp = await page.evaluate(() => {
        const bar = document.querySelector(".phone-quota-hp");
        if (!bar) return { present: false };
        const box = bar.getBoundingClientRect();
        const model = document.querySelector(".phone-model-switch:not(.phone-effort-cycle)").getBoundingClientRect();
        const effort = document.querySelector(".phone-effort-cycle").getBoundingClientRect();
        const fill = bar.querySelector(".phone-quota-hp-fill").getBoundingClientRect();
        return { present: true, text: bar.textContent, between: box.left >= model.right && box.right <= effort.left, centred: Math.abs((box.top + box.bottom) / 2 - (model.top + model.bottom) / 2) <= 2, fillShare: Math.round((fill.width / box.width) * 100), height: box.height, notched: getComputedStyle(bar).maskImage.includes("linear-gradient") };
      });
      if (!hp.present || hp.text !== "" || !hp.between || !hp.centred || Math.abs(hp.fillShare - 62) > 2 || hp.height !== 1.75 || !hp.notched) throw new Error(`${theme} quota bar: ${JSON.stringify(hp)}`);
      const publishQuota = (subscription_quota, overrides) => page.evaluate((data) => {
        window.__phoneRenderSource.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify(data) }));
      }, { agent_id: overrides?.agent_id ?? agent.agent_id, data: { ...agent, ...overrides, subscription_quota } });
      const renderedTrack = (meter) => meter.evaluate((el) => {
        const style = getComputedStyle(el);
        return `${style.backgroundColor} ${style.backgroundImage}`;
      });
      const weeklyReset = new Date(Date.now() + (13 * 60 + 13.5) * 60_000).toISOString();
      const emptyWeekly = { ...agent.subscription_quota, windows: { five_hour: {}, weekly: { used_percent: 100, reset_at: weeklyReset } } };
      await publishQuota(emptyWeekly);
      const countdown = page.locator(".phone-quota-hp-reset").filter({ hasText: "13h 14m" });
      const fits = await countdown.evaluate((el) => {
        const slot = el.getBoundingClientRect();
        const range = document.createRange();
        range.selectNode(el.lastChild);
        const text = range.getBoundingClientRect();
        return text.left >= slot.left - 0.5 && text.right <= slot.right + 0.5;
      });
      assert(fits, `${theme || "core"}: Weekly countdown exceeds its fixed slot`);
      const currentEmpty = await renderedTrack(page.getByRole("meter", { name: "Weekly quota 0% left", exact: true }));
      await publishQuota({ ...emptyWeekly, reason_code: "read_timeout" });
      const staleEmpty = await renderedTrack(page.getByRole("meter", { name: "Weekly quota 0% left at last check, not current", exact: true }));
      if (currentEmpty === staleEmpty) throw new Error(`${theme || "core"}: an empty quota line must visibly change when its retained value goes stale`);
      await publishQuota(agent.subscription_quota);
      if (quotaCheck) {
        await page.evaluate(() => {
          history.pushState(null, "", "/project/my-app");
          window.dispatchEvent(new PopStateEvent("popstate"));
        });
        const otherAgent = { agent_id: "a2", backend: "codex", project: "other" };
        await publishQuota({ ...emptyWeekly, provider: "codex" }, otherAgent);
        const summary = page.getByRole("list", { name: "Subscription quota" });
        await summary.getByRole("meter", { name: "Claude 5-hour quota 62% left" }).waitFor();
        const codexEntry = summary.getByRole("listitem").filter({ hasText: "Codex" });
        const ring = codexEntry.getByRole("meter", { name: "Codex Weekly quota 0% left", exact: true });
        const trackStyle = (meter) => meter.locator(".phone-quota-ring-track").first().evaluate((path) => getComputedStyle(path).strokeDasharray);
        const solid = await trackStyle(ring);
        assert.equal(await codexEntry.getByRole("meter").count(), 1, "Weekly-only backend has one ring");
        await page.locator(".phone-project-heading").screenshot({ path: `${prefix}-project-current.png` });
        await publishQuota({ ...emptyWeekly, provider: "codex", reason_code: "read_timeout" }, otherAgent);
        const staleRing = codexEntry.getByRole("meter", { name: "Codex Weekly quota 0% left at last check, not current", exact: true });
        assert.notEqual(await trackStyle(staleRing), solid, `${theme || "core"}: an empty project ring must visibly change when it goes stale`);
        await page.locator(".phone-project-heading").screenshot({ path: `${prefix}-project-stale.png` });
        console.log(`${theme || "core"} quota: chat hairline, Weekly countdown, cross-project rings and stale tracks pass`);
        if (!detailsCheck) continue;
        await openConversation();
      }
      if (metrics.typingOutline !== "none" || metrics.textboxBorder !== "0px" || !metrics.metadataAboveTextbox || !metrics.modelLeft || !metrics.effortRight || !metrics.metadataBordered || !metrics.sendInside) throw new Error(`${theme} composer: ${JSON.stringify(metrics)}`);
      await page.getByRole("tab", { name: "Files", exact: true }).click();
      // Files restores a reader saved by an earlier skin; open it only when it is not showing.
      const reader = page.getByRole("dialog", { name: "File content" });
      const openFile = page.getByRole("button", { name: "Open file", exact: true }).first();
      await reader.or(openFile).first().waitFor();
      await page.waitForTimeout(250);
      if (!(await reader.isVisible())) await openFile.click();
      await reader.getByText("package main", { exact: false }).waitFor();
      await page.screenshot({ path: `${prefix}-files.png`, fullPage: true, animations: "disabled" });
      // The phone reader is modal; leave it before switching tabs.
      await page.getByRole("dialog", { name: "File content" }).getByRole("button", { name: "Back to previous view", exact: true }).click();
      await page.getByRole("tab", { name: "Manage", exact: true }).click();
      await page.getByRole("button", { name: "Switch runtime", exact: true }).waitFor();
      await page.screenshot({ path: `${prefix}-manage.png`, fullPage: true, animations: "disabled" });
      for (const width of [360, 390, 430]) {
        await page.setViewportSize({ width, height: 844 });
        await page.evaluate(() => {
          history.pushState(null, "", "/agent/a1");
          window.dispatchEvent(new PopStateEvent("popstate"));
        });
        await page.getByRole("heading", { level: 1 }).waitFor();
        await page.getByRole("tab", { name: "Chat", exact: true }).click();
        const header = await page.evaluate(() => {
          const persona = document.querySelector(".phone-agent-title .phone-eyebrow").getBoundingClientRect();
          const title = document.querySelector(".phone-agent-identity h1").getBoundingClientRect();
          const back = document.querySelector(".phone-agent-back");
          const backBox = back.getBoundingClientRect();
          const tabs = document.querySelector(".phone-tabs").getBoundingClientRect();
          const action = document.querySelector(".phone-agent-tabs > button");
          const actionBox = action.getBoundingClientRect();
          const meter = document.querySelector("[data-ui=context-meter]").getBoundingClientRect();
          return { backText: back.textContent, backWidth: backBox.width, backHeight: backBox.height, modelHeight: document.querySelector(".phone-model-switch").getBoundingClientRect().height, backAlignment: Math.abs(backBox.y + backBox.height / 2 - persona.y - persona.height / 2) + (persona.bottom <= title.top ? 0 : 99), actionAlignment: Math.abs(actionBox.y + actionBox.height / 2 - tabs.y - tabs.height / 2), actionOutsideTabs: !action.closest("[role=tablist]"), contextBetween: meter.top > title.bottom && meter.bottom <= tabs.top, overflow: document.documentElement.scrollWidth > innerWidth };
        });
        if (header.backText || header.backWidth < 44 || header.backHeight < 44 || header.modelHeight < 44 || header.backAlignment > 1 || header.actionAlignment > 1 || !header.actionOutsideTabs || !header.contextBetween || header.overflow) throw new Error(`${theme}/${width} header: ${JSON.stringify(header)}`);
        await page.screenshot({ path: `${prefix}-header-${width}.png`, animations: "disabled" });
        await page.evaluate(() => {
          history.pushState(null, "", "/project/my-app");
          window.dispatchEvent(new PopStateEvent("popstate"));
        });
        await page.getByRole("button", { name: "New agent", exact: true }).click();
        const dialog = page.getByRole("dialog", { name: "New agent", exact: true });
        await dialog.waitFor();
        const center = await dialog.evaluate((el) => {
          const box = el.getBoundingClientRect();
          return { x: Math.abs(box.x + box.width / 2 - innerWidth / 2), y: Math.abs(box.y + box.height / 2 - innerHeight / 2), overflow: document.documentElement.scrollWidth > innerWidth };
        });
        if (center.x > 1 || center.y > 1 || center.overflow) throw new Error(`${theme}/${width} dialog: ${JSON.stringify(center)}`);
        await page.screenshot({ path: `${prefix}-new-agent-${width}.png`, animations: "disabled" });
        await dialog.getByRole("button", { name: "Close dialog", exact: true }).click();
        // FS-20.R46: a group header starts New agent collapsed, in that group.
        const groupNew = page.getByRole("button", { name: "New agent in Feature Changes", exact: true });
        const groupNewBox = await groupNew.boundingBox();
        if (!groupNewBox || groupNewBox.width < 44 || groupNewBox.height < 44 || groupNewBox.x + groupNewBox.width > width) throw new Error(`${theme}/${width} group New agent button: ${JSON.stringify(groupNewBox)}`);
        await page.screenshot({ path: `${prefix}-group-header-${width}.png`, animations: "disabled" });
        await groupNew.click();
        await dialog.waitFor();
        if (await dialog.locator("details").evaluate((el) => el.open)) throw new Error(`${theme}/${width} group New agent opened Advanced`);
        await dialog.getByRole("button", { name: "Close dialog", exact: true }).click();
        // Groups start collapsed (FS-20.R47); expand once to reach the agent row.
        const groupToggle = page.locator(".phone-agent-group-header > button[aria-expanded]").first();
        if (await groupToggle.getAttribute("aria-expanded") === "false") await groupToggle.click();
        await page.locator(".phone-agent-row").first().click({ button: "right" });
        const sheet = page.getByRole("dialog");
        await sheet.getByRole("button", { name: "Move to group", exact: true }).click();
        await sheet.getByRole("combobox", { name: "Group" }).focus();
        const picker = await sheet.evaluate((el) => {
          const box = el.getBoundingClientRect();
          const list = el.querySelector("[role=listbox]").getBoundingClientRect();
          return { inside: list.bottom <= box.bottom && list.bottom <= innerHeight, scrolled: el.scrollHeight > el.clientHeight };
        });
        if (!picker.inside || picker.scrolled) throw new Error(`${theme}/${width} group picker: ${JSON.stringify(picker)}`);
        await page.screenshot({ path: `${prefix}-group-${width}.png`, animations: "disabled" });
        await page.keyboard.press("Escape");
        await page.keyboard.press("Escape");
      }
      await page.setViewportSize({ width: 390, height: 844 });
      console.log(`${theme || "core"} details: ${JSON.stringify(metrics)}`);
    }
  }
  if (shown && annotationCheck) {
    const openAgent = async () => {
      await page.evaluate(() => { history.pushState(null, "", "/agent/a1"); window.dispatchEvent(new PopStateEvent("popstate")); });
      await page.getByRole("list", { name: "Conversation" }).waitFor();
    };
    // A programmatic range stands in for native long-press selection; paired
    // devices remain the gate for the real gesture (FS-13.A19).
    const select = (selector, text, length) => page.evaluate(({ selector, text, length }) => {
      const scope = document.querySelector(selector);
      const walker = document.createTreeWalker(scope, NodeFilter.SHOW_TEXT);
      let node = walker.nextNode();
      while (node && !node.textContent.includes(text)) node = walker.nextNode();
      if (!node) throw new Error(`no text ${text}`);
      const start = node.textContent.indexOf(text);
      const range = document.createRange();
      range.setStart(node, start);
      range.setEnd(node, start + (length ?? text.length));
      getSelection().removeAllRanges();
      getSelection().addRange(range);
    }, { selector, text, length });
    const tray = (count) => page.getByRole("dialog", { name: `Pending annotations · ${count}/20`, exact: true });
    const sheetMetrics = (count) => tray(count).evaluate((el) => {
      const box = el.getBoundingClientRect();
      const send = el.querySelector(".phone-annotate-send").getBoundingClientRect();
      const discard = el.querySelector(".phone-annotate-discard").getBoundingClientRect();
      const targets = [...el.querySelectorAll("[role=radio], .phone-annotate-send, .phone-annotate-discard, .phone-sheet-close")].map((item) => item.getBoundingClientRect().height);
      return { top: box.top, bottom: box.bottom, height: innerHeight, sendVisible: send.top >= box.top && send.bottom <= Math.min(box.bottom, innerHeight), discardVisible: discard.top >= Math.max(box.top, 0) && discard.bottom <= innerHeight, minTarget: Math.min(...targets), overflow: document.documentElement.scrollWidth > innerWidth || el.scrollWidth > el.clientWidth, focused: document.activeElement?.tagName };
    });
    const check = (label, metrics) => {
      if (metrics.top < 0 || metrics.bottom > metrics.height + 1 || !metrics.sendVisible || !metrics.discardVisible || metrics.minTarget < 44 || metrics.overflow) throw new Error(`${label}: ${JSON.stringify(metrics)}`);
    };
    for (const theme of ["", "sky-grove", "studio"]) {
      skin = theme;
      for (const width of [360, 390, 430]) {
        const label = `${theme || "core"}/${width}`;
        const prefix = out.replace(/\.png$/, `-annotate-${theme || "core"}-${width}`);
        await page.setViewportSize({ width, height: 844 });
        await page.goto("http://localhost:5199/remote.html", { waitUntil: "domcontentloaded" });
        await page.evaluate(() => localStorage.removeItem("chuck-annotation-tray"));
        await openAgent();
        await page.waitForFunction((theme) => (document.documentElement.dataset.skin || "") === theme, theme);
        // Recorded card renders; its machine prompt does not.
        const card = page.locator(".phone-message .annotation-card");
        await card.waitFor();
        if (await page.getByText("machine prompt that must stay hidden").count()) throw new Error(`${label}: machine prompt shown`);
        const cardFit = await card.evaluate((el) => ({ overflow: el.scrollWidth > el.clientWidth + 1 || document.documentElement.scrollWidth > innerWidth }));
        if (cardFit.overflow) throw new Error(`${label} card overflow`);
        await card.scrollIntoViewIfNeeded();
        await page.screenshot({ path: `${prefix}-card.png`, animations: "disabled" });
        // Capture a selected excerpt from the first message.
        const userRow = page.locator(".phone-annotatable").filter({ hasText: "Run the tests and tell me the status." });
        await userRow.scrollIntoViewIfNeeded();
        // The first pending button adds height above the transcript, so compare the
        // source's viewport position rather than scrollY.
        const sourceTop = () => userRow.evaluate((el) => el.getBoundingClientRect().top);
        const topBefore = await sourceTop();
        await select(".phone-transcript", "Run the tests");
        const userAction = page.getByRole("button", { name: "Annotate selected text" });
        await userAction.click();
        await tray(1).waitFor();
        if (await page.evaluate(() => document.activeElement?.tagName) !== "TEXTAREA") throw new Error(`${label}: capture did not focus the instruction`);
        await page.keyboard.type("Run the race tests too.");
        check(`${label} one`, await sheetMetrics(1));
        // Keyboard-open stand-in: a shorter viewport keeps delivery reachable.
        await page.setViewportSize({ width, height: 520 });
        check(`${label} keyboard`, await sheetMetrics(1));
        await page.screenshot({ path: `${prefix}-keyboard.png`, animations: "disabled" });
        await page.setViewportSize({ width, height: 844 });
        await tray(1).getByRole("button", { name: "Close dialog", exact: true }).click();
        // The pencil is gone with the selection; focus returns to the captured message.
        const returned = await userRow.and(page.locator(":focus")).waitFor({ timeout: 2000 }).then(() => true, () => false);
        if (!returned) throw new Error(`${label}: focus returned to ${await page.evaluate(() => document.activeElement?.className || document.activeElement?.tagName)}`);
        if (Math.abs(await sourceTop() - topBefore) > 2) throw new Error(`${label}: reading place moved`);
        // Tracked file: Rendered path-only and Source line-range capture.
        const preview = page.getByRole("dialog", { name: "File content" });
        // Files restores the reader saved by an earlier width; open it only when it is not showing.
        await page.getByRole("tab", { name: /^Files/ }).click();
        const openFile = page.getByRole("button", { name: "Open file", exact: true });
        await preview.or(openFile).first().waitFor();
        await page.waitForTimeout(250);
        if (!(await preview.isVisible())) await openFile.click();
        // The phone reader keeps its view toggle and Annotate selection in the File options menu.
        const options = async () => {
          if (!(await preview.isVisible())) await page.getByRole("button", { name: "Open file", exact: true }).click();
          const menu = preview.locator("details.phone-reader-menu");
          if (!(await menu.evaluate((el) => el.open))) await preview.getByLabel("File options", { exact: true }).click();
        };
        // File view preference survives between widths; start this capture in Rendered.
        await options();
        const showPreview = preview.getByRole("button", { name: "Show preview", exact: true });
        if (await showPreview.isVisible()) await showPreview.click();
        await preview.getByText("The phone can now annotate files.").waitFor();
        await options();
        await select(".phone-file-preview", "Release notes");
        await preview.getByRole("button", { name: "Annotate selection", exact: true }).click();
        await tray(2).waitFor();
        await page.keyboard.type("Rename the heading.");
        await tray(2).getByRole("button", { name: "Close dialog", exact: true }).click();
        await options();
        await preview.getByRole("button", { name: "Show source", exact: true }).click();
        await options();
        await preview.locator('[data-file-line="4"]').waitFor();
        await page.evaluate(() => {
          const start = document.querySelector('[data-file-line="3"]');
          const end = document.querySelector('[data-file-line="4"]');
          const text = (line) => { const walker = document.createTreeWalker(line, NodeFilter.SHOW_TEXT); let node = walker.nextNode(); let last = null; const nodes = []; while (node) { nodes.push(node); last = node; node = walker.nextNode(); } return { first: nodes.find((item) => /\S/.test(item.textContent) && !/^\d+$/.test(item.textContent.trim())), last }; };
          const range = document.createRange();
          range.setStart(text(start).first, 0);
          range.setEnd(text(end).last, text(end).last.textContent.length);
          getSelection().removeAllRanges();
          getSelection().addRange(range);
        });
        await preview.getByRole("button", { name: "Annotate selection", exact: true }).click();
        await tray(3).waitFor();
        await page.keyboard.type("Shorten these lines.");
        const anchors = await tray(3).locator(".phone-annotate-head h3").allTextContents();
        if (anchors[1] !== `File ${longPath}` || anchors[2] !== `File ${longPath}:3–4`) throw new Error(`${label} anchors: ${JSON.stringify(anchors)}`);
        // Dense batch with long paths stays bounded and scrolls locally.
        await tray(3).getByRole("button", { name: "Close dialog", exact: true }).click();
        await page.getByRole("tab", { name: "Chat", exact: true }).click();
        for (let index = 0; index < 3; index++) {
          await select(".phone-transcript", "Run the tests");
          await page.getByRole("button", { name: "Annotate selected text" }).click();
          await tray(4 + index).waitFor();
          await page.keyboard.type(`Follow up ${index + 1}.`);
          await tray(4 + index).getByRole("button", { name: "Close dialog", exact: true }).click();
        }
        const open = page.locator(".phone-annotate-open");
        await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
        const pinned = await open.evaluate((el) => { const box = el.getBoundingClientRect(); return box.top >= 0 && box.bottom <= innerHeight && box.height >= 44; });
        if (!pinned) throw new Error(`${label}: pending count not reachable while scrolled`);
        await open.click();
        await tray(6).getByLabel("Overall instruction (optional)").fill("Keep it to one commit.");
        check(`${label} dense`, await sheetMetrics(6));
        await page.screenshot({ path: `${prefix}-dense.png`, animations: "disabled" });
        if (width === 390) {
          // A25/A26: unchecked New agent, cancelled launch and same-agent retry.
          await tray(6).getByRole("radio", { name: "New agent", exact: true }).click();
          const recording = tray(6).getByLabel("Include in current agent's transcript", { exact: true });
          if (!(await recording.isChecked())) throw new Error(`${label}: source recording must default on`);
          await recording.uncheck();
          await page.screenshot({ path: `${prefix}-unrecorded-choice.png`, animations: "disabled" });
          await tray(6).getByRole("button", { name: "Continue to launch", exact: true }).click();
          const launch = page.getByRole("dialog", { name: "New agent", exact: true });
          await launch.waitFor();
          await launch.getByText("Advanced").click();
          await launch.getByRole("combobox", { name: "Project" }).selectOption("other");
          await page.screenshot({ path: `${prefix}-launch.png`, animations: "disabled" });
          await launch.getByRole("button", { name: "Cancel", exact: true }).click();
          await tray(6).waitFor();
          if (await recording.isChecked()) throw new Error(`${label}: cancellation reset source recording`);
          await tray(6).getByRole("button", { name: "Continue to launch", exact: true }).click();
          await launch.waitFor();
          failAnnotationDelivery = true;
          const launchCount = launches.length;
          await launch.getByRole("button", { name: "Launch and send", exact: true }).click();
          // The stubbed launch never streams a3 into recipients, so the label has no name here;
          // AgentScreen.test.tsx covers "Retry delivery to <name>".
          await tray(6).getByRole("button", { name: /^Retry delivery/ }).click();
          await page.waitForFunction(() => location.pathname === "/agent/a3");
          const sent = annotationPosts.at(-1);
          const failed = annotationPosts.at(-2);
          if (!sent || !sent.omit_source_record || sent.target?.agent_id !== "a3" || sent.annotations.length !== 6 || sent.overall_instruction !== "Keep it to one commit." || launches.at(-1)?.project !== "my-app" || launches.length !== launchCount + 1 || failed.command_id !== sent.command_id || !failed.omit_source_record) throw new Error(`${label} delivery: ${JSON.stringify({ sent, failed, launch: launches.at(-1) })}`);
        } else if (width === 430) {
          await tray(6).getByRole("radio", { name: "Another agent", exact: true }).click();
          const recording = tray(6).getByLabel("Include in current agent's transcript", { exact: true });
          if (!(await recording.isChecked())) throw new Error(`${label}: fresh batch must default on`);
          await recording.uncheck();
          await tray(6).getByRole("combobox", { name: "Agent", exact: true }).selectOption("a2");
          await tray(6).getByRole("button", { name: "Send annotations", exact: true }).click();
          // Delivery has no sent notice (FS-13); the closed tray is the success signal.
          await tray(6).waitFor({ state: "detached" });
          const sent = annotationPosts.at(-1);
          if (!sent.omit_source_record || sent.target?.agent_id !== "a2") throw new Error(`${label}: existing recipient wire ${JSON.stringify(sent)}`);
          await page.screenshot({ path: `${prefix}-unrecorded-success.png`, animations: "disabled" });
        } else {
          await tray(6).getByRole("button", { name: "Send annotations", exact: true }).click();
          await tray(6).waitFor({ state: "detached" });
          const sent = annotationPosts.at(-1);
          if (sent.target?.kind !== "self" || sent.annotations[2]?.start_line !== 3 || sent.annotations[1]?.start_line !== undefined) throw new Error(`${label} self delivery: ${JSON.stringify(sent)}`);
        }
        if (fileReads.some((read) => read !== longPath)) throw new Error(`file read key changed: ${JSON.stringify(fileReads)}`);
        console.log(`${label} annotations: capture, focus, keyboard, Files, dense tray and ${width === 390 ? "new-agent zero-seq cancel/retry" : width === 430 ? "existing-agent zero-seq feedback" : "self"} delivery pass`);
      }
    }
  }
  console.log(`wrote ${out}`);
  if (!shown) {
    console.error("the conversation did not render; see the screenshot");
    process.exitCode = 1;
  }
} finally {
  await browser.close();
  await server.close();
}
