import { describe, expect, it } from "vitest";
import { coversPick, expandPicks, makePick, readableName, shiftPicks, validPicks } from "./inlinePicks";

// TS-08.R180: intact picks expand to their invocation; edits outside a pick
// shift it, and an edit touching it leaves ordinary text.
describe("inline picks", () => {
  const { pick, visible } = makePick(4, "$review");
  const text = `Run ${visible}now`;

  it("shows the name without prefixes and expands to the exact invocation", () => {
    expect(visible).toBe("review ");
    expect(makePick(0, "help").pick.invocation).toBe("/help ");
    expect(expandPicks(text, [pick])).toBe("Run /$review now");
  });

  it("shifts picks for edits before them and keeps them for edits after", () => {
    expect(shiftPicks(text, `Please ${text.slice(4)}`, 7, [pick])).toEqual([{ ...pick, start: 7 }]);
    expect(shiftPicks(text, `${text}!`, text.length + 1, [pick])).toEqual([pick]);
    // Typing at the pick's start inserts before it.
    expect(shiftPicks(text, "Run Xreview now", 5, [pick])).toEqual([{ ...pick, start: 5 }]);
  });

  it("drops a pick an edit touches, resolving repeated letters by the caret", () => {
    // Typing a second `w` inside `review` (caret after it at 10).
    expect(shiftPicks(text, "Run revieww now", 10, [pick])).toEqual([]);
    // Typing the same letter after the separating space keeps the pick.
    expect(shiftPicks(text, "Run review wnow", 12, [pick])).toEqual([pick]);
    // Deleting the separating space or a letter of the name.
    expect(shiftPicks(text, "Run reviewnow", 10, [pick])).toEqual([]);
    expect(shiftPicks(text, "Run reiew now", 6, [pick])).toEqual([]);
  });

  it("expands only complete picks inside a copied range", () => {
    expect(coversPick([pick], 0, text.length)).toBe(true);
    expect(expandPicks(text, [pick], 0, text.length)).toBe("Run /$review now");
    expect(coversPick([pick], 5, text.length)).toBe(false);
    expect(expandPicks(text, [pick], 5, text.length)).toBe("eview now");
  });

  it("forgets picks whose text no longer matches", () => {
    expect(validPicks("Run other now", [pick])).toEqual([]);
    expect(validPicks(text, [pick])).toEqual([pick]);
  });

  it("labels rows with readable names instead of identifiers (FS-03.R122)", () => {
    expect(readableName("$code-review")).toBe("Code review");
    expect(readableName("help")).toBe("Help");
    expect(readableName("snake_case_skill")).toBe("Snake case skill");
    expect(readableName("figma:figma-use")).toBe("Figma: figma use");
    expect(readableName("$")).toBe("$");
  });
});
