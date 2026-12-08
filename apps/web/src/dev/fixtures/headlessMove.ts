import type { HeadlessMoveMethod, HeadlessMovePhase, HubSnapshot, SessionView } from "@/model/types";

import { NOW, baseSnapshot, minutesAgo } from "./base";

function cloneWith(patch: (snap: HubSnapshot) => void): HubSnapshot {
  const snap = baseSnapshot();
  snap.hub.caps.headlessMove = true;
  patch(snap);
  return snap;
}

function updateSession(snap: HubSnapshot, id: string, patch: Partial<SessionView>) {
  const idx = snap.sessions.findIndex((s) => s.id === id);
  if (idx >= 0) snap.sessions[idx] = { ...snap.sessions[idx]!, ...patch };
}

/**
 * Herdr sessions eligible to move to the headless runtime:
 * - `claude:k-acme`: idle herdr Keeper with RESUME offer (quiet notice + menu item)
 * - `claude:l-login`: busy herdr Leader with RESUME offer (quiet notice + menu item, busy confirm buttons)
 * - `agy:l-checkout`: busy herdr Leader with HANDOFF offer (4-step confirm sheet copy)
 * - `claude:s-slog`: idle herdr solo session with RESUME offer (menu item only, no notice line)
 */
export function headlessMoveOfferSnapshot(): HubSnapshot {
  return cloneWith((snap) => {
    updateSession(snap, "claude:k-acme", {
      machineId: "m-1",
      envId: "herdr",
      attention: "quiet",
      working: false,
      hostBusy: false,
      headlessMove: {
        targetEnvId: "runtime",
        offerMethod: "resume",
      },
    });
    updateSession(snap, "claude:l-login", {
      machineId: "m-1",
      envId: "herdr",
      attention: "working",
      working: true,
      hostBusy: true,
      headlessMove: {
        targetEnvId: "runtime",
        offerMethod: "resume",
      },
    });
    updateSession(snap, "agy:l-checkout", {
      machineId: "m-1",
      envId: "herdr",
      attention: "working",
      working: true,
      hostBusy: true,
      headlessMove: {
        targetEnvId: "runtime",
        offerMethod: "handoff",
      },
    });
    updateSession(snap, "claude:s-slog", {
      machineId: "m-1",
      envId: "herdr",
      attention: "quiet",
      working: false,
      hostBusy: false,
      headlessMove: {
        targetEnvId: "runtime",
        offerMethod: "resume",
      },
    });
  });
}

/** Active progress or UNKNOWN phase snapshots for review and tests. */
export function headlessMovePhaseSnapshot(
  phase: Extract<HeadlessMovePhase, "waiting" | "handoff" | "ending" | "starting" | "unknown">,
  opts?: { sessionId?: string; method?: HeadlessMoveMethod; interrupt?: boolean },
): HubSnapshot {
  const sessionId = opts?.sessionId ?? (phase === "waiting" ? "claude:l-login" : phase === "handoff" ? "agy:l-checkout" : "claude:k-acme");
  const method = opts?.method ?? (phase === "handoff" ? "handoff" : "resume");
  return cloneWith((snap) => {
    updateSession(snap, sessionId, {
      machineId: "m-1",
      envId: "herdr",
      working: phase === "waiting",
      hostBusy: phase === "waiting",
      attention: phase === "waiting" ? "working" : "quiet",
      headlessMove: {
        phase,
        method,
        offerMethod: method,
        ...(opts?.interrupt ? { interrupt: true } : {}),
        ...(phase === "unknown" ? { problem: "start_unknown" } : {}),
        startedAtMs: minutesAgo(1),
        updatedAtMs: NOW,
      },
    });
  });
}

/** FAILED variants: `oldRunning: true` (retryable when offer returns) vs `oldRunning: false` (old ended, resumable). */
export function headlessMoveFailedSnapshot(oldRunning: boolean): HubSnapshot {
  return cloneWith((snap) => {
    if (oldRunning) {
      updateSession(snap, "claude:k-acme", {
        machineId: "m-1",
        envId: "herdr",
        ended: false,
        working: false,
        attention: "quiet",
        headlessMove: {
          phase: "failed",
          method: "resume",
          offerMethod: "resume",
          targetEnvId: "runtime",
          problem: "target_unavailable",
          detail: "runtime policy denies /home/me/acme-api",
          oldRunning: true,
          startedAtMs: minutesAgo(2),
          updatedAtMs: NOW,
        },
      });
    } else {
      updateSession(snap, "claude:l-login", {
        machineId: "m-1",
        envId: "herdr",
        ended: true,
        working: false,
        attention: "quiet",
        headlessMove: {
          phase: "failed",
          method: "resume",
          problem: "end_unconfirmed",
          detail: "pane did not exit within 30s",
          oldRunning: false,
          startedAtMs: minutesAgo(2),
          updatedAtMs: NOW,
        },
      });
    }
  });
}

export const HEADLESS_REPLACEMENT_KEEPER_ID = "m-1/runtime/claude:k-acme-hl";
export const HEADLESS_REPLACEMENT_LEADER_ID = "m-1/runtime/claude:l-login-hl";

/** Completed moves: old sessions show 「已切到无头 ›」, new headless sessions show 「从终端切过来 ›」. */
export function headlessMoveCompletedSnapshot(): HubSnapshot {
  return cloneWith((snap) => {
    const oldKeeper = snap.sessions.find((s) => s.id === "claude:k-acme");
    if (oldKeeper) {
      const newKeeper: SessionView = {
        ...structuredClone(oldKeeper),
        id: HEADLESS_REPLACEMENT_KEEPER_ID,
        machineId: "m-1",
        envId: "runtime",
        ended: false,
        working: false,
        attention: "quiet",
        updatedAt: NOW,
        headlessMove: { movedFrom: oldKeeper.id },
      };
      oldKeeper.machineId = "m-1";
      oldKeeper.envId = "herdr";
      oldKeeper.ended = true;
      oldKeeper.working = false;
      oldKeeper.attention = "quiet";
      oldKeeper.headlessMove = {
        phase: "succeeded",
        method: "resume",
        replacement: newKeeper.id,
        startedAtMs: minutesAgo(3),
        updatedAtMs: minutesAgo(2),
      };
      snap.sessions.push(newKeeper);
      const keeperDetail = snap.details[oldKeeper.id];
      if (keeperDetail) snap.details[newKeeper.id] = structuredClone(keeperDetail);
    }

    const oldLeader = snap.sessions.find((s) => s.id === "claude:l-login");
    if (oldLeader) {
      const newLeader: SessionView = {
        ...structuredClone(oldLeader),
        id: HEADLESS_REPLACEMENT_LEADER_ID,
        machineId: "m-1",
        envId: "runtime",
        ended: false,
        working: false,
        attention: "quiet",
        parentId: HEADLESS_REPLACEMENT_KEEPER_ID,
        updatedAt: NOW,
        headlessMove: { movedFrom: oldLeader.id },
      };
      oldLeader.machineId = "m-1";
      oldLeader.envId = "herdr";
      oldLeader.ended = true;
      oldLeader.working = false;
      oldLeader.attention = "quiet";
      oldLeader.headlessMove = {
        phase: "succeeded",
        method: "resume",
        replacement: newLeader.id,
        startedAtMs: minutesAgo(3),
        updatedAtMs: minutesAgo(2),
      };
      for (const s of snap.sessions) {
        if (s.parentId === oldLeader.id) s.parentId = newLeader.id;
      }
      snap.sessions.push(newLeader);
      const leaderDetail = snap.details[oldLeader.id];
      if (leaderDetail) snap.details[newLeader.id] = structuredClone(leaderDetail);
    }
  });
}
