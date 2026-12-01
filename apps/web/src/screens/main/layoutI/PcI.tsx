import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { projectById, sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { Sheet } from "@/ui/Sheet";

import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { TerminalDock } from "../../terminal/TerminalOverlay";
import { DispatchSheet } from "../layoutH/DispatchSheet";
import { fleetLine, FireKeeperPage } from "../layoutH/FireKeeperPage";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { ManagePage } from "../ManagePage";
import NewSessionForm from "../NewSessionForm";
import { ConnectionLine, type Place } from "../parts";
import { useReportPlace } from "../place";
import { IInspector } from "./Inspector";
import { keyAction } from "./keys";
import {
  defaultTabOf,
  findPane,
  focusedTab,
  initialLayout,
  isSmithTab,
  moveFocus,
  PROJECT_TAB,
  showTab,
  SMITH_TAB,
  smithTabOf,
  splitWith,
  tabsOf,
  type RepoLayout,
} from "./layout";
import { asks as asksUser, findRepo, repoOfSession, reposByMachine, reposOf, type Repo } from "./model";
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
  return { repo, apply: (l) => showTab(l, session.role === "keeper" ? smithTabOf(repo, session.id) : session.id) };
}

/**
 * Layout I on a desktop (docs/layout.md 12.5, 12.7):
 * - 224 px sidebar: Fire Keeper, canonical Projects + bottom 「独行」 (or repos by computer on legacy hubs), Settings.
 * - Main area: Fire Keeper chat, workspace tabs (Smith(s), fixed 「项目」 tab, Leaders, solo) up to 2×2 splits, or Settings.
 * - 332 px inspector beside a workspace with ⌘I. ⌘J toggles between Fire Keeper and the last workspace.
 */
export function PcI({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const hasLedger = hub.hub.caps.ledger;
  const localMachine = useLocalMachine()?.machineId;
  const repos = hasLedger ? reposOf(hub, localMachine) : reposByMachine(hub, localMachine).flatMap((g) => g.repos);
  const given = sessionById(hub, initial?.session);
  const start = given && given.role !== "super" ? placeFor(hub, repos, given) : undefined;
  const initialProjectRepo = initial?.project ? repos.find((r) => r.projectId === initial.project || r.key === initial.project) : undefined;

  const [view, setView] = useState<View>(() => {
    if (initial?.manage || initial?.plugins || initial?.addSpaceSheet) return { kind: "settings" };
    if (initialProjectRepo) return { kind: "repo", key: initialProjectRepo.key };
    if (start && initial?.page === "agents") return { kind: "repo", key: start.repo.key };
    return { kind: "fire-keeper" };
  });
  const [lastRepo, setLastRepo] = useState<string | undefined>(initialProjectRepo?.key ?? start?.repo.key ?? repos[0]?.key);
  const [layouts, setLayouts] = useState<Record<string, RepoLayout>>(() => {
    if (initialProjectRepo) {
      const first = hasLedger ? PROJECT_TAB : defaultTabOf(initialProjectRepo, hasLedger);
      return { [initialProjectRepo.key]: initialLayout(first) };
    }
    if (start) return { [start.repo.key]: start.apply(initialLayout(defaultTabOf(start.repo, hasLedger))) };
    return {};
  });
  const [inspector, setInspector] = useState(false);
  const [sidebar, setSidebar] = useState(true);
  const [palette, setPalette] = useState(false);
  const [openPlugins, setOpenPlugins] = useState(() => Boolean(initial?.plugins));
  // 「派活」 to a project with no Smith running (the hub starts one), and 「新建会话」.
  const [dispatching, setDispatching] = useState<{ project?: string } | null>(null);
  const [launching, setLaunching] = useState(false);
  // A session just started is opened once the fleet has it: the reply may come before this page sees it.
  const [pendingOpen, setPendingOpen] = useState<string>();
  const asks = useIAsks();
  const fkEdge = useScrollEdgeKey(view.kind === "fire-keeper" ? "fire-keeper" : undefined);

  // The open repo, also when its key moved (legacy hubs): carry its layout over to the new key.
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

  const defaultForKey = (key: string) => {
    const target = repos.find((r) => r.key === key);
    return target ? defaultTabOf(target, hasLedger) : SMITH_TAB;
  };
  const layoutOf = (key: string) => layouts[key] ?? initialLayout(defaultForKey(key));
  const update = (key: string, change: (l: RepoLayout) => RepoLayout) =>
    setLayouts((all) => {
      const was = all[key] ?? initialLayout(defaultForKey(key));
      const next = change(was);
      return next === was ? all : { ...all, [key]: next };
    });

  const goRepo = (key: string, change?: (l: RepoLayout) => RepoLayout) => {
    if (change) update(key, change);
    setLastRepo(key);
    setView({ kind: "repo", key });
  };
  const openSession = (id: string) => {
    const target = sessionById(hub, id);
    // A Smith just started may not have its project yet (the daemon reports it a moment later): wait, not 独行.
    if (!target || (hasLedger && target.role === "keeper" && !target.projectId)) {
      setPendingOpen(id);
      return;
    }
    setPendingOpen(undefined);
    if (target.role === "super") {
      setView({ kind: "fire-keeper" });
      return;
    }
    const place = placeFor(hub, repos, target);
    if (place) goRepo(place.repo.key, place.apply);
  };
  const pending = sessionById(hub, pendingOpen);
  if (pending && !(hasLedger && pending.role === "keeper" && !pending.projectId)) openSession(pending.id);
  const openProject = (projectId: string) => {
    const target = repos.find((r) => r.projectId === projectId || r.key === projectId);
    if (!target) return;
    if (hasLedger && !target.isSolo) goRepo(target.key, (l) => showTab(l, PROJECT_TAB));
    else goRepo(target.key);
  };

  // The focused pane's session, for the inspector: the Smith, the Leader, or its Worker when the focus is there.
  const layout = repo ? layoutOf(repo.key) : undefined;
  const tab = layout ? focusedTab(layout) : undefined;
  const focusedSession = (() => {
    if (!repo || !layout || !tab || tab === PROJECT_TAB) return undefined;
    if (isSmithTab(tab)) {
      const smiths = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
      return tab === SMITH_TAB ? (smiths[0] ?? repo.lastSmith) : smiths.find((s) => s.id === tab.slice("smith:".length));
    }
    const worker = layout.workerFocused ? layout.worker[tab] : undefined;
    return sessionById(hub, worker) ?? sessionById(hub, tab);
  })();

  useReportPlace(
    {
      page: view.kind === "fire-keeper" ? "fire-keeper" : "agents",
      session: view.kind === "repo" ? focusedSession?.id : undefined,
      project: view.kind === "repo" && tab === PROJECT_TAB ? repo?.projectId : undefined,
    },
    initial,
    onPlace,
  );

  const keyRef = useRef<(e: KeyboardEvent) => void>(() => undefined);
  const onKey = (e: KeyboardEvent) => {
    if (e.target instanceof Element && e.target.closest("[data-terminal-page]")) return;
    const action = keyAction(e);
    if (!action) return;
    // Over an open dialog or menu, the page's keys stay out.
    if (document.querySelector("[role=dialog], dialog[open], [role=menu]") && action.kind !== "palette") return;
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
          const smiths = r.smiths && r.smiths.length > 0 ? r.smiths : r.smith ? [r.smith] : [];
          const who = [...smiths, ...r.leaders, ...r.solo].find((s) => asksUser(hub, s));
          if (!who) continue;
          goRepo(r.key, (l) => showTab(l, who.role === "keeper" ? smithTabOf(r, who.id) : who.id));
          requestAnimationFrame(() =>
            document.querySelector<HTMLElement>("[data-pane][data-focused] [data-pinned-ask] button, [data-pane][data-focused] [data-ask] button, [data-pane][data-focused] [data-pending-card] button")?.focus(),
          );
          return;
        }
        return;
      }
      default:
        break;
    }
    if (!current) return;
    const tabs = tabsOf(current.layout, current.repo, hasLedger);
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
    // Going somewhere yourself drops a session still waited for: it never jumps in later.
    setPendingOpen(undefined);
    if (next.kind === "repo") goRepo(next.key);
    else setView(next);
  };

  // 「新建会话」 like the phone's: owner, connected, a computer online to start it on.
  const launchEnvs = hub.envs.filter((env) => env.online && (env.hostKind === "runtime" || env.hostKind === "herdr"));
  const canLaunch = hub.hub.role === "owner" && hub.hub.connected && launchEnvs.length > 0;

  let main;
  if (view.kind === "fire-keeper") {
    const line = fleetLine(hub);
    // With no Fire Keeper, work goes to a project's Smith: the last project's, else the first that has one,
    // else 「派活」, which starts one.
    const smithRepo = repos.find((r) => r.key === lastRepo && r.smith) ?? repos.find((r) => r.smith);
    const canDispatch = repos.some((r) => !r.isSolo);
    const elsewhere = {
      detail: `还没有 ${NAMES.superAgent}。派活找各项目的 ${NAMES.keeperWord}，在左边的项目里。`,
      label: smithRepo ? `去 ${NAMES.keeper(smithRepo.project)}` : canDispatch ? "派活" : "",
      go: smithRepo ? () => goRepo(smithRepo.key, (l) => showTab(l, SMITH_TAB)) : canDispatch ? () => setDispatching({}) : undefined,
    };
    const activeSuper = hub.sessions.find((session) => session.role === "super" && !session.ended && session.attention !== "archived");
    main = (
      <div className="flex h-full min-h-0 flex-col">
        <header
          className={cn(
            "flex h-11 shrink-0 items-center gap-2 border-b bg-bg px-4 transition-colors duration-fast ease-out",
            fkEdge.edge ? "border-border" : "border-transparent",
          )}
        >
          <FireKeeperAvatar size="xs" />
          <h1 className="text-base font-medium text-text">{NAMES.superAgent}</h1>
          {line ? <span className="min-w-0 truncate text-sm text-secondary tabular-nums">· {line}</span> : null}
        </header>
        <div className="min-h-0 flex-1" onScrollCapture={fkEdge.onScrollCapture}>
          <TerminalDock sessionId={activeSuper?.id}>
            <FireKeeperPage
              newChat={false}
              onDismissNewChat={() => undefined}
              onOpen={openSession}
              onOpenProject={openProject}
              elsewhere={elsewhere}
              initialStartSheet={initial?.startFireKeeperSheet}
              initialSwapSheet={initial?.swapFireKeeperSheet}
              onOpenPlugins={() => {
                setOpenPlugins(true);
                setView({ kind: "settings" });
              }}
              showConnection={false}
            />
          </TerminalDock>
        </div>
      </div>
    );
  } else if (view.kind === "settings") {
    main = (
      <ManagePage
        onBack={() => {
          setOpenPlugins(false);
          if (lastRepo) goRepo(lastRepo);
          else setView({ kind: "fire-keeper" });
        }}
        short={false}
        initialPlugins={initial?.plugins ?? (openPlugins ? true : undefined)}
        initialAddSpace={initial?.addSpaceSheet}
      />
    );
  } else if (repo && layout) {
    main = (
      <Workspace
        key={repo.key}
        repo={repo}
        layout={layout}
        onLayout={(change) => update(repo.key, change)}
        asks={asks}
        inspector={inspector}
        onInspector={() => setInspector((v) => !v)}
        onOpenProject={openProject}
        onDispatch={(project) => setDispatching({ project })}
        initialProjectTab={initial?.projectTab}
        initialProjectConflictNoteId={initial?.projectConflictNoteId}
        initialProjectSheet={initial?.projectSheet}
      />
    );
  } else {
    main = <EmptyState title={hasLedger ? "这个项目不在了" : "这个仓库不在了"} detail="它的会话可能都结束了。" />;
  }

  const showInspector = inspector && view.kind === "repo" && Boolean(focusedSession);
  const viewFadeKey = view.kind === "repo" ? `repo:${repo?.key ?? ""}` : view.kind;

  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      <div
        data-sidebar-open={sidebar ? "" : undefined}
        inert={!sidebar || undefined}
        aria-hidden={!sidebar || undefined}
        className={cn(
          "h-full shrink-0 overflow-hidden transition-all duration-slow ease-standard",
          sidebar ? "visible w-56 opacity-100" : "invisible w-0 opacity-0",
        )}
      >
        <RepoSidebar view={view} onView={onView} onNewSession={canLaunch ? () => setLaunching(true) : undefined} />
      </div>
      <main className="flex min-w-0 flex-1 flex-col">
        <ConnectionLine />
        {view.kind === "repo" ? (
          <HubPluginApprovalNotice
            onOpen={() => {
              setOpenPlugins(true);
              setView({ kind: "settings" });
            }}
          />
        ) : null}
        <div key={viewFadeKey} className="motion-fade min-h-0 flex-1">
          {main}
        </div>
      </main>
      <div
        data-inspector-open={showInspector ? "" : undefined}
        inert={!showInspector || undefined}
        aria-hidden={!showInspector || undefined}
        className={cn(
          "h-full shrink-0 overflow-hidden transition-all duration-slow ease-standard",
          showInspector ? "visible w-83 opacity-100" : "invisible w-0 opacity-0",
        )}
      >
        {focusedSession ? (
          <IInspector
            open={showInspector}
            session={focusedSession}
            onOpen={openSession}
            onOpenProject={openProject}
            onClose={() => setInspector(false)}
          />
        ) : null}
      </div>
      <Palette
        open={palette}
        onOpenChange={setPalette}
        repos={repos}
        onRepo={(key) => goRepo(key)}
        onProjectPage={(key) => goRepo(key, (l) => showTab(l, PROJECT_TAB))}
        onSession={openSession}
        onFireKeeper={() => setView({ kind: "fire-keeper" })}
      />
      <DispatchSheet open={dispatching !== null} onOpenChange={(next) => { if (!next) setDispatching(null); }} onOpen={openSession} project={dispatching?.project} />
      {canLaunch ? (
        <Sheet open={launching} onOpenChange={setLaunching} title="新建会话">
          {launching ? (
            <NewSessionForm
              envs={launchEnvs}
              machineId={localMachine}
              locations={projectById(hub, repo?.projectId)?.locations}
              transport={transport}
              close={() => setLaunching(false)}
              closeLabel="取消"
              opened={(id) => {
                setLaunching(false);
                openSession(id);
              }}
            />
          ) : null}
        </Sheet>
      ) : null}
    </div>
  );
}
