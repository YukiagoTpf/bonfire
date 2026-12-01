import type { FireKeeperAvatarView } from "./types";

/** Hub persona family key used for the Fire Keeper avatar (internal/hub/avatars.go). */
export const FIRE_KEEPER_FAMILY = "fire_keeper";

/** Target square avatar edge length in pixels (docs/layout.md 12.3). */
export const AVATAR_SIZE_PX = 512;

/** Maximum encoded avatar byte size accepted by the hub (512 KB). */
export const MAX_AVATAR_BYTES = 512 * 1024;

const ALLOWED_MIMES = new Set(["image/webp", "image/jpeg", "image/png"]);
const QUALITY_LADDER: ReadonlyArray<{ mime: "image/webp" | "image/jpeg"; quality: number }> = [
  { mime: "image/webp", quality: 0.9 },
  { mime: "image/webp", quality: 0.8 },
  { mime: "image/webp", quality: 0.68 },
  { mime: "image/webp", quality: 0.55 },
  { mime: "image/jpeg", quality: 0.9 },
  { mime: "image/jpeg", quality: 0.8 },
  { mime: "image/jpeg", quality: 0.68 },
  { mime: "image/jpeg", quality: 0.55 },
  { mime: "image/jpeg", quality: 0.42 },
];

export type FireKeeperAvatarSource =
  | { kind: "custom"; url: string; imageId: string }
  | { kind: "default" };

/** Cache-busted same-origin URL for the Fire Keeper persona image on the hub. */
export function fireKeeperAvatarUrl(imageId: string): string {
  return `/v1/personas/${FIRE_KEEPER_FAMILY}?v=${encodeURIComponent(imageId)}`;
}

/**
 * Resolves whether the Fire Keeper should render a synced custom picture or fall
 * back to the default app icon. Only same-origin persona URLs and raster image
 * data/blob URLs are accepted.
 */
export function resolveFireKeeperAvatar(avatar?: FireKeeperAvatarView): FireKeeperAvatarSource {
  const url = avatar?.url?.trim();
  if (!url) return { kind: "default" };
  const safe =
    url.startsWith("/v1/personas/") ||
    /^data:image\/(?:png|jpeg|webp);base64,/iu.test(url) ||
    url.startsWith("blob:");
  if (!safe) return { kind: "default" };
  return { kind: "custom", url, imageId: avatar?.imageId ?? "" };
}

/** Center-crop square source rectangle inside an image of size `width × height`. */
export function squareCropRect(width: number, height: number): { sx: number; sy: number; side: number } {
  const w = Math.max(1, Math.floor(width));
  const h = Math.max(1, Math.floor(height));
  const side = Math.min(w, h);
  return {
    sx: Math.floor((w - side) / 2),
    sy: Math.floor((h - side) / 2),
    side,
  };
}

/**
 * Tries encoding an already-scaled 512×512 canvas across WebP/JPEG quality steps
 * until the output fits within `limit` bytes.
 */
export async function encodeUnderLimit(
  encode: (mime: "image/webp" | "image/jpeg", quality: number) => Promise<Blob | null>,
  limit = MAX_AVATAR_BYTES,
): Promise<Blob> {
  let producedAny = false;
  for (const step of QUALITY_LADDER) {
    const blob = await encode(step.mime, step.quality);
    if (!blob || blob.size === 0 || !ALLOWED_MIMES.has(blob.type)) continue;
    producedAny = true;
    if (blob.size <= limit) return blob;
  }
  if (!producedAny) throw new Error("没法处理这张图片，换一张试试");
  throw new Error("图片太大，压缩后仍超过 512 KB，换一张试试");
}

export async function decodeImage(file: Blob): Promise<{ source: CanvasImageSource; width: number; height: number; release: () => void }> {
  if (typeof createImageBitmap === "function") {
    try {
      const bitmap = await createImageBitmap(file);
      return { source: bitmap, width: bitmap.width, height: bitmap.height, release: () => bitmap.close() };
    } catch {
      // Fall through to HTMLImageElement decoding.
    }
  }
  const objectUrl = URL.createObjectURL(file);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.addEventListener("load", () => resolve(el), { once: true });
      el.addEventListener("error", () => reject(new Error("读不了这张图片")), { once: true });
      el.src = objectUrl;
    });
    return {
      source: img,
      width: img.naturalWidth || img.width,
      height: img.naturalHeight || img.height,
      release: () => URL.revokeObjectURL(objectUrl),
    };
  } catch (e) {
    URL.revokeObjectURL(objectUrl);
    throw e;
  }
}

/**
 * Center-crops a chosen image to a square, scales it to 512×512, and encodes it
 * as WebP/JPEG under the hub's 512 KB limit (docs/layout.md 12.3).
 */
export async function prepareSquareAvatar(file: Blob): Promise<Blob> {
  if (file.type && !file.type.startsWith("image/")) {
    throw new Error("请选择图片文件");
  }
  let decoded: Awaited<ReturnType<typeof decodeImage>>;
  try {
    decoded = await decodeImage(file);
  } catch {
    throw new Error("没法读取这张图片，换一张试试");
  }
  try {
    const canvas = document.createElement("canvas");
    canvas.width = AVATAR_SIZE_PX;
    canvas.height = AVATAR_SIZE_PX;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("浏览器不支持处理图片");
    const { sx, sy, side } = squareCropRect(decoded.width, decoded.height);
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(decoded.source, sx, sy, side, side, 0, 0, AVATAR_SIZE_PX, AVATAR_SIZE_PX);
    return await encodeUnderLimit(
      (mime, quality) =>
        new Promise<Blob | null>((resolve) => {
          canvas.toBlob((blob) => resolve(blob), mime, quality);
        }),
    );
  } finally {
    decoded.release();
  }
}
