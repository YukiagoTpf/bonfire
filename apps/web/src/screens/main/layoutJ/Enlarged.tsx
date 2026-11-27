import { useState, type ReactNode } from "react";

import { useHub, useTransport } from "@/model/hub";
import { taskById } from "@/model/selectors";
import type { SessionView as Session, ToolCall } from "@/model/types";
import { CodeBlock } from "@/ui/CodeBlock";
import { cn } from "@/ui/cn";
import { ChangesIcon, CloseIcon, LedgerIcon, MoreIcon, PinIcon, ReadOnlyIcon, RestoreIcon, StopIcon, TeamIcon, UnpinIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Tooltip } from "@/ui/Tooltip";

import { SessionView } from "../../session/SessionView";
import { Timeline } from "../../session/Timeline";
import { nameOf } from "../layoutH/names";
import { LedgerView } from "../parts";
import { MOD_HINT } from "./keys";
import { tileWorkers, wallState, WALL_STATE_WORD } from "./model";
import { StatusMark, unseenName } from "./StatusMark";

/** What the split beside the enlarged session shows: a Worker, read-only, or one of the header menu's pages. */
type Split = { kind: "worker"; id: string } | { kind: "team" } | { kind: "changes" } | { kind: "ledger" };

/**
 * A tile filling the wall (⤢, ↩ on its title, ⌘⇧↩): the session itself,
 * its conversation and input; for a Leader, a strip of its Workers under
 * the header. A Worker opens read-only in a split on the right, with 停.
 * There is no inspector: 队伍与任务, 改动 and 账本 are in the header's
 * 「⋯」 and open in the same split. Restore (the same keys, or the
 * button) puts the tile back in its place.
 */
export function Enlarged({
  session,
  pinned,
  onRestore,
  onTogglePin,
  onOpen,
}: {
  session: Session;
  pinned: boolean;
  onRestore: () => void;
  onTogglePin: () => void;
  onOpen: (id: string) => void;
}) {
  const hub = useHub();
  const [split, setSplit] = useState<Split | null>(null);
  const state = wallState(hub, session);
  const name = nameOf(session);
  const workers = tileWorkers(hub, session);
  const worker = split?.kind === "worker" ? hub.sessions.find((s) => s.id === split.id) : undefined;
  const word = session.ended ? "熄火" : WALL_STATE_WORD[state];

  return (
    <section aria-label={`${name}，铺满`} data-enlarged={session.id} className="flex h-full min-h-0 flex-col overflow-hidden rounded-lg border border-focus bg-surface">
      <header className="flex h-10 shrink-0 items-center gap-2 border-b border-border pr-1 pl-1">
        <IconButton icon={RestoreIcon} size="sm" label={`还原「${name}」到墙上`} hint={`${MOD_HINT}⇧↩`} onClick={onRestore} />
        <StatusMark state={state} />
        <h2 className="flex min-w-0 flex-1 items-baseline gap-1">
          <span className="max-w-2/5 shrink-0 truncate text-xs text-secondary">{session.project}</span>
          <span aria-hidden className="shrink-0 text-xs text-tertiary">
            ·
          </span>
          <span className={unseenName(state === "unseen")}>{name}</span>
          <span className="shrink-0 pl-1 text-xs text-secondary">{word}</span>
        </h2>
        <Menu
          trigger={<IconButton icon={MoreIcon} size="sm" label={`「${name}」的更多操作`} noTooltip />}
        >
          {session.role === "leader" || session.role === "keeper" ? (
            <MenuItem icon={TeamIcon} onSelect={() => setSplit({ kind: "team" })}>
              队伍与任务
            </MenuItem>
          ) : null}
          <MenuItem icon={ChangesIcon} onSelect={() => setSplit({ kind: "changes" })}>
            改动
          </MenuItem>
          <MenuItem icon={LedgerIcon} onSelect={() => setSplit({ kind: "ledger" })}>
            账本
          </MenuItem>
          <MenuSeparator />
          <MenuItem icon={pinned ? UnpinIcon : PinIcon} onSelect={onTogglePin}>
            {pinned ? "取消钉住" : "钉到墙上"}
          </MenuItem>
        </Menu>
      </header>
      {workers.length ? (
        <div role="toolbar" aria-label={`${name} 的 Worker`} className="flex h-8 shrink-0 items-center gap-1 overflow-x-auto border-b border-border px-2">
          <span className="shrink-0 pr-1 text-xs text-secondary">Worker</span>
          {workers.map((w) => {
            const on = split?.kind === "worker" && split.id === w.id;
            const ws = wallState(hub, w);
            return (
              <Tooltip key={w.id} label={`${w.title} · ${WALL_STATE_WORD[ws]}`}>
                <button
                  type="button"
                  aria-pressed={on}
                  aria-label={`看 Worker「${w.title}」，${WALL_STATE_WORD[ws]}，只读`}
                  onClick={() => setSplit(on ? null : { kind: "worker", id: w.id })}
                  className={cn(
                    "flex h-6 max-w-48 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-xs outline-none focus-visible:outline-2 focus-visible:outline-focus",
                    on ? "bg-selected text-text" : "text-secondary hover:bg-hover hover:text-text",
                  )}
                >
                  <StatusMark size="sm" state={ws} />
                  <span className="min-w-0 truncate">{w.title}</span>
                </button>
              </Tooltip>
            );
          })}
        </div>
      ) : null}
      <div className="flex min-h-0 flex-1">
        <div className="min-w-0 flex-1">
          <SessionView key={session.id} sessionId={session.id} header={false} teamTab={false} showConnection={false} compactControls="auto" onOpenSession={onOpen} />
        </div>
        {split ? (
          <aside aria-label="分屏" className="flex w-1/2 max-w-120 min-w-80 shrink-0 flex-col border-l border-border bg-bg">
            {split.kind === "worker" ? (
              worker ? (
                <WorkerPane worker={worker} onClose={() => setSplit(null)} />
              ) : (
                <SplitHeader title="Worker 不在了" onClose={() => setSplit(null)} />
              )
            ) : (
              <>
                <SplitHeader title={split.kind === "team" ? "队伍与任务" : split.kind === "changes" ? "改动" : "账本"} onClose={() => setSplit(null)} />
                <div className="min-h-0 flex-1 overflow-y-auto">
                  {split.kind === "team" ? <TeamPage session={session} onWorker={(id) => setSplit({ kind: "worker", id })} onOpen={onOpen} /> : null}
                  {split.kind === "changes" ? <ChangesPage session={session} /> : null}
                  {split.kind === "ledger" ? (
                    <div className="py-3">
                      <LedgerView projectIds={[session.project]} />
                    </div>
                  ) : null}
                </div>
              </>
            )}
          </aside>
        ) : null}
      </div>
    </section>
  );
}

function SplitHeader({ title, onClose, children }: { title: string; onClose: () => void; children?: ReactNode }) {
  return (
    <div className="flex h-10 shrink-0 items-center gap-2 border-b border-border pr-1 pl-3">
      <h3 className="min-w-0 flex-1 truncate text-row font-medium text-text">{title}</h3>
      {children}
      <IconButton icon={CloseIcon} size="sm" label={`关掉「${title}」`} onClick={onClose} />
    </div>
  );
}

/** A Worker beside its Leader, read-only (it takes no words from the user here), with 停 for its turn. */
function WorkerPane({ worker, onClose }: { worker: Session; onClose: () => void }) {
  const hub = useHub();
  const transport = useTransport();
  const [stopping, setStopping] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const turns = hub.details[worker.id]?.turns ?? [];
  const working = worker.attention === "working";
  return (
    <>
      <SplitHeader title={`Worker · ${worker.title}`} onClose={onClose}>
        <span className="flex shrink-0 items-center gap-1 text-xs text-secondary">
          <ReadOnlyIcon aria-hidden className="size-3.5" />
          只读
        </span>
        {worker.caps.interrupt ? (
          <IconButton
            icon={StopIcon}
            size="sm"
            label={`停下 Worker「${worker.title}」这一轮`}
            disabled={!working}
            busy={stopping}
            onClick={() => {
              setStopping(true);
              setError(null);
              transport
                .interrupt(worker.id)
                .catch((e: unknown) => setError(`没停成：${e instanceof Error ? e.message : String(e)}`))
                .finally(() => setStopping(false));
            }}
          />
        ) : null}
      </SplitHeader>
      {error ? (
        <div className="px-3 pt-2">
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        </div>
      ) : null}
      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-3">
        {turns.length ? (
          <Timeline turns={turns} role={worker.role} live={working} now={hub.now} onRespond={(interactionId, resolution) => transport.respond(worker.id, interactionId, resolution)} />
        ) : (
          <p className="text-sm text-secondary">{worker.activity ?? worker.brief?.now ?? "它还没说什么"}</p>
        )}
      </div>
    </>
  );
}

/** 队伍与任务: the to-dos, then the Workers (each opens beside), or a Smith's Leaders. */
function TeamPage({ session, onWorker, onOpen }: { session: Session; onWorker: (id: string) => void; onOpen: (id: string) => void }) {
  const hub = useHub();
  const workers = tileWorkers(hub, session);
  const leaders = session.role === "keeper" ? hub.sessions.filter((s) => s.parentId === session.id && s.role === "leader" && !s.ended) : [];
  const todos = session.todos ?? [];
  return (
    <div className="flex flex-col gap-4 px-3 py-3">
      {todos.length ? (
        <section aria-label="待办" className="flex flex-col gap-1">
          <h4 className="text-xs text-secondary">{`待办 ${todos.filter((t) => t.status === "done").length}/${todos.length}`}</h4>
          <ul className="flex flex-col gap-0.5">
            {todos.map((t) => (
              <li key={t.id ?? t.text} className={t.status === "done" ? "text-row text-secondary line-through" : t.status === "in_progress" ? "text-row font-medium text-text" : "text-row text-text"}>
                {t.text}
              </li>
            ))}
          </ul>
        </section>
      ) : null}
      {workers.length ? (
        <List title="Worker" sessions={workers} onPick={onWorker} />
      ) : null}
      {leaders.length ? <List title="Leader" sessions={leaders} onPick={onOpen} /> : null}
      {!todos.length && !workers.length && !leaders.length ? <p className="text-sm text-secondary">没有待办，也没有队员</p> : null}
    </div>
  );
}

function List({ title, sessions, onPick }: { title: string; sessions: Session[]; onPick: (id: string) => void }) {
  const hub = useHub();
  return (
    <section aria-label={title} className="flex flex-col gap-1">
      <h4 className="text-xs text-secondary">{title}</h4>
      <ul className="flex flex-col">
        {sessions.map((s) => {
          const st = wallState(hub, s);
          return (
            <li key={s.id}>
              <button
                type="button"
                onClick={() => onPick(s.id)}
                aria-label={`${nameOf(s)}，${WALL_STATE_WORD[st]}`}
                className="flex h-7 w-full cursor-pointer items-center gap-2 rounded-md px-1.5 text-left text-row text-text outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus"
              >
                <StatusMark state={st} />
                <span className="min-w-0 flex-1 truncate">{nameOf(s)}</span>
                <span className="shrink-0 text-xs text-secondary">{WALL_STATE_WORD[st]}</span>
              </button>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** Every edit the session's turns hold, newest last. */
export function editsIn(hub: ReturnType<typeof useHub>, id: string): ToolCall[] {
  return (hub.details[id]?.turns ?? []).flatMap((t) => t.blocks.flatMap((b) => (b.kind === "tools" ? b.calls.filter((c) => c.kind === "edit") : [])));
}

/** 改动: the files and lines of its task, then each edit's diff as its turns have it. */
export function ChangesPage({ session }: { session: Session }) {
  const hub = useHub();
  const task = taskById(hub, session.taskId);
  const ids = [session.id, ...tileWorkers(hub, session).map((w) => w.id)];
  const edits = ids.flatMap((id) => editsIn(hub, id));
  const files = task?.edits ?? [];
  if (!files.length && !edits.length) return <p className="px-3 py-3 text-sm text-secondary">还没改文件</p>;
  return (
    <div className="flex flex-col gap-3 px-3 py-3">
      {files.length ? (
        <ul aria-label="改了的文件" className="flex flex-col">
          {files.map((f) => (
            <li key={f.path} className="flex h-7 items-center gap-2 text-row">
              <span className="min-w-0 flex-1 truncate font-mono text-xs text-text">{f.path}</span>
              <span className="shrink-0 text-xs tabular-nums">
                <span className="text-diff-added">+{f.added}</span> <span className="text-diff-removed">−{f.removed}</span>
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      {edits.map((e) => (e.diff ? <CodeBlock key={e.id} kind="diff" code={e.diff} caption={e.summary} label={`${e.summary} 的改动`} /> : null))}
      {files.length && !edits.some((e) => e.diff) ? <p className="text-xs text-secondary">逐行的改动在这份数据里没有</p> : null}
    </div>
  );
}
