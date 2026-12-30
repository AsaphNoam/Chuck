// Rendered evidence for the desktop message action row (FS-01.R60/A42, R62/A44,
// TS-08.R171, INV §13): on the agent page at 1024px and 1440px and in the
// dashboard chat pane, in every appearance, the Copy/Fork icons stay hidden at
// rest, appear at the hovered or focused message's top right without covering
// its text or moving the transcript, show unavailable reasons by pointer and
// keyboard, and Copy writes the full Markdown source. Message times, durations
// and day lines (FS-03.R147/A116) are checked on the same rows. Every /api call and the
// event stream are stubbed; no Chuck server is needed.
//
//   node scripts/message-actions-render.mjs [outDir]
//
// Writes screenshots and report.json to outDir. Exits 1 if any check fails.
import { mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium } from "playwright";

const [outDir = join(tmpdir(), `message-actions-render-${Date.now()}`)] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });

const PORT = Number(process.env.PORT ?? 5197);
const BASE = `http://localhost:${PORT}`;
const AT = "2026-11-20T09:00:00Z";
const LONG = `A deliberately long request ${"that keeps wrapping across the full reading measure ".repeat(6)}to the end.`;
const MARKDOWN = "## Plan\n\n- read the **config**\n- run `make test`\n\n```go\nfmt.Println(\"done\")\n```";
// The first turn ran yesterday; the second ran today, taking 17 minutes.
const today = (hour, minute, back = 0) => { const d = new Date(); d.setDate(d.getDate() - back); d.setHours(hour, minute, 0, 0); return d.toISOString(); };
const TIMES = { 1: today(17, 48, 1), 2: today(17, 50, 1), 3: today(17, 52, 1), 4: today(9, 14), 5: today(9, 20), 6: today(9, 31) };
const event = (seq, type, data, extra = {}) => ({ agent_id: "a1", seq, type, ts: TIMES[seq] ?? AT, data, ...extra });
const TRANSCRIPT = [
  event(1, "user_text", { text: "First question" }),
  event(2, "assistant_text", { text: "First answer." }),
  event(3, "turn_end", { stop_reason: "end_turn" }, { fork: { available: false, reason: "This turn was copied from another agent." } }),
  event(4, "user_text", { text: LONG }),
  event(5, "assistant_text", { text: MARKDOWN }),
  event(6, "turn_end", { stop_reason: "end_turn" }, { fork: { available: true }, point: { fork: { available: false, reason: "The provider did not record a conversation point after this turn." }, rewind: { available: true } } }),
];
const AGENT = {
  agent_id: "a1", name: "Message actions", role: "implementer", project: "demo", backend: "claude", model: "m",
  fast: false, fast_available: false, steering_available: true, interface: "chat", created_at: AT, running: true,
  state: "idle", detail: "", context_pct: 0, updated_at: 0, archived: false, clone: { available: true },
  history_revision: 0, edit: { available: true }, runtime_capabilities: { fork: true, session_rewind: true },
};

const checks = [];
function record(name, pass, detail) {
  checks.push({ name, pass: Boolean(pass), detail: detail === undefined ? undefined : String(detail) });
  console.log(`${pass ? "PASS" : "FAIL"} ${name}${detail !== undefined ? ` — ${detail}` : ""}`);
}

function api(skin, transcript = TRANSCRIPT) {
  return (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (path === "/api/config") return route.fulfill({ json: { appearance_skin: skin, onboarding_complete: true } });
    if (path === "/api/backends") return route.fulfill({ json: { backends: {} } });
    if (path === "/api/projects") return route.fulfill({ json: { demo: { title: "Demo", archived: false, color: [90, 130, 210] } } });
    if (path === "/api/layout") return route.fulfill({ json: { order: [], density: { perRow: 3, gap: 16 }, expanded: ["a1"] } });
    if (path === "/api/tasks") return route.fulfill({ json: { tasks: [] } });
    if (path.endsWith("/follow-ups")) return route.fulfill({ json: { collection: { collection_id: "c1", project: "demo", title: "Demo" }, open_total: 0, open_counts: {}, items: [] } });
    if (path === "/api/think-tanks") return route.fulfill({ json: { rooms: [], clipped: false } });
    if (path === "/api/sessions/a1/transcript") return route.fulfill({ json: { agent_id: "a1", has_more: false, events: transcript } });
    if (path === "/api/sessions/a1/prompt") return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "none" } } });
    if (path === "/api/sessions/a1/available-commands") return route.fulfill({ json: { commands: [] } });
    return route.fulfill({ json: {} });
  };
}

async function open(browser, skin, width, path, transcript = TRANSCRIPT) {
  const context = await browser.newContext({ viewport: { width, height: 900 } });
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: BASE });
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
  }, [{ agent_id: "a1", data: AGENT }, { agent_id: "__hydrated__", data: { hydrated: true } }]);
  await context.route((u) => u.pathname.startsWith("/api/"), api(skin, transcript));
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (err) => errors.push(err.message));
  await page.goto(`${BASE}${path}`);
  return { context, page, errors };
}

// Geometry of one message row, its content and its action row.
async function geometry(item) {
  return item.evaluate((el) => {
    const rect = (node) => { const r = node.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, width: r.width, height: r.height }; };
    const row = el.querySelector(".message-actions");
    const content = el.querySelector("article");
    const scroller = el.closest(".transcript-view");
    return {
      item: rect(el), row: rect(row), content: rect(content), opacity: Number(getComputedStyle(row).opacity),
      scrollTop: scroller?.scrollTop ?? 0,
      buttons: [...row.querySelectorAll("button")].map((b) => ({ ...rect(b), border: getComputedStyle(b).borderTopWidth, background: getComputedStyle(b).backgroundColor })),
    };
  });
}

async function checkSurface(page, label, root) {
  for (const seq of [4, 5]) {
    const item = root.locator(`[data-seq="${seq}"]`);
    await item.waitFor({ timeout: 10_000 });
    await item.scrollIntoViewIfNeeded();
    await page.mouse.move(0, 0);
    const rest = await geometry(item);
    record(`${label} #${seq}: hidden at rest`, rest.opacity === 0, rest.opacity);
    await item.hover({ position: { x: 10, y: rest.item.height - 6 } });
    await page.waitForTimeout(200);
    const shown = await geometry(item);
    record(`${label} #${seq}: revealed on hover`, shown.opacity === 1, shown.opacity);
    record(`${label} #${seq}: top right of its message`, Math.abs(shown.row.right - shown.item.right) <= 1 && shown.row.top >= shown.item.top - 1, JSON.stringify({ row: shown.row, item: shown.item }));
    record(`${label} #${seq}: does not cover message text`, shown.row.bottom <= shown.content.top + 0.5, `${shown.row.bottom} <= ${shown.content.top}`);
    record(`${label} #${seq}: transcript does not move`, shown.item.top === rest.item.top && shown.item.height === rest.item.height && shown.scrollTop === rest.scrollTop, JSON.stringify({ rest: [rest.item.top, rest.item.height, rest.scrollTop], shown: [shown.item.top, shown.item.height, shown.scrollTop] }));
    record(`${label} #${seq}: borderless, transparent, >=24px targets`, shown.buttons.every((b) => b.border === "0px" && b.background === "rgba(0, 0, 0, 0)" && b.width >= 24 && b.height >= 24), JSON.stringify(shown.buttons));
    // Crossing from the message into its controls keeps them visible.
    const fork = item.getByRole("button", { name: "Fork from here" });
    await fork.hover();
    record(`${label} #${seq}: stays visible over its controls`, (await geometry(item)).opacity === 1);
  }
  // Times lead the icons, inside the message's own column (FS-03.R147).
  const times = await Promise.all([1, 2, 4, 5].map((seq) => root.locator(`[data-seq="${seq}"] .message-time`).innerText()));
  record(`${label}: replies show how long they took`, /^\d/.test(times[0]) && /^Took 4 min · /.test(times[1]) && /^\d/.test(times[2]) && /^Took 17 min · /.test(times[3]), JSON.stringify(times));
  const fits = await root.locator(".message-actions").evaluateAll((rows) => rows.every((row) => {
    const item = row.closest(".transcript-item").getBoundingClientRect();
    const time = row.querySelector(".message-time").getBoundingClientRect();
    const icon = row.querySelector("button").getBoundingClientRect();
    return time.left >= item.left && time.right <= icon.left && time.height <= icon.height;
  }));
  record(`${label}: time sits left of the icons on one line`, fits);
  const days = await root.locator(".transcript-day").evaluateAll((els) => els.map((el) => [el.textContent, el.nextElementSibling.querySelector("[data-seq]").dataset.seq]));
  record(`${label}: day lines above the right turns`, JSON.stringify(days) === JSON.stringify([["Yesterday", "1"], ["Today", "4"]]), JSON.stringify(days));
  const copied = await page.evaluate((el) => {
    const range = document.createRange(); range.selectNodeContents(el);
    const selection = getSelection(); selection.removeAllRanges(); selection.addRange(range);
    const text = selection.toString(); selection.removeAllRanges(); return text;
  }, await root.locator("[data-turn]").first().locator("..").elementHandle());
  record(`${label}: selected text leaves out times and day names`, copied.includes("First answer.") && !/Took|Yesterday|Today/.test(copied), JSON.stringify(copied.slice(0, 80)));
  // Edit sits only on the latest sent message (FS-01.R60).
  const editCounts = await Promise.all([1, 2, 4, 5].map((seq) => root.locator(`[data-seq="${seq}"]`).getByRole("button", { name: "Edit" }).count()));
  record(`${label}: Edit only on the latest sent message`, JSON.stringify(editCounts) === JSON.stringify([0, 0, 1, 0]), JSON.stringify(editCounts));
  // Unavailable reason by pointer, then by keyboard.
  const first = root.locator('[data-seq="2"]');
  const unavailable = first.getByRole("button", { name: "Fork from here" });
  await unavailable.hover();
  const tip = first.locator(".message-action-tip", { hasText: "unavailable" });
  record(`${label}: pointer shows the unavailable reason`, await tip.isVisible(), await tip.innerText().catch(() => ""));
  await page.mouse.move(0, 0);
  await first.getByRole("button", { name: "Copy", exact: true }).focus();
  await page.keyboard.press("Tab");
  await page.waitForTimeout(200);
  record(`${label}: keyboard focus reveals the row`, (await geometry(first)).opacity === 1);
  record(`${label}: keyboard focus shows the unavailable reason`, await tip.isVisible());
  await page.keyboard.press("Enter");
  record(`${label}: unavailable Fork opens no confirmation`, (await page.getByRole("dialog").count()) === 0);
  // Copy writes the complete Markdown source.
  const reply = root.locator('[data-seq="5"]');
  await reply.hover();
  await reply.getByRole("button", { name: "Copy", exact: true }).click();
  const clip = await page.evaluate(() => navigator.clipboard.readText());
  record(`${label}: Copy writes the full Markdown source`, clip === MARKDOWN, JSON.stringify(clip));
  record(`${label}: Copy shows copied feedback`, await reply.getByRole("button", { name: "Copied" }).isVisible());
}

const server = await createServer({ server: { port: PORT, strictPort: true }, logLevel: "error" });
await server.listen();
const browser = await chromium.launch();
try {
  for (const skin of ["", "sky-grove", "studio", "boring-night"].slice(...(process.env.SKIN ? [Number(process.env.SKIN), Number(process.env.SKIN) + 1] : []))) {
    const name = skin || "core";
    for (const width of [1024, 1440]) {
      const { context, page, errors } = await open(browser, skin, width, "/agent/a1");
      const label = `${name} agent ${width}`;
      await checkSurface(page, label, page.locator(".transcript-view"));
      await page.locator('[data-seq="4"]').hover();
      await page.screenshot({ path: join(outDir, `agent-${name}-${width}.png`) });
      record(`${label}: no page errors`, errors.length === 0, errors.join(" | "));
      await context.close();
      // The inline editor opens in place with the message text and its
      // explanation when the message's own turn can be rewound (FS-01.R63).
      const edit = await open(browser, skin, width, "/agent/a1");
      const opener = edit.page.locator('[data-seq="4"]').getByRole("button", { name: "Edit" });
      await edit.page.locator('[data-seq="4"]').hover();
      await opener.click();
      const editor = edit.page.getByRole("textbox", { name: "Edit message" });
      record(`${label}: inline editor seeded with the message`, (await editor.inputValue()) === LONG);
      record(`${label}: editor explains the effect`, await edit.page.getByText("Saving replaces this message and its reply.", { exact: false }).isVisible());
      await edit.page.screenshot({ path: join(outDir, `editor-${name}-${width}.png`) });
      await edit.page.keyboard.press("Escape");
      record(`${label}: Escape closes the editor`, (await edit.page.getByRole("textbox", { name: "Edit message" }).count()) === 0);
      record(`${label}: editor page errors`, edit.errors.length === 0, edit.errors.join(" | "));
      await edit.context.close();
    }
    const { context, page, errors } = await open(browser, skin, 1440, "/project/demo");
    const label = `${name} dashboard pane`;
    const pane = page.locator('[data-slot="chat-pane"]').first();
    await pane.waitFor({ timeout: 10_000 });
    await checkSurface(page, label, pane);
    await pane.locator('[data-seq="5"]').hover();
    await page.screenshot({ path: join(outDir, `dashboard-${name}.png`) });
    record(`${label}: no page errors`, errors.length === 0, errors.join(" | "));
    await context.close();
  }
  // Reduced motion drops the reveal transition.
  const { context, page } = await open(browser, "", 1024, "/agent/a1");
  await page.emulateMedia({ reducedMotion: "reduce" });
  const duration = await page.locator('[data-seq="4"] .message-actions').evaluate((el) => getComputedStyle(el).transitionDuration);
  record("reduced motion: no reveal transition", duration === "0s", duration);
  await context.close();
} finally {
  await browser.close();
  await server.close();
}

writeFileSync(join(outDir, "report.json"), JSON.stringify({ checks }, null, 2));
const failed = checks.filter((check) => !check.pass);
console.log(`\n${checks.length - failed.length}/${checks.length} passed; output in ${outDir}`);
process.exit(failed.length ? 1 : 0);
