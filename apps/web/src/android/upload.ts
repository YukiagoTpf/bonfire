import { encodeBase64, type AndroidBridge } from "./bridge";

const CHUNK_BYTES = 256 * 1024;

export function androidUploader(bridge: Pick<AndroidBridge, "uploadStart" | "uploadChunk" | "uploadEnd" | "uploadAbort">) {
  return async (query: URLSearchParams, file: Blob, name: string, signal?: AbortSignal): Promise<Response> => {
    signal?.throwIfAborted();
    const type = file.type || "application/octet-stream";
    const { upload } = await bridge.uploadStart({ query: query.toString(), size: file.size, type, name });
    let aborted = false;
    const cancelNative = () => {
      if (aborted) return;
      aborted = true;
      try { bridge.uploadAbort(upload); } catch { /* The page or native transfer can already be gone. */ }
    };
    let cancelWait: (() => void) | undefined;
    const cancelled = signal && new Promise<never>((_resolve, reject) => {
      cancelWait = () => {
        cancelNative();
        reject(signal.reason);
      };
      signal.addEventListener("abort", cancelWait, { once: true });
    });
    const stream = async () => {
      for (let offset = 0; offset < file.size; offset += CHUNK_BYTES) {
        signal?.throwIfAborted();
        const bytes = await file.slice(offset, offset + CHUNK_BYTES).arrayBuffer();
        signal?.throwIfAborted();
        await bridge.uploadChunk(upload, encodeBase64(new Uint8Array(bytes)));
      }
      signal?.throwIfAborted();
      const { status, body } = await bridge.uploadEnd(upload);
      signal?.throwIfAborted();
      const json = status === 204 || status === 205 || status === 304 ? null
        : typeof body === "string" ? body : JSON.stringify(body);
      return new Response(json, { status });
    };
    try {
      return await (cancelled ? Promise.race([stream(), cancelled]) : stream());
    } catch (error) {
      cancelNative();
      signal?.throwIfAborted();
      throw error;
    } finally {
      if (cancelWait) signal?.removeEventListener("abort", cancelWait);
    }
  };
}
