// FS-03.A65. Run with node against a loopback Vite server.
import assert from "node:assert/strict";
import { chromium } from "playwright";

const base = process.env.DRAFT_TEST_URL ?? "http://127.0.0.1:5173";
const pageURL = new URL("/__attachment_test__", base).href;
const browser = await chromium.launch();
try {
  const context = await browser.newContext();
  await context.route(pageURL, (route) => route.fulfill({ contentType: "text/html", body: "<!doctype html>" }));
  const sender = await context.newPage(), editor = await context.newPage();
  await Promise.all([sender.goto(pageURL), editor.goto(pageURL)]);

  for (const scenario of ["already-saved", "save-after-cleanup", "last-file", "overlapping-save"]) {
    await sender.evaluate(async (agentId) => {
      const drafts = await import("/src/components/chat/attachments.ts");
      const { files } = drafts.addFiles([], [new File(["sent bytes"], "sent.txt")]);
      drafts.touchAttachmentDraft(agentId, files);
      await drafts.persistAttachments(agentId, files);
      await drafts.persistPendingAttachmentSend(agentId, {
        requestId: agentId, draftRequestId: drafts.chatDraftRequestId(agentId),
        text: "", files, steer: false, revision: 0,
      });
    }, scenario);

    if (scenario !== "last-file") {
      await editor.evaluate(async ({ agentId, save }) => {
        const drafts = await import("/src/components/chat/attachments.ts");
        const existing = await drafts.restoreAttachments(agentId);
        const { files } = drafts.addFiles(save ? existing : [], [new File(["newer bytes"], "newer.txt")]);
        drafts.touchAttachmentDraft(agentId, files);
        if (save) await drafts.persistAttachments(agentId, files);
        else window.saveNewerAttachment = () => drafts.persistAttachments(agentId, files);
      }, { agentId: scenario, save: scenario === "already-saved" });
    }

    if (scenario === "last-file") await sender.reload();
    const overlapping = scenario === "overlapping-save";
    const projectionReady = overlapping && sender.waitForEvent("console", {
      predicate: (message) => message.text() === "Attachment index read is paused",
      timeout: 10000,
    });
    const settlement = sender.evaluate(async ({ agentId, overlapping }) => {
      if (agentId === "last-file") {
        const recovery = await import("/src/lib/heldMessage.ts");
        await recovery.settleRecoveryLocally(agentId, agentId);
        return;
      }
      const drafts = await import("/src/components/chat/attachments.ts");
      const pending = await drafts.restorePendingAttachmentSend(agentId);
      if (overlapping) {
        const get = IDBObjectStore.prototype.get;
        let reads = 0;
        let released = false;
        IDBObjectStore.prototype.get = function (key) {
          const request = get.call(this, key);
          // Cleanup reads once to remove accepted files, then reads to project the index.
          if (key === agentId && ++reads === 2) {
            Object.defineProperty(request, "onsuccess", {
              set: (project) => request.addEventListener("success", (event) => {
                console.log("Attachment index read is paused");
                window.releaseAttachmentProjection = () => { released = true; };
                // Keep the transaction active until the other tab queues its put.
                const keepActive = () => {
                  if (released) project.call(request, event);
                  else get.call(this, key).onsuccess = keepActive;
                };
                keepActive();
              }),
            });
          }
          return request;
        };
      }
      const remaining = await drafts.removeAcceptedAttachments(agentId, pending.files.map(({ id }) => id));
      if (remaining.some(({ id }) => id === pending.files[0].id)) throw new Error("Sender still offers the accepted file");
      await drafts.clearPendingAttachmentSend(agentId, pending.requestId);
    }, { agentId: scenario, overlapping });
    if (overlapping) {
      await projectionReady;
      const putQueued = editor.waitForEvent("console", {
        predicate: (message) => message.text() === "Newer attachment write is queued",
        timeout: 10000,
      });
      const save = editor.evaluate(() => {
        const put = IDBObjectStore.prototype.put;
        IDBObjectStore.prototype.put = function (...args) {
          const request = put.apply(this, args);
          console.log("Newer attachment write is queued");
          return request;
        };
        return window.saveNewerAttachment();
      });
      await putQueued;
      await sender.evaluate(() => window.releaseAttachmentProjection());
      await save;
    }
    await settlement;
    if (scenario === "save-after-cleanup") await editor.evaluate(() => window.saveNewerAttachment());

    const fresh = await context.newPage();
    await fresh.goto(pageURL);
    const reopened = await fresh.evaluate(async (agentId) => {
      const drafts = await import("/src/components/chat/attachments.ts");
      const indexed = drafts.hasPersistedAttachmentDraft(agentId);
      const files = await drafts.restoreAttachments(agentId);
      return {
        indexed,
        files: await Promise.all(files.map(async ({ name, blob }) => [name, await blob.text()])),
        pending: await drafts.restorePendingAttachmentSend(agentId),
      };
    }, scenario);
    await fresh.close();
    const retained = scenario !== "last-file";
    assert.deepEqual(reopened, {
      indexed: retained,
      files: retained ? [["newer.txt", "newer bytes"]] : [],
      pending: null,
    }, scenario);
  }
  console.log("PASS: delayed attachment acceptance preserves newer saved bytes and their index flag, and clears the final sent file and receipt.");
} finally {
  await browser.close();
}
