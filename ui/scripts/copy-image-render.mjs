// Rendered evidence for Copy image in the file viewer (FS-03.R138, A106): right-click a
// PNG and a JPEG, choose Copy image, then read the clipboard back and check it holds a
// PNG of the same size and a known pixel. Also checks that a failed conversion keeps the
// clipboard and reports Copy failed where it can be seen in desktop chat, Focus file,
// Project Files and the phone reader; that the phone menu is clickable inside the
// modal reader and Escape closes it first; and that Copy path keeps a literal `#`.
// Drives Vite + the real UI source in Chromium with /api and the event stream stubbed
// (same pattern as file-reader-journey).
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
const reveals = [];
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
    if (path === "/api/health") return route.fulfill({ json: { status: "ok" } });
    if (path === "/api/capabilities") return route.fulfill({ json: { reveal_in_finder: true } });
    if (path === "/api/projects/demo/resource-file/reveal-in-finder") {
      reveals.push(JSON.parse(route.request().postData() || "{}").path);
      return route.fulfill({ status: 204, body: "" });
    }
    if (path === "/api/projects/demo/resource-files") {
      const name = "design#final.png";
      return route.fulfill({ json: { project_id: "demo", folder: "", partial: false, entries: [{ path: name, name, kind: "file", mod_time: AT }] } });
    }
    if (path === "/api/sessions/a1/files") {
      return route.fulfill({ json: { agent_id: "a1", files: [{ path: "diagram.png", edit_count: 1, last_ts: AT, has_diff: false, diff_refs: [] }] } });
    }
    if (path === "/api/config") return route.fulfill({ json: { onboarding_complete: true } });
    if (path === "/api/backends") return route.fulfill({ json: { backends: {} } });
    if (path === "/api/projects") return route.fulfill({ json: { demo: { title: "Demo", archived: false, color: [90, 130, 210], resource_dir: "/test/demo" } } });
    if (path === "/api/layout") return route.fulfill({ json: { order: [], density: { perRow: 2, gap: 16 }, expanded: [] } });
    if (path === "/api/tasks") return route.fulfill({ json: { tasks: [] } });
    if (path === "/api/think-tanks") return route.fulfill({ json: { rooms: [], clipped: false } });
    if (path === "/api/sessions/a1/transcript") return route.fulfill({ json: { agent_id: "a1", has_more: false, events: [] } });
    if (path === "/api/sessions/a1/file" || path === "/api/projects/demo/resource-file") {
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
          // The top-right corner is the fill colour, away from the diagonal.
          const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
          const ctx = canvas.getContext("2d");
          ctx.drawImage(bitmap, 0, 0);
          return { types: item.types, width: bitmap.width, height: bitmap.height, pixel: [...ctx.getImageData(115, 2, 1, 1).data] };
        }
        await new Promise((resolve) => setTimeout(resolve, 50));
      }
      return null;
    });
    record(`${name}: clipboard holds a 120×80 PNG`, copied?.width === 120 && copied?.height === 80, JSON.stringify(copied));
    const [r, g, b, a] = copied?.pixel ?? [];
    record(`${name}: copied pixel is the drawn fill`, a === 255 && Math.abs(r - 0x2f) < 12 && Math.abs(g - 0x6f) < 12 && Math.abs(b - 0xdf) < 12, JSON.stringify(copied?.pixel));
    record(`${name}: no Copy failed toast`, (await page.getByText("Copy failed").count()) === 0);
  }

  // A visible failure is one the operator can see: present, and topmost where it sits.
  const failureShown = (scope) => scope.locator(".file-viewer-menu-failure").evaluate((node) => {
    const rect = node.getBoundingClientRect();
    return { text: node.textContent, topmost: node.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)) };
  });
  const clipboardText = (scope) => scope.evaluate(async () => {
    const [item] = await navigator.clipboard.read();
    return item?.types.includes("text/plain") ? (await item.getType("text/plain")).text() : `types: ${item?.types}`;
  });

  // A JPEG that cannot be drawn fails visibly and leaves the clipboard unchanged.
  await page.goto(`${BASE}/agent/a1?file=photo.jpg`);
  await page.locator(".file-viewer-image").waitFor();
  await page.evaluate(async () => {
    await navigator.clipboard.writeText("keep clipboard");
    const getContext = HTMLCanvasElement.prototype.getContext;
    HTMLCanvasElement.prototype.getContext = function (type, ...args) { return type === "2d" ? null : getContext.call(this, type, ...args); };
  });
  await page.locator(".file-viewer-image").click({ button: "right" });
  await page.getByRole("button", { name: "Copy image" }).click();
  await page.locator(".file-viewer-menu-failure").waitFor();
  const blank = await failureShown(page);
  record("missing 2D context: Copy failed shown in the viewer", blank.topmost && blank.text.startsWith("Copy failed"), JSON.stringify(blank));
  record("missing 2D context: clipboard unchanged", (await clipboardText(page)) === "keep clipboard");

  // Focus file: the failure shows inside the focused dialog.
  await page.goto(`${BASE}/agent/a1?file=diagram.png`);
  await page.locator(".file-viewer-image").waitFor();
  await page.getByRole("button", { name: "Focus file" }).click();
  const focused = page.getByRole("dialog").locator(".file-viewer-image");
  await focused.waitFor();
  await page.evaluate(async () => { await navigator.clipboard.writeText("keep clipboard"); window.ClipboardItem = undefined; });
  await focused.click({ button: "right" });
  await page.getByRole("button", { name: "Copy image" }).click();
  await page.locator(".file-focus .file-viewer-menu-failure").waitFor();
  const focusFailure = await failureShown(page.locator(".file-focus"));
  record("Focus file: Copy failed visible above the reader", focusFailure.topmost, JSON.stringify(focusFailure));
  record("Focus file: clipboard unchanged", (await clipboardText(page)) === "keep clipboard");
  await page.screenshot({ path: join(OUT_DIR, "focus-copy-failed.png") });

  // Project Files: literal Copy path, then a visible failure inside the dialog.
  const project = await context.newPage();
  project.on("pageerror", (error) => errors.push(error.message));
  await project.goto(`${BASE}/project/demo`);
  await project.getByRole("button", { name: "Files", exact: true }).click();
  await project.getByRole("cell", { name: "design#final.png" }).click();
  const preview = project.locator(".file-viewer-image");
  await preview.waitFor();
  await preview.click({ button: "right" });
  await project.getByRole("button", { name: "Copy path" }).click();
  const copiedPath = await project.evaluate(() => navigator.clipboard.readText());
  record("Project Files: Copy path keeps the literal #", copiedPath === "design#final.png", copiedPath);
  await preview.click({ button: "right" });
  await project.getByRole("button", { name: "Open in Finder" }).click();
  await project.waitForTimeout(200);
  record("Project Files: preview reveals the literal file in the project scope", reveals.at(-1) === "design#final.png", JSON.stringify(reveals));
  await project.evaluate(async () => { await navigator.clipboard.writeText("keep clipboard"); window.ClipboardItem = undefined; });
  await preview.click({ button: "right" });
  await project.getByRole("button", { name: "Copy image" }).click();
  await project.locator(".file-viewer-menu-failure").waitFor();
  const projectFailure = await failureShown(project);
  record("Project Files: Copy failed visible above the preview", projectFailure.topmost, JSON.stringify(projectFailure));
  record("Project Files: clipboard unchanged", (await clipboardText(project)) === "keep clipboard");
  await project.screenshot({ path: join(OUT_DIR, "project-copy-failed.png") });
  await project.close();

  // Phone reader at 390px: a real click on the menu writes the image; Escape closes
  // the menu before the reader; a failure shows inside the reader.
  const phone = await context.newPage();
  phone.on("pageerror", (error) => errors.push(error.message));
  await phone.setViewportSize({ width: 390, height: 844 });
  await phone.addInitScript(() => {
    localStorage.setItem("chuck.paired", "1");
    history.replaceState(null, "", "/agent/a1?file=diagram.png");
  });
  await phone.goto(`${BASE}/remote.html`);
  await phone.getByRole("tab", { name: /^Files/ }).click();
  if (!(await phone.locator(".phone-file-preview[open]").count())) await phone.getByRole("button", { name: "Open file", exact: true }).click();
  const phoneImage = phone.locator(".phone-file-preview .file-viewer-image");
  await phoneImage.waitFor();
  await phone.evaluate(() => navigator.clipboard.writeText("before"));
  await phoneImage.click({ button: "right" });
  const inside = await phone.locator(".context-menu").evaluate((node) => Boolean(node.closest("dialog[open]")));
  record("phone: menu mounts inside the open reader", inside);
  await phone.screenshot({ path: join(OUT_DIR, "phone-menu.png") });
  await phone.getByRole("button", { name: "Copy image" }).click();
  const phoneCopied = await phone.evaluate(async () => {
    for (let i = 0; i < 40; i++) {
      const [item] = await navigator.clipboard.read();
      if (item?.types.includes("image/png")) return item.types;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    return null;
  });
  record("phone: a real click on Copy image writes a PNG", phoneCopied?.includes("image/png"), JSON.stringify(phoneCopied));
  await phoneImage.click({ button: "right" });
  await phone.keyboard.press("Escape");
  const afterEscape = { menu: await phone.locator(".context-menu").count(), reader: await phone.locator(".phone-file-preview[open]").count() };
  record("phone: Escape closes the menu and keeps the reader", afterEscape.menu === 0 && afterEscape.reader === 1, JSON.stringify(afterEscape));
  await phone.evaluate(async () => { await navigator.clipboard.writeText("keep clipboard"); window.ClipboardItem = undefined; });
  await phoneImage.click({ button: "right" });
  await phone.getByRole("button", { name: "Copy image" }).click();
  await phone.locator(".phone-file-preview .file-viewer-menu-failure").waitFor();
  const phoneFailure = await failureShown(phone);
  record("phone: Copy failed visible inside the reader", phoneFailure.topmost, JSON.stringify(phoneFailure));
  record("phone: clipboard unchanged", (await clipboardText(phone)) === "keep clipboard");
  await phone.screenshot({ path: join(OUT_DIR, "phone-copy-failed.png") });
  await phone.keyboard.press("Escape");
  record("phone: Escape with no menu closes the reader", (await phone.locator(".phone-file-preview[open]").count()) === 0);
  record("no page errors", errors.length === 0, errors.join("; ") || undefined);
} finally {
  await browser.close();
  await server.close();
}
writeFileSync(join(OUT_DIR, "report.json"), JSON.stringify(checks, null, 2));
console.log(`report: ${join(OUT_DIR, "report.json")}`);
if (checks.some((check) => !check.pass)) process.exitCode = 1;
