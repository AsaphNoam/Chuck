import React from "react";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { DensityMenu } from "./DensityMenu";

afterEach(cleanup);

// FS-02.A66: Columns and Gap sit behind one Grid layout control; Escape closes
// it and returns focus, and an outside press closes it.
it("opens the density controls and closes on Escape or an outside press", () => {
  render(<><DensityMenu /><p>outside</p></>);
  const trigger = screen.getByRole("button", { name: "Grid layout" });
  expect(screen.queryByLabelText("Columns")).toBeNull();

  fireEvent.click(trigger);
  expect(trigger).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByLabelText("Columns")).toBeInTheDocument();
  expect(screen.getByLabelText("Gap")).toBeInTheDocument();
  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.queryByLabelText("Columns")).toBeNull();
  expect(trigger).toHaveFocus();

  fireEvent.click(trigger);
  fireEvent.pointerDown(screen.getByText("outside"));
  expect(screen.queryByLabelText("Columns")).toBeNull();
});

it("keeps the controls open while tabbing within them and closes when focus leaves", () => {
  render(<><DensityMenu /><button type="button">More project actions</button></>);
  const trigger = screen.getByRole("button", { name: "Grid layout" });
  trigger.focus();
  fireEvent.click(trigger);

  screen.getByLabelText("Columns").focus();
  screen.getByLabelText("Gap").focus();
  expect(screen.getByLabelText("Columns")).toBeInTheDocument();

  const more = screen.getByRole("button", { name: "More project actions" });
  act(() => more.focus());
  expect(screen.queryByLabelText("Columns")).not.toBeInTheDocument();
  expect(more).toHaveFocus();
});
