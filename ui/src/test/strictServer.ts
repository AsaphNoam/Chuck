import { cleanup } from "@testing-library/react";
import type { RequestHandler } from "msw";
import { setupServer } from "msw/node";
import { afterAll, afterEach, beforeAll } from "vitest";

/** An MSW server for one test file that blocks every request without a handler
 * and fails the test that made it. MSW alone only rejects the request, so code
 * that catches the failure would hide it. */
export function strictServer(...handlers: RequestHandler[]) {
  const server = setupServer(...handlers);
  const unexpected: string[] = [];
  const assertNoUnexpectedRequests = () => {
    const seen = unexpected.splice(0);
    if (seen.length) throw new Error(`Unexpected requests: ${seen.join(", ")}`);
  };
  beforeAll(() => server.listen({
    onUnhandledRequest(request, print) {
      unexpected.push(`${request.method} ${new URL(request.url).pathname}`);
      print.error();
    },
  }));
  afterEach(() => {
    cleanup();
    server.resetHandlers();
    assertNoUnexpectedRequests();
  });
  afterAll(() => server.close());
  return Object.assign(server, { assertNoUnexpectedRequests });
}
