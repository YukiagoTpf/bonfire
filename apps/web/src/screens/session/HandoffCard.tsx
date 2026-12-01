import { useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useNames } from "@/model/names";
import { projectById, sessionById } from "@/model/selectors";
import { failureText, MaybeDoneError } from "@/model/transport";
import type { Block, HandoffView } from "@/model/types";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { AskKeeperIcon, DoneIcon, ForwardIcon } from "@/ui/icons";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";

export type HandoffBlock = Extract<Block, { kind: "handoff" }>;

/** Longer words than this fold behind 「显示全部」 (3.8: about six lines). */
const FOLD_CHARS = 160;
const FOLD_LINES = 6;

/** Converts a legacy inline handoff block (pre-L1 fixtures) into a HandoffView. */
export function handoffFromBlock(block: HandoffBlock): HandoffView {
  return {
    id: block.id,
    projectId: block.project,
    text: block.text,
    state: block.sentAt !== undefined ? "sent" : "draft",
    createdAt: block.sentAt ?? 0,
    ...(block.keeperId ? { smithId: block.keeperId } : {}),
  };
}

/**
 * Fire Keeper handoff card mapped from proto `SessionSummary.handoffs` (docs/layout.md 12.4, 12.7):
 * - `draft`: target project name, selectable text, owner gets light button 「发给 <项目> Smith」;
 *   non-owner sees 「需由 owner 确认发送」 (1.11).
 * - `sending`: button stays in place with spinner and fixed width (1.8); no auto-retry (5.7).
 * - `sent`: folds into one clickable line 「已交给 <项目> Smith ›」 with checkmark (1.12, 11.5);
 *   opens Smith session if present, else target project page.
 * - `failed`: keeps text, shows 「没交成：<error>」 underneath with NO retry button (L1 returns
 *   existing non-DRAFT state unchanged and already logged the entry); offers 「去 <项目> Smith 看看」
 *   when `smithId` is known.
 * - `MaybeDoneError` on ConfirmHandoff shows uncertain warning and waits for reconnected state.
 */
export function HandoffCard({
  handoff,
  readOnly,
  appear = true,
  onOpenSession,
  onOpenProject,
}: {
  handoff: HandoffView;
  readOnly?: boolean;
  appear?: boolean;
  onOpenSession?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const names = useNames();
  const announce = useAnnounce();
  const [submitting, setSubmitting] = useState(false);
  const [confirmError, setConfirmError] = useState<{ tone: "error" | "warning"; text: string } | null>(null);
  const [expanded, setExpanded] = useState(false);

  const projectName = projectById(hub, handoff.projectId)?.name ?? handoff.projectId;
  const smith = names.keeper(projectName);
  const isOwner = hub.hub.role === "owner" && !readOnly;
  const smithSession = handoff.smithId ? sessionById(hub, handoff.smithId) : undefined;

  if (handoff.state === "sent") {
    const line = `已交给 ${smith}`;
    const openTarget =
      smithSession && onOpenSession
        ? () => onOpenSession(smithSession.id)
        : onOpenProject
          ? () => onOpenProject(handoff.projectId)
          : undefined;
    return openTarget ? (
      <button
        type="button"
        onClick={openTarget}
        className="press flex min-h-ctl-row w-full cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-sm text-secondary outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:outline-2 focus-visible:outline-solid focus-visible:-outline-offset-2 focus-visible:outline-focus"
      >
        <DoneIcon aria-hidden className="size-3.5 shrink-0 text-new-text" />
        <span className="min-w-0 flex-1 truncate">{line}</span>
        <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
      </button>
    ) : (
      <p className="flex min-h-ctl-xs items-center gap-1.5 px-2 text-sm text-secondary">
        <DoneIcon aria-hidden className="size-3.5 shrink-0 text-new-text" />
        <span>{line}</span>
      </p>
    );
  }

  const long = handoff.text.length > FOLD_CHARS || handoff.text.split("\n").length > FOLD_LINES;
  const isSending = handoff.state === "sending" || submitting;

  const confirm = () => {
    if (isSending || handoff.state !== "draft") return;
    if (!hub.hub.connected) {
      setConfirmError({ tone: "error", text: "没交成：现在离线，连上 Firelink 后再试" });
      return;
    }
    setSubmitting(true);
    setConfirmError(null);
    transport
      .confirmHandoff(handoff.id)
      .then((res) => {
        if (res.state === "sent") announce(`已交给 ${smith}`);
      })
      .catch((e: unknown) => {
        if (e instanceof MaybeDoneError) {
          setConfirmError({ tone: "warning", text: e.message });
        } else {
          setConfirmError({ tone: "error", text: failureText("没交成", e) });
        }
      })
      .finally(() => setSubmitting(false));
  };

  return (
    <div data-handoff={handoff.id} data-handoff-state={handoff.state} className={cn("flex flex-col gap-2", appear && "motion-appear")}>
      <Card padding="sm" elevated>
        <section aria-label={`交给 ${smith}`} className="flex flex-col gap-2">
          <h3 className="flex items-center gap-2 text-base font-medium text-text">
            <AskKeeperIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
            <span className="min-w-0 flex-1 truncate">{`交给 ${smith}`}</span>
          </h3>
          <p
            className={
              long && !expanded
                ? "line-clamp-6 text-base break-words whitespace-pre-wrap text-text select-text"
                : "text-base break-words whitespace-pre-wrap text-text select-text"
            }
          >
            {handoff.text}
          </p>

          <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
            {long ? (
              <span className="mr-auto">
                <Button size="sm" variant="ghost" onClick={() => setExpanded((v) => !v)}>
                  {expanded ? "收起" : "显示全部"}
                </Button>
              </span>
            ) : null}

            {handoff.state === "draft" || handoff.state === "sending" ? (
              isOwner ? (
                <Button size="sm" variant="secondary" busy={isSending} aria-label={`发给 ${smith}`} onClick={confirm}>
                  {`发给 ${smith}`}
                </Button>
              ) : (
                <p className="text-xs text-secondary">需由 owner 确认发送</p>
              )
            ) : null}

            {handoff.state === "failed" && smithSession && onOpenSession ? (
              <Button size="sm" variant="secondary" onClick={() => onOpenSession(smithSession.id)}>
                {`去 ${smith} 看看`}
              </Button>
            ) : null}
          </div>
        </section>
      </Card>

      {handoff.state === "failed" ? (
        <Notice tone="error">{`没交成：${handoff.error || "发送失败"}`}</Notice>
      ) : confirmError ? (
        <Notice tone={confirmError.tone} onDismiss={() => setConfirmError(null)}>
          {confirmError.text}
        </Notice>
      ) : null}
    </div>
  );
}
