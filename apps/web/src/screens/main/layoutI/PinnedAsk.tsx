import { useEffect, useRef, useState } from "react";

import { resolutionLine } from "@/model/answered";
import type { QuestionAnswer } from "@/model/choices";
import { useHub, useTransport } from "@/model/hub";
import { useNames } from "@/model/names";
import { failureText, type Resolution } from "@/model/transport";
import type { PermissionScope, SessionView as Session } from "@/model/types";
import {
  APPROVAL_HOLD_MS,
  ApprovalCommand,
  ApprovalDestructiveWarning,
  ApprovalReceipt,
  StatusMark,
} from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { BackIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";

import {
  InteractionCard,
  InteractionDraftProvider,
  type InteractionDraftStore,
} from "../../session/InteractionCard";
import { useTerminalActions } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { pendingOf, workerAsks, type PendingInteraction } from "./model";

function createDockDraftStore(): InteractionDraftStore {
  const questions = new Map<string, { step: number; answers: QuestionAnswer[] }>();
  const permissions = new Map<string, { scope?: PermissionScope; explaining?: boolean; why?: string }>();
  const plans = new Map<string, { rejecting?: boolean; feedback?: string }>();
  return {
    getQuestion: (id) => questions.get(id),
    setQuestion: (id, draft) => {
      questions.set(id, draft);
    },
    getPermission: (id) => permissions.get(id),
    setPermission: (id, draft) => {
      permissions.set(id, draft);
    },
    getPlan: (id) => plans.get(id),
    setPlan: (id, draft) => {
      plans.set(id, draft);
    },
    clear: (id) => {
      questions.delete(id);
      permissions.delete(id);
      plans.delete(id);
    },
  };
}

type Item =
  | { kind: "own"; key: string; interaction: PendingInteraction }
  | { kind: "worker"; key: string; worker: Session; interaction: PendingInteraction }
  | { kind: "message"; key: string };

/** What a Leader (or a solo session) has to ask, for the card above its input: its own cards, its Workers', a question sent as words. */
export function pinnedItems(hub: ReturnType<typeof useHub>, session: Session): Item[] {
  if (session.ended) return [];
  const own: Item[] = pendingOf(hub, session.id).map((interaction) => ({ kind: "own", key: `own:${interaction.id}`, interaction }));
  const workers: Item[] = workerAsks(hub, session).map(({ worker, interaction }) => ({ kind: "worker", key: `w:${worker.id}:${interaction.id}`, worker, interaction }));
  // Keyed by the question itself: a new one while the Leader stays waiting starts fresh, not on 「已回答：<the old answer>」.
  const asked = session.escalation ? `${session.escalation.at}:${session.escalation.text}` : `brief:${session.brief?.ask ?? ""}`;
  const message: Item[] = session.attention === "waiting" && !session.escalation?.card && (session.escalation || session.brief?.ask) ? [{ kind: "message", key: `message:${asked}` }] : [];
  return [...own, ...workers, ...message];
}

/**
 * Card zone pinned above the composer (design-system 6, 7.2):
 * - Capped at half the viewport (`max-h-dock`, 50 dvh) with eased scroll fade.
 * - Shows a `1 / N` pager with slide motion (`motion-pager-next` / `motion-pager-prev`)
 *   when several cards wait, preserving per-card drafts across paging.
 * - Answered cards settle into a one-line `ApprovalReceipt` before sliding to the next card.
 */
export function PinnedAsk({
  session,
  onOpenWorker,
  onOpenTerminal,
  className,
}: {
  session: Session;
  onOpenWorker: (workerId: string) => void;
  onOpenTerminal?: () => void;
  className?: string;
}) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const items = pinnedItems(hub, session);
  const [draftStore] = useState(createDockDraftStore);
  const [index, setIndex] = useState(0);
  const [pageDir, setPageDir] = useState<"none" | "next" | "prev">("none");
  const [receipt, setReceipt] = useState<{ text: string; key: string } | null>(null);
  const receiptTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(
    () => () => {
      if (receiptTimer.current !== null) clearTimeout(receiptTimer.current);
    },
    [],
  );

  const at = Math.min(index, Math.max(0, items.length - 1));
  const item = items[at];
  const terminal = useTerminalActions(item?.kind === "worker" ? item.worker : session, () => {});
  const openTerminal = onOpenTerminal ?? terminal.open;

  const showReceiptHold = (text: string, key: string) => {
    if (receiptTimer.current !== null) clearTimeout(receiptTimer.current);
    setReceipt({ text, key });
    receiptTimer.current = setTimeout(() => {
      receiptTimer.current = null;
      setReceipt(null);
      setPageDir("next");
    }, APPROVAL_HOLD_MS);
  };

  if (receipt) {
    return (
      <div className={className}>
        <section data-pinned-ask="receipt" aria-label={`${nameOf(session)}处理结果`} className="px-1 py-1.5">
          <ApprovalReceipt key={receipt.key} text={receipt.text} fresh />
        </section>
      </div>
    );
  }

  if (items.length === 0 || !item) return null;

  const stepTo = (next: number) => {
    const clamped = Math.max(0, Math.min(items.length - 1, next));
    if (clamped === at) return;
    setPageDir(clamped > at ? "next" : "prev");
    setIndex(clamped);
  };

  const handleRespond = async (
    targetSessionId: string,
    interaction: PendingInteraction,
    resolution: Resolution,
  ) => {
    await transport.respond(targetSessionId, interaction.id, resolution);
    draftStore.clear(interaction.id);
    // Hold a one-line receipt in the card zone before sliding to the next card or settling away.
    showReceiptHold(resolutionLine(interaction, resolution), `${interaction.id}:${Date.now()}`);
  };

  const title =
    item.kind === "worker"
      ? `${nameOf(item.worker)}（Worker）${item.interaction.kind === "permission" ? "要权限" : item.interaction.kind === "form" ? "要你填写" : "要你回答"}`
      : `${nameOf(session)} ${item.kind === "own" && item.interaction.kind === "form" ? "要你填写" : "要你回答"}`;

  const stepper =
    items.length > 1 ? (
      <span data-card-pager="" className="flex shrink-0 items-center gap-0.5 text-xs text-secondary tabular-nums">
        <IconButton icon={BackIcon} size="sm" variant="ghost" label="上一件" disabled={at === 0} onClick={() => stepTo(at - 1)} />
        <span data-card-pager-count="">
          {at + 1} / {items.length}
        </span>
        <IconButton icon={ForwardIcon} size="sm" variant="ghost" label="下一件" disabled={at === items.length - 1} onClick={() => stepTo(at + 1)} />
      </span>
    ) : undefined;

  const destructiveWorker =
    item.kind === "worker" && item.interaction.kind === "permission" && item.interaction.destructive
      ? { worker: item.worker, interaction: item.interaction }
      : null;
  const usesOwnCard = item.kind === "message" || destructiveWorker !== null;

  const header =
    item.kind === "worker"
      ? {
          title,
          action: !destructiveWorker ? (
            <Button size="sm" variant="ghost" onClick={() => onOpenWorker(item.worker.id)}>
              去 Worker 里看
            </Button>
          ) : undefined,
          trailing: stepper,
        }
      : stepper
        ? { trailing: stepper }
        : undefined;

  const slideClass =
    pageDir === "next" ? "motion-pager-next" : pageDir === "prev" ? "motion-pager-prev" : undefined;

  return (
    <div className={className}>
      <section data-pinned-ask={item.key} aria-label={`${nameOf(session)}要你回答的事`} className="-m-1">
      <InteractionDraftProvider store={draftStore}>
        <ScrollArea aria-label={`${nameOf(session)}要你回答的事`} edgeFade fadeFrom="bg" viewportClassName="max-h-dock">
          <div key={item.key} className={slideClass ? `${slideClass} flex flex-col gap-1.5 p-1` : "flex flex-col gap-1.5 p-1"}>
            {usesOwnCard ? (
              <div className="motion-card-needs">
                <Card padding="sm">
                  <div className="flex flex-col gap-3">
                    <div className="flex items-center gap-2">
                      <StatusMark state="needs" />
                      <span className="sr-only">{names.waiting}</span>
                      <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{title}</span>
                      {stepper}
                    </div>
                    {destructiveWorker ? (
                      <>
                        <ApprovalCommand command={destructiveWorker.interaction.summary} />
                        <ApprovalDestructiveWarning reason={destructiveWorker.interaction.destructiveReason} />
                        <div className="flex justify-end">
                          <Button size="sm" variant="outline" data-answer="" onClick={() => onOpenWorker(destructiveWorker.worker.id)}>
                            进去看
                          </Button>
                        </div>
                      </>
                    ) : (
                      <MessageAsk key={item.key} session={session} />
                    )}
                  </div>
                </Card>
              </div>
            ) : item.kind === "own" ? (
              <InteractionCard
                key={item.key}
                interaction={item.interaction}
                header={header}
                onOpenTerminal={openTerminal}
                onRespond={(r) => handleRespond(session.id, item.interaction, r)}
              />
            ) : (
              <InteractionCard
                key={item.key}
                interaction={item.interaction}
                header={header}
                onOpenTerminal={openTerminal}
                onRespond={(r) => handleRespond(item.worker.id, item.interaction, r)}
              />
            )}
          </div>
        </ScrollArea>
      </InteractionDraftProvider>
      </section>
    </div>
  );
}

/** A question with no card: the words, and its quick answers as light buttons (1.6), sent as a message; else the input below answers. */
function MessageAsk({ session }: { session: Session }) {
  const transport = useTransport();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [sent, setSent] = useState<string | null>(null);
  const text = session.escalation?.text ?? session.brief?.ask ?? "";
  const options = session.escalation?.options ?? [];
  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm whitespace-pre-wrap text-text select-text">{text}</p>
      {sent ? (
        <ApprovalReceipt text={`已回答：${sent}`} fresh />
      ) : options.length ? (
        <div className="flex flex-wrap justify-end gap-2">
          {options.map((label, i) => (
            <Button
              key={label}
              size="sm"
              variant="outline"
              data-answer={i === 0 ? "" : undefined}
              busy={busy === label}
              disabled={busy !== null && busy !== label}
              onClick={() => {
                setBusy(label);
                setError(null);
                transport
                  .send(session.id, label)
                  .then(() => setSent(label))
                  .catch((e: unknown) => setError(failureText("没回答成", e)))
                  .finally(() => setBusy(null));
              }}
            >
              {label}
            </Button>
          ))}
        </div>
      ) : (
        <p className="text-xs text-secondary">在下面的输入框里回答</p>
      )}
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}
