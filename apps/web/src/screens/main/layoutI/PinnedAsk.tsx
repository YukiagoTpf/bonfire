import { useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useNames } from "@/model/names";
import { destructiveLine } from "@/model/permission";
import { failureText } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { CodeBlock } from "@/ui/CodeBlock";
import { BackIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { StatusDot } from "@/ui/StatusDot";

import { InteractionCard } from "../../session/InteractionCard";
import { useTerminalActions } from "../../terminal/TerminalOverlay";
import { nameOf } from "../layoutH/names";
import { pendingOf, workerAsks, type PendingInteraction } from "./model";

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
 * The question pinned above a Leader's input (docs/layout.md 12.5), its
 * Workers' too: always rendered as ONE calm neutral card with ONE red waiting dot.
 * For Workers, the Worker title and 「去 Worker 里看」 live directly inside
 * the card header instead of stacking an extra outer header line above the card.
 */
export function PinnedAsk({
  session,
  onOpenWorker,
  onOpenTerminal,
}: {
  session: Session;
  onOpenWorker: (workerId: string) => void;
  onOpenTerminal?: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const items = pinnedItems(hub, session);
  const [index, setIndex] = useState(0);
  const at = Math.min(index, Math.max(0, items.length - 1));
  const item = items[at];
  const terminal = useTerminalActions(item?.kind === "worker" ? item.worker : session, () => {});
  if (items.length === 0 || !item) return null;
  const openTerminal = onOpenTerminal ?? terminal.open;

  const title =
    item.kind === "worker"
      ? `${nameOf(item.worker)}（Worker）${item.interaction.kind === "permission" ? "要权限" : item.interaction.kind === "form" ? "要你填写" : "要你回答"}`
      : `${nameOf(session)} ${item.kind === "own" && item.interaction.kind === "form" ? "要你填写" : "要你回答"}`;

  const stepper =
    items.length > 1 ? (
      <span className="flex shrink-0 items-center gap-0.5 text-xs text-secondary tabular-nums">
        <IconButton icon={BackIcon} size="compact" variant="ghost" label="上一件" disabled={at === 0} onClick={() => setIndex(at - 1)} />
        {at + 1} / {items.length}
        <IconButton icon={ForwardIcon} size="compact" variant="ghost" label="下一件" disabled={at === items.length - 1} onClick={() => setIndex(at + 1)} />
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

  return (
    <section data-pinned-ask={item.key} aria-label={`${nameOf(session)}要你回答的事`} className="-m-1">
      <ScrollArea aria-label={`${nameOf(session)}要你回答的事`} edgeFade fadeFrom="bg" viewportClassName="max-h-112">
        <div className="flex flex-col gap-1.5 p-1">
          {usesOwnCard ? (
            <div className="motion-appear">
              <Card padding="sm">
                <div className="flex flex-col gap-2">
                  <div className="flex items-center gap-2">
                    <StatusDot tone="waiting" />
                    <span className="sr-only">{names.waiting}</span>
                    <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{title}</span>
                    {stepper}
                  </div>
                  {destructiveWorker ? (
                    <>
                      <CodeBlock code={destructiveWorker.interaction.summary} label="要运行的命令" lines={4} />
                      <Notice tone="warning" live={false}>
                        {`${destructiveLine(destructiveWorker.interaction.destructiveReason)}。进去看清楚再定`}
                      </Notice>
                      <div>
                        <Button size="sm" data-answer="" onClick={() => onOpenWorker(destructiveWorker.worker.id)}>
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
              onRespond={(r) => transport.respond(session.id, item.interaction.id, r)}
            />
          ) : (
            <InteractionCard
              key={item.key}
              interaction={item.interaction}
              header={header}
              onOpenTerminal={openTerminal}
              onRespond={(r) => transport.respond(item.worker.id, item.interaction.id, r)}
            />
          )}
        </div>
      </ScrollArea>
    </section>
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
        <Notice tone="done">{`已回答：${sent}`}</Notice>
      ) : options.length ? (
        <div className="flex flex-wrap gap-2">
          {options.map((label, i) => (
            <Button
              key={label}
              size="sm"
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
