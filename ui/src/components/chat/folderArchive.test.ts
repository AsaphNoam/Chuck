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
