// FS-13.A30. Drive the real desktop and phone trays with isolated fixture APIs.
// Run with: node ui/scripts/annotation-scroll-render.mjs [screenshot-directory]
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createServer } from "vite";

const output = process.argv[2];
if (output) mkdirSync(output, { recursive: true });
const agent = {
  agent_id: "a1", name: "Annotation scroll", role: "default", project: "demo",
  backend: "claude", model: "m", interface: "chat", running: true, state: "idle",
  archived: false, detail: "", created_at: "", context_pct: 0,
};
const source = fileURLToPath(new URL("../", import.meta.url));
const server = await createServer({
  root: source, server: { host: "127.0.0.1", port: 5267, strictPort: true }, logLevel: "error",
});

const measure = (field) => field.evaluate((el) => {
  let panel = el.parentElement;
  while (panel && !(panel.scrollHeight > panel.clientHeight &&
    ["auto", "scroll"].includes(getComputedStyle(panel).overflowY))) {
    panel = panel.parentElement;
  }
  if (!panel) throw new Error("Expected a scrollable annotation panel");
  const box = el.getBoundingClientRect();
  return {
    top: panel.scrollTop,
    height: el.clientHeight,
    focused: document.activeElement === el,
    endVisible: document.elementFromPoint(box.left + box.width / 2, box.bottom - 5) === el,
  };
});

const revealCaret = (field) => field.evaluate((el) => {
  el.setSelectionRange(el.value.length, el.value.length);
  el.scrollIntoView({ block: "center" });
});

async function checkTyping(page, field, label) {
  await field.click();
  const original = await field.inputValue();
  for (let attempt = 0; attempt < 3; attempt += 1) {
    await revealCaret(field);
    const before = await measure(field);
    assert.ok(before.top > 0, `${label} starts scrolled`);
    assert.ok(before.focused && before.endVisible, `${label} starts with the caret visible`);
    await page.keyboard.type("x");
    // Let the browser finish caret reveal and scroll anchoring before reading layout.
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
    const after = await measure(field);
    assert.equal(after.height, before.height, `${label} height on same-line input`);
    assert.equal(after.top, before.top, `${label} panel position on same-line input`);
    assert.ok(after.focused, `${label} retains focus`);
    assert.equal(await field.inputValue(), original + "x".repeat(attempt + 1));
  }
}

async function checkSizing(field, label) {
  const original = await field.inputValue();
  const height = () => field.evaluate((el) => el.clientHeight);
  await field.fill("Short instruction");
  const short = await height();
  await field.fill("More instruction\n".repeat(25));
  const long = await height();
  assert.ok(long > short, `${label} grows with content`);
  await field.fill("Short instruction");
  assert.equal(await height(), short, `${label} shrinks after deleting lines`);
  await field.fill(original);
}

async function checkCappedComposer(page) {
  const composer = page.getByRole("textbox", { name: "Message", exact: true });
  const original = await composer.inputValue();
  await composer.fill("Composer instruction\n".repeat(35));
  const capped = await composer.evaluate((el) => ({
    height: el.offsetHeight,
    limit: innerHeight * 0.4,
    scrollable: el.scrollHeight > el.clientHeight && getComputedStyle(el).overflowY === "auto",
  }));
  assert.ok(capped.height <= capped.limit + 1 && capped.scrollable, "Phone composer caps height and scrolls internally");
  await composer.evaluate((el) => {
    el.setSelectionRange(el.value.length, el.value.length);
    el.scrollTop = 0;
  });
  await page.keyboard.type("x");
  assert.ok(await composer.evaluate((el) => el.scrollTop > 0), "Typing reveals the caret inside the capped composer");
  await composer.fill(original);
}

async function checkTray(browser, base, phone) {
  const mode = phone ? "phone" : "desktop";
  const context = await browser.newContext({ viewport: { width: phone ? 390 : 1600, height: 800 } });
  try {
    await context.addInitScript((agent) => {
      delete window.SharedWorker;
      localStorage.setItem("chuck.paired", "1");
      window.EventSource = class extends EventTarget {
        constructor() {
          super();
          setTimeout(() => {
            this.onopen?.();
            for (const data of [{ agent_id: "a1", data: agent }, { agent_id: "__hydrated__", data: { hydrated: true } }]) {
              this.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify(data) }));
            }
          }, 50);
        }
        close() {}
      };
    }, agent);
    await context.route((url) => url.pathname.startsWith("/api/"), (route) => {
      const path = new URL(route.request().url()).pathname;
      const fixtures = {
        "/api/config": { onboarding_complete: true },
        "/api/projects": { demo: { title: "Demo", archived: false, color: [90, 130, 210] } },
        "/api/backends": { backends: {} },
        "/api/remote/home": { needs_you: [], active_runs: [] },
        "/api/layout": { order: [], density: { perRow: 3, gap: 16 }, expanded: [], hidden: [], groups: [] },
        "/api/follow-ups": { items: [], follow_ups: [], open_counts: {} },
        "/api/sessions/a1/transcript": {
          agent_id: "a1", events: [{ agent_id: "a1", seq: 1, type: "assistant_text", ts: "", data: { text: "Annotation source" } }],
          has_more: false,
        },
        "/api/sessions/a1/prompt": { text: "", queued: [] },
        "/api/sessions/a1/available-commands": { commands: [] },
      };
      return route.fulfill({ json: fixtures[path] ?? {} });
    });
    const page = await context.newPage();
    page.on("pageerror", (error) => console.error(`${mode} page error:`, error));
    page.setDefaultTimeout(10_000);
    await page.goto(base + (phone ? "/remote.html" : "/agent/a1"));
    if (phone) await page.evaluate(async (agent) => {
      const { useConnection } = await import("/src/remote/connection.ts");
      useConnection.setState({ agents: { a1: agent }, link: "connected" });
      const { navigate } = await import("/src/remote/router.ts");
      navigate("/agent/a1");
    }, agent);
    if (phone) await checkCappedComposer(page);
    await page.evaluate(async () => {
      const { useAnnotationStore } = await import("/src/store/annotationStore.ts");
      const instruction = "A long instruction for testing scrolling.\n".repeat(8);
      for (let i = 0; i < 15; i += 1) {
        useAnnotationStore.getState().add("a1", { seq: i + 1, excerpt: `Annotation ${i + 1}: excerpt for review.`, instruction });
      }
    });
    if (phone) await page.getByRole("button", { name: /Pending annotations/ }).click();
    const draft = page.locator(phone ? ".phone-annotate-draft textarea" : ".annotation-draft textarea").nth(14);
    await checkTyping(page, draft, `${mode} per-draft instruction`);
    if (output) await page.screenshot({ path: join(output, `${mode}-after-typing.png`) });
    await checkSizing(draft, `${mode} per-draft instruction`);

    if (!phone) await page.getByRole("button", { name: "Add an overall instruction" }).click();
    const overall = page.getByRole("textbox", { name: /Overall instruction/i });
    await overall.fill("Instruction for the whole batch.\n".repeat(8));
    await checkTyping(page, overall, `${mode} overall instruction`);
    await checkSizing(overall, `${mode} overall instruction`);
    console.log(`PASS ${mode} annotation typing and sizing`);
  } finally {
    await context.close();
  }
}

try {
  await server.listen();
  const base = `http://127.0.0.1:${server.httpServer.address().port}`;
  const browser = await chromium.launch();
  try {
    await checkTray(browser, base, true);
    await checkTray(browser, base, false);
  } finally {
    await browser.close();
  }
} finally {
  await server.close();
}
