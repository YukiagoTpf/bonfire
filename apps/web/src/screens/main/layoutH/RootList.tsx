import { use, useLayoutEffect, useRef, useState } from "react";

import { ago } from "@/model/format";
import { fireKeeperForList } from "@/model/home";
import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { canRemoveProject } from "@/model/removeProject";
import { hasSessionDraft, lastWords, projectById } from "@/model/selectors";
import { hasUserTrouble, isLiveOrUserTroubled } from "@/model/trouble";
import type { HubSnapshot, ProjectView } from "@/model/types";
import { SpaceSwitcher, useActiveSpace, useSpaces } from "@/spaces";
import { useMachineExpansion } from "@/spaces/useMachineExpansion";
import { ProjectAvatar, SoloAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AddIcon, AskKeeperIcon, BoardIcon, ForwardIcon, SettingsIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { ContextMenu } from "@/ui/Menu";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";

import { BoardEntryRow } from "../../board/BoardEntryRow";
import { boardEntryTitle, boardsWaitingTotal } from "../../board/boardState";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "../../project/ProjectDialogs";
import { PairRequestCards } from "../PairRequests";
import { DraftMark } from "../DraftMark";
import {
  machineGroupsOf,
  projectTreeState,
  runningLeaders,
  soloBranchKey,
  soloBranchState,
  soloSessionsOf,
  treeReposOf,
  type MachineGroup,
  type Repo,
} from "../layoutI/model";
import { STATE_WORDS, StateMark } from "../layoutI/StateMark";
import { ConnectionLine, type OpenSession, type Place } from "../parts";
import { PlatformSettings } from "../platformSettings";
import type { StartRole } from "../start/startPrefs";
import { fleetLine } from "./FireKeeperPage";
import "./safeArea.css";
import { SoloRow, type AskControls } from "./rows";
import { askSpoken, needYouItems, partitionNeedYou, type NeedYouItem } from "./useAsks";
import { BatchInterruptedNotice, TroubleText } from "../../session/TroubleNotice";
import { useScreenScroll } from "./useScreenScroll";
import { useScrollEdgeKey } from "./useScrollEdge";

const SHOW_SOLO_LIMIT = 6;

/** No sessions anywhere except the Fire Keeper. */
export function nothingAtAll(hub: HubSnapshot): boolean {
  return hub.sessions.every((s) => s.role === "super" || s.role === "worker" || !isLiveOrUserTroubled(hub, s));
}

/** Empty hub prompt (ui-guidelines 5.1, 1.6). */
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
            <Button variant="secondary" onClick={onAddProject}>
              添加项目
            </Button>
          ) : null}
        </div>
      }
    />
  );
}

/**
 * Root list screen for Phone (< 600 px) and Fold left pane (600–1100 px):
 * - Large title (「Bonfire」 or active space name) + sticky compact bar on scroll
 * - Nav actions: 派活, 新建会话 (owner), 管理/设置
 * - Sections in hairline-free inset groups:
 *   1. Fire Keeper (avatar + last line)
 *   2. 需要你 (red ring + title + 「project · question」, tap = jump to question)
 *   3. 项目 by computer: project rows (avatar + name + 「N 个任务在跑」 or 空闲, tap = Project screen),
 *      then one 「独行」 row folding that computer's solo sessions in place (past 6: 「全部 N 个」)
 */
export function RootList({
  asks,
  focus,
  variant = "phone",
  selectedFireKeeper = false,
  selectedSessionId,
  selectedProjectKey,
  selectedBoardId,
  onOpenFireKeeper,
  onJumpAsk,
  onOpenProject,
  onProjectRemoved,
  onOpenSession,
  onOpenSolo,
  onOpenBoard,
  onDispatch,
  onNewSession,
  onStartProject,
  onAddProject,
  onManage,
  onOpenPlugins,
}: {
  asks: AskControls;
  focus?: Place["rootFocus"];
  variant?: "phone" | "fold";
  selectedFireKeeper?: boolean;
  selectedSessionId?: string;
  selectedProjectKey?: string;
  selectedBoardId?: string;
  onOpenFireKeeper: () => void;
  onJumpAsk: (item: NeedYouItem) => void;
  onOpenProject: (repo: Repo) => void;
  onProjectRemoved?: (projectId: string) => void;
  onOpenSession: OpenSession;
  onOpenSolo: () => void;
  onOpenBoard?: (boardId: string) => void;
  onDispatch: () => void;
  onNewSession?: () => void;
  onStartProject?: (projectId: string, role: StartRole) => void;
  onAddProject?: () => void;
  onManage: () => void;
  onOpenPlugins: () => void;
}) {
  const hub = useHub();
  const platform = use(PlatformSettings);
  const local = useLocalMachine();
  const localMachine = local?.machineId;
  const activeSpace = useActiveSpace();
  const spaces = useSpaces();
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

  const runningFk = fireKeeperForList(hub);
  const needYou = needYouItems(hub);
  const needYouEntries = partitionNeedYou(needYou, hub);
  const waitingBoards = hub.boards.filter((b) => b.waiting > 0);
  const idleBoards = hub.boards.filter((b) => b.waiting === 0);
  const waitingCount = needYouEntries.length + boardsWaitingTotal(waitingBoards);
  const repos = treeReposOf(hub, localMachine);
  const soloSessions = soloSessionsOf(hub, localMachine);
  const machineGroups = machineGroupsOf(hub, repos, soloSessions, localMachine);
  const machineExpansion = useMachineExpansion(local?.spaceId ?? activeSpace?.id);

  const isOwner = hub.hub.role === "owner";
  const hasLedger = hub.hub.caps.ledger;
  const fkLast = runningFk ? lastWords(hub, runningFk.id) || runningFk.brief?.now : undefined;
  const fleet = fleetLine(hub);
  const fkTroubled = Boolean(runningFk && hasUserTrouble(hub, runningFk));
  const fkSubtitle = runningFk ? (
    fkTroubled && runningFk.trouble ? (
      <span className="text-waiting-text">
        <TroubleText trouble={runningFk.trouble} />
      </span>
    ) : runningFk.attention === "working" ? (
      <StateLabel tone="working">{runningFk.activity || "正在回复"}</StateLabel>
    ) : (
      fkLast || fleet || `随手记、问问题，由你确认后转交给 ${NAMES.keeperWord}`
    )
  ) : hasLedger && isOwner ? (
    "还没有开启，点这里开启"
  ) : (
    fleet || "随手记、问问题"
  );

  const navCompact = variant === "fold";
  const [menuTarget, setMenuTarget] = useState<{ project: ProjectView; sheet: Exclude<ProjectActionSheet, null> } | null>(null);
  const activeMenuProject = menuTarget ? projectById(hub, menuTarget.project.id) : undefined;

  const renderRepoRow = (repo: Repo, muted = false) => {
    const runningCount = runningLeaders(repo);
    const liveKeeper = repo.smith ?? repo.smiths?.[0];
    const hasDraft = Boolean(liveKeeper && hasSessionDraft(liveKeeper));
    const treeState = projectTreeState(hub, repo);
    const repoAvatar = projectById(hub, repo.projectId)?.repoAvatar ?? liveKeeper?.repoAvatar ?? repo.lastSmith?.repoAvatar;
    const statusText =
      runningCount > 0
        ? `${runningCount} 个任务在跑`
        : liveKeeper?.attention === "working"
          ? `${NAMES.keeperWord} 工作中`
          : "空闲";
    const subtitle = repo.where ? `${repo.where} · ${statusText}` : statusText;
    const mark =
      treeState === "asks" || treeState === "error" || treeState === "working" || treeState === "unseen" ? (
        <StateMark state={treeState} />
      ) : undefined;
    const rowMeta =
      hasDraft || mark ? (
        <>
          {hasDraft ? <DraftMark /> : null}
          {mark}
        </>
      ) : undefined;
    const spokenParts = [
      repo.where ?? "",
      statusText,
      treeState === "idle" ? "" : STATE_WORDS[treeState],
      hasDraft ? "草稿" : "",
    ].filter(Boolean);
    const canonical = hub.hub.caps.ledger ? projectById(hub, repo.projectId) : undefined;
    const rowItem = (
      <li data-repo={repo.key}>
        <ListRow
          look="inset"
          size="md"
          muted={muted}
          avatar={<ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size="md" />}
          title={repo.project}
          subtitle={subtitle}
          meta={rowMeta}
          chevron
          selected={selectedProjectKey === repo.key}
          label={`${repo.project}，${spokenParts.join("，")}`}
          onOpen={() => onOpenProject(repo)}
        />
      </li>
    );
    return canonical ? (
      <ContextMenu key={repo.key} trigger={rowItem}>
        <ProjectMenuItems
          project={canonical}
          onStart={onStartProject ? (role) => onStartProject(canonical.id, role) : undefined}
          onRename={() => setMenuTarget({ project: canonical, sheet: "rename" })}
          onRemove={() => setMenuTarget({ project: canonical, sheet: "remove" })}
        />
      </ContextMenu>
    ) : (
      <li key={repo.key} data-repo={repo.key}>
        <ListRow
          look="inset"
          size="md"
          muted={muted}
          avatar={<ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size="md" />}
          title={repo.project}
          subtitle={subtitle}
          meta={rowMeta}
          chevron
          selected={selectedProjectKey === repo.key}
          label={`${repo.project}，${spokenParts.join("，")}`}
          onOpen={() => onOpenProject(repo)}
        />
      </li>
    );
  };

  // One row like a project's (docs/layout.md 12.1): this computer's solo sessions fold under it in place,
  // closed until opened (remembered per computer and space) or holding the selected session.
  const renderSoloBranch = (group: MachineGroup) => {
    if (group.solo.length === 0) return null;
    const key = soloBranchKey(group.key);
    const holdsSelected = group.solo.some((s) => s.id === selectedSessionId);
    const open = machineExpansion.isExpanded(key, holdsSelected);
    const { state, asks: asking, working } = soloBranchState(hub, group.solo);
    const shownSolo = group.solo.length > SHOW_SOLO_LIMIT ? group.solo.slice(0, SHOW_SOLO_LIMIT - 1) : group.solo;
    const status = asking > 0 ? `${asking} 件等你` : working > 0 ? `${working} 个在跑` : "空闲";
    const mark = !open && state !== "idle" ? <StateMark state={state} /> : null;
    const spoken = [
      "独行",
      `${group.solo.length} 个会话`,
      asking > 0 ? askSpoken(asking) : status,
      !open && state !== "idle" && state !== "asks" && state !== "working" ? STATE_WORDS[state] : "",
    ].filter(Boolean);
    return (
      <li key="solo" data-solo-branch={group.key}>
        <ListRow
          look="inset"
          size="md"
          muted={!group.online}
          avatar={<SoloAvatar size="md" />}
          title="独行"
          subtitle={asking > 0 ? <span className="text-waiting-text">{status}</span> : status}
          meta={
            <>
              <span className="text-xs text-tertiary tabular-nums">{group.solo.length}</span>
              {mark}
            </>
          }
          chevron
          expanded={open}
          label={spoken.join("，")}
          onOpen={() => machineExpansion.toggle(key, holdsSelected)}
        />
        {open ? (
          <ul aria-label={`${group.label} 的独行会话`} className="flex flex-col gap-0.5 pt-0.5">
            {shownSolo.map((s) => (
              <li key={s.id}>
                <SoloRow session={s} asks={asks} look="inset" inset muted={!group.online} selected={selectedSessionId === s.id} onOpen={onOpenSession} />
              </li>
            ))}
            {group.solo.length > SHOW_SOLO_LIMIT ? (
              <li>
                <ListRow
                  look="inset"
                  inset
                  muted={!group.online}
                  title={`全部 ${group.solo.length} 个独行会话`}
                  chevron
                  label={`查看全部 ${group.solo.length} 个独行会话`}
                  onOpen={onOpenSolo}
                />
              </li>
            ) : null}
          </ul>
        ) : null}
      </li>
    );
  };

  const renderMachineGroup = (group: MachineGroup, index: number) => {
    const fallbackExpanded = group.local
      || (!localMachine && index === 0)
      || group.repos.some((repo) => repo.key === selectedProjectKey)
      || group.solo.some((session) => session.id === selectedSessionId);
    const expanded = machineExpansion.isExpanded(group.key, fallbackExpanded);
    const label = group.local ? `本机 · ${group.label}` : group.label;
    return (
      <section
        key={group.key}
        aria-label={label}
        data-machine-group={group.key}
        data-machine-offline={group.online ? undefined : ""}
        className="flex flex-col gap-1.5"
      >
        <button
          type="button"
          data-machine-toggle={group.key}
          data-list-row=""
          aria-expanded={expanded}
          aria-label={`${label}，${group.projectCount} 个项目${group.waitingCount ? `，${group.waitingCount} 件等你` : ""}，${expanded ? "收起" : "展开"}`}
          onClick={() => machineExpansion.toggle(group.key, fallbackExpanded)}
          className={cn(
            "flex min-h-ctl-row items-center gap-2 px-1 text-left text-xs font-medium outline-none select-none hover:text-text focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
            group.online ? "text-secondary" : "text-tertiary",
          )}
        >
          <span data-row-leading="" aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast ease-standard", expanded && "rotate-90")}>
            <ForwardIcon className="size-3" />
          </span>
          <span data-row-title="" className="min-w-0 flex-1 truncate">{label}</span>
          <span className="shrink-0 font-normal text-tertiary">{group.projectCount} 个项目</span>
          {group.waitingCount > 0 ? (
            <span className="inline-flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full bg-badge px-1.5 text-2xs font-medium text-on-badge tabular-nums">
              {group.waitingCount} 等你
            </span>
          ) : null}
        </button>
        {expanded && (group.repos.length > 0 || group.solo.length > 0) ? (
          <div className="rounded-lg bg-surface-sunken py-1">
            <ul className="flex flex-col gap-0.5">
              {group.repos.map((repo) => renderRepoRow(repo, !group.online))}
              {renderSoloBranch(group)}
            </ul>
          </div>
        ) : null}
      </section>
    );
  };

  return (
    <div data-root-list="" className="flex h-full min-h-0 flex-col bg-bg">
      <header
        data-safe-top=""
        className={cn(
          "shrink-0 border-b bg-bg transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className="flex h-11 items-center gap-2 px-3">
          <span
            aria-hidden={!edge || undefined}
            className={cn(
              "min-w-0 flex-1 truncate text-base font-medium text-text transition-opacity duration-fast",
              edge ? "opacity-100" : "pointer-events-none opacity-0",
            )}
          >
            {rootTitle}
          </span>
          <div className="flex shrink-0 items-center gap-2">
            <IconButton icon={AskKeeperIcon} size="sm" variant="ghost" label="派活给一个 Keeper" onClick={onDispatch} />
            {onNewSession ? <IconButton icon={AddIcon} size="sm" variant="ghost" label="新建会话" onClick={onNewSession} /> : null}
            <IconButton icon={SettingsIcon} size="sm" variant="ghost" label="管理" onClick={onManage} />
          </div>
        </div>
      </header>

      <div
        ref={scroller}
        onScroll={onScroll}
        onScrollCapture={onScrollCapture}
        data-root-scroller=""
        className="min-h-0 flex-1 overflow-y-auto px-4 pt-1 pb-8"
      >
        <div className={cn("mx-auto flex flex-col gap-6", !navCompact && "max-w-chat")}>
          <div className="flex flex-col gap-2">
            <h1 className="px-1 text-2xl font-medium text-text">{rootTitle}</h1>
            <SpaceSwitcher variant="toolbar" />
          </div>

          {!hub.hub.connected ? (
            <div className="-mx-3">
              <ConnectionLine />
            </div>
          ) : null}

          <HubPluginApprovalNotice onOpen={onOpenPlugins} padded={false} />
          {platform?.rootNotice}
          <PairRequestCards />

          <section aria-label={NAMES.superAgent} data-row={runningFk?.id ?? "fire-keeper"}>
            <div className="rounded-lg bg-surface-sunken py-1">
              <ListRow
                look="inset"
                size="lg"
                avatar={<FireKeeperAvatar size="md" />}
                title={NAMES.superAgent}
                subtitle={fkSubtitle}
                meta={runningFk && hasSessionDraft(runningFk) ? <DraftMark /> : undefined}
                time={runningFk ? ago(runningFk.updatedAt, hub.now) : undefined}
                tone={fkTroubled ? "waiting" : runningFk?.attention === "working" ? "working" : undefined}
                chevron={variant === "phone"}
                selected={selectedFireKeeper}
                label={
                  runningFk
                    ? `${NAMES.superAgent}，${runningFk.attention === "working" ? "正在回复" : fkLast || fleet || "空闲"}${hasSessionDraft(runningFk) ? "，草稿" : ""}`
                    : `${NAMES.superAgent}，还没有开启`
                }
                onOpen={onOpenFireKeeper}
              />
            </div>
          </section>

          {waitingCount > 0 || focus === "needs-you" ? (
            <section aria-label="需要你" className="flex flex-col gap-1.5">
              <div className="flex items-center gap-2 px-1">
                <h2 ref={needsYouHeading} tabIndex={focus === "needs-you" ? -1 : undefined} className="text-xs font-medium text-secondary">需要你</h2>
                <span className="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-badge px-1.5 text-2xs font-medium text-on-badge tabular-nums">
                  {waitingCount}
                </span>
              </div>
              {waitingCount === 0 ? <p className="px-1 text-sm text-secondary">现在没有需要你回答的会话</p> : <div className="rounded-lg bg-surface-sunken py-1">
                <ul className="flex flex-col gap-0.5">
                  {needYouEntries.map((entry) => {
                    if (entry.kind === "batch") {
                      return (
                        <li key={entry.group.key} data-row={entry.group.key} className="py-1">
                          <BatchInterruptedNotice
                            group={entry.group}
                            variant="list"
                            selectedSessionId={selectedSessionId}
                            onSelect={onJumpAsk}
                          />
                        </li>
                      );
                    }
                    const item = entry.item;
                    const active = selectedSessionId === item.session.id;
                    return (
                      <li key={item.session.id} data-row={item.session.id} className="flex">
                        <button
                          type="button"
                          data-need-you={item.session.id}
                          aria-current={active ? "true" : undefined}
                          aria-label={`${item.title}，${item.where ? `${item.where}，` : ""}${item.question}${hasSessionDraft(item.session) ? "，草稿" : ""}`}
                          onClick={() => onJumpAsk(item)}
                          className={cn(
                            "mx-1 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-3 rounded-md px-2 py-2 text-left outline-none select-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
                            active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                          )}
                        >
                          <StateMark state="asks" leading />
                          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                            <span className="flex min-w-0 items-center gap-2">
                              <span data-row-title="" className="min-w-0 flex-1 truncate text-base font-medium text-text">{item.title}</span>
                              {hasSessionDraft(item.session) ? <DraftMark /> : null}
                            </span>
                            <span className="truncate text-sm text-secondary">
                              {item.where ? `${item.where} · ` : null}
                              {item.trouble ? <TroubleText trouble={item.trouble} /> : item.question}
                            </span>
                          </span>
                          <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                        </button>
                      </li>
                    );
                  })}
                  {waitingBoards.map((board) => {
                    const active = selectedBoardId === board.id;
                    const label = boardEntryTitle(board);
                    return (
                      <li key={`board:${board.id}`} data-board-row={board.id} className="flex">
                        <button
                          type="button"
                          data-need-you-board={board.id}
                          aria-current={active ? "true" : undefined}
                          aria-label={`${label}，打开看板`}
                          onClick={() => onOpenBoard?.(board.id)}
                          className={cn(
                            "mx-1 flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-3 rounded-md px-2 py-2 text-left outline-none select-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
                            active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                          )}
                        >
                          <BoardIcon data-row-leading="" aria-hidden className="size-4 shrink-0 text-waiting-text" />
                          <span data-row-title="" className="min-w-0 flex-1 truncate text-base font-medium text-text">{label}</span>
                          <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </div>}
            </section>
          ) : null}

          <section aria-label="项目" className="flex flex-col gap-1.5">
            <SectionHeader
              title="项目"
              count={repos.length > 0 ? repos.length : undefined}
              trailing={onAddProject ? <IconButton icon={AddIcon} size="sm" variant="ghost" label="添加项目" onClick={onAddProject} /> : undefined}
              inset
            />
            {machineGroups.length > 0 ? (
              <div data-list="Machine groups" className="flex flex-col gap-4">{machineGroups.map(renderMachineGroup)}</div>
            ) : hub.boards.length === 0 && !runningFk ? (
              <NoSessionsH onDispatch={onDispatch} onAddProject={onAddProject} />
            ) : (
              <div className="flex flex-col items-start gap-2 px-1">
                <p className="text-sm text-secondary">还没有项目</p>
                {onAddProject ? (
                  <Button variant="secondary" size="sm" onClick={onAddProject}>
                    添加项目
                  </Button>
                ) : null}
              </div>
            )}
          </section>

          {idleBoards.length > 0 ? (
            <section aria-label="看板" className="flex flex-col gap-1.5">
              <SectionHeader title="看板" count={idleBoards.length} inset />
              <div className="rounded-lg bg-surface-sunken py-1">
                <ul className="flex flex-col gap-0.5">
                  {idleBoards.map((board) => (
                    <li key={board.id} data-board-row={board.id}>
                      <BoardEntryRow board={board} selected={selectedBoardId === board.id} onOpen={(id) => onOpenBoard?.(id)} />
                    </li>
                  ))}
                </ul>
              </div>
            </section>
          ) : null}
        </div>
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
    </div>
  );
}
