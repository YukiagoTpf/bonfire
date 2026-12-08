import type { HeadlessMoveMethod, HeadlessMovePhase, HeadlessMoveView, HubView, SessionDetail, SessionView } from "./types";

/** Owner device on a hub that negotiated the `headless_move` capability (protocol §5.11). */
export function canActOnHeadlessMove(hub: Pick<HubView, "role" | "caps">): boolean {
  return hub.role === "owner" && hub.caps.headlessMove === true;
}

/** Whether the header menu item 「切到无头」 should appear for this session. */
export function hasHeadlessMoveOffer(hub: Pick<HubView, "role" | "caps">, session: SessionView | undefined): boolean {
  return Boolean(canActOnHeadlessMove(hub) && session?.headlessMove?.targetEnvId);
}

/** Active (in-progress) phases of a headless move. */
export function isHeadlessMoveInProgress(phase: HeadlessMovePhase | undefined): boolean {
  return phase === "waiting" || phase === "handoff" || phase === "ending" || phase === "starting";
}

/** Whether the quiet offer notice line under the header should show (Keeper and Leader only, before a move starts). */
export function shouldShowHeadlessMoveOfferNotice(hub: Pick<HubView, "role" | "caps">, session: SessionView | undefined): boolean {
  if (!session || !hasHeadlessMoveOffer(hub, session)) return false;
  if (session.role !== "keeper" && session.role !== "leader") return false;
  return !session.headlessMove?.phase;
}

/** Whether the session is at work (host working/blocked, or a turn running / pending card / queued). */
export function isSessionAtWork(session: SessionView, detail?: SessionDetail): boolean {
  if (session.ended) return false;
  if (session.hostBusy) return true;
  if (session.working || session.attention === "working" || session.compacting) return true;
  if ((session.pendingCards ?? 0) > 0) return true;
  if (detail?.queued.length) return true;
  if (detail?.turns.some((t) => t.state === "running" || t.blocks.some((b) => b.kind === "interaction" && b.interaction.state === "pending"))) {
    return true;
  }
  return false;
}

const FAILURE_REASONS: Record<string, string> = {
  old_busy: "这一轮 5 分钟还没结束",
  target_unavailable: "无头环境接不了",
  handoff_failed: "它没写好交接",
  end_failed: "没能结束终端里的会话",
  end_unconfirmed: "没能结束终端里的会话",
  start_failed: "无头会话没起来",
  hub_restarted: "Firelink 重启了",
  old_changed: "会话自己结束了",
};

/** Translates HeadlessMove.problem into user-facing Chinese copy. */
export function headlessMoveFailureReason(problem: string | undefined): string {
  return (problem && FAILURE_REASONS[problem]) || "出错了";
}

/** Full main line for FAILED phase: 「没切成：<reason>。<old_running clause>」. */
export function headlessMoveFailureText(hm: HeadlessMoveView): string {
  const reason = headlessMoveFailureReason(hm.problem);
  const oldClause = hm.oldRunning ? "旧会话照旧在跑" : "旧会话已结束，可以恢复";
  return `没切成：${reason}。${oldClause}`;
}

const PHASE_LABELS: Partial<Record<HeadlessMovePhase, string>> = {
  waiting: "切到无头 · 等这一轮结束…",
  handoff: "切到无头 · 写交接…",
  ending: "切到无头 · 结束旧的…",
  starting: "切到无头 · 启动新的…",
  unknown: "切到无头 · 结果不明，在等电脑报上来",
};

/** Status line for progress / unknown phases. */
export function headlessMovePhaseLabel(phase: HeadlessMovePhase | undefined): string | undefined {
  return phase ? PHASE_LABELS[phase] : undefined;
}

/** Current step and total steps for an active phase (RESUME = 3 steps, HANDOFF = 4 steps). */
export function headlessMoveStepInfo(hm: HeadlessMoveView): { current: number; total: number } | undefined {
  const phase = hm.phase;
  if (!isHeadlessMoveInProgress(phase)) return undefined;
  const isHandoff = phase === "handoff" || hm.method === "handoff" || (!hm.method && hm.offerMethod === "handoff");
  if (isHandoff) {
    const map: Record<"waiting" | "handoff" | "ending" | "starting", number> = {
      waiting: 1,
      handoff: 2,
      ending: 3,
      starting: 4,
    };
    return { current: map[phase as "waiting" | "handoff" | "ending" | "starting"], total: 4 };
  }
  const map: Record<"waiting" | "ending" | "starting", number> = {
    waiting: 1,
    ending: 2,
    starting: 3,
  };
  return { current: map[phase as "waiting" | "ending" | "starting"], total: 3 };
}

export interface HeadlessMoveConfirmCopy {
  body: string;
  steps: string;
  smallPrint?: string;
  assurance: string;
}

const SHARED_ASSURANCE = "终端里的窗格会关掉；项目、角色、队伍和名字都保留。没切成时旧会话照旧在跑。";

/** Confirm sheet copy driven by HeadlessMove.offerMethod. */
export function headlessMoveConfirmCopy(method: HeadlessMoveMethod | undefined): HeadlessMoveConfirmCopy {
  if (method === "resume") {
    return {
      body: "在无头运行时里接着同一段对话，上下文都在。",
      steps: "等这一轮结束 → 结束终端里的会话 → 在无头里接着",
      smallPrint: "接不上时改成先写交接。",
      assurance: SHARED_ASSURANCE,
    };
  }
  return {
    body: "它先在工作目录写 handoff.md，再在无头里开一个新会话读它接着做。",
    steps: "等这一轮结束 → 写交接 → 结束旧的 → 启动新的",
    assurance: SHARED_ASSURANCE,
  };
}
