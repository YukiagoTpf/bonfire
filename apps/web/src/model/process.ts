// Tool step batching, finished-turn folding, and per-turn file edit summary
// for the web session timelines (docs/ui-guidelines.md 7.9). Pure; tests in
// process.test.ts.

import { elapsed } from "./format";
import type { Block, ToolCall, ToolKind } from "./types";

export type ProcessBlock = Extract<Block, { kind: "thinking" | "tools" | "subagent" }>;

/** Step row verb per tool kind (same vocabulary in both timelines). */
export const STEP_VERB: Record<ToolKind, string> = {
  run: "运行",
  read: "查看",
  search: "搜索",
  web: "查网页",
  edit: "修改",
  agent: "子 agent",
  tasks: "更新待办",
  other: "调用",
};

/** Consecutive tool families that collapse into a batch row when 2+. */
export type BatchFamily = "explore" | "run" | "edit";

export function toolFamily(kind: ToolKind): BatchFamily | undefined {
  if (kind === "read" || kind === "search" || kind === "web") return "explore";
  if (kind === "run" || kind === "edit") return kind;
  return undefined;
}

export type ToolCallGroup =
  | { kind: "single"; id: string; call: ToolCall }
  | {
      kind: "batch";
      id: string;
      family: BatchFamily;
      calls: ToolCall[];
      label: string;
      added: number;
      removed: number;
      failed: number;
      running: boolean;
      ms: number;
    };

function editFileCount(calls: readonly ToolCall[]): number {
  const files = new Set<string>();
  let unnamed = 0;
  for (const call of calls) {
    const key = call.summary.trim();
    if (key) files.add(key);
    else unnamed++;
  }
  return files.size + unnamed;
}

function batchLabel(family: BatchFamily, calls: readonly ToolCall[]): string {
  if (family === "run") return `运行了 ${calls.length} 条命令`;
  if (family === "edit") return `修改了 ${editFileCount(calls)} 个文件`;
  let reads = 0;
  let searches = 0;
  let webs = 0;
  for (const call of calls) {
    if (call.kind === "read") reads++;
    else if (call.kind === "search") searches++;
    else if (call.kind === "web") webs++;
  }
  const clauses: string[] = [];
  if (reads > 0) clauses.push(`查看了 ${reads} 个文件`);
  if (searches > 0) clauses.push(reads > 0 ? `搜索 ${searches} 次` : `搜索了 ${searches} 次`);
  if (webs > 0) clauses.push(`查了 ${webs} 个网页`);
  return clauses.join("，");
}

function buildGroup(family: BatchFamily | undefined, calls: ToolCall[]): ToolCallGroup[] {
  if (!family || calls.length < 2) {
    return calls.map((call) => ({ kind: "single", id: call.id, call }));
  }
  let added = 0;
  let removed = 0;
  let failed = 0;
  let running = false;
  let ms = 0;
  for (const call of calls) {
    added += call.added ?? 0;
    removed += call.removed ?? 0;
    if (call.failed) failed++;
    if (call.running) running = true;
    if (call.startedAt !== undefined && call.endedAt !== undefined && call.endedAt > call.startedAt) {
      ms += call.endedAt - call.startedAt;
    }
  }
  return [
    {
      kind: "batch",
      id: calls[0]?.id ?? "batch",
      family,
      calls,
      label: batchLabel(family, calls),
      added,
      removed,
      failed,
      running,
      ms,
    },
  ];
}

/**
 * Group consecutive tool calls of the same family (explore, run, edit) into a
 * batch row when there are 2+; mixed other tools and singletons stay single rows.
 */
export function batchToolCalls(calls: readonly ToolCall[]): ToolCallGroup[] {
  const out: ToolCallGroup[] = [];
  let curFamily: BatchFamily | undefined;
  let curCalls: ToolCall[] = [];

  const flush = () => {
    if (curCalls.length === 0) return;
    out.push(...buildGroup(curFamily, curCalls));
    curFamily = undefined;
    curCalls = [];
  };

  for (const call of calls) {
    const family = toolFamily(call.kind);
    if (!family) {
      flush();
      out.push({ kind: "single", id: call.id, call });
      continue;
    }
    if (curFamily === family) {
      curCalls.push(call);
    } else {
      flush();
      curFamily = family;
      curCalls = [call];
    }
  }
  flush();
  return out;
}

/** Merge consecutive `tools` blocks so same-family calls across them still batch. */
export function mergeAdjacentTools(blocks: readonly Block[]): Block[] {
  const out: Block[] = [];
  for (const block of blocks) {
    const prev = out.at(-1);
    if (block.kind === "tools" && prev?.kind === "tools") {
      out[out.length - 1] = { ...prev, calls: [...prev.calls, ...block.calls] };
    } else {
      out.push(block);
    }
  }
  return out;
}

const WINDOWS_ABS = /^[a-zA-Z]:[/\\]/u;

function normalizeCwd(cwd: string): { base: string; ignoreCase: boolean } | undefined {
  const trimmed = cwd.trim();
  if (!trimmed) return undefined;
  const slash = trimmed.replace(/\\/gu, "/");
  const ignoreCase = WINDOWS_ABS.test(trimmed) || slash.startsWith("//");
  if (slash === "/") return { base: "/", ignoreCase: false };
  if (/^[a-zA-Z]:\/+$/u.test(slash)) return { base: `${slash.slice(0, 2)}/`, ignoreCase: true };
  return { base: slash.replace(/\/+$/u, ""), ignoreCase };
}

/**
 * Make a step subject or edit path relative to the session's `cwd` when it
 * sits inside it (`.` when equal); leaves siblings (`/home/me/acme-api2`)
 * and non-path strings untouched.
 */
export function relativeToCwd(target: string, cwd?: string): string {
  if (!cwd || !target) return target;
  const base = normalizeCwd(cwd);
  if (!base) return target;

  const slashTarget = target.replace(/\\/gu, "/");
  const rootTarget = slashTarget === "/" ? "/" : /^[a-zA-Z]:\/+$/u.test(slashTarget) ? `${slashTarget.slice(0, 2)}/` : undefined;
  const cleanTarget = rootTarget ?? slashTarget.replace(/\/+$/u, "");

  const cmp = (s: string) => (base.ignoreCase ? s.toLowerCase() : s);
  if (cmp(cleanTarget) === cmp(base.base)) return ".";

  const prefix = base.base.endsWith("/") ? base.base : `${base.base}/`;
  if (!cmp(slashTarget).startsWith(cmp(prefix))) return target;

  return slashTarget.slice(prefix.length) || ".";
}

export interface ProcessCountChip {
  kind: ToolKind;
  count: number;
  label: string;
  added?: number;
  removed?: number;
}

export interface ProcessSummary {
  /** 「已处理 2 分 10 秒」 or 「已处理」 when under 1 s / unknown. */
  header: string;
  /** 「运行 5 条命令」「查看 12 个文件」「修改 3 个文件 +40 −8」, in first-seen order. */
  parts: string[];
  /** Structured counts per tool kind for compact icon + count fold headers (layout 13.5, multiplatform 3.5). */
  chips: ProcessCountChip[];
  /** Steps that failed. */
  failed: number;
  /** Time spent, ms (turn duration when passed >= 1 s, else sum of step times). */
  ms: number;
}

const TALLY_UNIT: Record<Exclude<ToolKind, "edit" | "other">, [verb: string, unit: string]> = {
  run: ["运行", " 条命令"],
  read: ["查看", " 个文件"],
  search: ["搜索", " 次"],
  web: ["查", " 个网页"],
  agent: ["子 agent", " 个"],
  tasks: ["更新待办", " 次"],
};

export function processSummary(blocks: readonly Block[], durationMs?: number): ProcessSummary {
  const counts = new Map<ToolKind, number>();
  const bump = (key: ToolKind) => counts.set(key, (counts.get(key) ?? 0) + 1);
  let failed = 0;
  let stepMs = 0;
  let added = 0;
  let removed = 0;
  const editFiles = new Set<string>();
  let unnamedEdits = 0;

  for (const block of blocks) {
    if (block.kind === "thinking") {
      // Thinking duration is included in the fold header; no separate 「思考 N」 tally (fix 7).
      stepMs += block.seconds * 1000;
      continue;
    }
    if (block.kind === "subagent") {
      bump("agent");
      if (block.state === "failed") failed++;
      else failed += block.calls.filter((c) => c.failed).length;
      continue;
    }
    if (block.kind === "workflow") {
      failed += block.steps.filter((s) => s.state === "failed").length;
      continue;
    }
    if (block.kind !== "tools") continue;
    for (const call of block.calls) {
      bump(call.kind);
      if (call.failed) failed++;
      if (call.startedAt !== undefined && call.endedAt !== undefined && call.endedAt > call.startedAt) {
        stepMs += call.endedAt - call.startedAt;
      }
      if (call.kind === "edit") {
        const key = call.summary.trim();
        if (key) editFiles.add(key);
        else unnamedEdits++;
      }
      added += call.added ?? 0;
      removed += call.removed ?? 0;
    }
  }

  const chips: ProcessCountChip[] = [];
  const parts: string[] = [];
  for (const [key, n] of counts) {
    if (n <= 0) continue;
    if (key === "other") {
      const label = `其它工具 ${n} 次`;
      parts.push(label);
      chips.push({ kind: key, count: n, label });
      continue;
    }
    if (key === "edit") {
      const files = editFiles.size + unnamedEdits;
      if (files <= 0) continue;
      const base = `修改 ${files} 个文件`;
      const label = added || removed ? `${base} +${added} −${removed}` : base;
      parts.push(label);
      chips.push({ kind: key, count: files, label, added, removed });
      continue;
    }
    const [verb, unit] = TALLY_UNIT[key];
    const label = `${verb} ${n}${unit}`;
    parts.push(label);
    chips.push({ kind: key, count: n, label });
  }

  const ms = durationMs !== undefined && durationMs >= 1000 ? durationMs : stepMs;
  const took = stepTime(ms);
  return { header: took ? `已处理 ${took}` : "已处理", parts, chips, failed, ms };
}

export type FinishedTurnPiece =
  | { kind: "fold"; id: string; blocks: Block[]; autoOpen: boolean }
  | { kind: "block"; block: Block };

const isProcessBlock = (b: Block): boolean => b.kind === "thinking" || b.kind === "tools" || b.kind === "subagent";

const isPinnedOutside = (b: Block): boolean =>
  (b.kind === "interaction" && b.interaction.state === "pending") ||
  (b.kind === "notice" && (b.tone === "warning" || b.tone === "error")) ||
  // Subagents keep their own row: the user sees each one started, ran and handed back (design-system 6).
  b.kind === "subagent";

/**
 * Keep the last nonblank text and its following files visible. Pending
 * cards and warning/error notices also stay in place. Runs with process
 * steps fold into rows that open on failure or when there is no answer.
 */
export function splitFinishedTurn(blocks: readonly Block[]): FinishedTurnPiece[] {
  const visible = blocks.filter((block) => {
    if (block.kind === "text") return block.text.trim() !== "";
    if (block.kind === "files") return block.files.length > 0;
    return true;
  });
  const answerStart = visible.findLastIndex((block) => block.kind === "text");
  let answerEnd = answerStart + 1;
  if (answerStart >= 0) {
    while (visible[answerEnd]?.kind === "files") answerEnd++;
  }

  const out: FinishedTurnPiece[] = [];
  let chunk: Block[] = [];

  const flushChunk = () => {
    if (chunk.length === 0) return;
    if (!chunk.some(isProcessBlock)) {
      for (const b of chunk) out.push({ kind: "block", block: b });
    } else {
      const merged = mergeAdjacentTools(chunk);
      const hasFailed = processSummary(merged).failed > 0;
      out.push({
        kind: "fold",
        id: merged[0]?.id ?? "fold",
        blocks: merged,
        autoOpen: hasFailed || answerStart < 0,
      });
    }
    chunk = [];
  };

  for (const [index, block] of visible.entries()) {
    const isAnswer = index >= answerStart && index < answerEnd;
    if (isAnswer || isPinnedOutside(block)) {
      flushChunk();
      out.push({ kind: "block", block });
    } else {
      chunk.push(block);
    }
  }
  flushChunk();

  return out;
}

export interface TurnFileEdit {
  id: string;
  path: string;
  added: number;
  removed: number;
  diff?: string;
}

export interface TurnChanges {
  files: TurnFileEdit[];
  added: number;
  removed: number;
}

/**
 * Collect per-file edits from a turn's successful `edit` tool calls (including
 * subagent child calls), merging repeated edits to the same path in order.
 */
export function turnFileEdits(blocks: readonly Block[]): TurnChanges {
  const byKey = new Map<string, { id: string; path: string; added: number; removed: number; diffs: string[] }>();
  let totalAdded = 0;
  let totalRemoved = 0;

  const take = (call: ToolCall) => {
    if (call.kind !== "edit" || call.failed) return;
    const path = call.summary.trim();
    if (!path && !call.diff && !call.added && !call.removed) return;
    const key = path || call.id;
    let entry = byKey.get(key);
    if (!entry) {
      entry = { id: key, path: path || "未命名文件", added: 0, removed: 0, diffs: [] };
      byKey.set(key, entry);
    }
    const added = call.added ?? 0;
    const removed = call.removed ?? 0;
    entry.added += added;
    entry.removed += removed;
    totalAdded += added;
    totalRemoved += removed;
    if (call.diff) entry.diffs.push(call.diff.replace(/\n$/u, ""));
  };

  for (const block of blocks) {
    if (block.kind === "tools") {
      for (const call of block.calls) take(call);
    } else if (block.kind === "subagent") {
      for (const call of block.calls) take(call);
    }
  }

  const files: TurnFileEdit[] = [...byKey.values()].map((e) => ({
    id: e.id,
    path: e.path,
    added: e.added,
    removed: e.removed,
    ...(e.diffs.length > 0 ? { diff: e.diffs.join("\n@@\n") } : {}),
  }));
  return { files, added: totalAdded, removed: totalRemoved };
}

export type ProcessRhythmKind = "think" | "read" | "run" | "edit" | "error";

export interface ProcessRhythmBar {
  id: string;
  kind: ProcessRhythmKind;
  label?: string;
}

/**
 * Derive up to 16 chronological micro-rhythm bars for a folded turn header
 * (docs/layout.md 13.5, docs/design-system.md 6, testdata/agent-ui/turn-vectors.json).
 */
export function blocksToRhythm(blocks: readonly Block[]): ProcessRhythmBar[] {
  const bars: ProcessRhythmBar[] = [];
  for (const block of blocks) {
    if (block.kind === "thinking") {
      bars.push({ id: block.id, kind: "think" });
    } else if (block.kind === "tools") {
      for (const call of block.calls) {
        const kind: ProcessRhythmKind = call.failed
          ? "error"
          : call.kind === "edit"
            ? "edit"
            : call.kind === "run"
              ? "run"
              : "read";
        bars.push({ id: call.id, kind, label: call.summary || STEP_VERB[call.kind] });
      }
    } else if (block.kind === "subagent") {
      bars.push({ id: block.id, kind: block.state === "failed" ? "error" : "run", label: block.name });
    }
  }
  return bars.slice(-16);
}

/** A step's own time, written only from a second up (U2). */
export function stepTime(ms: number | undefined): string {
  return ms !== undefined && ms >= 1000 ? elapsed(ms) : "";
}
