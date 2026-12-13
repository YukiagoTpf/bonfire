import { use, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";

import { resolveFireKeeperAvatar } from "@/model/avatarImage";
import { ago } from "@/model/format";
import type { HomeModel, NeedRow } from "@/model/home";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canRemoveProject } from "@/model/removeProject";
import { hasSessionDraft, projectById, sessionById, sessionProjectKey } from "@/model/selectors";
import { otherSessionState, taskCapabilities, type TaskEntry } from "@/model/tasks";
import { failureText } from "@/model/transport";
import { batchInterruptedTitle, interruptedBatchKey, isLiveOrUserTroubled, troubleLineText } from "@/model/trouble";
import type { HubSnapshot, ProjectView } from "@/model/types";
import { agentName } from "@/model/words";
import { liveHubPluginApprovals } from "@/net/hubPluginData";
import { SpaceBadge, useActiveSpace, useSpaces } from "@/spaces";
import { useSelectSpace } from "@/spaces/context";
import { SpaceSwitcherInToolbar } from "@/spaces/SpaceSwitcher";
import { HearthFilament, StatusMark } from "@/ui/agent";
import { ProjectAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { CountBadge } from "@/ui/CountBadge";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import {
  CompleteIcon,
  DoneIcon,
  ExpandIcon,
  ForwardIcon,
  NewTaskIcon,
  ProjectIcon,
  SearchIcon,
  SettingsIcon,
  SoloIcon,
  SuperAgentIcon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { useAnnounce } from "@/ui/LiveRegion";
import { ContextMenu, Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";

import { boardEntryTitle } from "../../board/boardState";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "../../project/ProjectDialogs";
import { DraftMark } from "../DraftMark";
import { PairRequestCards } from "../PairRequests";
import { treeReposOf, type Repo } from "../layoutI/model";
import { ConnectionLine, type OpenSession, type Place } from "../parts";
import { PlatformSettings } from "../platformSettings";
import type { StartRole } from "../start/startPrefs";
import { useOtherSessionExpansion } from "../useOtherSessionExpansion";
import { nameOf } from "./names";
import {
  buildPhoneHomeModel,
  type PhoneHomeModel,
  type PhoneMachineGroup,
  type PhoneNeedEntry,
  type PhoneProjectGroup,
} from "./phoneModel";
import type { AskControls } from "./rows";
import "./safeArea.css";
import { CountPill, SwipeableTaskRow } from "./SwipeableTaskRow";
import type { BatchInterruptedGroup, NeedYouItem } from "./useAsks";
import { useScreenScroll } from "./useScreenScroll";
import { useScrollEdgeKey } from "./useScrollEdge";

const QUICK_ALLOW_RECEIPT_MS = 900;

/** Stable key for a NeedRow across the Home list and DecisionSheet. */
export function needRowKey(row: Pick<NeedRow, "targetSessionId" | "interactionId" | "kind">): string {
  return row.interactionId ? `ix:${row.interactionId}` : `${row.targetSessionId}:${row.kind}`;
}

/** No sessions anywhere except the Fire Keeper. */
export function nothingAtAll(hub: HubSnapshot): boolean {
  return hub.sessions.every((s) => s.role === "super" || s.role === "worker" || !isLiveOrUserTroubled(hub, s));
}

/** Empty hub prompt (docs/layout.md 14.1, ui-guidelines 5.1, design-system 2.3). */
export function NoSessionsH({ onDispatch, onAddProject }: { onDispatch: () => void; onAddProject?: () => void }) {
  return (
    <EmptyState
      icon={NewTaskIcon}
      title="没有任务"
      action={
        <div className="flex flex-wrap items-center justify-center gap-2">
          <Button variant="primary" onClick={onDispatch}>
            新建任务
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

/** Human-readable title for a pending row; never exposes raw `machine/env/id` keys. */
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

type PendingDisplayItem =
  | { kind: "need"; entry: PhoneNeedEntry; decisionKey: string }
  | { kind: "batch"; group: BatchInterruptedGroup; firstKey: string }
  | { kind: "board"; boardId: string; title: string; subtitle: string };

function decisionKeyForNeed(entry: PhoneNeedEntry): string {
  if (entry.interactionId) return `ix:${entry.interactionId}`;
  const kindMap: Record<PhoneNeedEntry["kind"], NeedRow["kind"]> = {
    approval: "approval",
    plan: "approval",
    question: "question",
    trouble: "error",
    worktree: "worktree",
  };
  return `${entry.sessionId}:${kindMap[entry.kind]}`;
}

function buildPendingDisplay(
  hub: HubSnapshot,
  allNeeds: readonly PhoneNeedEntry[],
): { entries: PendingDisplayItem[]; overflowCount: number; totalCount: number } {
  const boardItems: PendingDisplayItem[] = [];
  for (const board of hub.boards) {
    if (board.waiting <= 0) continue;
    const machineName =
      hub.machines.find((m) => m.id === board.machineId)?.name ??
      hub.envs.find((e) => e.machineId === board.machineId && e.envId === board.envId)?.machineName;
    boardItems.push({
      kind: "board",
      boardId: board.id,
      title: boardEntryTitle(board),
      subtitle: machineName ? `${machineName} · 看板` : "看板",
    });
  }

  const membersByBatch = new Map<string, Array<{ item: NeedYouItem; key: string; since: number }>>();
  if (hub.hub.caps.trouble) {
    for (const entry of allNeeds) {
      const session = sessionById(hub, entry.sessionId);
      const batchKey = interruptedBatchKey(session?.trouble);
      if (!batchKey || !session) continue;
      const list = membersByBatch.get(batchKey) ?? [];
      if (list.some((m) => m.item.session.id === session.id)) continue;
      list.push({
        item: {
          session,
          title: entry.title,
          where: entry.context,
          question: session.trouble ? troubleLineText(session.trouble, hub.now) : entry.label,
          ...(session.trouble ? { trouble: session.trouble } : {}),
        },
        key: `${session.id}:error`,
        since: session.trouble?.sinceMs ?? entry.since,
      });
      membersByBatch.set(batchKey, list);
    }
    for (const list of membersByBatch.values()) {
      list.sort((a, b) => a.since - b.since || a.item.session.id.localeCompare(b.item.session.id));
    }
  }

  const emittedBatch = new Set<string>();
  const items: PendingDisplayItem[] = [];
  for (const entry of allNeeds) {
    const session = sessionById(hub, entry.sessionId);
    const batchKey = hub.hub.caps.trouble ? interruptedBatchKey(session?.trouble) : undefined;
    const members = batchKey ? membersByBatch.get(batchKey) : undefined;
    if (batchKey && members && members.length > 1) {
      if (emittedBatch.has(batchKey)) continue;
      emittedBatch.add(batchKey);
      items.push({
        kind: "batch",
        group: { key: batchKey, count: members.length, items: members.map((m) => m.item) },
        firstKey: members[0]?.key ?? decisionKeyForNeed(entry),
      });
      continue;
    }
    items.push({ kind: "need", entry, decisionKey: decisionKeyForNeed(entry) });
  }
  items.push(...boardItems);

  return {
    entries: items.slice(0, 3),
    overflowCount: Math.max(0, items.length - 3),
    totalCount: allNeeds.length + boardItems.length,
  };
}

function StripCounts({
  counts,
  selected,
}: {
  counts: PhoneMachineGroup["counts"];
  selected: boolean;
}) {
  if (counts.error <= 0 && counts.needs <= 0 && counts.working <= 0) return null;
  if (selected) {
    return (
      <span className="inline-flex items-center gap-1.5 text-xs text-on-ink tabular-nums">
        {counts.error > 0 ? (
          <span className="inline-flex items-center gap-0.5">
            <StatusMark state="error" slot={false} />
            <span>{counts.error}</span>
          </span>
        ) : null}
        {counts.needs > 0 ? (
          <span className="inline-flex items-center gap-0.5">
            <StatusMark state="needs" slot={false} />
            <span>{counts.needs}</span>
          </span>
        ) : null}
        {counts.working > 0 ? (
          <span className="inline-flex items-center gap-0.5">
            <StatusMark state="working" slot={false} />
            <span>{counts.working}</span>
          </span>
        ) : null}
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5">
      <CountPill state="error" count={counts.error} label={`${counts.error} 个出错`} />
      <CountPill state="needs" count={counts.needs} label={`${counts.needs} 个待处理`} />
      <CountPill state="working" count={counts.working} label={`${counts.working} 个工作中`} />
    </span>
  );
}

function GroupRow({
  kind, id, name, count, counts, expanded, onClick, divider = true,
}: {
  kind: "done" | "projects" | "sessions";
  id: string;
  name: string;
  count: number;
  counts?: PhoneMachineGroup["counts"];
  expanded?: boolean;
  onClick: () => void;
  divider?: boolean;
}) {
  const Icon = kind === "done" ? CompleteIcon : kind === "projects" ? ProjectIcon : SoloIcon;
  const label = kind === "done" ? "已完成" : kind === "projects" ? "其他项目" : "其他会话";
  return (
    <div className={cn(divider && "border-t-hairline border-border")}>
      <button
        type="button"
        data-done-row={kind === "done" ? id : undefined}
        data-quiet-projects-row={kind === "projects" ? id : undefined}
        data-other-sessions-row={kind === "sessions" ? id : undefined}
        onClick={onClick}
        aria-label={`${name} ${label} ${count}`}
        aria-expanded={expanded}
        className="flex min-h-ctl-row w-full cursor-pointer items-center gap-3 px-3 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
      >
        <span aria-hidden className="inline-grid size-4 shrink-0 place-items-center text-tertiary">
          <Icon className="size-4" />
        </span>
        <span className="min-w-0 flex-1 truncate text-base font-normal text-secondary tabular-nums">
          {label} {count}
        </span>
        {counts ? <StripCounts counts={counts} selected={false} /> : null}
        <span
          aria-hidden
          className={cn("inline-flex shrink-0", expanded !== undefined && "transition-transform duration-fast ease-standard", expanded && "rotate-90")}
        >
          <ForwardIcon className="size-4 text-tertiary" />
        </span>
      </button>
    </div>
  );
}

/**
 * Phone & Fold home list (docs/layout.md 14.1, docs/design-system.md D7 & 7.1):
 * 1. Top bar: space switcher, search, settings.
 * 2. Computer strip: 「全部」 + per-computer pills with online/offline dot and counts; filters body groups.
 * 3. At most one banner (disconnected > pair request > hub plugin approval > platform notice).
 * 4. Cross-computer 「待处理」 with the app's sole red count badge (max 3 rows + 「还有 N 项」).
 * 5. Fire Keeper single-row card with hearth filament.
 * 6. Per-computer groups: header with name & counts; white card with project subheads,
 *    swipeable task rows, 「已完成 N」, 「其他项目 N」 and 「其他会话 N」. Offline computers collapse to one muted row.
 * 7. Bottom-right sole solid 「新建任务」 FAB.
 */
export function RootList({
  asks: _asks,
  model: _legacyModel,
  phoneModel: externalPhoneModel,
  selectedMachineId: controlledMachineId,
  onSelectMachine,
  focus,
  variant = "phone",
  selectedFireKeeper = false,
  selectedSessionId,
  selectedTaskId,
  selectedProjectKey,
  selectedBoardId,
  canFinish: externalCanFinish,
  onOpenFireKeeper,
  onJumpAsk,
  onOpenDecision,
  onOpenProject,
  onProjectRemoved,
  onOpenTask,
  onOpenDoneTasks,
  onFinishTask,
  onOpenSession,
  onOpenSolo,
  onOpenBoard,
  onOpenMachine,
  onOpenSearch,
  onDispatch,
  onStartProject,
  onAddProject,
  onManage,
  onOpenPlugins,
}: {
  asks?: AskControls;
  /** Retained for backward compatibility with standalone callers; phone home derives from `buildPhoneHomeModel`. */
  model?: HomeModel;
  phoneModel?: PhoneHomeModel;
  selectedMachineId?: string;
  onSelectMachine?: (machineId: string) => void;
  focus?: Place["rootFocus"];
  variant?: "phone" | "fold";
  selectedFireKeeper?: boolean;
  selectedSessionId?: string;
  selectedTaskId?: string;
  selectedProjectKey?: string;
  selectedBoardId?: string;
  canFinish?: boolean;
  onOpenFireKeeper: () => void;
  onJumpAsk: (item: NeedYouItem) => void;
  onOpenDecision?: (initialKey?: string) => void;
  onOpenProject: (repo: Repo) => void;
  onProjectRemoved?: (projectId: string) => void;
  onOpenTask?: (task: TaskEntry) => void;
  onOpenDoneTasks?: (machineId: string, projectId: string) => void;
  onFinishTask?: (task: TaskEntry) => void;
  onOpenSession: OpenSession;
  onOpenSolo: (machineId?: string) => void;
  onOpenBoard?: (boardId: string) => void;
  onOpenMachine?: (machineName: string) => void;
  onOpenSearch?: () => void;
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
  const rootTitle = multiSpace && activeSpace ? activeSpace.name : hub.hub.name || "Firelink";

  const [internalMachineId, setInternalMachineId] = useState<string>("all");
  const activeMachineId = controlledMachineId ?? internalMachineId;
  const handleSelectMachine = (nextId: string) => {
    setSwipedTaskId(null);
    if (onSelectMachine) onSelectMachine(nextId);
    else setInternalMachineId(nextId);
  };

  const { edge, onScrollCapture } = useScrollEdgeKey(`root:${activeSpace?.id ?? "default"}`);
  const { scroller, onScroll } = useScreenScroll("root");
  const needsHeading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    if (focus === "top") scroller.current?.scrollTo({ top: 0 });
    if (focus === "needs-you") {
      needsHeading.current?.scrollIntoView({ block: "start" });
      needsHeading.current?.focus({ preventScroll: true });
    }
  }, [focus, scroller]);

  const computedPhoneModel = useMemo(
    () => (externalPhoneModel ? null : buildPhoneHomeModel(hub, { selectedMachineId: activeMachineId })),
    [activeMachineId, externalPhoneModel, hub],
  );
  const phoneModel = externalPhoneModel ?? computedPhoneModel!;
  const taskById = useMemo(() => {
    const map = new Map<string, TaskEntry>();
    for (const t of phoneModel.tasks) map.set(t.id, t);
    for (const t of phoneModel.doneTasks) map.set(t.id, t);
    return map;
  }, [phoneModel.doneTasks, phoneModel.tasks]);

  const allNeeds = useMemo(
    () => [...phoneModel.needs.visible, ...phoneModel.needs.overflow],
    [phoneModel.needs.overflow, phoneModel.needs.visible],
  );
  const { entries: pendingEntries, overflowCount, totalCount: totalNeeds } = useMemo(
    () => buildPendingDisplay(hub, allNeeds),
    [allNeeds, hub],
  );

  const visibleMachines = useMemo(() => {
    const visibleSet = new Set(phoneModel.visibleMachineIds);
    return phoneModel.machines.filter((m) => visibleSet.has(m.id));
  }, [phoneModel.machines, phoneModel.visibleMachineIds]);

  const repos = useMemo(() => treeReposOf(hub, localMachine), [hub, localMachine]);
  const [swipedTaskId, setSwipedTaskId] = useState<string | null>(null);
  const [quietExpanded, setQuietExpanded] = useState<Record<string, boolean>>({});
  const otherExpansion = useOtherSessionExpansion();
  const [menuTarget, setMenuTarget] = useState<{ project: ProjectView; sheet: Exclude<ProjectActionSheet, null> } | null>(null);
  const activeMenuProject = menuTarget ? projectById(hub, menuTarget.project.id) : undefined;

  const canFinish = externalCanFinish ?? (taskCapabilities(hub).canFinish && Boolean(onFinishTask));

  // Quick-allow state per pending item key: busy -> done receipt -> cleared.
  const [allowState, setAllowState] = useState<Record<string, "busy" | "done">>({});
  const [allowError, setAllowError] = useState<string | null>(null);
  const allowTimers = useRef(new Set<ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const pending = allowTimers.current;
    return () => pending.forEach(clearTimeout);
  }, []);

  const handleQuickAllow = (entry: PhoneNeedEntry) => {
    if (!entry.canAllowOnce || !entry.interactionId) return;
    if (allowState[entry.key]) return;
    setAllowError(null);
    setAllowState((prev) => ({ ...prev, [entry.key]: "busy" }));
    void transport.respond(entry.sessionId, entry.interactionId, { kind: "permission", allow: true, scope: "once" }).then(
      () => {
        setAllowState((prev) => ({ ...prev, [entry.key]: "done" }));
        announce("已允许这一次");
        const timer = setTimeout(() => {
          allowTimers.current.delete(timer);
          setAllowState((prev) => {
            if (!(entry.key in prev)) return prev;
            const next = { ...prev };
            delete next[entry.key];
            return next;
          });
        }, QUICK_ALLOW_RECEIPT_MS);
        allowTimers.current.add(timer);
      },
      (cause: unknown) => {
        setAllowState((prev) => {
          const next = { ...prev };
          delete next[entry.key];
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

  const runningFk = phoneModel.fireKeeper.sessionId ? sessionById(hub, phoneModel.fireKeeper.sessionId) : undefined;
  const fkCustomAvatar = resolveFireKeeperAvatar(hub.fireKeeperAvatar).kind === "custom";
  const fkFilament =
    phoneModel.fireKeeper.state === "needs"
      ? "needs"
      : phoneModel.fireKeeper.state === "working"
        ? "working"
        : "idle";

  const hasAnyProjects = phoneModel.machines.some((m) => m.projects.length > 0 || m.quietProjects.length > 0);
  const hasAnyTasks = phoneModel.tasks.length > 0 || phoneModel.doneTasks.length > 0;
  const hasAnyOther = phoneModel.machines.some((m) => m.otherSessionIds.length > 0);
  const showEmptyHub = !hasAnyProjects && !hasAnyTasks && !hasAnyOther && totalNeeds === 0 && !runningFk && phoneModel.machines.length === 0;
  const navCompact = variant === "fold";

  const findRepoForProject = (machine: PhoneMachineGroup, proj: PhoneProjectGroup): Repo => {
    const byIdAndMachine = repos.find(
      (r) =>
        (r.projectId === proj.id || r.key === proj.id)
        && (r.machineId === machine.id || r.machine.includes(machine.name) || r.smith?.machineId === machine.id),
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
      machineId: machine.id,
      leaders: [],
      solo: [],
    };
  };

  const openTask = (task: TaskEntry) => {
    if (onOpenTask) {
      onOpenTask(task);
      return;
    }
    const primary = task.leaderIds[0] ?? task.allLeaderIds[0];
    if (primary) onOpenSession(primary);
  };

  const renderProjectBlock = (
    machine: PhoneMachineGroup,
    proj: PhoneProjectGroup,
    isFirstInCard: boolean,
  ) => {
    const repo = findRepoForProject(machine, proj);
    const canonical = hub.hub.caps.ledger ? projectById(hub, proj.id) : undefined;
    const keeper = proj.keeperSessionId ? sessionById(hub, proj.keeperSessionId) : undefined;
    const repoAvatar = canonical?.repoAvatar ?? keeper?.repoAvatar;
    const activeTasks = proj.activeTaskIds
      .map((id) => taskById.get(id))
      .filter((t): t is TaskEntry => Boolean(t));
    const doneCount = proj.doneTaskIds.length;

    const projectHeaderButton = (
      <div
        data-repo={proj.id}
        className={cn(
          !isFirstInCard && "border-t-hairline border-border",
        )}
      >
        <button
          type="button"
          onClick={() => onOpenProject(repo)}
          aria-label={`${proj.name}${proj.hasUnread ? "，新进展" : ""}`}
          className={cn(
            "flex min-h-ctl-md w-full cursor-pointer items-center gap-2 px-3 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            selectedProjectKey === repo.key && "bg-selected",
          )}
        >
          <ProjectAvatar project={proj.name} projectId={proj.id} repoAvatar={repoAvatar} size="xs" />
          <span className="min-w-0 flex-1 truncate text-xs font-medium text-tertiary">{proj.name}</span>
          {proj.hasUnread ? <StatusMark state="unread" slot={false} /> : null}
        </button>
      </div>
    );

    const projectHeader = canonical ? (
      <ContextMenu trigger={projectHeaderButton}>
        <ProjectMenuItems
          project={canonical}
          onStart={onStartProject ? (role) => onStartProject(canonical.id, role) : undefined}
          onRename={() => setMenuTarget({ project: canonical, sheet: "rename" })}
          onRemove={() => setMenuTarget({ project: canonical, sheet: "remove" })}
        />
      </ContextMenu>
    ) : (
      projectHeaderButton
    );

    return (
      <div key={`${machine.id}:${proj.id}`} data-project-block={proj.id}>
        {projectHeader}
        {activeTasks.length > 0 ? (
          <ul aria-label={`${proj.name} 的任务`} className="flex flex-col">
            {activeTasks.map((task) => {
              const isSelected =
                selectedTaskId === task.id ||
                Boolean(selectedSessionId && task.allLeaderIds.includes(selectedSessionId));
              return (
                <li key={task.id} className="border-t-hairline border-border">
                  <SwipeableTaskRow
                    hub={hub}
                    task={task}
                    selected={isSelected}
                    muted={!machine.online}
                    canFinish={canFinish && machine.online}
                    swipedOpen={swipedTaskId === task.id}
                    onSwipeOpenChange={(open) => setSwipedTaskId(open ? task.id : null)}
                    onOpen={() => openTask(task)}
                    onFinish={onFinishTask ? () => onFinishTask(task) : undefined}
                  />
                </li>
              );
            })}
          </ul>
        ) : null}
        {doneCount > 0 ? (
          <GroupRow
            kind="done"
            id={proj.id}
            name={proj.name}
            count={doneCount}
            onClick={() => {
              if (onOpenDoneTasks) onOpenDoneTasks(machine.id, proj.id);
              else onOpenProject(repo);
            }}
          />
        ) : null}
      </div>
    );
  };

  const renderMachineSection = (machine: PhoneMachineGroup) => {
    if (!machine.online) {
      const offlineText = machine.lastSeenAt ? `离线 · ${ago(machine.lastSeenAt, hub.now)}` : "离线";
      return (
        <section
          key={machine.id}
          aria-label={machine.name}
          data-machine-group={machine.id}
          data-machine-offline=""
        >
          <Card padding="none">
            <button
              type="button"
              onClick={() => onOpenMachine?.(machine.name)}
              aria-label={`${machine.name}，${offlineText}`}
              className="flex min-h-ctl-row w-full cursor-pointer items-center gap-2 px-3 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
            >
              <StatusMark state="offline" slot={false} />
              <span className="min-w-0 flex-1 truncate text-base font-medium text-tertiary">{machine.name}</span>
              <span className="shrink-0 text-xs text-tertiary tabular-nums">{offlineText}</span>
            </button>
          </Card>
        </section>
      );
    }

    const otherCount = machine.otherSessionIds.length;
    const { counts, expandedByDefault, previewIds } = machine.otherSessionSummary;
    const other = otherExpansion(machine.id, expandedByDefault);
    const hasProjects = machine.projects.length > 0 || machine.quietProjects.length > 0;
    const hasCardContent = hasProjects || otherCount > 0;
    const expanded = Boolean(quietExpanded[machine.id]);

    return (
      <section
        key={machine.id}
        aria-label={machine.name}
        data-machine-group={machine.id}
        className="flex flex-col gap-2"
      >
        <div className="flex items-center gap-2 px-1.5">
          {onOpenMachine ? (
            <button
              type="button"
              onClick={() => onOpenMachine(machine.name)}
              aria-label={`${machine.name} 详情`}
              className="flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-1 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45"
            >
              <span className="min-w-0 truncate text-xs font-medium text-secondary">{machine.name}</span>
              <span className="flex-1" />
              <span className="inline-flex shrink-0 items-center gap-2">
                <CountPill state="error" count={machine.counts.error} label={`${machine.counts.error} 个出错`} />
                <CountPill state="needs" count={machine.counts.needs} label={`${machine.counts.needs} 个待处理`} />
                <CountPill state="working" count={machine.counts.working} label={`${machine.counts.working} 个工作中`} />
              </span>
            </button>
          ) : (
            <div className="flex min-h-ctl-sm min-w-0 flex-1 items-center gap-2 px-1">
              <span className="min-w-0 truncate text-xs font-medium text-secondary">{machine.name}</span>
              <span className="flex-1" />
              <span className="inline-flex shrink-0 items-center gap-2">
                <CountPill state="error" count={machine.counts.error} label={`${machine.counts.error} 个出错`} />
                <CountPill state="needs" count={machine.counts.needs} label={`${machine.counts.needs} 个待处理`} />
                <CountPill state="working" count={machine.counts.working} label={`${machine.counts.working} 个工作中`} />
              </span>
            </div>
          )}
        </div>

        {hasCardContent ? (
          <Card padding="none">
            <div className="flex flex-col">
              {machine.projects.map((proj, idx) => renderProjectBlock(machine, proj, idx === 0))}
              {machine.quietProjects.length > 0 ? (
                <GroupRow
                  kind="projects"
                  id={machine.id}
                  name={machine.name}
                  count={machine.quietProjects.length}
                  expanded={expanded}
                  divider={machine.projects.length > 0}
                  onClick={() => setQuietExpanded((prev) => ({ ...prev, [machine.id]: !prev[machine.id] }))}
                />
              ) : null}
              {expanded ? machine.quietProjects.map((proj) => renderProjectBlock(machine, proj, false)) : null}
              {otherCount > 0 ? (
                <GroupRow
                  kind="sessions"
                  id={machine.id}
                  name={machine.name}
                  count={otherCount}
                  counts={counts}
                  expanded={other.open}
                  divider={hasProjects}
                  onClick={other.toggle}
                />
              ) : null}
              {other.open ? previewIds.map((id) => {
                const session = sessionById(hub, id);
                if (!session) return null;
                const state = otherSessionState(hub, session);
                return (
                  <button
                    type="button"
                    key={id}
                    data-other-session={id}
                    aria-current={selectedSessionId === id ? "page" : undefined}
                    onClick={() => onOpenSession(id)}
                    className="flex min-h-ctl-row w-full cursor-pointer items-center gap-2 border-t-hairline border-border pr-3 pl-6 text-left text-base outline-none hover:bg-hover active:bg-selected aria-current:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                  >
                    <StatusMark state={state === "idle" && session.attention === "new" ? "unread" : state} leading />
                    <span className="min-w-0 flex-1 truncate">{nameOf(session)}</span>
                    {hasSessionDraft(session) ? <DraftMark /> : null}
                    <span className="shrink-0 text-xs text-tertiary">{ago(session.updatedAt, hub.now)}</span>
                  </button>
                );
              }) : null}
              {other.open && otherCount > previewIds.length ? (
                <button
                  type="button"
                  onClick={() => onOpenSolo(machine.id)}
                  className="flex min-h-ctl-row w-full cursor-pointer items-center justify-between border-t-hairline border-border pr-3 pl-6 text-base text-secondary outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                >
                  全部 {otherCount} 个其他会话
                  <ForwardIcon aria-hidden className="size-4 text-tertiary" />
                </button>
              ) : null}
            </div>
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
        <div className="flex h-12 items-center gap-2 px-4">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            {showToolbarSpaceMenu && spaces ? (
              <h1 className="flex min-w-0 max-w-full items-center text-lg font-medium text-text">
                <Menu
                  align="start"
                  trigger={
                    <button
                      type="button"
                      data-space-switcher=""
                      data-active-space={spaces.active.id}
                      aria-label={`切换空间，当前是 ${spaces.active.name}${waitingOtherSpace ? "，其他空间有待处理" : ""}`}
                      className="press inline-flex min-h-ctl-sm min-w-0 max-w-full cursor-pointer items-center gap-1 rounded-md px-1 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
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
              <h1 className="min-w-0 truncate text-lg font-medium text-text">{rootTitle}</h1>
            )}
            {!hub.hub.connected ? (
              <span data-hub-status="offline" className="shrink-0 text-xs font-medium text-waiting-text">
                重连中
              </span>
            ) : null}
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {onOpenSearch ? (
              <IconButton icon={SearchIcon} size="sm" variant="ghost" label="搜索" onClick={onOpenSearch} />
            ) : null}
            <IconButton icon={SettingsIcon} size="sm" variant="ghost" label="设置" onClick={onManage} />
          </div>
        </div>

        {phoneModel.machines.length > 0 ? (
          <nav
            aria-label="电脑筛选"
            data-machine-strip=""
            className="flex gap-2 overflow-x-auto overscroll-x-contain px-4 pt-0.5 pb-2"
          >
            <button
              type="button"
              data-machine-chip="all"
              aria-pressed={phoneModel.selectedMachineId === "all"}
              onClick={() => handleSelectMachine("all")}
              className={cn(
                "press inline-flex h-ctl-md shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-3 text-sm font-medium whitespace-nowrap outline-none select-none focus-visible:ring-2 focus-visible:ring-focus/45",
                phoneModel.selectedMachineId === "all"
                  ? "bg-ink text-on-ink"
                  : "border-hairline border-border bg-surface text-text shadow-card bevel-card hover:bg-hover",
              )}
            >
              全部
            </button>
            {phoneModel.machines.map((machine) => {
              const selected = phoneModel.selectedMachineId === machine.id;
              return (
                <button
                  key={machine.id}
                  type="button"
                  data-machine-chip={machine.id}
                  aria-pressed={selected}
                  onClick={() => handleSelectMachine(machine.id)}
                  className={cn(
                    "press inline-flex h-ctl-md shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-3 text-sm font-medium whitespace-nowrap outline-none select-none focus-visible:ring-2 focus-visible:ring-focus/45",
                    selected
                      ? "bg-ink text-on-ink"
                      : machine.online
                        ? "border-hairline border-border bg-surface text-text shadow-card bevel-card hover:bg-hover"
                        : "border-hairline border-border-strong bg-transparent text-tertiary hover:bg-hover",
                  )}
                >
                  {machine.online ? (
                    <span
                      aria-hidden
                      className={cn("size-2 shrink-0 rounded-full", selected ? "bg-on-ink" : "bg-ink")}
                    />
                  ) : (
                    <StatusMark state="offline" slot={false} />
                  )}
                  <span>{machine.name}</span>
                  {machine.online ? <StripCounts counts={machine.counts} selected={selected} /> : null}
                </button>
              );
            })}
          </nav>
        ) : null}
      </header>

      <div
        ref={scroller}
        onScroll={onScroll}
        onScrollCapture={onScrollCapture}
        data-root-scroller=""
        data-safe-bottom-fab={!showEmptyHub ? "" : undefined}
        className={cn("min-h-0 flex-1 overflow-y-auto px-3 pt-1", showEmptyHub && "pb-8")}
      >
        <div className={cn("mx-auto flex flex-col gap-4", !navCompact && "max-w-chat")}>
          {banner}

          {totalNeeds > 0 || focus === "needs-you" ? (
            <section aria-label="待处理" className="flex flex-col gap-2">
              <div className="flex items-center gap-2 px-1.5">
                <h2
                  ref={needsHeading}
                  tabIndex={focus === "needs-you" ? -1 : undefined}
                  className="text-xs font-medium text-secondary"
                >
                  待处理
                </h2>
                <CountBadge count={totalNeeds} label={`${totalNeeds} 项待处理`} />
              </div>
              {totalNeeds === 0 ? (
                <p className="px-1.5 text-sm text-secondary">没有待处理项</p>
              ) : (
                <Card padding="none">
                  <ul aria-label="待处理列表" className="flex flex-col divide-y divide-border">
                    {pendingEntries.map((item) => {
                      if (item.kind === "batch") {
                        const batchTitle = batchInterruptedTitle(item.group.count);
                        const memberNames = item.group.items.map((m) => m.title).join("、");
                        const firstMember = item.group.items[0];
                        const openBatch = () => {
                          if (onOpenDecision) onOpenDecision(item.firstKey);
                          else if (firstMember) onJumpAsk(firstMember);
                        };
                        return (
                          <li key={item.group.key} data-row={item.group.key} data-batch-interrupted={item.group.key}>
                            <ListRow
                              look="bleed"
                              size="md"
                              leadingSlot="mark"
                              leading={<StatusMark state="error" pop />}
                              title={batchTitle}
                              subtitle={memberNames}
                              trailing={
                                <Button variant="secondary" size="sm" aria-label={`处理 ${batchTitle}`} onClick={openBatch}>
                                  处理
                                </Button>
                              }
                              label={`${batchTitle}，${memberNames}`}
                              onOpen={openBatch}
                            />
                          </li>
                        );
                      }
                      if (item.kind === "board") {
                        return (
                          <li key={`board:${item.boardId}`} data-row={item.boardId} data-need-you-board={item.boardId}>
                            <ListRow
                              look="bleed"
                              size="md"
                              leadingSlot="mark"
                              leading={<StatusMark state="needs" pop />}
                              title={item.title}
                              subtitle={item.subtitle}
                              chevron
                              selected={selectedBoardId === item.boardId}
                              label={`${item.title}，${item.subtitle}，打开看板`}
                              onOpen={() => onOpenBoard?.(item.boardId)}
                            />
                          </li>
                        );
                      }

                      const { entry, decisionKey } = item;
                      const session = sessionById(hub, entry.sessionId);
                      const hasDraft = Boolean(session && hasSessionDraft(session));
                      const quickState = allowState[entry.key];
                      const openCard = () => {
                        if (onOpenDecision) {
                          onOpenDecision(decisionKey);
                        } else if (session) {
                          onJumpAsk({
                            session,
                            title: entry.title,
                            where: entry.context,
                            question: entry.label,
                          });
                        } else {
                          onOpenSession(entry.sessionId);
                        }
                      };

                      return (
                        <li key={entry.key} data-row={entry.sessionId} data-need-you={entry.sessionId}>
                          <div className="flex min-h-14 items-center gap-3 px-3 py-2">
                            <button
                              type="button"
                              onClick={openCard}
                              aria-label={`${entry.title}，${entry.label}，${entry.context}${hasDraft ? "，草稿" : ""}`}
                              className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-focus/45"
                            >
                              <StatusMark state={entry.kind === "trouble" ? "error" : "needs"} leading pop />
                              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                                <span className="flex min-w-0 items-center gap-1.5">
                                  <span data-row-title="" className="min-w-0 truncate text-base font-medium text-text">
                                    {entry.title}
                                  </span>
                                  <span className="shrink-0 text-sm text-secondary">{entry.label}</span>
                                  {hasDraft ? <DraftMark /> : null}
                                </span>
                                <span className="truncate text-xs text-tertiary">{entry.context}</span>
                              </span>
                            </button>
                            {entry.canAllowOnce && entry.interactionId ? (
                              <Button
                                variant="outline"
                                size="sm"
                                busy={quickState === "busy"}
                                done={quickState === "done" ? "已允许" : undefined}
                                aria-label={`允许这一次，${entry.title}`}
                                onClick={() => handleQuickAllow(entry)}
                              >
                                允许这一次
                              </Button>
                            ) : (
                              <button
                                type="button"
                                aria-hidden
                                tabIndex={-1}
                                onClick={openCard}
                                className="inline-grid shrink-0 cursor-pointer place-items-center text-tertiary"
                              >
                                <ForwardIcon className="size-4" />
                              </button>
                            )}
                          </div>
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
              <button
                type="button"
                onClick={onOpenFireKeeper}
                aria-label={`${NAMES.superAgent}${phoneModel.fireKeeper.hidden ? "，在电脑上运行，认不出窗格" : phoneModel.fireKeeper.state === "working" ? "，工作中" : ""}`}
                className={cn(
                  "flex min-h-12 w-full cursor-pointer items-center gap-3 px-3 py-2 text-left outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                  selectedFireKeeper && "bg-selected",
                )}
              >
                {fkCustomAvatar ? (
                  <FireKeeperAvatar size="xs" />
                ) : (
                  <span
                    aria-hidden
                    data-fire-keeper-avatar="default"
                    className="inline-grid size-5 shrink-0 place-items-center text-text"
                  >
                    <SuperAgentIcon className="size-4.5" />
                  </span>
                )}
                <span className="flex min-w-0 flex-1 flex-col">
                  <span data-row-title="" className="truncate text-base font-medium text-text">
                    {NAMES.superAgent}
                  </span>
                  {phoneModel.fireKeeper.hidden ? (
                    <span className="truncate text-xs text-tertiary">在电脑上运行，认不出窗格</span>
                  ) : null}
                </span>
                {runningFk && hasSessionDraft(runningFk) ? <DraftMark /> : null}
                {phoneModel.fireKeeper.state !== "idle" ? (
                  <StatusMark state={phoneModel.fireKeeper.state} slot={false} />
                ) : null}
                {variant === "phone" ? <ForwardIcon aria-hidden className="size-4 shrink-0 text-tertiary" /> : null}
              </button>
            </Card>
          </section>

          {showEmptyHub ? (
            <NoSessionsH onDispatch={onDispatch} onAddProject={onAddProject} />
          ) : visibleMachines.length > 0 ? (
            <div className="flex flex-col gap-4">
              {visibleMachines.map(renderMachineSection)}
              {!hasAnyProjects && onAddProject ? (
                <div className="flex items-center justify-between px-1.5">
                  <span className="text-sm text-secondary">没有项目</span>
                  <Button variant="secondary" size="sm" aria-label="添加项目" onClick={onAddProject}>
                    添加项目
                  </Button>
                </div>
              ) : null}
            </div>
          ) : onAddProject ? (
            <div className="flex items-center justify-between px-1.5">
              <span className="text-sm text-secondary">没有项目</span>
              <Button variant="secondary" size="sm" aria-label="添加项目" onClick={onAddProject}>
                添加项目
              </Button>
            </div>
          ) : null}
        </div>
      </div>

      {!showEmptyHub ? (
        <div data-safe-bottom="" className="pointer-events-none absolute right-4 bottom-4 z-10">
          <div className="pointer-events-auto rounded-full shadow-dialog">
            <Button variant="primary" size="lg" shape="pill" onClick={onDispatch}>
              <NewTaskIcon aria-hidden className="size-4" />
              新建任务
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
