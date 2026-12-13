import type { AgentKind, Attention, Delivery, InteractionView, LedgerNoteKind, LedgerSource, TaskState } from "./types";
import type { StateTone } from "@/ui/StatusDot";

// The words the screens use for states and agents (ui-guidelines 11.8).

/** The user's own agent (docs/redesign.md section 8): 「Fire Keeper」 on screen in every language (docs/layout.md section 12). */
export const SUPERAGENT_NAME = "Fire Keeper";

export const AGENT_NAME: Record<AgentKind, string> = {
  claude: "Claude Code",
  codex: "Codex",
  pi: "Pi",
  grok: "Grok",
  agy: "Antigravity",
};

/** An agent's name; one the screens do not know (a plugin's) keeps its own. */
export function agentName(agent: AgentKind): string {
  return (AGENT_NAME as Partial<Record<string, string>>)[agent] ?? agent;
}

export const ATTENTION_WORD: Record<Attention, string> = {
  waiting: "待回答",
  new: "新进展",
  working: "工作中",
  quiet: "空闲",
  archived: "已归档",
};

/** Use the same state for a card's visible and spoken labels. */
export function pendingWord(kind: InteractionView["kind"]): string {
  if (kind === "permission") return "待批准";
  if (kind === "plan") return "计划待批";
  return ATTENTION_WORD.waiting;
}

export const ATTENTION_TONE: Record<Attention, StateTone> = {
  waiting: "waiting",
  new: "new",
  working: "working",
  quiet: "idle",
  archived: "offline",
};

/** Task state labels (ui-guidelines 11.8, docs/layout.md 12.7). */
export const TASK_STATE_WORD: Record<TaskState, string> = {
  planning: "规划中",
  working: "进行中",
  waiting: "等待",
  review: "待验收",
  done: "已完成",
  failed: "失败",
  interrupted: "中断",
};

export const TASK_STATE_TONE: Record<TaskState, StateTone> = {
  planning: "idle",
  working: "working",
  waiting: "waiting",
  review: "idle",
  done: "idle",
  // Never shown as a dot: failed/interrupted tasks use the AlertIcon triangle with danger/warning tone.
  failed: "offline",
  interrupted: "offline",
};

/** Fixed order of 沉淀 groups (docs/layout.md 12.7). */
export const LEDGER_NOTE_KINDS: readonly LedgerNoteKind[] = ["decision", "convention", "open", "pitfall"];

/** 沉淀 group names (ui-guidelines 11.8, docs/layout.md 12.7). */
export const LEDGER_NOTE_KIND_WORD: Record<LedgerNoteKind, string> = {
  decision: "决定",
  convention: "约定",
  open: "待决",
  pitfall: "踩坑",
};

/** 流水 source labels (ui-guidelines 11.8, docs/layout.md 12.7). */
export const LEDGER_SOURCE_WORD: Record<LedgerSource, string> = {
  session: "会话",
  task: "任务",
  user: "你",
  git: "git",
  plugin: "插件",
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
  "accept-edits": "accept edits", // agy
  dontAsk: "don't ask",
  bypassPermissions: "bypass permissions",
  "always-approve": "always approve", // grok
  "on-request": "on request", // codex approval policies
  "on-failure": "on failure",
};

/**
 * What a permission mode id reads as on screen. Codex joins its approval
 * policy and sandbox ("on-request:workspace-write"): each part reads on its
 * own, so herdr Codex's three modes stay apart.
 */
export function permissionModeName(id: string): string {
  return id
    .split(":")
    .map((part) => PERMISSION_MODE_NAME[part] ?? part)
    .join(" · ");
}

const PERMISSION_TOOL_WORDS = {
  edit: { title: "要改文件", shortTitle: "要改", codeLabel: "要改的文件" },
  shell: { title: "要运行命令", shortTitle: "要运行", codeLabel: "要运行的命令" },
};

/** The heading and code label for a classified permission tool, in every layout. */
export function permissionToolWords(tool: string) {
  if (tool === "edit" || tool === "shell") return PERMISSION_TOOL_WORDS[tool];
  const title = `要用 ${tool}`;
  return { title, shortTitle: title, codeLabel: "内容" };
}

/** The send button while the agent works, verb + object (1.3). */
export const SEND_WHILE_WORKING: Record<Delivery, string> = {
  after_turn: "等这轮结束再发",
  steer: "立即发送",
};

/** Attention order on lists: 待回答 → 新进展 → 工作中 → 空闲 (docs/layout.md 3.3). */
export const ATTENTION_RANK: Record<Attention, number> = { waiting: 0, new: 1, working: 2, quiet: 3, archived: 4 };
