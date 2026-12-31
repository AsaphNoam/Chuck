import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useGroupReorder } from "./useGroupReorder";

const save = vi.hoisted(() => vi.fn());
vi.mock("../../api/config", () => ({ useSaveGroupOrder: () => ({ order: ["A", "B"], save }) }));
function Harness() {
  const reorder = useGroupReorder("app", ["A", "B"]);
  return <div ref={reorder.stack} data-testid="stack" data-held={reorder.held?.key ?? ""}>
    {["A", "B"].map(key => <div key={key}><div data-agent-group={key} className="agent-group-header"><button {...reorder.gripProps(key)}>{key}</button></div></div>)}
  </div>;
}
beforeEach(() => {
  save.mockClear();
  vi.stubGlobal("scrollBy", vi.fn());
  vi.stubGlobal("PointerEvent", class extends MouseEvent { pointerId = 1; pointerType = "mouse"; });
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
it.each(["blur", "buttonless"])("cancels a lost drag on %s and permits another drag", reason => {
  render(<Harness />);
  const begin = () => {
    fireEvent.pointerDown(screen.getByText("A"), { button: 0, buttons: 1, clientY: 10 });
    fireEvent.pointerMove(window, { buttons: 1, clientY: 30 });
    expect(screen.getByTestId("stack").dataset.held).toBe("A");
  };
  begin();
  if (reason === "blur") fireEvent.blur(window);
  else fireEvent.pointerMove(window, { buttons: 0, clientY: 50 });
  expect(screen.getByTestId("stack").dataset.held).toBe("");
  fireEvent.pointerUp(window);
  expect(save).not.toHaveBeenCalled();
  begin();
  fireEvent.pointerCancel(window);
  expect(screen.getByTestId("stack").dataset.held).toBe("");
});
import React from "react";
