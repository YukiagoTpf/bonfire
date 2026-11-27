import { useState, type ReactNode } from "react";

import { keeperRow } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { leaderStatus, leaderStatusSpoken, ALL_LEADER_STATUS_PARTS, type LeaderStatusPart } from "@/model/leaderStatus";
import { keeperHome, keeperName, sessionName } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { useNames } from "@/model/names";
import { ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { AskKeeperIcon, BackIcon, ComputerIcon, SuperAgentIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";
import { DECK_SHORTCUT_HINT } from "@/ui/SwipeDeck";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";
import { StateText } from "../../cards/StateText";
import { SessionView } from "../../session/SessionView";
import { SessionRow, type OpenSession } from "../parts";

/** The SuperAgent's button in a header or the rail (⌘J, only in the hover label, 8.11). */
export function SuperButton({ onClick, open = false }: { onClick: () => void; open?: boolean }) {
  return (
    <IconButton
      icon={SuperAgentIcon}
      label={open ? "收起 SuperAgent" : "打开 SuperAgent"}
      hint={DECK_SHORTCUT_HINT}
      keyShortcuts={DECK_SHORTCUT_HINT === "⌘J" ? "Meta+J" : "Control+J"}
      aria-pressed={open}
      onClick={onClick}
    />
  );
}

/** What the SuperAgent last noted from the user: what 「交给 …」 hands over. */
function latestIdea(snapshot: ReturnType<typeof useHub>, superId: string): string {
  const turns = snapshot.details[superId]?.turns ?? [];
  return turns.findLast((t) => t.cause === "you")?.prompt ?? "";
}

/**
 * The SuperAgent's page, on the deck to the right of where the user was.
 * Come from a project's session, a line right above its input hands the
 * latest idea to that project's Keeper (the SuperAgent swipe, rule 6): in
 * the demo it sends the user's last note to the Keeper.
 */
export function SuperAgentPage({
  fromProject,
  onBack,
  headerActions,
}: {
  /** The project of the session the user came from, if any. */
  fromProject?: string;
  onBack?: () => void;
  headerActions?: ReactNode;
}) {
  const hub = useHub();
  const transport = useTransport();
  const agent = keeperHome(hub).superAgent;
  // The handover from this page: sending, done (said for 2 s, then the line goes), or failed.
  const [handed, setHanded] = useState<{ project: string; phase: "busy" | "done" | "gone" | "failed"; error?: string } | null>(null);
  if (!agent) return <EmptyState title="没有 SuperAgent" detail="Firelink 上还没有你的 SuperAgent。" />;
  const idea = latestIdea(hub, agent.id);
  const keeper = fromProject ? hub.sessions.find((s) => s.role === "keeper" && s.project === fromProject && !s.ended) : undefined;
  const mine = handed && handed.project === fromProject ? handed : null;
  let line: ReactNode = null;
  if (fromProject && keeper && idea && mine?.phase !== "gone") {
    const target = `${fromProject} Keeper`;
    if (mine?.phase === "done") {
      line = (
        <Notice tone="done" onDismiss={() => setHanded({ project: fromProject, phase: "gone" })}>
          {`已交给 ${target}`}
        </Notice>
      );
    } else if (mine?.phase === "failed") {
      line = (
        <Notice tone="error" onDismiss={() => setHanded(null)}>
          {`没交给 ${target}：${mine.error ?? ""}`}
        </Notice>
      );
    } else {
      line = (
        <Notice
          tone="info"
          live={false}
          onOpen={() => {
            if (mine?.phase === "busy") return;
            setHanded({ project: fromProject, phase: "busy" });
            transport.askKeeper(fromProject, `SuperAgent 转来的想法：${idea}`).then(
              () => setHanded({ project: fromProject, phase: "done" }),
              (e: unknown) => setHanded({ project: fromProject, phase: "failed", error: e instanceof Error ? e.message : String(e) }),
            );
          }}
        >
          {`把最近的想法交给 ${target}`}
        </Notice>
      );
    }
  }
  return (
    <SessionView
      sessionId={agent.id}
      showConnection={false}
      compactControls="auto"
      teamTab={false}
      onBack={onBack}
      headerActions={headerActions}
      composerAccessory={line}
    />
  );
}

/** Which parts a Leader's second line shows: all of them, the words cut first (7.8). */
const LEADER_PARTS: readonly LeaderStatusPart[] = ALL_LEADER_STATUS_PARTS;

/**
 * A Leader in two lines (layout E's phone and tree columns): its task
 * emoji and goal; its state in words, what it is on, to-dos, lines,
 * time, Workers (LeaderStatusLine). One element for screen readers.
 */
export function LeaderTwoLine({
  leader,
  selected = false,
  onOpen,
  project = false,
  parts = LEADER_PARTS,
}: {
  leader: Session;
  selected?: boolean;
  onOpen: OpenSession;
  /** Say the project too: off under a project's title (0.4). */
  project?: boolean;
  parts?: readonly LeaderStatusPart[];
}) {
  const hub = useHub();
  const names = useNames();
  const status = leaderStatus(leader, hub.now);
  const name = sessionName(leader);
  const word = leader.ended ? "熄火" : names.attention(leader.attention);
  const spoken = leaderStatusSpoken(status, new Set(parts));
  return (
    <div className={cn("relative flex min-w-0 items-start gap-3 px-4 py-2 transition-colors duration-fast", selected ? "bg-selected" : "hover:bg-hover")}>
      <button
        type="button"
        aria-label={`${name}${project ? `，${leader.project}` : ""}，${word}${spoken ? `，${spoken}` : ""}`}
        aria-current={selected ? "true" : undefined}
        onClick={() => onOpen(leader.id)}
        className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
      />
      <span className="pointer-events-none pt-0.5">
        <SessionAvatar project={leader.project} agent={leader.agent} emoji={leader.emoji} size="sm" />
      </span>
      <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-baseline gap-1.5">
          <span className="min-w-0 truncate text-sm text-text">{name}</span>
          {project ? <span className="shrink-0 text-xs text-secondary">· {leader.project}</span> : null}
        </span>
        <span className="flex min-w-0 items-center gap-1 text-xs">
          <span className="shrink-0">
            <StateLabel tone={leader.ended ? "offline" : ATTENTION_TONE[leader.attention]}>{word}</StateLabel>
          </span>
          <span aria-hidden className="shrink-0 text-secondary">
            ·
          </span>
          <span className="min-w-0 flex-1">
            <LeaderStatusLine status={status} parts={parts} />
          </span>
        </span>
      </span>
    </div>
  );
}

/**
 * A Keeper with its dispatch button (layout E's phone, 19-agy M1): two
 * lines, its name and its state, so a phone's cover screen shows 等你,
 * every Keeper and the first Leader at once; what it asks is in 等你
 * above, what it says is one tap away. The row opens its conversation;
 * the one trailing control (1.4) opens the quick-send box right where
 * the user is.
 */
export function KeeperDispatchRow({
  keeper,
  selected = false,
  onOpen,
  onDispatch,
}: {
  keeper: Session;
  selected?: boolean;
  onOpen: OpenSession;
  onDispatch: (keeper: Session) => void;
}) {
  const hub = useHub();
  const data = keeperRow(hub, keeper);
  return (
    <ListRow
      size="lg"
      avatar={<ProjectAvatar project={data.project} />}
      title={data.name}
      qualifier={data.where}
      subtitle={<StateText state={data.state} />}
      aside={
        data.faces.length ? (
          <span className="flex items-center gap-1 pt-1">
            {data.faces.map((face) => (
              <SessionAvatar key={face.id} project={face.project} agent={face.agent} emoji={face.emoji} size="xs" badge={false} />
            ))}
            {data.moreFaces ? <span className="text-xs text-secondary">+{data.moreFaces}</span> : null}
          </span>
        ) : undefined
      }
      trailing={<IconButton icon={AskKeeperIcon} label={`跟 ${keeperName(hub, keeper)} 说`} onClick={() => onDispatch(keeper)} />}
      selected={selected}
      label={`${data.name}${data.where ? ` · ${data.where}` : ""}，${data.state.text}${data.state.detail ? `，${data.state.detail}` : ""}`}
      onOpen={() => onOpen(keeper.id)}
    />
  );
}

/** 独行: sessions without a team, by attention (docs/layout.md 11.2), as a page with a way back. */
export function SoloList({ selectedId, onOpen, onBack, backLabel }: { selectedId?: string; onOpen: OpenSession; onBack?: () => void; backLabel: string }) {
  const hub = useHub();
  const solo = keeperHome(hub).solo;
  const groups = (["new", "working", "quiet"] as const)
    .map((attention) => ({ attention, list: solo.filter((s) => s.attention === attention) }))
    .filter((g) => g.list.length);
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex min-h-14 items-center gap-2 px-2 py-2">
        {onBack ? <IconButton icon={BackIcon} label={backLabel} onClick={onBack} /> : <span className="w-2" />}
        <h2 className="text-base font-medium text-text">独行</h2>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto pb-6">
        {groups.length === 0 ? <p className="px-4 py-2 text-sm text-secondary">没有独行的会话</p> : null}
        {groups.map((g) => (
          <section key={g.attention} aria-label={ATTENTION_WORD[g.attention]}>
            <SectionHeader title={ATTENTION_WORD[g.attention]} count={g.list.length} />
            <ul>
              {g.list.map((s) => (
                <li key={s.id}>
                  <SessionRow session={s} selected={s.id === selectedId} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </div>
  );
}

/** 「电脑」: each computer, online or not, and what runs there (read-only here). */
export function MachinesList() {
  const hub = useHub();
  if (hub.machines.length === 0) return <EmptyState title="没有电脑连上来" detail="在电脑上运行 bonfire kindle，把它连到 Firelink。" />;
  return (
    <ul className="flex flex-col">
      {hub.machines.map((m) => {
        const here = hub.sessions.filter((s) => s.machine === m.name && !s.ended && s.role !== "super");
        const working = here.filter((s) => s.attention === "working").length;
        const waiting = here.filter((s) => s.attention === "waiting" && s.role !== "worker").length;
        const parts = [`${here.length} 个会话`, working ? `${working} 个工作中` : "", waiting ? `${waiting} 件等你` : ""].filter(Boolean);
        return (
          <li key={m.id} className="flex items-center gap-3 px-4 py-3">
            <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-surface-sunken text-secondary">
              <ComputerIcon className="size-4.5" />
            </span>
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="truncate text-sm text-text">{m.name}</span>
              <span className="truncate text-xs text-secondary">{parts.join(" · ")}</span>
            </span>
            <span className="shrink-0 text-xs">
              <StateLabel tone={m.online ? "idle" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>
            </span>
          </li>
        );
      })}
    </ul>
  );
}

/** A page's title where it has nothing else in its header. */
export function PageTitle({ title }: { title: string }) {
  return (
    <div className="flex min-h-14 items-center px-4 py-2">
      <h1 className="text-base font-medium text-text">{title}</h1>
    </div>
  );
}
