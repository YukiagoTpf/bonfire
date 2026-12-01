import { useEffect, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { sessionById, taskById } from "@/model/selectors";
import { failureText, putBack } from "@/model/transport";
import type { LedgerEntry, LedgerSource } from "@/model/types";
import { LEDGER_SOURCE_WORD } from "@/model/words";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { enterSends } from "@/ui/enterToSend";
import {
  AskKeeperIcon,
  CommitIcon,
  CopyIcon,
  DoneIcon,
  ForwardIcon,
  LedgerIcon,
  SendIcon,
  TaskIcon,
  TerminalIcon,
  type Icon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Input } from "@/ui/Input";
import { Notice } from "@/ui/Notice";
import { SkeletonRow } from "@/ui/Skeleton";

import { nameOf } from "../main/layoutH/names";
import { ledgerTime, shortCommit } from "./projectState";

const MAX_ENTRY_LEN = 500;
const COUNT_THRESHOLD = 450;
const LONG_ENTRY_CHARS = 120;
const SETTLE_HOLD_MS = 1500;

const SOURCE_ICON: Record<LedgerSource, Icon> = {
  session: TerminalIcon,
  task: TaskIcon,
  user: AskKeeperIcon,
  git: CommitIcon,
  plugin: LedgerIcon,
};

/**
 * Project ledger log tab (流水, docs/layout.md §12.7):
 * - Top 「记一条」 input (owner & limited only; max 500 chars, counter past 450,
 *   IME-safe Enter, never disabled while sending, non-solid icon button).
 * - Newest first, 20 per page with 「加载更早的流水」 preserving scroll position.
 * - Live updates held while pointer is down or scrolling (ui-guidelines 7.10).
 */
export function LedgerLogTab({
  projectId,
  onOpenSession,
  onOpenTask,
}: {
  projectId: string;
  onOpenSession: (sessionId: string) => void;
  onOpenTask: (taskId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const ledger = hub.ledgers[projectId];
  const canWrite = hub.hub.role === "owner" || hub.hub.role === "limited";
  const online = hub.hub.connected;

  // 「记一条」 state
  const [draft, setDraft] = useState("");
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState<string | null>(null);
  const [retryingLoad, setRetryingLoad] = useState(false);

  // Hold incoming live entries while the user presses or scrolls the list (7.10).
  const [holding, setHolding] = useState(false);
  const [heldEntries, setHeldEntries] = useState<LedgerEntry[] | null>(null);
  const settleTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const liveEntries = ledger?.entries ?? [];

  useEffect(() => () => clearTimeout(settleTimer.current), []);

  const bumpHold = () => {
    clearTimeout(settleTimer.current);
    if (!holding) {
      setHolding(true);
      setHeldEntries(liveEntries);
    }
    settleTimer.current = setTimeout(() => {
      setHolding(false);
      setHeldEntries(null);
    }, SETTLE_HOLD_MS);
  };

  // While holding, keep previously displayed entries steady at their positions;
  // allow newly paged older entries at the bottom without jumping top rows.
  const entries = holding && heldEntries ? heldEntries : liveEntries;
  const pendingCount = holding && heldEntries ? Math.max(0, liveEntries.length - heldEntries.length) : 0;

  // Animate newly arriving top entries after initial load; never animate initial load or bottom paging (ui-guidelines 7.10).
  const [appearTrack, setAppearTrack] = useState<{ ready: boolean; prev: readonly LedgerEntry[]; appear: ReadonlySet<string> }>(() => ({
    ready: Boolean(ledger?.loaded || liveEntries.length > 0),
    prev: liveEntries,
    appear: new Set(),
  }));
  if (liveEntries !== appearTrack.prev) {
    if (!appearTrack.ready) {
      setAppearTrack({
        ready: Boolean(ledger?.loaded || liveEntries.length > 0),
        prev: liveEntries,
        appear: new Set(),
      });
    } else {
      const oldIds = new Set(appearTrack.prev.map((e) => e.id));
      const newlyArrived = new Set(appearTrack.appear);
      for (const e of liveEntries) {
        if (oldIds.has(e.id)) break;
        newlyArrived.add(e.id);
      }
      setAppearTrack({ ready: true, prev: liveEntries, appear: newlyArrived });
    }
  }

  const trimmed = draft.trim();
  const overLimit = [...draft].length > MAX_ENTRY_LEN;

  const submit = () => {
    if (sending || !trimmed || overLimit) return;
    if (!online) {
      setSendError("现在离线，连上 Firelink 后再记");
      return;
    }
    const text = trimmed;
    setSending(true);
    setSendError(null);
    transport
      .addLedgerEntry(projectId, text)
      .then(() => {
        setDraft((cur) => (cur.trim() === text ? "" : cur));
      })
      .catch((e: unknown) => {
        setSendError(failureText("没记成", e));
        if (!putBack(e)) setDraft("");
      })
      .finally(() => setSending(false));
  };

  const composing = useRef(false);
  const compositionEndedAt = useRef(0);

  const loadMore = async () => {
    if (loadingMore || !ledger?.moreBefore) return;
    setLoadingMore(true);
    setMoreError(null);
    try {
      await transport.loadMoreLedger(projectId);
    } catch (e: unknown) {
      setMoreError(failureText("没加载出更早的流水", e));
    } finally {
      setLoadingMore(false);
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

  const charCount = [...draft].length;

  return (
    <div
      className="flex flex-col gap-3"
      onPointerDown={() => {
        if (liveEntries.length > 0) bumpHold();
      }}
      onWheel={() => {
        if (liveEntries.length > 0) bumpHold();
      }}
    >
      {canWrite ? (
        <div className="flex flex-col gap-2">
          <Input
            type="text"
            aria-label="记一条流水"
            aria-invalid={overLimit || undefined}
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              if (sendError) setSendError(null);
            }}
            placeholder="记一条流水…"
            maxLength={MAX_ENTRY_LEN + 20}
            onCompositionStart={() => {
              composing.current = true;
            }}
            onCompositionEnd={() => {
              composing.current = false;
              compositionEndedAt.current = performance.now();
            }}
            onKeyDown={(e) => {
              if (
                enterSends({
                  key: e.key,
                  shiftKey: e.shiftKey,
                  altKey: e.altKey,
                  isComposing: e.nativeEvent.isComposing,
                  keyCode: e.keyCode,
                  composing: composing.current,
                  msSinceCompositionEnd: performance.now() - compositionEndedAt.current,
                })
              ) {
                e.preventDefault();
                submit();
              }
            }}
            trailing={
              <span className="flex items-center gap-1.5">
                {charCount > COUNT_THRESHOLD ? (
                  <span className={overLimit ? "shrink-0 text-xs text-danger tabular-nums" : "shrink-0 text-xs text-secondary tabular-nums"}>
                    {charCount}/{MAX_ENTRY_LEN}
                  </span>
                ) : null}
                <IconButton
                  icon={SendIcon}
                  size="sm"
                  label="记一条流水"
                  busy={sending}
                  disabled={!trimmed || overLimit || sending || !online}
                  onClick={submit}
                />
              </span>
            }
          />
          {sendError ? (
            <Notice tone="error" onDismiss={() => setSendError(null)}>
              {sendError}
            </Notice>
          ) : null}
        </div>
      ) : null}

      {pendingCount > 0 ? (
        <p className="px-1 text-xs text-secondary">有 {pendingCount} 条新流水，松手后更新</p>
      ) : null}

      {ledger?.error && entries.length === 0 ? (
        <div className="min-h-24">
          <Notice tone="error" onRetry={retryLoad} retryLabel="重试加载流水">
            {`没加载出流水：${ledger.error}`}
          </Notice>
        </div>
      ) : ledger?.loading && !ledger.loaded && entries.length === 0 ? (
        <Card padding="none">
          <div className="divide-y divide-border">
            <SkeletonRow />
            <SkeletonRow />
          </div>
          <output className="sr-only">正在加载流水</output>
        </Card>
      ) : entries.length === 0 ? (
        <EmptyState
          title="还没有流水"
          detail="会话做完一轮、任务有进展、主干有提交，或者你在这里记一条，都会出现在这里。"
        />
      ) : (
        <Card padding="none">
          <ol aria-label="项目流水" className="divide-y divide-border">
            {entries.map((entry) => (
              <li key={entry.id} className={appearTrack.appear.has(entry.id) ? "motion-appear" : undefined}>
                <EntryRow entry={entry} now={hub.now} onOpenSession={onOpenSession} onOpenTask={onOpenTask} />
              </li>
            ))}
          </ol>
        </Card>
      )}

      {moreError ? (
        <Notice tone="error" onDismiss={() => setMoreError(null)}>
          {moreError}
        </Notice>
      ) : null}

      {ledger?.moreBefore ? (
        <div className="flex justify-center pt-1">
          <Button variant="secondary" size="sm" busy={loadingMore} disabled={!online} onClick={loadMore}>
            加载更早的流水
          </Button>
        </div>
      ) : null}
    </div>
  );
}

function EntryRow({
  entry,
  now,
  onOpenSession,
  onOpenTask,
}: {
  entry: LedgerEntry;
  now: number;
  onOpenSession: (sessionId: string) => void;
  onOpenTask: (taskId: string) => void;
}) {
  const hub = useHub();
  const [expanded, setExpanded] = useState(false);
  const [copied, setCopied] = useState(false);
  const SourceGlyph = SOURCE_ICON[entry.source];
  const isLong = entry.text.length > LONG_ENTRY_CHARS || entry.text.includes("\n");

  const copySha = () => {
    if (!entry.ref) return;
    void navigator.clipboard?.writeText(entry.ref);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div className="flex flex-col gap-1.5 px-4 py-3">
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 text-xs text-secondary">
        <span className="inline-flex items-center gap-1.5">
          <SourceGlyph aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          <span>{LEDGER_SOURCE_WORD[entry.source]}</span>
        </span>
        <span className="shrink-0 font-mono tabular-nums">{ledgerTime(entry.at, now)}</span>
      </div>
      <p
        className={
          isLong && !expanded
            ? "line-clamp-3 text-base leading-6 break-words whitespace-pre-wrap text-text select-text"
            : "text-base leading-6 break-words whitespace-pre-wrap text-text select-text"
        }
      >
        {entry.text}
      </p>
      {isLong ? (
        <div className="flex">
          <Button size="sm" variant="ghost" onClick={() => setExpanded((v) => !v)}>
            {expanded ? "收起" : "显示全部"}
          </Button>
        </div>
      ) : null}
      <EntryRef entry={entry} hub={hub} onOpenSession={onOpenSession} onOpenTask={onOpenTask} copied={copied} onCopySha={copySha} />
    </div>
  );
}

function EntryRef({
  entry,
  hub,
  onOpenSession,
  onOpenTask,
  copied,
  onCopySha,
}: {
  entry: LedgerEntry;
  hub: ReturnType<typeof useHub>;
  onOpenSession: (sessionId: string) => void;
  onOpenTask: (taskId: string) => void;
  copied: boolean;
  onCopySha: () => void;
}) {
  const ref = entry.ref?.trim();
  // Fire Keeper handoffs store an internal handoff id on `user` entries: never show or link it (docs/layout.md §12.7).
  if (!ref || entry.source === "user") return null;

  if (entry.source === "session") {
    const session = sessionById(hub, ref);
    if (session) {
      return (
        <span className="-ml-2 inline-flex max-w-full">
          <Button variant="ghost" size="sm" onClick={() => onOpenSession(session.id)}>
            <span className="truncate">{nameOf(session)}</span>
            <ForwardIcon aria-hidden />
          </Button>
        </span>
      );
    }
    return <p className="truncate font-mono text-xs text-secondary select-text">{ref}</p>;
  }

  if (entry.source === "task") {
    const task = taskById(hub, ref);
    if (task) {
      return (
        <span className="-ml-2 inline-flex max-w-full">
          <Button variant="ghost" size="sm" onClick={() => onOpenTask(task.id)}>
            <span className="truncate">{task.goal}</span>
            <ForwardIcon aria-hidden />
          </Button>
        </span>
      );
    }
    return <p className="truncate font-mono text-xs text-secondary select-text">{ref}</p>;
  }

  if (entry.source === "git") {
    return (
      <div className="flex items-center gap-1.5">
        <code className="font-mono text-xs text-secondary select-text">{shortCommit(ref)}</code>
        <IconButton
          icon={copied ? DoneIcon : CopyIcon}
          size="sm"
          label={copied ? "已复制提交号" : `复制提交号 ${shortCommit(ref)}`}
          onClick={onCopySha}
        />
      </div>
    );
  }

  return <p className="truncate text-xs text-secondary select-text">{ref}</p>;
}
