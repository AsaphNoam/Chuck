import React from "react";
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { useUiStore } from "../../store/uiStore";
import { ConnectionDot } from "./ConnectionDot";

afterEach(() => {
  cleanup();
  useUiStore.getState().setConnection("connecting");
});

// FS-12.A43: a healthy stream needs no label; an unhealthy one says so.
it("shows nothing while the stream is open and names any other state", () => {
  act(() => useUiStore.getState().setConnection("open"));
  const { container } = render(<ConnectionDot />);
  expect(container).toBeEmptyDOMElement();

  act(() => useUiStore.getState().setConnection("reconnecting"));
  expect(screen.getByText("reconnecting")).toBeInTheDocument();
  act(() => useUiStore.getState().setConnection("down"));
  expect(screen.getByText("down")).toBeInTheDocument();
});
