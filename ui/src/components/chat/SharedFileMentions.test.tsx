import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TranscriptEvent } from "../../api/types";
import { useAnnotationStore } from "../../store/annotationStore";
import { TranscriptView } from "./TranscriptView";
import { findSharedMentions } from "./SharedFileMentions";
import type { SearchReveal } from "../../features/dashboard/searchReference";

// FS-03.R131 / A97, TS-08.R182: a sent `@` mention of a file in the agent's
// project shared folder shows its name and opens the viewer, while the
// recorded text stays what copying and annotating address.

const ROOT = "/home/u/.chuck/project-resources/p1";
const TEXT = `Read @${ROOT}/notes/plan.md and @src/app.ts please`;

afterEach(() => {
  cleanup();
  window.getSelection()?.removeAllRanges();
  useAnnotationStore.setState({ bySource: {}, overallBySource: {}, editedAt: {}, collapsedBySource: {} });
});

function renderSent(text = TEXT, opts: { root?: string; onOpenFile?: (link: unknown) => void; searchReveal?: SearchReveal | null } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  const events = [{ kind: "user_text", seq: 3, text }] as TranscriptEvent[];
  return render(
    <QueryClientProvider client={client}>
      <TranscriptView agentId="a1" events={events} sharedRoot={opts.root ?? ROOT} onOpenFile={opts.onOpenFile ?? vi.fn()} searchReveal={opts.searchReveal ?? null} />
    </QueryClientProvider>,
  );
}

describe("findSharedMentions", () => {
  it("matches only word-boundary runs strictly inside the root", () => {
    const found = (text: string, root = ROOT) => findSharedMentions(text, root).map((m) => m.rel);
    expect(found(`@${ROOT}/a.md x@${ROOT}/b.md @${ROOT}/c/d.md`)).toEqual(["a.md", "c/d.md"]);
    expect(found(`@${ROOT}/ @${ROOT} @${ROOT}x/a.md @${ROOT}/../p2/a.md @${ROOT}/./a.md @${ROOT}//a.md`)).toEqual([]);
    expect(found(`@${ROOT}/a.md`, "")).toEqual([]);
    expect(found(`@/a b/x.md`, "/a b")).toEqual([]);
  });
});

describe("Sent shared-file mentions", () => {
  it("opens the full quoted path when its prefix is also a shared file", () => {
    const onOpenFile = vi.fn();
    const { container } = renderSent(`Read @${ROOT}/notes/review and @"${ROOT}/notes/review plan.md" please`, { onOpenFile });
    const button = screen.getByRole("button", { name: "Open review plan.md in the file viewer" });
    expect(screen.getByRole("button", { name: "Open review in the file viewer" })).toBeInTheDocument();
    expect(button).toHaveAttribute("data-recorded-text", `@"${ROOT}/notes/review plan.md"`);
    fireEvent.click(button);
    expect(onOpenFile.mock.calls).toEqual([[{ path: `${ROOT}/notes/review plan.md` }]]);
    expect(container.querySelectorAll(".shared-file-mention")).toHaveLength(2);
  });
  it("shows the file name and opens the absolute path in the viewer", () => {
    const onOpenFile = vi.fn();
    const { container } = renderSent(TEXT, { onOpenFile });
    const button = screen.getByRole("button", { name: "Open plan.md in the file viewer" });
    expect(button.tagName).toBe("BUTTON");
    expect(button).toHaveTextContent(/^plan\.md$/);
    expect(button).toHaveAttribute("title", "notes/plan.md");
    expect(button).toHaveClass("shared-file-mention");
    fireEvent.click(button);
    expect(onOpenFile).toHaveBeenCalledWith({ path: `${ROOT}/notes/plan.md` });
    // The working-directory mention and other text stay as written.
    expect(container.querySelector(".user-message")).toHaveTextContent("Read plan.md and @src/app.ts please");
    expect(container.querySelectorAll(".shared-file-mention")).toHaveLength(1);
  });

  it("leaves text plain without a known shared folder", () => {
    const { container } = renderSent(TEXT, { root: "" });
    expect(container.querySelector(".shared-file-mention")).toBeNull();
    expect(container.querySelector(".user-message")).toHaveTextContent(TEXT);
  });

  it("marks the whole mention when a search highlight touches it", () => {
    const start = new TextEncoder().encode(`Read @${ROOT}/notes/`).length;
    const { container } = renderSent(TEXT, { searchReveal: { key: "k", ranges: [{ seq: 3, part_index: 0, start_byte: start, end_byte: start + 4 }] } });
    const mark = container.querySelector("mark[data-search-passage]");
    expect(mark?.querySelector(".shared-file-mention")).toHaveTextContent("plan.md");
  });

  it("copies and annotates a covering selection as the recorded text", () => {
    const { container } = renderSent();
    const message = container.querySelector(".user-message") as HTMLElement;
    const range = document.createRange();
    range.selectNodeContents(message);
    window.getSelection()?.removeAllRanges();
    window.getSelection()?.addRange(range);
    const setData = vi.fn();
    fireEvent.copy(message, { clipboardData: { setData } });
    expect(setData).toHaveBeenCalledWith("text/plain", TEXT);

    // A selection that starts inside the name still yields the whole mention.
    const name = screen.getByRole("button", { name: /plan\.md/ }).firstChild as Text;
    const partial = document.createRange();
    partial.setStart(name, 3);
    partial.setEnd(message.lastChild as Node, (message.lastChild as Text).length);
    window.getSelection()?.removeAllRanges();
    window.getSelection()?.addRange(partial);
    const item = container.querySelector('[data-slot="event"]') as HTMLElement;
    fireEvent.contextMenu(item, { clientX: 5, clientY: 5 });
    fireEvent.click(screen.getByRole("button", { name: "Annotate selection" }));
    expect(useAnnotationStore.getState().bySource.a1).toEqual([
      { seq: 3, excerpt: `@${ROOT}/notes/plan.md and @src/app.ts please`, instruction: "" },
    ]);
  });

  it("keeps the browser's serialization around a mention when copying across messages", () => {
    // SHARED-MENTION-COPY-1: text around the mention comes from the native
    // selection serializer (which keeps message breaks and skips hidden row
    // controls), not from the fragment's raw textContent.
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const events = [
      { kind: "user_text", seq: 1, text: "First" },
      { kind: "agent_text", seq: 2, text: "Reply" },
      { kind: "user_text", seq: 3, text: TEXT },
    ] as TranscriptEvent[];
    const { container } = render(
      <QueryClientProvider client={client}>
        <TranscriptView agentId="a1" events={events} sharedRoot={ROOT} onOpenFile={vi.fn()} searchReveal={null} />
      </QueryClientProvider>,
    );
    const messages = container.querySelectorAll<HTMLElement>(".user-message");
    const first = messages[0], last = messages[1];
    const range = document.createRange();
    range.setStart(first.firstChild?.firstChild ?? first, 0);
    range.setEnd(last.lastChild as Node, (last.lastChild as Text).length);
    const selection = window.getSelection() as Selection;
    selection.removeAllRanges();
    selection.addRange(range);
    const native = vi.spyOn(Selection.prototype, "toString").mockImplementation(function (this: Selection) {
      return `<native ${this.getRangeAt(0).toString().length}>`;
    });
    try {
      const setData = vi.fn();
      fireEvent.copy(last, { clipboardData: { setData } });
      const copied = setData.mock.calls[0]?.[1] as string;
      expect(copied).toMatch(new RegExp(`^<native \\d+>@${ROOT.replace(/[./]/g, "\\$&")}/notes/plan\\.md<native ${" and @src/app.ts please".length}>$`));
      expect(native).toHaveBeenCalledTimes(2);
    } finally {
      native.mockRestore();
    }
    // The person's selection is restored afterwards.
    const after = selection.getRangeAt(0);
    expect([after.startContainer, after.startOffset, after.endContainer, after.endOffset])
      .toEqual([range.startContainer, range.startOffset, range.endContainer, range.endOffset]);
  });
});
