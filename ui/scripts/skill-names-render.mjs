// Rendered evidence for picked skill names and phone command suggestions
// (FS-03.A96, FS-20.A29, TS-08.R177/R180, INV §13). jsdom cannot see wrapping,
// scroll or colour, so this drives the real desktop and phone apps in Chromium
// with every /api call and the event stream stubbed; no Chuck server is needed.
//
//   node scripts/skill-names-render.mjs [outDir]
//
// Writes screenshots and report.json to outDir. Exits 1 if any check fails.
import { mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium, devices } from "playwright";

const [outDir = join(tmpdir(), `skill-names-render-${Date.now()}`)] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });

const PORT = 5233;
const BASE = `http://localhost:${PORT}`;
const AGENT = {
  agent_id: "a1", name: "Skills", role: "implementer", project: "demo", backend: "codex", model: "m",
  fast: false, fast_available: false, steering_available: true, interface: "chat", created_at: "", running: true,
  state: "idle", detail: "", context_pct: 0, updated_at: 0, archived: false, history_revision: 0, session_id: "s1",
};
const COMMANDS = [
  { name: "$work", description: "Implement the selected change" },
  { name: "$review", description: "Review the current branch for correctness bugs", input_hint: "branch" },
  { name: "$release-notes-for-a-very-long-configured-skill-name", description: "Draft release notes" },
  ...Array.from({ length: 12 }, (_, i) => ({ name: `$skill-${i}`, description: `Generated skill ${i}` })),
];
const SKINS = ["", "sky-grove", "studio", "boring-night"];
const prompts = [];

const checks = [];
function record(name, pass, detail) {
  checks.push({ name, pass: Boolean(pass), detail: detail === undefined ? undefined : String(detail) });
  console.log(`${pass ? "PASS" : "FAIL"} ${name}${detail !== undefined ? ` — ${detail}` : ""}`);
}

async function api(route) {
  const url = new URL(route.request().url());
  const path = url.pathname;
  if (path === "/api/config") return route.fulfill({ json: { onboarding_complete: true } });
  if (path === "/api/backends") return route.fulfill({ json: { backends: {} } });
  if (path === "/api/projects") return route.fulfill({ json: { demo: { title: "Demo", archived: false, color: [90, 130, 210] } } });
  if (path === "/api/layout") return route.fulfill({ json: { order: [], density: { perRow: 3, gap: 16 }, expanded: [] } });
  if (path === "/api/tasks") return route.fulfill({ json: { tasks: [] } });
  if (path === "/api/think-tanks") return route.fulfill({ json: { rooms: [], clipped: false } });
  if (path === "/api/remote/home") return route.fulfill({ json: { needs_you: [], active_runs: [] } });
  if (path === "/api/sessions/a1/transcript") return route.fulfill({ json: { agent_id: "a1", has_more: false, events: [], pending_permission: null, latest_assistant: "" } });
  if (path === "/api/sessions/a1/available-commands") {
    const composer = url.searchParams.get("purpose") === "composer";
    return route.fulfill({ json: { agent_id: "a1", commands: COMMANDS, ...(composer ? { inline_names: true } : {}) } });
  }
  if (path === "/api/sessions/a1/prompt" && route.request().method() === "POST") {
    prompts.push(route.request().postDataJSON().text);
    return route.fulfill({ json: { accepted: true, agent_id: "a1", delivery: "sent", after_seq: 1 } });
  }
  if (path === "/api/sessions/a1/prompt") return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "none" } } });
  return route.fulfill({ json: {} });
}

async function stubStream(context) {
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
  await context.route((u) => u.pathname.startsWith("/api/"), api);
}

// Geometry of the textarea and its paint layer, and the contrast of the blue
// name against the composer surface.
const measure = (textarea) => textarea.evaluate((el) => {
  const layer = el.closest(".composer-input, .phone-composer-field").querySelector(".composer-pick-layer");
  const name = layer?.querySelector(".composer-pick-name");
  const rgb = (value) => (value.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
  const lum = ([r, g, b]) => [r, g, b].map((c) => { const s = c / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; })
    .reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i], 0);
  let surface = el;
  while (surface && (getComputedStyle(surface).backgroundColor === "rgba(0, 0, 0, 0)" || getComputedStyle(surface).backgroundColor === "transparent")) surface = surface.parentElement;
  const bg = rgb(getComputedStyle(surface ?? document.body).backgroundColor);
  const fg = name ? rgb(getComputedStyle(name).color) : [0, 0, 0];
  const [hi, lo] = [lum(fg), lum(bg)].sort((a, b) => b - a);
  const a = el.getBoundingClientRect();
  const b = layer?.getBoundingClientRect();
  return {
    value: el.value,
    layer: !!layer,
    hidden: layer?.getAttribute("aria-hidden"),
    pointer: layer ? getComputedStyle(layer).pointerEvents : "",
    textColor: getComputedStyle(el).color,
    names: [...(layer?.querySelectorAll(".composer-pick-name") ?? [])].map((node) => node.textContent),
    rectDelta: b ? Math.max(Math.abs(a.left - b.left), Math.abs(a.top - b.top), Math.abs(a.width - b.width), Math.abs(a.height - b.height)) : -1,
    heights: [el.scrollHeight, layer?.scrollHeight ?? -1],
    scroll: [el.scrollTop, layer?.scrollTop ?? -1],
    contrast: (hi + 0.05) / (lo + 0.05),
    focused: document.activeElement === el,
    caret: el.selectionStart,
  };
});

const server = await createServer({ server: { port: PORT, strictPort: true }, logLevel: "error" });
await server.listen();
const browser = await chromium.launch();
try {
  // Desktop agent page: wrapping, scrolling, editing and delivery.
  for (const skin of SKINS) {
    const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
    await stubStream(context);
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", (err) => errors.push(err.message));
    await page.goto(`${BASE}/agent/a1`);
    if (skin) await page.evaluate((value) => document.documentElement.setAttribute("data-skin", value), skin);
    const ta = page.locator("form[data-ui='composer'] textarea").first();
    await ta.click();
    await page.keyboard.type("Please run #rev");
    await page.getByRole("option", { name: /^Review/ }).click();
    await page.keyboard.type("on this branch and then continue with a long explanation that wraps across several lines of the composer so the paint layer has to follow the textarea's own wrapping exactly. ");
    await page.keyboard.type("#release");
    await page.getByRole("option", { name: /^Release notes for/ }).click();
    let m = await measure(ta);
    const label = skin || "core";
    record(`desktop ${label}: blue names in a hidden, inert layer`, m.layer && m.hidden === "true" && m.pointer === "none" && m.names.join() === "review,release-notes-for-a-very-long-configured-skill-name", JSON.stringify(m.names));
    record(`desktop ${label}: layer matches textarea box and wrapping`, m.rectDelta >= 0 && m.rectDelta < 1 && Math.abs(m.heights[0] - m.heights[1]) < 1, `delta=${m.rectDelta} heights=${m.heights}`);
    record(`desktop ${label}: blue name contrast ≥ 4.5`, m.contrast >= 4.5, m.contrast.toFixed(2));
    record(`desktop ${label}: caret after the inserted name`, m.focused && m.caret === m.value.length, `${m.caret}/${m.value.length}`);
    await page.locator("form[data-ui='composer']").first().screenshot({ path: join(outDir, `desktop-${label}.png`) });
    if (!skin) {
      for (let i = 0; i < 14; i++) await page.keyboard.press("Shift+Enter");
      await page.keyboard.type("bottom line");
      m = await measure(ta);
      record("desktop: layer follows textarea scroll", m.scroll[0] > 0 && Math.abs(m.scroll[0] - m.scroll[1]) < 1, `scroll=${m.scroll}`);
      await page.locator("form[data-ui='composer']").first().screenshot({ path: join(outDir, "desktop-scrolled.png") });
      await page.keyboard.press("Enter");
      await page.waitForTimeout(300);
      const sent = prompts.at(-1) ?? "";
      record("desktop: Send delivers exact invocations", sent.startsWith("Please run /$review on this branch") && sent.includes("/$release-notes-for-a-very-long-configured-skill-name "), sent.slice(0, 60));
    }
    record(`desktop ${label}: no page errors`, errors.length === 0, errors.join("; "));
    await context.close();
  }

  // Phone conversation at 360, 390 and 430px with the popup above the field.
  for (const width of [360, 390, 430]) {
    const android = width === 390;
    const context = await browser.newContext({ ...devices[android ? "Pixel 7" : "iPhone 13"], viewport: { width, height: 664 } });
    await stubStream(context);
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", (err) => errors.push(err.message));
    await page.goto(`${BASE}/remote.html`);
    await page.evaluate(() => { history.pushState(null, "", "/agent/a1"); window.dispatchEvent(new PopStateEvent("popstate")); });
    const ta = page.getByRole("textbox", { name: "Message" });
    await ta.waitFor({ timeout: 10_000 });
    await ta.tap();
    await page.keyboard.type("Fix it $rev");
    const list = page.getByRole("listbox", { name: "Commands" });
    await list.getByRole("option", { name: /^Review/ }).waitFor();
    const geometry = await page.evaluate(() => {
      const listbox = document.querySelector(".phone-composer .composer-picker").getBoundingClientRect();
      const field = document.querySelector(".phone-composer textarea").getBoundingClientRect();
      return { listTop: listbox.top, listBottom: listbox.bottom, listLeft: listbox.left, listRight: listbox.right, fieldTop: field.top, width: innerWidth };
    });
    record(`phone ${width}: popup sits above the field inside the viewport`, geometry.listBottom <= geometry.fieldTop + 1 && geometry.listTop >= 0 && geometry.listLeft >= 0 && geometry.listRight <= geometry.width, JSON.stringify(geometry));
    // Typing `$` alone shows every skill; the list scrolls inside its bound.
    await page.keyboard.press("Backspace"); await page.keyboard.press("Backspace"); await page.keyboard.press("Backspace");
    await list.getByRole("option", { name: /^Skill 11/ }).waitFor({ state: "attached" });
    const scrolls = await page.evaluate(() => { const el = document.querySelector(".phone-composer .composer-picker"); return { scrollable: el.scrollHeight > el.clientHeight, top: el.getBoundingClientRect().top, overflowX: el.scrollWidth - el.clientWidth }; });
    record(`phone ${width}: full list scrolls within the viewport without horizontal overflow`, scrolls.scrollable && scrolls.top >= 0 && scrolls.overflowX <= 0, JSON.stringify(scrolls));
    await page.screenshot({ path: join(outDir, `phone-${width}-all.png`) });
    await page.keyboard.type("rev");
    await list.getByRole("option", { name: /^Review/ }).waitFor();
    await page.screenshot({ path: join(outDir, `phone-${width}-popup.png`) });
    await page.getByRole("option", { name: /^Review/ }).tap();
    const m = await measure(ta);
    record(`phone ${width}: tap inserts blue name and keeps typing focus`, m.value === "Fix it review " && m.names.join() === "review" && m.focused && m.caret === m.value.length, JSON.stringify({ value: m.value, focused: m.focused, caret: m.caret }));
    record(`phone ${width}: layer matches the field`, m.rectDelta >= 0 && m.rectDelta < 1 && Math.abs(m.heights[0] - m.heights[1]) < 1, `delta=${m.rectDelta} heights=${m.heights}`);
    record(`phone ${width}: the native text is transparent under the blue overlay`, m.textColor === "rgba(0, 0, 0, 0)", m.textColor);
    await page.keyboard.type("now");
    const draft = await page.evaluate(() => JSON.parse(localStorage.getItem("chuck-chat-drafts") ?? "{}").drafts?.a1?.text);
    record(`phone ${width}: saved draft holds the invocation`, draft === "Fix it /$review now", draft);
    await page.locator(".phone-composer").screenshot({ path: join(outDir, `phone-${width}-picked.png`) });
    if (android) {
      await ta.fill("");
      await page.keyboard.type("/work");
      const original = await ta.elementHandle();
      await page.evaluate(() => {
        window.composerFocus = [];
        document.addEventListener("focusin", (event) => {
          if (event.target.matches(".phone-composer textarea")) {
            window.composerFocus.push({ value: event.target.value, caret: event.target.selectionStart });
          }
        });
      });
      await page.getByRole("option", { name: /^Work Implement/ }).tap();
      const focus = await page.evaluate(() => window.composerFocus);
      record("Android: Work tap focuses a fresh field with the accepted text and caret", await original.evaluate((el) => !el.isConnected) &&
        focus.length === 1 && focus[0].value === "work " && focus[0].caret === 5, JSON.stringify(focus));
      await page.keyboard.type("after");
      await page.keyboard.press("Space");
      const after = await measure(ta);
      const saved = await page.evaluate(() => JSON.parse(localStorage.getItem("chuck-chat-drafts") ?? "{}").drafts?.a1?.text);
      record("Android: typing after Work preserves the blue name and the invocation", after.value === "work after " &&
        after.names.join() === "work" && saved === "/$work after ", JSON.stringify({ value: after.value, saved }));
      await page.locator(".phone-composer").screenshot({ path: join(outDir, "android-work-after.png") });
    }
    record(`phone ${width}: no page errors`, errors.length === 0, errors.join("; "));
    await context.close();
  }
} finally {
  await browser.close();
  await server.close();
  writeFileSync(join(outDir, "report.json"), JSON.stringify({ checks }, null, 2));
  console.log(`${checks.filter((c) => c.pass).length}/${checks.length} passed — ${outDir}`);
}
if (checks.some((c) => !c.pass)) process.exit(1);
