// Attachment and media URL/type safety helpers (docs/protocol.md §3.4, §6.1).
// Fail closed on untrusted blob IDs, URLs and MIME types: attachments are
// never rendered as HTML or inline SVG.

const VALID_BLOB_ID = /^[0-9a-f]{32}$/u;

const BLOB_PATH = /^\/v1\/blobs\/[0-9a-f]{32}(?:\?[^#]*)?$/u;
const SAFE_DATA_IMAGE = /^data:image\/(?:png|jpeg|webp|gif);base64,[A-Za-z0-9+/=]+$/u;

const RASTER_IMAGE_MIMES = new Set(["image/png", "image/jpeg", "image/jpg", "image/webp", "image/gif", "image/avif", "image/bmp"]);
const SAFE_VIDEO_MIMES = new Set(["video/mp4", "video/webm", "video/quicktime", "video/ogg"]);

/** Same-origin blob URL for GET /v1/blobs/{id}?session=...; undefined if blobId is invalid. */
export function blobUrl(blobId: string, sessionKey: string): string | undefined {
  if (!VALID_BLOB_ID.test(blobId)) return undefined;
  const query = sessionKey ? `?session=${encodeURIComponent(sessionKey)}` : "";
  return `/v1/blobs/${blobId}${query}`;
}

/**
 * Only allows same-origin /v1/blobs/{id}, browser blob: URLs, or raster
 * data: images (for gallery fixtures). Blocks javascript:, data:text/html,
 * SVG data URLs, path traversal and third-party origins.
 */
export function safeMediaUrl(url: string | undefined): string | undefined {
  if (!url) return undefined;
  if (BLOB_PATH.test(url)) return url;
  if (url.startsWith("blob:")) return url;
  if (SAFE_DATA_IMAGE.test(url)) return url;
  return undefined;
}

/**
 * How the timeline renders an attachment: safe raster image, browser video,
 * or downloadable file card. HTML and SVG are always "file" (never rendered
 * as active HTML/SVG).
 */
export function attachmentKind(mime: string, name = ""): "image" | "video" | "file" {
  const base = (mime.split(";", 1)[0] ?? "").trim().toLowerCase();
  if (base === "text/html" || /\.html?$/iu.test(name.trim())) return "file";
  if (RASTER_IMAGE_MIMES.has(base)) return "image";
  if (SAFE_VIDEO_MIMES.has(base)) return "video";
  return "file";
}

/** Human-readable file size: 512 B, 2.0 KB, 128 KB, 2.5 MB. */
export function byteSize(bytes: number | undefined): string {
  if (!bytes || bytes <= 0) return "";
  if (bytes < 1024) return `${bytes} B`;
  const kb = bytes / 1024;
  if (kb < 1024) return `${kb < 10 ? kb.toFixed(1) : Math.round(kb)} KB`;
  const mb = kb / 1024;
  if (mb < 1024) return `${mb.toFixed(1)} MB`;
  return `${(mb / 1024).toFixed(1)} GB`;
}
