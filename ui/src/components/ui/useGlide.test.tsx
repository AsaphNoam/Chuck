import React from "react";
import { cleanup, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChoiceTrack } from "../../features/launch/LaunchRuntimePicker";

// jsdom has no layout or animations, so choices get 100px slots in one row.
const animate = vi.fn();
beforeEach(() => {
  Object.defineProperty(HTMLElement.prototype, "animate", { configurable: true, value: animate });
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(100);
  vi.spyOn(HTMLElement.prototype, "offsetLeft", "get").mockImplementation(function (this: HTMLElement) {
    return [...(this.parentElement?.children ?? [])].indexOf(this) * 100;
  });
});
afterEach(() => {
  cleanup();
  animate.mockReset();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete (HTMLElement.prototype as Partial<HTMLElement>).animate;
});

const track = (value: string, ids = ["a", "b", "c"]) => <ChoiceTrack label="Persona" value={value} choices={ids.map((id) => [id, id] as const)} onChange={() => undefined} />;

// FS-01.A47, FS-03.A108
describe("useGlide", () => {
  it("starts the highlight at the previous choice and ends it on the new one", () => {
    const { rerender } = render(track("a"));
    expect(animate).not.toHaveBeenCalled();
    rerender(track("c"));
    expect(animate).toHaveBeenCalledTimes(1);
    expect(animate.mock.calls[0][0]).toMatchObject([{ left: "-200px", right: "200px" }, { left: "0px", right: "0px" }]);
    expect(animate.mock.instances[0]).toBe(document.querySelector("[data-choice=c] > .choice-pill"));
  });

  it("places the highlight directly when the previous choice is gone or motion is reduced", () => {
    const { rerender } = render(track("a"));
    rerender(track("b", ["b", "c"]));
    vi.stubGlobal("matchMedia", () => ({ matches: true }));
    rerender(track("c", ["b", "c"]));
    expect(animate).not.toHaveBeenCalled();
  });
});
