// Rendered evidence for rewind Edit's reasons and its editing-in-progress
// notice (FS-01.R63, TS-03.R91): on the agent page at 1440px in each
// appearance, a later message whose turn has no rewind point explains it on
// hover, a message starting with / says why, and a sent rewind awaiting
// read-back shows that editing is in progress with the server's reason.
// Every /api call and the event stream are stubbed; no Chuck server is needed.
//
//   node scripts/rewind-edit-render.mjs [outDir]
//
// Writes screenshots and report.json to outDir. Exits 1 if any check fails.
import { mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium } from "playwright";

const [outDir = join(tmpdir(), `rewind-edit-render-${Date.now()}`)] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });

const PORT = 5198;
const BASE = `http://localhost:${PORT}`;
const AT = "2026-12-09T09:00:00Z";
const NO_POINT = "The provider marked no rewind point for this message, for example because it was sent before Chuck recorded rewind points. Fork from here on the previous reply instead.";
const SLASH = "The provider marks no rewind point for a message that starts with /. Fork from here on the previous reply instead.";
const UNCONFIRMED = "Chuck could not confirm whether the provider applied this edit. Resume the agent to check the conversation; Archive and Delete remain available.";
const ok = { available: true };
const event = (seq, type, data, extra = {}) => ({ agent_id: "a1", seq, type, ts: AT, data, ...extra });
const transcript = (latest) => [
  event(1, "user_text", { text: "Summarize the config loader." }),
  event(2, "assistant_text", { text: "It reads `config.json`, then applies overrides." }),
  event(3, "turn_end", { stop_reason: "end_turn" }, { fork: ok }),
  event(4, "user_text", { text: latest }),
  event(5, "assistant_text", { text: "Done: the loader now validates paths." }),
  event(6, "turn_end", { stop_reason: "end_turn" }, { fork: ok, point: { fork: ok, rewind: { available: false, reason: NO_POINT } } }),
];
const agent = (extra = {}) => ({
  agent_id: "a1", name: "Rewind edit", role: "implementer", project: "demo", backend: "claude", model: "m",
  fast: false, fast_available: false, steering_available: true, interface: "chat", created_at: AT, running: true,
  state: "idle", detail: "", context_pct: 0, updated_at: 0, archived: false, clone: ok,
  history_revision: 0, edit: ok, runtime_capabilities: { fork: true, session_rewind: true }, ...extra,
});

const checks = [];
function record(name, pass, detail) {
  checks.push({ name, pass: Boolean(pass), detail: detail === undefined ? undefined : String(detail) });
  console.log(`${pass ? "PASS" : "FAIL"} ${name}${detail !== undefined ? ` — ${detail}` : ""}`);
}

async function open(browser, skin, events, state) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript((hydrated) => {
    delete window.SharedWorker;
    window.EventSource = class extends EventTarget {
      constructor() {
        super();
        setTimeout(() => {
          this.onopen?.();
          for (const data of hydrated) this.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify(data) }));
        });
      }
      close() {}
    };
  }, [{ agent_id: "a1", data: state }, { agent_id: "__hydrated__", data: { hydrated: true } }]);
  await context.route((u) => u.pathname.startsWith("/api/"), (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/config") return route.fulfill({ json: { appearance_skin: skin, onboarding_complete: true } });
    if (path === "/api/backends") return route.fulfill({ json: { backends: {} } });
    if (path === "/api/projects") return route.fulfill({ json: { demo: { title: "Demo", archived: false, color: [90, 130, 210] } } });
    if (path === "/api/tasks") return route.fulfill({ json: { tasks: [] } });
    if (path === "/api/think-tanks") return route.fulfill({ json: { rooms: [], clipped: false } });
    if (path === "/api/sessions/a1/transcript") return route.fulfill({ json: { agent_id: "a1", has_more: false, events } });
    if (path === "/api/sessions/a1/available-commands") return route.fulfill({ json: { commands: [] } });
    return route.fulfill({ json: {} });
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (err) => errors.push(err.message));
  await page.goto(`${BASE}/agent/a1`);
  return { context, page, errors };
}

async function reason(page, name, text, file) {
  const item = page.locator('[data-seq="4"]');
  await item.waitFor({ timeout: 10_000 });
  await item.hover();
  await item.getByRole("button", { name: "Edit" }).hover();
  const tip = item.locator(".message-action-tip", { hasText: "unavailable" });
  await page.waitForTimeout(200);
  const shown = await tip.innerText().catch(() => "");
  record(`${name}: Edit explains the reason`, shown.includes(text), shown);
  await page.screenshot({ path: join(outDir, file) });
}

const server = await createServer({ server: { port: PORT, strictPort: true }, logLevel: "error" });
await server.listen();
const browser = await chromium.launch();
try {
  for (const skin of ["", "sky-grove", "studio"]) {
    const name = skin || "core";
    let view = await open(browser, skin, transcript("Make the loader validate paths."), agent());
    await reason(view.page, `${name} no rewind point`, NO_POINT, `no-point-${name}.png`);
    record(`${name} no rewind point: no page errors`, view.errors.length === 0, view.errors.join(" | "));
    await view.context.close();

    view = await open(browser, skin, transcript("/review the loader"), agent());
    await reason(view.page, `${name} slash message`, SLASH, `slash-${name}.png`);
    await view.context.close();

    view = await open(browser, skin, transcript("Make the loader validate paths."),
      agent({ edit: { available: false, reason: "An edit is already in progress." }, clone: { available: false, reason: "An edit is in progress; Chuck is confirming the conversation with the provider." },
        edit_operation: { request_id: "r1", phase: "rewinding", reason: UNCONFIRMED } }));
    const status = view.page.getByRole("status").filter({ hasText: "Editing in progress" });
    await status.waitFor({ timeout: 10_000 });
    record(`${name} rewinding: notice shows the reason in sentence case`, (await status.innerText()).includes(UNCONFIRMED), await status.innerText());
    await view.page.screenshot({ path: join(outDir, `rewinding-${name}.png`) });
    record(`${name} rewinding: no page errors`, view.errors.length === 0, view.errors.join(" | "));
    await view.context.close();
  }
} finally {
  await browser.close();
  await server.close();
}
writeFileSync(join(outDir, "report.json"), JSON.stringify({ checks }, null, 2));
console.log(`evidence: ${outDir}`);
process.exit(checks.every((c) => c.pass) ? 0 : 1);
