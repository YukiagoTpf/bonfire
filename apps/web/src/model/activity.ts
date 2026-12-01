// What a running turn is doing right now, in one line (Web ui-guidelines 9.7):
// 「运行 `npm test` · 12 秒」「查看 3 个文件」「查看 <path>」「搜索 …」「修改 <path>」「思考中」「正在写」.
// The source is the turn's latest step that is still going. Pure; tests in activity.test.ts.

import type { Block, ToolCall, ToolKind, TurnView } from "./types";

export interface Activity {
  /** 「运行」「查看」「修改」「思考中」「子 agent Explore：…」. */
  verb: string;
  /** A command, a path or a query, set in monospace (3.3). */
  subject?: string;
  /** When this step started; its time runs by the second. */
  since?: number;
}

const ONE_CALL: Record<Exclude<ToolKind, "read">, string> = {
  edit: "修改",
  run: "运行",
  search: "搜索",
  web: "查网页",
  agent: "子 agent",
  tasks: "更新待办",
  other: "调用",
};

function fromCall(call: ToolCall, calls: ToolCall[]): Activity {
  if (call.kind === "read") {
    const reads = calls.filter((c) => c.kind === "read").length;
    return reads > 1 ? { verb: `查看 ${reads} 个文件` } : { verb: "查看", subject: call.summary, since: call.startedAt };
  }
  const subject = call.kind === "tasks" || call.kind === "agent" ? undefined : call.summary;
  return { verb: ONE_CALL[call.kind], subject, since: call.startedAt };
}

/** The step a block is on, if it is still going. */
function activeIn(block: Block): Activity | undefined {
  switch (block.kind) {
    case "text":
      return block.streaming ? { verb: "正在写" } : undefined;
    case "thinking":
      return block.streaming ? { verb: "思考中" } : undefined;
    case "tools": {
      const call = block.calls.findLast((c) => c.running);
      return call ? fromCall(call, block.calls) : undefined;
    }
    case "subagent":
      return block.state === "running" ? { verb: `子 agent ${block.name}：${block.task}` } : undefined;
    case "workflow": {
      const step = block.steps.find((s) => s.state === "running");
      return step ? { verb: `工作流 ${block.name}：${step.label}` } : undefined;
    }
    default:
      return undefined;
  }
}

/**
 * What a running turn is doing: its latest step that is still going. A
 * turn whose steps are all done is between steps: 「思考中」, as the agent
 * is deciding what to do next.
 */
export function currentActivity(turn: TurnView): Activity {
  for (let i = turn.blocks.length - 1; i >= 0; i--) {
    const block = turn.blocks[i];
    const active = block ? activeIn(block) : undefined;
    if (active) return active;
  }
  return { verb: "思考中" };
}

/** The same sentence as plain text, for a list row's subtitle (U1). */
export function activityText(activity: Activity): string {
  return activity.subject ? `${activity.verb} ${activity.subject}` : activity.verb;
}
