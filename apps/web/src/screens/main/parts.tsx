import { useState } from "react";

import { clock, rowTime } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import type { LedgerEntry, LedgerNote } from "@/model/types";
import { AlertIcon, AskKeeperIcon, CommitIcon, LedgerIcon, TaskIcon, TerminalIcon, type Icon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";
import { Tabs } from "@/ui/Tabs";

// Pieces both forms of the main screen use (layout H under 1100 px, layout I from 1100).

export type OpenSession = (id: string) => void;

/** One line under the title when the Firelink is out of reach (ui-guidelines 5.6). */
export function ConnectionLine() {
  const hub = useHub();
  const transport = useTransport();
  const [retried, setRetried] = useState(false);
  if (hub.hub.connected) return null;
  return (
    <div className="px-3 pb-2">
      <Notice
        tone="warning"
        onRetry={() => {
          setRetried(true);
          transport.reconnect();
        }}
        retryLabel="重新连接 Firelink"
      >
        {retried ? "还是连不上 Firelink，过一会儿自己再试" : `没连上 Firelink，显示的是 ${hub.hub.cachedAt ? clock(hub.hub.cachedAt) : "之前"} 的缓存`}
      </Notice>
    </div>
  );
}

const SOURCE_WORD: Record<LedgerEntry["source"], string> = { session: "会话", task: "任务", git: "git", user: "你", plugin: "插件" };
const SOURCE_ICON: Record<LedgerEntry["source"], Icon> = { session: TerminalIcon, task: TaskIcon, git: CommitIcon, user: AskKeeperIcon, plugin: LedgerIcon };
const NOTE_WORD: Record<LedgerNote["kind"], string> = { decision: "定过的事", convention: "约定", open: "没了结的", pitfall: "踩过的坑" };

/** The ledger: 流水 (what happened) and 沉淀 (what was learned), docs/redesign.md section 7. */
export function LedgerView({ projectIds }: { projectIds: string[] }) {
  const hub = useHub();
  const [tab, setTab] = useState<"log" | "notes">("log");
  const entries = hub.ledger.entries.filter((e) => projectIds.includes(e.projectId)).sort((a, b) => b.at - a.at);
  const notes = hub.ledger.notes.filter((n) => projectIds.includes(n.projectId));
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
          <p className="px-4 py-2 text-sm text-secondary">还没有记下什么。会话、任务、提交会自己记进来。</p>
        ) : (
          <ol className="flex flex-col">
            {entries.map((e) => {
              const IconGlyph = SOURCE_ICON[e.source];
              return (
                <li key={e.id} className="flex items-start gap-3 px-4 py-2">
                  <IconGlyph aria-label={SOURCE_WORD[e.source]} className="mt-0.5 size-4 shrink-0 text-tertiary" />
                  <span className="min-w-0 flex-1 text-sm text-text select-text">
                    {many ? <span className="text-secondary">{e.projectId} · </span> : null}
                    {e.text}
                  </span>
                  <span className="shrink-0 font-mono text-xs text-secondary">{rowTime(e.at, hub.now)}</span>
                </li>
              );
            })}
          </ol>
        )
      ) : notes.length === 0 ? (
        <p className="px-4 py-2 text-sm text-secondary">还没有沉淀。任务结束时 Smith 会写进来，要你审。</p>
      ) : (
        <ul className="flex flex-col gap-2 px-4">
          {notes.map((n) => (
            <li key={n.id} className="rounded-lg border border-border bg-surface px-3 py-2">
              <div className="flex items-center gap-2 text-xs text-secondary">
                <span>{NOTE_WORD[n.kind]}</span>
                {many ? <span>· {n.projectId}</span> : null}
                <span className="flex-1" />
                {n.reviewed ? null : (
                  <span className="flex items-center gap-1 text-warning">
                    <AlertIcon aria-hidden className="size-3" />
                    要你审
                  </span>
                )}
              </div>
              <p className="mt-1 text-sm text-text">{n.title}</p>
              <p className="mt-0.5 text-xs text-secondary select-text">{n.body}</p>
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
 * or on the Agents side, and which session is open there. The Fire
 * Keeper's own conversation is never `session`: it has its page.
 */
export interface Place {
  page: "fire-keeper" | "agents";
  session?: string;
}
