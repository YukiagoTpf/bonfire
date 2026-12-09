import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { canAddProject } from "@/model/addProject";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canOpenNewSession, projectKeepers, sessionById } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { ProjectView, SessionView as Session } from "@/model/types";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { CloseIcon, ComputerIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { useToast } from "@/ui/Toast";

import { BoardPage } from "../../board/BoardPage";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { SessionView } from "../../session/SessionView";
import { PairRequestCards } from "../PairRequests";
import { TerminalDock, useTerminalActions } from "../../terminal/TerminalOverlay";
import { DispatchSheet } from "../layoutH/DispatchSheet";
import { fleetLine, FireKeeperPage } from "../layoutH/FireKeeperPage";
import { useScrollEdgeKey } from "../layoutH/useScrollEdge";
import { ManagePage } from "../ManagePage";
import { AddProjectSheet } from "../AddProjectSheet";
import { ConnectionLine, type Place } from "../parts";
import { useReportPlace } from "../place";
import { StartPage, type StartPageSeed } from "../start/StartPage";
import { IInspector } from "./Inspector";
import { keyAction } from "./keys";
import { asks as asksUser, repoOfSession, soloSessionsOf, treeReposOf } from "./model";
import { Palette } from "./Palette";
import { SessionPane, SmithPane } from "./Panes";
import { RepoSidebar, type View } from "./Sidebar";

/**
 * Layout I on a desktop (IA-1, ia-common):
 * - 224 px sidebar project tree: Fire Keeper (+ 新建会话), Projects (click = Keeper chat,
 *   chevron = nested Leaders + 「已完成 N」), bottom 「独行」, and Settings.
 * - Main area: single full-width reading column with breadcrumb header (no tab strip,
 *   no LeaderBoard). Workers fold under a Leader's header and split beside on click.
 * - 332 px inspector (⌘I): Project tabs (流水/沉淀/任务) for Keeper chat,
 *   checklist/Workers/改动 for Leaders, 改动 only for 独行.
 */
export function PcI({ initial, onPlace }: { initial?: Place; onPlace?: (place: Place) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const repos = treeReposOf(hub, localMachine);
  const soloSessions = soloSessionsOf(hub, localMachine);
  const given = sessionById(hub, initial?.session);
  const initialProjectRepo = initial?.project ? repos.find((r) => r.projectId === initial.project || r.key === initial.project) : undefined;
  const givenRepo = given && given.role !== "super" && given.role !== "solo" ? repoOfSession(hub, repos, given.id) : undefined;

  const [view, setView] = useState<View>(() => {
    if (initial?.start) return { kind: "start", seed: initial.start === true ? undefined : initial.start };
    if (initial?.manage || initial?.plugins || initial?.addSpaceSheet) return { kind: "settings" };
    if (initial?.board) return { kind: "board", id: initial.board, sessionId: initial.session };
    if (initialProjectRepo) return { kind: "project", key: initialProjectRepo.key };
    if (given && initial?.page === "agents" && given.role !== "super") {
      if (given.role === "keeper" && givenRepo) return { kind: "project", key: givenRepo.key, smithId: given.id };
      if (given.role === "worker" && given.parentId) return { kind: "session", id: given.parentId };
      return { kind: "session", id: given.id };
    }
    return { kind: "fire-keeper" };
  });

  const [expanded, setExpanded] = useState<Record<string, boolean>>(() => {
    const startProject =
      initialProjectRepo?.key ??
      (given && initial?.page === "agents" && given.role !== "super" ? givenRepo?.key : undefined);
    return startProject ? { [startProject]: true } : {};
  });

  const [openWorkers, setOpenWorkers] = useState<Record<string, string | undefined>>(() =>
    given?.role === "worker" && given.parentId && initial?.page === "agents" ? { [given.parentId]: given.id } : {},
  );
  const [workerFocused, setWorkerFocused] = useState(() =>
    Boolean(given?.role === "worker" && given.parentId && initial?.page === "agents"),
  );

  const [lastTarget, setLastTarget] = useState<Extract<View, { kind: "project" | "session" }> | undefined>(() => {
    if (initialProjectRepo) return { kind: "project", key: initialProjectRepo.key };
    if (given && initial?.page === "agents" && given.role !== "super") {
      if (given.role === "keeper" && givenRepo) return { kind: "project", key: givenRepo.key, smithId: given.id };
      if (given.role === "worker" && given.parentId) return { kind: "session", id: given.parentId };
      return { kind: "session", id: given.id };
    }
    return repos[0] ? { kind: "project", key: repos[0].key } : undefined;
  });

  const [inspector, setInspector] = useState(() =>
    Boolean(
      initialProjectRepo &&
        ((initial?.projectTab && initial.projectTab !== "sessions") || initial?.projectConflictNoteId || initial?.projectSheet),
    ),
  );
  const [sidebar, setSidebar] = useState(true);
  const [palette, setPalette] = useState(false);
  const [openPlugins, setOpenPlugins] = useState(() => Boolean(initial?.plugins));
  const [dispatching, setDispatching] = useState<{ project?: string } | null>(null);
  const canAdd = canAddProject(hub.hub, hub.envs);
  const [addingProject, setAddingProject] = useState(() => Boolean(initial?.addProjectSheet && canAdd));
  const [pendingOpen, setPendingOpen] = useState<string>();
  const fkEdge = useScrollEdgeKey(view.kind === "fire-keeper" ? "fire-keeper" : undefined);

  const activeRepo =
    view.kind === "project"
      ? repos.find((r) => r.key === view.key)
      : view.kind === "session"
        ? repoOfSession(hub, repos, view.id)
        : undefined;
  const activeSession = view.kind === "session" ? sessionById(hub, view.id) : undefined;
  const activeSmith =
    view.kind === "project" && activeRepo
      ? (view.smithId ? (activeRepo.smiths?.find((s) => s.id === view.smithId) ?? sessionById(hub, view.smithId)) : undefined) ??
        activeRepo.smith ??
        activeRepo.lastSmith
      : undefined;

  const ensureExpanded = (key: string | undefined) => {
    if (!key) return;
    setExpanded((prev) => (prev[key] ? prev : { ...prev, [key]: true }));
  };

  const goProject = (key: string, smithId?: string, openInspector?: boolean) => {
    const next: View = { kind: "project", key, smithId };
    ensureExpanded(key);
    setLastTarget(next);
    setView(next);
    setWorkerFocused(false);
    if (openInspector !== undefined) setInspector(openInspector);
  };

  const openSession = (id: string) => {
    const target = sessionById(hub, id);
    if (!target) {
      setPendingOpen(id);
      return;
    }
    setPendingOpen(undefined);
    if (target.role === "super") {
      setView({ kind: "fire-keeper" });
      return;
    }
    if (target.role === "keeper") {
      const repo = repoOfSession(hub, repos, target.id);
      if (repo && !repo.isSolo) {
        goProject(repo.key, target.id);
        return;
      }
    }
    if (target.role === "worker" && target.parentId) {
      const leaderId = target.parentId;
      const repo = repoOfSession(hub, repos, leaderId);
      if (repo && !repo.isSolo) ensureExpanded(repo.key);
      setOpenWorkers((prev) => ({ ...prev, [leaderId]: target.id }));
      setWorkerFocused(true);
      setInspector(false);
      const next: View = { kind: "session", id: leaderId };
      setLastTarget(next);
      setView(next);
      return;
    }
    const repo = target.role === "leader" ? repoOfSession(hub, repos, target.id) : undefined;
    if (repo && !repo.isSolo) ensureExpanded(repo.key);
    setWorkerFocused(false);
    const next: View = { kind: "session", id: target.id };
    setLastTarget(next);
    setView(next);
  };

  const jumpToQuestion = (id: string) => {
    openSession(id);
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        const el = document.querySelector<HTMLElement>(
          "[data-pane][data-focused] [data-pinned-ask] button, [data-pane][data-focused] [data-trouble-notice] button, [data-pane][data-focused] [data-pending-card] button, [data-pane][data-focused] [data-ask] button",
        );
        el?.scrollIntoView({ block: "nearest" });
        el?.focus();
      }),
    );
  };

  const pending = sessionById(hub, pendingOpen);
  if (pending && !(hub.hub.caps.ledger && pending.role === "keeper" && !pending.projectId)) openSession(pending.id);

  const openProjectPage = (projectId: string) => {
    const target = repos.find((r) => r.projectId === projectId || r.key === projectId);
    if (!target) return;
    goProject(target.key, undefined, true);
  };

  const openSmithProject = (projectKey: string) => {
    const target = repos.find((r) => r.key === projectKey) ?? repos.find((r) => r.projectId === projectKey);
    if (target) goProject(target.key);
  };

  const handleProjectRemoved = (projectId: string) => {
    setExpanded((prev) => {
      if (!(projectId in prev)) return prev;
      const next = { ...prev };
      delete next[projectId];
      return next;
    });
    setLastTarget((cur) => (cur?.kind === "project" && cur.key === projectId ? undefined : cur));
    if (view.kind === "project" && (activeRepo?.projectId === projectId || view.key === projectId)) {
      setInspector(false);
      setView({ kind: "fire-keeper" });
    }
  };

  const openStart = (seed?: StartPageSeed) => {
    setInspector(false);
    setView({ kind: "start", seed });
  };

  const openAddedProject = (project: ProjectView | string) => {
    const projectId = typeof project === "string" ? project : project.id;
    setAddingProject(false);
    if (view.kind === "start") {
      setView({ kind: "start", seed: { ...view.seed, projectId } });
      return;
    }
    const latest = transport.getSnapshot();
    const smith = projectKeepers(latest, projectId)[0];
    goProject(projectId, smith?.id);
  };

  const focusedSession: Session | undefined = (() => {
    if (view.kind === "project") return activeSmith;
    if (view.kind === "session" && activeSession) {
      const workerId = workerFocused ? openWorkers[activeSession.id] : undefined;
      return sessionById(hub, workerId) ?? activeSession;
    }
    return undefined;
  })();

  useReportPlace(
    {
      page: view.kind === "fire-keeper" ? "fire-keeper" : "agents",
      session: view.kind === "project" ? activeSmith?.id : view.kind === "board" ? view.sessionId : view.kind === "session" ? focusedSession?.id : undefined,
      board: view.kind === "board" ? view.id : undefined,
      project: view.kind === "project" && inspector ? activeRepo?.projectId : undefined,
      ...(view.kind === "start" ? { start: view.seed ?? true } : {}),
    },
    initial,
    onPlace,
  );

  const keyRef = useRef<(e: KeyboardEvent) => void>(() => undefined);
  const onKey = (e: KeyboardEvent) => {
    if (e.target instanceof Element && e.target.closest("[data-terminal-page]")) return;
    const action = keyAction(e);
    if (!action) return;
    if (document.querySelector("[role=dialog], dialog[open], [role=menu]") && action.kind !== "palette") return;
    if (action.kind === "new-start") {
      const target = e.target;
      const inEditable =
        target instanceof HTMLInputElement
        || target instanceof HTMLTextAreaElement
        || target instanceof HTMLSelectElement
        || (target instanceof HTMLElement && target.isContentEditable);
      if (inEditable) return;
      e.preventDefault();
      openStart({ projectId: activeRepo?.projectId ?? activeRepo?.key });
      return;
    }
    e.preventDefault();
    switch (action.kind) {
      case "fire-keeper":
        if (view.kind === "fire-keeper") {
          const back = lastTarget ?? (repos[0] ? { kind: "project" as const, key: repos[0].key } : undefined);
          if (back?.kind === "project") goProject(back.key, back.smithId);
          else if (back?.kind === "session") openSession(back.id);
        } else {
          setView({ kind: "fire-keeper" });
        }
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
        const at = activeRepo ? repos.indexOf(activeRepo) : -1;
        const next = repos[(at + action.by + repos.length) % repos.length];
        if (next) goProject(next.key);
        return;
      }
      case "next-ask": {
        const candidates: Session[] = [
          ...repos.flatMap((r) => [
            ...(r.smiths && r.smiths.length > 0 ? r.smiths : r.smith ? [r.smith] : []),
            ...r.leaders.filter((l) => isLiveOrUserTroubled(hub, l)),
          ]),
          ...soloSessions,
        ].filter((s) => asksUser(hub, s));
        if (candidates.length === 0) return;
        const currentId = view.kind === "project" ? activeSmith?.id : view.kind === "session" ? activeSession?.id : undefined;
        const at = currentId ? candidates.findIndex((s) => s.id === currentId) : -1;
        const next = candidates[(at + 1) % candidates.length];
        if (!next) return;
        jumpToQuestion(next.id);
        return;
      }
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
    setPendingOpen(undefined);
    if (next.kind === "project") {
      goProject(next.key, next.smithId);
      return;
    }
    if (next.kind === "session") {
      openSession(next.id);
      return;
    }
    setView(next);
  };

  const canLaunch = canOpenNewSession(hub);

  let main;
  if (view.kind === "fire-keeper") {
    const line = fleetLine(hub);
    const smithRepo = repos.find((r) => r.key === activeRepo?.key && r.smith) ?? repos.find((r) => r.smith);
    const canDispatch = repos.length > 0;
    const elsewhere = {
      detail: `还没有 ${NAMES.superAgent}。派活找各项目的 ${NAMES.keeperWord}，在左边的项目里。`,
      label: smithRepo ? `去 ${NAMES.keeper(smithRepo.project)}` : canDispatch ? "派活" : "",
      go: smithRepo ? () => goProject(smithRepo.key) : canDispatch ? () => setDispatching({}) : undefined,
    };
    const activeSuper = hub.sessions.find((session) => session.role === "super" && isLiveOrUserTroubled(hub, session));
    // The dock wraps the header too, so the terminal buttons sit in it (no extra row under it).
    main = (
      <TerminalDock sessionId={activeSuper?.id}>
        <div className="flex h-full min-h-0 flex-col">
          <header
            className={cn(
              "flex h-11 shrink-0 items-center gap-2 border-b bg-bg pr-2 pl-4 transition-colors duration-fast ease-out",
              fkEdge.edge ? "border-border" : "border-transparent",
            )}
          >
            <FireKeeperAvatar size="xs" />
            <h1 className="shrink-0 text-base font-medium text-text">{NAMES.superAgent}</h1>
            {line ? <span className="min-w-0 flex-1 truncate text-sm text-secondary tabular-nums">· {line}</span> : <span className="flex-1" />}
            <FireKeeperTerminalButtons session={activeSuper} />
          </header>
          <div className="min-h-0 flex-1" onScrollCapture={fkEdge.onScrollCapture}>
            <FireKeeperPage
              terminalInHeader
              newChat={false}
              onDismissNewChat={() => undefined}
              onOpen={openSession}
              onOpenProject={openProjectPage}
              elsewhere={elsewhere}
              initialStartSheet={initial?.startFireKeeperSheet}
              initialSwapSheet={initial?.swapFireKeeperSheet}
              onOpenPlugins={() => {
                setOpenPlugins(true);
                setView({ kind: "settings" });
              }}
              showConnection={false}
            />
          </div>
        </div>
      </TerminalDock>
    );
  } else if (view.kind === "start") {
    main = (
      <StartPage
        layout="desktop"
        seed={view.seed}
        onStarted={openSession}
        onOpenAddProject={canAdd ? () => setAddingProject(true) : undefined}
      />
    );
  } else if (view.kind === "settings") {
    main = (
      <ManagePage
        onBack={() => {
          setOpenPlugins(false);
          if (lastTarget?.kind === "project") goProject(lastTarget.key, lastTarget.smithId);
          else if (lastTarget?.kind === "session") openSession(lastTarget.id);
          else setView({ kind: "fire-keeper" });
        }}
        short={false}
        initialPlugins={initial?.plugins ?? (openPlugins ? true : undefined)}
        initialAddSpace={initial?.addSpaceSheet}
        onOpenBoard={(id) => setView({ kind: "board", id })}
        onStartMachine={(machineId) => openStart({ machineId })}
      />
    );
  } else if (view.kind === "board") {
    const boardSession = view.sessionId ? sessionById(hub, view.sessionId) : undefined;
    main = (
      <div className="flex h-full min-h-0">
        <div className="min-w-0 flex-1">
          <BoardPage
            boardId={view.id}
            layout="wide"
            selectedSessionId={boardSession?.id}
            onOpenSession={(id) => setView({ kind: "board", id: view.id, sessionId: id })}
          />
        </div>
        {boardSession ? (
          <aside aria-label="看板卡片会话" data-board-session-pane="" className="flex min-h-0 w-96 shrink-0 flex-col border-l border-border bg-bg xl:w-120">
            <SessionView
              sessionId={boardSession.id}
              compactControls
              headerActions={
                <IconButton
                  icon={CloseIcon}
                  label="关闭会话窗格"
                  size="sm"
                  variant="ghost"
                  onClick={() => setView({ kind: "board", id: view.id })}
                />
              }
              onOpenSession={openSession}
              onReplaceSession={(id) => setView({ kind: "board", id: view.id, sessionId: id })}
              onOpenProject={openProjectPage}
              defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
              showConnection={false}
            />
          </aside>
        ) : null}
      </div>
    );
  } else if (view.kind === "project" && activeRepo) {
    main = (
      <SmithPane
        key={activeRepo.key}
        repo={activeRepo}
        smithId={view.smithId}
        onSelectSmith={(smithId) => goProject(activeRepo.key, smithId)}
        inspector={inspector}
        onInspector={() => setInspector((v) => !v)}
        onOpen={openSession}
        onReplaceSession={openSession}
        onOpenProject={openProjectPage}
        defaultContextOpen={initial?.contextOpen}
        defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
        composerStopping={initial?.composerStopping}
      />
    );
  } else if (view.kind === "session" && activeSession) {
    main = (
      <SessionPane
        session={activeSession}
        worker={openWorkers[activeSession.id]}
        workerFocused={workerFocused}
        inspector={inspector}
        onInspector={() => setInspector((v) => !v)}
        onWorker={(worker) => {
          setOpenWorkers((prev) => ({ ...prev, [activeSession.id]: worker }));
          setWorkerFocused(Boolean(worker));
          if (worker) setInspector(false);
        }}
        onWorkerFocus={setWorkerFocused}
        onOpen={openSession}
        onReplaceSession={openSession}
        onOpenSmith={openSmithProject}
        onOpenProject={openProjectPage}
        defaultContextOpen={initial?.contextOpen}
        defaultHeadlessMoveOpen={initial?.headlessMoveSheet}
        defaultWorktreeDeleteConfirm={initial?.worktreeDeleteConfirm}
        composerStopping={initial?.composerStopping}
      />
    );
  } else {
    main = <EmptyState title="这个项目或会话不在了" detail="它的会话可能已经结束或被合并。" />;
  }

  const showInspector =
    inspector && ((view.kind === "project" && Boolean(activeRepo)) || (view.kind === "session" && Boolean(focusedSession)));
  const viewFadeKey =
    view.kind === "project"
      ? `project:${activeRepo?.key ?? ""}`
      : view.kind === "board"
        ? `board:${view.id}`
        : view.kind === "session"
          ? `session:${activeSession?.id ?? ""}`
          : view.kind;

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
        <RepoSidebar
          view={view}
          expanded={expanded}
          onToggleProject={(key) => setExpanded((prev) => ({ ...prev, [key]: !prev[key] }))}
          onView={onView}
          onJumpAsk={(item) => jumpToQuestion(item.session.id)}
          onNewSession={canLaunch ? () => openStart({ projectId: activeRepo?.projectId ?? activeRepo?.key }) : undefined}
          onStartProject={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
          onAddProject={canAdd ? () => setAddingProject(true) : undefined}
          onProjectRemoved={handleProjectRemoved}
        />
      </div>
      <main className="flex min-w-0 flex-1 flex-col">
        <ConnectionLine />
        {view.kind !== "settings" ? <PairRequestCards /> : null}
        {view.kind === "project" || view.kind === "session" ? (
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
        {showInspector ? (
          <IInspector
            open={showInspector}
            project={view.kind === "project" ? activeRepo : undefined}
            session={focusedSession}
            onOpen={openSession}
            onOpenWorker={(workerId) => {
              if (activeSession?.role !== "leader") {
                openSession(workerId);
                return;
              }
              setOpenWorkers((prev) => ({ ...prev, [activeSession.id]: workerId }));
              setWorkerFocused(true);
              setInspector(false);
              setWorkerFocused(true);
            }}
            onOpenProject={openProjectPage}
            onProjectRemoved={handleProjectRemoved}
            onOpenBoard={(id) => setView({ kind: "board", id })}
            onDispatch={(project) => setDispatching({ project })}
            onNewSession={canLaunch ? (projectId) => openStart({ projectId }) : undefined}
            onClose={() => setInspector(false)}
            initialProjectTab={initial?.projectTab}
            initialProjectConflictNoteId={initial?.projectConflictNoteId}
            initialProjectSheet={initial?.projectSheet}
          />
        ) : null}
      </div>
      <Palette
        open={palette}
        onOpenChange={setPalette}
        repos={repos}
        soloSessions={soloSessions}
        onRepo={(key) => goProject(key)}
        onProjectPage={(key) => goProject(key, undefined, true)}
        onStart={canLaunch ? (projectId, role) => openStart({ projectId, role }) : undefined}
        onBoard={(id) => setView({ kind: "board", id })}
        onSession={openSession}
        onFireKeeper={() => setView({ kind: "fire-keeper" })}
      />
      <DispatchSheet
        open={dispatching !== null}
        onOpenChange={(next) => {
          if (!next) setDispatching(null);
        }}
        onOpen={openSession}
        project={dispatching?.project}
      />
      {canAdd ? (
        <AddProjectSheet
          open={addingProject}
          onOpenChange={setAddingProject}
          onAdded={openAddedProject}
          onOpenProject={openAddedProject}
        />
      ) : null}
    </div>
  );
}

/**
 * Layout I's Fire Keeper header: 「打开终端」 and 「回到电脑」 beside its name, as
 * on a session pane's header, instead of a row of their own under it. Inside
 * the page's terminal dock; what they report comes up as a toast.
 */
function FireKeeperTerminalButtons({ session }: { session?: Session }) {
  const toast = useToast();
  const terminal = useTerminalActions(session, (tone, text) => (tone === "error" ? toast.error(text) : toast.done(text)));
  return (
    <>
      {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
      {terminal.focus ? <IconButton icon={ComputerIcon} label="回到电脑" size="sm" variant="ghost" disabled={terminal.busy} onClick={terminal.focus} /> : null}
    </>
  );
}
