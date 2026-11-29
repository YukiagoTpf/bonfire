import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";

import { useHub } from "@/model/hub";
import { sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { NAMES } from "@/model/names";
import { EmptyState } from "@/ui/EmptyState";

import { fleetLine, FireKeeperPage } from "../layoutH/FireKeeperPage";
import { TerminalDock } from "../../terminal/TerminalOverlay";
import { RoutePage } from "../layoutH/Pages";
import { ConnectionLine, type Place } from "../parts";
import { useReportPlace } from "../place";
import { IInspector } from "./Inspector";
import { keyAction } from "./keys";
import { findPane, focusedTab, initialLayout, moveFocus, showTab, SMITH_TAB, splitWith, tabsOf, type RepoLayout } from "./layout";
import { asks as asksUser, findRepo, repoOfSession, reposByMachine, type Repo } from "./model";
import { Palette } from "./Palette";
import { RepoSidebar, type View } from "./Sidebar";
import { useIAsks } from "./useIAsks";
import { Workspace } from "./Workspace";

/** Where `session` opens: its repo, its tab (a Worker in its Leader's split). */
function placeFor(hub: ReturnType<typeof useHub>, repos: Repo[], session: Session | undefined): { repo: Repo; apply: (l: RepoLayout) => RepoLayout } | undefined {
  const repo = repoOfSession(hub, repos, session?.id);
  if (!session || !repo) return undefined;
  if (session.role === "worker" && session.parentId) {
    const leader = session.parentId;
    return { repo, apply: (l) => ({ ...showTab(l, leader), worker: { ...l.worker, [leader]: session.id }, workerFocused: true }) };
  }
  return { repo, apply: (l) => showTab(l, session.role === "keeper" ? SMITH_TAB : session.id) };
}

/**
 * Layout I on a desktop (docs/layout.md 12.5): the 224 px sidebar of repos by computer; the main area shows
 * the Fire Keeper, a repo's tabs and panes, or settings; the 332 px
 * inspector beside a repo with ⌘I. Each repo keeps its own tabs and
 * splits while the page is open. ⌘J goes between the Fire Keeper and
 * the last repo. Keys: keys.ts.
 */
export function PcI({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const groups = reposByMachine(hub);
  const repos = groups.flatMap((g) => g.repos);
  const given = sessionById(hub, initial?.session);
  const start = given && given.role !== "super" ? placeFor(hub, repos, given) : undefined;
  // The page opens on the Fire Keeper; a session given on the Agents side (the gallery's session frames, a window
  // widened past 1100 px) opens in its repo. One given on the Fire Keeper side waits in its repo for ⌘J.
  const [view, setView] = useState<View>(start && initial?.page === "agents" ? { kind: "repo", key: start.repo.key } : { kind: "fire-keeper" });
  const [lastRepo, setLastRepo] = useState<string | undefined>(start?.repo.key ?? repos[0]?.key);
  const [layouts, setLayouts] = useState<Record<string, RepoLayout>>(() => (start ? { [start.repo.key]: start.apply(initialLayout()) } : {}));
  const [inspector, setInspector] = useState(false);
  const [sidebar, setSidebar] = useState(true);
  const [palette, setPalette] = useState(false);
  const asks = useIAsks();

  // The open repo, also when its key moved (its Smith stopped, a second one became the first): found again by
  // project@computer and the tabs it had, its layout carried over to the new key.
  const viewKey = view.kind === "repo" ? view.key : undefined;
  const repo = findRepo(repos, viewKey, viewKey ? (layouts[viewKey]?.grid.flat() ?? []) : []);
  if (viewKey && repo && repo.key !== viewKey) {
    const moved = layouts[viewKey];
    setLayouts((all) => {
      const { [viewKey]: _old, ...rest } = all;
      return moved && !all[repo.key] ? { ...rest, [repo.key]: moved } : rest;
    });
    setView({ kind: "repo", key: repo.key });
    if (lastRepo === viewKey) setLastRepo(repo.key);
  }
  const layoutOf = useCallback((key: string) => layouts[key] ?? initialLayout(), [layouts]);
  const update = useCallback(
    (key: string, change: (l: RepoLayout) => RepoLayout) =>
      setLayouts((all) => {
        const was = all[key] ?? initialLayout();
        const next = change(was);
        return next === was ? all : { ...all, [key]: next };
      }),
    [],
  );

  const goRepo = (key: string, change?: (l: RepoLayout) => RepoLayout) => {
    if (change) update(key, change);
    setLastRepo(key);
    setView({ kind: "repo", key });
  };
  const openSession = (id: string) => {
    const place = placeFor(hub, repos, sessionById(hub, id));
    if (place) goRepo(place.repo.key, place.apply);
  };

  // The focused pane's session, for the inspector: the Smith, the Leader, or its Worker when the focus is there.
  const layout = repo ? layoutOf(repo.key) : undefined;
  const tab = layout ? focusedTab(layout) : undefined;
  const focusedSession = (() => {
    if (!repo || !layout || !tab) return undefined;
    if (tab === SMITH_TAB) return repo.smith;
    const worker = layout.workerFocused ? layout.worker[tab] : undefined;
    return sessionById(hub, worker) ?? sessionById(hub, tab);
  })();

  useReportPlace({ page: view.kind === "fire-keeper" ? "fire-keeper" : "agents", session: view.kind === "repo" ? focusedSession?.id : undefined }, initial, onPlace);

  const keyRef = useRef<(e: KeyboardEvent) => void>(() => undefined);
  const onKey = (e: KeyboardEvent) => {
    if (e.target instanceof Element && e.target.closest("[data-terminal-page]")) return;
    const action = keyAction(e);
    if (!action) return;
    // Over an open dialog or menu, the page's keys stay out.
    if (document.querySelector("[role=dialog], [role=menu]") && action.kind !== "palette") return;
    e.preventDefault();
    const current = repo && layout ? { repo, layout } : undefined;
    switch (action.kind) {
      case "fire-keeper":
        if (view.kind === "fire-keeper") {
          const back = lastRepo ?? repos[0]?.key;
          if (back) goRepo(back);
        } else setView({ kind: "fire-keeper" });
        return;
      case "palette":
        setPalette((v) => !v);
        return;
      case "sidebar":
        setSidebar((v) => !v);
        return;
      case "inspector":
        setInspector((v) => !v);
        return;
      case "repo-step": {
        if (repos.length === 0) return;
        const at = repo ? repos.indexOf(repo) : -1;
        const next = repos[(at + action.by + repos.length) % repos.length];
        if (next) goRepo(next.key);
        return;
      }
      case "next-ask": {
        // The next repo with something to answer, from the one after this; in it the first tab that asks.
        const at = repo ? repos.indexOf(repo) : -1;
        for (let i = 1; i <= repos.length; i++) {
          const r = repos[(at + i + repos.length) % repos.length];
          if (!r) continue;
          const who = [...(r.smith ? [r.smith] : []), ...r.leaders, ...r.solo].find((s) => asksUser(hub, s));
          if (!who) continue;
          goRepo(r.key, (l) => showTab(l, who.role === "keeper" ? SMITH_TAB : who.id));
          requestAnimationFrame(() => document.querySelector<HTMLElement>("[data-pane][data-focused] [data-pinned-ask] button, [data-pane][data-focused] [data-ask] button, [data-pane][data-focused] [data-pending-card] button")?.focus());
          return;
        }
        return;
      }
      default:
        break;
    }
    if (!current) return;
    const tabs = tabsOf(current.layout, current.repo);
    switch (action.kind) {
      case "tab": {
        const key = tabs[action.index];
        if (key) update(current.repo.key, (l) => showTab(l, key));
        return;
      }
      case "tab-step": {
        const at = tabs.indexOf(focusedTab(current.layout));
        const key = tabs[(at + action.by + tabs.length) % tabs.length];
        if (key) update(current.repo.key, (l) => showTab(l, key));
        return;
      }
      case "split": {
        // The next tab not on screen yet goes into the new pane.
        const hidden = tabs.find((k) => !findPane(current.layout, k));
        if (hidden) update(current.repo.key, (l) => splitWith(l, hidden, action.to) ?? l);
        return;
      }
      case "focus":
        update(current.repo.key, (l) => moveFocus(l, action.to));
        return;
      case "zoom":
        update(current.repo.key, (l) => ({ ...l, zoomed: !l.zoomed }));
        return;
      default:
        return;
    }
  };
  useLayoutEffect(() => {
    keyRef.current = onKey;
  });
  useEffect(() => {
    const listener = (e: KeyboardEvent) => keyRef.current(e);
    window.addEventListener("keydown", listener);
    return () => window.removeEventListener("keydown", listener);
  }, []);

  const onView = (next: View) => {
    if (next.kind === "repo") goRepo(next.key);
    else setView(next);
  };

  let main;
  if (view.kind === "fire-keeper") {
    const line = fleetLine(hub);
    // With no Fire Keeper, work goes to a repo's Smith: the last repo's, else the first that has one.
    const smithRepo = repos.find((r) => r.key === lastRepo && r.smith) ?? repos.find((r) => r.smith);
    const elsewhere = {
      detail: `还没有 ${NAMES.superAgent}。派活找各仓库的 ${NAMES.keeperWord}，在左边的仓库里。`,
      label: smithRepo ? `去 ${NAMES.keeper(smithRepo.project)}` : "",
      go: smithRepo ? () => goRepo(smithRepo.key, (l) => showTab(l, SMITH_TAB)) : undefined,
    };
    main = (
      <div className="flex h-full min-h-0 flex-col">
        <header className="flex h-10 shrink-0 items-center gap-2 border-b border-border bg-surface px-4">
          <h1 className="text-sm font-medium text-text">{NAMES.superAgent}</h1>
          {line ? <span className="min-w-0 truncate text-xs text-secondary tabular-nums">· {line}</span> : null}
        </header>
        <div className="min-h-0 flex-1">
          <TerminalDock sessionId={hub.sessions.find((session) => session.role === "super")?.id}>
            <FireKeeperPage newChat={false} onDismissNewChat={() => undefined} onOpen={openSession} elsewhere={elsewhere} />
          </TerminalDock>
        </div>
      </div>
    );
  } else if (view.kind === "settings") {
    main = <RoutePage route={{ kind: "manage" }} asks={asks} onOpen={openSession} onBack={() => (lastRepo ? goRepo(lastRepo) : setView({ kind: "fire-keeper" }))} short={false} />;
  } else if (repo && layout) {
    main = <Workspace key={repo.key} repo={repo} layout={layout} onLayout={(change) => update(repo.key, change)} asks={asks} inspector={inspector} onInspector={() => setInspector((v) => !v)} />;
  } else {
    main = <EmptyState title="这个仓库不在了" detail="它的会话可能都结束了。" />;
  }

  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      {sidebar ? <RepoSidebar view={view} onView={onView} /> : null}
      <main className="flex min-w-0 flex-1 flex-col">
        <ConnectionLine />
        <div className="min-h-0 flex-1">{main}</div>
      </main>
      {inspector && view.kind === "repo" && focusedSession ? <IInspector session={focusedSession} onOpen={openSession} onClose={() => setInspector(false)} /> : null}
      <Palette open={palette} onOpenChange={setPalette} repos={repos} onRepo={(key) => goRepo(key)} onSession={openSession} onFireKeeper={() => setView({ kind: "fire-keeper" })} />
    </div>
  );
}
