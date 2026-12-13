import { use, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";

import { homeSessions } from "@/model/boards";
import { ago } from "@/model/format";
import { fireKeeperForList, hiddenFireKeeperForList, type HomeMachine, type HomeModel, type HomeProject, type NeedRow } from "@/model/home";
import { homeModelOf } from "@/model/homeSnapshot";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canRemoveProject } from "@/model/removeProject";
import { hasSessionDraft, lastWords, projectById, sessionById, sessionProjectKey } from "@/model/selectors";
import { failureText } from "@/model/transport";
import { batchInterruptedTitle, hasUserTrouble, interruptedBatchKey, isLiveOrUserTroubled, troubleLineText } from "@/model/trouble";
import type { HubSnapshot, ProjectView, SessionView } from "@/model/types";
import { agentName } from "@/model/words";
import { liveHubPluginApprovals } from "@/net/hubPluginData";
import { SpaceBadge, useActiveSpace, useSpaces } from "@/spaces";
import { useSelectSpace } from "@/spaces/context";
import { SpaceSwitcherInToolbar } from "@/spaces/SpaceSwitcher";
import { useMachineExpansion } from "@/spaces/useMachineExpansion";
import { HearthFilament, StatusMark } from "@/ui/agent";
import { ProjectAvatar, SoloAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { CountBadge } from "@/ui/CountBadge";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AddIcon, AskKeeperIcon, DoneIcon, ExpandIcon, ForwardIcon, MoreIcon, SettingsIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { useAnnounce } from "@/ui/LiveRegion";
import { ContextMenu, Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { StateCounts } from "@/ui/StateCounts";

import { boardEntryTitle } from "../../board/boardState";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "../../project/ProjectDialogs";
import { TroubleText } from "../../session/TroubleNotice";
import { DraftMark } from "../DraftMark";
import { PairRequestCards } from "../PairRequests";
import { soloBranchKey, treeReposOf, type Repo } from "../layoutI/model";
import { ConnectionLine, type OpenSession, type Place } from "../parts";
import { PlatformSettings } from "../platformSettings";
import type { StartRole } from "../start/startPrefs";
import { InlineTaskRing, MachineOnlineMark, NeedMark, ProjectRollupMark } from "./HomeMarks";
import { nameOf } from "./names";
import { SoloRow, type AskControls } from "./rows";
import "./safeArea.css";
import { askSpoken, type BatchInterruptedGroup, type NeedYouItem } from "./useAsks";
import { useScreenScroll } from "./useScreenScroll";
import { useScrollEdgeKey } from "./useScrollEdge";

const SHOW_SOLO_LIMIT = 6;
const QUICK_ALLOW_RECEIPT_MS = 900;

/** Stable key for a NeedRow across the Home list and DecisionSheet. */
export function needRowKey(row: Pick<NeedRow, "targetSessionId" | "interactionId" | "kind">): string {
  return row.interactionId ? `ix:${row.interactionId}` : `${row.targetSessionId}:${row.kind}`;
}

/** No sessions anywhere except the Fire Keeper. */
export function nothingAtAll(hub: HubSnapshot): boolean {
  return hub.sessions.every((s) => s.role === "super" || s.role === "worker" || !isLiveOrUserTroubled(hub, s));
}

/** Empty hub prompt (ui-guidelines 5.1, design-system 2.3: secondary actions when the FAB carries the one primary). */
export function NoSessionsH({ onDispatch, onAddProject }: { onDispatch: () => void; onAddProject?: () => void }) {
  return (
    <EmptyState
      icon={AskKeeperIcon}
      title="还没有会话"
      detail="派活给一个 Keeper，它会拆成任务、开会话。"
      action={
        <div className="flex flex-wrap items-center justify-center gap-2">
          <Button variant="primary" onClick={onDispatch}>
            派活
          </Button>
          {onAddProject ? (
            <Button variant="secondary" aria-label="添加项目" onClick={onAddProject}>
              添加项目
            </Button>
          ) : null}
        </div>
      }
    />
  );
}

type NeedDisplayEntry =
  | { kind: "row"; row: NeedRow; key: string }
  | { kind: "batch"; group: BatchInterruptedGroup; firstKey: string };

const bySessionStart = (a: SessionView, b: SessionView) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/** Human-readable title for a 需要你 row; never exposes raw `machine/env/id` keys. */
export function needRowTitle(hub: HubSnapshot, row: NeedRow, item: NeedYouItem | undefined): string {
  if (row.kind === "board") {
    const board = hub.boards.find((b) => b.id === row.targetSessionId);
    const env = hub.envs.find((e) => `${e.machineId}/${e.envId}` === row.targetSessionId);
    return board?.name?.trim() || env?.name?.trim() || "看板";
  }
  const fromItem = item?.title?.trim();
  if (fromItem) return fromItem;
  const session = item?.session ?? sessionById(hub, row.targetSessionId);
  if (session) {
    const pKey = sessionProjectKey(hub, session);
    const pName = (pKey ? projectById(hub, pKey)?.name : undefined) ?? session.project?.trim();
    const aName = session.agent ? agentName(session.agent) : "";
    const combined = [pName, aName].filter(Boolean).join(" · ");
    if (combined) return combined;
  }
  return "会话";
}

function buildNeedItem(hub: HubSnapshot, row: NeedRow): NeedYouItem | undefined {
  if (row.kind === "board") return undefined;
  const session = sessionById(hub, row.targetSessionId);
  if (!session) return undefined;
  const worker = row.worker ? sessionById(hub, row.worker.id) : undefined;
  const projectKey = sessionProjectKey(hub, session);
  const hasProject = Boolean(projectKey && projectById(hub, projectKey));
  const projectName = (projectKey ? projectById(hub, projectKey)?.name : undefined) ?? session.project;
  const trouble = hasUserTrouble(hub, session) ? session.trouble : undefined;
  const where =
    session.role === "super"
      ? ""
      : session.role === "worker"
        ? projectName
          ? `${projectName} · Worker`
          : "Worker"
        : session.role === "solo" || (hub.hub.caps.ledger && !hasProject)
          ? "其他会话"
          : projectName || "其他会话";
  const question = trouble
    ? troubleLineText(trouble, hub.now)
    : row.subtitle || session.brief?.ask || session.brief?.now || "待回答";
  return {
    session,
    worker,
    title: nameOf(session),
    where,
    question,
    ...(trouble ? { trouble } : {}),
  };
}

function groupBatchInterrupted(hub: HubSnapshot, rows: readonly NeedRow[]): { entries: NeedDisplayEntry[]; overflowCount: number } {
  if (!hub.hub.caps.trouble) {
    return {
      entries: rows.slice(0, 3).map((row) => ({ kind: "row", row, key: needRowKey(row) })),
      overflowCount: Math.max(0, rows.length - 3),
    };
  }
  const batchKeyOf = (row: NeedRow): string | undefined => {
    const session = sessionById(hub, row.targetSessionId);
    return interruptedBatchKey(session?.trouble);
  };
  const membersByBatch = new Map<string, NeedYouItem[]>();
  const firstKeyByBatch = new Map<string, string>();
  for (const row of rows) {
    const key = batchKeyOf(row);
    if (!key) continue;
    const item = buildNeedItem(hub, row);
    if (!item) continue;
    if (!firstKeyByBatch.has(key)) firstKeyByBatch.set(key, needRowKey(row));
    membersByBatch.set(key, [...(membersByBatch.get(key) ?? []), item]);
  }
  const emitted = new Set<string>();
  const allEntries: NeedDisplayEntry[] = [];
  for (const row of rows) {
    const key = batchKeyOf(row);
    const members = key ? membersByBatch.get(key) : undefined;
    if (!key || !members || members.length <= 1) {
      allEntries.push({ kind: "row", row, key: needRowKey(row) });
      continue;
    }
    if (emitted.has(key)) continue;
    emitted.add(key);
    allEntries.push({
      kind: "batch",
      group: { key, count: members.length, items: members },
      firstKey: firstKeyByBatch.get(key) ?? needRowKey(row),
    });
  }
  return {
    entries: allEntries.slice(0, 3),
    overflowCount: Math.max(0, allEntries.length - 3),
  };
}

function projectLiveSubtitle(hub: HubSnapshot, repo: Repo | undefined, proj: HomeProject): string {
  if (repo) {
    const activeLeader = repo.leaders.find((l) => !l.ended && (l.attention === "waiting" || l.attention === "working"));
    if (activeLeader) {
      const step = activeLeader.activity || activeLeader.brief?.now;
      return step ? `${nameOf(activeLeader)} · ${step}` : nameOf(activeLeader);
    }
    const liveKeeper = repo.smith ?? repo.smiths?.[0];
    if (liveKeeper) {
      const line = liveKeeper.brief?.now || lastWords(hub, liveKeeper.id);
      if (line) return line;
      if (liveKeeper.attention === "working") return `${NAMES.keeperWord} 工作中`;
    }
  }
  if (proj.runningLeaders > 0) return `${proj.runningLeaders} 个任务工作中`;
  return `${NAMES.keeperWord} 空闲`;
}

function fireKeeperSummaryText(
  hub: HubSnapshot,
  fk: { sessionId?: string; working: number; waiting: number },
  runningFk: SessionView | undefined,
  hiddenFk: SessionView | undefined,
): string {
  if (!runningFk && hiddenFk) return "在电脑上运行，认不出窗格";
  const parts: string[] = [];
  if (fk.working > 0) parts.push(`${fk.working} 个工作中`);
  if (fk.waiting > 0) parts.push(`${fk.waiting} 个待处理`);
  if (parts.length > 0) return parts.join("、");
  if (!runningFk && hub.hub.caps.ledger && hub.hub.role === "owner") {
    return "还没有开启，点这里开启";
  }
  const fkLast = runningFk ? lastWords(hub, runningFk.id) || runningFk.brief?.now : undefined;
  return fkLast || "全部项目空闲 · 随时可派活";
}

function machineCountsText(machine: HomeMachine): string {
  if (!machine.online) {
    return machine.projects.length > 0 ? `离线 · ${machine.projects.length} 项目` : "离线";
  }
  const parts = [`${machine.projects.length} 项目`];
  if (machine.working > 0) parts.push(`${machine.working} 个工作中`);
  if (machine.waiting > 0) parts.push(`${machine.waiting} 个待处理`);
  return parts.join(" · ");
}

/**
 * Phone & Fold home list (design-system 7.1, driven by buildHomeModel):
 * 1. Toolbar: space switcher (plain title when single space) + one-word status when offline, one settings icon.
 * 2. At most one banner (disconnected > pair request > hub plugin approval > platform notice).
 * 3. 需要你: hidden when empty, max 3 visible rows + 「还有 N 项」, quick allow only where model.canAllowOnce allows.
 * 4. Fire Keeper row: avatar, live summary, signature hearth filament while agents work.
 * 5. Machine sections in model order: disclosure + online mark + name (500) + counts + trailing ⋯ for machine details,
 *    card of project rows (with rollup mark + task ring) and 「独行 N」.
 * 6. Bottom-right single solid 「派活」 button.
 */
export function RootList({
  asks,
  model: externalModel,
  focus,
  variant = "phone",
  selectedFireKeeper = false,
  selectedSessionId,
  selectedProjectKey,
  selectedBoardId,
  onOpenFireKeeper,
  onJumpAsk,
  onOpenDecision,
  onOpenProject,
  onProjectRemoved,
  onOpenSession,
  onOpenSolo,
  onOpenBoard,
  onOpenMachine,
  onDispatch,
  onStartProject,
  onAddProject,
  onManage,
  onOpenPlugins,
}: {
  asks: AskControls;
  /** Optional precomputed HomeModel shared with sibling sheets (e.g. DecisionSheet) to avoid computing twice per hub tick. */
  model?: HomeModel;
  focus?: Place["rootFocus"];
  variant?: "phone" | "fold";
  selectedFireKeeper?: boolean;
  selectedSessionId?: string;
  selectedProjectKey?: string;
  selectedBoardId?: string;
  onOpenFireKeeper: () => void;
  onJumpAsk: (item: NeedYouItem) => void;
  onOpenDecision?: (initialKey?: string) => void;
  onOpenProject: (repo: Repo) => void;
  onProjectRemoved?: (projectId: string) => void;
  onOpenSession: OpenSession;
  onOpenSolo: () => void;
  onOpenBoard?: (boardId: string) => void;
  onOpenMachine?: (machineName: string) => void;
  onDispatch: () => void;
  onStartProject?: (projectId: string, role: StartRole) => void;
  onAddProject?: () => void;
  onManage: () => void;
  onOpenPlugins: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const announce = useAnnounce();
  const platform = use(PlatformSettings);
  const inDesktopToolbar = use(SpaceSwitcherInToolbar);
  const local = useLocalMachine();
  const localMachine = local?.machineId;
  const activeSpace = useActiveSpace();
  const spaces = useSpaces();
  const selectSpace = useSelectSpace();
  const multiSpace = Boolean(spaces && spaces.visible.length > 1);
  const rootTitle = multiSpace && activeSpace ? activeSpace.name : "Bonfire";

  const { edge, onScrollCapture } = useScrollEdgeKey(`root:${activeSpace?.id ?? "default"}`);
  const { scroller, onScroll } = useScreenScroll("root");
  const needsYouHeading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    if (focus === "top") scroller.current?.scrollTo({ top: 0 });
    if (focus === "needs-you") {
      needsYouHeading.current?.scrollIntoView({ block: "start" });
      needsYouHeading.current?.focus({ preventScroll: true });
    }
  }, [focus, scroller]);

  const computedModel = useMemo(
    () => (externalModel ? null : homeModelOf(hub, { localMachineId: localMachine })),
    [externalModel, hub, localMachine],
  );
  const model = externalModel ?? computedModel!;
  const allNeeds = useMemo(
    () => [...model.needYou.visible, ...model.needYou.overflow],
    [model.needYou.visible, model.needYou.overflow],
  );
  const { entries: needEntries, overflowCount } = useMemo(
    () => groupBatchInterrupted(hub, allNeeds),
    [hub, allNeeds],
  );
  const totalNeeds = allNeeds.length;

  const runningFk = (model.fireKeeper.sessionId ? sessionById(hub, model.fireKeeper.sessionId) : undefined) ?? fireKeeperForList(hub);
  const hiddenFk = runningFk ? undefined : hiddenFireKeeperForList(hub);
  const repos = useMemo(() => treeReposOf(hub, localMachine), [hub, localMachine]);
  const machineExpansion = useMachineExpansion(local?.spaceId ?? activeSpace?.id);

  const [menuTarget, setMenuTarget] = useState<{ project: ProjectView; sheet: Exclude<ProjectActionSheet, null> } | null>(null);
  const activeMenuProject = menuTarget ? projectById(hub, menuTarget.project.id) : undefined;

  // Quick-allow state per NeedRow key: busy -> done receipt -> cleared.
  const [allowState, setAllowState] = useState<Record<string, "busy" | "done">>({});
  const [allowError, setAllowError] = useState<string | null>(null);
  const allowTimers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = allowTimers.current;
    return () => pending.forEach(clearTimeout);
  }, []);

  const handleQuickAllow = (row: NeedRow) => {
    if (!row.canAllowOnce || !row.interactionId) return;
    const key = needRowKey(row);
    if (allowState[key]) return;
    setAllowError(null);
    setAllowState((prev) => ({ ...prev, [key]: "busy" }));
    const targetSessionId = row.interactionSessionId ?? row.targetSessionId;
    void transport.respond(targetSessionId, row.interactionId, { kind: "permission", allow: true, scope: "once" }).then(
      () => {
        setAllowState((prev) => ({ ...prev, [key]: "done" }));
        announce("已允许这一次");
        const timer = setTimeout(() => {
          allowTimers.current.delete(timer);
          setAllowState((prev) => {
            if (!(key in prev)) return prev;
            const next = { ...prev };
            delete next[key];
            return next;
          });
        }, QUICK_ALLOW_RECEIPT_MS);
        allowTimers.current.add(timer);
      },
      (cause: unknown) => {
        setAllowState((prev) => {
          const next = { ...prev };
          delete next[key];
          return next;
        });
        setAllowError(failureText("没允许成", cause));
      },
    );
  };

  // Enforce max 1 banner (design-system 2.3, 7.1): disconnected > pair request > hub plugin approval > platform notice.
  const hasPendingPairRequest = Boolean(
    hub.hub.connected
      && hub.hub.role === "owner"
      && hub.hub.caps.pairRequests
      && hub.pairRequests?.some((req) => req.expiresAtMs > hub.now),
  );
  const hasPluginApproval = liveHubPluginApprovals(hub.pluginApprovals, hub.now).length > 0;
  const banner = !hub.hub.connected ? (
    <div className="-mx-3">
      <ConnectionLine />
    </div>
  ) : hasPendingPairRequest ? (
    <PairRequestCards />
  ) : hasPluginApproval ? (
    <HubPluginApprovalNotice onOpen={onOpenPlugins} padded={false} />
  ) : platform?.rootNotice ? (
    platform.rootNotice
  ) : null;

  const soloForMachine = (machine: HomeMachine): SessionView[] =>
    (machine.soloSessionIds ?? [])
      .map((id) => sessionById(hub, id))
      .filter((s): s is SessionView => Boolean(s))
      .sort(bySessionStart);

  const fkSummary = fireKeeperSummaryText(hub, model.fireKeeper, runningFk, hiddenFk);
  const fkFilament = runningFk?.attention === "waiting" ? "needs" : !hiddenFk && model.fireKeeper.working > 0 ? "working" : "idle";
  const hasAnyProjects = model.machines.some((m) => m.projects.length > 0);
  const hasAnySolo = model.machines.some((m) => m.soloCount > 0);
  const showEmptyHub = !hasAnyProjects && !hasAnySolo && totalNeeds === 0 && !runningFk;
  const navCompact = variant === "fold";

  const waitingByProjectMachine = useMemo(() => {
    const counts = new Map<string, number>();
    for (const row of allNeeds) {
      if (row.kind === "error" || row.kind === "board") continue;
      const s = sessionById(hub, row.targetSessionId);
      if (!s) continue;
      const pid = sessionProjectKey(hub, s) || (!hub.hub.caps.ledger ? s.project.trim() : "");
      const mid = s.machineId ?? hub.machines.find((m) => m.name === s.machine)?.id ?? s.machine;
      if (!pid || !mid) continue;
      const k = `${mid}::${pid}`;
      counts.set(k, (counts.get(k) ?? 0) + 1);
    }
    return counts;
  }, [allNeeds, hub]);

  const workingByProjectMachine = useMemo(() => {
    const set = new Set<string>();
    for (const s of homeSessions(hub)) {
      if (s.ended || s.role === "super") continue;
      if (s.attention !== "working" && (s.workers?.working ?? 0) <= 0) continue;
      const pid = sessionProjectKey(hub, s) || (!hub.hub.caps.ledger ? s.project.trim() : "");
      const mid = s.machineId ?? hub.machines.find((m) => m.name === s.machine)?.id ?? s.machine;
      if (pid && mid) set.add(`${mid}::${pid}`);
    }
    return set;
  }, [hub]);

  const findRepoForProject = (machine: HomeMachine, proj: HomeProject): Repo => {
    const byIdAndMachine = repos.find(
      (r) =>
        (r.projectId === proj.id || r.key === proj.id)
        && (r.machine.includes(machine.name) || r.smith?.machine === machine.name || r.smith?.machineId === machine.id),
    );
    if (byIdAndMachine) return byIdAndMachine;
    const byId = repos.find((r) => r.projectId === proj.id || r.key === proj.id);
    if (byId) return byId;
    const canonical = projectById(hub, proj.id);
    return {
      key: proj.id,
      project: canonical?.name ?? proj.name,
      base: canonical?.name ?? proj.name,
      projectId: canonical?.id ?? proj.id,
      machine: machine.name,
      leaders: [],
      solo: [],
    };
  };

  const renderProjectRow = (machine: HomeMachine, proj: HomeProject) => {
    const repo = findRepoForProject(machine, proj);
    const liveKeeper = (proj.keeperSessionId ? sessionById(hub, proj.keeperSessionId) : undefined) ?? repo.smith ?? repo.smiths?.[0];
    const hasDraft = Boolean(liveKeeper && hasSessionDraft(liveKeeper));
    const repoAvatar = projectById(hub, proj.id)?.repoAvatar ?? liveKeeper?.repoAvatar ?? repo.lastSmith?.repoAvatar;
    const subtitle = projectLiveSubtitle(hub, repo, proj);
    const projWaiting = waitingByProjectMachine.get(`${machine.id}::${proj.id}`) ?? 0;
    const isWorking =
      proj.mark === "working"
      || proj.keeperState === "working"
      || workingByProjectMachine.has(`${machine.id}::${proj.id}`);
    const hasMeta = hasDraft || proj.mark !== "none" || Boolean(proj.progress);
    const rowMeta = hasMeta ? (
      <>
        {hasDraft ? <DraftMark /> : null}
        <ProjectRollupMark mark={proj.mark} waitingCount={projWaiting} />
        {proj.progress ? (
          <InlineTaskRing done={proj.progress.done} total={proj.progress.total} active={isWorking} />
        ) : null}
      </>
    ) : undefined;
    const spokenParts = [
      proj.name,
      subtitle,
      proj.mark === "error"
        ? (projWaiting > 0 ? `出错，${askSpoken(projWaiting)}` : "出错")
        : projWaiting > 0
          ? askSpoken(projWaiting)
          : "",
      proj.progress ? `进度 ${proj.progress.done}/${proj.progress.total}` : "",
      hasDraft ? "草稿" : "",
    ].filter(Boolean);
    const canonical = hub.hub.caps.ledger ? projectById(hub, proj.id) : undefined;
    const rowEl = (
      <li key={`${machine.id}:${proj.id}`} data-repo={repo.key}>
        <ListRow
          look="bleed"
          size="md"
          muted={!machine.online}
          avatar={<ProjectAvatar project={proj.name} projectId={proj.id} repoAvatar={repoAvatar} size="md" />}
          title={proj.name}
          subtitle={subtitle}
          meta={rowMeta}
          chevron
          selected={selectedProjectKey === repo.key}
          label={spokenParts.join("，")}
          onOpen={() => onOpenProject(repo)}
        />
      </li>
    );
    return canonical ? (
      <ContextMenu key={`${machine.id}:${proj.id}`} trigger={rowEl}>
        <ProjectMenuItems
          project={canonical}
          onStart={onStartProject ? (role) => onStartProject(canonical.id, role) : undefined}
          onRename={() => setMenuTarget({ project: canonical, sheet: "rename" })}
          onRemove={() => setMenuTarget({ project: canonical, sheet: "remove" })}
        />
      </ContextMenu>
    ) : rowEl;
  };

  const renderSoloRow = (machine: HomeMachine, machineSolo: SessionView[]) => {
    if (machine.soloCount <= 0) return null;
    const hasNativeEnv = hub.envs.some((e) => e.machineId === machine.id && e.envId === "native");
    const branchScopeKey = hasNativeEnv ? `${machine.id}/native` : machine.id;
    const key = soloBranchKey(branchScopeKey);
    const holdsSelected = machineSolo.some((s) => s.id === selectedSessionId);
    const open = machineExpansion.isExpanded(key, holdsSelected);
    const shownSolo = machineSolo.length > SHOW_SOLO_LIMIT ? machineSolo.slice(0, SHOW_SOLO_LIMIT - 1) : machineSolo;
    return (
      <li key="solo" data-solo-branch={branchScopeKey}>
        <ListRow
          look="bleed"
          size="md"
          muted={!machine.online}
          avatar={<SoloAvatar size="md" />}
          title={`其他会话 ${machine.soloCount}`}
          chevron
          expanded={open}
          label={`其他会话，${machine.soloCount} 个会话`}
          onOpen={() => machineExpansion.toggle(key, holdsSelected)}
        />
        {open && machineSolo.length > 0 ? (
          <ul aria-label={`${machine.name} 的其他会话`} className="flex flex-col gap-0.5 border-t border-border bg-surface-sunken py-1">
            {shownSolo.map((s) => (
              <li key={s.id}>
                <SoloRow
                  session={s}
                  asks={asks}
                  look="inset"
                  inset
                  muted={!machine.online}
                  selected={selectedSessionId === s.id}
                  onOpen={onOpenSession}
                />
              </li>
            ))}
            {machineSolo.length > SHOW_SOLO_LIMIT ? (
              <li>
                <ListRow
                  look="inset"
                  inset
                  muted={!machine.online}
                  title={`全部 ${machineSolo.length} 个其他会话`}
                  chevron
                  label={`查看全部 ${machineSolo.length} 个其他会话`}
                  onOpen={onOpenSolo}
                />
              </li>
            ) : null}
          </ul>
        ) : null}
      </li>
    );
  };

  const renderMachineSection = (machine: HomeMachine) => {
    const isLocal = Boolean(localMachine && machine.id === localMachine);
    const machineLabel = isLocal ? `本机 · ${machine.name}` : machine.name;
    const hasNativeEnv = hub.envs.some((e) => e.machineId === machine.id && e.envId === "native");
    const scopeKey = hasNativeEnv ? `${machine.id}/native` : machine.id;
    const machineSolo = soloForMachine(machine);
    const holdsSelected =
      machine.projects.some((p) => findRepoForProject(machine, p).key === selectedProjectKey)
      || machineSolo.some((s) => s.id === selectedSessionId);
    const defaultExpanded = machine.expandedByDefault || holdsSelected;
    const expanded = machineExpansion.isExpanded(machine.id, defaultExpanded);
    const hasRows = machine.projects.length > 0 || machine.soloCount > 0;
    const counts = machineCountsText(machine);
    return (
      <section
        key={machine.id}
        aria-label={machineLabel}
        data-machine-group={scopeKey}
        data-machine-offline={machine.online ? undefined : ""}
        className="flex flex-col gap-1.5"
      >
        <div className="flex items-center gap-1 px-1">
          <button
            type="button"
            data-machine-toggle={scopeKey}
            aria-expanded={expanded}
            aria-label={`${machineLabel}，${counts}，${expanded ? "收起" : "展开"}`}
            onClick={() => machineExpansion.toggle(machine.id, defaultExpanded)}
            className={cn(
              "flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-1 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
              machine.online ? "text-text" : "text-tertiary",
            )}
          >
            <span
              aria-hidden
              className={cn("inline-flex size-4 shrink-0 items-center justify-center transition-transform duration-fast ease-out", expanded && "rotate-90")}
            >
              <ForwardIcon className="size-3.5 text-tertiary" />
            </span>
            <MachineOnlineMark online={machine.online} />
            <span className="min-w-0 truncate text-sm font-medium">{machineLabel}</span>
            <span className="shrink-0 text-xs text-tertiary tabular-nums">{machine.online ? `${machine.projects.length} 项目` : counts}</span>
                {machine.online && (machine.waiting > 0 || machine.working > 0) ? (
                  <StateCounts waiting={machine.waiting} working={machine.working} fresh={0} />
                ) : null}
          </button>
          {onOpenMachine ? (
            <IconButton
              icon={MoreIcon}
              size="sm"
              variant="ghost"
              label={`${machine.name} 详情`}
              onClick={() => onOpenMachine(machine.name)}
            />
          ) : null}
        </div>
        {expanded && hasRows ? (
          <Card padding="none">
            <ul aria-label={`${machine.name} 的项目`} className="flex flex-col divide-y divide-border">
              {machine.projects.map((proj) => renderProjectRow(machine, proj))}
              {renderSoloRow(machine, machineSolo)}
            </ul>
          </Card>
        ) : null}
      </section>
    );
  };

  const waitingOtherSpace = multiSpace && spaces ? spaces.visible.find((s) => s.id !== spaces.active.id && s.hasWaiting) : undefined;
  const showToolbarSpaceMenu = Boolean(multiSpace && spaces && !inDesktopToolbar);

  return (
    <div data-root-list="" className="relative flex h-full min-h-0 flex-col bg-tray">
      <header
        data-safe-top=""
        className={cn(
          "shrink-0 border-b bg-tray transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className="flex min-h-12 items-center gap-2 px-4 py-1">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            {showToolbarSpaceMenu && spaces ? (
              <h1 className="flex min-w-0 max-w-full items-center text-xl font-medium text-text">
                <Menu
                  align="start"
                  trigger={
                    <button
                      type="button"
                      data-space-switcher=""
                      data-active-space={spaces.active.id}
                      aria-label={`切换空间，当前是 ${spaces.active.name}${waitingOtherSpace ? "，其他空间有待回答" : ""}`}
                      className="press inline-flex min-h-ctl-sm min-w-0 max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
                    >
                      <span className="min-w-0 truncate">{spaces.active.name}</span>
                      {waitingOtherSpace ? (
                        <span
                          aria-hidden
                          data-space-dot={waitingOtherSpace.id}
                          className="size-2 shrink-0 rounded-full border-2 border-waiting"
                        />
                      ) : null}
                      <ExpandIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                    </button>
                  }
                >
                  {spaces.visible.map((space) => {
                    const isActive = space.id === spaces.active.id;
                    return (
                      <MenuItem
                        key={space.id}
                        onSelect={() => {
                          if (!isActive) selectSpace?.(space.id);
                        }}
                      >
                        <span
                          data-space-switch={isActive ? undefined : space.id}
                          className="flex min-w-0 flex-1 items-center gap-2"
                        >
                          <SpaceBadge icon={space.icon} color={space.color} size="xs" muted={!isActive} />
                          <span className="min-w-0 flex-1 truncate">{space.name}</span>
                          {!isActive && space.hasWaiting ? (
                            <span aria-hidden data-space-dot={space.id} className="size-2 shrink-0 rounded-full border-2 border-waiting" />
                          ) : null}
                          {isActive ? <DoneIcon aria-hidden className="size-3.5 shrink-0 text-ink" /> : null}
                        </span>
                      </MenuItem>
                    );
                  })}
                </Menu>
              </h1>
            ) : (
              <h1 className="min-w-0 truncate text-xl font-medium text-text">{rootTitle}</h1>
            )}
            {!hub.hub.connected ? (
              <span data-hub-status="offline" className="shrink-0 text-xs font-medium text-waiting-text">
                重连中
              </span>
            ) : null}
          </div>
          <div className="flex shrink-0 items-center">
            <IconButton icon={SettingsIcon} size="sm" variant="ghost" label="管理" onClick={onManage} />
          </div>
        </div>
      </header>

      <div
        ref={scroller}
        onScroll={onScroll}
        onScrollCapture={onScrollCapture}
        data-root-scroller=""
        data-safe-bottom-fab={!showEmptyHub ? "" : undefined}
        className={cn("min-h-0 flex-1 overflow-y-auto px-4 pt-1", showEmptyHub && "pb-8")}
      >
        <div className={cn("mx-auto flex flex-col gap-4", !navCompact && "max-w-chat")}>
          {banner}

          {totalNeeds > 0 || focus === "needs-you" ? (
            <section aria-label="待处理" className="flex flex-col gap-1.5">
              <div className="flex items-center gap-2 px-1">
                <h2
                  ref={needsYouHeading}
                  tabIndex={focus === "needs-you" ? -1 : undefined}
                  className="text-xs font-medium text-text"
                >
                  待处理
                </h2>
                <CountBadge count={totalNeeds} label={`${totalNeeds} 项待处理`} />
              </div>
              {totalNeeds === 0 ? (
                <p className="px-1 text-sm text-secondary">没有待处理事项</p>
              ) : (
                <Card padding="none">
                  <ul aria-label="待处理列表" className="flex flex-col divide-y divide-border">
                    {needEntries.map((entry) => {
                      if (entry.kind === "batch") {
                        const batchTitle = batchInterruptedTitle(entry.group.count);
                        const memberNames = entry.group.items.map((member) => member.title).join("、");
                        const firstMember = entry.group.items[0];
                        const openBatchDecision = () => {
                          if (onOpenDecision) onOpenDecision(entry.firstKey);
                          else if (firstMember) onJumpAsk(firstMember);
                        };
                        const batchActive = entry.group.items.some((member) => member.session.id === selectedSessionId);
                        return (
                          <li key={entry.group.key} data-row={entry.group.key} data-batch-interrupted={entry.group.key}>
                            <ListRow
                              look="bleed"
                              size="md"
                              leadingSlot="mark"
                              leading={<NeedMark kind="error" />}
                              title={batchTitle}
                              subtitle={memberNames}
                              trailing={
                                <Button
                                  variant="secondary"
                                  size="sm"
                                  aria-label={`处理 ${batchTitle}`}
                                  onClick={openBatchDecision}
                                >
                                  处理
                                </Button>
                              }
                              selected={batchActive}
                              label={`${batchTitle}，${memberNames}`}
                              onOpen={openBatchDecision}
                            />
                          </li>
                        );
                      }
                      const { row, key } = entry;
                      if (row.kind === "board") {
                        const board = hub.boards.find((b) => b.id === row.targetSessionId);
                        const title = board ? boardEntryTitle(board) : `${needRowTitle(hub, row, undefined)}：${row.subtitle ?? "待批准"}`;
                        const machineName = board
                          ? (hub.machines.find((m) => m.id === board.machineId)?.name
                            ?? hub.envs.find((e) => e.machineId === board.machineId && e.envId === board.envId)?.machineName)
                          : undefined;
                        const subText = machineName ? `${machineName} · 看板` : "看板";
                        const active = selectedBoardId === row.targetSessionId;
                        return (
                          <li key={key} data-row={row.targetSessionId} data-need-you-board={row.targetSessionId}>
                            <ListRow
                              look="bleed"
                              size="md"
                              leadingSlot="mark"
                              leading={<NeedMark kind="board" />}
                              title={title}
                              subtitle={subText}
                              chevron
                              selected={active}
                              label={`${title}，${subText}，打开看板`}
                              onOpen={() => onOpenBoard?.(row.targetSessionId)}
                            />
                          </li>
                        );
                      }
                      const item = buildNeedItem(hub, row);
                      const session = item?.session;
                      const title = needRowTitle(hub, row, item);
                      const where = item?.where ?? "";
                      const interruptedTrouble = session?.trouble?.kind === "interrupted" ? session.trouble : undefined;
                      const subText = interruptedTrouble
                        ? troubleLineText(interruptedTrouble, hub.now)
                        : row.worker && row.kind === "error"
                          ? `${row.worker.title} 出错 · ${row.subtitle ?? "需要处理"}`
                          : where && item?.question
                            ? `${where} · ${item.question}`
                            : item?.question ?? row.subtitle ?? "待回答";
                      const subNode = interruptedTrouble ? <TroubleText trouble={interruptedTrouble} /> : subText;
                      const active = selectedSessionId === row.targetSessionId;
                      const hasDraft = Boolean(session && hasSessionDraft(session));
                      const quickState = allowState[key];
                      const openDecisionForRow = () => {
                        if (onOpenDecision) onOpenDecision(key);
                        else if (item) onJumpAsk(item);
                      };
                      const actionLabel = row.kind === "worktree" || row.kind === "error" ? "处理" : "回答";
                      const trailing = row.kind !== "destructive" && row.canAllowOnce && row.interactionId ? (
                        <Button
                          variant="outline"
                          size="sm"
                          busy={quickState === "busy"}
                          done={quickState === "done" ? "已允许" : undefined}
                          aria-label={`允许这一次，${title}`}
                          onClick={() => handleQuickAllow(row)}
                        >
                          允许这一次
                        </Button>
                      ) : (
                        <Button
                          variant="secondary"
                          size="sm"
                          aria-label={`${actionLabel} ${title}`}
                          onClick={openDecisionForRow}
                        >
                          {actionLabel}
                        </Button>
                      );
                      return (
                        <li key={key} data-row={row.targetSessionId} data-need-you={row.targetSessionId}>
                          <ListRow
                            look="bleed"
                            size="md"
                            leadingSlot="mark"
                            leading={<NeedMark kind={row.kind} />}
                            title={title}
                            subtitle={subNode}
                            meta={hasDraft ? <DraftMark /> : undefined}
                            trailing={trailing}
                            chevron={!trailing}
                            selected={active}
                            label={`${title}，${subText}${hasDraft ? "，草稿" : ""}`}
                            onOpen={() => {
                              if (item) onJumpAsk(item);
                              else onOpenSession(row.targetSessionId);
                            }}
                          />
                        </li>
                      );
                    })}
                    {overflowCount > 0 ? (
                      <li key="overflow" data-need-you-overflow={overflowCount}>
                        <ListRow
                          look="bleed"
                          size="md"
                          leadingSlot="mark"
                          title={`还有 ${overflowCount} 项`}
                          chevron
                          label={`还有 ${overflowCount} 项，打开决定面板`}
                          onOpen={() => onOpenDecision?.()}
                        />
                      </li>
                    ) : null}
                  </ul>
                </Card>
              )}
              {allowError ? (
                <Notice tone="error" onDismiss={() => setAllowError(null)}>
                  {allowError}
                </Notice>
              ) : null}
            </section>
          ) : null}

          <section aria-label={NAMES.superAgent} data-row={runningFk?.id ?? "fire-keeper"}>
            <Card padding="none">
              <HearthFilament state={fkFilament} />
              <ListRow
                look="bleed"
                size="lg"
                avatar={<FireKeeperAvatar size="md" />}
                title={NAMES.superAgent}
                subtitle={(!runningFk && hiddenFk) || !(model.fireKeeper.waiting || model.fireKeeper.working)
              ? <span className="tabular-nums">{fkSummary}</span>
              : <StateCounts waiting={model.fireKeeper.waiting} working={model.fireKeeper.working} fresh={0} />}
                meta={
                  runningFk && hasSessionDraft(runningFk) ? (
                    <DraftMark />
                  ) : !hiddenFk && model.fireKeeper.working > 0 ? (
                    <StatusMark state="working" slot={false} />
                  ) : undefined
                }
                time={model.fireKeeper.working === 0 && runningFk ? ago(runningFk.updatedAt, hub.now) : undefined}
                chevron={variant === "phone"}
                selected={selectedFireKeeper}
                label={`${NAMES.superAgent}，${fkSummary}${runningFk && hasSessionDraft(runningFk) ? "，草稿" : ""}`}
                onOpen={onOpenFireKeeper}
              />
            </Card>
          </section>

          {showEmptyHub ? (
            <NoSessionsH onDispatch={onDispatch} onAddProject={onAddProject} />
          ) : model.machines.length > 0 ? (
            <section aria-label="项目" className="flex flex-col gap-3">
              {model.machines.map(renderMachineSection)}
              {!hasAnyProjects && onAddProject ? (
                <div className="flex flex-col items-start gap-2 px-1">
                  <p className="text-sm text-secondary">还没有项目</p>
                  <Button variant="secondary" size="sm" aria-label="添加项目" onClick={onAddProject}>
                    添加项目
                  </Button>
                </div>
              ) : null}
            </section>
          ) : (
            <section aria-label="项目" className="flex flex-col items-start gap-2 px-1">
              <p className="text-sm text-secondary">还没有项目</p>
              {onAddProject ? (
                <Button variant="secondary" size="sm" aria-label="添加项目" onClick={onAddProject}>
                  添加项目
                </Button>
              ) : null}
            </section>
          )}
        </div>
      </div>

      {!showEmptyHub ? (
        <div data-safe-bottom="" className="pointer-events-none absolute right-4 bottom-4 z-10">
          <div className="pointer-events-auto rounded-full shadow-dialog">
            <Button variant="primary" size="lg" shape="pill" onClick={onDispatch}>
              <AddIcon aria-hidden className="size-4" />
              派活
            </Button>
          </div>
        </div>
      ) : null}

      {activeMenuProject && hub.hub.caps.ledger && hub.hub.role === "owner" ? (
        <RenameProjectSheet
          key={`rename-${activeMenuProject.id}-${activeMenuProject.rev}`}
          project={activeMenuProject}
          open={menuTarget?.sheet === "rename"}
          onOpenChange={(open) => {
            if (!open) setMenuTarget(null);
          }}
        />
      ) : null}
      {activeMenuProject && canRemoveProject(hub.hub) ? (
        <RemoveProjectDialog
          key={`remove-${activeMenuProject.id}`}
          project={activeMenuProject}
          open={menuTarget?.sheet === "remove"}
          onOpenChange={(open) => {
            if (!open) setMenuTarget(null);
          }}
          onRemoved={onProjectRemoved}
        />
      ) : null}
    </div>
  );
}
