import { useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { failureText, type WorktreeResultView } from "@/model/transport";
import type { SessionView } from "@/model/types";
import {
  hasWorktreeAsk,
  WORKTREE_ASK_TITLE,
  worktreeDeletedNotice,
  worktreeLossDescription,
  worktreeShortPath,
} from "@/model/worktree";
import { StatusMark } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { BranchIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";

/** Shared confirmation dialog before resending ResolveWorktree(DELETE, force=true). */
export function WorktreeDeleteConfirmDialog({
  open,
  onOpenChange,
  loss,
  base,
  onForceDelete,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  loss?: WorktreeResultView;
  base?: string;
  onForceDelete: () => Promise<void>;
}) {
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title="仍然删掉这个 worktree？"
      description={loss ? worktreeLossDescription(loss, base) : undefined}
      confirmLabel="仍然删掉"
      tone="danger"
      onConfirm={onForceDelete}
    />
  );
}

/**
 * Pinned post-session card when `session.worktree.state === "ask"` (docs/protocol.md §5.12):
 * - Heading: 「worktree 留着还是删掉？」
 * - Branch (mono) and short path
 * - Light buttons: 「留着」「删掉」
 * - DELETE returning `done = false` opens the exact-loss confirm dialog with danger button
 *   「仍然删掉」 before resending with `force = true`. Never sends `force = true` without it.
 * - Shows a quiet one-line result after resolving (「已删掉 worktree，分支留着」 when `branchKept`).
 */
export function WorktreeAskCard({
  session,
  defaultDeleteConfirm,
}: {
  session: SessionView;
  /** Preview/gallery helper: open the exact-loss confirm dialog initially. */
  defaultDeleteConfirm?: WorktreeResultView;
}) {
  const hub = useHub();
  const transport = useTransport();
  const inFlight = useRef(false);
  const [busy, setBusy] = useState<"keep" | "delete" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [resultText, setResultText] = useState<string | null>(null);
  const [pendingLoss, setPendingLoss] = useState<WorktreeResultView | undefined>(defaultDeleteConfirm);

  const showAsk = hasWorktreeAsk(hub, session);
  const wt = session.worktree;

  if (!showAsk) {
    if (!resultText) return null;
    return (
      <div data-worktree-result={session.id}>
        <Notice tone="done" onDismiss={() => setResultText(null)}>
          {resultText}
        </Notice>
      </div>
    );
  }
  if (!wt) return null;

  const shortPath = worktreeShortPath(wt);
  const resolveWorktree = transport.resolveWorktree;

  const handleKeep = async () => {
    if (inFlight.current || !resolveWorktree) return;
    inFlight.current = true;
    setBusy("keep");
    setError(null);
    try {
      await resolveWorktree.call(transport, session.id, "keep", false);
      setResultText("已留着 worktree");
    } catch (cause: unknown) {
      setError(failureText("没处理成", cause));
    } finally {
      inFlight.current = false;
      setBusy(null);
    }
  };

  const handleDelete = async () => {
    if (inFlight.current || !resolveWorktree) return;
    inFlight.current = true;
    setBusy("delete");
    setError(null);
    try {
      const res = await resolveWorktree.call(transport, session.id, "delete", false);
      if (res.done) {
        setResultText(worktreeDeletedNotice(res));
      } else {
        setPendingLoss(res);
      }
    } catch (cause: unknown) {
      setError(failureText("没删成", cause));
    } finally {
      inFlight.current = false;
      setBusy(null);
    }
  };

  const handleForceDelete = async () => {
    if (inFlight.current || !resolveWorktree) return;
    inFlight.current = true;
    setError(null);
    try {
      const res = await resolveWorktree.call(transport, session.id, "delete", true);
      if (res.done) {
        setResultText(worktreeDeletedNotice(res));
      } else {
        setError("没删掉 worktree，请稍后再试");
      }
    } catch (cause: unknown) {
      setError(failureText("没删成", cause));
    } finally {
      inFlight.current = false;
    }
  };

  return (
    <section data-worktree-ask={session.id} aria-label={WORKTREE_ASK_TITLE}>
      <div className="motion-card-needs">
        <Card padding="sm">
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2">
              <StatusMark state="needs" />
              <span className="min-w-0 flex-1 text-base font-medium text-text">{WORKTREE_ASK_TITLE}</span>
            </div>
            <div className="flex flex-col gap-0.5 pl-4">
              <div className="flex flex-wrap items-center gap-1.5 text-sm text-text">
                <BranchIcon aria-hidden className="size-3.5 shrink-0 text-secondary" />
                <span className="font-mono break-all select-text">{wt.branch}</span>
                {wt.base ? (
                  <span className="text-xs text-secondary">
                    从 <span className="font-mono">{wt.base}</span>
                  </span>
                ) : null}
              </div>
              <p className="font-mono text-xs break-all text-tertiary select-text">{shortPath}</p>
            </div>
            <div className="flex flex-wrap items-center gap-2 pl-4">
              <Button
                size="sm"
                variant="secondary"
                busy={busy === "keep"}
                disabled={busy !== null || !hub.hub.connected}
                onClick={() => void handleKeep()}
              >
                留着
              </Button>
              <Button
                size="sm"
                variant="secondary"
                busy={busy === "delete"}
                disabled={busy !== null || !hub.hub.connected}
                onClick={() => void handleDelete()}
              >
                删掉
              </Button>
            </div>
            {error ? (
              <Notice tone="error" onDismiss={() => setError(null)}>
                {error}
              </Notice>
            ) : null}
          </div>
        </Card>
      </div>
      <WorktreeDeleteConfirmDialog
        open={pendingLoss !== undefined}
        onOpenChange={(open) => {
          if (!open) setPendingLoss(undefined);
        }}
        loss={pendingLoss}
        base={wt.base}
        onForceDelete={handleForceDelete}
      />
    </section>
  );
}
