import { expect, it } from "vitest";
import { execFileSync } from "node:child_process";
import { folderArchive } from "./folderArchive";

function directory(name: string, children: FileSystemEntry[]): FileSystemEntry {
  return { name, isDirectory: true, createReader: () => {
    let index = 0;
    return { readEntries: (done: (entries: FileSystemEntry[]) => void) => done(index < children.length ? [children[index++]] : []) };
  } } as unknown as FileSystemEntry;
}
function file(name: string, content: string): FileSystemEntry {
  return { name, isFile: true, file: (done: (value: File) => void) => done(new File([content], name)) } as unknown as FileSystemEntry;
}

// FS-03.R86: decode with an independent ZIP reader, including CRC validation.
it("preserves nested UTF-8 paths, bytes, hidden files and empty directories", async () => {
  const zip = await folderArchive(directory("skill", [file(".hidden", "secret"), directory("nested", [file("é.md", "hello")]), directory("empty", [])]));
  const bytes = await new Promise<ArrayBuffer>((resolve) => {
    const reader = new FileReader(); reader.onload = () => resolve(reader.result as ArrayBuffer); reader.readAsArrayBuffer(zip);
  });
  const decoded = execFileSync("python3", ["-c", "import sys,zipfile,io,json; z=zipfile.ZipFile(io.BytesIO(sys.stdin.buffer.read())); assert z.testzip() is None; print(json.dumps({n:z.read(n).decode() for n in z.namelist()}))"], { input: Buffer.from(bytes) });
  expect(JSON.parse(decoded.toString())).toEqual({ "skill/": "", "skill/.hidden": "secret", "skill/nested/": "", "skill/nested/é.md": "hello", "skill/empty/": "" });
});
it("refuses unsafe paths and oversized folders atomically", async () => {
  await expect(folderArchive(directory("skill", [file("../bad", "x")]))).rejects.toThrow("unsupported path");
  await expect(folderArchive(directory("skill", [file("big", "x".repeat(10 * 1024 * 1024))]))).rejects.toThrow("10 MiB");
});

// FS-03.A65: depth counts directories below the root, with room for a leaf.
it("accepts a leaf below 32 nested directories and refuses the 33rd directory", async () => {
  let child = file("leaf", "contents");
  for (let i = 0; i < 32; i++) child = directory("nested", [child]);
  await expect(folderArchive(directory("root", [child]))).resolves.toMatchObject({ name: "root.zip" });
  await expect(folderArchive(directory("root", [directory("extra", [child])]))).rejects.toThrow("32 nested directory levels");
});

it("accepts 1,000 entries including the root and refuses one more", async () => {
  const children = Array.from({ length: 999 }, (_, i) => directory(String(i), []));
  await expect(folderArchive(directory("root", children))).resolves.toMatchObject({ name: "root.zip" });
  await expect(folderArchive(directory("root", [...children, directory("extra", [])]))).rejects.toThrow("too many entries");
});

it("accepts exactly 10 MiB including ZIP overhead and refuses one more byte", async () => {
  // Two local headers, two central headers, both paths written twice, and the end record.
  const overhead = 2 * (30 + 46) + 2 * ("root/".length + "root/f".length) + 22;
  const limit = 10 * 1024 * 1024;
  const contents = "x".repeat(limit - overhead);
  await expect(folderArchive(directory("root", [file("f", contents)]))).resolves.toMatchObject({ size: limit });
  await expect(folderArchive(directory("root", [file("f", contents + "x")]))).rejects.toThrow("10 MiB");
});

it("enforces the host's 255 UTF-8 byte attachment name limit and rejects DEL", async () => {
  const longest = "é".repeat(125) + "x";
  await expect(folderArchive(directory(longest, []))).resolves.toMatchObject({ name: longest + ".zip" });
  await expect(folderArchive(directory(longest + "x", []))).rejects.toThrow("attachment name");
  await expect(folderArchive(directory("bad\x7f", []))).rejects.toThrow("unsupported path");
});
