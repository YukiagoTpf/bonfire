import { decodeImage } from "./avatarImage";

const MAX_EDGE = 2048;
const JPEG_SOURCES = new Set(["image/jpeg", "image/jpg", "image/webp", "image/bmp", "image/avif"]);

export function draftImageMime(mime: string): "image/png" | "image/jpeg" | undefined {
  if (mime === "image/png") return mime;
  if (JPEG_SOURCES.has(mime)) return "image/jpeg";
  return undefined;
}

export function draftImageSize(width: number, height: number): { width: number; height: number } {
  const scale = Math.min(1, MAX_EDGE / Math.max(width, height));
  return { width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) };
}

async function encodeOnCanvas(file: Blob, mime: string, signal: AbortSignal): Promise<Blob | null> {
  const decoded = await decodeImage(file);
  try {
    signal.throwIfAborted();
    const { width, height } = draftImageSize(decoded.width, decoded.height);
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const context = canvas.getContext("2d");
    if (!context) return null;
    context.imageSmoothingQuality = "high";
    // JPEG has no alpha: transparent pixels would turn black.
    if (mime === "image/jpeg") {
      context.fillStyle = "#fff";
      context.fillRect(0, 0, width, height);
    }
    context.drawImage(decoded.source, 0, 0, width, height);
    return await new Promise((resolve) => canvas.toBlob(resolve, mime, 0.9));
  } finally {
    decoded.release();
  }
}

/** Re-encoding also strips metadata. Animated GIFs and unsupported formats pass through. */
export async function prepareDraftFile(
  file: Blob,
  name: string,
  signal: AbortSignal,
  encode = encodeOnCanvas,
): Promise<{ blob: Blob; name: string }> {
  const mime = draftImageMime(file.type);
  if (mime) {
    const blob = await encode(file, mime, signal).catch(() => null);
    signal.throwIfAborted();
    if (blob?.size && blob.type === mime) {
      return { blob, name: mime === "image/jpeg" ? `${name.replace(/\.[^./\\]+$/u, "")}.jpg` : name };
    }
  }
  return { blob: file, name };
}
