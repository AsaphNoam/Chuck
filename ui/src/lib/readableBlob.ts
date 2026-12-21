// Proves a browser can read a file's bytes by reading at most one byte. A
// dropped folder or a file the browser lost access to fails here instead of
// failing later inside a request body (FS-03.R86, INV §22).
export function blobReadable(blob: Blob): Promise<boolean> {
  return new Promise((resolve) => {
    try {
      const reader = new FileReader();
      reader.onload = () => resolve(true);
      reader.onerror = () => resolve(false);
      reader.readAsArrayBuffer(blob.slice(0, 1));
    } catch {
      resolve(false);
    }
  });
}
