// The agent header's Copy thread identity (FS-03.R62), the transcript's Copy
// selection (FS-03.R63) and message Copy (FS-01.R62) share one clipboard path so
// the availability check and the "Copy failed" wording cannot drift apart
// (INV §2). Failures surface as a toast rather than silently doing nothing
// (INV §8). The result says whether the write succeeded, for callers that show
// copied feedback.
export function copyText(text: string, pushError: (title: string, body: string) => void): Promise<boolean> {
  if (!navigator.clipboard) {
    pushError("Copy failed", "Clipboard access is not available in this browser.");
    return Promise.resolve(false);
  }
  return navigator.clipboard.writeText(text).then(() => true, (error) => {
    pushError("Copy failed", error instanceof Error ? error.message : String(error));
    return false;
  });
}

/** The clipboard reliably accepts only PNG images, so other formats are
 *  redrawn as PNG (a GIF's first frame). */
async function pngBlob(image: Blob): Promise<Blob> {
  if (image.type === "image/png") return image;
  const bitmap = await createImageBitmap(image);
  const canvas = document.createElement("canvas");
  canvas.width = bitmap.width;
  canvas.height = bitmap.height;
  // Without a 2D context nothing is drawn, so encoding would copy a blank image.
  const context = canvas.getContext("2d");
  if (!context) {
    bitmap.close();
    throw new Error("The image could not be converted.");
  }
  context.drawImage(bitmap, 0, 0);
  bitmap.close();
  return new Promise((resolve, reject) => canvas.toBlob((png) => png ? resolve(png) : reject(new Error("The image could not be converted.")), "image/png"));
}

/** Copy image (FS-03.R138) shares copyText's availability check and failure
 *  toast. The PNG is handed over as a promise so the write starts inside the
 *  menu click, which Safari requires. */
export function copyImage(image: Blob, pushError: (title: string, body: string) => void): Promise<boolean> {
  if (!navigator.clipboard?.write || typeof ClipboardItem === "undefined") {
    pushError("Copy failed", "Copying images is not available in this browser.");
    return Promise.resolve(false);
  }
  return navigator.clipboard.write([new ClipboardItem({ "image/png": pngBlob(image) })]).then(() => true, (error) => {
    pushError("Copy failed", error instanceof Error ? error.message : String(error));
    return false;
  });
}
