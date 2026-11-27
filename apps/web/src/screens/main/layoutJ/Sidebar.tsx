import { useState, type ReactNode, type RefObject } from "react";

import { useHub } from "@/model/hub";
import { isListed } from "@/model/selectors";
import type { HubSnapshot, SessionView as Session } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { ComputerIcon, ExpandIcon, ForwardIcon, SearchIcon, SettingsIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";

import { H_NAMES, nameOf } from "../layoutH/names";
import { askSpoken } from "../layoutH/useAsks";
import { MOD_HINT } from "./keys";
import { rollUp, wallState, WALL_STATE_WORD, type WallState } from "./model";
import { StatusMark } from "./StatusMark";
import { DRAG_TYPE } from "./Wall";

interface RepoBranch {
  project: string;
  sessions: Session[];
}

interface MachineBranch {
  name: string;
  online: boolean;
  repos: RepoBranch[];
}

const RANK: Record<string, number> = { keeper: 0, leader: 1, solo: 2 };

/** Computer → repo → its Smith, Leaders and solo sessions; Workers never (they are their Leader's). */
export function sidebarTree(hub: HubSnapshot): MachineBranch[] {
  const order = new Map(hub.projects.map((p, i) => [p.id, i]));
  return hub.machines.map((m) => {
    const here = hub.sessions.filter((s) => s.machine === m.name && isListed(s));
    const projects = [...new Set(here.map((s) => s.project))].sort((a, b) => (order.get(a) ?? 99) - (order.get(b) ?? 99) || a.localeCompare(b));
    return {
      name: m.name,
      online: m.online,
      repos: projects.map((project) => ({
        project,
        sessions: here.filter((s) => s.project === project).sort((a, b) => (RANK[a.role] ?? 3) - (RANK[b.role] ?? 3) || a.startedAt - b.startedAt || a.id.localeCompare(b.id)),
      })),
    };
  });
}

/** Under its repo a Smith is just 「Smith」 (0.4); a solo session says it is one. */
function rowName(s: Session): string {
  return s.role === "keeper" ? H_NAMES.keeperWord : nameOf(s);
}

function matches(s: Session, q: string): boolean {
  return [nameOf(s), s.project, s.title].some((t) => t.toLowerCase().includes(q));
}

/**
 * The desktop's sidebar, 240 (discussion 22, section 6): search (⌘K), then
 * one tree: computer → repo → Smith and each Leader, each level folding.
 * No separate agent list: the Leaders hang under their repo. A Leader
 * that asks has a red dot on its row; a folded repo (or computer) shows
 * the most pressing mark of what it holds. A row opens its session
 * filling the wall; a repo's name opens its tab; a Leader's row can be
 * dragged onto the wall to pin it there.
 */
export function Sidebar({
  searchRef,
  current,
  repoTab,
  onOpen,
  onRepo,
}: {
  searchRef: RefObject<HTMLInputElement | null>;
  /** The session filling the wall in the tab on show. */
  current: string | undefined;
  /** The repo whose tab is on show. */
  repoTab: string | undefined;
  onOpen: (id: string) => void;
  onRepo: (project: string) => void;
}) {
  const hub = useHub();
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set());
  const [query, setQuery] = useState("");
  const [said, setSaid] = useState(false);
  const q = query.trim().toLowerCase();
  const toggle = (key: string) =>
    setFolded((was) => {
      const next = new Set(was);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });

  const tree = sidebarTree(hub)
    .map((m) => ({
      ...m,
      repos: q ? m.repos.map((r) => (r.project.toLowerCase().includes(q) ? r : { ...r, sessions: r.sessions.filter((s) => matches(s, q)) })).filter((r) => r.sessions.length || r.project.toLowerCase().includes(q)) : m.repos,
    }))
    .filter((m) => !q || m.repos.length);
  type Hit = { repo: string } | { id: string };
  const first = tree.flatMap((m) => m.repos.flatMap((r): Hit[] => (r.project.toLowerCase().includes(q) ? [{ repo: r.project }] : r.sessions.map((s) => ({ id: s.id })))))[0];

  return (
    <nav aria-label="电脑、仓库和 agent" className="flex w-60 shrink-0 flex-col border-r border-border bg-surface-sunken">
      <div className="flex h-10 shrink-0 items-center px-2">
        <label className="flex h-7 min-w-0 flex-1 items-center gap-1.5 rounded-md border border-border bg-surface px-2 focus-within:border-border-strong">
          <SearchIcon aria-hidden className="size-3.5 shrink-0 text-secondary" />
          <input
            ref={searchRef}
            type="search"
            value={query}
            aria-label="搜索仓库和 agent"
            aria-keyshortcuts={`${MOD_HINT === "⌘" ? "Meta" : "Control"}+K`}
            placeholder="搜索"
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (e.key === "Escape") {
                e.preventDefault();
                setQuery("");
                e.currentTarget.blur();
              } else if (e.key === "Enter" && first) {
                e.preventDefault();
                if ("repo" in first) onRepo(first.repo);
                else onOpen(first.id);
              }
            }}
            className="h-full min-w-0 flex-1 bg-transparent text-row text-text outline-none placeholder:text-tertiary"
          />
          <span aria-hidden className="shrink-0 text-xs text-tertiary">
            {`${MOD_HINT}K`}
          </span>
        </label>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto pb-2">
        {q && tree.length === 0 ? <p className="px-3 py-2 text-xs text-secondary">{`没有叫「${query.trim()}」的仓库或 agent`}</p> : null}
        {tree.map((m) => {
          const mKey = `m:${m.name}`;
          const mOpen = Boolean(q) || !folded.has(mKey);
          const mState = rollUp(m.repos.flatMap((r) => r.sessions.map((s) => wallState(hub, s))));
          return (
            <section key={m.name} aria-label={`电脑 ${m.name}`} className="pt-1">
              <Row
                depth={0}
                expanded={mOpen}
                onToggle={() => toggle(mKey)}
                toggleLabel={`${mOpen ? "收起" : "展开"}电脑 ${m.name}`}
                mark={!mOpen ? <StatusMark state={mState} /> : null}
              >
                <span className="flex min-w-0 flex-1 items-center gap-1.5 px-1">
                  <ComputerIcon aria-hidden className="size-3.5 shrink-0 text-secondary" />
                  <span className="min-w-0 truncate text-xs text-secondary">{m.name}</span>
                  {m.online ? null : <span className="shrink-0 text-xs text-offline-text">离线</span>}
                </span>
              </Row>
              {mOpen ? (
                <ul>
                  {m.repos.map((r) => (
                    <Repo key={r.project} machine={m.name} repo={r} searching={Boolean(q)} folded={!q && folded.has(`${mKey}/${r.project}`)} onToggle={() => toggle(`${mKey}/${r.project}`)} current={current} repoTab={repoTab} onOpen={onOpen} onRepo={onRepo} />
                  ))}
                </ul>
              ) : null}
            </section>
          );
        })}
      </div>
      <div className="shrink-0 border-t border-border p-1">
        <button
          type="button"
          onClick={() => setSaid(true)}
          className="flex h-7 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-row text-text outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus"
        >
          <SettingsIcon aria-hidden className="size-3.5 text-secondary" />
          设置
        </button>
        {said ? (
          <div className="px-1 pt-1">
            <Notice tone="info" onDismiss={() => setSaid(false)}>
              演示里还没有设置页
            </Notice>
          </div>
        ) : null}
      </div>
    </nav>
  );
}

/** A 28 px row of the tree: a fold toggle (or its space), the content, a mark at the end. */
function Row({
  depth,
  expanded,
  onToggle,
  toggleLabel,
  mark,
  children,
  selected = false,
}: {
  depth: 0 | 1 | 2;
  expanded?: boolean;
  onToggle?: () => void;
  toggleLabel?: string;
  mark?: ReactNode;
  children: ReactNode;
  selected?: boolean;
}) {
  return (
    <div className={cn("group flex h-7 min-w-0 items-center pr-2", depth === 0 ? "pl-1" : depth === 1 ? "pl-3" : "pl-8", selected && "bg-selected")}>
      {onToggle ? (
        <button
          type="button"
          aria-expanded={expanded}
          aria-label={toggleLabel}
          onClick={onToggle}
          className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-secondary outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus"
        >
          {expanded ? <ExpandIcon aria-hidden className="size-3.5" /> : <ForwardIcon aria-hidden className="size-3.5" />}
        </button>
      ) : null}
      {children}
      {mark ? <span className="flex shrink-0 items-center">{mark}</span> : null}
    </div>
  );
}

function Repo({
  machine,
  repo,
  folded,
  onToggle,
  current,
  repoTab,
  onOpen,
  onRepo,
  searching,
}: {
  machine: string;
  repo: RepoBranch;
  searching: boolean;
  folded: boolean;
  onToggle: () => void;
  current: string | undefined;
  repoTab: string | undefined;
  onOpen: (id: string) => void;
  onRepo: (project: string) => void;
}) {
  const hub = useHub();
  // Solo sessions fold under one 「独行 N」 row, folded at first, so the Leaders stay in sight (Orca's 「N children」).
  const [soloOpen, setSoloOpen] = useState(false);
  const team = repo.sessions.filter((s) => s.role !== "solo");
  const solo = repo.sessions.filter((s) => s.role === "solo");
  const soloShown = soloOpen || searching;
  const soloAsking = solo.filter((s) => wallState(hub, s) === "asks").length;
  const states = repo.sessions.map((s) => wallState(hub, s));
  const asking = states.filter((s) => s === "asks").length;
  const rolled = rollUp(states);
  return (
    <li>
      <Row depth={1} expanded={!folded} onToggle={onToggle} toggleLabel={`${folded ? "展开" : "收起"} ${repo.project}`} mark={folded ? <StatusMark state={rolled} /> : null} selected={repoTab === repo.project}>
        <button
          type="button"
          onClick={() => onRepo(repo.project)}
          aria-label={`打开 ${repo.project} 的标签页${folded && asking ? `，${askSpoken(asking)}` : ""}`}
          aria-current={repoTab === repo.project ? "page" : undefined}
          className="flex h-6 min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-sm px-1 text-left outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus"
        >
          <ProjectAvatar project={repo.project} size="xs" />
          <span className="min-w-0 truncate text-row text-text">{repo.project}</span>
        </button>
      </Row>
      {folded ? null : (
        <ul aria-label={`${repo.project}（${machine}）`}>
          {team.map((s) => (
            <li key={s.id}>
              <SessionRow session={s} selected={current === s.id} onOpen={onOpen} />
            </li>
          ))}
          {solo.length ? (
            <li>
              <Row
                depth={2}
                expanded={soloShown}
                onToggle={() => setSoloOpen((v) => !v)}
                toggleLabel={`${soloShown ? "收起" : "展开"} ${repo.project} 的 ${solo.length} 个独行会话${!soloShown && soloAsking ? `，${askSpoken(soloAsking)}` : ""}`}
                mark={soloShown ? null : <StatusMark state={rollUp(solo.map((s) => wallState(hub, s)))} />}
              >
                <span className="min-w-0 flex-1 truncate px-1 text-xs text-secondary">{`独行 ${solo.length}`}</span>
              </Row>
              {soloShown ? (
                <ul aria-label={`${repo.project} 的独行会话`}>
                  {solo.map((s) => (
                    <li key={s.id}>
                      <SessionRow session={s} selected={current === s.id} onOpen={onOpen} deep />
                    </li>
                  ))}
                </ul>
              ) : null}
            </li>
          ) : null}
        </ul>
      )}
    </li>
  );
}

function SessionRow({ session, selected, onOpen, deep = false }: { session: Session; selected: boolean; onOpen: (id: string) => void; deep?: boolean }) {
  const hub = useHub();
  const state: WallState = wallState(hub, session);
  const name = rowName(session);
  const draggable = session.role === "leader" || session.role === "solo";
  const spoken = state === "asks" ? askSpoken() : WALL_STATE_WORD[state];
  return (
    <div className={cn("flex h-7 min-w-0 items-center pr-2", "pl-8", selected ? "bg-selected" : "hover:bg-hover")}>
      <button
        type="button"
        draggable={draggable}
        onDragStart={(e) => {
          e.dataTransfer.setData(DRAG_TYPE, session.id);
          e.dataTransfer.effectAllowed = "copy";
        }}
        onClick={() => onOpen(session.id)}
        aria-current={selected ? "true" : undefined}
        aria-label={`${session.role === "keeper" ? nameOf(session) : name}${session.role === "solo" ? "，独行" : ""}，${spoken}${draggable ? "，可以拖到墙上钉住" : ""}`}
        className={cn(
          "flex h-7 min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
          deep && "pl-6",
        )}
      >
        <StatusMark state={state} />
        <span className={state === "unseen" ? "min-w-0 flex-1 truncate text-row font-medium text-text" : session.role === "keeper" ? "min-w-0 flex-1 truncate text-row text-secondary" : "min-w-0 flex-1 truncate text-row text-text"}>{name}</span>
      </button>
    </div>
  );
}
