import { describe, expect, it } from "vitest";

import { attachmentKind, blobUrl, byteSize, safeMediaUrl } from "./attachments";

const VALID_ID = "0123456789abcdef0123456789abcdef";

describe("attachments helpers", () => {
  it("builds same-origin blob URLs and rejects invalid blob ids", () => {
    expect(blobUrl(VALID_ID, "m1/native/claude:a")).toBe(`/v1/blobs/${VALID_ID}?session=m1%2Fnative%2Fclaude%3Aa`);
    expect(blobUrl("", "m1/native/claude:a")).toBeUndefined();
    expect(blobUrl("../etc/passwd", "m1/native/claude:a")).toBeUndefined();
    expect(blobUrl("0123456789abcdef", "m1/native/claude:a")).toBeUndefined();
    expect(blobUrl("0123456789ABCDEF0123456789ABCDEF", "m1/native/claude:a")).toBeUndefined();
  });

  it("allows only same-origin blob paths, blob: URLs, and safe raster data URLs", () => {
    expect(safeMediaUrl(`/v1/blobs/${VALID_ID}?session=m1%2Fnative%2Fclaude%3Aa`)).toBe(`/v1/blobs/${VALID_ID}?session=m1%2Fnative%2Fclaude%3Aa`);
    expect(safeMediaUrl("blob:https://hub.example.com/abc")).toBe("blob:https://hub.example.com/abc");
    expect(safeMediaUrl("data:image/png;base64,iVBORw0KGgo=")).toBe("data:image/png;base64,iVBORw0KGgo=");
    expect(safeMediaUrl("javascript:alert(1)")).toBeUndefined();
    expect(safeMediaUrl("data:text/html;base64,PHNjcmlwdD4=")).toBeUndefined();
    expect(safeMediaUrl("data:image/svg+xml;base64,PHN2Zz4=")).toBeUndefined();
    expect(safeMediaUrl("https://evil.example.com/a.png")).toBeUndefined();
    expect(safeMediaUrl("/v1/blobs/../secret")).toBeUndefined();
  });

  it("never classifies HTML or SVG as inline images or videos", () => {
    expect(attachmentKind("image/png", "shot.png")).toBe("image");
    expect(attachmentKind("image/webp; charset=binary", "a.webp")).toBe("image");
    expect(attachmentKind("video/mp4", "demo.mp4")).toBe("video");
    expect(attachmentKind("text/html", "report.html")).toBe("file");
    expect(attachmentKind("text/html; charset=utf-8", "index")).toBe("file");
    expect(attachmentKind("application/octet-stream", "page.htm")).toBe("file");
    expect(attachmentKind("image/svg+xml", "icon.svg")).toBe("file");
    expect(attachmentKind("application/pdf", "spec.pdf")).toBe("file");
  });

  it("formats byte sizes cleanly", () => {
    expect(byteSize(0)).toBe("");
    expect(byteSize(512)).toBe("512 B");
    expect(byteSize(2048)).toBe("2.0 KB");
    expect(byteSize(128 * 1024)).toBe("128 KB");
    expect(byteSize(2.5 * 1024 * 1024)).toBe("2.5 MB");
  });
});
