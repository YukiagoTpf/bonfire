import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { useHub } from "@/model/hub";
import { NAMES } from "@/model/names";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { SessionView as Session } from "@/model/types";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { boardEntryTitle } from "@/screens/board/boardState";
import { CloseIcon, SearchIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Kbd, KbdGroup } from "@/ui/Kbd";
import { ScrollArea } from "@/ui/ScrollArea";

import type { StartRole } from "../start/startPrefs";
import { nameOf } from "../layoutH/names";
import { sessionState, type Repo } from "./model";
import { StateMark, STATE_WORDS } from "./StateMark";

interface Entry {
  key: string;
  group: "workspaces" | "actions" | "sessions";
  label: string;
  where: string;
  state?: ReturnType<typeof sessionState>;
  go: () => void;
}

interface PaletteProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  repos: Repo[];
  soloSessions: Session[];
  onRepo: (key: string) => void;
  onProjectPage?: (key: string) => void;
  onStart?: (projectId: string, role: StartRole) => void;
  onBoard?: (boardId: string) => void;
  onSession: (id: string) => void;
  onFireKeeper: () => void;
}

/**
 * ⌘K: centred command palette to jump to a project, project inspector, Leader,
 * or solo session by name. Arrow keys move highlight; Enter opens the match.
 */
export function Palette(props: PaletteProps) {
  if (!props.open || typeof document === "undefined") return null;
  return <PaletteDialog {...props} />;
}

function PaletteDialog({ onOpenChange, repos, soloSessions, onRepo, onProjectPage, onStart, onBoard, onSession, onFireKeeper }: PaletteProps) {
  const hub = useHub();
  const hasLedger = hub.hub.caps.ledger;
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const [starting, setStarting] = useState(true);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const prev = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    inputRef.current?.focus();
    const frame = requestAnimationFrame(() => setStarting(false));
    return () => {
      cancelAnimationFrame(frame);
      requestAnimationFrame(() => prev?.focus());
    };
  }, []);

  const close = () => onOpenChange(false);

  const entries: Entry[] = [
    { key: "fire-keeper", group: "workspaces", label: NAMES.superAgent, where: "", go: onFireKeeper },
    ...hub.boards.map((board): Entry => ({
      key: `board:${board.id}`,
      group: "workspaces",
      label: boardEntryTitle(board),
      where: hub.machines.find((m) => m.id === board.machineId)?.name ?? "",
      go: () => onBoard?.(board.id),
    })),
    ...repos.flatMap((r): Entry[] => {
      const workspace: Entry = {
        key: `repo:${r.key}`,
        group: "workspaces",
        label: r.project,
        where: r.machine,
        go: () => onRepo(r.key),
      };
      if (hasLedger && r.projectId && onProjectPage) {
        return [
          workspace,
          {
            key: `project:${r.key}`,
            group: "workspaces",
            label: `${r.project} · 项目页`,
            where: r.machine,
            go: () => onProjectPage(r.key),
          },
        ];
      }
      return [workspace];
    }),
    ...(onStart
      ? repos.flatMap((r): Entry[] => {
          const pid = r.projectId ?? r.key;
          return [
            {
              key: `start-leader:${r.key}`,
              group: "actions",
              label: `在 ${r.project} 开 Leader`,
              where: r.machine,
              go: () => onStart(pid, "leader"),
            },
            {
              key: `start-session:${r.key}`,
              group: "actions",
              label: `在 ${r.project} 开会话`,
              where: r.machine,
              go: () => onStart(pid, "session"),
            },
          ];
        })
      : []),
    ...repos.flatMap((r) =>
      r.leaders
        .filter((l) => isLiveOrUserTroubled(hub, l))
        .map(
          (s): Entry => ({
            key: s.id,
            group: "sessions",
            label: nameOf(s),
            where: r.project,
            state: sessionState(hub, s),
            go: () => onSession(s.id),
          }),
        ),
    ),
    ...soloSessions.map(
      (s): Entry => ({
        key: s.id,
        group: "sessions",
        label: nameOf(s),
        where: s.project ? `${s.project} · 独行` : "独行",
        state: sessionState(hub, s),
        go: () => onSession(s.id),
      }),
    ),
  ];

  const q = query.trim().toLowerCase();
  const found = (q ? entries.filter((e) => `${e.label} ${e.where}`.toLowerCase().includes(q)) : entries).slice(0, 30);
  const clampedIndex = found.length === 0 ? -1 : Math.min(activeIndex, found.length - 1);

  const workspaces = found.filter((e) => e.group === "workspaces");
  const actions = found.filter((e) => e.group === "actions");
  const sessions = found.filter((e) => e.group === "sessions");
  const groups = [
    { id: "workspaces", title: hasLedger ? "项目" : "仓库", items: workspaces },
    { id: "actions", title: "开始", items: actions },
    { id: "sessions", title: "Leader 与独行", items: sessions },
  ].filter((g) => g.items.length > 0);
  const indexByKey = new Map(found.map((e, i) => [e.key, i]));

  const run = (entry: Entry | undefined) => {
    if (!entry) return;
    entry.go();
    close();
  };

  useEffect(() => {
    const handler = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        onOpenChange(false);
        return;
      }
      if (event.key === "ArrowDown") {
        if (found.length === 0) return;
        event.preventDefault();
        setActiveIndex((i) => (i + 1) % found.length);
        return;
      }
      if (event.key === "ArrowUp") {
        if (found.length === 0) return;
        event.preventDefault();
        setActiveIndex((i) => (i - 1 + found.length) % found.length);
        return;
      }
      if (event.key === "Enter" && !event.isComposing && document.activeElement === inputRef.current) {
        event.preventDefault();
        const target = found[clampedIndex] ?? found[0];
        if (!target) return;
        target.go();
        onOpenChange(false);
      }
    };
    document.addEventListener("keydown", handler);
    return () => document.removeEventListener("keydown", handler);
  }, [clampedIndex, found, onOpenChange]);

  return createPortal(
    <>
      <button
        type="button"
        tabIndex={-1}
        aria-label="关闭命令面板"
        onClick={close}
        data-starting-style={starting ? "" : undefined}
        className="fixed inset-0 z-50 bg-scrim motion-scrim"
      />
      <dialog
        open
        aria-modal="true"
        aria-label="跳到"
        data-starting-style={starting ? "" : undefined}
        className="fixed inset-x-0 top-24 z-50 mx-auto my-0 flex max-h-128 w-full max-w-xl flex-col overflow-hidden rounded-xl border border-border bg-surface-raised p-0 text-text shadow-dialog outline-none motion-dialog"
      >
        <div className="flex h-12 shrink-0 items-center gap-3 border-b border-border px-4">
          <SearchIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActiveIndex(0);
            }}
            placeholder="项目、项目页、Leader 或独行会话的名字"
            aria-label="搜索项目、Leader 或会话"
            className="h-full min-w-0 flex-1 bg-transparent text-md text-text outline-none placeholder:text-tertiary"
          />
          {query ? (
            <IconButton
              icon={CloseIcon}
              size="compact"
              variant="ghost"
              label="清空搜索"
              noTooltip
              onClick={() => {
                setQuery("");
                setActiveIndex(0);
                inputRef.current?.focus();
              }}
            />
          ) : null}
        </div>
        <ScrollArea aria-label="跳到哪里" className="min-h-0 flex-1" edgeFade fadeFrom="surface">
          <div className="py-2">
            {groups.length > 0 ? (
              groups.map((group) => (
                <section key={group.id} aria-label={group.title} className="pb-1 last:pb-0">
                  <h2 className="px-4 pt-2 pb-1 text-xs font-medium text-secondary">{group.title}</h2>
                  <ul className="flex flex-col gap-0.5">
                    {group.items.map((e) => {
                      const idx = indexByKey.get(e.key) ?? -1;
                      const highlighted = idx === clampedIndex;
                      return (
                        <li key={e.key} className="flex">
                          <button
                            type="button"
                            onMouseEnter={() => {
                              if (idx >= 0) setActiveIndex(idx);
                            }}
                            onClick={() => run(e)}
                            aria-label={[e.label, e.where, e.state && e.state !== "idle" ? STATE_WORDS[e.state] : ""].filter(Boolean).join("，")}
                            className={cn(
                              "mx-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-base text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45 active:bg-selected",
                              highlighted ? "bg-hover" : "hover:bg-hover",
                            )}
                          >
                            {e.state ? <StateMark state={e.state} /> : <span aria-hidden className="size-2.5 shrink-0" />}
                            <span className="min-w-0 flex-1 truncate">{e.label}</span>
                            {e.where ? <span className="shrink-0 text-xs text-tertiary">{e.where}</span> : null}
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                </section>
              ))
            ) : (
              <EmptyState title="没有匹配的项目或会话" />
            )}
          </div>
        </ScrollArea>
        <div className="flex shrink-0 items-center gap-4 border-t border-border bg-surface-sunken px-4 py-2 text-xs text-tertiary">
          <span className="inline-flex items-center gap-1.5">
            <KbdGroup>
              <Kbd>↑</Kbd>
              <Kbd>↓</Kbd>
            </KbdGroup>
            <span>选择</span>
          </span>
          <span className="inline-flex items-center gap-1.5">
            <Kbd>Enter</Kbd>
            <span>打开</span>
          </span>
          <span className="inline-flex items-center gap-1.5">
            <Kbd>Esc</Kbd>
            <span>关闭</span>
          </span>
        </div>
      </dialog>
    </>,
    document.body,
  );
}
