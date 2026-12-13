import { createContext, use, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { answerText, answerWords, answered, choicesOf, questionHasPreviews, type QuestionAnswer } from "@/model/choices";
import { answeredLine, failedLine, resolutionLine } from "@/model/answered";
import type { FormValues } from "@/model/formSchema";
import { useNames } from "@/model/names";
import { destructiveConfirm, SCOPE_WORDS, scopesOffered } from "@/model/permission";
import { relativeToCwd } from "@/model/process";
import { InteractionUnconfirmedError, MaybeDoneError, type Resolution } from "@/model/transport";
import type { InteractionView, PermissionScope } from "@/model/types";
import { permissionModeName, permissionToolWords } from "@/model/words";
import { ApprovalCard, ApprovalReceipt, StatusMark } from "@/ui/agent";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ChoiceList, type ChoiceListHandle } from "@/ui/ChoiceList";
import { CodeBlock } from "@/ui/CodeBlock";
import { enterAction } from "@/ui/enterToSend";
import { BackIcon, EditFileIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Input } from "@/ui/Input";
import { LineInput } from "@/ui/LineInput";
import { useAnnounce } from "@/ui/LiveRegion";
import { LazyMarkdown } from "@/ui/LazyMarkdown";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { Textarea } from "@/ui/Textarea";
import { Tooltip } from "@/ui/Tooltip";
import { useComposerComposition } from "@/ui/useComposerComposition";
import { copyIconProps, useCopy } from "@/ui/useCopy";

import { FormCard } from "./FormCard";
import { RunBox, useSessionCwd } from "./ToolCalls";

export interface InteractionHeader {
  title?: string;
  action?: ReactNode;
  leftAction?: ReactNode;
  trailing?: ReactNode;
}

export interface InteractionPreviewDefaults {
  /** Expand the narrow 「看预览」 disclosure on mount (review scenes / tests). */
  defaultPreviewOpen?: boolean;
  /** Show the question NOT_CONFIRMED banner on mount (review scenes / tests). */
  initialUnconfirmedError?: boolean;
  /** Pre-pick option labels on step 0 (review scenes / tests). */
  defaultPicked?: readonly string[];
}

export interface InteractionDraftStore {
  getQuestion: (id: string) => { step: number; answers: QuestionAnswer[] } | undefined;
  setQuestion: (id: string, draft: { step: number; answers: QuestionAnswer[] }) => void;
  getPermission: (id: string) => { scope?: PermissionScope; explaining?: boolean; why?: string } | undefined;
  setPermission: (id: string, draft: { scope?: PermissionScope; explaining?: boolean; why?: string }) => void;
  getPlan: (id: string) => { rejecting?: boolean; feedback?: string } | undefined;
  setPlan: (id: string, draft: { rejecting?: boolean; feedback?: string }) => void;
  getForm?: (id: string) => FormValues | undefined;
  setForm?: (id: string, draft: FormValues) => void;
  clear: (id: string) => void;
}

const InteractionDraftContext = createContext<InteractionDraftStore | null>(null);

export function useInteractionDraftStore(): InteractionDraftStore | null {
  return use(InteractionDraftContext);
}

/** Optional draft store so reused cards inside DecisionSheet retain per-card drafts across paging (design-system 7.3). */
export function InteractionDraftProvider({ store, children }: { store: InteractionDraftStore; children: ReactNode }) {
  return <InteractionDraftContext value={store}>{children}</InteractionDraftContext>;
}

const InteractionPreviewContext = createContext<InteractionPreviewDefaults | null>(null);

export function InteractionPreviewProvider({
  children,
  ...defaults
}: InteractionPreviewDefaults & { children: ReactNode }) {
  return <InteractionPreviewContext value={defaults}>{children}</InteractionPreviewContext>;
}

type CardError = { kind: "unconfirmed"; message: string } | { kind: "other"; message: string };

/**
 * Cards the agent puts in front of the user: a permission, a question, a
 * plan, an extension's dialog. Every answer is a light button (ui-guidelines
 * 1.6). An answer that went through turns the card into one line where it
 * was; one that failed leaves the card as it was and says why right under
 * it (5.11), or inside at the top with 「看终端」 on question NOT_CONFIRMED
 * (8.17); nothing is resent by itself (5.7).
 */
export function InteractionCard({
  interaction,
  header,
  onRespond,
  onOpenTerminal,
}: {
  interaction: InteractionView;
  /** Optional header override/actions when pinned above the composer (single card, single cue). */
  header?: InteractionHeader;
  /** Resolves when the hub took it; rejects with the reason to show. */
  onRespond: (resolution: Resolution) => Promise<void>;
  /** Opens the session's terminal when available (used on question NOT_CONFIRMED failures, 1.11, 8.17). */
  onOpenTerminal?: () => void;
}) {
  const previewDefaults = use(InteractionPreviewContext);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<CardError | null>(() =>
    interaction.kind === "question" && previewDefaults?.initialUnconfirmedError
      ? { kind: "unconfirmed", message: "没答上，去终端看看" }
      : null,
  );
  const announce = useAnnounce();
  const runRespond = async (key: string, resolution: Resolution): Promise<void> => {
    setBusy(key);
    setError(null);
    try {
      await onRespond(resolution);
      announce(resolutionLine(interaction, resolution));
    } catch (e) {
      if (interaction.kind === "question" && e instanceof InteractionUnconfirmedError) {
        setError({ kind: "unconfirmed", message: e.message });
      } else {
        setError({
          kind: "other",
          message: e instanceof MaybeDoneError ? e.message : failedLine(resolution, e instanceof Error ? e.message : String(e)),
        });
      }
      throw e;
    } finally {
      setBusy(null);
    }
  };
  const act = (key: string, resolution: Resolution) => () => runRespond(key, resolution).catch(() => undefined);

  if (interaction.state !== "pending") return <Resolved interaction={interaction} />;
  const topError =
    interaction.kind === "question" && error?.kind === "unconfirmed" ? (
      <Notice
        tone="error"
        action={
          onOpenTerminal ? (
            <Button size="sm" variant="ghost" onClick={onOpenTerminal}>
              看终端
            </Button>
          ) : undefined
        }
        onDismiss={() => setError(null)}
      >
        {error.message}
      </Notice>
    ) : null;

  return (
    <div key={interaction.id} data-pending-card={interaction.kind} className="motion-card-needs flex scroll-my-24 flex-col gap-2">
      <PendingCard key={interaction.id} interaction={interaction} header={header} busy={busy} act={act} runRespond={runRespond} topError={topError} />
      {error && error.kind === "other" ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {error.message}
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
  runRespond,
  topError,
}: {
  interaction: InteractionView;
  header?: InteractionHeader;
  busy: string | null;
  act: (key: string, resolution: Resolution) => () => Promise<void>;
  runRespond: (key: string, resolution: Resolution) => Promise<void>;
  topError?: ReactNode;
}) {
  switch (interaction.kind) {
    case "permission":
      return <PermissionCard interaction={interaction} header={header} busy={busy} act={act} runRespond={runRespond} />;
    case "question":
      return (
        <QuestionCard
          interaction={interaction}
          header={header}
          busy={busy !== null}
          busyKey={busy}
          topError={topError}
          onAnswer={(text, answers) => act("answer", { kind: "answer", text, answers })()}
          onHandBack={interaction.canHandBack ? act("handBack", { kind: "handBack" }) : undefined}
        />
      );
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
          {interaction.canHandBack ? <HandBackRow busy={busy} onHandBack={act("handBack", { kind: "handBack" })} /> : null}
        </Card>
      );
    case "form":
      return <FormCard key={interaction.id} interaction={interaction} header={header} busy={busy} act={act} />;
  }
}

/** Quiet bottom action on non-runtime cards: hand this interaction back to the computer (iOS InteractionPanel parity). */
export function HandBackRow({
  busy,
  onHandBack,
  spaced = true,
}: {
  busy: string | null;
  onHandBack: () => void | Promise<void>;
  spaced?: boolean;
}) {
  return (
    <div className={spaced ? "mt-3 flex items-center border-t-hairline border-border pt-2" : "flex items-center border-t-hairline border-border pt-2"}>
      <Button
        size="sm"
        variant="ghost"
        busy={busy === "handBack"}
        disabled={busy !== null && busy !== "handBack"}
        onClick={onHandBack}
      >
        交给电脑处理
      </Button>
    </div>
  );
}

/** Single red ring waiting cue with screen-reader label; neutral card header. */
function CardHeader({ title, header, isPlan = false }: { title: string; header?: InteractionHeader; isPlan?: boolean }) {
  const names = useNames();
  return (
    <div className="flex items-center gap-2">
      <StatusMark state="needs" />
      {!isPlan && !header?.title ? <span className="sr-only">{names.waiting}</span> : null}
      <h3 tabIndex={-1} data-card-heading="" className="min-w-0 flex-1 truncate text-base font-medium text-text outline-none">{header?.title ?? title}</h3>
      {header?.action}
      {header?.trailing}
    </div>
  );
}

function PermissionFileRow({ path, label }: { path: string; label: string }) {
  const { state, copy } = useCopy();
  const cwd = useSessionCwd();
  const shown = relativeToCwd(path, cwd);

  return (
    <div className="flex min-h-ctl-md items-center gap-2 rounded-md border border-border bg-surface-sunken px-3 py-1.5">
      <span className="flex size-4 shrink-0 items-center justify-center">
        <EditFileIcon aria-hidden className="size-3.5 text-tertiary" />
      </span>
      <Tooltip label={path}>
        <span className="min-w-0 flex-1 font-mono text-xs break-all text-text select-text">{shown}</span>
      </Tooltip>
      <IconButton
        {...copyIconProps(state, `复制${label}`)}
        size="sm"
        shape="round"
        variant="ghost"
        insetFocus
        onClick={() => void copy(path)}
      />
    </div>
  );
}

/**
 * A permission (design-system 6, ui-guidelines 6.4): delegates rendering and
 * button order (拒绝 left, 允许 right; destructive two-step) to `ApprovalCard`,
 * while preserving drafts, tool-specific command/file views, unselected wider
 * scopes, and 「拒绝并说明…」.
 */
function PermissionCard({
  interaction,
  header,
  busy,
  act,
  runRespond,
}: {
  interaction: Extract<InteractionView, { kind: "permission" }>;
  header?: InteractionHeader;
  busy: string | null;
  act: (key: string, resolution: Resolution) => () => Promise<void>;
  runRespond: (key: string, resolution: Resolution) => Promise<void>;
}) {
  const draftStore = use(InteractionDraftContext);
  const savedDraft = draftStore?.getPermission(interaction.id);
  const offered = scopesOffered(interaction);
  const [selectedScope, setSelectedScope] = useState<PermissionScope | undefined>(() => savedDraft?.scope);
  const hasSubject = Boolean(interaction.summary.trim());
  // Only a concrete operation offered once can start with a selected scope (6.4).
  const defaultScope = hasSubject ? offered.find((option) => option.scope === "once")?.scope : undefined;
  const scope = offered.find((option) => option.scope === selectedScope)?.scope ?? defaultScope;
  const words = permissionToolWords(interaction.tool);
  const [explaining, setExplaining] = useState(() => Boolean(savedDraft?.explaining));
  const [why, setWhy] = useState(() => savedDraft?.why ?? "");
  useEffect(() => {
    draftStore?.setPermission(interaction.id, { scope: selectedScope, explaining, why });
  }, [draftStore, explaining, interaction.id, selectedScope, why]);

  const deny = act("deny", { kind: "permission", allow: false });
  const commandNode = hasSubject ? (
    interaction.tool === "shell" ? (
      <RunBox command={interaction.summary} lines={6} label={words.codeLabel} />
    ) : interaction.tool === "edit" ? (
      <PermissionFileRow path={interaction.summary} label={words.codeLabel} />
    ) : (
      <CodeBlock code={interaction.summary} lines={6} label={words.codeLabel} />
    )
  ) : null;

  const denySlot = interaction.rejectWithMessage ? (
    <Menu
      trigger={
        <Button size="sm" variant="secondary" busy={busy === "deny"} disabled={busy !== null && busy !== "deny"}>
          拒绝
        </Button>
      }
    >
      <MenuItem onSelect={() => void deny()}>拒绝</MenuItem>
      <MenuItem onSelect={() => setExplaining(true)}>拒绝并说明…</MenuItem>
    </Menu>
  ) : undefined;

  const footerOverride = explaining ? (
    <div className="flex flex-col gap-2">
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
  ) : undefined;

  if (interaction.destructive) {
    const destructiveScope = offered.find((option) => option.scope === "once")?.scope;
    return (
      <ApprovalCard
        variant="destructive"
        bare
        holdMs={0}
        externalBusy={busy}
        suppressError
        title={header?.title ?? words.title}
        subtitle={interaction.reason}
        command={interaction.summary}
        commandNode={commandNode}
        reason={interaction.destructiveReason}
        confirmPrompt={destructiveConfirm(hasSubject ? interaction : { ...interaction, summary: interaction.tool })}
        headerAction={header?.action}
        leftAction={header?.leftAction}
        headerTrailing={header?.trailing}
        denySlot={denySlot}
        footerOverride={footerOverride}
        onDeny={() => runRespond("deny", { kind: "permission", allow: false })}
        onAllow={
          destructiveScope
            ? () => runRespond("allow", { kind: "permission", allow: true, scope: destructiveScope })
            : undefined
        }
        onHandBack={interaction.canHandBack ? () => runRespond("handBack", { kind: "handBack" }) : undefined}
      />
    );
  }

  return (
    <ApprovalCard
      variant="permission"
      bare
      holdMs={0}
      externalBusy={busy}
      suppressError
      title={header?.title ?? words.title}
      subtitle={interaction.reason}
      command={interaction.summary}
      commandNode={commandNode}
      scopes={offered.map((o) => ({
        id: o.scope,
        label: SCOPE_WORDS[o.scope].pill,
        allowText: SCOPE_WORDS[o.scope].allow,
        detail: o.detail,
        warning: o.warning,
      }))}
      selectedScope={scope}
      allowUnselectedScope={!defaultScope}
      onScopeChange={(next) => setSelectedScope(next as PermissionScope | undefined)}
      headerAction={header?.action}
      leftAction={header?.leftAction}
      headerTrailing={header?.trailing}
      denySlot={denySlot}
      footerOverride={footerOverride}
      onDeny={() => runRespond("deny", { kind: "permission", allow: false })}
      onAllow={(pickedScope) =>
        runRespond("allow", { kind: "permission", allow: true, scope: pickedScope as PermissionScope })
      }
      onHandBack={interaction.canHandBack ? () => runRespond("handBack", { kind: "handBack" }) : undefined}
    />
  );
}

/** Optional note field attached to a preview question's picked option (ui-guidelines 3.6, 8.17). */
function PreviewNoteInput({
  value,
  onChange,
  canSubmit,
  busy,
  onSubmit,
}: {
  value: string;
  onChange: (text: string) => void;
  canSubmit: boolean;
  busy: boolean;
  onSubmit: () => void;
}) {
  const composition = useComposerComposition(value);
  return (
    <div className="min-w-0 flex-1">
      <Input
        size="sm"
        type="text"
        value={value}
        placeholder="加备注…"
        aria-label="给所选选项加备注"
        {...composition.handlers}
        onChange={(event) => {
          composition.markEdit(event.currentTarget.value);
          onChange(event.currentTarget.value);
        }}
        onKeyDown={(event) => {
          const action = enterAction(composition.keyDown(event), false);
          if (action) {
            event.preventDefault();
            if (canSubmit && !busy) onSubmit();
          }
        }}
      />
    </div>
  );
}

function QuestionCard({
  interaction,
  header,
  busy,
  busyKey,
  topError,
  onAnswer,
  onHandBack,
}: {
  interaction: Extract<InteractionView, { kind: "question" }>;
  header?: InteractionHeader;
  busy: boolean;
  busyKey: string | null;
  topError?: ReactNode;
  onAnswer: (text: string, answers: QuestionAnswer[]) => Promise<void>;
  onHandBack?: () => void | Promise<void>;
}) {
  const names = useNames();
  const previewDefaults = use(InteractionPreviewContext);
  const draftStore = use(InteractionDraftContext);
  const savedDraft = draftStore?.getQuestion(interaction.id);
  const questions = interaction.questions.map((q) => ({ ...q, choices: choicesOf(q.options) }));
  const count = questions.length;
  const [step, setStep] = useState(() => (savedDraft && savedDraft.step <= count ? savedDraft.step : 0));
  const [answers, setAnswers] = useState<QuestionAnswer[]>(() =>
    savedDraft && savedDraft.answers.length === count
      ? savedDraft.answers
      : questions.map((_, index) => ({
          picked: index === 0 && previewDefaults?.defaultPicked ? [...previewDefaults.defaultPicked] : [],
          own: "",
        })),
  );
  useEffect(() => {
    draftStore?.setQuestion(interaction.id, { step, answers });
  }, [answers, draftStore, interaction.id, step]);
  const card = useRef<HTMLDivElement>(null);
  const topErrorRef = useRef<HTMLDivElement>(null);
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

  useEffect(() => {
    if (topError) topErrorRef.current?.scrollIntoView?.({ block: "nearest" });
  }, [topError]);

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
  const hasPreviews = Boolean(q && questionHasPreviews(q.choices));
  const stepAnswered = answered(current, hasPreviews);
  const allAnswered = answers.every((a, i) => answered(a, questionHasPreviews(questions[i]?.choices ?? [])));

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target instanceof HTMLInputElement || event.target instanceof HTMLTextAreaElement) return;
    if (event.target instanceof Element && event.target.closest("[data-option-preview]")) return;
    if (!onlyOne && event.key === "ArrowLeft" && step > 0) {
      event.preventDefault();
      go(step - 1);
    } else if (!onlyOne && event.key === "ArrowRight" && step < count && stepAnswered) {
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
        {topError ? (
          <div ref={topErrorRef} data-card-top-error="">
            {topError}
          </div>
        ) : null}
        {hasCustomHeader ? (
          <div className="flex items-center gap-2">
            <StatusMark state="needs" />
            <span className="sr-only">{names.waiting}</span>
            <span className="min-w-0 flex-1 truncate text-base font-medium text-text">{header?.title}</span>
            {header?.action}
            {header?.trailing}
          </div>
        ) : null}
        {!onlyOne ? (
          <div className="flex min-h-ctl-sm items-center gap-2 text-xs text-secondary">
            {!hasCustomHeader ? <StatusMark state="needs" /> : null}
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
                  <StatusMark state="needs" />
                  <span className="sr-only">{names.waiting}</span>
                </>
              ) : null}
              <h3 tabIndex={-1} data-card-heading="" className="min-w-0 flex-1 text-base font-medium text-text outline-none">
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
              defaultPreviewOpen={previewDefaults?.defaultPreviewOpen}
              options={q.choices.map((c) => ({
                value: c.label,
                label: c.label,
                detail: c.detail,
                recommended: c.recommended,
                preview: c.preview,
              }))}
              value={current.picked}
              onChange={(picked) => set(step, q.multiSelect || hasPreviews ? { picked } : { picked, own: "" })}
              onPick={
                hasPreviews
                  ? undefined
                  : (value) => {
                      const next = answers.map((a, i) => (i === step ? { picked: [value], own: "" } : a));
                      setAnswers(next);
                      if (onlyOne) void submit(next);
                      else go(step + 1);
                    }
              }
              own={
                hasPreviews
                  ? undefined
                  : {
                      text: current.own,
                      onText: (own) => set(step, q.multiSelect ? { own } : { own, picked: [] }),
                      onSubmit: () => {
                        if (onlyOne && !q.multiSelect) void submit();
                        else if (!onlyOne) go(step + 1);
                      },
                    }
              }
            />
            {hasPreviews ? (
              <div className="flex flex-wrap items-center gap-2">
                <PreviewNoteInput
                  value={current.own}
                  onChange={(own) => set(step, { own })}
                  canSubmit={stepAnswered}
                  busy={onlyOne ? busy : false}
                  onSubmit={() => {
                    if (onlyOne) void submit();
                    else go(step + 1);
                  }}
                />
                {onlyOne ? (
                  <Button size="sm" disabled={!stepAnswered} busy={busy} onClick={() => submit()}>
                    {q.multiSelect ? "提交回答" : "就选这个"}
                  </Button>
                ) : (
                  <Button size="sm" disabled={!stepAnswered} onClick={() => go(step + 1)}>
                    继续
                  </Button>
                )}
              </div>
            ) : q.multiSelect || current.own.trim() ? (
              <div className="flex justify-end gap-2">
                {onlyOne ? (
                  <Button size="sm" disabled={!stepAnswered} busy={busy} onClick={() => submit()}>
                    提交回答
                  </Button>
                ) : (
                  <Button size="sm" disabled={!stepAnswered} onClick={() => go(step + 1)}>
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
              <Button ref={submitButton} size="sm" disabled={!allAnswered} busy={busy} onClick={() => submit()}>
                提交回答
              </Button>
            </div>
          </>
        )}
        {onHandBack ? <HandBackRow spaced={false} busy={busyKey} onHandBack={onHandBack} /> : null}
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
  const draftStore = use(InteractionDraftContext);
  const savedDraft = draftStore?.getPlan(interaction.id);
  const { acceptEditsMode } = interaction;
  const [rejecting, setRejecting] = useState(() => Boolean(savedDraft?.rejecting));
  const [feedback, setFeedback] = useState(() => savedDraft?.feedback ?? "");
  useEffect(() => {
    draftStore?.setPlan(interaction.id, { rejecting, feedback });
  }, [draftStore, feedback, interaction.id, rejecting]);
  return (
    <Card padding="sm">
      <CardHeader title={names.pending.plan} header={header} isPlan />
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
          <Button size="sm" variant="secondary" onClick={() => setRejecting(true)}>
            打回
          </Button>
          <Button size="sm" variant="outline" busy={busy === "approve-each"} onClick={act("approve-each", { kind: "plan", approve: true, mode: "default" })}>
            批准，逐个确认
          </Button>
          {/* How it goes on, in the agent's own words (11.2); never left for the agent to pick (iOS PlanForm). */}
          {acceptEditsMode ? (
            <Button size="sm" variant="outline" busy={busy === "approve-edits"} onClick={act("approve-edits", { kind: "plan", approve: true, mode: acceptEditsMode })}>
              {`批准，${permissionModeName(acceptEditsMode)}`}
            </Button>
          ) : null}
        </div>
      )}
      {!rejecting && interaction.canHandBack ? <HandBackRow busy={busy} onHandBack={act("handBack", { kind: "handBack" })} /> : null}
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

/** The card once answered: one line where it was (5.11), using the shared `ApprovalReceipt`. */
function Resolved({ interaction }: { interaction: InteractionView }) {
  return <ApprovalReceipt size="xs" text={answeredLine(interaction)} />;
}
