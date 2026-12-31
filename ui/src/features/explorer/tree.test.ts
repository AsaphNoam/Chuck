import { describe, expect, it } from "vitest";
import { buildTree, formatModified, joinFolder, joinedNames, shortLocations, trailOf } from "./tree";

const build = (paths: string[], dirs: string[] = []) => buildTree(paths.map((path) => ({ path, item: path })), dirs.map((path) => ({ path })));

describe("folder tree", () => {
  it("counts files at every depth and keeps empty folders", () => {
    const tree = build(["a/b/one.md", "a/two.md", "three.md"], ["a", "a/b", "empty"]);
    expect(tree.get("a")!.count).toBe(2);
    expect(tree.get("")!.count).toBe(3);
    expect(tree.get("")!.folders.map((f) => [f.name, f.count])).toEqual([["a", 2], ["empty", 0]]);
  });

  it("joins a chain of single folders and stops where there is a choice or a file", () => {
    const tree = build(["ui/src/chat/a.ts", "ui/src/chat/deep/b.ts", "x/one/a.ts", "x/two/a.ts"]);
    const end = joinFolder(tree.get("ui")!);
    expect(end.path).toBe("ui/src/chat");
    expect(joinedNames(tree.get("ui/src")!, end)).toEqual(["src", "chat"]);
    expect(joinFolder(tree.get("x")!).path).toBe("x");
  });

  it("folds the middle of a deep trail and keeps every step's path", () => {
    expect(trailOf("a/b", "All").map((c) => [c.path, c.label])).toEqual([["", "All"], ["a", "a"], ["a/b", "b"]]);
    expect(trailOf("a/b/c/d", "All").flatMap((c) => (c.folded ?? [c]).map((step) => step.path))).toEqual(["", "a", "a/b", "a/b/c", "a/b/c/d"]);
  });
});

describe("search locations", () => {
  it("stays short until two results with one name would read the same", () => {
    const where = shortLocations(["a/x/y/n.md", "b/x/y/n.md", "a/x/y/other.md", "n.md"], "Top");
    expect(where.get("a/x/y/other.md")).toBe("… / x / y");
    expect(where.get("a/x/y/n.md")).toBe("a / x / y");
    expect(where.get("b/x/y/n.md")).toBe("b / x / y");
    expect(where.get("n.md")).toBe("Top");
  });

  it("ends when a folder shares the top level's label", () => {
    const locations = shortLocations(["n.md", "Top/n.md"], "Top");
    expect(locations.get("n.md")).not.toBe(locations.get("Top/n.md"));
  });
});

describe("modified times", () => {
  const now = new Date(2026, 11, 30, 18, 0);
  const at = (...parts: [number, number, number, number, number]) => formatModified(new Date(...parts).toISOString(), now);
  it("reads as a person would say it, from local days", () => {
    expect(at(2026, 11, 30, 17, 35)).toBe("25 min ago");
    expect(at(2026, 11, 30, 0, 30)).toBe("17 hr ago");
    expect(at(2026, 11, 29, 23, 59)).toBe("Yesterday");
    expect(at(2026, 11, 24, 9, 0)).toBe("Dec 24");
    expect(at(2025, 11, 24, 9, 0)).toBe("Dec 24, 2025");
    expect(at(2026, 11, 30, 19, 0)).toBe("Dec 30");
    expect(formatModified(null, now)).toBe("—");
  });
});
