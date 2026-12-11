import type { HubSnapshot, SessionView } from "@/model/types";

import { NOW, baseSnapshot, minutesAgo } from "./base";

function cloneWith(patch: (snap: HubSnapshot) => void): HubSnapshot {
  const snap = baseSnapshot();
  patch(snap);
  return snap;
}

function updateSession(snap: HubSnapshot, id: string, patch: Partial<SessionView>) {
  const idx = snap.sessions.findIndex((s) => s.id === id);
  if (idx >= 0) snap.sessions[idx] = { ...snap.sessions[idx]!, ...patch };
}

/** Stalled user sessions: 12 min live progress, 65 min auto-nudged once, and parent_told Leader + Worker. */
export function troubleStalledSnapshot(): HubSnapshot {
  return cloneWith((snap) => {
    // User's own stalled session (12 min, with terminal showcase on claude:l-login).
    updateSession(snap, "claude:l-login", {
      attention: "waiting",
      working: true,
      escalation: undefined,
      trouble: {
        kind: "stalled",
        sinceMs: minutesAgo(12),
        step: 1,
        parentTold: false,
      },
    });
    // Auto-nudged Keeper stalled for 1h 5m (65 min -> 「1 小时 5 分钟没有进展」 + 「已自动打断并继续过一次」).
    updateSession(snap, "claude:k-acme", {
      attention: "waiting",
      working: true,
      escalation: undefined,
      trouble: {
        kind: "stalled",
        sinceMs: minutesAgo(65),
        step: 2,
        parentTold: false,
        nudgedAtMs: minutesAgo(35),
      },
    });
    // Stalled Leader whose parent Keeper was told (stays working, quiet amber note).
    updateSession(snap, "agy:l-checkout", {
      attention: "working",
      working: true,
      turnStartedAt: minutesAgo(15),
      trouble: {
        kind: "stalled",
        sinceMs: minutesAgo(12),
        step: 1,
        parentTold: true,
      },
    });
    // Stalled Worker whose Leader was told (stays working, quiet amber note).
    updateSession(snap, "claude:w-login-2", {
      attention: "working",
      working: true,
      turnStartedAt: minutesAgo(20),
      trouble: {
        kind: "stalled",
        sinceMs: minutesAgo(14),
        step: 1,
        parentTold: true,
      },
    });
  });
}

/** Interrupted solo/Keeper session + Interrupted Leader whose task is in `interrupted` state. */
export function troubleInterruptedSnapshot(): HubSnapshot {
  return cloneWith((snap) => {
    // Non-worker solo interrupted session -> 「恢复会话」「知道了」
    updateSession(snap, "grok:s-research", {
      ended: true,
      working: false,
      attention: "waiting",
      escalation: undefined,
      trouble: {
        kind: "interrupted",
        sinceMs: minutesAgo(5),
        step: 0,
        parentTold: false,
      },
    });
    // Interrupted Leader with task in INTERRUPTED -> 「恢复会话」「标为完成」「放弃」
    updateSession(snap, "claude:l-login", {
      ended: true,
      working: false,
      attention: "waiting",
      escalation: undefined,
      trouble: {
        kind: "interrupted",
        sinceMs: minutesAgo(8),
        step: 0,
        parentTold: false,
      },
    });
    const loginTask = snap.tasks.find((t) => t.id === "t-login");
    if (loginTask) {
      loginTask.state = "interrupted";
      loginTask.updatedAt = NOW - 8 * 60_000;
    }
  });
}

/** Multi-session herdr restart batch (`batchSize: 3`) grouped as one notice in 「等你」. */
export function troubleBatchInterruptedSnapshot(): HubSnapshot {
  return cloneWith((snap) => {
    const batch = {
      kind: "interrupted" as const,
      sinceMs: minutesAgo(3),
      step: 0,
      parentTold: false,
      batchId: "batch-herdr-restart",
      batchSize: 3,
    };
    for (const id of ["claude:k-acme", "grok:l-ci", "grok:s-research"]) {
      updateSession(snap, id, {
        ended: true,
        working: false,
        attention: "waiting",
        escalation: undefined,
        trouble: { ...batch },
      });
    }
    const ciTask = snap.tasks.find((t) => t.id === "t-ci");
    if (ciTask) {
      ciTask.state = "interrupted";
      ciTask.updatedAt = NOW - 3 * 60_000;
    }
  });
}

/** Legacy hub that did not announce `trouble` capability: trouble fields ignored, nothing new shown. */
export function troubleLegacyHubSnapshot(): HubSnapshot {
  const snap = troubleStalledSnapshot();
  snap.hub.caps.trouble = false;
  return snap;
}

/** Machine with pane-unverified sessions hidden everywhere except the quiet machine-page disclosure. */
export function hiddenPaneUnverifiedSnapshot(): HubSnapshot {
  return cloneWith((snap) => {
    const template = snap.sessions.find((s) => s.id === "codex:k-shop") ?? snap.sessions[0]!;
    snap.sessions.push(
      {
        ...template,
        id: "m-1/native/codex:unverified-1",
        title: "整理迁移脚本",
        titleByUser: true,
        brief: undefined,
        machine: "my-mac",
        machineId: "m-1",
        envId: "native",
        role: "solo",
        project: "acme-api",
        projectId: "acme-api",
        cwd: "/home/me/acme-api",
        attention: "waiting",
        working: false,
        ended: false,
        paneUnverified: true,
        trouble: { kind: "interrupted", sinceMs: minutesAgo(6), step: 0, parentTold: false },
        startedAt: minutesAgo(25),
        updatedAt: minutesAgo(6),
      },
      {
        ...template,
        id: "m-1/native/codex:unverified-2",
        title: "核对环境变量清单",
        titleByUser: true,
        brief: undefined,
        machine: "my-mac",
        machineId: "m-1",
        envId: "native",
        role: "solo",
        project: "acme-api",
        projectId: "acme-api",
        cwd: "/home/me/acme-api",
        attention: "working",
        working: true,
        ended: false,
        paneUnverified: true,
        trouble: undefined,
        startedAt: minutesAgo(18),
        updatedAt: minutesAgo(2),
      },
    );
  });
}
