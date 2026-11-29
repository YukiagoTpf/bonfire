import type { AgentKind, Attention, Delivery, TaskState } from "./types";
import type { StateTone } from "@/ui/StatusDot";

// The words the screens use for states and agents (ui-guidelines 11.8).

/** The user's own agent (docs/redesign.md section 8): 「Fire Keeper」 on screen in every language (docs/layout.md section 12). */
export const SUPERAGENT_NAME = "Fire Keeper";

export const AGENT_NAME: Record<AgentKind, string> = {
  claude: "Claude Code",
  codex: "Codex",
  pi: "Pi",
  grok: "Grok",
  agy: "Agy",
};

/** An agent's name; one the screens do not know (a plugin's) keeps its own. */
export function agentName(agent: AgentKind): string {
  return (AGENT_NAME as Partial<Record<string, string>>)[agent] ?? agent;
}

export const ATTENTION_WORD: Record<Attention, string> = {
  waiting: "要你回答",
  new: "新进展",
  working: "工作中",
  quiet: "空闲",
  archived: "已归档",
};

export const ATTENTION_TONE: Record<Attention, StateTone> = {
  waiting: "waiting",
  new: "new",
  working: "working",
  quiet: "idle",
  archived: "offline",
};

export const TASK_STATE_WORD: Record<TaskState, string> = {
  planning: "定计划",
  working: "工作中",
  waiting: "要你回答",
  review: "待验收",
  done: "完成",
  failed: "没做成",
};

export const TASK_STATE_TONE: Record<TaskState, StateTone> = {
  planning: "working",
  working: "working",
  waiting: "waiting",
  review: "new",
  done: "idle",
  // Never shown as a dot: a failed task is the danger triangle (ui-guidelines 5.10), not the red dot of 要你回答.
  failed: "offline",
};

/**
 * How a message sent while the agent works lands, in the user's words
 * (ui-guidelines 8.13): it waits for the turn to end (the daemon's queue),
 * or it goes in now (steered into the running turn).
 */
export const BUSY_WAY: Record<Delivery, string> = {
  after_turn: "等这轮结束",
  steer: "立即发送",
};

/**
 * Permission modes travel as the agent's own ids (Claude's acceptEdits,
 * dontAsk, bypassPermissions); the screens show these names. They stay the
 * agent's English (ui-guidelines 11.2). An id with no entry shows as it is
 * (default, plan, auto).
 */
const PERMISSION_MODE_NAME: Record<string, string> = {
  acceptEdits: "accept edits",
  dontAsk: "don't ask",
  bypassPermissions: "bypass permissions",
};

/** What a permission mode id reads as on screen. */
export function permissionModeName(id: string): string {
  return PERMISSION_MODE_NAME[id] ?? id;
}

/** The send button while the agent works, verb + object (1.3). */
export const SEND_WHILE_WORKING: Record<Delivery, string> = {
  after_turn: "等这轮结束再发",
  steer: "立即发送",
};

/** Attention order on lists: 要你回答 → 新进展 → 工作中 → 空闲 (docs/layout.md 3.3). */
export const ATTENTION_RANK: Record<Attention, number> = { waiting: 0, new: 1, working: 2, quiet: 3, archived: 4 };
