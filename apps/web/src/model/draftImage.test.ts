import { describe, expect, it, vi } from "vitest";

import { draftImageMime, draftImageSize, prepareDraftFile } from "./draftImage";

describe("draft image preparation", () => {
  it("bounds the long edge, preserves aspect ratio, and leaves small images at their size", () => {
    expect(draftImageSize(4096, 2048)).toEqual({ width: 2048, height: 1024 });
    expect(draftImageSize(1000, 3000)).toEqual({ width: 683, height: 2048 });
    expect(draftImageSize(1, 8000)).toEqual({ width: 1, height: 2048 });
    expect(draftImageSize(400, 300)).toEqual({ width: 400, height: 300 });
  });

  it("keeps PNG, encodes the other selected raster formats as JPEG, and leaves GIF and video as-is", () => {
    expect(draftImageMime("image/png")).toBe("image/png");
    for (const mime of ["image/jpeg", "image/webp", "image/bmp", "image/avif"]) expect(draftImageMime(mime)).toBe("image/jpeg");
    for (const mime of ["image/gif", "video/mp4", "image/svg+xml"]) expect(draftImageMime(mime)).toBeUndefined();
  });

  it("uses the JPEG extension after encoding and falls back to the original on decoder failure", async () => {
    const signal = new AbortController().signal;
    const file = new File(["source"], "shot.webp", { type: "image/webp" });
    const jpeg = new Blob(["result"], { type: "image/jpeg" });
    const encode = vi.fn().mockResolvedValueOnce(jpeg).mockRejectedValueOnce(new Error("decode error"));
    await expect(prepareDraftFile(file, file.name, signal, encode)).resolves.toEqual({ blob: jpeg, name: "shot.jpg" });
    expect(encode).toHaveBeenCalledWith(file, "image/jpeg", signal);
    await expect(prepareDraftFile(file, file.name, signal, encode)).resolves.toEqual({ blob: file, name: "shot.webp" });
    const gif = new File(["source"], "demo.gif", { type: "image/gif" });
    await expect(prepareDraftFile(gif, gif.name, signal, encode)).resolves.toEqual({ blob: gif, name: gif.name });
    expect(encode).toHaveBeenCalledTimes(2);
  });
});
