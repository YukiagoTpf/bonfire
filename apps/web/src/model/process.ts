// The agent's process between two of its messages, folded into one line
// (ui-polish U2): 「跑命令 2 · 读文件 5 · 思考 1 · 1 分 3 秒」. Words match
// the apps' (ui-guidelines 12.2). Pure; tests in process.test.ts.

import { elapsed } from "./format";
import type { Block, ToolKind } from "./types";

export type ProcessBlock = Extract<Block, { kind: "thinking" | "tools" | "subagent" }>;

export type Segment = { kind: "process"; id: string; blocks: ProcessBlock[] } | { kind: "block"; block: Block };

const isProcess = (block: Block): block is ProcessBlock => block.kind === "thinking" || block.kind === "tools" || block.kind === "subagent";

/** A turn's blocks with each run of thinking, tools and subagents made one segment. */
export function segments(blocks: Block[]): Segment[] {
  const out: Segment[] = [];
  for (const block of blocks) {
    const last = out.at(-1);
    if (!isProcess(block)) out.push({ kind: "block", block });
    else if (last?.kind === "process") last.blocks.push(block);
    else out.push({ kind: "process", id: block.id, blocks: [block] });
  }
  return out;
}

const KIND_WORD: Record<ToolKind, string> = {
  run: "跑命令",
  read: "读文件",
  edit: "改代码",
  search: "搜索",
  web: "查网页",
  agent: "子 agent",
  tasks: "待办",
  other: "其它工具",
};

export interface ProcessSummary {
  /** 「跑命令 2」「读文件 5」「改代码 1 +3 −1」「思考 1」, in the order they first came. */
  parts: string[];
  /** Steps that failed. */
  failed: number;
  /** Known time spent, ms: thinking, and steps with both times. */
  ms: number;
}

export function processSummary(blocks: ProcessBlock[]): ProcessSummary {
  const counts = new Map<string, number>();
  const bump = (word: string) => counts.set(word, (counts.get(word) ?? 0) + 1);
  let failed = 0;
  let ms = 0;
  let added = 0;
  let removed = 0;
  for (const block of blocks) {
    if (block.kind === "thinking") {
      bump("思考");
      ms += block.seconds * 1000;
      continue;
    }
    if (block.kind === "subagent") {
      bump(KIND_WORD.agent);
      if (block.state === "failed") failed++;
      continue;
    }
    for (const call of block.calls) {
      bump(KIND_WORD[call.kind]);
      if (call.failed) failed++;
      if (call.startedAt !== undefined && call.endedAt !== undefined) ms += call.endedAt - call.startedAt;
      added += call.added ?? 0;
      removed += call.removed ?? 0;
    }
  }
  const parts = [...counts].map(([word, n]) => (word === KIND_WORD.edit && (added || removed) ? `${word} ${n} +${added} −${removed}` : `${word} ${n}`));
  return { parts, failed, ms };
}

/** A step's own time, written only from a second up (U2). */
export function stepTime(ms: number | undefined): string {
  return ms !== undefined && ms >= 1000 ? elapsed(ms) : "";
}
