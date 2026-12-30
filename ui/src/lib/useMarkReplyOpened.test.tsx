import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, renderHook } from "@testing-library/react";
import { useMarkReplyOpened } from "./useMarkReplyOpened";

let visibility: DocumentVisibilityState = "visible";
const fetched = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));

beforeEach(() => {
  visibility = "visible";
  fetched.mockClear();
  vi.stubGlobal("fetch", fetched);
  vi.spyOn(document, "visibilityState", "get").mockImplementation(() => visibility);
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); });

const bodies = () => (fetched.mock.calls as unknown as [string, RequestInit][]).map(([url, init]) => [url, init.body]);

// FS-02.A74 — a visible chat reports each reply once; a hidden one waits to be shown.
it("reports a reply only while its chat is visible", () => {
  const { rerender, unmount } = renderHook(({ at }) => useMarkReplyOpened({ agent_id: "a 1", new_reply_at: at }), { initialProps: { at: undefined as number | undefined } });
  expect(fetched).not.toHaveBeenCalled();
  rerender({ at: 10 });
  rerender({ at: 10 });
  expect(bodies()).toEqual([["/api/sessions/a%201/opened", '{"replied_at":10}']]);
  visibility = "hidden";
  rerender({ at: 20 });
  expect(fetched).toHaveBeenCalledTimes(1);
  visibility = "visible";
  document.dispatchEvent(new Event("visibilitychange"));
  expect(bodies()[1][1]).toBe('{"replied_at":20}');
  unmount();
  document.dispatchEvent(new Event("visibilitychange"));
  expect(fetched).toHaveBeenCalledTimes(2);
});
