import { useEffect, useState } from "react";

import { keeperRow } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { leaderStatus, leaderStatusSpoken, ALL_LEADER_STATUS_PARTS, type LeaderStatusPart } from "@/model/leaderStatus";
import { keeperState, sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { agentName, ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { NAMES } from "@/model/names";
import { failureText, putBack } from "@/model/transport";
import { useDraftId } from "@/model/messageId";
import { ProjectAvatar, SessionAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { AskKeeperIcon, CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { Reveal } from "@/ui/Reveal";
import { StateLabel, StatusDot } from "@/ui/StatusDot";

import { LeaderStatusLine } from "../../cards/LeaderStatusLine";
import type { OpenSession } from "../parts";
import { AskPanel } from "./AskPanel";
import { nameOf, smithName } from "./names";
import { ANSWERED_MS, askLine, askSpoken, type Ask } from "./useAsks";

/** A row answered in words while the Firelink still shows it waiting (5.11). */
const ANSWERED_WORD = "已回答";

/** What the rows of one list share: who has something to answer, which one is open. */
export interface AskControls {
  askOf: (s: Session) => Ask | undefined;
  /** A row the user is on: an answer on its way or still said (5.11), or words in its line. It keeps its place. */
  held: (id: string) => boolean;
  /** Answered in words, while the Firelink still shows the question: no red dot, 「已回答」. */
  answered: (id: string) => boolean;
  expanded: string | null;
  toggle: (id: string) => void;
  collapse: () => void;
}

/**
 * The red dot: something there waits for the user's answer. Never alone:
 * the row's words say what (4.3). It pops in once when the question
 * comes (@starting-style), then stays still (9.1).
 */
export function AskDot({ inline = false }: { inline?: boolean }) {
  return (
    <span aria-hidden className={cn("inline-flex shrink-0 transition duration-slow ease-spring starting:scale-0 starting:opacity-0", inline && "align-middle")}>
      <StatusDot tone="waiting" />
    </span>
  );
}

/**
 * A Smith's row (layout H's phone and Fold home): the project's avatar,
 * 「acme-api Smith」 and where it runs, then its state, or what it asks
 * beside a red dot. Its Leaders' faces are left out: the Leaders are
 * listed right under it (0.4). The row opens its conversation; with a red dot it
 * opens the question right under it instead. The one trailing control
 * (1.4) is 「派活」: a line opens right under the row.
 */
export function SmithRow({
  keeper,
  asks,
  onOpen,
  selected = false,
  dispatching,
  onDispatch,
  compact = false,
}: {
  keeper: Session;
  asks: AskControls;
  onOpen: OpenSession;
  selected?: boolean;
  dispatching: boolean;
  onDispatch: (open: boolean) => void;
  /** A narrow tree (the Fold's 264 px): one size smaller. */
  compact?: boolean;
}) {
  const hub = useHub();
  const data = keeperRow(hub, keeper);
  const ask = asks.askOf(keeper);
  const name = NAMES.keeper(keeper.project);
  const state = asks.answered(keeper.id) ? { tone: "idle" as const, text: ANSWERED_WORD } : keeperState(hub, keeper);
  const open = asks.expanded === keeper.id && ask;
  const [sent, setSent] = useState<string | null>(null);
  useEffect(() => {
    if (!sent) return;
    const timer = setTimeout(() => setSent(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [sent]);
  return (
    <div data-row={keeper.id}>
      <ListRow
        size={compact ? "md" : "lg"}
        avatar={<ProjectAvatar project={keeper.project} projectId={keeper.projectId} repoAvatar={keeper.repoAvatar} size={compact ? "sm" : undefined} />}
        title={name}
        qualifier={data.where}
        subtitle={
          ask ? (
            // The dot leads the question, as a state's dot leads its word; never alone on a line of its own in a narrow tree.
            <span className="text-secondary">
              <span className="mr-1.5">
                <AskDot inline />
              </span>
              {askLine(ask.data)}
            </span>
          ) : (
            <span className={state.tone === "working" ? "text-working-text" : "text-idle-text"}>
              <span className="mr-1.5 inline-flex align-middle">
                <StatusDot tone={state.tone === "working" ? "working" : "idle"} />
              </span>
              {/* Wraps rather than cuts in a narrow tree at large text (3.5). */}
              {state.text}
            </span>
          )
        }
        trailing={
          <IconButton
            icon={dispatching ? CloseIcon : AskKeeperIcon}
            label={dispatching ? `收起派活给 ${name} 的输入框` : `派活给 ${name}`}
            aria-expanded={dispatching}
            onClick={() => onDispatch(!dispatching)}
          />
        }
        selected={selected}
        expanded={ask ? Boolean(open) : undefined}
        label={`${smithName(hub, keeper)}，${ask ? `${askSpoken()}：${askLine(ask.data)}` : state.text}`}
        onOpen={() => (ask ? asks.toggle(keeper.id) : onOpen(keeper.id))}
      />
      <Reveal open={Boolean(open)}>{open ? <AskPanel key={ask.question} ask={ask} inset onOpen={() => onOpen(keeper.id)} onClose={asks.collapse} /> : null}</Reveal>
      <Reveal open={dispatching}>
        {dispatching ? (
          <DispatchLine
            keeper={keeper}
            onSent={(text) => {
              onDispatch(false);
              setSent(text);
            }}
          />
        ) : null}
      </Reveal>
      {sent ? (
        <div className="px-4 pb-3">
          <Notice tone="done" onOpen={() => onOpen(keeper.id)}>
            {`已发给 ${name}`}
          </Notice>
        </div>
      ) : null}
    </div>
  );
}

/**
 * 「派活」 in place (layout H): one line under the Smith's row, for that
 * Smith. It says where the Smith runs and how a line lands while it
 * works; Enter sends (not while the input method composes, 3.6); a
 * failure keeps the words and says why, right here.
 */
export function DispatchLine({ keeper, onSent }: { keeper: Session; onSent: (text: string) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const [draft, setDraft] = useState("");
  const draftId = useDraftId();
  const [error, setError] = useState<string | null>(null);
  const name = NAMES.keeper(keeper.project);
  const live = sessionById(hub, keeper.id) ?? keeper;
  const where = `${live.machine} · ${live.attention === "working" ? "工作中，等这轮结束再发" : "空闲"}`;
  return (
    <div className="flex flex-col gap-1.5 px-4 pb-3">
      <span className="truncate text-xs text-secondary">{where}</span>
      <LineInput
        value={draft}
        onChange={setDraft}
        focusOnMount
        placeholder={`派活给 ${name}`}
        sendLabel={`发给 ${name}`}
        onSend={(text) => {
          setError(null);
          transport.send(keeper.id, text, undefined, draftId.for(text)).then(
            () => {
              draftId.sent();
              onSent(text);
            },
            (e: unknown) => {
              if (putBack(e)) setDraft(text);
              setError(failureText("没发出去", e));
            },
          );
        }}
      />
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}

/**
 * A Leader in two lines (layout H's phone, Fold and lists): its task
 * emoji and goal; then its state in words and what it is on
 * (LeaderStatusLine), or, when it asks, a red dot and its question. One
 * element for screen readers; a waiting one opens its question in place.
 */
export function LeaderRow({
  leader,
  asks,
  onOpen,
  selected = false,
  project = false,
  parts = ALL_LEADER_STATUS_PARTS,
  depth = 0,
}: {
  leader: Session;
  asks: AskControls;
  onOpen: OpenSession;
  selected?: boolean;
  /** Say the project too: off under a project's title (0.4). */
  project?: boolean;
  parts?: readonly LeaderStatusPart[];
  /** One step in, under its Smith in a tree. */
  depth?: 0 | 1;
}) {
  const hub = useHub();
  const status = leaderStatus(leader, hub.now);
  const name = nameOf(leader);
  const ask = asks.askOf(leader);
  const open = asks.expanded === leader.id && ask;
  // A Worker's question on its Leader's row says whose it is, as layout I's Leader table does.
  const line = ask ? `${ask.worker ? `${nameOf(ask.worker)}（Worker）：` : ""}${askLine(ask.data)}` : "";
  const answered = asks.answered(leader.id);
  const word = leader.ended ? "熄火" : answered ? ANSWERED_WORD : ATTENTION_WORD[leader.attention];
  const spoken = leaderStatusSpoken(status, new Set(parts));
  return (
    <div data-row={leader.id}>
      <div className={cn("relative flex min-w-0 items-start gap-3 py-2 pr-4 transition-colors duration-fast", depth ? "pl-8" : "pl-4", selected ? "bg-selected" : "hover:bg-hover")}>
        <button
          type="button"
          aria-label={`${name}${project ? `，${leader.project}` : ""}，${ask ? `${askSpoken()}：${line}` : `${word}${spoken ? `，${spoken}` : ""}`}`}
          aria-current={selected ? "true" : undefined}
          aria-expanded={ask ? Boolean(open) : undefined}
          onClick={() => (ask ? asks.toggle(leader.id) : onOpen(leader.id))}
          className="absolute inset-0 cursor-pointer outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
        />
        <span className="pointer-events-none pt-0.5">
          <SessionAvatar
            project={leader.project}
            projectId={leader.projectId}
            agent={leader.agent}
            model={leader.model}
            emoji={leader.emoji}
            repoAvatar={leader.repoAvatar}
            size={depth ? "sm" : "md"}
          />
        </span>
        <span aria-hidden className="pointer-events-none flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="min-w-0 truncate text-sm text-text">{name}</span>
            {project ? <span className="shrink-0 text-xs text-secondary">· {leader.project}</span> : null}
          </span>
          {ask ? (
            // The red dot leads the question as a state's dot leads its word (the line below, otherwise).
            <span className="min-w-0 truncate text-xs text-secondary">
              <span className="mr-1.5">
                <AskDot inline />
              </span>
              {line}
            </span>
          ) : (
            <span className="flex min-w-0 items-center gap-1 text-xs tabular-nums">
              <span className="shrink-0">
                <StateLabel tone={leader.ended ? "offline" : answered ? "idle" : ATTENTION_TONE[leader.attention]}>{word}</StateLabel>
              </span>
              <span aria-hidden className="shrink-0 text-secondary">
                ·
              </span>
              <span className="min-w-0 flex-1">
                <LeaderStatusLine status={status} parts={parts} />
              </span>
            </span>
          )}
        </span>
      </div>
      <Reveal open={Boolean(open)}>{open ? <AskPanel key={ask.question} ask={ask} inset onOpen={() => onOpen(ask.worker?.id ?? leader.id)} onClose={asks.collapse} /> : null}</Reveal>
    </div>
  );
}

/** A solo session (独行) in layout H's lists: what it asks beside a red dot, else its state; waiting ones open in place. */
export function SoloRow({ session, asks, onOpen, selected = false }: { session: Session; asks: AskControls; onOpen: OpenSession; selected?: boolean }) {
  const ask = asks.askOf(session);
  const name = nameOf(session);
  const open = asks.expanded === session.id && ask;
  const answered = asks.answered(session.id);
  const word = answered ? ANSWERED_WORD : ATTENTION_WORD[session.attention];
  const where = [session.project, agentName(session.agent), session.machine].filter(Boolean).join(" · ");
  return (
    <div data-row={session.id}>
      <ListRow
        avatar={
          <SessionAvatar
            project={session.project}
            projectId={session.projectId}
            agent={session.agent}
            model={session.model}
            emoji={session.emoji}
            repoAvatar={session.repoAvatar}
          />
        }
        title={name}
        subtitle={ask ? askLine(ask.data) : `${word} · ${where}`}
        tone={ask ? "waiting" : answered ? "idle" : ATTENTION_TONE[session.attention]}
        selected={selected}
        expanded={ask ? Boolean(open) : undefined}
        label={`${name}，${ask ? `${askSpoken()}：${askLine(ask.data)}` : word}`}
        onOpen={() => (ask ? asks.toggle(session.id) : onOpen(session.id))}
      />
      <Reveal open={Boolean(open)}>{open ? <AskPanel key={ask.question} ask={ask} inset onOpen={() => onOpen(session.id)} onClose={asks.collapse} /> : null}</Reveal>
    </div>
  );
}
