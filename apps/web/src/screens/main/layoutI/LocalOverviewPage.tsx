import { useMemo } from "react";

import { agoFor, duration } from "@/model/format";
import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { NAMES } from "@/model/names";
import { hiddenSessionsOnMachine, projectById, sessionProjectKey } from "@/model/selectors";
import { Activity, MachineChip, Rhythm, StatusMark, TaskRing } from "@/ui/agent";
import { ProjectAvatar, SoloAvatar } from "@/ui/Avatar";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card, Tray } from "@/ui/Card";
import { Elapsed } from "@/ui/Elapsed";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AskKeeperIcon, ComputerIcon, ForwardIcon, ProjectIcon } from "@/ui/icons";
import { Kbd } from "@/ui/Kbd";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { TruncatedPath } from "@/ui/TruncatedText";

import { HiddenSessionsLine } from "../HiddenSessionsLine";
import { nameOf } from "../layoutH/names";
import type { StartPageSeed } from "../start/StartPage";
import { MOD } from "./keys";
import {
  localHealthSummary,
  pickOverviewMachine,
  recentFoldersOnMachine,
  runningSessionsOnMachine,
  sessionProgress,
  sessionRhythmBars,
  sessionStatusMark,
  teamActivityForMachine,
  type RecentFolder,
} from "./localOverview";
import { sessionState } from "./model";
import { STATE_WORDS } from "./StateMark";

/**
 * Desktop 「本机」 landing page (D3, design-system 7.4):
 * - Header: 「本机 · <name>」 + MachineChip status pill + Fire Keeper shortcut (⌘J).
 * - Left column: running session cards (Rhythm, TaskRing, ThinkingLine-style step label, elapsed)
 *   and recent folders with 「在这里开会话」.
 * - Right column: team activity timeline (Activity).
 * - Zero solid primary buttons in the main area.
 * - Explicit empty states for: nothing running, daemon offline, and no local daemon (browser web).
 */
export function LocalOverviewPage({
  onOpenSession,
  onOpenFireKeeper,
  onStartFolder,
  onOpenLocalDrawer,
}: {
  onOpenSession: (id: string) => void;
  onOpenFireKeeper: () => void;
  onStartFolder?: (seed: StartPageSeed) => void;
  onOpenLocalDrawer?: () => void;
}) {
  const hub = useHub();
  const local = useLocalMachine();
  const selection = useMemo(
    () => pickOverviewMachine(hub, local?.machineId, { inDesktop: local?.inDesktop }),
    [hub, local?.inDesktop, local?.machineId],
  );
  const targetMachine = selection.machine;
  const health = useMemo(() => localHealthSummary(hub, targetMachine), [hub, targetMachine]);
  const runningSessions = useMemo(() => runningSessionsOnMachine(hub, targetMachine), [hub, targetMachine]);
  const hiddenSessions = useMemo(() => hiddenSessionsOnMachine(hub, targetMachine), [hub, targetMachine]);
  const folders = useMemo(() => recentFoldersOnMachine(hub, targetMachine), [hub, targetMachine]);
  const activities = useMemo(() => teamActivityForMachine(hub, targetMachine), [hub, targetMachine]);

  const headingName = targetMachine?.name ?? "本机";
  const heading = selection.isLocal ? `本机 · ${headingName}` : headingName;

  const handleOpenFolder = (folder: RecentFolder) => {
    onStartFolder?.({
      projectId: folder.projectId,
      machineId: folder.machineId,
      envId: folder.envId,
      dir: folder.dir,
      folderName: folder.name,
      branch: folder.branch,
      role: "session",
    });
  };

  return (
    <div data-local-overview="" className="flex h-full min-h-0 flex-col bg-bg">
      <ScrollArea aria-label="本机概览" className="min-h-0 flex-1" edgeFade fadeFrom="bg">
        <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 px-6 py-6">
          <header className="flex flex-wrap items-start justify-between gap-4">
            <div className="flex min-w-0 flex-col gap-2">
              <h1 className="truncate text-2xl font-medium text-text">{heading}</h1>
              <div className="flex flex-wrap items-center gap-2">
                {targetMachine ? (
                  <MachineChip
                    name={targetMachine.name}
                    online={targetMachine.online}
                    running={runningSessions.length}
                    onClick={onOpenLocalDrawer}
                    ariaLabel={`查看 ${targetMachine.name} 服务状态`}
                  />
                ) : selection.isLocal ? (
                  <MachineChip
                    name={headingName}
                    online={false}
                    onClick={onOpenLocalDrawer}
                    ariaLabel="查看本机服务状态"
                  />
                ) : null}
                {targetMachine ? (
                  <span className="inline-flex min-h-ctl-sm items-center gap-1.5 rounded-md border-hairline border-border bg-surface px-2 text-xs text-secondary tabular-nums">
                    {health.daemonBuild ? (
                      <span>{`bonfire build ${health.daemonBuild}`}</span>
                    ) : (
                      <span>{health.daemonOnline ? "bonfire 在线" : "bonfire 离线"}</span>
                    )}
                    <span aria-hidden className="text-tertiary">·</span>
                    <span>{health.herdrLabel}</span>
                    <span aria-hidden className="text-tertiary">·</span>
                    <span>{health.runtimeLabel}</span>
                  </span>
                ) : null}
              </div>
            </div>
            <Button size="sm" variant="ghost" onClick={onOpenFireKeeper}>
              <FireKeeperAvatar size="xs" />
              <span>{NAMES.superAgent}</span>
              <Kbd>{`${MOD}J`}</Kbd>
            </Button>
          </header>

          {selection.isBrowser && targetMachine ? (
            <Notice tone="info">
              当前在浏览器中查看，没有连接本机服务，已显示最近活跃的电脑。
            </Notice>
          ) : null}

          {selection.daemonOffline ? (
            <Card>
              <EmptyState
                icon={ComputerIcon}
                title="本机服务离线"
                detail="启动这台电脑上的 bonfire 服务后，正在运行的会话、环境和最近文件夹会显示在这里。"
                action={
                  onOpenLocalDrawer ? (
                    <Button variant="outline" size="sm" onClick={onOpenLocalDrawer}>
                      查看本机状态
                    </Button>
                  ) : undefined
                }
              />
            </Card>
          ) : !targetMachine ? (
            <Card>
              <EmptyState
                icon={ComputerIcon}
                title="还没有电脑连上来"
                detail="配对一台电脑后，这里会显示它上面正在跑的会话和团队动态。"
              />
            </Card>
          ) : (
            <div className="flex flex-col gap-6 xl:flex-row xl:items-start">
              <div className="flex min-w-0 flex-1 flex-col gap-6">
                <section aria-label={selection.isLocal ? "本机正在运行" : "正在运行"}>
                  <Tray
                    title={selection.isLocal ? "本机正在运行" : `${targetMachine.name} 正在运行`}
                    trailing={
                      runningSessions.length > 0 ? (
                        <span className="tabular-nums">{`${runningSessions.length} 个会话`}</span>
                      ) : undefined
                    }
                  >
                    {runningSessions.length > 0 ? (
                      <div className="flex flex-col gap-2">
                        {runningSessions.map((session) => {
                          const pid = sessionProjectKey(hub, session);
                          const proj = pid ? projectById(hub, pid) : undefined;
                          const projectName = proj?.name ?? session.project;
                          const title = nameOf(session);
                          const status = sessionStatusMark(hub, session);
                          const state = sessionState(hub, session);
                          const working = session.attention === "working";
                          const step = session.activity || session.brief?.now || STATE_WORDS[state];
                          const bars = sessionRhythmBars(hub, session);
                          const progress = sessionProgress(hub, session);
                          const since = session.turnStartedAt ?? session.startedAt;
                          return (
                            <Card
                              key={session.id}
                              padding="sm"
                              onOpen={() => onOpenSession(session.id)}
                              label={`打开会话 ${title}`}
                            >
                              <div data-local-run-card={session.id} className="flex flex-col gap-2">
                                <div className="flex min-w-0 items-center gap-2">
                                  {projectName ? (
                                    <ProjectAvatar
                                      project={projectName}
                                      projectId={pid}
                                      repoAvatar={proj?.repoAvatar}
                                      size="xs"
                                    />
                                  ) : (
                                    <SoloAvatar size="xs" />
                                  )}
                                  <span className="min-w-0 flex-1 truncate text-base font-medium text-text">
                                    {title}
                                  </span>
                                  {projectName ? <Badge>{projectName}</Badge> : null}
                                  <StatusMark state={status} />
                                </div>

                                <div
                                  data-local-step=""
                                  className="flex min-w-0 items-center gap-2 text-sm text-secondary"
                                >
                                  <span className="min-w-0 flex-1 truncate">{step}</span>
                                </div>

                                <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                                  <Rhythm bars={bars} size="sm" caption="最近几步" />
                                  <div className="flex shrink-0 items-center gap-3">
                                    {progress ? (
                                      <TaskRing
                                        done={progress.done}
                                        total={progress.total}
                                        active={working}
                                        size={20}
                                      />
                                    ) : null}
                                    <span className="text-xs text-secondary tabular-nums whitespace-nowrap">
                                      {working && since > 0 ? (
                                        <Elapsed since={since} now={hub.now} format={duration} />
                                      ) : session.role === "keeper" ? (
                                        NAMES.keeperWord
                                      ) : (
                                        agoFor(Math.max(0, hub.now - session.updatedAt))
                                      )}
                                    </span>
                                  </div>
                                </div>
                              </div>
                            </Card>
                          );
                        })}
                      </div>
                    ) : (
                      <Card>
                        <EmptyState
                          icon={AskKeeperIcon}
                          title={selection.isLocal ? "本机现在没有在跑的会话" : "这台电脑现在没有在跑的会话"}
                          detail={`按 ${MOD}N 派活，或从下方最近文件夹开启一个会话。`}
                        />
                      </Card>
                    )}
                  </Tray>
                </section>

                <HiddenSessionsLine sessions={hiddenSessions} />

                {folders.length > 0 ? (
                  <section aria-label="最近文件夹">
                    <Tray title="最近文件夹">
                      <div className="grid grid-cols-1 gap-2 md:grid-cols-2 lg:grid-cols-3">
                        {folders.map((folder) => (
                          <Card
                            key={folder.key}
                            padding="sm"
                            onOpen={onStartFolder ? () => handleOpenFolder(folder) : undefined}
                            label={onStartFolder ? `在 ${folder.name} 开启会话` : undefined}
                          >
                            <div data-recent-folder={folder.dir} className="flex flex-col gap-1.5">
                              <div className="flex min-w-0 items-center gap-2">
                                <ProjectIcon aria-hidden className="size-4 shrink-0 text-secondary" />
                                <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">
                                  {folder.name}
                                </span>
                              </div>
                              <TruncatedPath tone="secondary" size="xs" className="w-full">
                                {folder.dir}
                              </TruncatedPath>
                              <div className="flex items-center justify-between gap-2 pt-1">
                                <span className="min-w-0 truncate font-mono text-xs text-tertiary">
                                  {folder.branch ?? ""}
                                </span>
                                {onStartFolder ? (
                                  <span className="inline-flex shrink-0 items-center gap-0.5 text-xs font-medium text-text whitespace-nowrap">
                                    <span>在这里开会话</span>
                                    <ForwardIcon aria-hidden className="size-3 text-tertiary" />
                                  </span>
                                ) : null}
                              </div>
                            </div>
                          </Card>
                        ))}
                      </div>
                    </Tray>
                  </section>
                ) : null}
              </div>

              <aside aria-label="团队动态" className="w-full shrink-0 xl:w-80">
                <Activity
                  title="团队动态"
                  items={activities}
                  emptyText="这台电脑最近还没有团队动态"
                />
              </aside>
            </div>
          )}
        </div>
      </ScrollArea>
    </div>
  );
}
