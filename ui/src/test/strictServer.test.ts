import { HttpResponse, http } from "msw";
import { expect, it } from "vitest";
import { strictServer } from "./strictServer";

const server = strictServer();

it("fails a test that calls a route with no handler", async () => {
  await expect(fetch("http://localhost/api/missing")).rejects.toThrow();
  expect(server.assertNoUnexpectedRequests).toThrow("GET /api/missing");
});

it("fails a test whose extra request was rejected and caught", async () => {
  server.use(http.post("http://localhost/api/send", () => HttpResponse.json({}), { once: true }));
  await fetch("http://localhost/api/send", { method: "POST" });
  await fetch("http://localhost/api/send", { method: "POST" }).catch(() => undefined);
  expect(server.assertNoUnexpectedRequests).toThrow("POST /api/send");
});
