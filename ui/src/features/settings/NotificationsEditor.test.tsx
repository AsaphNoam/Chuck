import React from "react";
import { describe, it, expect, beforeAll, afterAll, afterEach } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { NotificationsEditor } from "./NotificationsEditor";

let lastPut: unknown;

const configDoc = {
  version: 1,
  port: 4317,
  default_project: "my-app",
  default_role: "implementer",
  skip_permissions: false,
  onboarding_complete: true,
  notifications: {
    desktop_enabled: true,
    muted: { done: false, waiting_input: false, permission_required: false, budget_exceeded: false },
  },
  onboarding: { satisfied: true, steps: { backend: { done: true }, project: { done: true }, role: { done: true } } },
};

const server = setupServer(
  http.get("/api/config", () => HttpResponse.json(configDoc)),
  http.put("/api/config", async ({ request }) => {
    lastPut = await request.json();
    return HttpResponse.json({ ...configDoc, ...(lastPut as object) });
  }),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  lastPut = undefined;
  server.resetHandlers();
});
afterAll(() => server.close());

function renderWithQuery(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

describe("NotificationsEditor", () => {
  it("persists a per-type mute toggle", async () => {
    renderWithQuery(<NotificationsEditor />);
    const done = await screen.findByLabelText("Done");
    fireEvent.click(done);

    await waitFor(() =>
      expect(lastPut).toEqual({
        notifications: { muted: { done: true } },
      }),
    );
  });

  it("withholds controls on a failed read and restores saved values on Retry", async () => {
    server.use(http.get("/api/config", () => new HttpResponse(null, { status: 503 })));
    renderWithQuery(<NotificationsEditor />);
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load notifications");
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(lastPut).toBeUndefined();
    server.use(http.get("/api/config", () => HttpResponse.json({
      ...configDoc, notifications: { desktop_enabled: false, muted: { done: true } },
    })));
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByLabelText("Desktop notifications")).not.toBeChecked();
    expect(screen.getByLabelText("Done")).not.toBeChecked();
  });

  it("saves different toggles while the first response is delayed", async () => {
    let saved = { ...configDoc.notifications, muted: { ...configDoc.notifications.muted, done: true, permission_required: true } };
    let releaseFirst!: () => void;
    const delay = new Promise<void>((resolve) => { releaseFirst = resolve; });
    const writes: unknown[] = [];
    server.use(
      http.get("/api/config", () => HttpResponse.json({ ...configDoc, notifications: saved })),
      http.put("/api/config", async ({ request }) => {
        const body = await request.json() as { notifications: { desktop_enabled?: boolean; muted?: Partial<typeof saved.muted> } };
        writes.push(body);
        saved = { ...saved, ...body.notifications, muted: { ...saved.muted, ...body.notifications.muted } };
        const snapshot = saved;
        if (writes.length === 1) await delay;
        return HttpResponse.json({ ...configDoc, notifications: snapshot });
      }),
    );
    renderWithQuery(<NotificationsEditor />);
    fireEvent.click(await screen.findByLabelText("Done"));
    try {
      await waitFor(() => expect(writes).toHaveLength(1));
      fireEvent.click(screen.getByLabelText("Permission"));
      await waitFor(() => expect(screen.getByLabelText("Permission")).toBeChecked());
      expect(writes).toEqual([
        { notifications: { muted: { done: false } } },
        { notifications: { muted: { permission_required: false } } },
      ]);
    } finally {
      releaseFirst();
    }
    await waitFor(() => expect(screen.getByLabelText("Done")).toBeEnabled());
    expect(screen.getByLabelText("Done")).toBeChecked();
    expect(screen.getByLabelText("Permission")).toBeChecked();
  });
});
