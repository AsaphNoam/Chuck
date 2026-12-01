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
});
