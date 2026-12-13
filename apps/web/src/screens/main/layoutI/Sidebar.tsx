import { useState } from "react";

import { fireKeeperForList, hiddenFireKeeperForList } from "@/model/home";
import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canRemoveProject } from "@/model/removeProject";
import { hasSessionDraft, projectById, workersOf } from "@/model/selectors";
import { hasParentToldTrouble, isLiveOrUserTroubled, parentToldLabel, stalledParentToldText } from "@/model/trouble";
import type { ProjectView, SessionView as Session } from "@/model/types";
import { boardEntryTitle } from "@/screens/board/boardState";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "@/screens/project/ProjectDialogs";
import { ParentToldNote } from "@/screens/session/TroubleNotice";
import { SpaceSwitcher } from "@/spaces";
import { useMachineExpansion } from "@/spaces/useMachineExpansion";
import { StatusMark, TeamTree, type StatusMarkState, type TeamTreeCompletedItem, type TeamTreeNode } from "@/ui/agent";
import { ProjectAvatar, SoloAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AddIcon, BoardIcon, ForwardIcon, SettingsIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ContextMenu } from "@/ui/Menu";
import { ScrollArea } from "@/ui/ScrollArea";
import { Separator } from "@/ui/Separator";
import { Tooltip } from "@/ui/Tooltip";

import { DraftMark } from "../DraftMark";
import { nameOf } from "../layoutH/names";
import { askSpoken, needYouItems, partitionNeedYou, type NeedYouItem } from "../layoutH/useAsks";
import type { StartPageSeed } from "../start/StartPage";
import type { StartRole } from "../start/startPrefs";
import { MOD } from "./keys";
import { pickOverviewMachine } from "./localOverview";
import {
  machineGroupsOf,
  projectTreeAskCount,
  projectTreeState,
  sessionState,
  soloBranchKey,
  soloBranchState,
  soloSessionsOf,
  treeReposOf,
  type IState,
  type MachineGroup,
  type Repo,
} from "./model";
import { SidebarNeedYou } from "./SidebarNeedYou";
import { STATE_WORDS } from "./StateMark";

/** Which thing the main area shows in layout I. */
export type View =
  | { kind: "local" }
  | { kind: "fire-keeper" }
  | { kind: "start"; seed?: StartPageSeed }
  | { kind: "project"; key: string; smithId?: string }
  | { kind: "session"; id: string }
  | { kind: "board"; id: string; sessionId?: string }
  | { kind: "settings" };

function iStateToMark(state: IState): StatusMarkState {
  switch (state) {
    case "asks":
      return "needs";
    case "error":
      return "error";
    case "working":
      return "working";
    case "unseen":
      return "unread";
    case "ended":
      return "done";
    case "idle":
      return "idle";
  }
}

const navRow =
  "mx-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-base font-medium text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45";

/**
 * Layout I's desktop sidebar, 248 px (design-system 3.5, 4.2, 5.2, 7.4):
 * - Fire Keeper row + 「+」 (⌘N dispatch flow) at top.
 * - 「需要你」 capped at 3 rows, frozen while hovered.
 * - 「本机 · <name>」 pinned and expanded (projects -> Keeper + Leader two levels via
 *   TeamTree compact, 「已完成 N」, 「独行 N」).
 * - Hairline separator, then 「其他电脑」 collapsed by default.
 * - 「设置」 pinned at the bottom.
 */
export function RepoSidebar({
  view,
  expanded: controlledExpanded,
  onToggleProject,
  onView,
  onJumpAsk,
  onOpenDecision,
  onNewSession,
  onStartProject,
  onAddProject,
  onProjectRemoved,
}: {
  view: View;
  expanded?: Readonly<Record<string, boolean>>;
  onToggleProject?: (key: string) => void;
  onView: (view: View) => void;
  onJumpAsk?: (item: NeedYouItem) => void;
  onOpenDecision?: (key?: string) => void;
  onNewSession?: () => void;
  onStartProject?: (projectId: string, role: StartRole) => void;
  onAddProject?: () => void;
  onProjectRemoved?: (projectId: string) => void;
}) {
  const hub = useHub();
  const local = useLocalMachine();
  const [localExpanded, setLocalExpanded] = useState<Record<string, boolean>>({});
  const [menuTarget, setMenuTarget] = useState<{ project: ProjectView; sheet: Exclude<ProjectActionSheet, null> } | null>(null);
  const activeMenuProject = menuTarget ? projectById(hub, menuTarget.project.id) : undefined;
  const expanded = controlledExpanded ?? localExpanded;
  const toggleProject = (key: string) => {
    if (onToggleProject) onToggleProject(key);
    else setLocalExpanded((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  const projects = treeReposOf(hub, local?.machineId);
  const soloSessions = soloSessionsOf(hub, local?.machineId);
  const baseGroups = machineGroupsOf(hub, projects, soloSessions, local?.machineId);
  const machineExpansion = useMachineExpansion(local?.spaceId);
  const needEntryCount = partitionNeedYou(needYouItems(hub), hub).length;
  const shownWaitingBoards = new Set(
    hub.boards
      .filter((b) => b.waiting > 0)
      .slice(0, Math.max(0, 3 - needEntryCount))
      .map((b) => b.id),
  );
  const sidebarBoards = hub.boards.filter((b) => b.waiting === 0 || !shownWaitingBoards.has(b.id));
  const runningFk = fireKeeperForList(hub);
  const hiddenFk = runningFk ? undefined : hiddenFireKeeperForList(hub);
  const fkState: IState = runningFk ? sessionState(hub, runningFk, true) : "idle";
  const selectedSessionId = view.kind === "session" ? view.id : view.kind === "board" ? view.sessionId : undefined;
  const activeNeedYouId =
    selectedSessionId ??
    (view.kind === "project" ? projects.find((r) => r.key === view.key)?.smith?.id : undefined);

  // Include machines that currently have no projects/solo sessions so local and offline computers still appear.
  const seenMachineIds = new Set(baseGroups.filter((g) => !g.wsl).map((g) => g.machineId));
  const extraGroups: MachineGroup[] = hub.machines
    .filter((m) => !seenMachineIds.has(m.id))
    .map((m) => ({
      key: `${m.id}/native`,
      machineId: m.id,
      name: m.name,
      label: m.name,
      online: m.online,
      local: Boolean(local?.machineId && m.id === local.machineId),
      repos: [],
      solo: [],
      projectCount: 0,
      waitingCount: 0,
      runningCount: 0,
      latestAt: 0,
    }));
  const allGroups = [...baseGroups, ...extraGroups];

  // D3 / design-system 7.4: use the exact same computer selection as LocalOverviewPage;
  // local WSL groups belong under the pinned 「本机」 section, never under 「其他电脑」.
  // When the local machine id is not in fleet, keep 「本机」 as an offline/empty section
  // rather than mislabelling another computer as 「本机 · …」.
  const overviewSelection = pickOverviewMachine(hub, local?.machineId, { inDesktop: local?.inDesktop });
  const pinnedMachineId = overviewSelection.machine?.id ?? local?.machineId;
  const pinnedGroup = pinnedMachineId
    ? allGroups.find((g) => g.machineId === pinnedMachineId && !g.wsl)
      ?? allGroups.find((g) => g.machineId === pinnedMachineId)
    : overviewSelection.isLocal
      ? undefined
      : allGroups[0];
  const pinnedWslGroups = pinnedGroup
    ? allGroups.filter((g) => g !== pinnedGroup && g.machineId === pinnedGroup.machineId && Boolean(g.wsl))
    : pinnedMachineId
      ? allGroups.filter((g) => g.machineId === pinnedMachineId && Boolean(g.wsl))
      : [];
  const otherGroups = pinnedGroup
    ? allGroups.filter((g) => g.machineId !== pinnedGroup.machineId)
    : pinnedMachineId
      ? allGroups.filter((g) => g.machineId !== pinnedMachineId)
      : allGroups;
  const pinnedRunningCount =
    (pinnedGroup?.runningCount ?? 0) + pinnedWslGroups.reduce((n, g) => n + g.runningCount, 0);

  const buildCompactTeam = (repo: Repo): { nodes: TeamTreeNode[]; completed: TeamTreeCompletedItem[]; keeperNodeId: string } => {
    const liveLeaders = repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l));
    const endedLeaders = repo.leaders.filter((l) => !isLiveOrUserTroubled(hub, l));
    const smith = repo.smith ?? repo.smiths?.[0];
    const keeperNodeId = smith?.id ?? `keeper:${repo.key}`;
    const keeperState: IState = smith
      ? sessionState(hub, smith, true)
      : repo.lastSmith
        ? "ended"
        : "idle";
    const keeperStatus: StatusMarkState = iStateToMark(keeperState);

    const leaderNodes: TeamTreeNode[] = liveLeaders.map((l) => {
      const liveWorkers = workersOf(hub, l.id).filter((w) => !w.ended);
      const workerNodes: TeamTreeNode[] = liveWorkers.map((w) => ({
        id: w.id,
        role: "worker",
        title: nameOf(w),
        status: iStateToMark(sessionState(hub, w, true)),
      }));
      const lState = sessionState(hub, l);
      const parentTold = hasParentToldTrouble(hub, l) ? l.trouble : undefined;
      const toldWords = parentTold
        ? `，${stalledParentToldText(Math.max(0, hub.now - parentTold.sinceMs), parentToldLabel(hub, l))}`
        : "";
      return {
        id: l.id,
        role: "leader",
        title: nameOf(l),
        status: iStateToMark(lState),
        unseen: lState === "unseen",
        note: parentTold ? <ParentToldNote session={l} compact truncate /> : undefined,
        ariaLabel: `${nameOf(l)}，${lState === "asks" ? askSpoken() : STATE_WORDS[lState]}${toldWords}${hasSessionDraft(l) ? "，草稿" : ""}`,
        workerCount: liveWorkers.length,
        badge: hasSessionDraft(l) ? <DraftMark /> : undefined,
        children: workerNodes,
      };
    });

    const nodes: TeamTreeNode[] = [
      {
        id: keeperNodeId,
        role: "keeper",
        title: NAMES.keeperWord,
        status: keeperStatus,
        unseen: keeperState === "unseen",
        badge: smith && hasSessionDraft(smith) ? <DraftMark /> : undefined,
        children: leaderNodes,
      },
    ];
    const completed: TeamTreeCompletedItem[] = endedLeaders.map((l) => ({
      id: l.id,
      title: nameOf(l),
      badge: hasSessionDraft(l) ? <DraftMark /> : undefined,
      ariaLabel: `${nameOf(l)}，已结束${hasSessionDraft(l) ? "，草稿" : ""}`,
    }));
    return { nodes, completed, keeperNodeId };
  };

  const renderProject = (repo: Repo, muted = false) => {
    const liveLeaders = repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l));
    const endedLeaders = repo.leaders.filter((l) => !isLiveOrUserTroubled(hub, l));
    const hasChildren = liveLeaders.length > 0 || endedLeaders.length > 0;
    const isExpanded = hasChildren && Boolean(expanded[repo.key]);
    const treeState = projectTreeState(hub, repo);
    const isAsking = treeState === "asks";
    const askCount = isAsking ? projectTreeAskCount(hub, repo) : 0;
    const hasSmithDraft = Boolean(repo.smith && hasSessionDraft(repo.smith));
    const current = view.kind === "project" && view.key === repo.key;
    const canonical = hub.hub.caps.ledger ? projectById(hub, repo.projectId) : undefined;
    const repoAvatar = projectById(hub, repo.projectId)?.repoAvatar;
    const compactTeam = isExpanded ? buildCompactTeam(repo) : null;
    const selectedTreeId = current
      ? (view.smithId ?? compactTeam?.keeperNodeId)
      : selectedSessionId;

    const rowButton = (
      <button
        type="button"
        data-repo={repo.key}
        aria-current={current ? "page" : undefined}
        aria-label={[
          repo.project,
          repo.where ?? "",
          isAsking ? askSpoken(Math.max(askCount, 1)) : "",
          !isExpanded && liveLeaders.length ? `${liveLeaders.length} 个 Leader` : "",
          hasSmithDraft ? "草稿" : "",
        ]
          .filter(Boolean)
          .join("，")}
        onClick={() => onView({ kind: "project", key: repo.key })}
        className={cn(
          "flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md pl-2 text-left text-base outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
          muted && !current ? "text-secondary" : "text-text",
          repo.where && "py-1",
          hasChildren ? "pr-1" : "pr-2",
        )}
      >
        <ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size="xs" leading />
        {repo.where ? (
          <span className="flex min-w-0 flex-1 flex-col">
            <span data-row-title="" className="truncate font-medium">{repo.project}</span>
            <span className={cn("truncate text-xs", muted ? "text-tertiary" : "text-secondary")}>{repo.where}</span>
          </span>
        ) : (
          <span data-row-title="" className="min-w-0 flex-1 truncate font-medium">{repo.project}</span>
        )}
        {hasSmithDraft ? <DraftMark /> : null}
        {isExpanded ? null : (
          <>
            {liveLeaders.length > 0 ? (
              <span className="shrink-0 text-xs text-tertiary tabular-nums">{liveLeaders.length}</span>
            ) : null}
            {treeState !== "idle" ? <StatusMark state={iStateToMark(treeState)} slot={false} /> : null}
          </>
        )}
      </button>
    );

    return (
      <li key={repo.key} className="flex flex-col">
        <div
          className={cn(
            "mx-2 flex min-h-ctl-row items-center rounded-md",
            current ? "bg-selected" : "hover:bg-hover active:bg-selected",
          )}
        >
          {canonical ? (
            <ContextMenu trigger={rowButton}>
              <ProjectMenuItems
                project={canonical}
                onStart={onStartProject ? (role) => onStartProject(canonical.id, role) : undefined}
                onRename={() => setMenuTarget({ project: canonical, sheet: "rename" })}
                onRemove={() => setMenuTarget({ project: canonical, sheet: "remove" })}
              />
            </ContextMenu>
          ) : (
            rowButton
          )}
          {hasChildren ? (
            <button
              type="button"
              data-project-toggle={repo.key}
              aria-expanded={isExpanded}
              aria-label={`${isExpanded ? "收起" : "展开"} ${repo.project} 的任务`}
              onClick={() => toggleProject(repo.key)}
              className="relative mr-1 flex size-ctl-xs shrink-0 cursor-pointer items-center justify-center rounded-sm text-tertiary outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45 pointer-coarse:after:absolute pointer-coarse:after:-inset-1.5"
            >
              <span aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast ease-standard", isExpanded && "rotate-90")}>
                <ForwardIcon aria-hidden className="size-3.5" />
              </span>
            </button>
          ) : null}
        </div>
        {isExpanded && compactTeam ? (
          <div aria-label={`${repo.project} 的任务`} className="mt-0.5 mr-2 mb-1 ml-6 border-l border-border pl-1.5">
            <TeamTree
              variant="compact"
              bare
              nodes={compactTeam.nodes}
              completed={compactTeam.completed}
              defaultCompletedOpen={Boolean(selectedSessionId && endedLeaders.some((l) => l.id === selectedSessionId))}
              selectedId={selectedTreeId}
              onSelect={(id) => {
                if (id === compactTeam.keeperNodeId) {
                  onView({ kind: "project", key: repo.key, smithId: repo.smith?.id });
                  return;
                }
                onView({ kind: "session", id });
              }}
            />
          </div>
        ) : null}
      </li>
    );
  };

  const renderSolo = (s: Session, muted = false) => {
    const state = sessionState(hub, s);
    const active = selectedSessionId === s.id;
    const parentTold = hasParentToldTrouble(hub, s) ? s.trouble : undefined;
    const toldWords = parentTold
      ? `，${stalledParentToldText(Math.max(0, hub.now - parentTold.sinceMs), parentToldLabel(hub, s))}`
      : "";
    return (
      <li key={s.id} className="flex">
        <button
          type="button"
          data-tree-session={s.id}
          aria-current={active ? "page" : undefined}
          aria-label={`${nameOf(s)}，${state === "asks" ? askSpoken() : STATE_WORDS[state]}${toldWords}${hasSessionDraft(s) ? "，草稿" : ""}`}
          onClick={() => onView({ kind: "session", id: s.id })}
          className={cn(
            "flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            parentTold && "py-1",
            active
              ? "bg-selected text-text"
              : muted
                ? "text-tertiary hover:bg-hover hover:text-text active:bg-selected"
                : state === "unseen"
                  ? "text-text hover:bg-hover active:bg-selected"
                  : "text-secondary hover:bg-hover hover:text-text active:bg-selected",
          )}
        >
          <StatusMark state={iStateToMark(state)} leading />
          {parentTold ? (
            <span className="flex min-w-0 flex-1 flex-col">
              <span data-row-title="" className={cn("truncate", (active || state === "unseen") && "font-medium")}>
                {nameOf(s)}
              </span>
              <ParentToldNote session={s} compact truncate />
            </span>
          ) : (
            <span data-row-title="" className={cn("min-w-0 flex-1 truncate", (active || state === "unseen") && "font-medium")}>
              {nameOf(s)}
            </span>
          )}
          {hasSessionDraft(s) ? <DraftMark /> : null}
        </button>
      </li>
    );
  };

  const renderSoloBranch = (group: MachineGroup) => {
    if (group.solo.length === 0) return null;
    const key = soloBranchKey(group.key);
    const holdsOpen = group.solo.some((s) => s.id === selectedSessionId);
    const open = machineExpansion.isExpanded(key, holdsOpen);
    const { state, asks } = soloBranchState(hub, group.solo);
    const spoken = [
      "其他会话",
      `${group.solo.length} 个会话`,
      !open && asks > 0 ? askSpoken(asks) : "",
      !open && state !== "idle" && state !== "asks" ? STATE_WORDS[state] : "",
    ].filter(Boolean);
    return (
      <li key="solo" className="flex flex-col" data-solo-branch={group.key}>
        <button
          type="button"
          data-solo-toggle={group.key}
          aria-expanded={open}
          aria-label={spoken.join("，")}
          onClick={() => machineExpansion.toggle(key, holdsOpen)}
          className={cn(
            "mx-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md pl-2 text-left text-base outline-none select-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            group.online ? "text-text" : "text-secondary",
          )}
        >
          <SoloAvatar size="xs" leading />
          <span data-row-title="" className="min-w-0 flex-1 truncate font-medium">其他会话</span>
          {!open && asks > 0 ? (
            <span className="shrink-0 text-xs text-secondary tabular-nums">{asks}</span>
          ) : (
            <span className="shrink-0 text-xs text-tertiary tabular-nums">{group.solo.length}</span>
          )}
          {!open && state !== "idle" ? <StatusMark state={iStateToMark(state)} slot={false} /> : null}
          <span aria-hidden className="mr-1 flex size-ctl-xs shrink-0 items-center justify-center text-tertiary">
            <span className={cn("inline-flex transition-transform duration-fast ease-standard", open && "rotate-90")}>
              <ForwardIcon className="size-3.5" />
            </span>
          </span>
        </button>
        {open ? (
          <ul aria-label={`${group.label} 的其他会话`} className="mt-0.5 mr-2 mb-1 ml-6 flex flex-col gap-0.5 border-l border-border pl-2">
            {group.solo.map((s) => renderSolo(s, !group.online))}
          </ul>
        ) : null}
      </li>
    );
  };

  const renderOtherMachine = (group: MachineGroup) => {
    const holdsCurrent =
      group.repos.some((repo) => expanded[repo.key] || (view.kind === "project" && view.key === repo.key))
      || group.solo.some((session) => session.id === selectedSessionId);
    // Design-system 7.4: other computers stay collapsed by default unless holding the active view.
    const isExpanded = machineExpansion.isExpanded(group.key, holdsCurrent);
    return (
      <section
        key={group.key}
        aria-label={group.label}
        data-machine-group={group.key}
        data-machine-offline={group.online ? undefined : ""}
        className="flex flex-col"
      >
        <button
          type="button"
          data-machine-toggle={group.key}
          data-list-row=""
          aria-expanded={isExpanded}
          aria-label={`${group.label}，${group.online ? `${group.projectCount} 个项目` : "离线"}${group.waitingCount ? `，${group.waitingCount} 项待处理` : ""}，${isExpanded ? "收起" : "展开"}`}
          onClick={() => machineExpansion.toggle(group.key, holdsCurrent)}
          className={cn(
            "mx-2 flex min-h-ctl-row items-center gap-2 rounded-md px-2 text-left text-sm outline-none select-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            group.online ? "text-text" : "text-tertiary",
          )}
        >
          <span data-row-leading="mark" aria-hidden className="inline-grid size-4 shrink-0 place-items-center text-tertiary">
            <span className={cn("inline-flex transition-transform duration-fast ease-standard", isExpanded && "rotate-90")}>
              <ForwardIcon className="size-3" />
            </span>
          </span>
          <StatusMark state={group.online ? "online" : "offline"} slot={false} />
          <span data-row-title="" className="min-w-0 flex-1 truncate font-medium">{group.label}</span>
          {group.waitingCount > 0 ? (
            <span className="inline-flex shrink-0 items-center gap-1 text-xs text-secondary tabular-nums">
              <StatusMark state="needs" slot={false} />
              <span>{`${group.waitingCount}`}</span>
            </span>
          ) : group.online && group.runningCount > 0 ? (
            <span className="shrink-0 text-xs text-secondary tabular-nums">{`${group.runningCount} 个工作中`}</span>
          ) : !group.online ? (
            <span className="shrink-0 text-xs text-tertiary">离线</span>
          ) : null}
        </button>
        {isExpanded ? (
          group.repos.length > 0 || group.solo.length > 0 ? (
            <ul aria-label={`${group.label} 的项目`} className="flex flex-col gap-0.5">
              {group.repos.map((repo) => renderProject(repo, !group.online))}
              {renderSoloBranch(group)}
            </ul>
          ) : (
            <p className="px-4 py-1 text-xs text-tertiary">{group.online ? "还没有项目" : "离线"}</p>
          )
        ) : null}
      </section>
    );
  };

  const pinnedLabel = pinnedGroup
    ? overviewSelection.isLocal
      ? `本机 · ${pinnedGroup.name}`
      : pinnedGroup.label
    : "本机";

  return (
    <nav
      aria-label={`${NAMES.superAgent}、项目和设置`}
      data-desktop-sidebar=""
      className="flex h-full w-62 shrink-0 flex-col overflow-hidden rounded-lg border-hairline border-border bg-surface shadow-card"
    >
      <SpaceSwitcher variant="rail" />
      <div className="flex shrink-0 items-center gap-1 px-2 pt-2 pb-1">
        <Tooltip label={hiddenFk ? `${NAMES.superAgent} · 在电脑上运行，认不出窗格（${MOD}J 来回切）` : `${NAMES.superAgent}（${MOD}J 来回切）`}>
          <button
            type="button"
            data-fire-keeper-row=""
            aria-current={view.kind === "fire-keeper" ? "page" : undefined}
            aria-label={hiddenFk ? `${NAMES.superAgent}，在电脑上运行，认不出窗格` : undefined}
            onClick={() => onView({ kind: "fire-keeper" })}
            className={cn(
              "flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-base font-medium text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
              hiddenFk && "py-1",
              view.kind === "fire-keeper" ? "bg-selected" : "hover:bg-hover active:bg-selected",
            )}
          >
            <FireKeeperAvatar size="xs" />
            {hiddenFk ? (
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate font-medium">{NAMES.superAgent}</span>
                <span className="truncate text-xs font-normal text-secondary">在电脑上运行，认不出窗格</span>
              </span>
            ) : (
              <span className="min-w-0 flex-1 truncate">{NAMES.superAgent}</span>
            )}
            {runningFk && hasSessionDraft(runningFk) ? (
              <DraftMark />
            ) : fkState !== "idle" && fkState !== "ended" ? (
              <StatusMark state={iStateToMark(fkState)} slot={false} />
            ) : null}
          </button>
        </Tooltip>
        {onNewSession ? <IconButton icon={AddIcon} size="sm" variant="ghost" label="新建任务" hint={`${MOD}N`} onClick={onNewSession} /> : null}
      </div>
      <ScrollArea
        aria-label="项目列表"
        className="min-h-0 flex-1"
        viewportClassName="*:min-w-0! *:w-full"
        edgeFade
        fadeFrom="surface"
      >
        <div className="pb-3">
          <SidebarNeedYou
            activeSessionId={activeNeedYouId}
            activeBoardId={view.kind === "board" ? view.id : undefined}
            onSelect={(item) => (onJumpAsk ? onJumpAsk(item) : onView({ kind: "session", id: item.session.id }))}
            onSelectBoard={(id) => onView({ kind: "board", id })}
            onOpenDecision={onOpenDecision}
          />

          <section aria-label="项目" className="flex flex-col">
            <section
              aria-label={pinnedLabel}
              data-machine-group={pinnedGroup?.key ?? "local"}
              data-machine-local={overviewSelection.isLocal ? "true" : undefined}
              data-machine-offline={overviewSelection.daemonOffline || (pinnedGroup && !pinnedGroup.online) ? "" : undefined}
              className="flex flex-col pt-2"
            >
              <div className="flex items-center gap-1 pr-2">
                <button
                  type="button"
                  data-local-nav=""
                  aria-label={pinnedGroup ? `${pinnedLabel}，打开总览` : "本机总览"}
                  aria-current={view.kind === "local" ? "page" : undefined}
                  onClick={() => onView({ kind: "local" })}
                  className={cn(
                    "mx-2 flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-xs font-medium outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                    view.kind === "local"
                      ? "bg-selected text-text"
                      : overviewSelection.daemonOffline || (pinnedGroup && !pinnedGroup.online)
                        ? "text-tertiary hover:bg-hover hover:text-text"
                        : "text-secondary hover:bg-hover hover:text-text",
                  )}
                >
                  <StatusMark state={pinnedGroup ? (pinnedGroup.online ? "online" : "offline") : "offline"} slot={false} />
                  <span className="min-w-0 flex-1 truncate">{pinnedLabel}</span>
                  {pinnedRunningCount > 0 ? (
                    <span className="shrink-0 text-tertiary tabular-nums">{`${pinnedRunningCount} 个工作中`}</span>
                  ) : null}
                </button>
                {onAddProject ? <IconButton icon={AddIcon} size="sm" variant="ghost" label="添加项目" onClick={onAddProject} /> : null}
              </div>

              {(pinnedGroup && (pinnedGroup.repos.length > 0 || pinnedGroup.solo.length > 0)) || pinnedWslGroups.length > 0 ? (
                <>
                  {pinnedGroup && (pinnedGroup.repos.length > 0 || pinnedGroup.solo.length > 0) ? (
                    <ul aria-label={`${pinnedLabel} 的项目`} className="mt-0.5 flex flex-col gap-0.5">
                      {pinnedGroup.repos.map((repo) => renderProject(repo, !pinnedGroup.online))}
                      {renderSoloBranch(pinnedGroup)}
                    </ul>
                  ) : null}
                  {pinnedWslGroups.map((wslGroup) => (
                    <div
                      key={wslGroup.key}
                      data-machine-group={wslGroup.key}
                      data-machine-local={overviewSelection.isLocal ? "true" : undefined}
                      className="mt-1 flex flex-col"
                    >
                      <h3 className="px-4 py-1 text-2xs font-medium text-tertiary">
                        {pinnedWslGroups.length > 1 && wslGroup.wsl ? `WSL (${wslGroup.wsl})` : "WSL"}
                      </h3>
                      {wslGroup.repos.length > 0 || wslGroup.solo.length > 0 ? (
                        <ul aria-label={`${wslGroup.label} 的项目`} className="flex flex-col gap-0.5">
                          {wslGroup.repos.map((repo) => renderProject(repo, !wslGroup.online))}
                          {renderSoloBranch(wslGroup)}
                        </ul>
                      ) : null}
                    </div>
                  ))}
                </>
              ) : (
                <div className="flex flex-col items-start gap-2 px-4 py-1.5">
                  <p className="text-xs text-tertiary">
                    {overviewSelection.daemonOffline ? "本机服务离线" : "还没有项目"}
                  </p>
                  {!overviewSelection.daemonOffline && onAddProject ? (
                    <Button variant="secondary" size="sm" onClick={onAddProject}>
                      添加项目
                    </Button>
                  ) : null}
                </div>
              )}
            </section>

            {otherGroups.length > 0 ? (
              <section data-list="其他电脑" aria-label="其他电脑" className="flex flex-col pt-2">
                <div className="px-4 pb-2">
                  <Separator />
                </div>
                <h2 className="px-4 pt-1 pb-1 text-xs font-medium text-secondary">其他电脑</h2>
                <div className="flex flex-col gap-0.5">
                  {otherGroups.map(renderOtherMachine)}
                </div>
              </section>
            ) : null}
          </section>

          {sidebarBoards.length > 0 ? (
            <section aria-label="看板" className="pt-2">
              <div className="px-4 pb-2">
                <Separator />
              </div>
              <h2 className="px-4 pt-1 pb-1 text-xs font-medium text-secondary">看板</h2>
              <ul className="flex flex-col gap-0.5">
                {sidebarBoards.map((board) => {
                  const active = view.kind === "board" && view.id === board.id;
                  const label = boardEntryTitle(board);
                  return (
                    <li key={board.id} className="flex">
                      <button
                        type="button"
                        data-tree-board={board.id}
                        aria-current={active ? "page" : undefined}
                        aria-label={`${label}，打开看板`}
                        onClick={() => onView({ kind: "board", id: board.id })}
                        className={cn(
                          "mx-2 flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm font-medium text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                          active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                        )}
                      >
                        <span data-row-leading="mark" aria-hidden className="inline-grid size-4 shrink-0 place-items-center text-secondary">
                          <BoardIcon className="size-3.5" />
                        </span>
                        <span data-row-title="" className="min-w-0 flex-1 truncate">{label}</span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ) : null}
        </div>
      </ScrollArea>
      <div className="flex shrink-0 border-t-hairline border-border py-2">
        <button
          type="button"
          aria-current={view.kind === "settings" ? "page" : undefined}
          onClick={() => onView({ kind: "settings" })}
          className={cn(navRow, view.kind === "settings" ? "bg-selected" : "hover:bg-hover active:bg-selected")}
        >
          <span aria-hidden className="inline-grid size-4 shrink-0 place-items-center text-secondary">
            <SettingsIcon className="size-4" />
          </span>
          <span className="min-w-0 flex-1 truncate">设置</span>
        </button>
      </div>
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
    </nav>
  );
}
