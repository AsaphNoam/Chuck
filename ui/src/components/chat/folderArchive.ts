// Store-only ZIP: no compression dependency and no server-side extraction.
// Paths come from entry names, never browser-supplied absolute paths.
export async function folderArchive(root: FileSystemEntry, signal?: AbortSignal): Promise<File> {
  const encoder = new TextEncoder();
  const archiveName = root.name + ".zip";
  // Match internal/attachment/store.go validateName at the upload boundary.
  if (encoder.encode(archiveName).length > 255 || /\p{Surrogate}/u.test(archiveName)) {
    throw new Error("Folder name cannot be used as an attachment name.");
  }
  const local: Uint8Array<ArrayBuffer>[] = [], central: Uint8Array<ArrayBuffer>[] = [];
  let offset = 0, count = 0, total = 22;
  const seen = new Set<string>();
  const limit = 10 * 1024 * 1024;
  const header = (length: number) => new Uint8Array(length);
  const write = (bytes: Uint8Array, at: number, value: number, short = false) => {
    const view = new DataView(bytes.buffer);
    if (short) view.setUint16(at, value, true); else view.setUint32(at, value, true);
  };
  const append = (path: string, data: Uint8Array<ArrayBuffer>, directory: boolean) => {
    const name = encoder.encode(path);
    if (++count > 1000 || name.length > 4096 || seen.has(path)) throw new Error("Folder has too many entries or invalid paths.");
    seen.add(path);
    total += 76 + name.length * 2 + data.length;
    if (total > limit) throw new Error("Folder archive exceeds 10 MiB.");
    let crc = 0xffffffff;
    for (const byte of data) {
      crc ^= byte;
      for (let bit = 0; bit < 8; bit++) crc = (crc >>> 1) ^ ((crc & 1) ? 0xedb88320 : 0);
    }
    crc = (crc ^ 0xffffffff) >>> 0;
    const entry = header(30 + name.length);
    write(entry, 0, 0x04034b50); write(entry, 4, 20, true); write(entry, 6, 0x800, true);
    write(entry, 12, 33, true); write(entry, 14, crc); write(entry, 18, data.length); write(entry, 22, data.length);
    write(entry, 26, name.length, true); entry.set(name, 30);
    const index = header(46 + name.length);
    write(index, 0, 0x02014b50); write(index, 4, 20, true); write(index, 6, 20, true);
    write(index, 8, 0x800, true); write(index, 14, 33, true); write(index, 16, crc);
    write(index, 20, data.length); write(index, 24, data.length); write(index, 28, name.length, true);
    write(index, 38, directory ? 16 : 0); write(index, 42, offset); index.set(name, 46);
    local.push(entry, data); central.push(index); offset += entry.length + data.length;
  };
  const visit = async (entry: FileSystemEntry, parent: string, depth: number): Promise<void> => {
    signal?.throwIfAborted();
    if (!entry.name || /[\\/\u0000-\u001f\u007f]/.test(entry.name) || entry.name === "." || entry.name === "..") throw new Error("Folder contains an unsupported path.");
    const path = parent + entry.name;
    if (entry.isDirectory) {
      if (depth > 32) throw new Error("Folder exceeds 32 nested directory levels.");
      append(path + "/", new Uint8Array(), true);
      const reader = (entry as FileSystemDirectoryEntry).createReader();
      for (;;) {
        signal?.throwIfAborted();
        const batch = await new Promise<FileSystemEntry[]>((resolve, reject) => {
          reader.readEntries(resolve, () => reject(new Error("Folder could not be read.")));
        });
        if (!batch.length) break;
        for (const child of batch) await visit(child, path + "/", depth + 1);
      }
    } else if (entry.isFile) {
      const file = await new Promise<File>((resolve, reject) => {
        (entry as FileSystemFileEntry).file(resolve, () => reject(new Error("Folder file could not be read.")));
      });
      signal?.throwIfAborted();
      if (file.size + total > limit) throw new Error("Folder archive exceeds 10 MiB.");
      const bytes = await new Promise<ArrayBuffer>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(reader.result as ArrayBuffer);
        reader.onerror = () => reject(new Error("Folder file could not be read."));
        reader.readAsArrayBuffer(file);
      });
      signal?.throwIfAborted();
      append(path, new Uint8Array(bytes), false);
    } else throw new Error("Folder contains an unsupported entry.");
  };
  await visit(root, "", 0);
  const end = header(22);
  write(end, 0, 0x06054b50); write(end, 8, count, true); write(end, 10, count, true);
  write(end, 12, central.reduce((sum, entry) => sum + entry.length, 0)); write(end, 16, offset);
  return new File([...local, ...central, end], archiveName, { type: "application/zip" });
}
