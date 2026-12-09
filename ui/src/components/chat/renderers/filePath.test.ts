import { describe, expect, it } from "vitest";
import { classifyFileLink, classifyMarkdownLink, resolveFromFile } from "./filePath";

describe("classifyFileLink", () => {
  // BR-6: a bare file name with a line suffix matches the URL-scheme grammar (`README.md:` reads
  // as a scheme) but is a file link; a Codex-style `:start-end` range cites its start line.
  it("treats a bare file name with a line suffix as a file link (BR-6)", () => {
    expect(classifyFileLink("README.md:12")).toEqual({ path: "README.md", line: 12 });
  });

  it("reads a :start-end line range as the start line (BR-6)", () => {
    expect(classifyFileLink("/repo/ui/src/app.css:49-125")).toEqual({ path: "/repo/ui/src/app.css", line: 49 });
  });

  it("keeps a real scheme out of the viewer", () => {
    expect(classifyFileLink("vscode:open")).toBeNull();
    expect(classifyFileLink("https://example.com:8080")).toBeNull();
  });

  // TS-03.R48: only an empty or localhost authority is a local file URL.
  it("accepts local file URLs and rejects other hosts", () => {
    expect(classifyFileLink("file:///repo/a.go:7")).toEqual({ path: "/repo/a.go", line: 7 });
    expect(classifyFileLink("file://localhost/repo/a.go")).toEqual({ path: "/repo/a.go" });
    expect(classifyFileLink("file://LOCALHOST/repo/a.go")).toEqual({ path: "/repo/a.go" });
    expect(classifyFileLink("file:///repo/my%20notes.md")).toEqual({ path: "/repo/my notes.md" });
    expect(classifyFileLink("file://server/share/note.md")).toBeNull();
    expect(classifyFileLink("file://localhost.evil/x.md")).toBeNull();
    expect(classifyFileLink("file://user@localhost/x.md")).toBeNull();
    expect(classifyFileLink("file:///repo/bad%zz.md")).toBeNull();
  });

  // PHONE-SCREENSHOT-LINK-3: the URL's own query and fragment are removed before
  // decoding, so an encoded `#` or `?` stays in the file's name.
  it("keeps encoded delimiters in a file URL's name", () => {
    expect(classifyFileLink("file:///res/shot%231.png")).toEqual({ path: "/res/shot#1.png" });
    expect(classifyFileLink("file:///res/what%3F.png")).toEqual({ path: "/res/what?.png" });
    expect(classifyFileLink("file:///res/shot%231.png#frag")).toEqual({ path: "/res/shot#1.png" });
    expect(classifyFileLink("file:///res/a.go?x=1:3")).toEqual({ path: "/res/a.go" });
    expect(classifyFileLink("file:///res/a%23b.go:12")).toEqual({ path: "/res/a#b.go", line: 12 });
    expect(classifyMarkdownLink("file:///res/shot%231.png")).toEqual({ path: "/res/shot#1.png" });
  });

  // UR1207-LINK-SPACE-1: a Markdown destination is a URL reference, so its
  // percent-escapes name the file's real characters.
  it("decodes a Markdown destination exactly once", () => {
    expect(classifyMarkdownLink("src/deep/nest/notes%20file.txt")).toEqual({ path: "src/deep/nest/notes file.txt" });
    expect(classifyMarkdownLink("/repo/my%20notes.md:4")).toEqual({ path: "/repo/my notes.md", line: 4 });
    expect(classifyMarkdownLink("100%25done.md")).toEqual({ path: "100%done.md" });
    expect(classifyMarkdownLink("a%23b.md#heading")).toEqual({ path: "a#b.md" });
    expect(classifyMarkdownLink("bad%zz.md")).toEqual({ path: "bad%zz.md" });
    expect(classifyMarkdownLink("file:///repo/100%2525.md")).toEqual({ path: "/repo/100%25.md" });
    expect(classifyMarkdownLink("https://example.com/a%20b")).toBeNull();
    // A plain path from a file list or tab is not a URL and keeps its characters.
    expect(classifyFileLink("notes%20file.txt")).toEqual({ path: "notes%20file.txt" });
  });
});

describe("resolveFromFile", () => {
  it("resolves against the viewed file's directory, leaving an escape for the server to refuse", () => {
    expect(resolveFromFile("docs/features/HANDOFF.md", "../archive/state/x.md")).toBe("docs/archive/state/x.md");
    expect(resolveFromFile("docs/features/HANDOFF.md", "./AGENT-WORKFLOW.md")).toBe("docs/features/AGENT-WORKFLOW.md");
    expect(resolveFromFile("README.md", "docs/a.md")).toBe("docs/a.md");
    expect(resolveFromFile("docs/a.md", "/abs/b.md")).toBe("/abs/b.md");
    expect(resolveFromFile("docs/a.md", "../../../etc/passwd")).toBe("../../etc/passwd");
  });
});
