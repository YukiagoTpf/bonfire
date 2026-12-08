import { useState } from "react";

import { useHub } from "@/model/hub";
import { NAMES } from "@/model/names";
import { canRemoveProject } from "@/model/removeProject";
import { lastWords, projectById } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { SessionView as Session } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { BackButton } from "@/ui/BackButton";
import { AddIcon, ForwardIcon, LedgerIcon, MoreIcon, ProjectIcon, TaskIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Menu } from "@/ui/Menu";
import { Reveal } from "@/ui/Reveal";
import { SectionHeader } from "@/ui/SectionHeader";

import { BoardEntryRow } from "@/screens/board/BoardEntryRow";
import { boardsForProject } from "@/screens/board/boardState";
import { ProjectMenuItems, RemoveProjectDialog, RenameProjectSheet, type ProjectActionSheet } from "../../project/ProjectDialogs";
import type { ProjectSegment } from "../../project/ProjectPage";
import type { Repo } from "../layoutI/model";
import { ConnectionLine, type OpenSession } from "../parts";
import type { StartRole } from "../start/startPrefs";
import { LeaderRow, SmithRow, type AskControls } from "./rows";
import "./safeArea.css";
import { useScreenScroll } from "./useScreenScroll";
import { useScrollEdgeKey } from "./useScrollEdge";

/**
 * Project screen (pushed on Phone, left-pane detail on Fold):
 * - Nav bar: 「‹ backLabel」
 * - Large title = project name, subtitle = computers
 * - First row: 「Keeper」 (its last line, inline dispatch & answer-in-place)
 * - Live Leaders (state dot, title, brief.now / question, answer-in-place)
 * - Folded 「已完成 N」 Leaders
 * - 「账本」 / 「任务」 entry (opens ProjectPage)
 */
export function ProjectScreen({
  repo,
  asks,
  backLabel = "Bonfire",
  variant = "phone",
  selectedSessionId,
  selectedProjectTab,
  onBack,
  onOpenSession,
  onOpenNoSmith,
  onOpenProjectTab,
  onOpenBoard,
  onStartProject,
  onProjectRemoved,
}: {
  repo: Repo;
  asks: AskControls;
  backLabel?: string;
  variant?: "phone" | "fold";
  selectedSessionId?: string;
  selectedProjectTab?: ProjectSegment;
  onBack: () => void;
  onOpenSession: OpenSession;
  onOpenNoSmith: (repo: Repo) => void;
  onOpenProjectTab: (tab: ProjectSegment) => void;
  onOpenBoard?: (boardId: string) => void;
  onStartProject?: (projectId: string, role?: StartRole) => void;
  onProjectRemoved?: (projectId: string) => void;
}) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const [endedOpen, setEndedOpen] = useState(false);
  const [sheet, setSheet] = useState<ProjectActionSheet>(null);
  const { edge, onScrollCapture } = useScrollEdgeKey(`project:${repo.key}`);
  const { scroller, onScroll } = useScreenScroll(`project:${repo.key}`);

  const smiths = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
  const liveLeaders = repo.leaders.filter((l) => isLiveOrUserTroubled(hub, l));
  const endedLeaders = repo.leaders.filter((l) => !isLiveOrUserTroubled(hub, l));
  const projectId = repo.projectId ?? repo.project;
  const canonical = hub.hub.caps.ledger ? projectById(hub, repo.projectId) : undefined;
  const repoAvatar = projectById(hub, repo.projectId)?.repoAvatar ?? smiths[0]?.repoAvatar ?? repo.lastSmith?.repoAvatar;
  const projectBoards = boardsForProject(hub, repo.projectId, repo.project);
  const hasLedger = Boolean(hub.hub.caps.ledger && canonical);
  const ledger = hasLedger ? hub.ledgers[projectId] : undefined;
  const unreviewedNotes = ledger ? ledger.notes.filter((n) => !n.deleted && !n.reviewed).length : 0;
  const projectTasks = hasLedger ? hub.tasks.filter((t) => t.projectId === projectId) : [];
  const activeTasks = projectTasks.filter((t) => t.state !== "done" && t.state !== "failed").length;

  const compact = variant === "fold";

  return (
    <div data-project-screen={repo.key} className="flex h-full min-h-0 flex-col bg-bg">
      <header
        data-safe-top=""
        className={cn(
          "shrink-0 border-b bg-bg transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className="flex h-11 items-center gap-2 px-2">
          <BackButton label={backLabel} ariaLabel={`回到列表（${backLabel}）`} onClick={onBack} />
          <span
            aria-hidden={!edge || undefined}
            className={cn(
              "min-w-0 flex-1 truncate text-base font-medium text-text transition-opacity duration-fast",
              edge ? "opacity-100" : "pointer-events-none opacity-0",
            )}
          >
            {repo.project}
          </span>
          {onStartProject ? (
            <IconButton
              icon={AddIcon}
              size="sm"
              variant="ghost"
              label={`在 ${repo.project} 里开始`}
              onClick={() => onStartProject(projectId)}
            />
          ) : null}
          {canonical ? (
            <Menu trigger={<IconButton icon={MoreIcon} size="sm" label={`${repo.project} 的更多操作`} noTooltip />}>
              <ProjectMenuItems
                project={canonical}
                onStart={onStartProject ? (role) => onStartProject(canonical.id, role) : undefined}
                onRename={() => setSheet("rename")}
                onRemove={() => setSheet("remove")}
              />
            </Menu>
          ) : null}
        </div>
      </header>
      {canonical && hub.hub.caps.ledger && hub.hub.role === "owner" ? (
        <RenameProjectSheet
          key={`rename-${canonical.id}-${canonical.rev}`}
          project={canonical}
          open={sheet === "rename"}
          onOpenChange={(open) => {
            if (!open) setSheet(null);
          }}
        />
      ) : null}
      {canonical && canRemoveProject(hub.hub) ? (
        <RemoveProjectDialog
          key={`remove-${canonical.id}`}
          project={canonical}
          open={sheet === "remove"}
          onOpenChange={(open) => {
            if (!open) setSheet(null);
          }}
          onRemoved={(id) => (onProjectRemoved ? onProjectRemoved(id) : onBack())}
        />
      ) : null}

      <div
        ref={scroller}
        onScroll={onScroll}
        onScrollCapture={onScrollCapture}
        data-project-scroller=""
        className="min-h-0 flex-1 overflow-y-auto px-4 pt-2 pb-8"
      >
        <div className={cn("mx-auto flex flex-col gap-6", !compact && "max-w-chat")}>
          <div className="flex items-center gap-3 px-1">
            <ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size={compact ? "md" : "lg"} />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <h1 className="truncate text-2xl font-medium text-text">{repo.project}</h1>
              {repo.machine ? <p className="truncate text-sm text-secondary">{repo.machine}</p> : null}
            </div>
          </div>

          {!hub.hub.connected && variant === "phone" ? (
            <div className="-mx-3">
              <ConnectionLine />
            </div>
          ) : null}

          {projectBoards.length > 0 && onOpenBoard ? (
            <section aria-label="看板">
              <div className="rounded-lg bg-surface-sunken py-1">
                <ul className="flex flex-col gap-0.5">
                  {projectBoards.map((board) => (
                    <li key={board.id}>
                      <BoardEntryRow board={board} onOpen={onOpenBoard} />
                    </li>
                  ))}
                </ul>
              </div>
            </section>
          ) : null}

          <section aria-label={NAMES.keeperWord}>
            <div className="rounded-lg bg-surface-sunken py-1">
              {smiths.length > 0 ? (
                <ul className="flex flex-col gap-0.5">
                  {smiths.map((s) => (
                    <li key={s.id}>
                      <SmithRow
                        keeper={s}
                        asks={asks}
                        look="inset"
                        compact={compact}
                        title={NAMES.keeperWord}
                        showLastLine
                        selected={selectedSessionId === s.id}
                        dispatching={dispatchTo === s.id}
                        onDispatch={(open) => setDispatchTo(open ? s.id : null)}
                        onOpen={onOpenSession}
                      />
                    </li>
                  ))}
                </ul>
              ) : repo.lastSmith ? (
                <ListRow
                  look="inset"
                  size="lg"
                  avatar={<ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size={compact ? "sm" : undefined} />}
                  title={NAMES.keeperWord}
                  qualifier="已结束"
                  subtitle={lastWords(hub, repo.lastSmith.id) || repo.lastSmith.brief?.outcome || "查看上次对话或恢复会话"}
                  chevron
                  selected={selectedSessionId === repo.lastSmith.id}
                  label={`${NAMES.keeper(repo.project)}，已结束`}
                  onOpen={() => onOpenSession(repo.lastSmith!.id)}
                />
              ) : (
                <ListRow
                  look="inset"
                  size="lg"
                  avatar={<ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size={compact ? "sm" : undefined} />}
                  title={NAMES.keeperWord}
                  subtitle="还没有开启"
                  chevron
                  label={`${NAMES.keeper(repo.project)}，还没有开启`}
                  onOpen={() => onOpenNoSmith(repo)}
                />
              )}
            </div>
          </section>

          {liveLeaders.length > 0 ? (
            <section aria-label="任务" className="flex flex-col gap-1.5">
              <SectionHeader title="任务" count={liveLeaders.length} inset />
              <div className="rounded-lg bg-surface-sunken py-1">
                <ul className="flex flex-col gap-0.5">
                  {liveLeaders.map((l) => (
                    <li key={l.id}>
                      <LeaderRow
                        leader={l}
                        asks={asks}
                        look="inset"
                        selected={selectedSessionId === l.id}
                        parts={compact ? ["doing", "time"] : undefined}
                        onOpen={onOpenSession}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            </section>
          ) : null}

          {endedLeaders.length > 0 ? (
            <EndedProjectLeaders
              leaders={endedLeaders}
              asks={asks}
              open={endedOpen}
              onToggle={() => setEndedOpen((v) => !v)}
              selectedId={selectedSessionId}
              compact={compact}
              onOpen={onOpenSession}
            />
          ) : null}

          <section aria-label="账本与任务" className="flex flex-col gap-1.5">
            <SectionHeader title="资料" inset />
            <div className="rounded-lg bg-surface-sunken py-1">
              <ul className="flex flex-col gap-0.5">
                {hasLedger ? (
                  <>
                    <li>
                      <ListRow
                        look="inset"
                        avatar={
                          <span aria-hidden className="flex size-6 items-center justify-center text-secondary">
                            <LedgerIcon className="size-4" />
                          </span>
                        }
                        title="账本"
                        subtitle={unreviewedNotes > 0 ? `流水与沉淀 · ${unreviewedNotes} 条待确认` : "流水与沉淀"}
                        chevron
                        selected={selectedProjectTab === "log" || selectedProjectTab === "notes"}
                        label={unreviewedNotes > 0 ? `账本，${unreviewedNotes} 条沉淀待确认` : "账本"}
                        onOpen={() => onOpenProjectTab("log")}
                      />
                    </li>
                    <li>
                      <ListRow
                        look="inset"
                        avatar={
                          <span aria-hidden className="flex size-6 items-center justify-center text-secondary">
                            <TaskIcon className="size-4" />
                          </span>
                        }
                        title="任务"
                        subtitle={activeTasks > 0 ? `${activeTasks} 个进行中` : "验收标准与证据"}
                        chevron
                        selected={selectedProjectTab === "tasks"}
                        label={activeTasks > 0 ? `任务，${activeTasks} 个进行中` : "任务"}
                        onOpen={() => onOpenProjectTab("tasks")}
                      />
                    </li>
                  </>
                ) : (
                  <li>
                    <ListRow
                      look="inset"
                      avatar={
                        <span aria-hidden className="flex size-6 items-center justify-center text-secondary">
                          <ProjectIcon className="size-4" />
                        </span>
                      }
                      title="项目详情"
                      subtitle="位置与已结束会话"
                      chevron
                      selected={Boolean(selectedProjectTab)}
                      label="项目详情"
                      onOpen={() => onOpenProjectTab("log")}
                    />
                  </li>
                )}
              </ul>
            </div>
          </section>
        </div>
      </div>
    </div>
  );
}

function EndedProjectLeaders({
  leaders,
  asks,
  open,
  onToggle,
  selectedId,
  compact,
  onOpen,
}: {
  leaders: Session[];
  asks: AskControls;
  open: boolean;
  onToggle: () => void;
  selectedId?: string;
  compact?: boolean;
  onOpen: OpenSession;
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <button
        type="button"
        aria-expanded={open}
        onClick={onToggle}
        className="flex min-h-ctl-md w-fit cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-xs text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      >
        <span className="tabular-nums">{`已完成 ${leaders.length}`}</span>
        <span aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast ease-standard", open && "rotate-90")}>
          <ForwardIcon aria-hidden className="size-3.5 text-tertiary" />
        </span>
      </button>
      <Reveal open={open}>
        {open ? (
          <div className="rounded-lg bg-surface-sunken py-1">
            <ul aria-label="已完成的 Leader" className="flex flex-col gap-0.5">
              {leaders.map((l) => (
                <li key={l.id}>
                  <LeaderRow
                    leader={l}
                    asks={asks}
                    look="inset"
                    selected={l.id === selectedId}
                    parts={compact ? ["doing", "time"] : undefined}
                    onOpen={onOpen}
                  />
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </Reveal>
    </div>
  );
}
