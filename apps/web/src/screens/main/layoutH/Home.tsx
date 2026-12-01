import { useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { NAMES } from "@/model/names";
import { projectById, smithMachine } from "@/model/selectors";
import { failureText, putBack } from "@/model/transport";
import type { HubSnapshot, SessionView as Session } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AskKeeperIcon, BackIcon, ForwardIcon, ProjectIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { Reveal } from "@/ui/Reveal";

import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { treeReposOf, type Repo } from "../layoutI/model";
import { NeedYouList } from "../NeedYouList";
import { ConnectionLine, type OpenSession } from "../parts";
import { leaderGroups, soloCount, soloSplit, steadySplit } from "./fleet";
import { LeaderRow, ProjectTreeRow, SoloRow, type AskControls } from "./rows";
import { Rise, useArrived } from "./Rise";
import { HOME_PAGE } from "./TopBar";
import { asksUser } from "./useAsks";
import { useInside } from "./useInside";
import { useScrollEdgeKey } from "./useScrollEdge";

export { leaderGroups };

/** A project's live Leaders shown before 「还有 N 个」. */
const FOLD_AFTER = 3;

/** No sessions anywhere but the Fire Keeper. */
export function nothingAtAll(hub: HubSnapshot): boolean {
  return hub.sessions.every((s) => s.role === "super" || s.role === "worker" || s.ended);
}

/** The whole hub is empty: say so, and the one next step (5.1, 1.6). */
export function NoSessionsH({ onDispatch }: { onDispatch: () => void }) {
  return (
    <EmptyState
      icon={AskKeeperIcon}
      title="还没有会话"
      detail="派活给一个 Smith，它会拆成任务、开会话。"
      action={
        <Button variant="primary" onClick={onDispatch}>
          派活
        </Button>
      }
    />
  );
}

/**
 * 「需要你 N」 (IA-1 UPDATE): every conversation waiting on the user, listed at the
 * top of PhoneHome and FoldTree; tapping jumps straight to that conversation.
 */
export function NeedYouGroup({
  onOpen,
  selectedId,
}: {
  onOpen: OpenSession;
  selectedId?: string;
  compact?: boolean;
}) {
  return <NeedYouList variant="list" activeSessionId={selectedId} onSelect={(item) => onOpen(item.session.id)} />;
}

/**
 * 独行 (docs/layout.md 12.3): a solo session that waits on the user has a
 * row of its own, with its red dot, answered right there like the
 * Smiths' and the Leaders'; every other one, new or unread ones too, stays
 * folded in the one row 「独行 · N 个会话 ›」, which opens the whole list:
 * N counts them all, and it has no red dot. Nothing when there is none.
 * A row the user is on stays (held), and while the pointer or the focus
 * is in the group the rows keep the order they had (7.10).
 */
export function SoloGroup({ asks, onOpen, onSolo, selectedId }: { asks: AskControls; onOpen: OpenSession; onSolo: () => void; selectedId?: string }) {
  const hub = useHub();
  const live = soloSplit(hub, (s) => asks.askOf(s) !== undefined || asks.held(s.id));
  const group = useRef<HTMLElement>(null);
  const inside = useInside(group);
  const [keep, setKeep] = useState<string[] | null>(null);
  if (inside && !keep) setKeep(live.asking.map((s) => s.id));
  if (!inside && keep) setKeep(null);
  const { asking, folded } = steadySplit(live, inside ? keep : null);
  const count = soloCount({ asking, folded });
  if (count === 0) return null;
  return (
    <section ref={group} aria-label="独行">
      <ul className="flex flex-col gap-0.5">
        {asking.map((s) => (
          <li key={s.id}>
            <SoloRow session={s} asks={asks} onOpen={onOpen} selected={s.id === selectedId} />
          </li>
        ))}
        <li>
          <ListRow title={`独行 · ${count} 个会话`} chevron label={`独行，${count} 个会话`} onOpen={onSolo} />
        </li>
      </ul>
    </section>
  );
}

/** Folded 「已完成 N」 row indented under a project in layout H's tree (IA-1). */
export function EndedLeadersDisclosure({
  leaders,
  asks,
  selectedId,
  onOpen,
  compact = false,
}: {
  leaders: Session[];
  asks: AskControls;
  selectedId?: string;
  onOpen: OpenSession;
  compact?: boolean;
}) {
  const [open, setOpen] = useState(false);
  if (leaders.length === 0) return null;
  return (
    <div className="pl-8">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="mx-1 flex min-h-ctl-sm w-fit cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-xs text-secondary outline-none select-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      >
        <span className="tabular-nums">{`已完成 ${leaders.length}`}</span>
        <span aria-hidden className={cn("inline-flex shrink-0 transition-transform duration-fast ease-standard", open && "rotate-90")}>
          <ForwardIcon aria-hidden className="size-3.5 text-tertiary" />
        </span>
      </button>
      <Reveal open={open}>
        {open ? (
          <ul aria-label="已完成的 Leader" className="flex flex-col gap-0.5 pt-0.5">
            {leaders.map((l) => (
              <li key={l.id}>
                <LeaderRow leader={l} asks={asks} onOpen={onOpen} selected={l.id === selectedId} parts={compact ? ["doing", "time"] : undefined} />
              </li>
            ))}
          </ul>
        ) : null}
      </Reveal>
    </div>
  );
}

/**
 * Layout H's Agents page on a phone (IA-1): the same project tree!
 * Each project is a group header row (tap = Smith chat, trailing 派活 icon),
 * its live Leaders indented under it (tap = Leader), 「已完成 N」 folded,
 * then 独行 at the bottom. One state mark per row.
 */
export function PhoneHome({
  asks,
  onOpen,
  onOpenProjectChat,
  onSolo,
  onDispatch,
  onOpenPlugins,
}: {
  asks: AskControls;
  onOpen: OpenSession;
  onOpenProjectChat?: (repo: Repo) => void;
  onSolo: () => void;
  onDispatch: (projectId?: string) => void;
  onOpenPlugins?: () => void;
}) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const [unfolded, setUnfolded] = useState<ReadonlySet<string>>(new Set());
  const empty = nothingAtAll(hub);
  const arrived = useArrived(HOME_PAGE);
  const repos = empty ? [] : treeReposOf(hub);

  const openChat = (repo: Repo) => {
    if (onOpenProjectChat) {
      onOpenProjectChat(repo);
      return;
    }
    const target = repo.smith ?? repo.lastSmith;
    if (target) onOpen(target.id);
    else onDispatch(repo.projectId ?? repo.project);
  };

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <ConnectionLine />
      <div className="min-h-0 flex-1 overflow-y-auto pt-1 pb-6">
        <div className="flex flex-col gap-3 px-2">
          <div className="px-1">
            <HubPluginApprovalNotice onOpen={onOpenPlugins} padded={false} />
          </div>

          <NeedYouGroup onOpen={onOpen} />

          {repos.map((repo, index) => {
            const liveLeaders = repo.leaders.filter((l) => !l.ended);
            const endedLeaders = repo.leaders.filter((l) => l.ended);
            const all = unfolded.has(repo.key);
            const shown = all ? liveLeaders : liveLeaders.filter((l, i) => i < FOLD_AFTER || asksUser(hub, l));
            const more = liveLeaders.length - shown.length;
            const liveSmith = repo.smith ?? repo.smiths?.[0];
            return (
              <Rise key={repo.key} arrived={arrived} index={index}>
                <section aria-label={repo.project} className="flex flex-col gap-0.5">
                  <ProjectTreeRow
                    repo={repo}
                    asks={asks}
                    dispatching={Boolean(liveSmith && dispatchTo === liveSmith.id)}
                    onDispatch={(on) => {
                      if (liveSmith) setDispatchTo(on ? liveSmith.id : null);
                      else onDispatch(repo.projectId ?? repo.project);
                    }}
                    onOpenProjectChat={openChat}
                    onOpenSession={onOpen}
                  />
                  {shown.length > 0 || more > 0 ? (
                    <ul aria-label={`${repo.project} 的 Leader`} className="flex flex-col gap-0.5">
                      {shown.map((l) => (
                        <li key={l.id}>
                          <LeaderRow leader={l} asks={asks} onOpen={onOpen} depth={1} />
                        </li>
                      ))}
                      {more > 0 ? (
                        <li className="pl-8">
                          <ListRow
                            title={`还有 ${more} 个`}
                            chevron
                            label={`${repo.project} 还有 ${more} 个 Leader`}
                            onOpen={() => setUnfolded((now) => new Set(now).add(repo.key))}
                          />
                        </li>
                      ) : null}
                    </ul>
                  ) : null}
                  <EndedLeadersDisclosure leaders={endedLeaders} asks={asks} onOpen={onOpen} />
                </section>
              </Rise>
            );
          })}

          {empty ? <NoSessionsH onDispatch={() => onDispatch()} /> : null}

          <Rise arrived={arrived} index={repos.length}>
            <div className="pt-2">
              <SoloGroup asks={asks} onOpen={onOpen} onSolo={onSolo} />
            </div>
          </Rise>
        </div>
      </div>
    </div>
  );
}

/** Layout H view when opening a project that never had a Smith: dispatch line + 「项目」 button in header. */
export function NoSmithPageH({
  projectId,
  projectName,
  onBack,
  onOpenProject,
  onStarted,
  short = false,
}: {
  projectId: string;
  projectName: string;
  onBack?: () => void;
  onOpenProject?: (projectId: string) => void;
  onStarted: (sessionId: string) => void;
  short?: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const name = NAMES.keeper(projectName);
  const machine = smithMachine(hub, projectId);
  const repoAvatar = projectById(hub, projectId)?.repoAvatar;
  const { edge } = useScrollEdgeKey(`no-smith:${projectId}`);
  const hasProject = Boolean(onOpenProject && projectById(hub, projectId));

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header
        className={cn(
          "flex shrink-0 items-center gap-2 border-b bg-bg px-2 transition-colors duration-fast ease-out",
          short ? "h-11" : "h-12",
          edge ? "border-border" : "border-transparent",
        )}
      >
        {onBack ? <IconButton icon={BackIcon} size="sm" variant="ghost" label="回到列表" onClick={onBack} /> : <span className="w-1" />}
        <ProjectAvatar project={projectName} projectId={projectId} repoAvatar={repoAvatar} size="sm" />
        <div className="flex min-w-0 flex-1 flex-col">
          <h1 className="truncate text-base font-medium text-text">{projectName}</h1>
          {machine ? <span className="truncate text-xs text-secondary">{machine}</span> : null}
        </div>
        {hasProject ? (
          <Button size="sm" variant="secondary" onClick={() => onOpenProject?.(projectId)}>
            <ProjectIcon aria-hidden />
            项目
          </Button>
        ) : null}
      </header>
      <div className="flex flex-1 items-center justify-center p-6">
        <div className="flex w-full max-w-md flex-col gap-3">
          <EmptyState title={`${projectName} 还没有 ${NAMES.keeperWord}`} detail={`派活给它，会在 ${machine ?? "这个项目的电脑"} 上开一个 ${name}，它拆成任务、开 Leader。`} />
          <LineInput
            value={draft}
            onChange={setDraft}
            busy={busy}
            placeholder={`派活给 ${name}`}
            sendLabel={`发给 ${name}，开一个 ${NAMES.keeperWord}`}
            onSend={(text) => {
              setBusy(true);
              setError("");
              transport
                .askKeeper(projectId, text)
                .then((id) => {
                  if (id) onStarted(id);
                })
                .catch((e: unknown) => {
                  if (putBack(e)) setDraft(text);
                  setError(failureText("没开成", e));
                })
                .finally(() => setBusy(false));
            }}
          />
          {busy ? <Notice tone="info">{`正在开 ${name}，可能要一分钟`}</Notice> : null}
          {error ? (
            <Notice tone="error" onDismiss={() => setError("")}>
              {error}
            </Notice>
          ) : null}
        </div>
      </div>
    </div>
  );
}
