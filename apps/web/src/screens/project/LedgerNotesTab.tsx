import { useEffect, useId, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { ConflictError, failureText } from "@/model/transport";
import type { LedgerNote, LedgerNoteKind } from "@/model/types";
import { LEDGER_NOTE_KINDS, LEDGER_NOTE_KIND_WORD } from "@/model/words";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { AddIcon, DeleteIcon, DoneIcon, MoreIcon, RenameIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { useAnnounce } from "@/ui/LiveRegion";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";

import { groupNotes, ledgerTime, resolveNoteConflict, type NoteConflictResult } from "./projectState";

const TITLE_MAX = 128;
const BODY_MAX = 2000;
const CONFIRM_DONE_MS = 1800;

/**
 * Project ledger notes tab (沉淀, docs/layout.md §12.7):
 * - Fixed 4 groups (决定 / 约定 / 待决 / 踩坑), empty groups hidden (5.1).
 * - Unreviewed notes first with neutral 「待确认」 badge (never a red dot, 4.3).
 * - One-tap 「确认」 button at bottom of unreviewed notes, plus edit & delete.
 * - Full version-conflict recovery flow (ui-guidelines 5.12).
 */
export function LedgerNotesTab({
  projectId,
  initialConflictNoteId,
}: {
  projectId: string;
  /** Gallery preview hook: opens the editor on this note pre-populated with a server conflict banner. */
  initialConflictNoteId?: string;
}) {
  const hub = useHub();
  const transport = useTransport();
  const announce = useAnnounce();
  const ledger = hub.ledgers[projectId];
  const notes = ledger?.notes ?? [];
  const canWrite = hub.hub.role === "owner" || hub.hub.role === "limited";
  const online = hub.hub.connected;

  const [editing, setEditing] = useState<{ mode: "create" } | { mode: "edit"; note: LedgerNote; seededConflict?: LedgerNote } | null>(() => {
    if (!initialConflictNoteId) return null;
    const found = notes.find((n) => n.id === initialConflictNoteId);
    return found ? { mode: "edit", note: found, seededConflict: { ...found, rev: found.rev + 1, body: `${found.body}\n\n（另一台设备补充了最新约束）` } } : null;
  });
  const [deleting, setDeleting] = useState<LedgerNote | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [retryingLoad, setRetryingLoad] = useState(false);

  // Hold note order steady while confirming/editing (ui-guidelines 7.10).
  const [steadyMap, setSteadyMap] = useState<ReadonlyMap<string, number> | undefined>();
  const steadyTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(steadyTimer.current), []);

  const holdOrder = () => {
    clearTimeout(steadyTimer.current);
    const map = new Map<string, number>();
    let idx = 0;
    for (const g of groupNotes(notes)) {
      for (const n of g.notes) map.set(n.id, idx++);
    }
    setSteadyMap(map);
    steadyTimer.current = setTimeout(() => setSteadyMap(undefined), 3000);
  };

  const groups = groupNotes(notes, steadyMap);
  const unreviewedCount = notes.filter((n) => !n.deleted && !n.reviewed).length;

  const confirmDelete = async () => {
    if (!deleting) return;
    setDeleteError(null);
    holdOrder();
    try {
      await transport.saveLedgerNote(projectId, {
        id: deleting.id,
        kind: deleting.kind,
        title: deleting.title,
        body: deleting.body,
        reviewed: deleting.reviewed,
        rev: deleting.rev,
        deleted: true,
      });
      announce(`已删除沉淀「${deleting.title}」`);
    } catch (e: unknown) {
      if (e instanceof ConflictError) {
        const latest = await transport.fetchLedgerNotes(projectId).catch(() => notes);
        const res = resolveNoteConflict(deleting.id, latest);
        if (res.kind === "deleted") {
          setDeleteError("这条沉淀已在别处删除");
          return;
        }
        setDeleteError("这条沉淀刚被别处改过，已拉取最新内容，请核对后再删");
        return;
      }
      setDeleteError(failureText("没删成", e));
    }
  };

  const retryLoad = async () => {
    if (retryingLoad) return;
    setRetryingLoad(true);
    try {
      await transport.refreshLedger(projectId);
    } finally {
      setRetryingLoad(false);
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        {unreviewedCount > 0 ? (
          <p className="px-1 text-xs text-secondary tabular-nums">{unreviewedCount} 条沉淀待确认</p>
        ) : (
          <span />
        )}
        {canWrite ? (
          <Button variant="secondary" size="sm" disabled={!online} onClick={() => setEditing({ mode: "create" })}>
            <AddIcon aria-hidden className="size-4 shrink-0" />
            新增沉淀
          </Button>
        ) : null}
      </div>

      {deleteError ? (
        <Notice tone="warning" onDismiss={() => setDeleteError(null)}>
          {deleteError}
        </Notice>
      ) : null}

      {ledger?.error && groups.length === 0 ? (
        <div className="min-h-24">
          <Notice tone="error" onRetry={retryLoad} retryLabel="重试加载沉淀">
            {`没加载出沉淀：${ledger.error}`}
          </Notice>
        </div>
      ) : ledger?.loading && !ledger.loaded && groups.length === 0 ? (
        <div className="flex min-h-32 flex-col gap-2">
          <div aria-hidden className="h-20 rounded-xl bg-surface" />
          <div aria-hidden className="h-20 rounded-xl bg-surface" />
          <output className="sr-only">正在加载沉淀</output>
        </div>
      ) : groups.length === 0 ? (
        <div className="flex min-h-32 flex-col items-center justify-center gap-3 rounded-xl border border-border bg-surface p-6 text-center">
          <p className="max-w-md text-sm text-secondary">还没有沉淀。Smith 会在任务结束后整理进来，你也可以自己记。</p>
          {canWrite ? (
            <Button variant="secondary" size="sm" disabled={!online} onClick={() => setEditing({ mode: "create" })}>
              新增沉淀
            </Button>
          ) : null}
        </div>
      ) : (
        <div className="flex flex-col gap-4">
          {groups.map((group) => (
            <section key={group.kind} aria-label={group.label} className="flex flex-col gap-2">
              <SectionHeader inset title={group.label} />
              <Card padding="none">
                <ul className="divide-y divide-border">
                  {group.notes.map((note) => (
                    <li key={note.id}>
                      <NoteRow
                        projectId={projectId}
                        note={note}
                        now={hub.now}
                        canWrite={canWrite}
                        online={online}
                        onHold={holdOrder}
                        onEdit={() => setEditing({ mode: "edit", note })}
                        onDelete={() => {
                          setDeleteError(null);
                          setDeleting(note);
                        }}
                      />
                    </li>
                  ))}
                </ul>
              </Card>
            </section>
          ))}
        </div>
      )}

      {editing ? (
        <NoteEditorSheet
          key={editing.mode === "edit" ? editing.note.id : "new"}
          projectId={projectId}
          mode={editing.mode}
          note={editing.mode === "edit" ? editing.note : undefined}
          seededConflict={editing.mode === "edit" ? editing.seededConflict : undefined}
          online={online}
          onClose={() => setEditing(null)}
        />
      ) : null}

      <ConfirmDialog
        open={Boolean(deleting)}
        onOpenChange={(open) => {
          if (!open) setDeleting(null);
        }}
        title={deleting ? `删除沉淀「${deleting.title}」？` : "删除沉淀"}
        description="删除后不会再带进新会话的背景。"
        confirmLabel="删除"
        onConfirm={confirmDelete}
      />
    </div>
  );
}

function NoteRow({
  projectId,
  note,
  now,
  canWrite,
  online,
  onHold,
  onEdit,
  onDelete,
}: {
  projectId: string;
  note: LedgerNote;
  now: number;
  canWrite: boolean;
  online: boolean;
  onHold: () => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const transport = useTransport();
  const announce = useAnnounce();
  const [expanded, setExpanded] = useState(false);
  const [confirmState, setConfirmState] = useState<"idle" | "busy" | "done">("idle");
  const [confirmError, setConfirmError] = useState<string | null>(null);
  const doneTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(doneTimer.current), []);

  const confirmNote = async () => {
    if (confirmState !== "idle") return;
    if (!online) {
      setConfirmError("现在离线，连上 Firelink 后再确认");
      return;
    }
    onHold();
    setConfirmState("busy");
    setConfirmError(null);
    try {
      await transport.saveLedgerNote(projectId, {
        id: note.id,
        kind: note.kind,
        title: note.title,
        body: note.body,
        reviewed: true,
        rev: note.rev,
      });
      setConfirmState("done");
      announce(`已确认沉淀「${note.title}」`);
      doneTimer.current = setTimeout(() => setConfirmState("idle"), CONFIRM_DONE_MS);
    } catch (e: unknown) {
      setConfirmState("idle");
      if (e instanceof ConflictError) {
        await transport.fetchLedgerNotes(projectId).catch(() => undefined);
        setConfirmError("这条沉淀刚被别处改过，已拉取最新内容，请核对后再确认");
      } else {
        setConfirmError(failureText("没确认成", e));
      }
    }
  };

  return (
    <div className="flex flex-col gap-2 px-4 py-3">
      <div className="flex items-start gap-2">
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          aria-expanded={expanded}
          className="flex min-w-0 flex-1 cursor-pointer flex-col gap-1 text-left outline-none focus-visible:outline-2 focus-visible:outline-focus"
        >
          <span className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
            <span className="min-w-0 text-sm font-medium text-text">{note.title}</span>
            <span className="flex shrink-0 items-center gap-1.5">
              {!note.reviewed && confirmState !== "done" ? (
                <span className="rounded-md bg-surface-sunken px-1.5 py-0.5 text-xs text-secondary">待确认</span>
              ) : null}
              <span className="font-mono text-xs text-secondary tabular-nums">{ledgerTime(note.updatedAt, now)}</span>
            </span>
          </span>
          {note.body ? (
            <span
              className={
                expanded
                  ? "text-sm leading-6 break-words whitespace-pre-wrap text-secondary select-text"
                  : "line-clamp-3 text-sm leading-6 break-words whitespace-pre-wrap text-secondary select-text"
              }
            >
              {note.body}
            </span>
          ) : null}
        </button>
        {canWrite ? (
          <Menu trigger={<IconButton icon={MoreIcon} size="sm" label={`沉淀「${note.title}」的更多操作`} noTooltip />}>
            <MenuItem icon={RenameIcon} disabled={!online} onSelect={onEdit}>
              编辑
            </MenuItem>
            {!note.reviewed ? (
              <MenuItem icon={DoneIcon} disabled={!online} onSelect={() => void confirmNote()}>
                确认
              </MenuItem>
            ) : null}
            <MenuSeparator />
            <MenuItem icon={DeleteIcon} danger disabled={!online} onSelect={onDelete}>
              删除
            </MenuItem>
          </Menu>
        ) : null}
      </div>

      {canWrite && (!note.reviewed || confirmState === "done") ? (
        <div className="flex items-center gap-2">
          <Button
            variant="secondary"
            size="sm"
            busy={confirmState === "busy"}
            done={confirmState === "done" ? "已确认" : undefined}
            disabled={!online}
            aria-label={`确认沉淀「${note.title}」`}
            onClick={() => void confirmNote()}
          >
            确认
          </Button>
        </div>
      ) : null}

      {confirmError ? (
        <Notice tone="warning" onDismiss={() => setConfirmError(null)}>
          {confirmError}
        </Notice>
      ) : null}
    </div>
  );
}

/**
 * Create / edit ledger note sheet with optimistic-concurrency conflict recovery
 * (ui-guidelines 5.12, 8.2, 8.7).
 */
function NoteEditorSheet({
  projectId,
  mode,
  note,
  seededConflict,
  online,
  onClose,
}: {
  projectId: string;
  mode: "create" | "edit";
  note?: LedgerNote;
  seededConflict?: LedgerNote;
  online: boolean;
  onClose: () => void;
}) {
  const transport = useTransport();
  const announce = useAnnounce();
  const titleId = useId();
  const bodyId = useId();

  const [noteId, setNoteId] = useState(note?.id ?? "");
  const [baseRev, setBaseRev] = useState(note?.rev ?? 0);
  const [kind, setKind] = useState<LedgerNoteKind>(note?.kind ?? "decision");
  const [title, setTitle] = useState(note?.title ?? "");
  const [body, setBody] = useState(note?.body ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [conflict, setConflict] = useState<NoteConflictResult | null>(
    seededConflict ? { kind: "updated", server: seededConflict } : null,
  );

  const trimmedTitle = title.trim();
  const titleLen = [...trimmedTitle].length;
  const bodyLen = [...body].length;
  const valid = titleLen >= 1 && titleLen <= TITLE_MAX && bodyLen <= BODY_MAX;

  const save = async (asNew = false) => {
    if (busy || !valid) return;
    if (!online) {
      setError("现在离线，连上 Firelink 后再保存");
      return;
    }
    setBusy(true);
    setError(null);
    const id = asNew ? "" : noteId;
    const rev = asNew ? 0 : baseRev;
    try {
      await transport.saveLedgerNote(projectId, {
        ...(id ? { id, rev } : {}),
        kind,
        title: trimmedTitle,
        body,
        reviewed: true,
      });
      announce(id ? `已保存沉淀「${trimmedTitle}」` : `已新增沉淀「${trimmedTitle}」`);
      onClose();
    } catch (e: unknown) {
      if (e instanceof ConflictError && id) {
        try {
          const latest = await transport.fetchLedgerNotes(projectId);
          const resolved = resolveNoteConflict(id, latest);
          setConflict(resolved);
          if (resolved.kind === "updated") setBaseRev(resolved.server.rev);
        } catch (fetchErr: unknown) {
          setError(failureText("这条沉淀已被改过，但拉取最新内容失败", fetchErr));
        }
      } else {
        setError(failureText("没保存成", e));
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet open onOpenChange={(open) => { if (!open && !busy) onClose(); }} title={mode === "create" ? "新增沉淀" : "编辑沉淀"}>
      <div className="flex flex-col gap-4">
        {conflict?.kind === "updated" ? (
          <div className="flex flex-col gap-2">
            <Notice tone="warning">这条沉淀刚被别处改过，下面已拉取最新内容；核对后再保存</Notice>
            <div className="flex flex-col gap-1 rounded-lg border border-border bg-surface-sunken p-3 text-xs">
              <p className="font-medium text-secondary">
                最新内容（{LEDGER_NOTE_KIND_WORD[conflict.server.kind]}）
              </p>
              <p className="text-sm font-medium text-text select-text">{conflict.server.title}</p>
              {conflict.server.body ? (
                <p className="whitespace-pre-wrap text-secondary select-text">{conflict.server.body}</p>
              ) : null}
            </div>
          </div>
        ) : conflict?.kind === "deleted" ? (
          <Notice tone="warning">这条沉淀已被删除</Notice>
        ) : null}

        <div className="flex flex-col gap-1.5">
          <span className="text-xs text-secondary">种类</span>
          <Tabs
            label="沉淀种类"
            value={kind}
            onChange={setKind}
            items={LEDGER_NOTE_KINDS.map((k) => ({ value: k, label: LEDGER_NOTE_KIND_WORD[k] }))}
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor={titleId} className="text-xs text-secondary">
            标题
          </label>
          <input
            id={titleId}
            type="text"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="一句话说明结论或约定"
            className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm text-text outline-none placeholder:text-tertiary focus:border-focus"
          />
          {titleLen > TITLE_MAX ? (
            <p className="text-xs text-danger">标题最多 {TITLE_MAX} 字</p>
          ) : null}
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor={bodyId} className="text-xs text-secondary">
            正文
          </label>
          <textarea
            id={bodyId}
            rows={6}
            value={body}
            onChange={(e) => setBody(e.target.value)}
            placeholder="背景、依据或注意点"
            className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm leading-6 text-text outline-none placeholder:text-tertiary focus:border-focus"
          />
          {bodyLen > BODY_MAX ? (
            <p className="text-xs text-danger">正文最多 {BODY_MAX} 字</p>
          ) : null}
        </div>

        {error ? (
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        ) : null}

        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {conflict?.kind === "deleted" ? "关闭" : "取消"}
          </Button>
          {conflict?.kind === "deleted" ? (
            <Button
              variant="primary"
              busy={busy}
              disabled={!valid || !online}
              onClick={() => {
                setNoteId("");
                setBaseRev(0);
                setConflict(null);
                void save(true);
              }}
            >
              另存为新沉淀
            </Button>
          ) : (
            <Button variant="primary" busy={busy} disabled={!valid || !online} onClick={() => void save(false)}>
              保存沉淀
            </Button>
          )}
        </div>
      </div>
    </Sheet>
  );
}
