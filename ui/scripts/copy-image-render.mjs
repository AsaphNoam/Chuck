// Rendered evidence for Copy image in the file viewer (FS-03.R138, A106): right-click a
// PNG and a JPEG, choose Copy image, then read the clipboard back and check it holds a
// PNG of the same size. Drives Vite + the real UI source in Chromium with /api and the
// event stream stubbed (same pattern as file-reader-journey).
//
//   node scripts/copy-image-render.mjs [outDir]
import { mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium } from "playwright";

const OUT_DIR = process.argv[2] || join(tmpdir(), `copy-image-render-${Date.now()}`);
mkdirSync(OUT_DIR, { recursive: true });
const PORT = 5198;
const BASE = `http://localhost:${PORT}`;
const AT = "2026-12-12T09:00:00Z";
const checks = [];
const record = (name, pass, detail) => {
  checks.push({ name, pass: Boolean(pass), detail });
  console.log(`${pass ? "PASS" : "FAIL"} ${name}${detail === undefined ? "" : ` — ${detail}`}`);
};

const agent = {
  agent_id: "a1", name: "Image demo", role: "implementer", project: "demo", backend: "claude", model: "m",
  fast: false, fast_available: false, steering_available: true, interface: "chat", created_at: AT,
  running: true, state: "idle", detail: "", context_pct: 0, updated_at: 0, archived: false,
};

const server = await createServer({ configFile: join(import.meta.dirname, "..", "vite.config.ts"), server: { port: PORT, strictPort: true }, logLevel: "error" });
await server.listen();
const browser = await chromium.launch();
try {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, permissions: ["clipboard-read", "clipboard-write"] });
  // Real image bytes, drawn by the browser: 120×80 with a diagonal so a blank copy fails.
  const images = await (await context.newPage()).evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 120; canvas.height = 80;
    const ctx = canvas.getContext("2d");
    ctx.fillStyle = "#2f6fdf"; ctx.fillRect(0, 0, 120, 80);
    ctx.strokeStyle = "#f5a623"; ctx.lineWidth = 8; ctx.beginPath(); ctx.moveTo(0, 0); ctx.lineTo(120, 80); ctx.stroke();
    return { png: canvas.toDataURL("image/png").split(",")[1], jpeg: canvas.toDataURL("image/jpeg").split(",")[1] };
  });
  await context.addInitScript((hydrated) => {
    delete window.SharedWorker;
    window.EventSource = class extends EventTarget {
      constructor() { super(); setTimeout(() => { this.onopen?.(); for (const data of hydrated) this.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify(data) })); }); }
      close() {}
    };
  }, [{ agent_id: "a1", data: agent }, { agent_id: "__hydrated__", data: { hydrated: true } }]);
  await context.route((u) => u.pathname.startsWith("/api/"), (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (path === "/api/config") return route.fulfill({ json: { onboarding_complete: true } });
    if (path === "/api/backends") return route.fulfill({ json: { backends: {} } });
    if (path === "/api/projects") return route.fulfill({ json: { demo: { title: "Demo", archived: false, color: [90, 130, 210] } } });
    if (path === "/api/layout") return route.fulfill({ json: { order: [], density: { perRow: 2, gap: 16 }, expanded: [] } });
    if (path === "/api/tasks") return route.fulfill({ json: { tasks: [] } });
    if (path === "/api/think-tanks") return route.fulfill({ json: { rooms: [], clipped: false } });
    if (path === "/api/sessions/a1/transcript") return route.fulfill({ json: { agent_id: "a1", has_more: false, events: [] } });
    if (path === "/api/sessions/a1/file") {
      const requested = url.searchParams.get("path") || "";
      const jpeg = requested.endsWith(".jpg");
      return route.fulfill({ json: { agent_id: "a1", path: requested, size: 100, mod_time: AT, line_count: 0, content: "", truncated: false, language: "", image: { mime_type: jpeg ? "image/jpeg" : "image/png", data: jpeg ? images.jpeg : images.png } } });
    }
    return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "stub" } } });
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  for (const name of ["diagram.png", "photo.jpg"]) {
    await page.goto(`${BASE}/agent/a1?file=${encodeURIComponent(name)}`);
    const image = page.locator(".file-viewer-image");
    await image.waitFor();
    await page.evaluate(() => navigator.clipboard.writeText("before"));
    await image.click({ button: "right" });
    const items = await page.locator(".context-menu button").allTextContents();
    record(`${name}: menu leads with Copy image`, items[0] === "Copy image" && items.includes("Copy path"), items.join(" | "));
    await page.screenshot({ path: join(OUT_DIR, `${name}-menu.png`) });
    await page.getByRole("button", { name: "Copy image" }).click();
    const copied = await page.evaluate(async () => {
      for (let i = 0; i < 40; i++) {
        const [item] = await navigator.clipboard.read();
        if (item?.types.includes("image/png")) {
          const bitmap = await createImageBitmap(await item.getType("image/png"));
          return { types: item.types, width: bitmap.width, height: bitmap.height };
        }
        await new Promise((resolve) => setTimeout(resolve, 50));
      }
      return null;
    });
    record(`${name}: clipboard holds a 120×80 PNG`, copied?.width === 120 && copied?.height === 80, JSON.stringify(copied));
    record(`${name}: no Copy failed toast`, (await page.getByText("Copy failed").count()) === 0);
  }
  record("no page errors", errors.length === 0, errors.join("; ") || undefined);
} finally {
  await browser.close();
  await server.close();
}
writeFileSync(join(OUT_DIR, "report.json"), JSON.stringify(checks, null, 2));
console.log(`report: ${join(OUT_DIR, "report.json")}`);
if (checks.some((check) => !check.pass)) process.exitCode = 1;
