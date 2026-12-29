// Run from ui with node scripts/resolved-question-render.mjs [screenshot.png].
import assert from "node:assert/strict";
import { chromium } from "playwright";
import { createServer } from "vite";

const fixturePath = "/__resolved-question";
const modulePath = fixturePath + ".js";
const title = "How should the next release handle the physical Android keyboard check and the desktop, SSH, and signed-in provider checks that are still open?";
const answer = "Keep the outstanding checks open and renew the waivers for this release only.";
const token = "verification".repeat(12);
const expected = [[title, answer], ["Reference", token], ["Secret", "Hidden"]];

const fixture = {
  name: "resolved-question-fixture",
  configureServer(server) {
    server.middlewares.use(async (request, response, next) => {
      const { pathname, searchParams } = new URL(request.url, "http://localhost");
      if (pathname !== fixturePath) return next();
      const desktop = searchParams.has("desktop");
      const stylesheet = desktop ? "index" : "remote";
      const shell = desktop
        ? '<main class="transcript-wrap" style="width: 350px"><div class="transcript-view" id="root"></div></main>'
        : '<main class="phone-app" style="padding: 20px"><div class="phone-transcript" id="root"></div></main>';
      response.setHeader("Content-Type", "text/html");
      response.end(await server.transformIndexHtml(fixturePath, `<!doctype html>
        <html><head><meta name="viewport" content="width=device-width, initial-scale=1">
        <link rel="stylesheet" href="/src/styles/${stylesheet}.css"></head>
        <body>${shell}<script type="module" src="${modulePath}"></script></body></html>`));
    });
  },
  resolveId(id) {
    if (id === modulePath) return process.cwd() + modulePath;
  },
  load(id) {
    if (id !== process.cwd() + modulePath) return;
    return `
      import { createElement } from "react";
      import { createRoot } from "react-dom/client";
      import { EventRow } from "/src/remote/ConversationRows.tsx";
      import { QuestionCard } from "/src/components/chat/renderers/QuestionCard.tsx";

      const event = {
        kind: "question_request", question_id: "q_layout", resolved: "answered",
        message: "Release verification",
        fields: [
          { key: "waiver", kind: "text", title: ${JSON.stringify(title)} },
          { key: "reference", kind: "text", title: "Reference" },
          { key: "secret", kind: "text", title: "Secret", secret: true },
        ],
        answers: { waiver: ${JSON.stringify(answer)}, reference: ${JSON.stringify(token)}, secret: { hidden: true } },
      };
      const desktop = new URLSearchParams(location.search).has("desktop");
      createRoot(document.getElementById("root")).render(
        createElement(desktop ? QuestionCard : EventRow, { agentId: "a_layout", event }),
      );
    `;
  },
};

const vite = await createServer({ plugins: [fixture], server: { host: "127.0.0.1", port: 0 } });
let browser;
try {
  await vite.listen();
  browser = await chromium.launch();
  const page = await browser.newPage();
  for (const width of [360, 390, 430, 1024]) {
    const url = new URL(fixturePath, vite.resolvedUrls.local[0]);
    if (width === 1024) url.searchParams.set("desktop", "");
    await page.setViewportSize({ width, height: 800 });
    await page.goto(url.href);
    const card = page.locator(".question-card");
    await card.getByText("Answered", { exact: true }).waitFor();
    const geometry = await card.locator("dl").evaluate((list) => ({
      width: list.clientWidth,
      fits: list.scrollWidth <= list.clientWidth,
      rows: Array.from(list.children, (group) => {
        const [label, value] = group.children;
        return {
          text: [label.textContent, value.textContent],
          width: value.clientWidth,
          fits: label.scrollWidth <= label.clientWidth && value.scrollWidth <= value.clientWidth,
        };
      }),
    }));
    assert.deepEqual(geometry.rows.map(({ text }) => text), expected);
    for (const row of geometry.rows) {
      assert.ok(row.width >= geometry.width / 2 && row.width > 0,
        `${width}px: expected readable answer width, got ${row.width}px of ${geometry.width}px`);
      assert.ok(row.fits, `${width}px: field text must wrap within its column`);
    }
    assert.ok(geometry.fits, `${width}px: all fields must fit the answer list`);
    if (width === 390 && process.argv[2]) await card.screenshot({ path: process.argv[2] });
    console.log(`PASS ${width}px: ${geometry.rows[0].width}px reserved for each answer`);
  }
} finally {
  await browser?.close();
  await vite.close();
}
