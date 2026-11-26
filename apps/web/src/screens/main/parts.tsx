import { useState, type ReactNode } from "react";

import { activityText, currentActivity, runningTurn } from "@/model/activity";
import { ago, clock, duration, rowTime } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import {
  nowGroups,
  nowSummary,
  projectCounts,
  projectKeepers,
  projectSolo,
  projectTasks,
  sessionById,
  sessionName,
  sessionSubtitle,
  workersOf,
} from "@/model/selectors";
import type { LedgerEntry, LedgerNote, SessionView, TaskView } from "@/model/types";
import { AGENT_NAME, ATTENTION_TONE, ATTENTION_WORD, TASK_STATE_TONE, TASK_STATE_WORD } from "@/model/words";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Composer } from "@/ui/Composer";
import { Disclosure } from "@/ui/Disclosure";
import { EmptyState } from "@/ui/EmptyState";
import {
  AddIcon,
  AlertIcon,
  AskKeeperIcon,
  CommitIcon,
  DoneIcon,
  ImageIcon,
  LedgerIcon,
  TaskIcon,
  TerminalIcon,
  type Icon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateCounts } from "@/ui/StateCounts";
import { StateLabel, StatusDot } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";

export type OpenSession = (id: string) => void;

/** Time on a session row: how long it has worked, how long it has waited, or when it last moved. */
export function sessionTime(s: SessionView, now: number): string {
  if (s.attention === "working" && s.turnStartedAt) return duration(now - s.turnStartedAt);
  if (s.attention === "waiting") return ago(s.updatedAt, now);
  return rowTime(s.updatedAt, now);
}

export function SessionRow({
  session,
  selected,
  onOpen,
  omitProject = false,
  inset = false,
}: {
  session: SessionView;
  selected: boolean;
  onOpen: OpenSession;
  omitProject?: boolean;
  inset?: boolean;
}) {
  const hub = useHub();
  const name = sessionName(session);
  const running = runningTurn(session, hub.details[session.id]);
  return (
    <ListRow
      avatar={<SessionAvatar project={session.project} agent={session.agent} emoji={session.emoji} />}
      title={name}
      subtitle={sessionSubtitle(session, { project: omitProject }, running ? activityText(currentActivity(running)) : undefined)}
      time={sessionTime(session, hub.now)}
      tone={ATTENTION_TONE[session.attention]}
      selected={selected}
      inset={inset}
      label={`${name}，${ATTENTION_WORD[session.attention]}`}
      onOpen={() => onOpen(session.id)}
    />
  );
}

/** 「acme-api Keeper」: one per computer; the state in words (layout 11.2). */
export function KeeperRow({ keeper, selected, onOpen }: { keeper: SessionView; selected: boolean; onOpen: OpenSession }) {
  const hub = useHub();
  const leaders = hub.sessions.filter((s) => s.parentId === keeper.id && s.role === "leader" && !s.ended);
  const working = leaders.filter((s) => s.attention === "working").length;
  const state = keeper.attention === "waiting" ? "等你" : working ? `${working} 个 Leader 在干` : keeper.attention === "working" ? "工作中" : "空闲";
  return (
    <ListRow
      avatar={<ProjectAvatar project={keeper.project} />}
      title={`${keeper.project} Keeper`}
      subtitle={`${state} · ${AGENT_NAME[keeper.agent]} · ${keeper.machine}${keeper.brief?.now ? ` · ${keeper.brief.now}` : ""}`}
      time={rowTime(keeper.updatedAt, hub.now)}
      tone={keeper.attention === "waiting" ? "waiting" : working ? "working" : "idle"}
      selected={selected}
      label={`${keeper.project} Keeper，${state}`}
      onOpen={() => onOpen(keeper.id)}
    />
  );
}

/** One line under the title when the Firelink is out of reach (ui-guidelines 5.6). */
export function ConnectionLine() {
  const hub = useHub();
  const [retried, setRetried] = useState(false);
  if (hub.hub.connected) return null;
  return (
    <div className="px-3 pb-2">
      <Notice tone="warning" onRetry={() => setRetried(true)} retryLabel="重新连接 Firelink">
        {retried ? "还是连不上 Firelink，过一会儿自己再试" : `没连上 Firelink，显示的是 ${hub.hub.cachedAt ? clock(hub.hub.cachedAt) : "之前"} 的缓存`}
      </Notice>
    </div>
  );
}

/** App title, the summary line, and the 「+」 (layout 11.2). */
export function AppBar({
  onAskKeeper,
  trailing,
  title = "Bonfire",
  summary: given,
}: {
  onAskKeeper: () => void;
  trailing?: ReactNode;
  title?: string;
  /** The page's own count, when its lists hold rows for a moment (nowSummary's `waiting`). */
  summary?: string;
}) {
  const hub = useHub();
  const summary = given ?? nowSummary(hub);
  return (
    <>
      <div className="flex min-h-14 items-center gap-2 px-4 py-2">
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="text-base font-medium text-text">{title}</span>
          {summary ? <span className="truncate text-xs text-secondary">{summary}</span> : null}
        </div>
        {trailing}
        <Menu trigger={<IconButton icon={AddIcon} label="新建会话或跟 Keeper 说" noTooltip />}>
          <MenuItem icon={AskKeeperIcon} onSelect={onAskKeeper}>
            跟 Keeper 说
          </MenuItem>
          <MenuItem icon={TerminalIcon}>自己开一个会话</MenuItem>
        </Menu>
      </div>
      <ConnectionLine />
    </>
  );
}

/** 「现在」 in short: 等你, 新进展, 工作中 (brief for layout A). */
export function NowSections({ selectedId, onOpen }: { selectedId?: string; onOpen: OpenSession }) {
  const hub = useHub();
  const groups = nowGroups(hub);
  const nothing = groups.waiting.length + groups.fresh.length + groups.working.length === 0;
  if (hub.sessions.length === 0) return <p className="px-4 py-3 text-sm text-secondary">还没有会话</p>;
  if (nothing) return <p className="px-4 py-3 text-sm text-secondary">都在自己跑，没有等你的</p>;
  return (
    <>
      {(
        [
          ["等你", groups.waiting],
          ["新进展", groups.fresh],
          ["工作中", groups.working],
        ] as const
      ).map(([title, list]) =>
        list.length ? (
          <section key={title} aria-label={title}>
            <SectionHeader title={title} count={list.length} />
            <ul>
              {list.map((s) => (
                <li key={s.id}>
                  <SessionRow session={s} selected={s.id === selectedId} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </section>
        ) : null,
      )}
    </>
  );
}

function TaskRow({ task, selectedId, onOpen }: { task: TaskView; selectedId?: string; onOpen: OpenSession }) {
  const hub = useHub();
  const leader = sessionById(hub, task.leaderId);
  const workers = leader ? workersOf(hub, leader.id) : [];
  const open = () => leader && onOpen(leader.id);
  return (
    <li>
      <ListRow
        avatar={leader ? <SessionAvatar project={task.projectId} agent={leader.agent} emoji={leader.emoji} size="sm" /> : <TaskGlyph />}
        title={task.goal}
        subtitle={`${TASK_STATE_WORD[task.state]}${leader ? ` · Leader ${AGENT_NAME[leader.agent]}` : ""}${workers.length ? ` · ${workers.length} 个 Worker` : ""}`}
        time={rowTime(task.updatedAt, hub.now)}
        tone={TASK_STATE_TONE[task.state]}
        selected={leader?.id === selectedId}
        label={`任务 ${task.goal}，${TASK_STATE_WORD[task.state]}`}
        onOpen={open}
      />
      {workers.length ? (
        <ul>
          {workers.map((w) => (
            <li key={w.id}>
              <SessionRow session={w} selected={w.id === selectedId} onOpen={onOpen} omitProject inset />
            </li>
          ))}
        </ul>
      ) : null}
    </li>
  );
}

function TaskGlyph() {
  return (
    <span aria-hidden className="flex size-6 items-center justify-center rounded-lg bg-surface-sunken text-secondary">
      <TaskIcon className="size-3.5" />
    </span>
  );
}

/** Project → Keeper, tasks → sessions, then 独行 (layout A's lower half, iPad's tree). */
export function ProjectTree({ selectedId, onOpen }: { selectedId?: string; onOpen: OpenSession }) {
  const hub = useHub();
  if (hub.projects.length === 0) return null;
  return (
    <ul className="flex flex-col gap-1 px-2 pb-4">
      {hub.projects.map((project) => {
        const counts = projectCounts(hub, project.id);
        const keepers = projectKeepers(hub, project.id);
        const tasks = projectTasks(hub, project.id).filter((t) => t.state !== "done");
        const solo = projectSolo(hub, project.id).filter((s) => !s.ended);
        const hasSelected = hub.sessions.some((s) => s.id === selectedId && s.project === project.id);
        return (
          <li key={project.id}>
            <Disclosure
              look="row"
              defaultOpen={counts.waiting + counts.working + counts.fresh > 0 || hasSelected}
              summary={
                <>
                  <ProjectAvatar project={project.name} size="sm" />
                  <span className="min-w-0 flex-1 truncate">{project.name}</span>
                  <StateCounts waiting={counts.waiting} working={counts.working} fresh={counts.fresh} />
                </>
              }
            >
              <ul className="-mx-2">
                {keepers.map((k) => (
                  <li key={k.id}>
                    <KeeperRow keeper={k} selected={k.id === selectedId} onOpen={onOpen} />
                  </li>
                ))}
                {tasks.map((t) => (
                  <TaskRow key={t.id} task={t} selectedId={selectedId} onOpen={onOpen} />
                ))}
                {solo.map((s) => (
                  <li key={s.id}>
                    <SessionRow session={s} selected={s.id === selectedId} onOpen={onOpen} omitProject />
                  </li>
                ))}
              </ul>
            </Disclosure>
          </li>
        );
      })}
    </ul>
  );
}

const EVIDENCE_ICON: Record<string, Icon> = { screenshot: ImageIcon, recording: ImageIcon, report: TaskIcon };

/** A task's goal, acceptance and evidence, changes (docs/redesign.md section 6). */
export function TaskPanel({ task }: { task: TaskView | undefined }) {
  const hub = useHub();
  if (!task) return <EmptyState title="这个会话不在任务里" detail="独行的会话没有验收和证据。" />;
  const leader = sessionById(hub, task.leaderId);
  const background = leader ? (hub.details[leader.id]?.background ?? []) : [];
  return (
    // oxlint-disable-next-line bonfire/spacing-scale -- 20 px between the task panel's sections: off the 2.4 scale; moving it changes the layout, so it waits for a decision
    <div className="flex flex-col gap-5 p-4">
      <section className="flex flex-col gap-1">
        <span className="text-xs text-secondary">任务</span>
        <h2 className="text-base font-medium text-text">{task.goal}</h2>
        <StateLabel tone={TASK_STATE_TONE[task.state]}>{TASK_STATE_WORD[task.state]}</StateLabel>
        <span className="truncate font-mono text-xs text-secondary select-text">{task.dir}</span>
      </section>
      <section aria-label="验收" className="flex flex-col gap-2">
        <h3 className="text-xs text-secondary">验收</h3>
        <ul className="flex flex-col gap-1.5">
          {task.acceptance.criteria.map((c) => (
            <li key={c.text} className="flex items-start gap-2 text-sm">
              {c.met ? (
                <DoneIcon aria-label="已达到" className="mt-0.5 size-4 shrink-0 text-new-text" />
              ) : (
                <span aria-label="还没达到" className="mt-1.5 size-2.5 shrink-0 rounded-full border border-border-strong" />
              )}
              <span className={c.met ? "text-text" : "text-secondary"}>{c.text}</span>
            </li>
          ))}
        </ul>
        {task.acceptance.tools.length ? <p className="text-xs text-secondary">用 {task.acceptance.tools.join("、")} 验证</p> : null}
      </section>
      <section aria-label="证据" className="flex flex-col gap-2">
        <h3 className="text-xs text-secondary">证据</h3>
        {task.acceptance.evidence.length === 0 ? (
          <p className="text-sm text-secondary">还没有，Leader 验收时附上</p>
        ) : (
          <ul className="grid grid-cols-2 gap-2">
            {task.acceptance.evidence.map((e) => {
              const IconGlyph = EVIDENCE_ICON[e.kind] ?? TaskIcon;
              return (
                <li key={e.id} className="flex flex-col gap-1 rounded-lg border border-border bg-surface p-2">
                  <span aria-hidden className="flex aspect-video items-center justify-center rounded-md bg-surface-sunken text-tertiary">
                    <IconGlyph className="size-5" />
                  </span>
                  <span className="truncate text-xs text-text">{e.title}</span>
                  <span className="line-clamp-2 text-xs text-secondary">{e.note}</span>
                </li>
              );
            })}
          </ul>
        )}
      </section>
      {task.edits.length ? (
        <section aria-label="改动" className="flex flex-col gap-2">
          <h3 className="text-xs text-secondary">改动 · {task.edits.length} 个文件</h3>
          <ul className="flex flex-col gap-1">
            {task.edits.map((e) => (
              <li key={e.path} className="flex items-center gap-2 font-mono text-xs">
                <span className="min-w-0 flex-1 truncate text-text select-text">{e.path}</span>
                <span className="text-diff-added">+{e.added}</span>
                <span className="text-diff-removed">−{e.removed}</span>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
      {background.length ? (
        <section aria-label="后台任务" className="flex flex-col gap-2">
          <h3 className="text-xs text-secondary">后台任务</h3>
          <ul className="flex flex-col gap-1">
            {background.map((b) => (
              <li key={b.id} className="flex items-center gap-2 text-xs">
                <StatusDot tone={b.state === "running" ? "working" : b.state === "failed" ? "waiting" : "idle"} />
                <span className="min-w-0 flex-1 truncate text-text">{b.description}</span>
                <span className="text-secondary">{b.state === "running" ? "在跑" : b.state === "failed" ? "出错" : "结束"}</span>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </div>
  );
}

const SOURCE_WORD: Record<LedgerEntry["source"], string> = { session: "会话", task: "任务", git: "git", user: "你", plugin: "插件" };
const SOURCE_ICON: Record<LedgerEntry["source"], Icon> = { session: TerminalIcon, task: TaskIcon, git: CommitIcon, user: AskKeeperIcon, plugin: LedgerIcon };
const NOTE_WORD: Record<LedgerNote["kind"], string> = { decision: "定过的事", convention: "约定", open: "没了结的", pitfall: "踩过的坑" };

/** The ledger: 流水 (what happened) and 沉淀 (what was learned), docs/redesign.md section 7. */
export function LedgerView({ projectIds }: { projectIds: string[] }) {
  const hub = useHub();
  const [tab, setTab] = useState<"log" | "notes">("log");
  const entries = hub.ledger.entries.filter((e) => projectIds.includes(e.projectId)).sort((a, b) => b.at - a.at);
  const notes = hub.ledger.notes.filter((n) => projectIds.includes(n.projectId));
  const many = projectIds.length > 1;
  return (
    <section aria-label="账本" className="flex flex-col gap-2">
      <div className="px-4">
        <Tabs
          label="流水或沉淀"
          value={tab}
          onChange={setTab}
          items={[
            { value: "log", label: "流水", count: entries.length },
            { value: "notes", label: "沉淀", count: notes.length },
          ]}
        />
      </div>
      {tab === "log" ? (
        entries.length === 0 ? (
          <p className="px-4 py-2 text-sm text-secondary">还没有记下什么。会话、任务、提交会自己记进来。</p>
        ) : (
          <ol className="flex flex-col">
            {entries.map((e) => {
              const IconGlyph = SOURCE_ICON[e.source];
              return (
                <li key={e.id} className="flex items-start gap-3 px-4 py-2">
                  <IconGlyph aria-label={SOURCE_WORD[e.source]} className="mt-0.5 size-4 shrink-0 text-tertiary" />
                  <span className="min-w-0 flex-1 text-sm text-text select-text">
                    {many ? <span className="text-secondary">{e.projectId} · </span> : null}
                    {e.text}
                  </span>
                  <span className="shrink-0 font-mono text-xs text-secondary">{rowTime(e.at, hub.now)}</span>
                </li>
              );
            })}
          </ol>
        )
      ) : notes.length === 0 ? (
        <p className="px-4 py-2 text-sm text-secondary">还没有沉淀。任务结束时 Keeper 会写进来，等你审。</p>
      ) : (
        <ul className="flex flex-col gap-2 px-4">
          {notes.map((n) => (
            <li key={n.id} className="rounded-lg border border-border bg-surface px-3 py-2">
              <div className="flex items-center gap-2 text-xs text-secondary">
                <span>{NOTE_WORD[n.kind]}</span>
                {many ? <span>· {n.projectId}</span> : null}
                <span className="flex-1" />
                {n.reviewed ? null : (
                  <span className="flex items-center gap-1 text-warning">
                    <AlertIcon aria-hidden className="size-3" />
                    等你审
                  </span>
                )}
              </div>
              <p className="mt-1 text-sm text-text">{n.title}</p>
              <p className="mt-0.5 text-xs text-secondary select-text">{n.body}</p>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** A project's tasks with their Leaders and Workers (layout B's middle). */
export function TaskList({ project, selectedId, onOpen }: { project: string; selectedId?: string; onOpen: OpenSession }) {
  const hub = useHub();
  const tasks = projectTasks(hub, project);
  const live = tasks.filter((t) => t.state !== "done");
  const done = tasks.filter((t) => t.state === "done");
  if (tasks.length === 0) return <p className="px-4 py-2 text-sm text-secondary">还没有任务。跟 Keeper 说一件事，它会拆成任务。</p>;
  return (
    <ul className="flex flex-col">
      {live.map((t) => (
        <TaskRow key={t.id} task={t} selectedId={selectedId} onOpen={onOpen} />
      ))}
      {done.length ? (
        <li className="px-2">
          <Disclosure summary={<span>已完成 {done.length} 个</span>}>
            <ul className="-mx-2">
              {done.map((t) => (
                <TaskRow key={t.id} task={t} selectedId={selectedId} onOpen={onOpen} />
              ))}
            </ul>
          </Disclosure>
        </li>
      ) : null}
    </ul>
  );
}

/** 「跟 Keeper 说」: one line to the project's Keeper (layout 11.2). */
export function AskKeeperBox({ project, onOpen }: { project: string; onOpen: OpenSession }) {
  const hub = useHub();
  const transport = useTransport();
  const [draft, setDraft] = useState("");
  const keeper = projectKeepers(hub, project)[0];
  return (
    <div className="flex flex-col gap-1.5">
      <Composer
        value={draft}
        onChange={setDraft}
        placeholder={`跟 ${project} Keeper 说`}
        sendLabel={`发给 ${project} Keeper`}
        onSend={(text) => {
          void transport.askKeeper(project, text).then(() => keeper && onOpen(keeper.id));
        }}
      />
      <p className="px-1 text-xs text-secondary">
        {keeper ? `${keeper.machine} 上的 Keeper · ${keeper.attention === "working" ? "工作中" : "空闲"}` : `还没有 Keeper，会在 ${hub.machines[0]?.name ?? "这台电脑"} 上开一个`}
      </p>
    </div>
  );
}

/** The whole hub is empty: say so and offer the next step (ui-guidelines 5.1, 1.6). */
export function NoSessions({ onAskKeeper }: { onAskKeeper: () => void }) {
  return (
    <EmptyState
      title="还没有会话"
      detail="跟 Keeper 说一件事，它会拆成任务、开会话。"
      action={
        <Button variant="primary" onClick={onAskKeeper}>
          跟 Keeper 说
        </Button>
      }
    />
  );
}
