import React from "react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import { PhoneSettings } from "./PhoneSettings";
import { useConnection } from "./connection";

let notifications = "off";
const calls: string[] = [];
const server = setupServer(
  http.get("/api/config", () => HttpResponse.json({ appearance_skin: "" })),
  http.get("/api/remote/self", () => HttpResponse.json({ id: "d1", name: "Pixel", notifications, vapid_public_key: "BAAA" })),
  http.put("/api/remote/self/push", async ({ request }) => {
    calls.push(`put ${await request.text()}`);
    notifications = "on";
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete("/api/remote/self", () => {
    calls.push("unpair");
    return new HttpResponse(null, { status: 204 });
  }),
);

const subscription = { toJSON: () => ({ endpoint: "https://fcm.googleapis.com/fcm/send/x", keys: { p256dh: "k", auth: "a" } }), unsubscribe: vi.fn() };

beforeAll(() => {
  server.listen({ onUnhandledRequest: "error" });
  Object.assign(window, { PushManager: class {} });
  Object.assign(window, { Notification: { permission: "default", requestPermission: vi.fn(async () => "granted") } });
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: {
      ready: Promise.resolve({ pushManager: { getSubscription: async () => null, subscribe: vi.fn(async () => subscription) } }),
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    },
  });
});
beforeEach(() => {
  notifications = "off";
  calls.length = 0;
  useConnection.setState({ link: "connected" });
});
afterEach(() => {
  cleanup();
  server.resetHandlers();
});
afterAll(() => server.close());

function renderSettings() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <PhoneSettings />
    </QueryClientProvider>,
  );
}

describe("PhoneSettings", () => {
  it.each(["sky-grove", "studio", "core"])("saves the shared theme %s", async (choice) => {
    let skin = "studio";
    const bodies: unknown[] = [];
    server.use(
      http.get("/api/config", () => HttpResponse.json({ appearance_skin: skin })),
      http.put("/api/config", async ({ request }) => {
        const body = await request.json() as { appearance_skin: string };
        bodies.push(body);
        skin = body.appearance_skin;
        return HttpResponse.json({ appearance_skin: skin });
      }),
    );
    renderSettings();
    const select = await screen.findByRole("combobox", { name: "Theme" });
    await waitFor(() => expect(select).toBeEnabled());
    fireEvent.change(select, { target: { value: choice } });
    await waitFor(() => expect(bodies).toEqual([{ appearance_skin: choice === "core" ? "" : choice }]));
    await waitFor(() => expect(select).toHaveValue(choice));
  });

  it("reports a refused theme save and retains the previous choice", async () => {
    server.use(http.put("/api/config", () => HttpResponse.json({ error: { code: "refused", message: "Theme save refused" } }, { status: 409 })));
    renderSettings();
    const select = await screen.findByRole("combobox", { name: "Theme" });
    await waitFor(() => expect(select).toBeEnabled());
    fireEvent.change(select, { target: { value: "studio" } });
    expect(await screen.findByRole("alert")).toHaveTextContent("Theme save refused");
    expect(select).toHaveValue("core");
  });

  it("disables theme selection while offline", async () => {
    useConnection.setState({ link: "unreachable" });
    renderSettings();
    expect(await screen.findByRole("combobox", { name: "Theme" })).toBeDisabled();
  });

  it("subscribes this phone to attention notifications", async () => {
    renderSettings();
    fireEvent.click(await screen.findByRole("button", { name: "Turn notifications on" }));
    await waitFor(() => expect(calls).toContain('put {"endpoint":"https://fcm.googleapis.com/fcm/send/x","keys":{"p256dh":"k","auth":"a"}}'));
    expect(await screen.findByRole("button", { name: "Turn notifications off" })).toBeInTheDocument();
  });

  it("offers to turn lapsed notifications back on", async () => {
    notifications = "expired";
    renderSettings();
    expect(await screen.findByRole("button", { name: "Turn notifications back on" })).toHaveClass("ad-button-primary");
  });

  it("uses the primary construction for confirming phone settings", async () => {
    renderSettings();
    fireEvent.click(await screen.findByRole("button", { name: "Turn notifications on" }));
    expect(await screen.findByRole("button", { name: "Turn notifications off" })).not.toHaveClass("ad-button-primary");
    fireEvent.click(screen.getByRole("group").querySelector("summary")!);
    fireEvent.change(screen.getByRole("textbox", { name: "Name for this phone" }), { target: { value: "Pixel 2" } });
    const save = await screen.findByRole("button", { name: "Save name" });
    expect(save).toHaveClass("ad-button-primary");
  });

  it("unpairs itself", async () => {
    renderSettings();
    fireEvent.click(await screen.findByRole("button", { name: "Unpair this phone" }));
    expect(await screen.findByRole("dialog", { name: "Unpair this phone?" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Unpair phone" }));
    await waitFor(() => expect(useConnection.getState().link).toBe("unpaired"));
    expect(calls).toContain("unpair");
  });

  // FS-10.R32: the phone describes the host it is paired with.
  it("never calls an Ubuntu host a Mac", async () => {
    document.documentElement.dataset.hostOs = "linux";
    useConnection.setState({ link: "unreachable" });
    renderSettings();
    expect(await screen.findByText("Paired with your computer")).toBeInTheDocument();
    expect(screen.getAllByText("Computer unreachable").length).toBeGreaterThan(0);
    expect(document.body).not.toHaveTextContent(/\bMac\b/);
  });

  it("keeps unpairing unavailable while the Mac is unreachable", async () => {
    useConnection.setState({ link: "unreachable" });
    renderSettings();
    expect(await screen.findByRole("button", { name: "Unpair this phone" })).toBeDisabled();
  });
});
