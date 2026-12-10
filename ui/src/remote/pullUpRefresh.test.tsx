// FS-20.A31/A32: pulling up at the newest message reloads; other touches do not.
import React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { usePullUpRefresh } from "./pullUpRefresh";
import { PhoneSheet } from "./PhoneSheet";

function Harness({ onRefresh }: { onRefresh: () => void }) {
  const { state, progress } = usePullUpRefresh(true, onRefresh);
  return <div><p data-testid="state">{state}</p><p data-testid="progress">{progress}</p><p data-testid="message">Newest reply</p><textarea aria-label="Message" /></div>;
}

const PULL_THRESHOLD = Math.ceil(window.innerHeight * 0.4);
const point = (clientY: number) => ({ touches: [{ clientX: 100, clientY }] });
const pull = (target: Element, distance: number, fingers = 1) => {
  const touches = (y: number) => {
    const points = Array.from({ length: fingers }, () => ({ clientX: 100, clientY: y }));
    return { touches: points, changedTouches: points };
  };
  fireEvent.touchStart(target, touches(600));
  fireEvent.touchMove(target, touches(600 - distance));
  return () => fireEvent.touchEnd(target, { touches: [] });
};

describe("usePullUpRefresh", () => {
  afterEach(() => {
    cleanup();
    Object.defineProperty(document.documentElement, "scrollHeight", { configurable: true, value: 0 });
  });

  it("holds the thread through reversal past the start and releases it on cancellation", () => {
    const onRefresh = vi.fn();
    render(<Harness onRefresh={onRefresh} />);
    const message = screen.getByTestId("message");
    fireEvent.touchStart(message, point(600));
    expect(fireEvent.touchMove(message, point(590))).toBe(false);
    fireEvent.touchMove(message, point(600 - PULL_THRESHOLD));
    const armedProgress = Number(screen.getByTestId("progress").textContent);
    expect(screen.getByTestId("state").textContent).toBe("armed");
    expect(fireEvent.touchMove(message, point(570))).toBe(false);
    expect(Number(screen.getByTestId("progress").textContent)).toBeLessThan(armedProgress);
    expect(screen.getByTestId("state").textContent).toBe("pulling");
    expect(fireEvent.touchMove(message, point(620))).toBe(false);
    expect(Number(screen.getByTestId("progress").textContent)).toBe(0);
    fireEvent.touchEnd(message, { touches: [] });
    expect(onRefresh).not.toHaveBeenCalled();
    expect(screen.getByTestId("state").textContent).toBe("idle");
    fireEvent.touchStart(message, point(600));
    expect(fireEvent.touchMove(message, point(650))).toBe(true);
    fireEvent.touchEnd(message, { touches: [] });
  });

  it("leaves horizontal scrolling alone and releases a capture on touchcancel", () => {
    const onRefresh = vi.fn();
    render(<Harness onRefresh={onRefresh} />);
    const message = screen.getByTestId("message");
    fireEvent.touchStart(message, point(600));
    expect(fireEvent.touchMove(message, { touches: [{ clientX: 160, clientY: 590 }] })).toBe(true);
    expect(fireEvent.touchMove(message, point(500))).toBe(true);
    fireEvent.touchEnd(message, { touches: [] });
    expect(onRefresh).not.toHaveBeenCalled();

    pull(message, 100);
    fireEvent.touchCancel(message);
    expect(screen.getByTestId("state").textContent).toBe("idle");
    expect(fireEvent.touchMove(message, point(650))).toBe(true);
    fireEvent.touchEnd(message, { touches: [] });
    expect(onRefresh).not.toHaveBeenCalled();
  });

  it("hints during the pull and reloads once released past the threshold at the newest message", () => {
    const onRefresh = vi.fn(() => {
      expect(screen.getByTestId("state").textContent).toBe("refreshing");
    });
    render(<Harness onRefresh={onRefresh} />);
    const message = screen.getByTestId("message");
    fireEvent.touchStart(message, point(600));
    fireEvent.touchMove(message, point(580));
    expect(screen.getByTestId("state").textContent).toBe("pulling");
    fireEvent.touchMove(message, point(600 - PULL_THRESHOLD));
    expect(screen.getByTestId("state").textContent).toBe("armed");
    fireEvent.touchEnd(message, { touches: [] });
    expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("state").textContent).toBe("refreshing");
  });

  it("arms when finger travel reaches 40% of the viewport height", () => {
    render(<Harness onRefresh={vi.fn()} />);
    const message = screen.getByTestId("message");
    const release = pull(message, PULL_THRESHOLD - 1);
    expect(screen.getByTestId("state").textContent).toBe("pulling");
    fireEvent.touchMove(message, point(600 - PULL_THRESHOLD));
    expect(screen.getByTestId("state").textContent).toBe("armed");
    release();
  });

  it("refreshes with the composer focused but not while its text is being edited", () => {
    vi.useFakeTimers();
    try {
      const onRefresh = vi.fn();
      render(<Harness onRefresh={onRefresh} />);
      const message = screen.getByTestId("message");
      const field = screen.getByLabelText("Message");
      act(() => field.focus());
      pull(message, PULL_THRESHOLD)();
      expect(onRefresh).toHaveBeenCalledTimes(1);

      fireEvent.input(field, { target: { value: "draft" } });
      pull(message, PULL_THRESHOLD * 2)();
      expect(onRefresh).toHaveBeenCalledTimes(1);

      act(() => { vi.advanceTimersByTime(1000); });
      pull(message, PULL_THRESHOLD)();
      expect(onRefresh).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not reload for a short pull, a scrolled-up page, the text field, a field inside a sheet or two fingers", () => {
    const onRefresh = vi.fn();
    render(<Harness onRefresh={onRefresh} />);
    const message = screen.getByTestId("message");
    const field = screen.getByLabelText("Message");

    pull(message, PULL_THRESHOLD - 1)();
    expect(screen.getByTestId("state").textContent).toBe("idle");

    pull(field, PULL_THRESHOLD * 2)();
    pull(message, PULL_THRESHOLD * 2, 2)();

    const sheet = document.body.appendChild(Object.assign(document.createElement("div"), { className: "phone-sheet" }));
    const sheetField = sheet.appendChild(document.createElement("input"));
    act(() => sheetField.focus());
    pull(message, PULL_THRESHOLD * 2)();
    sheet.remove();

    Object.defineProperty(document.documentElement, "scrollHeight", { configurable: true, value: window.innerHeight + 500 });
    pull(message, PULL_THRESHOLD * 2)();

    expect(onRefresh).not.toHaveBeenCalled();
    expect(screen.getByTestId("state").textContent).toBe("idle");
  });

  it("does not capture pulls inside a native dialog or while a control in it has focus", () => {
    const onRefresh = vi.fn();
    render(<>
      <Harness onRefresh={onRefresh} />
      <dialog open aria-label="File content">
        <button type="button">Close file</button>
        <p>File preview</p>
      </dialog>
    </>);
    pull(screen.getByText("File preview"), PULL_THRESHOLD)();
    expect(onRefresh).not.toHaveBeenCalled();

    act(() => screen.getByRole("button", { name: "Close file" }).focus());
    pull(screen.getByTestId("message"), PULL_THRESHOLD)();
    expect(onRefresh).not.toHaveBeenCalled();
    expect(screen.getByTestId("state").textContent).toBe("idle");
  });

  it("does not reload when the pull ends after new content moved the newest message away", () => {
    const onRefresh = vi.fn();
    render(<Harness onRefresh={onRefresh} />);
    const release = pull(screen.getByTestId("message"), PULL_THRESHOLD * 2);
    Object.defineProperty(document.documentElement, "scrollHeight", { configurable: true, value: window.innerHeight + 500 });
    release();
    expect(onRefresh).not.toHaveBeenCalled();
  });

  it("clears the release hint when a second finger lands during an armed pull", () => {
    const onRefresh = vi.fn();
    render(<Harness onRefresh={onRefresh} />);
    const message = screen.getByTestId("message");
    const release = pull(message, PULL_THRESHOLD);
    expect(screen.getByTestId("state").textContent).toBe("armed");

    fireEvent.touchStart(message, { touches: [{ clientY: 500 }, { clientY: 550 }] });
    fireEvent.touchEnd(message, point(500));
    release();

    expect(onRefresh).not.toHaveBeenCalled();
    expect(screen.getByTestId("state").textContent).toBe("idle");
  });

  it("does not hint or reload when a pull starts on a sheet backdrop", () => {
    const onRefresh = vi.fn();
    render(<>
      <Harness onRefresh={onRefresh} />
      <PhoneSheet title="Switch runtime" onClose={vi.fn()}>Runtime options</PhoneSheet>
    </>);
    const backdrop = screen.getByRole("dialog").previousElementSibling!;
    const release = pull(backdrop, 100);
    expect(screen.getByTestId("state").textContent).toBe("idle");
    release();
    expect(onRefresh).not.toHaveBeenCalled();
  });
});
