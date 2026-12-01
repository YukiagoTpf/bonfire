import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { elapsed } from "@/model/format";
import { useHub } from "@/model/hub";
import {
  batchToolCalls,
  processSummary,
  relativeToCwd,
  STEP_VERB,
  stepTime,
  type BatchFamily,
  type ProcessBlock,
  type ToolCallGroup,
} from "@/model/process";
import type { Block, ToolCall, ToolKind, WorkflowStep } from "@/model/types";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { CodeBlock } from "@/ui/CodeBlock";
import { Disclosure } from "@/ui/Disclosure";
import { Elapsed } from "@/ui/Elapsed";
import {
  AlertIcon,
  CopyIcon,
  DoneIcon,
  EditFileIcon,
  ForwardIcon,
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
import { IconButton } from "@/ui/IconButton";
import { ScrollArea } from "@/ui/ScrollArea";
import { StatusDot } from "@/ui/StatusDot";
import { Tooltip } from "@/ui/Tooltip";

const COPIED_MS = 1500;

const SessionCwdContext = createContext<string | undefined>(undefined);

/** Provide `SessionView.cwd` downward so step rows, edit rows and Changes rows display paths relative to `cwd`. */
export function SessionCwdProvider({ cwd, children }: { cwd?: string; children: ReactNode }) {
  const inherited = useContext(SessionCwdContext);
  return <SessionCwdContext.Provider value={cwd ?? inherited}>{children}</SessionCwdContext.Provider>;
}

/** Read the enclosing session working directory (`SessionView.cwd`), if provided. */
export function useSessionCwd(): string | undefined {
  return useContext(SessionCwdContext);
}

/** `+N −M` diff counts with zero values dimmed in tertiary (not red/green). */
export function DiffCounts({ added, removed }: { added: number; removed: number }) {
  if (!added && !removed) return null;
  return (
    <span className="shrink-0 font-mono text-xs tabular-nums">
      <span className={added > 0 ? "text-diff-added" : "text-tertiary"}>+{added}</span>{" "}
      <span className={removed > 0 ? "text-diff-removed" : "text-tertiary"}>−{removed}</span>
    </span>
  );
}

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

const FAMILY_ICON: Record<BatchFamily, Icon> = {
  explore: ReadFileIcon,
  run: TerminalIcon,
  edit: EditFileIcon,
};

/** Keep an overflow box pinned to its tail while streaming and reveal a top fade once scrolled. */
function useTailScroll(content: string | undefined, follow: boolean) {
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const stickToBottom = useRef(true);
  const [scrolledTop, setScrolledTop] = useState(false);

  const onScroll = () => {
    const el = viewportRef.current;
    if (!el) return;
    setScrolledTop(el.scrollTop > 2);
    stickToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 8;
  };

  useLayoutEffect(() => {
    const el = viewportRef.current;
    if (!el || content === undefined) return;
    if (follow && stickToBottom.current) {
      el.scrollTop = el.scrollHeight;
    }
    setScrolledTop(el.scrollTop > 2);
  }, [content, follow]);

  return { viewportRef, scrolledTop, onScroll };
}

/** A step still running: its time, by the second; the turn's last line shows the active status (ui-guidelines 9.7). */
function StillRunning({ since }: { since?: number }) {
  const hub = useHub();
  return (
    <span className="shrink-0 text-xs text-secondary tabular-nums">
      在跑{since !== undefined ? <> · <Elapsed since={since} now={hub.now} format={elapsed} /></> : null}
    </span>
  );
}

/**
 * Shared sunken output frame for opened run steps (max 240 px, optional `$ <command>`
 * folded past `lines` lines) and opened read/search/web steps (max 160 px).
 */
function StepOutputFrame({
  command,
  output,
  failed,
  running = false,
  lines = 3,
  maxHeight,
  label,
}: {
  command?: string;
  output?: string;
  failed?: boolean;
  running?: boolean;
  lines?: 3 | 6;
  maxHeight: "run" | "read";
  label: string;
}) {
  const [cmdOpen, setCmdOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), COPIED_MS);
    return () => clearTimeout(timer);
  }, [copied]);

  const { viewportRef, scrolledTop, onScroll } = useTailScroll(output, running);
  const copySource = output || command || "";
  const longCmd = Boolean(command && (command.split("\n").length > lines || command.length > lines * 56));

  const copyButton = copySource ? (
    <IconButton
      icon={CopyIcon}
      size="sm"
      shape="round"
      variant="ghost"
      insetFocus
      label={copied ? "已复制" : `复制${label}`}
      done={copied}
      onClick={() => {
        navigator.clipboard
          ?.writeText(copySource)
          .then(() => setCopied(true))
          .catch(() => {});
      }}
    />
  ) : null;

  return (
    <div className="group/run min-w-0 overflow-hidden rounded-md border border-border bg-surface-sunken font-mono text-xs leading-4.5">
      <div className={cn("relative", copyButton && "flex items-start")}>
        {scrolledTop ? (
          <div aria-hidden className="pointer-events-none absolute inset-x-0 top-0 z-10 h-6 bg-linear-to-b from-surface-sunken to-transparent" />
        ) : null}
        <section
          ref={viewportRef}
          onScroll={onScroll}
          aria-label={label}
          className={cn(
            "min-w-0 flex-1 overflow-y-auto px-3 py-2 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            maxHeight === "run" ? "max-h-60" : "max-h-40",
          )}
        >
          {command ? (
            <div>
              <p className={cn("break-words whitespace-pre-wrap text-text select-text", longCmd && !cmdOpen && (lines === 6 ? "line-clamp-6" : "line-clamp-3"))}>
                <span aria-hidden className="select-none text-tertiary">$ </span>
                {command}
              </p>
              {longCmd ? (
                <button
                  type="button"
                  aria-expanded={cmdOpen}
                  onClick={() => setCmdOpen((v) => !v)}
                  className="mt-0.5 cursor-pointer rounded-xs font-sans text-xs text-secondary underline decoration-border-strong underline-offset-2 outline-none hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45"
                >
                  {cmdOpen ? "收起命令" : "展开命令"}
                </button>
              ) : null}
            </div>
          ) : null}
          {output ? (
            <pre className={cn("font-mono break-words whitespace-pre-wrap text-secondary select-text", command && "mt-1.5")}>{output}</pre>
          ) : null}
        </section>
        {copyButton ? (
          <span
            className={cn(
              "relative z-20 mt-1 mr-1 shrink-0 font-sans opacity-0 transition-opacity duration-fast group-hover/run:opacity-100 group-focus-within/run:opacity-100 pointer-coarse:opacity-100",
              copied && "opacity-100",
            )}
          >
            {copyButton}
          </span>
        ) : null}
      </div>
      {failed ? (
        <div className="flex items-center gap-1 border-t border-border px-3 py-1 font-sans text-xs text-danger">
          <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
          <span>出错</span>
        </div>
      ) : null}
    </div>
  );
}

/** Chevron wrapped so transition classes sit on the wrapper rather than the icon primitive. */
export function StepChevron({ open }: { open: boolean }) {
  return (
    <span className={cn("inline-flex shrink-0 transition-transform duration-fast ease-standard", open && "rotate-90")}>
      <ForwardIcon aria-hidden className="size-3.5 text-tertiary" />
    </span>
  );
}

/** Command box in the Run-step visual style (reused by PermissionCard for shell commands). */
export function RunBox({
  command,
  output,
  failed,
  running,
  lines = 3,
  label,
}: {
  command: string;
  output?: string;
  failed?: boolean;
  running?: boolean;
  lines?: 3 | 6;
  label: string;
}) {
  return <StepOutputFrame command={command} output={output} failed={failed} running={running} lines={lines} maxHeight="run" label={label} />;
}

/** One compact step row (24 px min height, verb + mono subject, chevron only when expandable). */
export function CallRow({ call }: { call: ToolCall }) {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const cwd = useSessionCwd();
  const expandable = Boolean(call.diff || call.output);
  const open = expandable && (chosen ?? Boolean(call.running && call.output));

  const IconGlyph = KIND_ICON[call.kind];
  const verb = STEP_VERB[call.kind];
  const subject = call.kind === "tasks" && call.summary === verb ? "" : call.summary;
  const shownSubject = subject ? relativeToCwd(subject, cwd) : "";
  const took = !call.running && call.startedAt !== undefined && call.endedAt !== undefined ? stepTime(call.endedAt - call.startedAt) : "";

  const rowClass = cn(
    "flex w-full min-w-0 items-center gap-1.5 rounded-sm px-1.5 py-1 text-left transition-colors duration-fast hover:bg-hover",
    expandable ? "min-h-ctl-md" : "min-h-ctl-xs",
  );

  const subjectSpan = shownSubject ? (
    <span className={cn("min-w-0 flex-1 truncate font-mono text-xs text-text", !expandable && "select-text")}>{shownSubject}</span>
  ) : (
    <span className="min-w-0 flex-1" />
  );

  const body = (
    <>
      <span className="flex size-4 shrink-0 items-center justify-center">
        <IconGlyph aria-hidden className="size-3.5 text-tertiary" />
      </span>
      <span className="shrink-0 text-xs text-secondary">{verb}</span>
      {!expandable && subject ? <Tooltip label={subject}>{subjectSpan}</Tooltip> : subjectSpan}
      <DiffCounts added={call.added ?? 0} removed={call.removed ?? 0} />
      {took ? <span className="shrink-0 text-xs text-tertiary tabular-nums">{took}</span> : null}
      {call.running ? <StillRunning since={call.startedAt} /> : null}
      {call.failed ? (
        <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger">
          <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
          <span>出错</span>
        </span>
      ) : null}
      {expandable ? <StepChevron open={open} /> : null}
    </>
  );

  const trigger = expandable ? (
    <button
      type="button"
      aria-expanded={open}
      onClick={() => setChosen(!open)}
      className={cn(rowClass, "cursor-pointer outline-none select-none active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45")}
    >
      {body}
    </button>
  ) : (
    <div className={rowClass}>{body}</div>
  );

  return (
    <li className="flex flex-col gap-1">
      {expandable && subject ? <Tooltip label={subject}>{trigger}</Tooltip> : trigger}
      {open ? (
        <div className="pl-6">
          {call.kind === "run" && call.output ? (
            <RunBox command={call.summary} output={call.output} failed={call.failed} running={call.running} label={`${call.summary} 的输出`} />
          ) : (
            <div className="flex flex-col gap-1.5">
              {call.diff ? <CodeBlock kind="diff" code={call.diff} label={`${call.summary} 的改动`} /> : null}
              {call.output ? (
                <StepOutputFrame output={call.output} failed={call.failed} running={call.running} maxHeight="read" label={`${call.summary} 的输出`} />
              ) : null}
            </div>
          )}
        </div>
      ) : null}
    </li>
  );
}

/** Consecutive calls of one family collapsed into one batch row; opened, children sit inside a 1 px rail at 8 px. */
function BatchRow({ batch, defaultOpen = false }: { batch: Extract<ToolCallGroup, { kind: "batch" }>; defaultOpen?: boolean }) {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const open = chosen ?? (defaultOpen || batch.failed > 0);
  const IconGlyph = FAMILY_ICON[batch.family];
  const took = !batch.running ? stepTime(batch.ms) : "";

  return (
    <li className="flex flex-col">
      <Disclosure
        open={open}
        onOpenChange={setChosen}
        summary={
          <>
            <span className="flex size-4 shrink-0 items-center justify-center">
              <IconGlyph aria-hidden className="size-3.5 text-tertiary" />
            </span>
            <span className="min-w-0 flex-1 truncate text-xs text-secondary">{batch.label}</span>
            {batch.family === "edit" ? <DiffCounts added={batch.added} removed={batch.removed} /> : null}
            {took ? <span className="shrink-0 text-xs text-tertiary tabular-nums">{took}</span> : null}
            {!open && batch.running ? <span className="shrink-0 text-xs text-secondary">在跑</span> : null}
            {batch.failed > 0 ? (
              <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger">
                <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
                <span>{batch.failed} 个出错</span>
              </span>
            ) : null}
          </>
        }
      >
        <ul className="mt-1 ml-2 flex flex-col gap-0.5 border-l border-border pl-3">
          {batch.calls.map((call) => (
            <CallRow key={call.id} call={call} />
          ))}
        </ul>
      </Disclosure>
    </li>
  );
}

/** A block of tool calls rendered with spec D4 batching and D1-D3 step rows. */
export function ToolsBlockView({ calls, activeBatchOpen = false }: { calls: readonly ToolCall[]; activeBatchOpen?: boolean }) {
  const groups = batchToolCalls(calls);
  return (
    <ul className="flex flex-col gap-0.5">
      {groups.map((group, index) =>
        group.kind === "single" ? (
          <CallRow key={group.id} call={group.call} />
        ) : (
          <BatchRow key={group.id} batch={group} defaultOpen={activeBatchOpen && index === groups.length - 1} />
        ),
      )}
    </ul>
  );
}

/** Thinking step: tail-following 120 px stream while active; folded when done; row-only when empty/redacted. */
export function ThinkingStep({ block }: { block: Extract<ProcessBlock, { kind: "thinking" }> }) {
  const label = block.streaming ? "思考中" : block.seconds > 0 ? `思考了 ${block.seconds} 秒` : "已思考";
  const hasText = Boolean(block.text.trim());
  const { viewportRef, scrolledTop, onScroll } = useTailScroll(block.text, Boolean(block.streaming));

  if (!hasText) {
    return (
      <div className="flex min-h-ctl-xs items-center gap-1.5 rounded-sm px-1.5 py-1 text-xs text-secondary">
        <span className="flex size-4 shrink-0 items-center justify-center">
          <ThinkingIcon aria-hidden className="size-3.5 text-tertiary" />
        </span>
        <span>{label}</span>
      </div>
    );
  }

  if (block.streaming) {
    return (
      <div className="flex flex-col gap-1">
        <div className="flex min-h-ctl-xs items-center gap-1.5 rounded-sm px-1.5 py-1 text-xs text-secondary">
          <span className="flex size-4 shrink-0 items-center justify-center">
            <ThinkingIcon aria-hidden className="size-3.5 text-tertiary" />
          </span>
          <span>{label}</span>
        </div>
        <div className="relative ml-2 border-l border-border pl-3">
          {scrolledTop ? (
            <div aria-hidden className="pointer-events-none absolute inset-x-0 top-0 z-10 h-6 bg-linear-to-b from-bg to-transparent" />
          ) : null}
          <div ref={viewportRef} onScroll={onScroll} className="max-h-30 overflow-y-auto">
            <p className="text-base break-words whitespace-pre-wrap text-secondary select-text">{block.text}</p>
          </div>
        </div>
      </div>
    );
  }

  return (
    <Disclosure
      defaultOpen={false}
      summary={
        <>
          <span className="flex size-4 shrink-0 items-center justify-center">
            <ThinkingIcon aria-hidden className="size-3.5 text-tertiary" />
          </span>
          <span className="min-w-0 truncate text-xs text-secondary">{label}</span>
        </>
      }
    >
      <div className="mt-1 ml-2 border-l border-border pl-3">
        <ScrollArea edgeFade fadeFrom="bg" aria-label="思考过程" viewportClassName="max-h-60">
          <p className="py-1 text-base break-words whitespace-pre-wrap text-secondary select-text">{block.text}</p>
        </ScrollArea>
      </div>
    </Disclosure>
  );
}

/** Subagent step: row with task, step count and state; opened shows its steps in a rail and its result. */
export function SubagentStep({ block }: { block: Extract<ProcessBlock, { kind: "subagent" }> }) {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const expandable = block.calls.length > 0 || Boolean(block.result);
  const open = expandable && (chosen ?? (block.state === "running" || block.state === "failed"));
  const title = block.task ? `子 agent ${block.name}：${block.task}` : `子 agent ${block.name}`;

  const summary = (
    <>
      <span className="flex size-4 shrink-0 items-center justify-center">
        <SubagentIcon aria-hidden className="size-3.5 text-tertiary" />
      </span>
      <span className="min-w-0 flex-1 truncate text-xs text-secondary">{title}</span>
      {block.calls.length > 0 ? <span className="shrink-0 text-xs text-tertiary tabular-nums">{block.calls.length} 步</span> : null}
      {block.state === "running" ? <span className="shrink-0 text-xs text-secondary">在跑</span> : null}
      {block.state === "failed" ? (
        <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger">
          <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
          <span>出错</span>
        </span>
      ) : null}
    </>
  );

  if (!expandable) {
    return <div className="flex min-h-ctl-xs min-w-0 items-center gap-1.5 rounded-sm px-1.5 py-1">{summary}</div>;
  }

  return (
    <Disclosure open={open} onOpenChange={setChosen} summary={summary}>
      <div className="mt-1 ml-2 flex flex-col gap-1.5 border-l border-border pl-3">
        {block.calls.length > 0 ? (
          <ul className="flex flex-col gap-0.5">
            {block.calls.map((call) => (
              <CallRow key={call.id} call={call} />
            ))}
          </ul>
        ) : null}
        {block.result ? <p className="px-1.5 text-base break-words whitespace-pre-wrap text-secondary select-text">{block.result}</p> : null}
      </div>
    </Disclosure>
  );
}

/**
 * Finished-turn fold row shared by Timeline (spec E) and ChatTimeline (spec F):
 * 「已处理 2 分 10 秒 · 运行 5 条命令 · 查看 12 个文件 · 修改 3 个文件 +40 −8」 (+ 「1 个出错」).
 * Auto-opens on failure or when the turn has no final answer, unless the user toggled it.
 */
export function ProcessFold({
  blocks,
  durationMs,
  autoOpen = false,
  renderBlock,
}: {
  blocks: readonly Block[];
  durationMs?: number;
  autoOpen?: boolean;
  renderBlock?: (block: Block) => ReactNode;
}) {
  const [chosen, setChosen] = useState<boolean | undefined>(undefined);
  const { header, parts, failed } = processSummary(blocks, durationMs);
  const open = chosen ?? (autoOpen || failed > 0);

  return (
    <Disclosure
      open={open}
      onOpenChange={setChosen}
      summary={
        <>
          <span className="min-w-0 flex-1 truncate text-xs text-secondary tabular-nums">
            <span>{header}</span>
            {parts.length > 0 ? <span className="text-tertiary"> · {parts.join(" · ")}</span> : null}
          </span>
          {failed > 0 ? (
            <span className="inline-flex shrink-0 items-center gap-1 text-xs text-danger">
              <AlertIcon aria-hidden className="size-3.5 shrink-0 text-danger" />
              <span>{failed} 个出错</span>
            </span>
          ) : null}
        </>
      }
    >
      <div className="mt-1.5 ml-2 flex min-w-0 flex-col gap-3 border-l border-border pl-3">
        <ProcessSteps blocks={blocks} renderBlock={renderBlock} />
      </div>
    </Disclosure>
  );
}

/** Process blocks rendered in order with D1-D7 steps and batches. */
export function ProcessSteps({
  blocks,
  renderBlock,
}: {
  blocks: readonly Block[];
  renderBlock?: (block: Block) => ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      {blocks.map((block) => {
        switch (block.kind) {
          case "thinking":
            return <ThinkingStep key={block.id} block={block} />;
          case "subagent":
            return <SubagentStep key={block.id} block={block} />;
          case "tools":
            return <ToolsBlockView key={block.id} calls={block.calls} />;
          default:
            return renderBlock ? <div key={block.id}>{renderBlock(block)}</div> : null;
        }
      })}
    </div>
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
          <span className="shrink-0 text-xs text-secondary tabular-nums">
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
