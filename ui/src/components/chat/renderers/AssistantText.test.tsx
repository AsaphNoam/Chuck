import React from "react";
import fs from "node:fs";
import path from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AssistantText } from "./AssistantText";
import { TranscriptView } from "../TranscriptView";
import { DIAGRAM_SOURCE_LIMIT, DIAGRAM_TOO_LARGE, DIAGRAM_UNRENDERABLE, DIAGRAM_UNSUPPORTED } from "./mermaid";

const mermaid = vi.hoisted(() => ({
  initialize: vi.fn(),
  parse: vi.fn(),
  render: vi.fn(),
}));

vi.mock("mermaid", () => ({ default: mermaid }));

const DIAGRAM = "graph TD;\n  Start-->Finish;";
const CLOSED = "Here it is:\n\n```mermaid\n" + DIAGRAM + "\n```\n";
const OPEN = "Here it is:\n\n```mermaid\n" + DIAGRAM;

beforeEach(() => {
  mermaid.initialize.mockReset();
  mermaid.parse.mockReset().mockResolvedValue(true);
  mermaid.render.mockReset().mockResolvedValue({ svg: '<svg id="d"><g class="node"><text>Finish</text></g></svg>' });
});

afterEach(cleanup);

function renderAssistant(text: string) {
  return render(<AssistantText event={{ kind: "assistant_text", seq: 3, text }} />);
}

// FS-03.A20
describe("assistant diagram rendering", () => {
  it("renders a closed mermaid fence as a diagram", async () => {
    const { container } = renderAssistant(CLOSED);

    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());
    expect(mermaid.render).toHaveBeenCalledWith(expect.any(String), DIAGRAM);
    expect(container.querySelector(".mermaid-diagram-figure")?.textContent).toContain("Finish");
  });

  // Field-bug reproduction, 2026-09-01: TranscriptView's at-bottom scroll state rerenders its
  // children. AssistantText currently replaces react-markdown's inline `code` component on that
  // rerender, remounting MermaidDiagram and exposing the source until another render completes.
  it("keeps a settled diagram mounted across a parent-only rerender", async () => {
    function RerenderHarness() {
      const [, rerenderParent] = React.useState(0);
      return (
        <>
          <button type="button" onClick={() => rerenderParent((value) => value + 1)}>Rerender parent</button>
          <AssistantText event={{ kind: "assistant_text", seq: 3, text: CLOSED }} />
        </>
      );
    }

    const { container } = render(<RerenderHarness />);
    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "Rerender parent" }));

    expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull();
    expect(mermaid.render).toHaveBeenCalledTimes(1);
  });

  // Field-bug reproduction, 2026-09-03: an assistant that closes a ```mermaid fence and keeps
  // streaming prose changes `text` on every delta, so a map memoized on the text remounted the
  // settled diagram and re-ran Mermaid per delta (FS-03.R37, TS-08.R40).
  it("keeps a settled diagram mounted while later deltas append prose", async () => {
    const { container, rerender } = renderAssistant(CLOSED);
    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());

    for (const suffix of ["\nThat diagram shows", "\nThat diagram shows the two stages."]) {
      rerender(<AssistantText event={{ kind: "assistant_text", seq: 3, text: CLOSED + suffix }} />);
      expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull();
    }

    expect(container.textContent).toContain("That diagram shows the two stages.");
    expect(mermaid.render).toHaveBeenCalledTimes(1);
  });

  it("keeps Mermaid's intrinsic width cap so compact diagrams are not forced full-width", async () => {
    mermaid.render.mockImplementation(async (id: string) => ({
      svg: `<svg id="${id}" width="100%" style="max-width: 124px;"><g /></svg>`,
    }));
    const { container } = renderAssistant(CLOSED);

    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());
    const svg = container.querySelector(".mermaid-diagram-figure svg") as SVGSVGElement;
    expect(svg.style.maxWidth).toBe("124px");
  });

  it("bounds diagram geometry without forcing the root SVG to fill its figure", () => {
    const css = fs.readFileSync(path.resolve(__dirname, "../../../styles/integrations.css"), "utf8");
    const svgRule = css.match(/\.mermaid-diagram-figure svg\s*\{([^}]+)\}/)?.[1] ?? "";
    expect(svgRule).toContain("max-width: 100%");
    expect(svgRule).toContain("max-height:");
    expect(svgRule).not.toMatch(/(?:^|;)\s*width:\s*100%/);
  });

  it("keeps an open fence a code block and promotes it when the closing delta arrives", async () => {
    const { container, rerender } = renderAssistant(OPEN);

    expect(container.querySelector(".mermaid-diagram")).toBeNull();
    expect(container.textContent).toContain("Start-->Finish;");
    expect(mermaid.parse).not.toHaveBeenCalled();
    expect(mermaid.render).not.toHaveBeenCalled();

    rerender(<AssistantText event={{ kind: "assistant_text", seq: 3, text: CLOSED }} />);
    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());
  });

  it("returns the original source through the per-diagram toggle", async () => {
    const { container } = renderAssistant(CLOSED);
    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "Show source" }));
    expect(container.querySelector(".mermaid-diagram-figure")).toBeNull();
    expect(container.querySelector(".mermaid-diagram")?.textContent).toContain("Start-->Finish;");

    fireEvent.click(screen.getByRole("button", { name: "Show diagram" }));
    expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull();
  });

  it("leaves a mermaid fence in a user prompt, a tool result, and a diff unchanged", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const { container } = render(
      <QueryClientProvider client={client}>
        <TranscriptView
          agentId="a1"
          events={[
            { kind: "user_text", seq: 1, text: CLOSED },
            { kind: "tool_result", seq: 2, content: CLOSED },
            { kind: "diff", seq: 3, path: "graph.md", old_text: "", new_text: CLOSED },
          ]}
          sourceActive
          annotationsEnabled={false}
          busy={false}
        />
      </QueryClientProvider>,
    );

    await waitFor(() => expect(container.textContent).toContain("Start-->Finish;"));
    expect(container.querySelector(".mermaid-diagram")).toBeNull();
    expect(mermaid.render).not.toHaveBeenCalled();
  });
});

// FS-03.A21
describe("assistant diagram safety", () => {
  it("retains safe same-document fragment references after CSS-escape decoding", async () => {
    mermaid.render.mockImplementation(async (id: string) => ({
      svg: `<svg id="${id}"><style>.edge { marker-end: u\\72 l('#arrow'); fill: url(#paint); }</style><path class="edge" /></svg>`,
    }));
    const { container } = renderAssistant(CLOSED);

    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());
    const theme = container.querySelector("style")?.textContent ?? "";
    expect(theme).toContain("u\\72 l('#arrow')");
    expect(theme).toContain("url(#paint)");
  });

  it("strips scripts, HTML labels, handlers, and links from the rendered markup", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("no request expected"));
    mermaid.render.mockResolvedValue({
      svg:
        '<svg id="d"><script>window.__diagramScript = true;</script>' +
        '<foreignObject><div onmouseover="window.__diagramHandler = true">label</div></foreignObject>' +
        '<g onclick="window.__diagramHandler = true"><a href="javascript:window.__diagramHandler = true"><text>Finish</text></a></g>' +
        '<image href="https://example.invalid/pixel.png"></image>' +
        '<g style="fill:url(https://example.invalid/fill.svg);stroke: red"><text>Styled</text></g>' +
        '<style>@import url(https://example.invalid/a.css); #d { background: url("https://example.invalid/b.png"); }</style>' +
        "</svg>",
    });

    const { container } = renderAssistant(
      "```mermaid\ngraph TD;\n  Start-->Finish;\n  click Start \"javascript:alert(1)\"\n```\n",
    );

    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());
    const figure = container.querySelector(".mermaid-diagram-figure") as Element;
    expect(figure.querySelector("script")).toBeNull();
    expect(figure.querySelector("foreignObject")).toBeNull();
    expect(figure.querySelector("image")).toBeNull();
    expect(figure.querySelector("a")).toBeNull();
    expect(figure.innerHTML).not.toContain("onclick");
    expect(figure.innerHTML).not.toContain("onmouseover");
    expect(figure.innerHTML).not.toContain("javascript:");
    expect(figure.innerHTML).not.toContain("example.invalid/fill.svg");
    expect(figure.querySelector("style")?.textContent).not.toContain("example.invalid");
    expect(fetchSpy).not.toHaveBeenCalled();
    expect((window as unknown as Record<string, unknown>).__diagramScript).toBeUndefined();
    expect((window as unknown as Record<string, unknown>).__diagramHandler).toBeUndefined();
    fetchSpy.mockRestore();
  });

  // The regex that once stripped `url(`/`@import` matched literal text only, so an escaped
  // spelling the browser tokenizes back to a URL survived it (FS-03.R38, INV §8).
  it("drops style carriers whose URL token is written with CSS escapes", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("no request expected"));
    mermaid.render.mockResolvedValue({
      svg:
        '<svg id="d">' +
        '<g style="fill:u\\72 l(https://example.invalid/fill.svg);stroke:red"><text>Styled</text></g>' +
        '<style>@\\69 mport "https://example.invalid/a.css"; #d { background: U\\52 L(https://example.invalid/b.png); }</style>' +
        "</svg>",
    });

    const { container } = renderAssistant(CLOSED);

    await waitFor(() => expect(container.querySelector(".mermaid-diagram-figure svg")).not.toBeNull());
    const figure = container.querySelector(".mermaid-diagram-figure") as Element;
    expect(figure.innerHTML).not.toContain("example.invalid");
    expect(figure.querySelector("style")?.textContent).not.toContain("example.invalid");
    expect(fetchSpy).not.toHaveBeenCalled();
    fetchSpy.mockRestore();
  });

  it("refuses an external-image node before the renderer runs and makes no request", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("no request expected"));
    const { container } = renderAssistant(
      '```mermaid\nflowchart TD\n  A@{ img: "https://example.invalid/pixel.png" }\n```\n',
    );

    await screen.findByText(DIAGRAM_UNSUPPORTED);
    expect(mermaid.parse).not.toHaveBeenCalled();
    expect(mermaid.render).not.toHaveBeenCalled();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(container.querySelector("img, image")).toBeNull();
    expect(container.textContent).toContain("example.invalid");
    fetchSpy.mockRestore();
  });

  it("keeps the code block and the following events when the source is over the size bound", async () => {
    const oversized = "graph TD;\n".padEnd(DIAGRAM_SOURCE_LIMIT + 1, "A");
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={client}>
        <TranscriptView
          agentId="a1"
          events={[
            { kind: "assistant_text", seq: 1, text: "```mermaid\n" + oversized + "\n```\n" },
            { kind: "assistant_text", seq: 2, text: "Following event." },
          ]}
          sourceActive
          annotationsEnabled={false}
          busy={false}
        />
      </QueryClientProvider>,
    );

    await screen.findByText(DIAGRAM_TOO_LARGE);
    expect(mermaid.render).not.toHaveBeenCalled();
    expect(screen.getByText("Following event.")).toBeInTheDocument();
  });

  it("keeps the code block with a note when the source does not parse", async () => {
    mermaid.parse.mockResolvedValue(false);
    const { container } = renderAssistant("```mermaid\nnot a diagram\n```\n");

    await screen.findByText(DIAGRAM_UNRENDERABLE);
    expect(mermaid.render).not.toHaveBeenCalled();
    expect(container.textContent).toContain("not a diagram");
  });

  it("keeps the code block when the renderer itself fails", async () => {
    mermaid.initialize.mockImplementation(() => {
      throw new Error("unresolvable presentation values");
    });
    const { container } = renderAssistant(CLOSED);

    await screen.findByText(DIAGRAM_UNRENDERABLE);
    expect(container.textContent).toContain("Start-->Finish;");
    expect(container.querySelector(".mermaid-diagram-figure")).toBeNull();
  });

  // FS-03.R38, INV §4: a draw-stage failure must not leak Mermaid's scratch node onto
  // document.body. Real Mermaid appends that node itself (outside React's tree) and only tears
  // it down on a thrown draw failure when `suppressErrorRendering` was set at initialize time;
  // this mock mirrors that documented contract so the assertion exercises Chuck's own wiring.
  it("leaves no stray node on document.body after a draw-stage failure", async () => {
    let initializedWithSuppression = false;
    mermaid.initialize.mockImplementation((opts: { suppressErrorRendering?: boolean }) => {
      initializedWithSuppression = !!opts.suppressErrorRendering;
    });
    mermaid.render.mockImplementation(async (id: string) => {
      const scratch = document.createElement("div");
      scratch.id = id;
      document.body.appendChild(scratch);
      if (initializedWithSuppression) document.body.removeChild(scratch);
      throw new Error("draw failed");
    });

    const before = document.body.childElementCount;
    const { container } = renderAssistant(CLOSED);
    // Testing Library mounts its own container directly on document.body; account for that one
    // expected child so this assertion only catches a genuine scratch-node leak from Mermaid.
    const afterMount = document.body.childElementCount;

    await screen.findByText(DIAGRAM_UNRENDERABLE);
    expect(container.textContent).toContain("Start-->Finish;");
    expect(mermaid.initialize).toHaveBeenCalledWith(expect.objectContaining({ suppressErrorRendering: true }));
    expect(document.body.childElementCount).toBe(afterMount);
    expect(afterMount).toBe(before + 1);
  });

  it("keeps renderer-produced markup behind a single insertion seam", () => {
    const root = path.resolve(__dirname, "../../..");
    const seams: string[] = [];
    const walk = (dir: string) => {
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) walk(full);
        else if (/(?<!\.test)\.tsx?$/.test(entry.name) && /dangerouslySetInnerHTML|\.innerHTML\s*=/.test(fs.readFileSync(full, "utf8"))) {
          seams.push(path.relative(root, full));
        }
      }
    };
    walk(root);

    expect(seams).toEqual(["components/chat/renderers/MermaidDiagram.tsx"]);
  });
});

// FS-03.A34 (R51) — a link an agent wrote is classified once, in one place, and a
// local path opens the viewer instead of navigating the browser. Today such a
// link is an ordinary relative anchor: activating it leaves the agent screen and
// lands on the dashboard after a full reload, which is the defect this closes.
describe("file links in assistant Markdown", () => {
  const renderText = (markdown: string, onOpenFile = vi.fn()) => {
    render(<AssistantText event={{ kind: "assistant_text", text: markdown }} onOpenFile={onOpenFile} />);
    return onOpenFile;
  };

  it("opens a relative, absolute, or file:// path in the viewer with no navigation", () => {
    for (const [markdown, expected] of [
      ["See [messages](internal/state/messages.go).", { path: "internal/state/messages.go" }],
      ["See [messages](/Users/me/app/main.go).", { path: "/Users/me/app/main.go" }],
      ["See [messages](file:///Users/me/app/main.go).", { path: "/Users/me/app/main.go" }],
      ["See [messages](file:///Users/me/app/shot%231.png).", { path: "/Users/me/app/shot#1.png" }],
    ] as const) {
      const onOpenFile = renderText(markdown);
      const trigger = screen.getByRole("button", { name: "messages" });
      expect(trigger.tagName).toBe("BUTTON");
      fireEvent.click(trigger);
      expect(onOpenFile).toHaveBeenCalledWith(expected);
      cleanup();
    }
  });

  it("carries a :line suffix through to the viewer and keeps it out of the path", () => {
    const onOpenFile = renderText("See [here](ui/src/routes.tsx:56).");
    fireEvent.click(screen.getByRole("button", { name: "here" }));
    expect(onOpenFile).toHaveBeenCalledWith({ path: "ui/src/routes.tsx", line: 56 });
    cleanup();

    const withColumn = renderText("See [here](ui/src/routes.tsx:56:12).");
    fireEvent.click(screen.getByRole("button", { name: "here" }));
    expect(withColumn).toHaveBeenCalledWith({ path: "ui/src/routes.tsx", line: 56 });
  });

  it("leaves an https link its ordinary behavior", () => {
    const onOpenFile = renderText("Read [the docs](https://example.com/guide).");
    const anchor = screen.getByRole("link", { name: "the docs" });
    expect(anchor).toHaveAttribute("href", "https://example.com/guide");
    fireEvent.click(anchor);
    expect(onOpenFile).not.toHaveBeenCalled();
  });

  it("invents no link for a path written in prose", () => {
    // Chuck adds no path detection over plain text, so a path the agent only
    // mentioned stays text and never resolves to nothing (FS-03.R51).
    const onOpenFile = renderText("I edited internal/state/messages.go just now.");
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(screen.getByText(/I edited internal\/state\/messages\.go just now\./)).toBeInTheDocument();
    expect(onOpenFile).not.toHaveBeenCalled();
  });
});

// FS-03.R79/A60: tables keep GFM structure, alignment and selectable cells inside
// the shared scroll box; spacing and dividers are proven in the rendered check.
describe("Markdown tables", () => {
  it("wraps a GFM table without changing its structure or alignment", () => {
    const { container } = renderAssistant("| Name | Count | Note |\n|:--|:-:|--:|\n| `go` | 2 | [ref](https://example.com/a/very/long/link) |\n| ui | 3 | ok |");

    const table = container.querySelector(".markdown-table > table");
    expect(table).not.toBeNull();
    expect([...table!.querySelectorAll("thead th")].map((cell) => (cell as HTMLElement).style.textAlign)).toEqual(["left", "center", "right"]);
    expect(table!.querySelectorAll("tbody tr")).toHaveLength(2);
    expect(table!.querySelector("td code")?.textContent).toBe("go");
    expect(screen.getByRole("link", { name: "ref" })).toHaveAttribute("target", "_blank");
  });
});
