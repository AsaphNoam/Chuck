import React from "react";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SubscriptionQuota } from "../../api/types";
import { SubscriptionQuotaDisclosure } from "./SubscriptionQuotaDisclosure";

const complete: SubscriptionQuota = {
  provider: "claude",
  availability: "complete",
  checked_at: "2026-11-12T10:00:00Z",
  windows: {
    five_hour: { used_percent: 42.5, reset_at: "2026-11-12T16:00:00Z", observed_at: "2026-11-12T10:00:00Z" },
    weekly: { used_percent: 7, reset_at: "2026-11-15T09:30:00Z", observed_at: "2026-11-12T10:00:00Z" },
  },
};

describe("SubscriptionQuotaDisclosure rows, phone (FS-09.A49/A52)", () => {
  afterEach(cleanup);
  it("renders nothing for a backend without a subscription view", () => {
    const { container } = render(<SubscriptionQuotaDisclosure />);
    expect(container).toBeEmptyDOMElement();
  });

  it("opens from its native summary without any request and shows both windows with labelled meters", () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    render(<SubscriptionQuotaDisclosure value={complete} variant="rows" />);
    const summary = screen.getByText("Subscription quota");
    fireEvent.click(summary);
    expect(summary.closest("details")).toHaveAttribute("open");
    expect(screen.getByText("Claude subscription")).toBeVisible();
    expect(screen.getByRole("meter", { name: "5-hour 58% left" })).toHaveAttribute("value", "57.5");
    expect(screen.getByText("58% left")).toBeVisible();
    expect(screen.getByRole("meter", { name: "Weekly 93% left" })).toBeInTheDocument();
    expect(screen.getAllByText(/^Resets /)).toHaveLength(2);
    expect(screen.getByText(/^Last checked /)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /refresh/i })).toBeNull();
    expect(fetchSpy).not.toHaveBeenCalled();
    fetchSpy.mockRestore();
  });

  it("keeps an unknown window as text rather than an empty meter", () => {
    render(<SubscriptionQuotaDisclosure value={{
      ...complete, availability: "partial",
      windows: { five_hour: complete.windows.five_hour, weekly: { observed_at: "2026-11-12T10:00:00Z" } },
    }} variant="rows" />);
    expect(screen.getAllByRole("meter", { hidden: true })).toHaveLength(1);
    expect(screen.getByText("Unknown")).toBeInTheDocument();
    expect(screen.getByText("Reset time unknown")).toBeInTheDocument();
  });

  it("omits the 5-hour row for a weekly-only subscription", () => {
    render(<SubscriptionQuotaDisclosure value={{
      ...complete, availability: "partial",
      windows: { five_hour: { observed_at: "2026-11-12T10:00:00Z" }, weekly: complete.windows.weekly },
    }} variant="rows" />);
    expect(screen.queryByText("5-hour")).toBeNull();
    expect(screen.queryByText("Unknown")).toBeNull();
    expect(screen.queryByText("Reset time unknown")).toBeNull();
    expect(screen.getByRole("meter", { name: "Weekly 93% left", hidden: true })).toBeInTheDocument();
  });

  it("shows a known 5-hour share without an unknown reset line", () => {
    render(<SubscriptionQuotaDisclosure value={{
      ...complete, windows: { five_hour: { used_percent: 0, observed_at: "2026-11-12T10:00:00Z" }, weekly: complete.windows.weekly },
    }} variant="rows" />);
    expect(screen.getByRole("meter", { name: "5-hour 100% left", hidden: true })).toBeInTheDocument();
    expect(screen.queryByText("Reset time unknown")).toBeNull();
    expect(screen.getAllByText(/^Resets /)).toHaveLength(1);
  });

  it("marks retained values stale after a failed read", () => {
    render(<SubscriptionQuotaDisclosure value={{ ...complete, reason_code: "read_failed" }} variant="rows" />);
    expect(screen.getByText("The last check failed; showing earlier values.")).toBeInTheDocument();
    expect(screen.getAllByRole("meter", { hidden: true })).toHaveLength(2);
  });

  it("labels a group and real zero count without inventing a percentage", () => {
    render(<SubscriptionQuotaDisclosure value={{
      provider: "antigravity", availability: "partial", scope_id: "fixture",
      model_group: { id: "flash", label: "Gemini Flash" }, checked_at: complete.checked_at,
      windows: { five_hour: { remaining_count: 0, observed_at: complete.checked_at }, weekly: {} },
    }} variant="rows" />);
    fireEvent.click(screen.getByText("Subscription quota"));
    expect(screen.getByText("Gemini Flash")).toBeVisible();
    expect(screen.getByText("0 remaining (count only)")).toBeVisible();
    expect(screen.getByText("Reset time unknown")).toBeVisible();
    expect(screen.queryByRole("meter")).toBeNull();
  });

  it.each([
    [{ reason_code: "no_subscription" as const, checked_at: "2026-11-12T10:00:00Z" }, "This sign-in has no subscription quota."],
    [{ reason_code: "unsupported_adapter" as const, checked_at: undefined }, "This adapter version cannot read subscription quota."],
    [{ reason_code: undefined, checked_at: undefined }, "Not checked yet. It updates after this backend's next turn."],
    // A failed first read has no earlier values to show.
    [{ reason_code: "read_failed" as const, checked_at: undefined }, "The check failed. It updates after this backend's next turn."],
    [{ reason_code: "read_timeout" as const, checked_at: undefined }, "The check timed out. It updates after this backend's next turn."],
  ])("explains an unavailable snapshot (%o)", (extra, text) => {
    render(<SubscriptionQuotaDisclosure value={{
      provider: "codex", availability: "unavailable", windows: { five_hour: {}, weekly: {} }, ...extra,
    }} variant="rows" />);
    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.queryAllByRole("meter", { hidden: true })).toHaveLength(0);
  });
});

describe("SubscriptionQuotaDisclosure meter, desktop header (FS-09.A68)", () => {
  // complete.checked_at; the 5-hour reset is 6 hours later.
  const NOW = new Date("2026-11-12T10:00:00Z");
  beforeEach(() => { vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(NOW); });
  afterEach(() => { vi.useRealTimers(); cleanup(); });

  const summaryOf = () => document.querySelector("summary")!;

  it("summarizes the window with less left beside the context meter", () => {
    render(<SubscriptionQuotaDisclosure value={complete} />);
    const summary = summaryOf();
    expect(summary).toHaveTextContent("Claude quota");
    expect(summary).toHaveTextContent("58%");
    expect(summary).toHaveTextContent("5-hour · resets 6h 0m");
    expect(screen.getByRole("meter", { name: "Claude 5-hour 58% left" })).toHaveAttribute("aria-valuenow", "58");
    expect(summary.closest("details")).not.toHaveAttribute("open");
  });

  it("shows a lower Weekly share instead, with its level", () => {
    render(<SubscriptionQuotaDisclosure value={{
      ...complete, windows: { five_hour: complete.windows.five_hour, weekly: { ...complete.windows.weekly, used_percent: 85 } },
    }} />);
    expect(summaryOf()).toHaveTextContent("15%");
    expect(summaryOf()).toHaveTextContent("Claude quota15%Weekly · resets 2d 23h");
    expect(document.querySelector(".subscription-quota-meter")).toHaveAttribute("data-level", "low");
  });

  it("reads a retained value after a failed check as not current", () => {
    render(<SubscriptionQuotaDisclosure value={{ ...complete, reason_code: "read_failed" }} />);
    expect(screen.getByRole("meter", { name: "Claude 5-hour 58% left at last check, not current" })).toBeInTheDocument();
    expect(document.querySelector(".subscription-quota-meter")).toHaveAttribute("data-stale", "true");
  });

  // A narrow header hides the track, so the heading row alone must say a share is not current (DESKTOP-QUOTA-2).
  it("names a stale share as not current in the heading row, and a current one plainly", () => {
    const { rerender } = render(<SubscriptionQuotaDisclosure value={{ ...complete, reason_code: "read_timeout" }} />);
    const heading = () => document.querySelector(".subscription-quota-meter .context-meter-summary")!;
    expect(heading()).toHaveTextContent("Claude quota58%, not current");
    rerender(<SubscriptionQuotaDisclosure value={complete} />);
    expect(heading()).toHaveTextContent(/^Claude quota58%$/);
  });

  // The minute tick alone would keep "resets 1m" up to a minute past the reset (DESKTOP-QUOTA-1).
  it("ages the summary and panel at the reset itself, between minute ticks, until a fresh snapshot", () => {
    vi.useRealTimers();
    vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout", "setInterval", "clearInterval"] });
    vi.setSystemTime(NOW);
    const at = (seconds: number) => new Date(NOW.getTime() + seconds * 1000).toISOString();
    const soon: SubscriptionQuota = { ...complete, windows: { ...complete.windows, five_hour: { ...complete.windows.five_hour, used_percent: 92, reset_at: at(75) } } };
    const { rerender } = render(<SubscriptionQuotaDisclosure value={soon} />);
    fireEvent.click(summaryOf());
    const panelText = () => document.querySelector(".subscription-quota-body")!.textContent;
    act(() => { vi.advanceTimersByTime(61_000); });
    expect(summaryOf()).toHaveTextContent("5-hour · resets 1m");
    act(() => { vi.advanceTimersByTime(15_000); });
    expect(document.querySelector(".subscription-quota-meter")).toHaveAttribute("data-stale", "true");
    expect(summaryOf()).toHaveTextContent("8%, not current5-hour · not current");
    expect(panelText()).toContain("Last observation expired");
    expect(panelText()).toContain("5-hour8% leftLast observation expiredWeekly");

    const fresh = { ...complete, checked_at: at(120), windows: { ...complete.windows, five_hour: { used_percent: 5, reset_at: at(18_000), observed_at: at(120) } } };
    rerender(<SubscriptionQuotaDisclosure value={fresh} />);
    expect(document.querySelector(".subscription-quota-meter")).not.toHaveAttribute("data-stale");
    expect(summaryOf()).toHaveTextContent("Claude quota93%Weekly · resets");
  });

  it.each([
    [{ availability: "unavailable" as const, checked_at: undefined }, "Unavailable", "Not checked yet"],
    [{ availability: "partial" as const, checked_at: complete.checked_at }, "Unknown", "Checked"],
  ])("reads Unavailable or Unknown without a known share (%o)", (extra, figure, line) => {
    render(<SubscriptionQuotaDisclosure value={{ provider: "codex", windows: { five_hour: {}, weekly: {} }, ...extra }} />);
    expect(summaryOf()).toHaveTextContent(`Codex quota${figure}`);
    expect(summaryOf()).toHaveTextContent(line);
    expect(screen.queryByRole("meter")).toBeNull();
  });

  it("opens the panel from the summary and closes it from the summary, Escape and a press outside", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    render(<div><SubscriptionQuotaDisclosure value={complete} /><button type="button">Elsewhere</button></div>);
    const details = summaryOf().closest("details")!;
    const open = async () => {
      fireEvent.click(summaryOf());
      await waitFor(() => expect(details).toHaveAttribute("open"));
    };

    await open();
    expect(screen.getByText("Claude subscription")).toBeVisible();
    expect(screen.getByRole("meter", { name: "5-hour 58% left" })).toBeInTheDocument();
    expect(screen.getByRole("meter", { name: "Weekly 93% left" })).toBeInTheDocument();
    expect(screen.getByText(/^Resets in 6h 0m · /)).toBeInTheDocument();
    expect(screen.getByText(/^Last checked /)).toBeInTheDocument();
    // A press inside the panel keeps it open.
    fireEvent.pointerDown(screen.getByText("Claude subscription"));
    expect(details).toHaveAttribute("open");

    fireEvent.pointerDown(screen.getByRole("button", { name: "Elsewhere" }));
    await waitFor(() => expect(details).not.toHaveAttribute("open"));

    await open();
    summaryOf().focus();
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(details).not.toHaveAttribute("open"));
    expect(summaryOf()).toHaveFocus();

    await open();
    fireEvent.click(summaryOf());
    await waitFor(() => expect(details).not.toHaveAttribute("open"));
    expect(fetchSpy).not.toHaveBeenCalled();
    fetchSpy.mockRestore();
  });
});
