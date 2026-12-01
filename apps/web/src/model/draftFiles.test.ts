import { describe, expect, it, vi } from "vitest";

import { attachmentSendBlock, DraftFiles, draftFilesFor } from "./draftFiles";
import { MaybeDoneError, type Transport } from "./transport";

const SESSION = "m1/native/claude:a";
const file = new File(["hello"], "notes.txt", { type: "text/plain" });
const upload = async (_session: string, blob: Blob, name: string) => ({ blobId: name, name, mime: blob.type, size: blob.size });
const noop = () => undefined;

describe("attachment drafts", () => {
  it("rejects oversized files before uploading and names the first file over the draft count", async () => {
    const draft = new DraftFiles();
    const sendFile = vi.fn(upload);
    for (const [mime, limit] of [["image/png", 20], ["video/mp4", 500], ["application/pdf", 100]] as const) {
      const huge = new File([], "huge", { type: mime });
      Object.defineProperty(huge, "size", { value: limit * 1024 * 1024 + 1 });
      expect(draft.add([{ file: huge, name: huge.name }], SESSION, sendFile, noop)).toEqual({ count: 0, error: "huge 超过 " + limit + " MB" });
    }
    expect(sendFile).not.toHaveBeenCalled();
    const picked = Array.from({ length: 11 }, (_, i) => ({ file, name: "notes-" + i + ".txt" }));
    expect(draft.add(picked, SESSION, sendFile, noop)).toEqual({ count: 10, error: "notes-10.txt 没加上，一条消息最多加 10 个文件" });
    await vi.waitFor(() => expect(sendFile).toHaveBeenCalledTimes(10));
  });

  it("blocks sends while uploading or failed, then retries and keeps the same file", async () => {
    const draft = new DraftFiles();
    const send = vi.fn().mockResolvedValue(undefined);
    const transport = { send } as unknown as Transport;
    const fail = vi.fn();
    const sendFile = vi.fn(upload).mockRejectedValueOnce(new Error("offline"));
    draft.add([{ file, name: file.name }], SESSION, sendFile, fail);
    const id = draft.getSnapshot().files[0]!.id;
    expect(attachmentSendBlock(draft.getSnapshot().files, false)).toBe("文件还在上传");
    expect(draft.send(transport, SESSION, "hi")).toBeUndefined();
    await vi.waitFor(() => expect(fail).toHaveBeenCalledWith("notes.txt 没传上去：offline"));
    expect(attachmentSendBlock(draft.getSnapshot().files, false)).toBe("有文件没传上去");
    expect(send).not.toHaveBeenCalled();
    draft.retry(id, SESSION, sendFile, fail);
    await vi.waitFor(() => expect(draft.getSnapshot().files[0]).toMatchObject({ id, state: "done" }));
    await draft.send(transport, SESSION, "");
    expect(send).toHaveBeenCalledWith(SESSION, "", undefined, expect.any(String), [{ blobId: file.name, name: file.name, mime: file.type, size: file.size }]);
    expect(draft.getSnapshot().files).toEqual([]);
  });

  it("removing a file aborts work and revokes its preview even if the upload later completes", async () => {
    const draft = new DraftFiles();
    const png = new File(["image"], "shot.png", { type: "image/png" });
    const revoke = vi.spyOn(URL, "revokeObjectURL");
    let finish!: (result: Awaited<ReturnType<typeof upload>>) => void;
    const sendFile = vi.fn<Transport["upload"]>(() => new Promise((resolve) => { finish = resolve; }));
    try {
      draft.add([{ file: png, name: png.name }], SESSION, sendFile, noop);
      const item = draft.getSnapshot().files[0]!;
      await vi.waitFor(() => expect(sendFile).toHaveBeenCalledTimes(1));
      draft.remove(item.id);
      expect(sendFile.mock.calls[0]?.[3]?.aborted).toBe(true);
      expect(revoke).toHaveBeenCalledWith(item.previewUrl);
      finish(await upload(SESSION, png, png.name));
      expect(draft.getSnapshot().files).toEqual([]);
    } finally {
      revoke.mockRestore();
    }
  });

  it("retains attachments on safe failures and clears only the sent files after acknowledgement", async () => {
    const draft = new DraftFiles();
    let finish!: () => void;
    const send = vi.fn().mockRejectedValueOnce(new Error("rejected")).mockImplementationOnce(() => new Promise<void>((resolve) => { finish = resolve; }));
    const transport = { send } as unknown as Transport;
    draft.add([{ file, name: file.name }], SESSION, upload, noop);
    await vi.waitFor(() => expect(draft.getSnapshot().files[0]?.state).toBe("done"));
    await expect(draft.send(transport, SESSION, "hi")).rejects.toThrow("rejected");
    const retry = draft.send(transport, SESSION, "hi");
    expect(send.mock.calls[0]?.[3]).toBe(send.mock.calls[1]?.[3]);
    expect(draft.send(transport, SESSION, "hi")).toBeUndefined();
    draft.add([{ file, name: "new.txt" }], SESSION, upload, noop);
    finish();
    await retry;
    expect(draft.getSnapshot().files.map((item) => item.name)).toEqual(["new.txt"]);
    await vi.waitFor(() => expect(draft.getSnapshot().files[0]?.state).toBe("done"));

    send.mockRejectedValueOnce(new MaybeDoneError("uncertain"));
    await expect(draft.send(transport, SESSION, "hi")).rejects.toThrow("uncertain");
    expect(draft.getSnapshot().files).toEqual([]);
  });

  it("keeps drafts across pane mounts and isolates sessions and connections", () => {
    const left = {} as Transport;
    const right = {} as Transport;
    expect(draftFilesFor(left, SESSION)).toBe(draftFilesFor(left, SESSION));
    expect(draftFilesFor(left, SESSION)).not.toBe(draftFilesFor(left, SESSION + "b"));
    expect(draftFilesFor(left, SESSION)).not.toBe(draftFilesFor(right, SESSION));
  });
});
