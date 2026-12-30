// Rendered evidence for MODAL-TOAST-1 (FS-03.R138, FS-11.R16, INV §8): the saved file-tab
// menu inside Focus file and the Project Files row menu report a failed Copy path or Open
// in Finder inside the open dialog, where the operator can see it, rather than in the
// desktop toast beneath the dialog. Each action also still succeeds when nothing blocks it.
// A failure that lands late still shows: after a tab switch inside Focus file, and as a
// toast once Project Files has closed. In the 390px phone reader, a saved-tab failure from
// File options stays visible and dismissable above the reader.
// Drives Vite + the real UI source in Chromium with /api and the event stream stubbed
// (same pattern as copy-image-render).
//
//   node scripts/modal-menu-failure-render.mjs [outDir]
import { mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium } from "playwright";

const OUT_DIR = process.argv[2] || join(tmpdir(), `modal-menu-failure-${Date.now()}`);
mkdirSync(OUT_DIR, { recursive: true });
const PORT = 5199;
const BASE = `http://localhost:${PORT}`;
const AT = "2026-12-20T09:00:00Z";
const checks = [];
const reveals = [];
let revealFails = false;
let revealGate = null;
const record = (name, pass, detail) => {
  checks.push({ name, pass: Boolean(pass), detail });
  console.log(`${pass ? "PASS" : "FAIL"} ${name}${detail === undefined ? "" : ` — ${detail}`}`);
};

const agent = {
  agent_id: "a1", name: "Menu demo", role: "implementer", project: "demo", backend: "claude", model: "m",
  fast: false, fast_available: false, steering_available: true, interface: "chat", created_at: AT,
  running: true, state: "idle", detail: "", context_pct: 0, updated_at: 0, archived: false,
};

const server = await createServer({ configFile: join(import.meta.dirname, "..", "vite.config.ts"), server: { port: PORT, strictPort: true }, logLevel: "error" });
await server.listen();
const browser = await chromium.launch();
try {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, permissions: ["clipboard-read", "clipboard-write"] });
  await context.addInitScript((hydrated) => {
    delete window.SharedWorker;
    window.EventSource = class extends EventTarget {
      constructor() { super(); setTimeout(() => { this.onopen?.(); for (const data of hydrated) this.dispatchEvent(new MessageEvent("state_update", { data: JSON.stringify(data) })); }); }
      close() {}
    };
  }, [{ agent_id: "a1", data: agent }, { agent_id: "__hydrated__", data: { hydrated: true } }]);
  await context.route((u) => u.pathname.startsWith("/api/"), async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (path === "/api/health") return route.fulfill({ json: { status: "ok" } });
    if (path === "/api/capabilities") return route.fulfill({ json: { reveal_in_finder: true } });
    if (path === "/api/sessions/a1/file/reveal-in-finder" || path === "/api/projects/demo/resource-file/reveal-in-finder") {
      reveals.push(JSON.parse(route.request().postData() || "{}").path);
      if (revealGate) await revealGate;
      if (revealFails) return route.fulfill({ status: 500, json: { error: { code: "reveal_failed", message: "Finder is unavailable (controlled test failure)" } } });
      return route.fulfill({ status: 204, body: "" });
    }
    if (path === "/api/projects/demo/resource-files") {
      return route.fulfill({ json: { project_id: "demo", folder: "", partial: false, entries: [{ path: "notes/plan.md", name: "plan.md", kind: "file", mod_time: AT }, { path: "notes", name: "notes", kind: "directory", mod_time: AT }] } });
    }
    if (path === "/api/sessions/a1/files") return route.fulfill({ json: { agent_id: "a1", files: [{ path: "docs/plan.md", edit_count: 1, last_ts: AT, has_diff: false, diff_refs: [] }] } });
    if (path === "/api/config") return route.fulfill({ json: { onboarding_complete: true } });
    if (path === "/api/backends") return route.fulfill({ json: { backends: {} } });
    if (path === "/api/projects") return route.fulfill({ json: { demo: { title: "Demo", archived: false, color: [90, 130, 210], resource_dir: "/test/demo" } } });
    if (path === "/api/layout") return route.fulfill({ json: { order: [], density: { perRow: 2, gap: 16 }, expanded: [] } });
    if (path === "/api/tasks") return route.fulfill({ json: { tasks: [] } });
    if (path === "/api/think-tanks") return route.fulfill({ json: { rooms: [], clipped: false } });
    if (path === "/api/sessions/a1/transcript") return route.fulfill({ json: { agent_id: "a1", has_more: false, events: [] } });
    if (path === "/api/sessions/a1/file" || path === "/api/projects/demo/resource-file") {
      const requested = url.searchParams.get("path") || "";
      return route.fulfill({ json: { agent_id: "a1", path: requested, size: 40, mod_time: AT, line_count: 3, content: "# Plan\n\nShip the dialog feedback. See [other](other.md).\n", truncated: false, language: "markdown", editable: false } });
    }
    return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "stub" } } });
  });

  // A visible failure is present inside the open dialog and topmost where it sits.
  const failureShown = (dialog) => dialog.locator('[role="alert"]').evaluate((node) => {
    const rect = node.getBoundingClientRect();
    return { text: node.textContent, inDialog: Boolean(node.closest('[role="dialog"]')), topmost: node.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)) };
  });
  const toastCount = (page) => page.locator(".toast, [data-ui=\"toast\"]").count();
  const blockClipboard = (page) => page.evaluate(() => {
    Object.defineProperty(navigator.clipboard, "writeText", { configurable: true, value: () => Promise.reject(new DOMException("Write blocked (controlled test failure)", "NotAllowedError")) });
  });
  const unblockClipboard = (page) => page.evaluate(() => { Reflect.deleteProperty(navigator.clipboard, "writeText"); });
  const errors = [];

  // Focus file: the saved tab's menu.
  const page = await context.newPage();
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto(`${BASE}/agent/a1?file=${encodeURIComponent("docs/plan.md")}`);
  await page.getByRole("heading", { name: "Plan" }).waitFor();
  await page.getByRole("button", { name: "Focus file" }).click();
  const focus = page.getByRole("dialog", { name: "Focus file" });
  await focus.getByRole("heading", { name: "Plan" }).waitFor();
  const tab = focus.getByRole("tab", { name: "plan.md" });
  await tab.click({ button: "right" });
  const tabItems = await page.locator(".context-menu button").allTextContents();
  record("Focus file: saved tab menu keeps Open in Finder and Copy path", tabItems.includes("Open in Finder") && tabItems.includes("Copy path"), tabItems.join(" | "));
  await page.getByRole("button", { name: "Copy path" }).click();
  record("Focus file: Copy path still copies when allowed", (await page.evaluate(() => navigator.clipboard.readText())) === "docs/plan.md");
  await page.evaluate(() => navigator.clipboard.writeText("keep clipboard"));
  const toastsBefore = await toastCount(page);
  await blockClipboard(page);
  await tab.click({ button: "right" });
  await page.getByRole("button", { name: "Copy path" }).click();
  await focus.locator('[role="alert"]').waitFor();
  const focusCopy = await failureShown(focus);
  record("Focus file: blocked Copy path failure visible inside the dialog", focusCopy.inDialog && focusCopy.topmost && focusCopy.text.includes("Copy failed"), JSON.stringify(focusCopy));
  await page.screenshot({ path: join(OUT_DIR, "focus-file-tab-copy-failed.png") });
  await unblockClipboard(page);
  record("Focus file: clipboard unchanged", (await page.evaluate(() => navigator.clipboard.readText())) === "keep clipboard");
  revealFails = true;
  await tab.click({ button: "right" });
  await page.getByRole("button", { name: "Open in Finder" }).click();
  await focus.locator('[role="alert"]', { hasText: "Could not open in Finder" }).waitFor();
  const focusFinder = await failureShown(focus);
  record("Focus file: failed Open in Finder visible inside the dialog", focusFinder.inDialog && focusFinder.topmost, JSON.stringify(focusFinder));
  record("Focus file: reveal targeted the tab's path", reveals.at(-1) === "docs/plan.md", JSON.stringify(reveals));
  record("Focus file: no hidden toast added", (await toastCount(page)) === toastsBefore);
  await page.screenshot({ path: join(OUT_DIR, "focus-file-tab-finder-failed.png") });
  await focus.getByRole("button", { name: "Dismiss" }).click();
  // A late Finder failure, landing after a switch to another saved tab, still shows.
  await focus.getByRole("button", { name: "other", exact: true }).click();
  const otherTab = focus.getByRole("tab", { name: "other.md" });
  await otherTab.waitFor();
  let release;
  revealGate = new Promise((resolve) => { release = resolve; });
  await otherTab.click({ button: "right" });
  await page.getByRole("button", { name: "Open in Finder" }).click();
  await tab.click();
  await page.waitForFunction(() => document.querySelector('[role="dialog"] [role="tab"][aria-selected="true"]')?.textContent?.includes("plan.md"));
  release();
  revealGate = null;
  await focus.locator('[role="alert"]', { hasText: "Could not open in Finder" }).waitFor();
  const lateFocus = await failureShown(focus);
  record("Focus file: late Finder failure after a tab switch visible inside the dialog", lateFocus.inDialog && lateFocus.topmost && reveals.at(-1) === "docs/other.md", JSON.stringify({ ...lateFocus, reveal: reveals.at(-1) }));
  await page.screenshot({ path: join(OUT_DIR, "focus-file-late-failure-after-tab-switch.png") });
  revealFails = false;
  await page.close();

  // Project Files: the row menu.
  const project = await context.newPage();
  project.on("pageerror", (error) => errors.push(error.message));
  await project.goto(`${BASE}/project/demo`);
  await project.getByRole("button", { name: "Files", exact: true }).click();
  const files = project.getByRole("dialog");
  await files.locator('tr[data-path="notes"]').click();
  const row = files.locator('tr[data-path="notes/plan.md"]');
  await row.waitFor();
  await row.click({ button: "right" });
  await project.getByRole("button", { name: "Open in Finder" }).click();
  await project.waitForTimeout(200);
  record("Project Files: Open in Finder still reveals in the project scope", reveals.at(-1) === "notes/plan.md", JSON.stringify(reveals));
  await row.click({ button: "right" });
  await project.getByRole("button", { name: "Copy path" }).click();
  record("Project Files: Copy path still copies the absolute path", (await project.evaluate(() => navigator.clipboard.readText())) === "/test/demo/notes/plan.md");
  const projectToasts = await toastCount(project);
  await blockClipboard(project);
  await row.click({ button: "right" });
  await project.getByRole("button", { name: "Copy path" }).click();
  await files.locator('[role="alert"]').waitFor();
  const projectCopy = await failureShown(files);
  record("Project Files: blocked Copy path failure visible inside the dialog", projectCopy.inDialog && projectCopy.topmost && projectCopy.text.includes("Copy failed"), JSON.stringify(projectCopy));
  await project.screenshot({ path: join(OUT_DIR, "project-files-row-copy-failed.png") });
  await unblockClipboard(project);
  revealFails = true;
  await row.click({ button: "right" });
  await project.getByRole("button", { name: "Open in Finder" }).click();
  await files.locator('[role="alert"]', { hasText: "Could not open in Finder" }).waitFor();
  const projectFinder = await failureShown(files);
  record("Project Files: failed Open in Finder visible inside the dialog", projectFinder.inDialog && projectFinder.topmost, JSON.stringify(projectFinder));
  record("Project Files: no hidden toast added", (await toastCount(project)) === projectToasts);
  await project.screenshot({ path: join(OUT_DIR, "project-files-row-finder-failed.png") });
  await files.getByRole("button", { name: "Dismiss" }).click();
  record("Project Files: Dismiss clears the failure", (await files.locator('[role="alert"]').count()) === 0);
  // A late Finder failure after the dialog closed goes to the toast, now visible.
  revealFails = true;
  let releaseProject;
  revealGate = new Promise((resolve) => { releaseProject = resolve; });
  await row.click({ button: "right" });
  await project.getByRole("button", { name: "Open in Finder" }).click();
  await files.getByRole("button", { name: "Close" }).click();
  await files.waitFor({ state: "detached" });
  releaseProject();
  revealGate = null;
  const lateToast = project.locator('[data-ui="toast"]', { hasText: "Could not open in Finder" });
  await lateToast.waitFor();
  record("Project Files: late Finder failure after close shows as a toast", await lateToast.isVisible());
  await project.screenshot({ path: join(OUT_DIR, "project-files-late-failure-toast.png") });
  revealFails = false;
  await project.close();

  // Phone reader at 390px: a saved-tab failure from File options stays visible and dismissable.
  const phone = await context.newPage();
  phone.on("pageerror", (error) => errors.push(error.message));
  await phone.setViewportSize({ width: 390, height: 844 });
  await phone.addInitScript(() => {
    localStorage.setItem("chuck.paired", "1");
    history.replaceState(null, "", "/agent/a1?file=docs%2Fplan.md");
  });
  await phone.goto(`${BASE}/remote.html`);
  await phone.getByRole("tab", { name: /^Files/ }).click();
  if (!(await phone.locator(".phone-file-preview[open]").count())) await phone.getByRole("button", { name: "Open file", exact: true }).click();
  const reader = phone.locator(".phone-file-preview");
  await reader.getByRole("heading", { name: "Plan" }).waitFor();
  await reader.getByLabel("File options").click();
  await blockClipboard(phone);
  await reader.getByRole("tab", { name: "plan.md" }).click({ button: "right" });
  await phone.getByRole("button", { name: "Copy path" }).click();
  await reader.locator('[role="alert"]').first().waitFor();
  const phoneFailure = await reader.locator('[role="alert"]').first().evaluate((node) => {
    const rect = node.getBoundingClientRect();
    const button = node.querySelector("button").getBoundingClientRect();
    return { text: node.textContent, topmost: node.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)), dismissReachable: node.contains(document.elementFromPoint(button.x + button.width / 2, button.y + button.height / 2)) };
  });
  record("phone: saved-tab Copy path failure visible with File options open", phoneFailure.topmost && phoneFailure.dismissReachable && phoneFailure.text.includes("Copy failed"), JSON.stringify(phoneFailure));
  await phone.screenshot({ path: join(OUT_DIR, "phone-tab-copy-failed.png") });
  await reader.locator('[role="alert"]').first().getByRole("button", { name: "Dismiss" }).click();
  record("phone: Dismiss clears the failure", (await reader.locator('[role="alert"]').count()) === 0);
  await phone.close();
  record("no page errors", errors.length === 0, errors.join("; ") || undefined);
} finally {
  await browser.close();
  await server.close();
}
writeFileSync(join(OUT_DIR, "report.json"), JSON.stringify(checks, null, 2));
console.log(`report: ${join(OUT_DIR, "report.json")}`);
if (checks.some((check) => !check.pass)) process.exitCode = 1;
