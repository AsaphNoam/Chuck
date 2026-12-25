// Renders the Think Tank room page with representative content in every
// appearance at the desktop floor and a wider viewport, writing screenshots for
// rendered review (TS-08.R87, INV §13). Every /api call and the event stream are
// stubbed; no Chuck server is needed.
//
//   node scripts/room-render.mjs [outDir] [state]
//
// state is "live" (default: a speaker mid-turn with a pending approval and a
// queued message), "ended" (operator ended, judge synthesis complete), "openings"
// (hidden concurrent openings), "project"
// (room discovery cards), "interaction" (Files menu and tray at short desktop height),
// "setup" (native keyboard behavior and participant focus return in room creation),
// or "matrix" (the development presentation matrix).
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "vite";
import { chromium } from "playwright";

const [outDir = join(tmpdir(), "room-render"), state = "live"] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });

const at = "2026-10-06T09:00:00Z";
const member = (agent_id, name, project, order, limit, completed, extra = {}) => ({
  agent_id, name, project, role: "participant", order, limit, completed, may_leave: true, state: "active",
  setup_state: "ready", exists: true, running: true, agent_status: "idle", ...extra,
});
const interaction = state === "interaction";
const setup = state === "setup";
const live = state === "live" || interaction;
const room = {
  version: 1, room_id: "tt_demo", title: "Session cache invalidation", goal: "Choose the cache invalidation strategy for the session store, including how stale reads are bounded under failover.",
  origin_project: "alpha", phase: live ? "discussion" : "ended", control: "running", hold: "",
  end_reason: live ? "" : "operator", judge_status: live ? "waiting" : "completed",
  participants: ["Ari", "Bea", "Cyd"], revision: 9, created_at: at, updated_at: at, openings: true,
  members: [
    member("a_ari", "Ari", "alpha", 0, 3, 2, live ? { agent_status: "waiting_input" } : {}),
    member("a_bea", "Bea", "beta", 1, 3, 1),
    member("a_cyd", "Cyd", "gamma", 2, 2, 2, { state: "exhausted", exists: false, running: false }),
    ...(live ? [] : [{ ...member("a_judge", "Judge", "alpha", 3, 1, 0), role: "judge" }]),
  ],
  active: live ? { attempt_id: "tta_3", agent_id: "a_ari", turn: "discussion", state: "running", failure: "", started_at: at } : undefined,
  pending: live ? [{ input_id: "tti_9", kind: "user", body: "Also consider read-your-writes.", created_at: at }] : [],
  failed: [],
  judge: { enabled: true, status: live ? "waiting" : "completed", agent_id: live ? "" : "a_judge", error: "" },
  deletable: !live,
};
room.active_attempts = room.active ? [room.active] : [];
// "openings" hides contributions while two openings are still being written.
const openings = state === "openings";
if (openings) {
  Object.assign(room, { phase: "openings", active: undefined, pending: [], end_reason: "", judge_status: "waiting", deletable: false });
  room.judge = { ...room.judge, status: "waiting", agent_id: "" };
  room.members = room.members.filter((m) => m.role === "participant");
  room.active_attempts = ["a_ari", "a_bea"].map((agent_id) => ({ attempt_id: `tta_${agent_id}`, agent_id, turn: "opening", state: "running", failure: "", started_at: at }));
}
const entry = (seq, kind, agent_id, agent_name, project, body, extra = {}) => ({ seq, kind, agent_id, agent_name, project, body, attempt_id: `tta_${seq}`, created_at: at, ...extra });
const entries = [
  entry(1, "opening", "a_ari", "Ari", "alpha", "**Write-through with TTL.** Every write updates Redis synchronously; reads tolerate at most `ttl=30s` staleness.\n\n```go\ncache.Set(ctx, key, value, 30*time.Second)\n```"),
  entry(2, "opening", "a_bea", "Bea", "beta", "Prefer **versioned keys**: invalidation becomes a version bump, so failover cannot resurrect stale values.\n\n| Option | Stale bound |\n|---|---|\n| TTL | 30s |\n| Versioned | 0s |"),
  entry(3, "missing_opening", "a_cyd", "Cyd", "gamma", "", { attempt_id: "" }),
  entry(4, "user", "", "", "", "Focus on failover between regions.", { attempt_id: "", input_id: "tti_1" }),
  entry(5, "reply", "a_bea", "Bea", "beta", "Material objection: TTL alone does not bound staleness after a regional failover, because the replica can serve values written before the partition."),
  ...(live ? [] : [entry(6, "synthesis", "a_judge", "Judge", "alpha", "## Synthesis\n\nVersioned keys are preferred. **Unresolved:** Ari still argues TTL is simpler to operate.")]),
];
const sources = [{ source_id: "a_ari", agent_id: "a_ari", agent_name: "Ari", project: "alpha", attempt_ids: ["tta_1"] }];
const files = [{ last_seq: 1, path: "docs/notes.md", attempt_id: "tta_1", agent_id: "a_ari", agent_name: "Ari", project: "alpha", source_id: "a_ari" }];
const ev = (seq, attempt, agent_id, agent_name, type, data) => ({
  version: 1, room_id: "tt_demo", seq, attempt_id: attempt, agent_id, agent_name, project: "beta", source_seq: seq,
  event: { type, seq, ts: at, activity_id: "", parent_activity_id: "", data }, created_at: at,
});
const activity = [
  ev(1, "tta_5", "a_bea", "Bea", "tool_call", { tool_call_id: "c1", name: "mcp__chuck-messaging__read_think_tank", title: "Read the room", args: {}, status: "completed" }),
  ev(2, "tta_5", "a_bea", "Bea", "tool_call", { tool_call_id: "c2", name: "Bash", title: "Bash", args: { command: "go test ./internal/cache/..." }, status: "completed" }),
  ev(3, "tta_5", "a_bea", "Bea", "tool_result", { tool_call_id: "c2", status: "completed", content: "ok  internal/cache 0.41s" }),
  ev(4, "tta_5", "a_bea", "Bea", "diff", { tool_call_id: "c3", path: "internal/cache/keys.go", old_text: "key := id\n", new_text: "key := fmt.Sprintf(\"%s:v%d\", id, version)\n", patch: "" }),
  ...(live ? [
    ev(5, "tta_3", "a_ari", "Ari", "tool_call", { tool_call_id: "c9", name: "Edit", title: "Edit cache/ttl.go", args: { path: "cache/ttl.go" }, status: "pending" }),
    ev(6, "tta_3", "a_ari", "Ari", "permission_request", { tool_call_id: "c9", name: "Edit", reason: "Edit cache/ttl.go", args: {}, options: [{ option_id: "allow", label: "Allow", kind: "allow_once" }, { option_id: "deny", label: "Deny", kind: "reject_once" }], auto_approved: false, expires_at: "2026-10-06T10:00:00Z" }),
  ] : []),
];
// "project" renders the originating project's room cards before its agents
// (FS-02.R71): concurrent openings, a held room and an ended room with judge.
const roster = (agent_id, name, project, limit, completed, extra = {}) => ({
  agent_id, name, project, role: "participant", state: "active", limit, completed, remaining: limit - completed, exists: true, ...extra,
});
const summary = (room_id, title, extra) => ({
  version: 1, room_id, title, goal: room.goal, origin_project: "alpha", phase: "discussion", control: "running", hold: "",
  end_reason: "", judge_status: "", participants: [], revision: 3, created_at: at, updated_at: at, active_attempts: [],
  roster: [], total_remaining: 0, judge_enabled: false, judge_name: "", ...extra,
});
const attempt = (agent_id, turn) => ({ attempt_id: `tta_${agent_id}`, agent_id, turn, state: "running", failure: "", started_at: at });
const cards = [
  summary("tt_a", "Session cache invalidation", {
    phase: "openings", judge_enabled: true, judge_status: "waiting", total_remaining: 14,
    active_attempts: [attempt("a_ari", "opening"), attempt("a_bea", "opening")],
    roster: [roster("a_ari", "Ari", "alpha", 4, 0), roster("a_bea", "Bea the long-named reviewer of storage engines", "beta", 4, 0),
      roster("a_cyd", "Cyd", "gamma", 3, 0), roster("a_dov", "Dov", "alpha", 3, 0)],
  }),
  summary("tt_b", "Queue retry policy", {
    hold: "Bea's turn failed: provider error. Retry it, or end the discussion.", total_remaining: 3,
    roster: [roster("a_ari", "Ari", "alpha", 3, 2), roster("a_bea", "Bea", "beta", 3, 1), roster("a_cyd", "Cyd", "gamma", 2, 2, { state: "exhausted", remaining: 0, exists: false })],
  }),
  summary("tt_d", "Rollout plan for the scoped token broker across every regional gateway", {
    judge_enabled: true, judge_status: "waiting", total_remaining: 5, active_attempts: [attempt("a_bea", "discussion")],
    roster: [roster("a_ari", "Ari", "alpha", 3, 1), roster("a_bea", "Bea", "beta", 3, 2), roster("a_cyd", "Cyd", "gamma", 2, 0)],
  }),
  summary("tt_e", "Library ending", {
    control: "paused", total_remaining: 4,
    roster: [roster("a_ari", "Ari", "alpha", 2, 0), roster("a_bea", "Bea", "beta", 2, 0), roster("a_cyd", "Cyd", "gamma", 2, 2, { state: "exhausted", remaining: 0 })],
  }),
  summary("tt_c", "Pick a release cadence", {
    phase: "ended", end_reason: "allowance_exhausted", judge_enabled: true, judge_status: "completed", judge_name: "Judge",
    roster: [roster("a_ari", "Ari", "alpha", 2, 2, { state: "exhausted", remaining: 0 }), roster("a_bea", "Bea", "beta", 2, 1, { state: "departed", remaining: 0 })],
  }),
];
const agents = room.members.filter((m) => m.exists).map((m) => ({
  agent_id: m.agent_id, name: m.name, role: "impl", project: m.project, backend: "claude", model: "m", fast: false,
  interface: "chat", created_at: at, running: true, state: m.agent_status || "idle", detail: "", context_pct: 0, updated_at: 0, archived: false,
}));

const server = await createServer({ server: { host: "127.0.0.1", port: 0 }, logLevel: "error" });
await server.listen();
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
const browser = await chromium.launch();
let failed = false;
try {
  for (const skin of ["", "sky-grove", "studio", "boring-night"]) {
    for (const width of (process.env.ROOM_WIDTHS ?? "1024,1440").split(",").map(Number)) {
      const context = await browser.newContext({ viewport: { width, height: interaction ? 720 : 960 } });
      if (interaction) await context.grantPermissions(["clipboard-read", "clipboard-write"]);
      await context.addInitScript((hydrated) => {
        // Stub the controller's event-source fallback within the isolated browser.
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
      }, [...agents.map((data) => ({ agent_id: data.agent_id, data })), { agent_id: "__hydrated__", data: { hydrated: true } }]);
      let creations = 0;
      await context.route((url) => url.pathname.startsWith("/api/"), (route) => {
        const path = new URL(route.request().url()).pathname;
        if (setup && path === "/api/think-tanks" && route.request().method() === "POST") {
          creations++;
          return route.fulfill({ status: 201, json: room });
        }
        if (path === "/api/think-tanks") return route.fulfill({ json: { version: 1, rooms: cards, clipped: false } });
        if (path === "/api/think-tanks/tt_demo") return route.fulfill({ json: room });
        if (path === "/api/think-tanks/tt_demo/files") return route.fulfill({ json: { version: 1, files, sources } });
        if (path === "/api/think-tanks/tt_demo/commands") return route.fulfill({ json: { version: 1, commands: [], sources } });
        if (path.startsWith("/api/think-tanks/tt_demo/sources/")) {
          const content = "# Shared reader\n\nRoom text with `internal/server/a/very/long/path/that/must/wrap/inside/the/room/viewer/handler.go` and a table:\n\n| Column | Value |\n|---|---|\n| alpha | " + "wide-".repeat(30) + " |\n\n```go\nfunc Example() { log.Printf(\"" + "long line ".repeat(20) + "\") }\n```\n";
          return route.fulfill({ json: { agent_id: "a_ari", path: "docs/notes.md", size: content.length, mod_time: at, line_count: content.split("\n").length, content, truncated: false, language: "markdown" } });
        }
        if (path === "/api/think-tanks/tt_demo/entries") return route.fulfill({ json: { version: 1, entries: openings ? entries.filter((e) => e.input_id) : entries, complete: true } });
        if (path === "/api/think-tanks/tt_demo/activity") return route.fulfill({ json: { version: 1, activity: openings ? [] : activity, complete: true } });
        if (path === "/api/projects") return route.fulfill({ json: { alpha: { title: "Alpha", cwd: "/tmp", color: [80, 120, 200] }, beta: { title: "Beta", cwd: "/tmp", color: [60, 160, 120] } } });
        if (path === "/api/follow-ups") return route.fulfill({ json: { collection: { collection_id: "fuc_demo", project: "alpha", title: "Follow-ups" }, items: [], open_counts: {}, open_total: 0 } });
        if (path === "/api/config") return route.fulfill({ json: { appearance_skin: skin, onboarded: true } });
        if (path === "/api/layout") return route.fulfill({ json: { order: [], density: { perRow: 3, gap: 16 } } });
        if (path === "/api/backends") return route.fulfill({ json: { version: 2, backends: {} } });
        if (path === "/api/config-sources") return route.fulfill({ json: [] });
        return route.fulfill({ json: {} });
      });
      const page = await context.newPage();
      page.on("pageerror", (error) => { failed = true; console.error(`page error: ${error.stack}`); });
      const project = state === "project";
      const matrix = state === "matrix";
      // "file" opens a participant's file in the room's shared viewer (FS-03.A71).
      const file = state === "file" ? "?file=docs%2Fnotes.md&source=a_ari" : "";
      await page.goto(origin + (matrix ? "/__visual-matrix" : project || setup ? "/project/alpha" : `/think-tank/tt_demo${file}`));
      if (setup) {
        await checkSetupSearch(page, () => creations);
        console.log(`verified setup search and focus return (${skin || "core"} ${width})`);
        await context.close();
        continue;
      }
      if (file) {
        await page.locator(".file-viewer-rendered").waitFor({ timeout: 15_000 });
        const overflow = await page.evaluate(() => {
          const body = document.querySelector(".file-viewer-body");
          return { body: body.scrollWidth - body.clientWidth, page: document.documentElement.scrollWidth - window.innerWidth };
        });
        if (overflow.body > 0 || overflow.page > 0) {
          failed = true;
          console.error(`room file viewer overflows (${skin || "core"} ${width}): ${JSON.stringify(overflow)}`);
        }
      }
      const ready = matrix ? page.getByRole("heading", { name: "Presentation matrix" }) : project ? page.getByRole("region", { name: "Think Tank rooms" }) : page.getByRole("list", { name: "Discussion" });
      const shown = await ready.waitFor({ timeout: 15_000 }).then(() => true, () => false);
      if (matrix && shown) await page.getByLabel("Fixture appearance").selectOption(skin || "core");
      await page.waitForTimeout(600);
      if (live && shown) {
        const layout = await page.evaluate(() => {
          const room = document.querySelector(".think-tank-workspace").getBoundingClientRect();
          const discussion = document.querySelector(".think-tank-discussion").getBoundingClientRect();
          const composer = document.querySelector(".think-tank-composer").getBoundingClientRect();
          const status = document.querySelector(".think-tank-status").getBoundingClientRect();
          const rail = document.querySelector(".think-tank-side").getBoundingClientRect();
          return { composerBottom: composer.bottom, statusBottom: status.bottom, roomBottom: room.bottom, discussionRight: discussion.right, railLeft: rail.left };
        });
        assert(layout.composerBottom <= layout.roomBottom && layout.statusBottom <= layout.composerBottom);
        assert(layout.discussionRight <= layout.railLeft);
      }
      const out = join(outDir, `room-${state}-${skin || "core"}-${width}.png`);
      if (interaction) await checkInteraction(page, out.slice(0, -4));
      await page.screenshot({ path: out, fullPage: true });
      console.log(`wrote ${out}`);
      if (!shown) {
        failed = true;
        console.error(`room did not render (${skin || "core"} ${width})`);
      }
      await context.close();
    }
  }
} finally {
  await browser.close();
  await server.close();
}
if (failed) process.exitCode = 1;

async function checkInteraction(page, capturePath) {
  const filesButton = page.getByRole("button", { name: "Files 1" });
  await filesButton.click();
  const dialog = page.getByRole("dialog", { name: "Files" });
  const path = dialog.getByText("docs/notes.md", { exact: true });
  const copy = dialog.getByRole("button", { name: "Copy path" });
  await path.click({ button: "right" });
  await copy.waitFor();
  await page.screenshot({ path: `${capturePath}-file-menu.png`, animations: "disabled" });
  await copy.click({ timeout: 3000 });
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), "docs/notes.md");
  await path.click({ button: "right" });
  await page.keyboard.press("Escape");
  await copy.waitFor({ state: "hidden" });
  assert.equal(await dialog.isVisible(), true);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await filesButton.evaluate((button) => button === document.activeElement), true);

  await filesButton.click();
  await dialog.getByRole("button", { name: "docs/notes.md" }).click();
  await page.locator(".file-viewer-rendered").waitFor();
  await page.getByText("Write-through with TTL.", { exact: true }).click({ button: "right" });
  await page.getByRole("button", { name: "Annotate whole entry" }).click();
  const tray = page.getByRole("complementary", { name: "Pending room annotations" });
  await page.getByRole("textbox", { name: "Message the room" }).click({ trial: true });
  const instruction = tray.getByRole("textbox", { name: "Instruction", exact: true });
  await instruction.fill("Compare freshness guarantees.");
  await tray.getByRole("radio", { name: "New agent" }).check();
  await tray.getByRole("button", { name: "Collapse pending annotations" }).press("Enter");
  const expand = tray.getByRole("button", { name: "Expand pending annotations" });
  assert.equal(await expand.evaluate((button) => button === document.activeElement), true);
  assert.equal(await instruction.isVisible(), false);
  for (const name of ["Files 1", "Commands 0", "Pause", "Room actions"]) {
    await page.getByRole("button", { name, exact: true }).click({ trial: true });
  }
  const actions = page.getByRole("button", { name: "Room actions" });
  await actions.press("Enter");
  await page.getByRole("button", { name: "End discussion" }).press("Enter");
  const end = page.getByRole("dialog", { name: "End this discussion?" });
  await end.getByRole("button", { name: "Cancel" }).press("Escape");
  await end.waitFor({ state: "hidden" });
  await page.locator(".think-tank-action-menu > button:focus").waitFor();
  await page.screenshot({ path: `${capturePath}-tray-collapsed.png` });
  await checkConstrainedDraft(page, capturePath);
  await expand.press("Enter");
  assert.equal(await instruction.inputValue(), "Compare freshness guarantees.");
  assert.equal(await tray.getByRole("radio", { name: "New agent" }).isChecked(), true);
}

async function checkConstrainedDraft(page, capturePath) {
  const draft = page.getByRole("textbox", { name: "Message the room" });
  const discussion = page.locator(".think-tank-discussion");
  const send = page.getByRole("button", { name: "Send to room" });
  const text = Array.from({ length: 18 }, (_, i) => `Draft line ${i + 1}`).join("\n");
  await draft.fill(text);
  const layout = await discussion.evaluate((element) => {
    const draft = element.querySelector("#think-tank-message");
    const send = element.querySelector("button[aria-label='Send to room']");
    return {
      discussionBottom: element.getBoundingClientRect().bottom,
      sendBottom: send.getBoundingClientRect().bottom,
      draftScrolls: draft.scrollHeight > draft.clientHeight,
    };
  });
  assert(layout.sendBottom <= layout.discussionBottom, JSON.stringify(layout));
  assert(layout.draftScrolls, "the long draft must scroll within its field");
  const scrolls = await page.evaluate(() => {
    const history = document.querySelector(".think-tank-discussion > .think-tank-entries");
    const rail = document.querySelector(".think-tank-side");
    const historyTop = history.scrollTop;
    const railTop = rail.scrollTop;
    history.scrollTop = 0;
    rail.scrollTop = rail.scrollHeight;
    const railEnd = rail.scrollTop;
    const historyStayed = history.scrollTop === 0;
    history.scrollTop = history.scrollHeight;
    const independent = railEnd > 0 && historyStayed && history.scrollTop > 0 && rail.scrollTop === railEnd;
    history.scrollTop = historyTop;
    rail.scrollTop = railTop;
    return independent;
  });
  assert(scrolls, "history and participants must scroll independently");
  await send.click({ trial: true, timeout: 3000 });
  await page.locator(".think-tank-goal > summary").click({ trial: true, timeout: 3000 });
  for (const name of ["Approve", "Deny"]) {
    await page.getByRole("button", { name, exact: true }).click({ trial: true, timeout: 3000 });
  }
  assert.equal(await draft.inputValue(), text);
  await page.screenshot({ path: `${capturePath}-reader-long-draft.png` });
  await draft.clear();
}

async function checkSetupSearch(page, creations) {
  await page.getByRole("button", { name: "Think Tank", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "New Think Tank" });
  await dialog.getByLabel("Title").fill("Cache strategy");
  await dialog.getByLabel("Goal", { exact: true }).fill("Compare invalidation strategies.");
  const picker = dialog.getByRole("combobox", { name: "Existing agent" });
  await picker.selectOption("a_ari");
  await dialog.getByRole("button", { name: "Add", exact: true }).click();
  await dialog.getByRole("checkbox", { name: "Include other projects" }).check();
  await picker.selectOption("a_bea");
  await dialog.getByRole("button", { name: "Add", exact: true }).click();
  await checkSetupEditFocus(page, dialog);
  const search = dialog.getByRole("searchbox", { name: "Search existing chats" });
  await search.fill("unknown");
  await picker.getByRole("option", { name: "No matching chats" }).waitFor({ state: "attached" });
  // Observe native implicit submission synchronously, even before its fetch.
  await dialog.locator("form").evaluate((form) => {
    form.addEventListener("submit", () => { form.dataset.submitted = "true"; });
  });
  await search.press("Enter");
  assert.equal(await dialog.locator("form").getAttribute("data-submitted"), null);
  assert.equal(creations(), 0);
  const created = page.waitForResponse((response) =>
    new URL(response.url()).pathname === "/api/think-tanks" && response.request().method() === "POST");
  await dialog.getByRole("button", { name: "Start Think Tank" }).press("Enter");
  assert.equal((await created).status(), 201);
  await page.waitForURL("**/think-tank/tt_demo");
  assert.equal(creations(), 1);
}

async function checkSetupEditFocus(page, setup) {
  const pencil = setup.getByRole("button", { name: "Edit Ari", exact: true });
  // Keep the outgoing setup dialog at its exit boundary while the editor closes.
  // This controls the race independently of browser or CI scheduling.
  const paused = await page.addStyleTag({
    content: '.think-tank-setup[data-state="closed"] { animation-play-state: paused !important; }',
  });
  for (const [action, instructions, retained] of [
    ["Apply participant settings", "Check failover.", ""],
    ["Cancel", "Discard this change.", "Check failover."],
    ["Cancel", "Check failover.", "Check failover."],
  ]) {
    await pencil.press("Enter");
    const editor = page.getByRole("dialog", { name: "Edit Ari", exact: true });
    const input = editor.getByRole("textbox", { name: "Instructions for Ari" });
    assert.equal(await input.inputValue(), retained);
    await input.fill(instructions);
    await editor.getByRole("button", { name: action, exact: true }).press("Enter");
    await setup.waitFor();
    await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "Edit Ari", undefined, { timeout: 2000 });
  }
  const add = setup.getByRole("button", { name: "New agent…" });
  await add.press("Enter");
  const launch = page.getByRole("dialog", { name: "New participant", exact: true });
  await launch.getByRole("button", { name: "Cancel", exact: true }).press("Enter");
  await setup.waitFor();
  await page.waitForFunction(() => document.activeElement?.id === "think-tank-edit-add", undefined, { timeout: 2000 });
  await paused.evaluate((element) => element.remove());
}
