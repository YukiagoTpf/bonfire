import { useState } from "react";

import { elapsed } from "@/model/format";
import { useHub } from "@/model/hub";
import { processSummary, stepTime, type ProcessBlock } from "@/model/process";
import type { ToolCall, ToolKind, WorkflowStep } from "@/model/types";
import { CodeBlock } from "@/ui/CodeBlock";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import {
  AlertIcon,
  DoneIcon,
  EditFileIcon,
  ReadFileIcon,
  SearchIcon,
  SubagentIcon,
  TerminalIcon,
  ThinkingIcon,
  TodoIcon,
  ToolIcon,
  WebIcon,
  WorkflowIcon,
  type Icon,
} from "@/ui/icons";
import { StatusDot } from "@/ui/StatusDot";

const KIND_ICON: Record<ToolKind, Icon> = {
  read: ReadFileIcon,
  edit: EditFileIcon,
  run: TerminalIcon,
  search: SearchIcon,
  web: WebIcon,
  agent: SubagentIcon,
  tasks: TodoIcon,
  other: ToolIcon,
};

/** A step still running: its time, by the second; the turn's last line has the spinner (ui-guidelines 9.7). */
function StillRunning({ since }: { since?: number }) {
  const hub = useHub();
  return (
    <span className="shrink-0 text-secondary">
      在跑{since !== undefined ? <> · <Elapsed since={since} now={hub.now} format={elapsed} /></> : null}
    </span>
  );
}

/** One step: icon, what (monospace), lines changed, its time, and a red triangle when it failed. */
function CallRow({ call }: { call: ToolCall }) {
  const IconGlyph = KIND_ICON[call.kind];
  const took = call.startedAt !== undefined && call.endedAt !== undefined ? stepTime(call.endedAt - call.startedAt) : "";
  return (
    <li className="flex flex-col gap-1.5 py-1">
      <div className="flex min-w-0 items-start gap-2 text-xs">
        <IconGlyph aria-hidden className="mt-0.5 size-3.5 shrink-0 text-tertiary" />
        <span className="line-clamp-2 min-w-0 flex-1 font-mono break-all text-secondary select-text">{call.summary}</span>
        {call.added || call.removed ? (
          <span className="shrink-0 font-mono">
            <span className="text-diff-added">+{call.added ?? 0}</span> <span className="text-diff-removed">−{call.removed ?? 0}</span>
          </span>
        ) : null}
        {took ? <span className="shrink-0 text-secondary tabular-nums">{took}</span> : null}
        {call.running ? <StillRunning since={call.startedAt} /> : null}
        {call.failed ? <AlertIcon aria-label="出错了" className="mt-0.5 size-3.5 shrink-0 text-danger" /> : null}
      </div>
      {call.diff ? <CodeBlock kind="diff" code={call.diff} caption={call.summary} label={`${call.summary} 的改动`} /> : null}
      {call.output ? <CodeBlock code={call.output} tone="secondary" label={`${call.summary} 的输出`} /> : null}
    </li>
  );
}

function ThinkingStep({ block }: { block: Extract<ProcessBlock, { kind: "thinking" }> }) {
  return (
    <li className="flex flex-col gap-1 py-1">
      <span className="flex items-center gap-2 text-xs text-secondary">
        <ThinkingIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        {block.streaming ? "思考中" : `思考了 ${block.seconds} 秒`}
      </span>
      {block.text ? <p className="pl-6 text-xs whitespace-pre-wrap text-secondary select-text">{block.text}</p> : null}
    </li>
  );
}

/** The agent's own subagent, shown as it is (redesign 4.5); its steps listed under it, not folded again (7.6). */
function SubagentStep({ block }: { block: Extract<ProcessBlock, { kind: "subagent" }> }) {
  return (
    <li className="flex flex-col gap-1 py-1">
      <span className="flex min-w-0 items-start gap-2 text-xs text-secondary">
        <SubagentIcon aria-hidden className="mt-0.5 size-3.5 shrink-0 text-tertiary" />
        <span className="min-w-0 flex-1">
          子 agent {block.name}：{block.task}
        </span>
        <span className="shrink-0">{block.calls.length} 步</span>
        {block.state === "running" ? <span className="shrink-0">在跑</span> : null}
        {block.state === "failed" ? <AlertIcon aria-label="子 agent 出错了" className="mt-0.5 size-3.5 shrink-0 text-danger" /> : null}
      </span>
      <ul className="ml-1.5 border-l border-border pl-4">
        {block.calls.map((call) => (
          <CallRow key={call.id} call={call} />
        ))}
      </ul>
      {block.result ? <p className="pl-6 text-xs text-secondary select-text">{block.result}</p> : null}
    </li>
  );
}

/**
 * The thinking and tools between two of the agent's messages, folded to
 * one line (ui-polish U2): 「跑命令 2 · 读文件 5 · 思考 1 · 1 分 3 秒」.
 * Open, every step in order. A group with a failed step says so on the
 * folded line and opens by itself (ui-guidelines 7.9), unless the user
 * opened or closed it.
 */
export function ProcessGroup({ blocks }: { blocks: ProcessBlock[] }) {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const { parts, failed, ms } = processSummary(blocks);
  const took = stepTime(ms);
  return (
    <Disclosure
      open={chosen ?? failed > 0}
      onOpenChange={setChosen}
      summary={
        <>
          <span className="min-w-0 truncate">{parts.join(" · ")}</span>
          {took ? <span className="shrink-0 tabular-nums">· {took}</span> : null}
          {failed ? (
            <span className="flex shrink-0 items-center gap-1">
              ·
              <AlertIcon aria-hidden className="size-3.5 text-danger" />
              {failed} 个出错
            </span>
          ) : null}
        </>
      }
    >
      <ProcessSteps blocks={blocks} />
    </Disclosure>
  );
}

/** The steps of a process line, one row each, behind a thin line (7.9); also under a chat's tool line. */
export function ProcessSteps({ blocks }: { blocks: ProcessBlock[] }) {
  return (
    <ul className="ml-2 border-l border-border py-1 pl-4">
      {blocks.map((block) => {
        switch (block.kind) {
          case "thinking":
            return <ThinkingStep key={block.id} block={block} />;
          case "subagent":
            return <SubagentStep key={block.id} block={block} />;
          case "tools":
            return block.calls.map((call) => <CallRow key={call.id} call={call} />);
        }
      })}
    </ul>
  );
}

const STEP_ICON = {
  done: <DoneIcon aria-hidden className="size-3.5 text-new-text" />,
  running: <StatusDot tone="working" />,
  pending: <span aria-hidden className="size-1.5 rounded-full bg-tertiary" />,
  failed: <AlertIcon aria-hidden className="size-3.5 text-danger" />,
} as const;

const STEP_WORD = { done: "做完", running: "在做", pending: "没开始", failed: "出错" } as const;

/** A workflow's progress, only from real events (ui-guidelines 5.8): no percentages. */
export function WorkflowProgress({ name, steps }: { name: string; steps: WorkflowStep[] }) {
  const done = steps.filter((s) => s.state === "done").length;
  return (
    <section aria-label={`工作流 ${name}`} className="rounded-lg border border-border bg-surface px-3 py-2">
      <header className="flex items-center gap-2 text-xs text-secondary">
        <WorkflowIcon aria-hidden className="size-3.5 text-tertiary" />
        <span className="min-w-0 flex-1 truncate">工作流 · {name}</span>
        <span className="font-mono">
          {done}/{steps.length}
        </span>
      </header>
      <ol className="mt-1.5 flex flex-col gap-1">
        {steps.map((step) => (
          <li key={step.label} className="flex items-center gap-2 text-xs">
            <span className="flex size-4 items-center justify-center">{STEP_ICON[step.state]}</span>
            <span className={step.state === "pending" ? "text-secondary" : "text-text"}>{step.label}</span>
            <span className="sr-only">{STEP_WORD[step.state]}</span>
          </li>
        ))}
      </ol>
    </section>
  );
}
