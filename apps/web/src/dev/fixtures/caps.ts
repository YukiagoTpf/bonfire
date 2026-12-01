import type { AgentCaps, AgentKind, Delivery } from "@/model/types";

// What each agent's adapter declares (runtime.Caps), with the queue the
// daemon's runtime adds on top (contract v4). Claude's follow its adapter
// (internal/runtime/claude/adapter.go); the others are still what they are
// expected to declare, until their adapters land. The point here is that
// the five differ, so the screens must follow caps, not names.

/** What an adapter declares; the queue fields come from the runtime. */
type AdapterCaps = Omit<AgentCaps, "queueAfterTurn" | "withdrawQueued" | "clearQueue" | "queueSendNow">;

/**
 * The daemon's runtime keeps the after-turn queue for every agent: it can
 * always queue, withdraw and clear. 「立即发送」 on a queued message steers
 * it in, so only an agent that steers has it (RuntimeEnvCapsToProto in
 * internal/protocol/runtimecaps.go).
 */
function withRuntimeQueue(caps: AdapterCaps): AgentCaps {
  return { ...caps, queueAfterTurn: true, withdrawQueued: true, clearQueue: true, queueSendNow: caps.steer };
}

/** Busy-time delivery when the user does not pick: after the turn, for every agent (contract v4). */
export const BUSY_DEFAULT: Delivery = "after_turn";

const NONE: AdapterCaps = {
  resume: false,
  fork: false,
  interrupt: false,
  steer: false,
  steerWithAttachments: false,
  images: false,
  files: false,
  slashCommands: false,
  liveModelSwitch: false,
  liveEffortSwitch: false,
  livePermissionSwitch: false,
  permissionModes: [],
  compact: false,
  rewindConversation: false,
  contextWindow: false,
  approval: false,
  approvalSessionScope: false,
  approvalAlwaysScope: false,
  questions: false,
  planReview: false,
  customDialog: false,
  subagents: false,
  backgroundTasks: false,
  stopSingleTask: false,
  workflows: false,
  scheduledWake: false,
};

const ADAPTERS: Record<AgentKind, AdapterCaps> = {
  claude: {
    ...NONE,
    resume: true,
    fork: true,
    interrupt: true,
    steer: true,
    images: true,
    files: true,
    slashCommands: true,
    liveModelSwitch: true,
    liveEffortSwitch: true,
    livePermissionSwitch: true,
    // The adapter's ids (set_permission_mode); words.ts names them.
    permissionModes: ["default", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"],
    compact: true,
    rewindConversation: true,
    contextWindow: true,
    approval: true,
    approvalSessionScope: true,
    questions: true,
    planReview: true,
    subagents: true,
    backgroundTasks: true,
    stopSingleTask: true,
    workflows: true,
    scheduledWake: true,
  },
  // Those that steer take a message mid-turn as well as after it: the
  // composer shows a pill for which one (ui-guidelines 8.13). Agy does
  // not, so it only waits for the turn to end.
  codex: {
    ...NONE,
    resume: true,
    fork: true,
    interrupt: true,
    steer: true,
    images: true,
    slashCommands: true,
    liveModelSwitch: true,
    liveEffortSwitch: true,
    // Decided when the session starts (to be measured): shown, not changeable.
    livePermissionSwitch: false,
    permissionModes: ["read-only", "auto", "full access"],
    compact: true,
    rewindConversation: true,
    contextWindow: true,
    approval: true,
    approvalAlwaysScope: true,
    backgroundTasks: true,
  },
  pi: {
    ...NONE,
    resume: true,
    fork: true,
    interrupt: true,
    steer: true,
    images: true,
    liveModelSwitch: true,
    liveEffortSwitch: true,
    // Pi has no permission system: no pill, no cards (docs/architecture.md 5.3).
    permissionModes: [],
    compact: true,
    rewindConversation: true,
    contextWindow: true,
    customDialog: true,
  },
  grok: {
    ...NONE,
    resume: true,
    interrupt: true,
    steer: true,
    images: true,
    liveModelSwitch: true,
    liveEffortSwitch: true,
    livePermissionSwitch: false,
    permissionModes: ["ask", "auto"],
    compact: true,
    contextWindow: true,
    approval: true,
    approvalSessionScope: true,
    questions: true,
    planReview: true,
    subagents: true,
    backgroundTasks: true,
  },
  agy: {
    ...NONE,
    resume: true,
    interrupt: true,
    liveModelSwitch: true,
    livePermissionSwitch: true,
    permissionModes: ["review", "auto"],
    approval: true,
    questions: true,
    subagents: true,
    backgroundTasks: true,
    scheduledWake: true,
  },
};

export const CAPS = Object.fromEntries(Object.entries(ADAPTERS).map(([kind, caps]) => [kind, withRuntimeQueue(caps)])) as Record<AgentKind, AgentCaps>;

export const MODELS: Record<AgentKind, { models: string[]; efforts: string[] }> = {
  claude: { models: ["Opus 5.5", "Sonnet 5.5", "Haiku 5.5"], efforts: ["low", "medium", "high", "xhigh", "max"] },
  codex: { models: ["gpt-5.5", "gpt-5.5-mini"], efforts: ["low", "medium", "high"] },
  pi: { models: ["deepseek-v4-pro", "deepseek-v4"], efforts: ["off", "low", "medium", "high"] },
  grok: { models: ["grok-5", "grok-5-fast"], efforts: ["low", "high"] },
  agy: { models: ["gemini-3-pro", "gemini-3-flash"], efforts: [] },
};
