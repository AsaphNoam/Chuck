// Run from ui with node scripts/async-question-consent-render.mjs.
import assert from "node:assert/strict";
import { chromium } from "playwright";
import { createServer } from "vite";

const fixturePath = "/__async-question-consent";
const modulePath = fixturePath + ".js";
const fixture = {
  name: "async-question-consent-fixture",
  configureServer(server) {
    server.middlewares.use(async (request, response, next) => {
      if (request.url !== fixturePath) return next();
      response.setHeader("Content-Type", "text/html");
      response.end(await server.transformIndexHtml(fixturePath, `<!doctype html>
        <html><head><meta name="viewport" content="width=device-width, initial-scale=1"></head>
        <body><main id="root" class="phone-agent"></main><script type="module" src="${modulePath}"></script></body></html>`));
    });
  },
  resolveId(id) {
    if (id === modulePath) return process.cwd() + modulePath;
  },
  load(id) {
    if (id !== process.cwd() + modulePath) return;
    return `
      import { createElement, useState } from "react";
      import { createRoot } from "react-dom/client";
      import { QuestionCard } from "/src/components/chat/renderers/QuestionCard.tsx";
      import "/src/styles/remote.css";
      function Fixture() {
        const [mode, setMode] = useState("steer");
        window.finishQuestionTurn = () => setMode("follow_up");
        return createElement("section", { className: "phone-card phone-decision phone-question" },
          createElement(QuestionCard, {
            agentId: "a_consent", live: ["q_consent"], disabled: false,
            event: {
              kind: "question_request", question_id: "q_consent", message: "Search preferences",
              delivery: "async", answer_mode: mode,
              fields: [{ key: "scope", kind: "text", title: "Which files?" }],
            },
            onConflict() {}, onResolved() {},
          }));
      }
      createRoot(document.getElementById("root")).render(createElement(Fixture));
    `;
  },
};

const vite = await createServer({ plugins: [fixture], server: { host: "127.0.0.1", port: 0 } });
let browser;
try {
  await vite.listen();
  const url = new URL(fixturePath, vite.resolvedUrls.local[0]);
  browser = await chromium.launch(process.env.CHROME_CHANNEL ? { channel: process.env.CHROME_CHANNEL } : {});
  for (const width of [390, 430, 768]) {
    const context = await browser.newContext({ viewport: { width, height: 844 }, isMobile: true, hasTouch: true });
    try {
      const submissions = [];
      await context.route("**/api/sessions/a_consent/question", (route) => {
        submissions.push(route.request().postDataJSON());
        return route.fulfill({ json: { question_id: "q_consent", outcome: "answered" } });
      });
      const page = await context.newPage();
      page.setDefaultTimeout(8_000);
      page.on("pageerror", (error) => console.error(error));
      const touch = await context.newCDPSession(page);
      await page.goto(url.href);
      const draft = page.getByRole("textbox", { name: "Which files?" });
      await draft.fill("docs");
      const active = page.getByRole("button", { name: "Send answer" });
      const idle = page.getByRole("button", { name: "Answer and start follow-up" });
      const { x, y, width: buttonWidth } = await active.boundingBox();
      const point = { x: x + buttonWidth / 2, y: y + 4 };

      await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [point] });
      await page.evaluate(() => window.finishQuestionTurn());
      await idle.waitFor();
      assert.equal(await idle.evaluate((button, { x, y }) => button.contains(document.elementFromPoint(x, y)), point),
        true, `${width}px must exercise overlapping buttons`);
      await touch.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
      assert.equal(await idle.isEnabled(), true, `${width}px released touch must leave the follow-up available`);
      assert.equal(await draft.inputValue(), "docs");
      assert.deepEqual(submissions, [], `${width}px must require a new activation`);

      await idle.tap();
      await page.getByText("Answered", { exact: true }).waitFor();
      assert.deepEqual(submissions, [{
        question_id: "q_consent", action: "answer", answers: { scope: "docs" }, answer_mode: "follow_up",
      }]);
      console.log(`PASS ${width}px overlapping touch, retained draft, and fresh follow-up tap`);
    } finally {
      await context.close();
    }
  }
} finally {
  await browser?.close();
  await vite.close();
}
