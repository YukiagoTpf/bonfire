import { useState } from "react";

import { fireKeeperForList } from "@/model/home";
import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canRemoveProject } from "@/model/removeProject";
import { hasSessionDraft, projectById } from "@/model/selectors";
import { hasParentToldTrouble, isLiveOrUserTroubled, parentToldLabel, stalledParentToldText } from "@/model/trouble";
import type { ProjectView } from "@/model/types";
import { SpaceSwitcher } from "@/spaces";
import { useMachineExpansion } from "@/spaces/useMachineExpansion";
import { ProjectAvatar, SoloAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { boardEntryTitle } from "@/screens/board/boardState";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "@/screens/project/ProjectDialogs";
import { AddIcon, BoardIcon, ForwardIcon, SettingsIcon } from "@/ui/icons";
import { Button } from "@/ui/Button";
import { IconButton } from "@/ui/IconButton";
import { ContextMenu } from "@/ui/Menu";
import { ScrollArea } from "@/ui/ScrollArea";
import { Separator } from "@/ui/Separator";
import { Tooltip } from "@/ui/Tooltip";

import { DraftMark } from "../DraftMark";
import { ParentToldNote } from "../../session/TroubleNotice";
import { nameOf } from "../layoutH/names";
import { askSpoken, type NeedYouItem } from "../layoutH/useAsks";
import { NeedYouList } from "../NeedYouList";
import { MOD } from "./keys";
import {
  machineGroupsOf,
  projectTreeAskCount,
  projectTreeState,
  sessionState,
  soloBranchKey,
  soloBranchState,
  soloSessionsOf,
  treeReposOf,
  type MachineGroup,
  type Repo,
} from "./model";
import type { StartPageSeed } from "../start/StartPage";
import type { StartRole } from "../start/startPrefs";
import { STATE_WORDS, StateMark } from "./StateMark";

/** Which thing the main area shows in layout I. */
export type View =
  | { kind: "fire-keeper" }
  | { kind: "start"; seed?: StartPageSeed }
  | { kind: "project"; key: string; smithId?: string }
  | { kind: "session"; id: string }
  | { kind: "board"; id: string; sessionId?: string }
  | { kind: "settings" };

const navRow =
  "mx-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-base text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45";

/**
 * Layout I's project tree sidebar, 224 px (IA-1 UPDATE):
 * - Fire Keeper + 「新建会话」 (+) at the top.
 * - 「需要你 N」: every conversation waiting for an answer, clicking jumps to its question.
 * - 「项目」: computer groups; in each, one row per project (click opens Keeper chat, chevron toggles
 *   nested Leaders + 「已完成 N」), then one 「独行」 row folding that computer's solo sessions.
 * - 「设置」 pinned at the bottom.
 */
export function RepoSidebar({
  view,
  expanded: controlledExpanded,
  onToggleProject,
  onView,
  onJumpAsk,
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
  const machineGroups = machineGroupsOf(hub, projects, soloSessions, local?.machineId);
  const machineExpansion = useMachineExpansion(local?.spaceId);
  const idleBoards = hub.boards.filter((b) => b.waiting === 0);
  const runningFk = fireKeeperForList(hub);
  const selectedSessionId = view.kind === "session" ? view.id : view.kind === "board" ? view.sessionId : undefined;
  const activeNeedYouId =
    selectedSessionId ??
    (view.kind === "project" ? projects.find((r) => r.key === view.key)?.smith?.id : undefined);

  const renderProject = (repo: Repo, muted = false) => {
    const liveLeaders = repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l));
    const endedLeaders = repo.leaders.filter((l) => !isLiveOrUserTroubled(hub, l));
    const hasChildren = liveLeaders.length > 0 || endedLeaders.length > 0;
    const isExpanded = hasChildren && Boolean(expanded[repo.key]);
    const isAsking = projectTreeState(hub, repo) === "asks";
    const askCount = isAsking ? projectTreeAskCount(hub, repo) : 0;
    const hasSmithDraft = Boolean(repo.smith && hasSessionDraft(repo.smith));
    const current = view.kind === "project" && view.key === repo.key;
    const canonical = hub.hub.caps.ledger ? projectById(hub, repo.projectId) : undefined;
    const repoAvatar = projectById(hub, repo.projectId)?.repoAvatar;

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
            <span data-row-title="" className="truncate">{repo.project}</span>
            <span className={cn("truncate text-xs", muted ? "text-tertiary" : "text-secondary")}>{repo.where}</span>
          </span>
        ) : (
          <span data-row-title="" className="min-w-0 flex-1 truncate">{repo.project}</span>
        )}
        {hasSmithDraft ? <DraftMark /> : null}
        {isExpanded ? null : (
          <>
            {liveLeaders.length > 0 ? (
              <span className="shrink-0 text-xs text-tertiary tabular-nums">{liveLeaders.length}</span>
            ) : null}
            {isAsking ? <StateMark state="asks" slot={false} /> : null}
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
        {isExpanded ? (
          <ul aria-label={`${repo.project} 的任务`} className="mt-0.5 mr-2 mb-1 ml-6 flex flex-col gap-0.5 border-l border-border pl-2">
            {liveLeaders.map((l) => {
              const state = sessionState(hub, l);
              const active = selectedSessionId === l.id;
              const parentTold = hasParentToldTrouble(hub, l) ? l.trouble : undefined;
              const toldWords = parentTold
                ? `，${stalledParentToldText(Math.max(0, hub.now - parentTold.sinceMs), parentToldLabel(hub, l))}`
                : "";
              return (
                <li key={l.id} className="flex">
                  <button
                    type="button"
                    data-tree-session={l.id}
                    aria-current={active ? "page" : undefined}
                    aria-label={`${nameOf(l)}，${state === "asks" ? askSpoken() : STATE_WORDS[state]}${toldWords}${hasSessionDraft(l) ? "，草稿" : ""}`}
                    onClick={() => onView({ kind: "session", id: l.id })}
                    className={cn(
                      "flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-sm outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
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
                    <StateMark state={state} leading />
                    {parentTold ? (
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span data-row-title="" className="truncate">{nameOf(l)}</span>
                        <ParentToldNote session={l} compact truncate />
                      </span>
                    ) : (
                      <span data-row-title="" className={cn("min-w-0 flex-1 truncate", state === "unseen" && "font-medium")}>{nameOf(l)}</span>
                    )}
                    {hasSessionDraft(l) ? <DraftMark /> : null}
                  </button>
                </li>
              );
            })}
            {endedLeaders.length > 0 ? (
              <EndedTreeLeaders
                leaders={endedLeaders}
                selectedId={selectedSessionId}
                onOpen={(id) => onView({ kind: "session", id })}
              />
            ) : null}
          </ul>
        ) : null}
      </li>
    );
  };

  const renderSolo = (s: (typeof soloSessions)[number], muted = false) => {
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
            "flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-sm outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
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
          <StateMark state={state} leading />
          {parentTold ? (
            <span className="flex min-w-0 flex-1 flex-col">
              <span data-row-title="" className="truncate">{nameOf(s)}</span>
              <ParentToldNote session={s} compact truncate />
            </span>
          ) : (
            <span data-row-title="" className={cn("min-w-0 flex-1 truncate", state === "unseen" && "font-medium")}>{nameOf(s)}</span>
          )}
          {hasSessionDraft(s) ? <DraftMark /> : null}
        </button>
      </li>
    );
  };

  // One row like a project's (docs/layout.md 12.1): this computer's solo sessions fold under it, closed until
  // opened (remembered per computer and space) or holding the open session; folded, it rolls up their state.
  const renderSoloBranch = (group: MachineGroup) => {
    if (group.solo.length === 0) return null;
    const key = soloBranchKey(group.key);
    const holdsOpen = group.solo.some((s) => s.id === selectedSessionId);
    const open = machineExpansion.isExpanded(key, holdsOpen);
    const { state, asks } = soloBranchState(hub, group.solo);
    const spoken = [
      "独行",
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
          <span data-row-title="" className="min-w-0 flex-1 truncate">独行</span>
          {/* Folded and someone waits: 「N 等你」 takes the count's place, so two numbers never sit side by side. */}
          {!open && asks > 0 ? (
            <span className="shrink-0 text-xs text-waiting-text tabular-nums">{asks} 等你</span>
          ) : (
            <span className="shrink-0 text-xs text-tertiary tabular-nums">{group.solo.length}</span>
          )}
          {!open && state !== "idle" ? <StateMark state={state} slot={false} /> : null}
          <span aria-hidden className="mr-1 flex size-ctl-xs shrink-0 items-center justify-center text-tertiary">
            <span className={cn("inline-flex transition-transform duration-fast ease-standard", open && "rotate-90")}>
              <ForwardIcon className="size-3.5" />
            </span>
          </span>
        </button>
        {open ? (
          <ul aria-label={`${group.label} 的独行会话`} className="mt-0.5 mr-2 mb-1 ml-6 flex flex-col gap-0.5 border-l border-border pl-2">
            {group.solo.map((s) => renderSolo(s, !group.online))}
          </ul>
        ) : null}
      </li>
    );
  };

  const renderMachineGroup = (group: MachineGroup, index: number) => {
    const fallbackExpanded = group.local
      || (!local?.machineId && index === 0)
      || group.repos.some((repo) => expanded[repo.key] || (view.kind === "project" && view.key === repo.key))
      || group.solo.some((session) => session.id === selectedSessionId);
    const isExpanded = machineExpansion.isExpanded(group.key, fallbackExpanded);
    const label = group.local ? `本机 · ${group.label}` : group.label;
    return (
      <section
        key={group.key}
        aria-label={label}
        data-machine-group={group.key}
        data-machine-offline={group.online ? undefined : ""}
        className="flex flex-col"
      >
        <button
          type="button"
          data-machine-toggle={group.key}
          data-list-row=""
          aria-expanded={isExpanded}
          aria-label={`${label}，${group.projectCount} 个项目${group.waitingCount ? `，${group.waitingCount} 件等你` : ""}，${isExpanded ? "收起" : "展开"}`}
          onClick={() => machineExpansion.toggle(group.key, fallbackExpanded)}
          className={cn(
            "mx-2 mt-1 flex min-h-ctl-sm items-center gap-1.5 rounded-md px-2 text-left text-xs outline-none select-none hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            group.online ? "text-secondary" : "text-tertiary",
          )}
        >
          <span data-row-leading="" aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast ease-standard", isExpanded && "rotate-90")}>
            <ForwardIcon className="size-3" />
          </span>
          <span data-row-title="" className="min-w-0 flex-1 truncate font-medium">{label}</span>
          <span className="shrink-0 tabular-nums text-tertiary">{group.projectCount} 个项目</span>
          {group.waitingCount > 0 ? (
            <span className="shrink-0 rounded-full bg-badge px-1.5 text-2xs font-medium text-on-badge tabular-nums">
              {group.waitingCount} 等你
            </span>
          ) : null}
        </button>
        {isExpanded && (group.repos.length > 0 || group.solo.length > 0) ? (
          <ul className="flex flex-col gap-0.5">
            {group.repos.map((repo) => renderProject(repo, !group.online))}
            {renderSoloBranch(group)}
          </ul>
        ) : null}
      </section>
    );
  };

  return (
    <nav aria-label={`${NAMES.superAgent}、项目和设置`} className="flex h-full w-56 shrink-0 flex-col border-r border-border bg-surface-sunken">
      <SpaceSwitcher variant="rail" />
      <div className="flex h-11 shrink-0 items-center gap-1 pr-2">
        <Tooltip label={`${NAMES.superAgent}（${MOD}J 来回切）`}>
          <button
            type="button"
            aria-current={view.kind === "fire-keeper" ? "page" : undefined}
            onClick={() => onView({ kind: "fire-keeper" })}
            className={cn(
              "ml-2 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-base text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
              view.kind === "fire-keeper" ? "bg-selected" : "hover:bg-hover active:bg-selected",
            )}
          >
            <FireKeeperAvatar size="sm" />
            <span className="min-w-0 flex-1 truncate">{NAMES.superAgent}</span>
            {runningFk && hasSessionDraft(runningFk) ? <DraftMark /> : null}
          </button>
        </Tooltip>
        {onNewSession ? <IconButton icon={AddIcon} size="sm" variant="ghost" label="新建会话" hint={`${MOD}N`} onClick={onNewSession} /> : null}
      </div>
      <ScrollArea
        aria-label="项目列表"
        className="min-h-0 flex-1"
        viewportClassName="*:min-w-0! *:w-full"
        edgeFade
        fadeFrom="sunken"
      >
        <div className="pb-3">
          <NeedYouList
            variant="tree"
            activeSessionId={activeNeedYouId}
            activeBoardId={view.kind === "board" ? view.id : undefined}
            onSelect={(item) => (onJumpAsk ? onJumpAsk(item) : onView({ kind: "session", id: item.session.id }))}
            onSelectBoard={(id) => onView({ kind: "board", id })}
          />
          <section data-list="Machine groups" aria-label="项目">
            <div className="flex items-center justify-between gap-2 pt-4 pb-1 pr-2">
              <h2 className="px-4 text-xs font-medium text-secondary">项目</h2>
              {onAddProject ? <IconButton icon={AddIcon} size="sm" variant="ghost" label="添加项目" onClick={onAddProject} /> : null}
            </div>
            {machineGroups.length > 0 ? (
              machineGroups.map(renderMachineGroup)
            ) : (
              <div className="flex flex-col items-start gap-2 px-4 py-1">
                <p className="text-xs text-tertiary">还没有项目</p>
                {onAddProject ? (
                  <Button variant="secondary" size="sm" onClick={onAddProject}>
                    添加项目
                  </Button>
                ) : null}
              </div>
            )}
          </section>
          {idleBoards.length > 0 ? (
            <section aria-label="看板" className="pt-2">
              <div className="px-4 pb-2">
                <Separator />
              </div>
              <h2 className="px-4 pt-1 pb-1 text-xs font-medium text-secondary">看板</h2>
              <ul className="flex flex-col gap-0.5">
                {idleBoards.map((board) => {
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
                          "mx-2 flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm text-text outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                          active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                        )}
                      >
                        <BoardIcon data-row-leading="" aria-hidden className="size-3.5 shrink-0 text-secondary" />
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
      <div className="flex shrink-0 border-t border-border py-2">
        <button
          type="button"
          aria-current={view.kind === "settings" ? "page" : undefined}
          onClick={() => onView({ kind: "settings" })}
          className={cn(navRow, view.kind === "settings" ? "bg-selected" : "hover:bg-hover active:bg-selected")}
        >
          <SettingsIcon aria-hidden className="size-4 shrink-0 text-secondary" />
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

function EndedTreeLeaders({
  leaders,
  selectedId,
  onOpen,
}: {
  leaders: ReturnType<typeof soloSessionsOf>;
  selectedId?: string;
  onOpen: (id: string) => void;
}) {
  const hasSelected = Boolean(selectedId && leaders.some((l) => l.id === selectedId));
  const [open, setOpen] = useState(hasSelected);
  if (hasSelected && !open) setOpen(true);

  return (
    <li className="flex flex-col">
      <div className="flex">
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
          className="flex min-h-ctl-xs min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-xs text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          <span
            data-row-leading=""
            aria-hidden
            className={cn("inline-flex size-2.5 shrink-0 items-center justify-center transition-transform duration-fast ease-standard", open && "rotate-90")}
          >
            <ForwardIcon className="size-2.5 text-tertiary" />
          </span>
          <span data-row-title="" className="tabular-nums">{`已完成 ${leaders.length}`}</span>
        </button>
      </div>
      {open ? (
        <ul aria-label="已完成的 Leader" className="mt-0.5 ml-3 flex flex-col gap-0.5 border-l border-border pl-1.5">
          {leaders.map((l) => {
            const active = selectedId === l.id;
            return (
              <li key={l.id} className="flex">
                <button
                  type="button"
                  data-tree-session={l.id}
                  aria-current={active ? "page" : undefined}
                  aria-label={`${nameOf(l)}，已结束${hasSessionDraft(l) ? "，草稿" : ""}`}
                  onClick={() => onOpen(l.id)}
                  className={cn(
                    "flex min-h-ctl-sm min-w-0 flex-1 cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-xs text-secondary outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                    active ? "bg-selected text-text" : "hover:bg-hover hover:text-text active:bg-selected",
                  )}
                >
                  <StateMark state="ended" leading />
                  <span data-row-title="" className="min-w-0 flex-1 truncate">{nameOf(l)}</span>
                  {hasSessionDraft(l) ? <DraftMark /> : null}
                </button>
              </li>
            );
          })}
        </ul>
      ) : null}
    </li>
  );
}
