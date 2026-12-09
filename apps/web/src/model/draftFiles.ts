import { useSyncExternalStore } from "react";

import { attachmentKind, blobUrl } from "./attachments";
import { prepareDraftFile } from "./draftImage";
import { DraftId } from "./messageId";
import { putBack, type SendOptions, type Transport, type UploadedFile } from "./transport";
import type { AttachmentView, Delivery } from "./types";

export interface DraftSendStart {
  messageId: string;
  uploaded: UploadedFile[];
  attachments: AttachmentView[];
  promise: Promise<void>;
}

export interface DraftFile {
  id: string;
  file: File;
  name: string;
  mime: string;
  size: number;
  previewUrl?: string;
  state: "uploading" | "done" | "failed";
  uploaded?: UploadedFile;
  error?: string;
}

const MAX_FILES = 10;
const MB = 1024 * 1024;

function fileLimitMb(mime: string): number {
  return mime.startsWith("image/") ? 20 : mime.startsWith("video/") ? 500 : 100;
}

export function attachmentSendBlock(files: readonly Pick<DraftFile, "state">[], sending: boolean): string | undefined {
  if (files.some((file) => file.state === "failed")) return "有文件没传上去";
  if (files.some((file) => file.state === "uploading")) return "文件还在上传";
  if (sending) return "正在发送消息";
  return undefined;
}

type DraftSnapshot = { files: DraftFile[]; sending: boolean };
type Upload = Transport["upload"];

/** An in-memory draft that can outlive any view of the session. */
export class DraftFiles {
  private snapshot: DraftSnapshot = { files: [], sending: false };
  private readonly listeners = new Set<() => void>();
  private readonly uploads = new Map<string, AbortController>();
  private readonly messageId = new DraftId();

  getSnapshot = (): DraftSnapshot => this.snapshot;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  private update(next: DraftSnapshot): void {
    this.snapshot = next;
    for (const listener of this.listeners) listener();
  }

  add(
    candidates: readonly { file: File; name: string }[],
    sessionId: string,
    upload: Upload,
    onFailure: (text: string) => void,
  ): { count: number; error?: string } {
    const added: DraftFile[] = [];
    let error: string | undefined;
    for (const { file, name } of candidates) {
      const mime = file.type || "application/octet-stream";
      const limit = fileLimitMb(mime);
      if (file.size > limit * MB) {
        error ??= `${name} 超过 ${limit} MB`;
        continue;
      }
      if (this.snapshot.files.length + added.length >= MAX_FILES) {
        error ??= `${name} 没加上，一条消息最多加 ${MAX_FILES} 个文件`;
        break;
      }
      const previewUrl = attachmentKind(mime, name) === "image" ? URL.createObjectURL(file) : undefined;
      added.push({ id: crypto.randomUUID(), file, name, mime, size: file.size, previewUrl, state: "uploading" });
    }
    if (added.length) {
      this.update({ ...this.snapshot, files: [...this.snapshot.files, ...added] });
      for (const item of added) void this.upload(item, sessionId, upload, onFailure);
    }
    return { count: added.length, error };
  }

  private async upload(item: DraftFile, sessionId: string, upload: Upload, onFailure: (text: string) => void): Promise<void> {
    const controller = new AbortController();
    const { signal } = controller;
    this.uploads.set(item.id, controller);
    let next: DraftFile;
    try {
      const { blob, name } = await prepareDraftFile(item.file, item.name, signal);
      signal.throwIfAborted();
      const uploaded = await upload(sessionId, blob, name, signal);
      next = { ...item, state: "done", uploaded, error: undefined };
    } catch (e) {
      const reason = e instanceof Error ? e.message : String(e);
      next = { ...item, state: "failed", error: `${item.name} 没传上去：${reason}` };
    } finally {
      this.uploads.delete(item.id);
    }
    if (signal.aborted) return;
    this.replace(next);
    if (next.error) onFailure(next.error);
  }

  private replace(item: DraftFile): void {
    this.update({ ...this.snapshot, files: this.snapshot.files.map((file) => file.id === item.id ? item : file) });
  }

  retry(id: string, sessionId: string, upload: Upload, onFailure: (text: string) => void): void {
    const item = this.snapshot.files.find((file) => file.id === id);
    if (item?.state !== "failed") return;
    const next: DraftFile = { ...item, state: "uploading", error: undefined };
    this.replace(next);
    void this.upload(next, sessionId, upload, onFailure);
  }

  remove(id: string): void {
    this.removeFiles(new Set([id]));
  }

  private removeFiles(ids: ReadonlySet<string>): void {
    const files = this.snapshot.files.filter((file) => {
      if (!ids.has(file.id)) return true;
      this.uploads.get(file.id)?.abort();
      if (file.previewUrl) URL.revokeObjectURL(file.previewUrl);
      return false;
    });
    if (files.length !== this.snapshot.files.length) this.update({ ...this.snapshot, files });
  }

  clear(): void {
    this.removeFiles(new Set(this.snapshot.files.map((file) => file.id)));
    this.messageId.sent();
  }

  /** Starts a send and exposes its message id and attachment metadata synchronously. */
  startSend(transport: Transport, sessionId: string, text: string, delivery?: Delivery, options?: SendOptions): DraftSendStart | undefined {
    const { files, sending } = this.snapshot;
    if (attachmentSendBlock(files, sending) || (!text && !files.length)) return undefined;
    const uploaded = files.flatMap(({ uploaded: item }) => item ? [item] : []);
    const attachments: AttachmentView[] = uploaded.map((file) => {
      const url = blobUrl(file.blobId, sessionId);
      return {
        id: file.blobId,
        name: file.name,
        mime: file.mime || "application/octet-stream",
        size: file.size,
        ...(url ? { url } : {}),
      };
    });
    if (options?.sendAnyway) this.messageId.sent();
    const messageId = this.messageId.for(text, uploaded.map(({ blobId }) => blobId));
    const clear = () => {
      this.messageId.sent(messageId);
      this.removeFiles(new Set(files.map((file) => file.id)));
    };
    if (files.length) this.update({ ...this.snapshot, sending: true });
    const attachmentsArg = uploaded.length ? uploaded : undefined;
    const sendPromise = options
      ? transport.send(sessionId, text, delivery, messageId, attachmentsArg, options)
      : transport.send(sessionId, text, delivery, messageId, attachmentsArg);
    const promise = sendPromise.then(
      clear,
      (error: unknown) => {
        if (!putBack(error)) clear();
        throw error;
      },
    ).finally(() => {
      if (files.length) this.update({ ...this.snapshot, sending: false });
    });
    return { messageId, uploaded, attachments, promise };
  }

  /** Send this snapshot. New files may still be added while waiting for the reply. */
  send(transport: Transport, sessionId: string, text: string, delivery?: Delivery, options?: SendOptions): Promise<void> | undefined {
    return this.startSend(transport, sessionId, text, delivery, options)?.promise;
  }
}

const drafts = new WeakMap<Transport, Map<string, DraftFiles>>();

export function draftFilesFor(transport: Transport, sessionId: string): DraftFiles {
  let bySession = drafts.get(transport);
  if (!bySession) {
    bySession = new Map();
    drafts.set(transport, bySession);
  }
  let draft = bySession.get(sessionId);
  if (!draft) {
    draft = new DraftFiles();
    bySession.set(sessionId, draft);
  }
  return draft;
}

export function useDraftFiles(transport: Transport, sessionId: string) {
  const draft = draftFilesFor(transport, sessionId);
  const snapshot = useSyncExternalStore(draft.subscribe, draft.getSnapshot, draft.getSnapshot);
  return { draft, ...snapshot };
}

export function clearDraftFiles(transport: Transport): void {
  for (const draft of drafts.get(transport)?.values() ?? []) draft.clear();
  drafts.delete(transport);
}
