import { useState } from "react";

import { elapsed } from "@/model/format";
import { useHub } from "@/model/hub";
import { processSummary, stepTime, type ProcessBlock } from "@/model/process";
import type { ToolCall, ToolKind, WorkflowStep } from "@/model/types";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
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
    <span className="shrink-0 text-xs text-secondary tabular-nums">
      在跑{since !== undefined ? <> · <Elapsed since={since} now={hub.now} format={elapsed} /></> : null}
    </span>
  );
}

/** One frameless step row: icon, command/path in monospace, diff counts, duration, and danger triangle + text on failure (4.6). */
function CallRow({ call }: { call: ToolCall }) {
  const IconGlyph = KIND_ICON[call.kind];
  const took = call.startedAt !== undefined && call.endedAt !== undefined ? stepTime(call.endedAt - call.startedAt) : "";
  return (
    <li className="flex flex-col gap-1.5">
      <div className="flex min-h-ctl-xs min-w-0 items-center gap-2 rounded-md px-2 py-1 transition-colors duration-fast hover:bg-hover">
        <IconGlyph aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        <span className="min-w-0 flex-1 truncate font-mono text-xs text-secondary select-text">{call.summary}</span>
        {call.added || call.removed ? (
          <span className="shrink-0 font-mono text-xs tabular-nums">
            <span className="text-diff-added">+{call.added ?? 0}</span> <span className="text-diff-removed">−{call.removed ?? 0}</span>
          </span>
        ) : null}
        {took ? <span className="shrink-0 text-xs text-tertiary tabular-nums">{took}</span> : null}
        {call.running ? <StillRunning since={call.startedAt} /> : null}
        {call.failed ? (
          <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger">
            <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
            <span>出错</span>
          </span>
        ) : null}
      </div>
      {call.diff ? <CodeBlock kind="diff" code={call.diff} caption={call.summary} label={`${call.summary} 的改动`} /> : null}
      {call.output ? <CodeBlock code={call.output} tone="secondary" label={`${call.summary} 的输出`} /> : null}
    </li>
  );
}

function ThinkingStep({ block }: { block: Extract<ProcessBlock, { kind: "thinking" }> }) {
  return (
    <li className="flex flex-col gap-1">
      <span className="flex min-h-ctl-xs items-center gap-2 rounded-md px-2 py-1 text-sm text-secondary transition-colors duration-fast hover:bg-hover">
        <ThinkingIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        <span>{block.streaming ? "思考中" : `思考了 ${block.seconds} 秒`}</span>
      </span>
      {block.text ? <p className="pl-6 text-sm whitespace-pre-wrap text-secondary select-text">{block.text}</p> : null}
    </li>
  );
}

/** The agent's own subagent, shown as it is (redesign 4.5); its steps listed under it, not folded again (7.6). */
function SubagentStep({ block }: { block: Extract<ProcessBlock, { kind: "subagent" }> }) {
  return (
    <li className="flex flex-col gap-1">
      <span className="flex min-h-ctl-xs min-w-0 items-center gap-2 rounded-md px-2 py-1 text-sm text-secondary transition-colors duration-fast hover:bg-hover">
        <SubagentIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
        <span className="min-w-0 flex-1 truncate">
          子 agent {block.name}：{block.task}
        </span>
        <span className="shrink-0 text-xs text-tertiary tabular-nums">{block.calls.length} 步</span>
        {block.state === "running" ? <span className="shrink-0 text-xs text-secondary">在跑</span> : null}
        {block.state === "failed" ? (
          <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger">
            <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
            <span>出错</span>
          </span>
        ) : null}
      </span>
      <ul className="ml-2 border-l border-border pl-3">
        {block.calls.map((call) => (
          <CallRow key={call.id} call={call} />
        ))}
      </ul>
      {block.result ? <p className="pl-6 text-sm text-secondary select-text">{block.result}</p> : null}
    </li>
  );
}

/**
 * The thinking and tools between two of the agent's messages, folded to
 * one quiet line (ui-polish U2): 「跑命令 2 · 读文件 5 · 思考 1 · 1 分 3 秒」.
 * Open, every step in order inside a flat sunken well. A group with a failed
 * step says so on the folded line and opens by itself (ui-guidelines 7.9),
 * unless the user opened or closed it.
 */
export function ProcessGroup({ blocks }: { blocks: ProcessBlock[] }) {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const { parts, failed, ms } = processSummary(blocks);
  const took = stepTime(ms);
  const thinkingOnly = blocks.every((b) => b.kind === "thinking");
  const LeadIcon = thinkingOnly ? ThinkingIcon : ToolIcon;
  return (
    <Disclosure
      open={chosen ?? failed > 0}
      onOpenChange={setChosen}
      summary={
        <>
          <LeadIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          <span className="min-w-0 truncate">{parts.join(" · ")}</span>
          {took ? <span className="shrink-0 text-xs text-tertiary tabular-nums">· {took}</span> : null}
          {failed ? (
            <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger">
              <span aria-hidden className="text-tertiary">·</span>
              <AlertIcon aria-hidden className="size-3.5 text-danger" />
              <span>{failed} 个出错</span>
            </span>
          ) : null}
        </>
      }
    >
      <ProcessSteps blocks={blocks} />
    </Disclosure>
  );
}

/** The steps of a process line, one row each inside a flat sunken well (7.9); also under a chat's tool line. */
export function ProcessSteps({ blocks }: { blocks: ProcessBlock[] }) {
  return (
    <ul data-well="" className="mt-1.5 flex flex-col gap-0.5 rounded-lg bg-surface-sunken p-2">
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

/** A workflow's progress checklist inside a flat Card, only from real events (ui-guidelines 5.8): no percentages, no strike-through. */
export function WorkflowProgress({ name, steps }: { name: string; steps: WorkflowStep[] }) {
  const done = steps.filter((s) => s.state === "done").length;
  return (
    <Card padding="sm">
      <section aria-label={`工作流 ${name}`} className="flex flex-col gap-2">
        <header className="flex items-center gap-2">
          <WorkflowIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
          <h3 className="min-w-0 flex-1 truncate text-base font-medium text-text">工作流 · {name}</h3>
          <span className="shrink-0 font-mono text-xs text-secondary tabular-nums">
            {done}/{steps.length}
          </span>
        </header>
        <ol className="flex flex-col gap-1.5">
          {steps.map((step) => (
            <li key={step.label} className="flex items-center gap-2 text-sm">
              <span className="flex size-3.5 shrink-0 items-center justify-center">{STEP_ICON[step.state]}</span>
              <span className={cn("min-w-0 flex-1", step.state === "done" || step.state === "pending" ? "text-secondary" : "text-text")}>{step.label}</span>
              <span className="sr-only">{STEP_WORD[step.state]}</span>
            </li>
          ))}
        </ol>
      </section>
    </Card>
  );
}
