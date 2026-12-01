import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { answerText, answerWords, answered, choicesOf, type QuestionAnswer } from "@/model/choices";
import { answeredLine, failedLine, resolutionLine } from "@/model/answered";
import { useNames } from "@/model/names";
import { allowNeedsConfirm, destructiveConfirm, destructiveLine, SCOPE_WORDS, scopesOffered } from "@/model/permission";
import { relativeToCwd } from "@/model/process";
import { MaybeDoneError, type Resolution } from "@/model/transport";
import type { InteractionView, PermissionScope } from "@/model/types";
import { permissionModeName, permissionToolWords } from "@/model/words";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ChoiceList, type ChoiceListHandle } from "@/ui/ChoiceList";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { CodeBlock } from "@/ui/CodeBlock";
import { BackIcon, CopyIcon, EditFileIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { useAnnounce } from "@/ui/LiveRegion";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Menu, MenuChoices, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Pill } from "@/ui/Pill";
import { ScrollArea } from "@/ui/ScrollArea";
import { StatusDot } from "@/ui/StatusDot";
import { Textarea } from "@/ui/Textarea";
import { Tooltip } from "@/ui/Tooltip";

import { AnsweredLine } from "../cards/AnsweredLine";
import { FormCard } from "./FormCard";
import { RunBox, useSessionCwd } from "./ToolCalls";

const COPIED_MS = 1500;

export interface InteractionHeader {
  title?: string;
  action?: ReactNode;
  trailing?: ReactNode;
}

/**
 * Cards the agent puts in front of the user: a permission, a question, a
 * plan, an extension's dialog. Every answer is a light button (ui-guidelines
 * 1.6). An answer that went through turns the card into one line where it
 * was; one that failed leaves the card as it was and says why right under
 * it (5.11); nothing is resent by itself (5.7).
 */
export function InteractionCard({
  interaction,
  header,
  onRespond,
}: {
  interaction: InteractionView;
  /** Optional header override/actions when pinned above the composer (single card, single cue). */
  header?: InteractionHeader;
  /** Resolves when the hub took it; rejects with the reason to show. */
  onRespond: (resolution: Resolution) => Promise<void>;
}) {
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const announce = useAnnounce();
  const act = (key: string, resolution: Resolution) => async () => {
    setBusy(key);
    setError(null);
    try {
      await onRespond(resolution);
      announce(resolutionLine(interaction, resolution));
    } catch (e) {
      setError(e instanceof MaybeDoneError ? e.message : failedLine(resolution, e instanceof Error ? e.message : String(e)));
    } finally {
      setBusy(null);
    }
  };

  if (interaction.state !== "pending") return <Resolved interaction={interaction} />;
  return (
    <div key={interaction.id} data-pending-card={interaction.kind} className="motion-appear flex scroll-my-24 flex-col gap-2">
      <PendingCard key={interaction.id} interaction={interaction} header={header} busy={busy} act={act} />
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error}
        </Notice>
      ) : null}
    </div>
  );
}

function PendingCard({
  interaction,
  header,
  busy,
  act,
}: {
  interaction: InteractionView;
  header?: InteractionHeader;
  busy: string | null;
  act: (key: string, resolution: Resolution) => () => Promise<void>;
}) {
  switch (interaction.kind) {
    case "permission":
      return <PermissionCard interaction={interaction} header={header} busy={busy} act={act} />;
    case "question":
      return <QuestionCard interaction={interaction} header={header} busy={busy !== null} onAnswer={(text, answers) => act("answer", { kind: "answer", text, answers })()} />;
    case "plan":
      return <PlanCard interaction={interaction} header={header} busy={busy} act={act} />;
    case "dialog":
      return (
        <Card padding="sm">
          <CardHeader title={interaction.title} header={header} />
          {interaction.detail ? <p className="mt-1.5 text-sm text-secondary">{interaction.detail}</p> : null}
          <div className="mt-3 flex flex-wrap justify-end gap-2">
            {interaction.options.map((option) => (
              <Button key={option.key} size="sm" busy={busy === option.key} onClick={act(option.key, { kind: "dialog", key: option.key })}>
                {option.label}
              </Button>
            ))}
          </div>
        </Card>
      );
    case "form":
      return <FormCard key={interaction.id} interaction={interaction} header={header} busy={busy} act={act} />;
  }
}

/** Single red dot waiting cue with screen-reader label; neutral card header. */
function CardHeader({ title, header }: { title: string; header?: InteractionHeader }) {
  const names = useNames();
  return (
    <div className="flex items-center gap-2">
      <StatusDot tone="waiting" />
      <span className="sr-only">{names.waiting}</span>
      <h3 className="min-w-0 flex-1 truncate text-base font-medium text-text">{header?.title ?? title}</h3>
      {header?.action}
      {header?.trailing}
    </div>
  );
}

function PermissionFileRow({ path, label }: { path: string; label: string }) {
  const [copied, setCopied] = useState(false);
  const cwd = useSessionCwd();
  const shown = relativeToCwd(path, cwd);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), COPIED_MS);
    return () => clearTimeout(timer);
  }, [copied]);

  return (
    <div className="flex min-h-ctl-md items-center gap-2 rounded-md border border-border bg-surface-sunken px-3 py-1.5">
      <span className="flex size-4 shrink-0 items-center justify-center">
        <EditFileIcon aria-hidden className="size-3.5 text-tertiary" />
      </span>
      <Tooltip label={path}>
        <span className="min-w-0 flex-1 font-mono text-xs break-all text-text select-text">{shown}</span>
      </Tooltip>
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
            ?.writeText(path)
            .then(() => setCopied(true))
            .catch(() => {});
        }}
      />
    </div>
  );
}

/**
 * A permission (ui-guidelines 6.4): the command in a run box (or file row for edits),
 * the reason, then one row: the scope in a pill (「范围：只这一次」, only when
 * there is more than one), the allow button whose words follow the scope,
 * and 「拒绝」. Allowing once is one click; allowing more takes the pill
 * first, on purpose. A destructive action is never allowed for good.
 */
function PermissionCard({
  interaction,
  header,
  busy,
  act,
}: {
  interaction: Extract<InteractionView, { kind: "permission" }>;
  header?: InteractionHeader;
  busy: string | null;
  act: (key: string, resolution: Resolution) => () => Promise<void>;
}) {
  const offered = scopesOffered(interaction);
  const [selectedScope, setSelectedScope] = useState<PermissionScope>();
  const hasSubject = Boolean(interaction.summary.trim());
  // Only a concrete operation offered once can start with a selected scope (6.4).
  const defaultScope = hasSubject ? offered.find((option) => option.scope === "once")?.scope : undefined;
  const scope = offered.find((option) => option.scope === selectedScope)?.scope ?? defaultScope;
  const words = permissionToolWords(interaction.tool);
  const [explaining, setExplaining] = useState(false);
  const [why, setWhy] = useState("");
  // Cannot be undone: a yes first, not one click (6.1, 6.4).
  const [confirming, setConfirming] = useState(false);
  const deny = act("deny", { kind: "permission", allow: false });
  const allow = act("allow", { kind: "permission", allow: true, scope });
  return (
    <Card padding="sm">
      <CardHeader title={words.title} header={header} />
      {hasSubject ? (
        <div className="mt-2">
          {interaction.tool === "shell" ? (
            <RunBox command={interaction.summary} lines={6} label={words.codeLabel} />
          ) : interaction.tool === "edit" ? (
            <PermissionFileRow path={interaction.summary} label={words.codeLabel} />
          ) : (
            <CodeBlock code={interaction.summary} lines={6} label={words.codeLabel} />
          )}
        </div>
      ) : null}
      {interaction.reason ? <p className="mt-2 text-sm text-secondary">{interaction.reason}</p> : null}
      {interaction.destructive ? (
        <div className="mt-2">
          <Notice tone="warning" live={false}>
            {destructiveLine(interaction.destructiveReason)}
          </Notice>
        </div>
      ) : null}
      {explaining ? (
        <div className="mt-3 flex flex-col gap-2">
          <LineInput
            value={why}
            onChange={setWhy}
            clearOnSend={false}
            focusOnMount
            placeholder="为什么拒绝，让它怎么做"
            sendLabel="拒绝并发出说明"
            onSend={(text) => void act("deny-why", { kind: "permission", allow: false, message: text })()}
          />
          <div className="flex justify-end gap-2">
            <Button size="sm" variant="ghost" onClick={() => setExplaining(false)}>
              取消
            </Button>
          </div>
        </div>
      ) : (
        <div className="mt-3 flex flex-wrap items-center justify-end gap-2">
          {offered.length > 0 && (offered.length > 1 || !defaultScope) ? (
            <span className="mr-auto">
              <Pill
                label="范围"
                tone={scope === "always" ? "warning" : "default"}
                disabled={busy !== null}
                menu={
                  <MenuChoices
                    label="允许的范围"
                    value={scope ?? ""}
                    options={offered.map((o) => ({ value: o.scope, label: SCOPE_WORDS[o.scope].allow, detail: o.detail, warning: o.warning }))}
                    onChange={(next) => setSelectedScope(next || undefined)}
                  />
                }
              >
                {scope ? `范围：${SCOPE_WORDS[scope].pill}` : "选择允许范围"}
              </Pill>
            </span>
          ) : null}
          {scope ? (
            <Button size="sm" busy={busy === "allow"} onClick={allowNeedsConfirm(interaction) ? () => setConfirming(true) : allow}>
              {SCOPE_WORDS[scope].allow}
            </Button>
          ) : null}
          {interaction.rejectWithMessage ? (
            <Menu
              trigger={
                <Button size="sm" variant="ghost" busy={busy === "deny"}>
                  拒绝
                </Button>
              }
            >
              <MenuItem onSelect={() => void deny()}>拒绝</MenuItem>
              <MenuItem onSelect={() => setExplaining(true)}>拒绝并说明…</MenuItem>
            </Menu>
          ) : (
            <Button size="sm" variant="ghost" busy={busy === "deny"} onClick={deny}>
              拒绝
            </Button>
          )}
        </div>
      )}
      {scope ? (
        <ConfirmDialog
          open={confirming}
          onOpenChange={setConfirming}
          title="允许这一步？"
          description={destructiveConfirm(hasSubject ? interaction : { ...interaction, summary: interaction.tool })}
          confirmLabel={SCOPE_WORDS[scope].allow}
          onConfirm={allow}
        />
      ) : null}
    </Card>
  );
}

function QuestionCard({
  interaction,
  header,
  busy,
  onAnswer,
}: {
  interaction: Extract<InteractionView, { kind: "question" }>;
  header?: InteractionHeader;
  busy: boolean;
  onAnswer: (text: string, answers: QuestionAnswer[]) => Promise<void>;
}) {
  const names = useNames();
  const questions = interaction.questions.map((q) => ({ ...q, choices: choicesOf(q.options) }));
  const count = questions.length;
  const [step, setStep] = useState(0);
  const [answers, setAnswers] = useState<QuestionAnswer[]>(() => questions.map(() => ({ picked: [], own: "" })));
  const card = useRef<HTMLDivElement>(null);
  const list = useRef<ChoiceListHandle>(null);
  const submitButton = useRef<HTMLButtonElement>(null);
  // Moving on with the keyboard keeps the focus in the card (8.11).
  const refocus = useRef(false);
  useEffect(() => {
    if (!refocus.current) return;
    refocus.current = false;
    if (step < count) list.current?.focus();
    else submitButton.current?.focus();
  }, [step, count]);

  const go = (next: number) => {
    refocus.current = Boolean(card.current?.contains(document.activeElement)) || document.activeElement === document.body;
    setStep(Math.max(0, Math.min(count, next)));
  };
  const set = (index: number, change: Partial<QuestionAnswer>) =>
    setAnswers((all) => all.map((a, i) => (i === index ? { ...a, ...change } : a)));
  const submit = (final = answers) => onAnswer(answerText(final), final);

  const onlyOne = count === 1;
  const q = questions[step];
  const current = answers[step];

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target instanceof HTMLInputElement || event.target instanceof HTMLTextAreaElement) return;
    if (event.target instanceof Element && event.target.closest("[data-option-preview]")) return;
    if (onlyOne) return;
    if (event.key === "ArrowLeft" && step > 0) {
      event.preventDefault();
      go(step - 1);
    } else if (event.key === "ArrowRight" && step < count && answered(current)) {
      event.preventDefault();
      go(step + 1);
    } else if (/^[1-9]$/u.test(event.key) && step < count && !(event.target instanceof Element && event.target.closest("[role=radiogroup],[role=group]"))) {
      if (list.current?.pickNumber(Number.parseInt(event.key, 10))) event.preventDefault();
    }
  };

  const hasCustomHeader = Boolean(header?.title || header?.action);

  return (
    <Card padding="sm">
      {/* Keys work anywhere in the card; the rows are the controls. */}
      {/* oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- forwards ←, → and number keys from the card's own buttons */}
      <div ref={card} onKeyDown={onKeyDown} className="flex flex-col gap-3">
        {hasCustomHeader ? (
          <div className="flex items-center gap-2">
            <StatusDot tone="waiting" />
            <span className="sr-only">{names.waiting}</span>
            <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{header?.title}</span>
            {header?.action}
            {header?.trailing}
          </div>
        ) : null}
        {!onlyOne ? (
          <div className="flex min-h-ctl-sm items-center gap-2 text-xs text-secondary">
            {!hasCustomHeader ? <StatusDot tone="waiting" /> : null}
            {!hasCustomHeader ? <span className="sr-only">{names.waiting}</span> : null}
            {step > 0 ? <IconButton icon={BackIcon} label="上一题" size="sm" variant="ghost" onClick={() => go(step - 1)} /> : null}
            <span className="min-w-0 flex-1 tabular-nums">{step < count ? `第 ${step + 1} / ${count} 题` : "核对答案"}</span>
            {!hasCustomHeader ? header?.trailing : null}
          </div>
        ) : null}
        {q && current ? (
          <>
            <div className="flex items-center gap-2">
              {onlyOne && !hasCustomHeader ? (
                <>
                  <StatusDot tone="waiting" />
                  <span className="sr-only">{names.waiting}</span>
                </>
              ) : null}
              <h3 className="min-w-0 flex-1 text-base font-medium text-text">
                {q.header ? (
                  <span className="mr-2 inline-flex align-middle">
                    <Badge>{q.header}</Badge>
                  </span>
                ) : null}
                {q.question}
              </h3>
              {onlyOne && !hasCustomHeader ? header?.trailing : null}
            </div>
            <ChoiceList
              key={step}
              handle={list}
              label={q.question}
              multiple={q.multiSelect}
              options={q.choices.map((c) => ({
                value: c.label,
                label: c.label,
                detail: c.detail,
                recommended: c.recommended,
                preview: c.preview ? <CodeBlock code={c.preview} kind="text" label={`${c.label}的预览`} lines={4} wrap={false} copy={false} /> : undefined,
              }))}
              value={current.picked}
              onChange={(picked) => set(step, q.multiSelect ? { picked } : { picked, own: "" })}
              onPick={(value) => {
                const next = answers.map((a, i) => (i === step ? { picked: [value], own: "" } : a));
                setAnswers(next);
                if (onlyOne) void submit(next);
                else go(step + 1);
              }}
              own={{
                text: current.own,
                onText: (own) => set(step, q.multiSelect ? { own } : { own, picked: [] }),
                onSubmit: () => {
                  if (onlyOne && !q.multiSelect) void submit();
                  else if (!onlyOne) go(step + 1);
                },
              }}
            />
            {q.multiSelect || current.own.trim() ? (
              <div className="flex justify-end gap-2">
                {onlyOne ? (
                  <Button size="sm" disabled={!answered(current)} busy={busy} onClick={() => submit()}>
                    提交回答
                  </Button>
                ) : (
                  <Button size="sm" disabled={!answered(current)} onClick={() => go(step + 1)}>
                    继续
                  </Button>
                )}
              </div>
            ) : null}
          </>
        ) : (
          <>
            <ul className="flex flex-col gap-1">
              {questions.map((question, index) => (
                <li key={question.question}>
                  <button
                    type="button"
                    onClick={() => go(index)}
                    className="press flex min-h-ctl-row w-full cursor-pointer flex-col items-start rounded-md px-2 py-1.5 text-left outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                  >
                    <span className="text-xs text-secondary">{question.header || question.question}</span>
                    <span className="text-sm text-text">{answerWords(answers[index]) || "还没答"}</span>
                  </button>
                </li>
              ))}
            </ul>
            <div className="flex justify-end gap-2">
              <Button ref={submitButton} size="sm" disabled={!answers.every(answered)} busy={busy} onClick={() => submit()}>
                提交回答
              </Button>
            </div>
          </>
        )}
      </div>
    </Card>
  );
}

function PlanCard({
  interaction,
  header,
  busy,
  act,
}: {
  interaction: Extract<InteractionView, { kind: "plan" }>;
  header?: InteractionHeader;
  busy: string | null;
  act: (key: string, resolution: Resolution) => () => Promise<void>;
}) {
  const names = useNames();
  const { acceptEditsMode } = interaction;
  const [rejecting, setRejecting] = useState(false);
  const [feedback, setFeedback] = useState("");
  return (
    <Card padding="sm">
      <CardHeader title={names.pending.plan} header={header} />
      <PlanBody markdown={interaction.markdown} />
      {rejecting ? (
        <div className="mt-3 flex flex-col gap-2">
          <Textarea
            aria-label="打回的理由"
            placeholder="哪里要改"
            value={feedback}
            onChange={(e) => setFeedback(e.target.value)}
            rows={3}
          />
          <div className="flex justify-end gap-2">
            <Button size="sm" variant="ghost" onClick={() => setRejecting(false)}>
              取消
            </Button>
            <Button size="sm" busy={busy === "reject"} onClick={act("reject", { kind: "plan", approve: false, feedback })}>
              打回计划
            </Button>
          </div>
        </div>
      ) : (
        <div className="mt-3 flex flex-wrap justify-end gap-2">
          {/* How it goes on, in the agent's own words (11.2); never left for the agent to pick (iOS PlanForm). */}
          {acceptEditsMode ? (
            <Button size="sm" busy={busy === "approve-edits"} onClick={act("approve-edits", { kind: "plan", approve: true, mode: acceptEditsMode })}>
              {`批准，${permissionModeName(acceptEditsMode)}`}
            </Button>
          ) : null}
          <Button size="sm" busy={busy === "approve-each"} onClick={act("approve-each", { kind: "plan", approve: true, mode: "default" })}>
            批准，逐个确认
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setRejecting(true)}>
            打回
          </Button>
        </div>
      )}
    </Card>
  );
}

/** Lines of a plan shown before 「显示全部」; open, it scrolls inside past about 30 (ui-guidelines 3.8). */
const PLAN_LINES = 12;

function PlanBody({ markdown }: { markdown: string }) {
  const [open, setOpen] = useState(false);
  const long = markdown.split("\n").length > PLAN_LINES;
  return (
    <div className="mt-2 overflow-hidden rounded-lg bg-surface-sunken">
      {long && open ? (
        <ScrollArea aria-label="计划内容" edgeFade fadeFrom="sunken" viewportClassName="max-h-150">
          <div className="px-3 py-2">
            <LazyMarkdown>{markdown}</LazyMarkdown>
          </div>
        </ScrollArea>
      ) : (
        <div className={long ? "max-h-60 overflow-hidden px-3 py-2" : "px-3 py-2"}>
          <LazyMarkdown>{markdown}</LazyMarkdown>
        </div>
      )}
      {long ? (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((o) => !o)}
          className="press flex min-h-ctl-row w-full cursor-pointer items-center border-t border-border px-3 text-left text-xs text-secondary outline-none hover:bg-hover hover:text-text active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
        >
          {open ? "收起" : "显示全部"}
        </button>
      ) : null}
    </div>
  );
}

/** The card once answered: one line where it was (5.11), in the same words as the home page's cards. */
function Resolved({ interaction }: { interaction: InteractionView }) {
  return <AnsweredLine text={answeredLine(interaction)} />;
}
