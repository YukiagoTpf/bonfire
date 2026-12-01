import { describe, expect, it, vi } from "vitest";

import { decodeBase64 } from "./bridge";
import { androidUploader } from "./upload";

const chunkSize = 256 * 1024;
const query = new URLSearchParams({ session: "machine/env/session", name: "file.bin" });
const makeBridge = () => ({
  uploadStart: vi.fn(async () => ({ upload: "one" })),
  uploadChunk: vi.fn(async (_upload: string, _b64: string) => {}),
  uploadEnd: vi.fn(async () => ({ status: 201, body: '{"name":"file.bin"}' })),
  uploadAbort: vi.fn(),
});

describe("Android uploads", () => {
  it("sends 256 KiB chunks and waits for each acknowledgement", async () => {
    const bridge = makeBridge();
    let acknowledge!: () => void;
    bridge.uploadChunk.mockImplementationOnce(() => new Promise((resolve) => { acknowledge = resolve; }));
    const file = new File([new Uint8Array(chunkSize + 1).fill(128)], "file.bin");
    const uploading = androidUploader(bridge)(query, file, file.name);
    await vi.waitFor(() => expect(bridge.uploadChunk).toHaveBeenCalledTimes(1));
    expect(bridge.uploadStart).toHaveBeenCalledExactlyOnceWith({
      query: query.toString(), size: chunkSize + 1, type: "application/octet-stream", name: file.name,
    });
    expect(bridge.uploadEnd).not.toHaveBeenCalled();
    acknowledge();
    const response = await uploading;
    const sizes = bridge.uploadChunk.mock.calls.map(([, b64]) => decodeBase64(b64).byteLength);
    expect(sizes).toEqual([chunkSize, 1]);
    expect(response.status).toBe(201);
    await expect(response.json()).resolves.toEqual({ name: "file.bin" });
    expect(bridge.uploadAbort).not.toHaveBeenCalled();
  });

  it("aborts a native upload even if cancelled before its id arrives", async () => {
    const bridge = makeBridge();
    let accept!: (value: { upload: string }) => void;
    bridge.uploadStart.mockImplementationOnce(() => new Promise((resolve) => { accept = resolve; }));
    const controller = new AbortController();
    const uploading = androidUploader(bridge)(query, new Blob(["content"]), "file.bin", controller.signal);
    controller.abort();
    accept({ upload: "one" });
    await expect(uploading).rejects.toMatchObject({ name: "AbortError" });
    expect(bridge.uploadAbort).toHaveBeenCalledExactlyOnceWith("one");
    expect(bridge.uploadChunk).not.toHaveBeenCalled();
    expect(bridge.uploadEnd).not.toHaveBeenCalled();
  });

  it("cancels the native upload on chunk failure", async () => {
    const bridge = makeBridge();
    bridge.uploadChunk.mockRejectedValueOnce(new Error("native error"));
    await expect(androidUploader(bridge)(query, new Blob(["content"]), "file.bin")).rejects.toThrow("native error");
    expect(bridge.uploadAbort).toHaveBeenCalledExactlyOnceWith("one");
    expect(bridge.uploadEnd).not.toHaveBeenCalled();
  });

  it("returns from cancellation without waiting for an in-flight chunk", async () => {
    const bridge = makeBridge();
    let acknowledge!: () => void;
    bridge.uploadChunk.mockImplementationOnce(() => new Promise((resolve) => { acknowledge = resolve; }));
    const controller = new AbortController();
    const uploading = androidUploader(bridge)(query, new Blob(["content"]), "file.bin", controller.signal);
    await vi.waitFor(() => expect(bridge.uploadChunk).toHaveBeenCalledOnce());
    controller.abort();
    await expect(uploading).rejects.toMatchObject({ name: "AbortError" });
    expect(bridge.uploadAbort).toHaveBeenCalledExactlyOnceWith("one");
    acknowledge();
    await Promise.resolve();
    expect(bridge.uploadEnd).not.toHaveBeenCalled();
  });
});
