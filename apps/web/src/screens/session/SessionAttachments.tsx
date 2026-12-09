import { use, useState, type DragEvent, type RefObject } from "react";

import { droppedFiles, hasFileDrag, routeComposerFiles } from "@/model/composerFiles";
import { useDraftFiles } from "@/model/draftFiles";
import { useTransport } from "@/model/hub";
import { runsOnMachine, useLocalMachine } from "@/model/localMachine";
import type { SendOptions } from "@/model/transport";
import type { Delivery, SessionView } from "@/model/types";
import { cn } from "@/ui/cn";
import type { ComposerHandle } from "@/ui/Composer";
import { AttachIcon } from "@/ui/icons";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { PaneVisible } from "@/ui/paneVisible";

export const ATTACHMENT_QUEUE_LABEL = "带文件，等这轮结束再发";
export const ATTACHMENT_QUEUE_HINT = "带文件的消息不能中途插话";

export function useSessionAttachments(
  sessionId: string,
  session: SessionView | undefined,
  canWrite: boolean,
  field: RefObject<ComposerHandle | null>,
  onNotice: (notice: { tone: NoticeTone; text: string }) => void,
) {
  const transport = useTransport();
  const { draft, files, sending } = useDraftFiles(transport, sessionId);
  const announce = useAnnounce();
  // Native files can be dragged into an unfocused desktop window.
  const visible = use(PaneVisible);
  const localMachineId = useLocalMachine()?.machineId;
  const bridge = typeof window === "undefined" ? undefined : window.bonfireDesktop;
  const pathForFile = typeof bridge?.pathForFile === "function" ? bridge.pathForFile.bind(bridge) : undefined;
  const local = Boolean(pathForFile && localMachineId && runsOnMachine(sessionId, localMachineId));
  const editable = Boolean(session && !session.ended && canWrite);
  const canUpload = editable && transport.canUpload(sessionId);
  const showPicker = Boolean(canUpload && (session?.caps.images || session?.caps.files));
  const showOverlay = editable && visible && (showPicker || local);
  const dropTarget = showOverlay ? sessionId : "";
  const [drag, setDrag] = useState({ target: dropTarget, depth: 0 });
  if (drag.target !== dropTarget) setDrag({ target: dropTarget, depth: 0 });
  const moveDrag = (delta: number) => setDrag((current) => {
    const depth = Math.max(0, current.depth + delta);
    return depth === current.depth ? current : { target: dropTarget, depth };
  });

  const upload = (id: string, file: Blob, name: string, signal?: AbortSignal) => transport.upload(id, file, name, signal);
  const add = (items: ReturnType<typeof droppedFiles>, preferPath = false, pasted = false) => {
    if (!session || !editable) return;
    const routed = routeComposerFiles(items, {
      sessionId, machine: session.machine, localMachineId, pathForFile, caps: session.caps, canUpload, preferPath, pasted,
    });
    if (routed.paths.length) field.current?.insertPaths(routed.paths);
    else field.current?.focus();
    const { count, error } = draft.add(routed.files, sessionId, upload, announce);
    if (count) announce(`已添加 ${count} 个文件`);
    const message = error ?? routed.notice;
    if (message) onNotice({ tone: error ? "error" : "info", text: message });
  };

  const dropHandlers = {
    onDragEnter(event: DragEvent<HTMLDivElement>) {
      if (!showOverlay || !hasFileDrag(event)) return;
      moveDrag(1);
    },
    onDragLeave(event: DragEvent<HTMLDivElement>) {
      if (!showOverlay || !hasFileDrag(event)) return;
      moveDrag(-1);
    },
    onDragOver(event: DragEvent<HTMLDivElement>) {
      if (!hasFileDrag(event) || !editable) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "copy";
    },
    onDrop(event: DragEvent<HTMLDivElement>) {
      if (!hasFileDrag(event) || !editable) return;
      event.preventDefault();
      event.stopPropagation();
      setDrag({ target: dropTarget, depth: 0 });
      add(droppedFiles(event.dataTransfer), event.altKey);
    },
  };

  const queueOnly = Boolean(files.length && session?.attention === "working" && !session.caps.steerWithAttachments);
  const uploadError = files.find((file) => file.state === "failed")?.error;
  return {
    attachments: files,
    uploadNotice: uploadError ? <Notice tone="error" live={false}>{uploadError}</Notice> : null,
    sending,
    queueOnly,
    send: (text: string, way?: Delivery, options?: SendOptions) => files.length && !canUpload
      ? undefined
      : draft.send(transport, sessionId, text, queueOnly ? "after_turn" : way, options),
    startSend: (text: string, way?: Delivery, options?: SendOptions) => files.length && !canUpload
      ? undefined
      : draft.startSend(transport, sessionId, text, queueOnly ? "after_turn" : way, options),
    showPicker,
    imagesOnly: Boolean(session?.caps.images && !session.caps.files),
    onAddFiles: editable ? (picked: File[], how: "picker" | "paste") =>
      add(picked.map((file) => ({ file, directory: false })), false, how === "paste") : undefined,
    onRemoveAttachment: (id: string) => draft.remove(id),
    onRetryAttachment: canUpload ? (id: string) => draft.retry(id, sessionId, upload, announce) : undefined,
    dropHandlers,
    overlay: showOverlay ? <DropOverlay dragging={drag.depth > 0} local={local} /> : null,
  };
}

function DropOverlay({ dragging, local }: { dragging: boolean; local: boolean }) {
  return (
    <div
      aria-hidden
      data-file-dragging={dragging}
      className={cn(
        "pointer-events-none absolute inset-3 z-10 flex flex-col items-center justify-center gap-2 rounded-2xl border-2 border-dashed border-border-strong bg-bg/80 text-center text-text backdrop-blur-sm transition-opacity duration-fast ease-out motion-reduce:transition-none",
        dragging ? "opacity-100" : "opacity-0",
      )}
    >
      <span className="flex size-12 items-center justify-center rounded-xl bg-surface-sunken text-secondary">
        <AttachIcon aria-hidden className="size-6" />
      </span>
      <span className="text-base font-medium">松开添加到消息</span>
      {local ? <span className="text-sm text-secondary">文件夹会插入路径</span> : null}
    </div>
  );
}
