import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import { expect } from "vitest";

export function strictRequestServer(...handlers: Parameters<typeof setupServer>) {
  const unexpected: string[] = [];
  const server = setupServer(...handlers, http.all("*", ({ request }) => {
    unexpected.push(`${request.method} ${request.url}`);
    return HttpResponse.error();
  }));
  return {
    server,
    listen() {
      server.listen({ onUnhandledRequest: "error" });
    },
    reset() {
      server.resetHandlers();
      expect(unexpected.splice(0)).toEqual([]);
    },
  };
}
