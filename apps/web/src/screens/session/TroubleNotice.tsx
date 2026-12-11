import { useRef, useState } from "react";

import { agoFor, stalledProgressText } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { taskOfSession } from "@/model/selectors";
import { failureText } from "@/model/transport";
import {
  hasParentToldTrouble,
  hasUserTrouble,
  parentToldLabel,
  stalledParentToldText,
} from "@/model/trouble";
import type { SessionView as Session, TroubleView } from "@/model/types";
import { StatusMark } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Elapsed } from "@/ui/Elapsed";
import { useToast } from "@/ui/Toast";

import { nameOf } from "../main/layoutH/names";
import { useTerminalActions } from "../terminal/TerminalOverlay";

type ActionKind = "nudge" | "end" | "resume" | "dismiss" | "done" | "abandon";

const interruptedElapsedText = (ms: number) => `工作中中断了 · ${agoFor(ms)}`;

/** Live minute-ticking trouble line (`12 分钟没有进展` / `工作中中断了 · 5 分钟前`). */
export function TroubleText({ trouble }: { trouble: TroubleView }) {
  const hub = useHub();
  if (trouble.kind === "stalled") {
    return <Elapsed since={trouble.sinceMs} now={hub.now} every="minute" format={stalledProgressText} />;
  }
  return <Elapsed since={trouble.sinceMs} now={hub.now} every="minute" format={interruptedElapsedText} />;
}

/** Quiet amber status note for a `parent_told` stalled session row or header. */
export function ParentToldNote({ session, compact = false, truncate = false }: { session: Session; compact?: boolean; truncate?: boolean }) {
  const hub = useHub();
  if (!hasParentToldTrouble(hub, session) || !session.trouble) return null;
  const parent = parentToldLabel(hub, session);
  return (
    <span className={cn("text-working-text", compact && "text-xs", truncate && "min-w-0 truncate")}>
      <Elapsed
        since={session.trouble.sinceMs}
        now={hub.now}
        every="minute"
        format={(ms) => stalledParentToldText(ms, parent)}
      />
    </span>
  );
}

/**
 * Shared trouble action buttons & confirmation dialogs for both AskPanel and
 * Session page notices. One tap = one request via an immediate ref lock +
 * disabled state, and failures go to the existing error toast.
 */
export function TroubleActions({
  session,
  onOpenSession,
}: {
  session: Session;
  onOpenSession?: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const toast = useToast();
  const inFlight = useRef(false);
  const [busy, setBusy] = useState<ActionKind | null>(null);
  const [confirmEnd, setConfirmEnd] = useState(false);
  const [confirmAbandon, setConfirmAbandon] = useState(false);
  const terminal = useTerminalActions(session, (tone, text) => {
    if (tone === "error") toast.error(text);
    else toast.done(text);
  });

  if (!hasUserTrouble(hub, session) || !session.trouble) return null;
  const trouble = session.trouble;
  const name = nameOf(session);
  const isLeader = session.role === "leader";
  const interruptedTask = isLeader && taskOfSession(hub, session)?.state === "interrupted";

  const run = async (kind: ActionKind, fn: () => Promise<void>, failPrefix: string): Promise<boolean> => {
    if (inFlight.current) return false;
    inFlight.current = true;
    setBusy(kind);
    try {
      await fn();
      return true;
    } catch (e: unknown) {
      toast.error(failureText(failPrefix, e));
      return false;
    } finally {
      inFlight.current = false;
      setBusy(null);
    }
  };

  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm text-text">
        <TroubleText trouble={trouble} />
      </p>
      {trouble.kind === "stalled" && trouble.nudgedAtMs ? (
        <p className="text-xs text-secondary">已自动打断并继续过一次</p>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        {trouble.kind === "stalled" ? (
          <>
            <Button
              size="sm"
              variant="outline"
              busy={busy === "nudge"}
              disabled={busy !== null}
              onClick={() => void run("nudge", () => transport.nudgeSession(session.id), "打断并继续没成功")}
            >
              打断并继续
            </Button>
            <Button
              size="sm"
              variant="secondary"
              busy={busy === "end"}
              disabled={busy !== null}
              onClick={() => {
                if (!inFlight.current) setConfirmEnd(true);
              }}
            >
              结束
            </Button>
            {terminal.open ? (
              <Button size="sm" variant="ghost" disabled={busy !== null} onClick={terminal.open}>
                看终端
              </Button>
            ) : null}
            {onOpenSession ? (
              <Button size="sm" variant="ghost" disabled={busy !== null} onClick={onOpenSession}>
                打开会话
              </Button>
            ) : null}
          </>
        ) : (
          <>
            <Button
              size="sm"
              variant="outline"
              busy={busy === "resume"}
              disabled={busy !== null}
              onClick={() => void run("resume", () => transport.resumeSession(session.id), "没恢复成")}
            >
              恢复会话
            </Button>
            {interruptedTask ? (
              <>
                <Button
                  size="sm"
                  variant="secondary"
                  busy={busy === "done"}
                  disabled={busy !== null}
                  onClick={() => void run("done", () => transport.resolveTrouble(session.id, "done"), "没标成完成")}
                >
                  标为完成
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  busy={busy === "abandon"}
                  disabled={busy !== null}
                  onClick={() => {
                    if (!inFlight.current) setConfirmAbandon(true);
                  }}
                >
                  放弃
                </Button>
              </>
            ) : (
              <Button
                size="sm"
                variant="secondary"
                busy={busy === "dismiss"}
                disabled={busy !== null}
                onClick={() => void run("dismiss", () => transport.resolveTrouble(session.id), "没处理成")}
              >
                知道了
              </Button>
            )}
            {onOpenSession ? (
              <Button size="sm" variant="ghost" disabled={busy !== null} onClick={onOpenSession}>
                打开会话
              </Button>
            ) : null}
          </>
        )}
      </div>

      <ConfirmDialog
        open={confirmEnd}
        onOpenChange={setConfirmEnd}
        title={isLeader ? `解散「${name}」的队伍？` : `结束「${name}」？`}
        description={
          isLeader
            ? "Leader 和它的 Worker 都会停下。对话记录还在，能恢复。"
            : "agent 会停下。对话记录还在，之后能恢复会话。"
        }
        confirmLabel={isLeader ? "解散" : "结束"}
        onConfirm={async () => {
          await run("end", () => transport.endSession(session.id), "没结束成");
        }}
      />

      <ConfirmDialog
        open={confirmAbandon}
        onOpenChange={setConfirmAbandon}
        title="放弃这个任务？"
        description="任务会标为失败并退出「需要你」。对话记录还在。"
        confirmLabel="放弃"
        onConfirm={async () => {
          await run("abandon", () => transport.resolveTrouble(session.id, "failed"), "没放弃成");
        }}
      />
    </div>
  );
}

/** Notice surface above the session composer while trouble needs the user. */
export function SessionTroubleNotice({ session }: { session: Session }) {
  const hub = useHub();
  if (!hasUserTrouble(hub, session) || !session.trouble) return null;
  const name = nameOf(session);
  return (
    <section data-trouble-notice={session.id} aria-label={`${name}需要你处理`}>
      <div className="motion-card-needs">
        <Card padding="sm">
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-2">
              <StatusMark state="needs" />
              <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{name}</span>
            </div>
            <TroubleActions session={session} />
          </div>
        </Card>
      </div>
    </section>
  );
}
