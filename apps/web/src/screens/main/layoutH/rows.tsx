import { useEffect, useState } from "react";

import { keeperRow } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import { leaderStatus, leaderStatusSpoken, ALL_LEADER_STATUS_PARTS, type LeaderStatusPart } from "@/model/leaderStatus";
import { hasSessionDraft, keeperState, lastWords, projectById, sessionById } from "@/model/selectors";
import { hasParentToldTrouble, parentToldLabel, stalledParentToldText, troubleLineText } from "@/model/trouble";
import type { SessionView as Session } from "@/model/types";
import { agentName, ATTENTION_TONE, ATTENTION_WORD } from "@/model/words";
import { NAMES } from "@/model/names";
import { appendWithdrawn, failureText, putBack } from "@/model/transport";
import { useDraftId } from "@/model/messageId";
import { useSessionDraft } from "@/model/useSessionDraft";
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
import { ParentToldNote, TroubleText } from "../../session/TroubleNotice";
import { DraftMark } from "../DraftMark";
import type { Repo } from "../layoutI/model";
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
 * A Keeper's row (layout H's phone and Fold home): the project's avatar,
 * 「acme-api Keeper」 and where it runs, then its state, or what it asks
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
  look = "auto",
  title: titleOverride,
  showLastLine = false,
}: {
  keeper: Session;
  asks: AskControls;
  onOpen: OpenSession;
  selected?: boolean;
  dispatching: boolean;
  onDispatch: (open: boolean) => void;
  /** A narrow tree (the Fold's 264 px): one size smaller. */
  compact?: boolean;
  look?: "auto" | "inset" | "bleed";
  title?: string;
  showLastLine?: boolean;
}) {
  const hub = useHub();
  const data = keeperRow(hub, keeper);
  const ask = asks.askOf(keeper);
  const name = NAMES.keeper(keeper.project);
  const displayTitle = titleOverride ?? name;
  const state = asks.answered(keeper.id) ? { tone: "idle" as const, text: ANSWERED_WORD } : keeperState(hub, keeper);
  const parentTold = hasParentToldTrouble(hub, keeper) && keeper.trouble;
  const lastLine = showLastLine ? lastWords(hub, keeper.id) || keeper.brief?.now : undefined;
  const idleText = lastLine && state.tone === "idle" ? lastLine : state.text;
  const open = asks.expanded === keeper.id && ask;
  const askSummary = ask ? (ask.trouble ? troubleLineText(ask.trouble, hub.now) : askLine(ask.data)) : "";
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
        look={look}
        avatar={<ProjectAvatar project={keeper.project} projectId={keeper.projectId} repoAvatar={keeper.repoAvatar} size={compact ? "sm" : undefined} />}
        title={displayTitle}
        qualifier={data.where}
        subtitle={
          ask ? (
            // The dot leads the question, as a state's dot leads its word; never alone on a line of its own in a narrow tree.
            <span className="text-sm text-waiting-text">
              <span className="mr-1.5 inline-flex align-middle">
                <AskDot inline />
              </span>
              {ask.trouble ? <TroubleText trouble={ask.trouble} /> : askLine(ask.data)}
            </span>
          ) : (
            <span className={state.tone === "working" ? "text-working-text" : "text-idle-text"}>
              <span className="mr-1.5 inline-flex align-middle">
                <StatusDot tone={state.tone === "working" ? "working" : "idle"} />
              </span>
              {/* Wraps rather than cuts in a narrow tree at large text (3.5). */}
              {parentTold ? (
                <>
                  {idleText} · <ParentToldNote session={keeper} />
                </>
              ) : (
                idleText
              )}
            </span>
          )
        }
        trailing={
          <IconButton
            icon={dispatching ? CloseIcon : AskKeeperIcon}
            label={dispatching ? `收起派活给 ${name} 的输入框` : `派活给 ${name}`}
            aria-expanded={dispatching}
            size={compact ? "sm" : "md"}
            onClick={() => onDispatch(!dispatching)}
          />
        }
        meta={hasSessionDraft(keeper) ? <DraftMark /> : undefined}
        selected={selected}
        expanded={ask ? Boolean(open) : undefined}
        label={`${smithName(hub, keeper)}，${ask ? `${askSpoken()}：${askSummary}` : state.text}${hasSessionDraft(keeper) ? "，草稿" : ""}`}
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
        <div className="mx-1 pt-1 pb-2 in-[[data-card]]:mx-0 in-[[data-card]]:px-4 in-[[data-card]]:pt-0 in-[[data-card]]:pb-3">
          <Notice tone="done" onOpen={() => onOpen(keeper.id)}>
            {`已发给 ${name}`}
          </Notice>
        </div>
      ) : null}
    </div>
  );
}

/**
 * 「派活」 in place (layout H): one line under the Keeper's row, for that
 * Keeper. It says where the Keeper runs and how a line lands while it
 * works; Enter sends (not while the input method composes, 3.6); a
 * failure keeps the words and says why, right here.
 */
export function DispatchLine({ keeper, onSent }: { keeper: Session; onSent: (text: string) => void }) {
  const hub = useHub();
  const transport = useTransport();
  const [draft, setDraft, setDraftComposing] = useSessionDraft(transport, keeper.id, `dispatch:${keeper.id}`);
  const draftId = useDraftId();
  const [error, setError] = useState<string | null>(null);
  const name = NAMES.keeper(keeper.project);
  const live = sessionById(hub, keeper.id) ?? keeper;
  const where = `${live.machine} · ${live.attention === "working" ? "工作中，等这轮结束再发" : "空闲"}`;
  return (
    <div className="mx-1 mt-1 mb-2 flex flex-col gap-1.5 rounded-lg border border-border bg-surface p-3 in-[[data-card]]:mx-0 in-[[data-card]]:mt-0 in-[[data-card]]:mb-0 in-[[data-card]]:rounded-none in-[[data-card]]:border-0 in-[[data-card]]:bg-transparent in-[[data-card]]:px-4 in-[[data-card]]:pt-1 in-[[data-card]]:pb-3">
      <span className="truncate text-xs text-tertiary">{where}</span>
      <LineInput
        value={draft}
        onChange={setDraft}
        onCompositionChange={setDraftComposing}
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
              if (putBack(e)) setDraft((current) => appendWithdrawn(current, text));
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
  look = "auto",
}: {
  leader: Session;
  asks: AskControls;
  onOpen: OpenSession;
  selected?: boolean;
  /** Say the project too: off under a project's title (0.4). */
  project?: boolean;
  parts?: readonly LeaderStatusPart[];
  /** One step in, under its Keeper in a tree. */
  depth?: 0 | 1;
  look?: "auto" | "inset" | "bleed";
}) {
  const hub = useHub();
  const status = leaderStatus(leader, hub.now);
  const name = nameOf(leader);
  const ask = asks.askOf(leader);
  const open = asks.expanded === leader.id && ask;
  const parentTold = !ask && hasParentToldTrouble(hub, leader) && leader.trouble;
  // A Worker's question on its Leader's row says whose it is, as layout I's Leader table does.
  const askText = ask ? (ask.trouble ? troubleLineText(ask.trouble, hub.now) : askLine(ask.data)) : "";
  const line = ask ? `${ask.worker ? `${nameOf(ask.worker)}（Worker）：` : ""}${askText}` : "";
  const answered = asks.answered(leader.id);
  const word = leader.ended ? "熄火" : answered ? ANSWERED_WORD : ATTENTION_WORD[leader.attention];
  const spoken = parentTold
    ? stalledParentToldText(Math.max(0, hub.now - parentTold.sinceMs), parentToldLabel(hub, leader))
    : leaderStatusSpoken(status, new Set(parts));
  return (
    <div data-row={leader.id}>
      <ListRow
        inset={depth === 1}
        look={look}
        avatar={
          <SessionAvatar
            project={leader.project}
            projectId={leader.projectId}
            agent={leader.agent}
            model={leader.model}
            emoji={leader.emoji}
            repoAvatar={leader.repoAvatar}
            size={depth ? "sm" : "md"}
          />
        }
        title={name}
        qualifier={project ? leader.project : undefined}
        subtitle={
          ask ? (
            // The red dot leads the question as a state's dot leads its word (the line below, otherwise).
            <span className="text-sm text-waiting-text">
              <span className="mr-1.5 inline-flex align-middle">
                <AskDot inline />
              </span>
              {ask.worker ? `${nameOf(ask.worker)}（Worker）：` : null}
              {ask.trouble ? <TroubleText trouble={ask.trouble} /> : askLine(ask.data)}
            </span>
          ) : (
            <span className="flex min-w-0 items-center gap-1 text-xs tabular-nums">
              <span className="shrink-0">
                <StateLabel tone={leader.ended ? "offline" : answered ? "idle" : ATTENTION_TONE[leader.attention]}>{word}</StateLabel>
              </span>
              <span aria-hidden className="shrink-0 text-secondary">
                ·
              </span>
              <span className="min-w-0 flex-1 truncate">
                {parentTold ? <ParentToldNote session={leader} /> : <LeaderStatusLine status={status} parts={parts} />}
              </span>
            </span>
          )
        }
        meta={hasSessionDraft(leader) ? <DraftMark /> : undefined}
        selected={selected}
        expanded={ask ? Boolean(open) : undefined}
        label={`${name}${project ? `，${leader.project}` : ""}，${ask ? `${askSpoken()}：${line}` : `${word}${spoken ? `，${spoken}` : ""}`}${hasSessionDraft(leader) ? "，草稿" : ""}`}
        onOpen={() => (ask ? asks.toggle(leader.id) : onOpen(leader.id))}
      />
      <Reveal open={Boolean(open)}>{open ? <AskPanel key={ask.question} ask={ask} inset onOpen={() => onOpen(ask.worker?.id ?? leader.id)} onClose={asks.collapse} /> : null}</Reveal>
    </div>
  );
}

/**
 * A project group header row in layout H's tree (IA-1):
 * project avatar, project name, Keeper state (or red dot when Keeper asks — one
 * mark per row), and trailing 「派活」 icon. Tap opens Keeper chat (or expands
 * AskPanel when Keeper asks).
 */
export function ProjectTreeRow({
  repo,
  asks,
  selected = false,
  dispatching,
  onDispatch,
  onOpenProjectChat,
  onOpenSession,
  compact = false,
}: {
  repo: Repo;
  asks: AskControls;
  selected?: boolean;
  dispatching: boolean;
  onDispatch: (open: boolean) => void;
  onOpenProjectChat: (repo: Repo) => void;
  onOpenSession: OpenSession;
  compact?: boolean;
}) {
  const hub = useHub();
  const [sent, setSent] = useState<string | null>(null);
  useEffect(() => {
    if (!sent) return;
    const timer = setTimeout(() => setSent(null), ANSWERED_MS);
    return () => clearTimeout(timer);
  }, [sent]);

  const smiths = repo.smiths && repo.smiths.length > 0 ? repo.smiths : repo.smith ? [repo.smith] : [];
  const askingSmith = smiths.find((s) => asks.askOf(s) !== undefined);
  const liveSmith = askingSmith ?? smiths[0];
  const anySmith = liveSmith ?? repo.lastSmith;
  const repoAvatar = projectById(hub, repo.projectId)?.repoAvatar ?? anySmith?.repoAvatar;
  const name = NAMES.keeper(repo.project);

  const ask = liveSmith ? asks.askOf(liveSmith) : undefined;
  const open = liveSmith && asks.expanded === liveSmith.id && ask;
  const state = liveSmith
    ? asks.answered(liveSmith.id)
      ? { tone: "idle" as const, text: ANSWERED_WORD }
      : keeperState(hub, liveSmith)
    : repo.lastSmith
      ? { tone: "offline" as const, text: "Keeper 已结束" }
      : { tone: "idle" as const, text: "还没有 Keeper" };

  return (
    <div data-row={anySmith?.id ?? `project:${repo.key}`}>
      <ListRow
        size={compact ? "md" : "lg"}
        avatar={<ProjectAvatar project={repo.project} projectId={repo.projectId} repoAvatar={repoAvatar} size={compact ? "sm" : undefined} />}
        title={repo.project}
        subtitle={
          ask ? (
            <span className="text-sm text-waiting-text">
              <span className="mr-1.5 inline-flex align-middle">
                <AskDot inline />
              </span>
              {askLine(ask.data)}
            </span>
          ) : (
            <span className={state.tone === "working" ? "text-working-text" : state.tone === "offline" ? "text-tertiary" : "text-idle-text"}>
              <span className="mr-1.5 inline-flex align-middle">
                <StatusDot tone={state.tone === "working" ? "working" : state.tone === "offline" ? "offline" : "idle"} />
              </span>
              {state.text}
            </span>
          )
        }
        trailing={
          <IconButton
            icon={dispatching ? CloseIcon : AskKeeperIcon}
            label={dispatching ? `收起派活给 ${name} 的输入框` : `派活给 ${name}`}
            aria-expanded={liveSmith ? dispatching : undefined}
            size={compact ? "sm" : "md"}
            onClick={() => onDispatch(!dispatching)}
          />
        }
        meta={liveSmith && hasSessionDraft(liveSmith) ? <DraftMark /> : undefined}
        selected={selected}
        expanded={ask ? Boolean(open) : undefined}
        label={`${repo.project}，${ask ? `${askSpoken()}：${askLine(ask.data)}` : state.text}${liveSmith && hasSessionDraft(liveSmith) ? "，草稿" : ""}`}
        onOpen={() => (ask && liveSmith ? asks.toggle(liveSmith.id) : onOpenProjectChat(repo))}
      />
      <Reveal open={Boolean(open)}>
        {open && liveSmith ? <AskPanel key={ask.question} ask={ask} inset onOpen={() => onOpenSession(liveSmith.id)} onClose={asks.collapse} /> : null}
      </Reveal>
      {liveSmith ? (
        <Reveal open={dispatching}>
          {dispatching ? (
            <DispatchLine
              keeper={liveSmith}
              onSent={(text) => {
                onDispatch(false);
                setSent(text);
              }}
            />
          ) : null}
        </Reveal>
      ) : null}
      {sent && liveSmith ? (
        <div className="mx-1 pt-1 pb-2">
          <Notice tone="done" onOpen={() => onOpenSession(liveSmith.id)}>
            {`已发给 ${name}`}
          </Notice>
        </div>
      ) : null}
    </div>
  );
}

/** A solo session (独行) in layout H's lists: what it asks beside a red dot, else its state; waiting ones open in place. */
export function SoloRow({
  session,
  asks,
  onOpen,
  selected = false,
  muted = false,
  look = "auto",
  inset = false,
}: {
  session: Session;
  asks: AskControls;
  onOpen: OpenSession;
  selected?: boolean;
  muted?: boolean;
  look?: "auto" | "inset" | "bleed";
  /** One step in, under a computer's 「独行」 row (7.6). */
  inset?: boolean;
}) {
  const hub = useHub();
  const ask = asks.askOf(session);
  const name = nameOf(session);
  const open = asks.expanded === session.id && ask;
  const answered = asks.answered(session.id);
  const parentTold = !ask && hasParentToldTrouble(hub, session) && session.trouble;
  const askText = ask ? (ask.trouble ? troubleLineText(ask.trouble, hub.now) : askLine(ask.data)) : "";
  const word = answered ? ANSWERED_WORD : ATTENTION_WORD[session.attention];
  const where = [session.project, agentName(session.agent), session.machine].filter(Boolean).join(" · ");
  const spokenNote = parentTold ? `，${stalledParentToldText(Math.max(0, hub.now - parentTold.sinceMs), parentToldLabel(hub, session))}` : "";
  return (
    <div data-row={session.id}>
      <ListRow
        look={look}
        inset={inset}
        muted={muted}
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
        subtitle={
          ask ? (
            <span className="text-sm text-waiting-text">
              <span className="mr-1.5 inline-flex align-middle">
                <AskDot inline />
              </span>
              {ask.trouble ? <TroubleText trouble={ask.trouble} /> : askLine(ask.data)}
            </span>
          ) : (
            <>
              <span className={muted ? "text-tertiary" : "text-secondary"}>{word}</span>
              {parentTold ? (
                <>
                  {" "}· <ParentToldNote session={session} />
                </>
              ) : null}
              {where ? <span className="text-tertiary"> · {where}</span> : null}
            </>
          )
        }
        tone={ask ? undefined : answered ? "idle" : ATTENTION_TONE[session.attention]}
        meta={hasSessionDraft(session) ? <DraftMark /> : undefined}
        selected={selected}
        expanded={ask ? Boolean(open) : undefined}
        label={`${name}，${ask ? `${askSpoken()}：${askText}` : `${word}${spokenNote}`}${hasSessionDraft(session) ? "，草稿" : ""}`}
        onOpen={() => (ask ? asks.toggle(session.id) : onOpen(session.id))}
      />
      <Reveal open={Boolean(open)}>{open ? <AskPanel key={ask.question} ask={ask} inset onOpen={() => onOpen(session.id)} onClose={asks.collapse} /> : null}</Reveal>
    </div>
  );
}
