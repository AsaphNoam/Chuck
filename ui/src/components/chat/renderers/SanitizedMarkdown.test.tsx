import React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useUiStore } from "../../../store/uiStore";

// Counts Markdown parses: remark-gfm is attached once per parse.
const parses = vi.hoisted(() => ({ count: 0 }));
vi.mock("remark-gfm", async (load) => {
  const actual = (await load()) as { default: (...args: unknown[]) => unknown };
  return {
    default: function counted(this: unknown, ...args: unknown[]) {
      parses.count += 1;
      return actual.default.apply(this, args);
    },
  };
});

import { SanitizedMarkdown } from "./SanitizedMarkdown";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  useUiStore.setState({ toasts: [] });
  parses.count = 0;
});

// FS-03.A114: exercise the shared Markdown entry point, rather than a second
// parser or copying displayed DOM text (which would include toolbar labels).
describe("Markdown code block controls", () => {
  it("keeps independent wrap choices across streaming and copies code without formatting controls", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const code = "  const original = '原文';\n\n\t" + "long-token".repeat(30) + "\n";
    const text = "Inline `example`.\n\n```javascript\n" + code + "\n```\n\n```\nuntagged\n```";
    const { rerender } = render(<SanitizedMarkdown text={text} />);
    const toggles = screen.getAllByRole("button", { name: "Wrap lines" });
    expect(toggles).toHaveLength(2);
    expect(toggles[0]).toHaveAttribute("aria-pressed", "true");
    expect(toggles[1]).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(toggles[0]);
    expect(toggles[0]).toHaveAttribute("aria-pressed", "false");
    expect(toggles[1]).toHaveAttribute("aria-pressed", "true");
    rerender(<SanitizedMarkdown text={text + "\n\nLater streamed paragraph"} />);
    expect(screen.getAllByRole("button", { name: "Wrap lines" })[0]).toHaveAttribute("aria-pressed", "false");
    fireEvent.click(screen.getAllByRole("button", { name: "Copy code" })[0]);
    await screen.findByText("Copied");
    expect(writeText).toHaveBeenLastCalledWith(code);
    fireEvent.click(screen.getAllByRole("button", { name: "Copy code" })[1]);
    await waitFor(() => expect(writeText).toHaveBeenLastCalledWith("untagged"));
    expect(screen.getByText("example").tagName).toBe("CODE");
  });

  it("copies updated code and reports clipboard refusal instead of success", async () => {
    const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValue(new Error("Permission denied"));
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const { rerender } = render(<SanitizedMarkdown text={"```unknown-language\nfirst\n```"} highlightCode={false} />);
    fireEvent.click(screen.getByRole("button", { name: "Copy code" }));
    await screen.findByText("Copied");
    rerender(<SanitizedMarkdown text={"```unknown-language\nfirst plus streamed text\n```"} highlightCode={false} />);
    expect(screen.queryByText("Copied")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Copy code" }));
    await waitFor(() => expect(useUiStore.getState().toasts.at(-1)).toMatchObject({ title: "Copy failed", body: "Permission denied" }));
    expect(writeText).toHaveBeenLastCalledWith("first plus streamed text");
    expect(screen.queryByText("Copied")).not.toBeInTheDocument();
  });
});

// TAB-BLANK-2 (FS-03.R12, INV §16): a streamed delta re-renders every settled
// message in the transcript; their unchanged Markdown is not parsed again.
describe("SanitizedMarkdown reuse", () => {
  it("parses again only when its own text changes", () => {
    const onOpenFile = () => undefined;
    const { rerender } = render(<SanitizedMarkdown text="**settled** reply" onOpenFile={onOpenFile} />);
    const first = parses.count;
    expect(first).toBeGreaterThan(0);

    rerender(<SanitizedMarkdown text="**settled** reply" onOpenFile={() => undefined} />);
    expect(parses.count).toBe(first);
    expect(screen.getByText("settled").tagName).toBe("STRONG");

    rerender(<SanitizedMarkdown text="**settled** reply, edited" onOpenFile={onOpenFile} />);
    expect(parses.count).toBeGreaterThan(first);
    expect(screen.getByText(/reply, edited/)).toBeInTheDocument();
  });

  it("rebuilds when the same text is shown for another file or without a viewer", () => {
    const onOpenFile = () => undefined;
    const text = "[notes](./notes.md)";
    const { rerender } = render(<SanitizedMarkdown text={text} sourcePath="a/README.md" onOpenFile={onOpenFile} />);
    expect(screen.getByText("notes").getAttribute("data-file-path")).toBe("a/notes.md");

    rerender(<SanitizedMarkdown text={text} sourcePath="b/README.md" onOpenFile={onOpenFile} />);
    expect(screen.getByText("notes").getAttribute("data-file-path")).toBe("b/notes.md");
    expect(screen.getByText("notes").tagName).toBe("BUTTON");

    rerender(<SanitizedMarkdown text={text} sourcePath="b/README.md" />);
    expect(screen.getByText("notes").tagName).toBe("SPAN");
  });
});

// FS-03.A34 (R51): a bare file name with a line survives the sanitizer, which
// otherwise reads `README.md:` as a protocol and strips the link.
describe("bare file name links", () => {
  it("opens the cited file and line", () => {
    const onOpenFile = vi.fn();
    render(<SanitizedMarkdown text="[readme](README.md:3)" onOpenFile={onOpenFile} />);
    screen.getByRole("button", { name: "readme" }).click();
    expect(onOpenFile).toHaveBeenCalledWith({ path: "./README.md", line: 3 });
  });

  it("resolves against the rendered file's directory", () => {
    const onOpenFile = vi.fn();
    render(<SanitizedMarkdown text="[readme](README.md:3)" sourcePath="docs/index.md" onOpenFile={onOpenFile} />);
    screen.getByRole("button", { name: "readme" }).click();
    expect(onOpenFile).toHaveBeenCalledWith({ path: "docs/README.md", line: 3 });
  });
});
