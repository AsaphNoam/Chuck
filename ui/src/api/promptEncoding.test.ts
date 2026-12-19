import { describe, expect, it } from "vitest";
import { encodePrompt } from "./client";

const id = "exact-send";
const files = [{ name: "file-α.png", blob: new Blob(["test"], { type: "image/png" }) }];
const bytes = (value: string) => new TextEncoder().encode(value).length;

describe("chat Send encoding", () => {
  it("checks the encoded multipart metadata including tracking, escapes and file declarations", () => {
    const limit = 65_536;
    const sample = "🌱\\\"\n";
    const expected = JSON.stringify({ request_id: id, text: sample, files: [{ part: "file_0", name: files[0].name }], track_draft_admission: true });
    const exact = sample + "x".repeat(limit - bytes(expected));
    const prepared = encodePrompt(exact, files, id, true);
    expect(new Headers(prepared.headers).get("X-Chuck-Draft-Send-ID")).toBe(id);
    const metadata = String((prepared.body as FormData).get("message"));
    expect(bytes(metadata)).toBe(limit);
    expect(JSON.parse(metadata)).toMatchObject({ text: exact, files: [{ part: "file_0", name: files[0].name }] });
    expect(() => encodePrompt(exact + "x", files, id, true)).toThrow(/64 KiB/);
  });

  it("checks the complete JSON body in bytes", () => {
    const limit = 1_048_576;
    const sample = "é🌱\n\"";
    const expected = JSON.stringify({ text: sample, request_id: id, track_draft_admission: true });
    const exact = sample + "x".repeat(limit - bytes(expected));
    expect(bytes(String(encodePrompt(exact, [], id, true).body))).toBe(limit);
    expect(() => encodePrompt(exact + "x", [], id, true)).toThrow(/1 MiB/);
  });
});
