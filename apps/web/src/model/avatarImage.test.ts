import { describe, expect, it } from "vitest";

import {
  AVATAR_SIZE_PX,
  FIRE_KEEPER_FAMILY,
  MAX_AVATAR_BYTES,
  encodeUnderLimit,
  fireKeeperAvatarUrl,
  resolveFireKeeperAvatar,
  squareCropRect,
} from "./avatarImage";

describe("avatarImage", () => {
  it("center-crops landscape, portrait, and square dimensions to a square", () => {
    expect(squareCropRect(1200, 800)).toEqual({ sx: 200, sy: 0, side: 800 });
    expect(squareCropRect(600, 1000)).toEqual({ sx: 0, sy: 200, side: 600 });
    expect(squareCropRect(512, 512)).toEqual({ sx: 0, sy: 0, side: 512 });
    expect(squareCropRect(1, 1)).toEqual({ sx: 0, sy: 0, side: 1 });
  });

  it("builds a cache-busted same-origin persona URL for fire_keeper", () => {
    expect(FIRE_KEEPER_FAMILY).toBe("fire_keeper");
    expect(AVATAR_SIZE_PX).toBe(512);
    expect(MAX_AVATAR_BYTES).toBe(512 * 1024);
    expect(fireKeeperAvatarUrl("img-42")).toBe("/v1/personas/fire_keeper?v=img-42");
    expect(fireKeeperAvatarUrl("a/b?c=1")).toBe("/v1/personas/fire_keeper?v=a%2Fb%3Fc%3D1");
  });

  it("resolves custom vs default avatar source safely", () => {
    expect(resolveFireKeeperAvatar(undefined)).toEqual({ kind: "default" });
    expect(resolveFireKeeperAvatar({ imageId: "1", url: "" })).toEqual({ kind: "default" });
    expect(resolveFireKeeperAvatar({ imageId: "1", url: "https://evil.example/a.png" })).toEqual({ kind: "default" });
    expect(resolveFireKeeperAvatar({ imageId: "1", url: "javascript:alert(1)" })).toEqual({ kind: "default" });
    expect(resolveFireKeeperAvatar({ imageId: "1", url: "data:text/html,<svg/>" })).toEqual({ kind: "default" });

    expect(resolveFireKeeperAvatar({ imageId: "abc", url: "/v1/personas/fire_keeper?v=abc" })).toEqual({
      kind: "custom",
      imageId: "abc",
      url: "/v1/personas/fire_keeper?v=abc",
    });
    expect(resolveFireKeeperAvatar({ imageId: "fixture", url: "data:image/png;base64,AAAA" })).toEqual({
      kind: "custom",
      imageId: "fixture",
      url: "data:image/png;base64,AAAA",
    });
  });

  it("steps down quality and falls back from webp to jpeg to stay under 512 KB", async () => {
    const tried: Array<{ mime: string; quality: number }> = [];
    const blob = await encodeUnderLimit(async (mime, quality) => {
      tried.push({ mime, quality });
      if (mime === "image/webp") return null; // simulate browser without webp canvas export
      const bytes = quality > 0.7 ? MAX_AVATAR_BYTES + 100 : 120_000;
      return new Blob([new Uint8Array(bytes)], { type: mime });
    });

    expect(blob.type).toBe("image/jpeg");
    expect(blob.size).toBe(120_000);
    expect(tried.some((t) => t.mime === "image/webp")).toBe(true);
    expect(tried.some((t) => t.mime === "image/jpeg" && t.quality <= 0.7)).toBe(true);
  });

  it("throws a clear Chinese error when no encoded output fits under the limit", async () => {
    await expect(
      encodeUnderLimit(async (mime) => new Blob([new Uint8Array(MAX_AVATAR_BYTES + 1)], { type: mime })),
    ).rejects.toThrow("512 KB");
  });
});
