import { useState } from "react";

import { clock, rowTime } from "@/model/format";
import { useHub, useTransport, useWatchLedger } from "@/model/hub";
import type { WorktreeResultView } from "@/model/transport";
import type { LedgerEntry } from "@/model/types";
import { LEDGER_NOTE_KIND_WORD, LEDGER_SOURCE_WORD } from "@/model/words";
import { useActiveSpace } from "@/spaces";
import { Badge } from "@/ui/Badge";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { AskKeeperIcon, CommitIcon, LedgerIcon, TaskIcon, TerminalIcon, type Icon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";
import { Tabs } from "@/ui/Tabs";

import type { PluginsInitial } from "../plugins/PluginsPage";
import type { StartPageSeed } from "./start/StartPage";

// Pieces both forms of the main screen use (layout H under 1100 px, layout I from 1100).

export type OpenSession = (id: string) => void;

/** One line under the title when the active space's Firelink is out of reach (spaces.md §3.2, ui-guidelines 5.2, 5.6). */
export function ConnectionLine() {
  const hub = useHub();
  const transport = useTransport();
  const activeSpace = useActiveSpace();
  const [retried, setRetried] = useState(false);
  if (hub.hub.connected) return null;
  const target = activeSpace?.name || hub.hub.name || "Firelink";
  return (
    <div className="px-3 pt-2 pb-2" data-connection-line="">
      <Notice
        tone="warning"
        onRetry={() => {
          setRetried(true);
          transport.reconnect();
        }}
        retryText="重连"
        retryLabel={`重连 ${target}`}
      >
        {retried
          ? `还是连不上 ${target}，过一会儿自己再试`
          : `连不上 ${target}，显示的是 ${hub.hub.cachedAt ? clock(hub.hub.cachedAt) : "之前"} 的缓存`}
      </Notice>
    </div>
  );
}

const SOURCE_ICON: Record<LedgerEntry["source"], Icon> = { session: TerminalIcon, task: TaskIcon, git: CommitIcon, user: AskKeeperIcon, plugin: LedgerIcon };

/** Compact ledger quick view (used by Layout I ⌘I inspector, docs/layout.md 12.7). */
export function LedgerView({ projectIds }: { projectIds: string[] }) {
  const hub = useHub();
  const primaryId = projectIds[0];
  useWatchLedger(hub.hub.caps.ledger ? primaryId : undefined);
  const [tab, setTab] = useState<"log" | "notes">("log");
  const entries = projectIds
    .flatMap((id) => hub.ledgers[id]?.entries ?? [])
    .sort((a, b) => b.at - a.at);
  const notes = projectIds
    .flatMap((id) => hub.ledgers[id]?.notes ?? [])
    .filter((n) => !n.deleted);
  const many = projectIds.length > 1;
  return (
    <section aria-label="账本" className="flex flex-col gap-2">
      <div className="px-4">
        <Tabs
          label="流水或沉淀"
          value={tab}
          onChange={setTab}
          items={[
            { value: "log", label: "流水", count: entries.length },
            { value: "notes", label: "沉淀", count: notes.length },
          ]}
        />
      </div>
      {tab === "log" ? (
        entries.length === 0 ? (
          <EmptyState title="还没有流水" detail="会话、任务、提交会自己记进来。" />
        ) : (
          <ol className="flex flex-col">
            {entries.slice(0, 12).map((e) => {
              const IconGlyph = SOURCE_ICON[e.source];
              return (
                <li key={e.id} className="flex items-start gap-3 px-4 py-2">
                  <IconGlyph aria-label={LEDGER_SOURCE_WORD[e.source]} className="mt-0.5 size-4 shrink-0 text-tertiary" />
                  <span className="min-w-0 flex-1 text-sm text-text select-text">
                    {many ? <span className="text-secondary">{e.projectId} · </span> : null}
                    {e.text}
                  </span>
                  <span className="shrink-0 text-xs text-secondary tabular-nums">{rowTime(e.at, hub.now)}</span>
                </li>
              );
            })}
          </ol>
        )
      ) : notes.length === 0 ? (
        <EmptyState title="还没有沉淀" detail="Keeper 会在任务结束后整理进来。" />
      ) : (
        <ul className="flex flex-col gap-2 px-4">
          {notes.map((n) => (
            <li key={n.id}>
              <Card padding="sm" elevated={false}>
                <div className="flex items-center gap-2 text-xs text-secondary">
                  <span>{LEDGER_NOTE_KIND_WORD[n.kind]}</span>
                  {many ? <span>· {n.projectId}</span> : null}
                  <span className="flex-1" />
                  {n.reviewed ? null : <Badge>待确认</Badge>}
                </div>
                <p className="mt-1 text-sm text-text">{n.title}</p>
                {n.body ? <p className="mt-0.5 line-clamp-3 text-xs text-secondary select-text">{n.body}</p> : null}
              </Card>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/**
 * Where the user is on the main screen, so a window resized across a
 * breakpoint opens the other form at the same place: on the Fire Keeper
 * or on the Agents side, and which session or project is open there. The Fire
 * Keeper's own conversation is never `session`: it has its page.
 */
export interface Place {
  page: "local" | "fire-keeper" | "agents";
  rootFocus?: "top" | "needs-you";
  openFireKeeper?: boolean;
  session?: string;
  board?: string;
  project?: string;
  /** Open the project's Keeper conversation or empty state, instead of project details. */
  openSmith?: boolean;
  projectTab?: "sessions" | "log" | "notes" | "tasks" | "diff";
  projectConflictNoteId?: string;
  projectSheet?: "rename" | "remove";
  addProjectSheet?: boolean;
  startFireKeeperSheet?: boolean;
  swapFireKeeperSheet?: boolean;
  manage?: boolean;
  addSpaceSheet?: boolean;
  plugins?: PluginsInitial | true;
  /** Preview helper: open the composer context popover initially. */
  contextOpen?: boolean;
  /** Preview helper: open the 「切到无头」 confirm sheet initially. */
  headlessMoveSheet?: boolean;
  /** Preview helper: open the worktree force-delete confirm dialog initially. */
  worktreeDeleteConfirm?: WorktreeResultView;
  /** Preview helper: lock the composer stop button in busy stopping state. */
  composerStopping?: boolean;
  /** Open the unified start page (开始页), optionally prefilled with a seed. */
  start?: StartPageSeed | true;
  /** Preview helper: open the desktop Worker right panel in list or conversation mode. */
  workerPanel?: "list" | string;
  /** Preview helper: open the desktop + Leader / + Worker popover initially. */
  createOpen?: "leader" | "worker";
  /** Preview helper: open the desktop Finish confirmation dialog for the active task. */
  finishConfirm?: boolean;
}
