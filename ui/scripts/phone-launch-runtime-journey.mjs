// FS-20.A33 rendered journey: the phone New agent form's cycling Backend, Model
// and Effort controls and its Fast mode toggle (FS-20.R61–R62, TS-08.R181), at
// 360/390/430px in each phone appearance, from the project page and from an
// annotation launch. All /api calls and the event stream are stubbed; no Chuck
// server or paired device is needed (INV §13).
//
//   node scripts/phone-launch-runtime-journey.mjs [out-prefix]
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium, devices } from "playwright";

const prefix = process.argv.slice(2).find((arg) => !arg.startsWith("--")) ?? join(tmpdir(), "phone-launch-runtime");
const longName = "Gemini configured through a deliberately long operator label";
const catalog = { backends: [
  { id: "claude", name: "Claude", default_model: "opus", models: [
    { id: "opus", name: "Opus with an unusually long configured model display name", efforts: ["low", "high"], default_effort: "high", fast: true },
    { id: "sonnet", name: "Sonnet", efforts: [], fast: false },
  ] },
  { id: "codex", name: "Codex", default: true, default_model: "gpt-b", models: [
    { id: "gpt-a", name: "GPT A", efforts: ["low", "medium", "high"], fast: false },
    { id: "gpt-b", name: "GPT B", efforts: ["low", "medium", "high"], default_effort: "medium", fast: true },
  ] },
  { id: "gemini", name: longName, default_model: "missing", models: [{ id: "only", name: "Only model", efforts: [], fast: false }] },
] };
const agent = {
  agent_id: "a1", name: "Source", role: "implementer", project: "my-app", backend: "codex", model: "gpt-b",
  fast: false, fast_available: false, steering_available: true, interface: "chat", created_at: "", running: true,
  state: "idle", detail: "", updated_at: 0, archived: false,
};
const event = (seq, type, data) => ({ agent_id: "a1", seq, type, ts: "", data });

const server = await createServer({ server: { host: "127.0.0.1", port: 5197, strictPort: true }, logLevel: "error" });
await server.listen();
const browser = await chromium.launch();
const failures = [];
const check = (label, ok, detail = "") => { if (!ok) failures.push(`${label}${detail ? `: ${detail}` : ""}`); };
let passes = 0;
try {
  for (const skin of ["", "sky-grove", "studio", "boring-night"]) {
    for (const width of [360, 390, 430]) {
      const tag = `${skin || "core"}/${width}`;
      const launches = [];
      let refuse = true;
      const context = await browser.newContext({ ...devices["iPhone 13"], viewport: { width, height: 844 } });
      await context.addInitScript((hydrated) => {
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
      }, [{ agent_id: "a1", data: agent }, { agent_id: "__hydrated__", data: { hydrated: true } }]);
      await context.route((url) => url.pathname.startsWith("/api/"), (route) => {
        const path = new URL(route.request().url()).pathname;
        const method = route.request().method();
        if (path === "/api/config") return route.fulfill({ json: { appearance_skin: skin } });
        if (path === "/api/projects") return route.fulfill({ json: { "my-app": { title: "My App", color: [50, 120, 180] } } });
        if (path === "/api/roles") return route.fulfill({ json: { implementer: { title: "Implementer" } } });
        if (path === "/api/remote/home") return route.fulfill({ json: { needs_you: [], active_runs: [] } });
        if (path === "/api/remote/runtime-options") return route.fulfill({ json: catalog });
        if (path === "/api/sessions/a1/transcript") return route.fulfill({ json: { agent_id: "a1", has_more: false, pending_permission: null, latest_assistant: "", events: [
          event(1, "user_text", { text: "Run the tests." }), event(2, "assistant_text", { delta: "All tests pass." }),
        ] } });
        if (path === "/api/sessions/a1/annotations/validate") return route.fulfill({ json: { valid: true } });
        if (path === "/api/sessions" && method === "POST") {
          launches.push(route.request().postDataJSON());
          if (refuse) { refuse = false; return route.fulfill({ status: 400, json: { error: { code: "invalid_request", message: "unknown model" } } }); }
          return route.fulfill({ status: 201, json: { agent: { ...agent, agent_id: "a3", name: "fresh" } } });
        }
        return route.fulfill({ json: {} });
      });
      const page = await context.newPage();
      page.on("pageerror", (error) => failures.push(`${tag}: ${error.message}`));
      await page.goto("http://127.0.0.1:5197/remote.html");
      await page.getByRole("region", { name: "Projects" }).waitFor();
      await page.waitForFunction((expected) => (document.documentElement.dataset.skin || "") === expected, skin);
      await page.evaluate(() => { history.pushState(null, "", "/project/my-app"); window.dispatchEvent(new PopStateEvent("popstate")); });
      await page.getByRole("button", { name: "New agent", exact: true }).click();
      const dialog = page.getByRole("dialog", { name: "New agent" });
      const runtime = dialog.getByRole("group", { name: "Runtime" });
      await runtime.getByRole("button", { name: `Backend Codex; change to ${longName}` }).waitFor();
      check(`${tag} Advanced closed`, !(await dialog.locator("details").evaluate((node) => node.open)));
      const layout = async (label) => {
        const box = await dialog.evaluate((sheet) => {
          const bounds = sheet.getBoundingClientRect();
          const items = [...sheet.querySelectorAll(".phone-runtime-item")];
          const controls = items.map((node) => node.getBoundingClientRect());
          const values = items.map((node) => node.querySelector(".phone-runtime-choice, .phone-runtime-fixed, .phone-runtime-toggle"));
          const details = sheet.querySelector("details").getBoundingClientRect();
          return {
            overflow: document.documentElement.scrollWidth > innerWidth,
            outside: controls.filter((rect) => rect.left < bounds.left - 0.5 || rect.right > bounds.right + 0.5).length,
            short: values.filter((node) => node.getBoundingClientRect().height < 44).length,
            // The field name is a title above its value, outside any button.
            titleNotAbove: items.filter((node, index) => {
              const title = node.querySelector(".phone-runtime-field");
              return !title || title.closest("button") || title.getBoundingClientRect().bottom > values[index].getBoundingClientRect().top + 0.5;
            }).length,
            // Each control is centered under its title (the switch itself for Fast mode).
            misaligned: items.filter((node, index) => {
              const center = (rect) => rect.left + rect.width / 2;
              const control = (values[index].querySelector("input") ?? values[index]).getBoundingClientRect();
              return Math.abs(center(node.querySelector(".phone-runtime-field").getBoundingClientRect()) - center(control)) > 1;
            }).length,
            // Chips are borderless accent fills.
            bordered: values.filter((node) => node.matches(".phone-runtime-choice") && getComputedStyle(node, "::before").borderTopStyle !== "none").length,
            belowAdvanced: controls.filter((rect) => rect.bottom > details.top + 0.5).length,
          };
        });
        check(`${tag} ${label} layout`, !box.overflow && !box.outside && !box.short && !box.titleNotAbove && !box.misaligned && !box.bordered && !box.belowAdvanced, JSON.stringify(box));
      };
      await layout("defaults");
      await page.screenshot({ path: `${prefix}-${skin || "core"}-${width}-defaults.png`, animations: "disabled" });

      // Keyboard activation keeps focus on the same control and wraps effort.
      const effort = runtime.getByRole("button", { name: /^Effort / });
      await effort.focus();
      for (const expected of ["high", "low", "medium"]) {
        await page.keyboard.press(expected === "low" ? "Space" : "Enter");
        check(`${tag} effort ${expected}`, (await effort.getAttribute("aria-label"))?.startsWith(`Effort ${expected};`), await effort.getAttribute("aria-label"));
        check(`${tag} effort focus`, await effort.evaluate((node) => node === document.activeElement));
      }
      const focusRing = await effort.evaluate((node) => getComputedStyle(node).outlineStyle !== "none" || getComputedStyle(node, "::before").boxShadow !== "none");
      check(`${tag} focus visible`, focusRing);

      // Backend wraps through a long single-model backend to Claude; Fast mode resets.
      const backend = runtime.getByRole("button", { name: /^Backend / });
      await backend.click();
      check(`${tag} single model is text`, await runtime.getByText("Only model").isVisible() && await runtime.getByRole("button", { name: /^Model / }).count() === 0);
      await layout("long backend");
      await page.screenshot({ path: `${prefix}-${skin || "core"}-${width}-long.png`, animations: "disabled" });
      await backend.click();
      const fast = runtime.getByRole("checkbox", { name: "Fast mode" });
      check(`${tag} fast starts off`, !(await fast.isChecked()));
      check(`${tag} desktop switch`, await fast.evaluate((node) => getComputedStyle(node).appearance === "none" && node.getBoundingClientRect().width === 24 && !!node.closest(".chat-fast-toggle")));
      await runtime.getByRole("button", { name: /^Effort high;/ }).click();
      await fast.click();
      await layout("overridden");
      await page.screenshot({ path: `${prefix}-${skin || "core"}-${width}-overridden.png`, animations: "disabled" });

      // A refused launch keeps the selections; reopening starts from defaults.
      await dialog.getByRole("button", { name: "Create agent" }).click();
      await dialog.getByRole("alert").filter({ hasText: "unknown model" }).waitFor();
      check(`${tag} refused body`, JSON.stringify(launches[0]) === JSON.stringify({ project: "my-app", role: "implementer", name: "Implementer", backend: "claude", model: "opus", effort: "low", fast: true }), JSON.stringify(launches[0]));
      check(`${tag} refusal retains`, await fast.isChecked() && await runtime.getByRole("button", { name: /^Effort low;/ }).count() === 1);
      await dialog.getByRole("button", { name: "Cancel" }).click();
      await page.getByRole("button", { name: "New agent", exact: true }).click();
      await runtime.getByRole("button", { name: "Effort medium; change to high" }).waitFor();
      check(`${tag} reopen defaults`, !(await runtime.getByRole("checkbox", { name: "Fast mode" }).isChecked()));
      await dialog.getByRole("button", { name: "Cancel" }).click();

      // Annotation New agent shows the same controls; cycling does not launch.
      await page.evaluate(() => { history.pushState(null, "", "/agent/a1"); window.dispatchEvent(new PopStateEvent("popstate")); });
      await page.getByRole("list", { name: "Conversation" }).waitFor();
      const before = launches.length;
      // A programmatic range stands in for native long-press selection (as in phone-render.mjs).
      await page.evaluate(() => {
        const walker = document.createTreeWalker(document.querySelector(".phone-transcript"), NodeFilter.SHOW_TEXT);
        let node = walker.nextNode();
        while (node && !node.textContent.includes("Run the tests")) node = walker.nextNode();
        const range = document.createRange();
        range.setStart(node, node.textContent.indexOf("Run the tests"));
        range.setEnd(node, node.textContent.indexOf("Run the tests") + "Run the tests".length);
        getSelection().removeAllRanges();
        getSelection().addRange(range);
      });
      await page.locator(".phone-annotatable").filter({ hasText: "Run the tests." }).getByRole("button", { name: "Annotate", exact: true }).click();
      await page.keyboard.type("Review this.");
      await page.getByRole("radio", { name: "New agent" }).click();
      await page.getByRole("button", { name: "Continue to launch" }).click();
      const annotationRuntime = page.getByRole("group", { name: "Runtime" });
      await annotationRuntime.getByRole("button", { name: /^Model GPT B;/ }).click();
      await annotationRuntime.getByRole("button", { name: /^Effort Model default;/ }).click();
      check(`${tag} annotation cycling does not launch`, launches.length === before);
      await page.screenshot({ path: `${prefix}-${skin || "core"}-${width}-annotation.png`, animations: "disabled" });
      await context.close();
      passes++;
    }
  }
} finally {
  await browser.close();
  await server.close();
}
if (failures.length) {
  console.error(failures.join("\n"));
  process.exit(1);
}
console.log(`phone launch runtime journey passed in ${passes} appearance/width combinations; screenshots at ${prefix}-*.png`);
