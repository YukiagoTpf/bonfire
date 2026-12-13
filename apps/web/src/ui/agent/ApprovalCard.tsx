/**
 * Agent approval, destructive permission, question and error cards (design-system 6).
 *
 * Question option rows and ring-dot pager adapted from beautifului
 * (https://github.com/TurboKach/ai-native-react-components,
 * components/approval-card.tsx; MIT License, Copyright (c) 2026 Turbo).
 * 900 ms resolution confirmation hold before collapsing to a 1-line receipt
 * adapted from affectui (https://github.com/flohoeller/affectui,
 * components/decision-inbox-clean.tsx; MIT License,
 * Copyright (c) 2026 Florian Höller (adfects)).
 */
import { useEffect, useRef, useState, type ReactNode } from "react";

import { destructiveLine, SCOPE_WORDS, scopesOffered } from "@/model/permission";
import type { InteractionView, PermissionScope } from "@/model/types";
import { permissionToolWords } from "@/model/words";

import { Button } from "../Button";
import { Card, Tray } from "../Card";
import { cn } from "../cn";
import { AlertIcon } from "../icons";
import { MenuChoices } from "../Menu";
import { Notice } from "../Notice";
import { Pill } from "../Pill";
import { StatusMark } from "./StatusMark";

/** Default confirmation hold before collapsing an approved/denied card into its 1-line receipt. */
export const APPROVAL_HOLD_MS = 900;

export interface ApprovalScopeOption {
  id: PermissionScope | string;
  label: string;
  allowText: string;
  detail?: string;
  warning?: boolean;
}

export interface ApprovalQuestionOption {
  id: string;
  label: string;
  recommended?: boolean;
}

export interface ApprovalQuestion {
  id?: string;
  title: string;
  options: readonly ApprovalQuestionOption[];
  allowFreeText?: boolean;
}

export interface ApprovalQuestionAnswer {
  optionId: string | null;
  freeText: string;
}

interface ApprovalCommonProps {
  /** Controlled settled state; renders `<ApprovalReceipt>` directly when true. */
  resolved?: boolean;
  /** Receipt text shown once resolved. */
  receipt?: string;
  /** Hold duration (ms) showing the locked 「已允许」/「已拒绝」 button before receipt. Default 900 ms. */
  holdMs?: number;
  /** Omit the outer Tray wrapper when already inside a Tray or sheet container. */
  bare?: boolean;
  /** Optional action control in the header (e.g. 「看对话」). */
  headerAction?: ReactNode;
  /** Optional left-side action in the footer row (e.g. 「看对话」 on Worker approval cards, layout 13.5). */
  leftAction?: ReactNode;
  /** Optional trailing header slot (e.g. `1 / N` pager in a decision dock). */
  headerTrailing?: ReactNode;
  /** Optional external busy action key when submission lifecycle is managed by a parent wrapper. */
  externalBusy?: string | null;
  /** Suppress the card's internal error banner when a parent wrapper displays failures itself. */
  suppressError?: boolean;
  /** Optional non-runtime escape hatch at the bottom of the card: hand this interaction back to the computer (iOS parity). */
  onHandBack?: () => void | Promise<void>;
}

export type ApprovalCardProps = ApprovalCommonProps &
  (
    | {
        variant: "permission";
        title: string;
        subtitle?: string;
        /** Exact command or target shown verbatim in a monospace block (never replaced by a prose summary). */
        command?: string;
        /** Optional custom command display (e.g. RunBox, PermissionFileRow, or null when no subject). */
        commandNode?: ReactNode;
        scopes?: readonly ApprovalScopeOption[];
        /** Controlled selected scope (e.g. persisted in InteractionDraftContext). */
        selectedScope?: string;
        onScopeChange?: (scopeId: string | undefined) => void;
        /** When true and no scope is selected yet, show 「选择允许范围」 and omit the allow button until picked (6.4). */
        allowUnselectedScope?: boolean;
        /** Optional custom deny control (e.g. Menu with 「拒绝」 and 「拒绝并说明…」). */
        denySlot?: ReactNode;
        /** Optional replacement for the footer action row (e.g. inline reject-reason LineInput). */
        footerOverride?: ReactNode;
        onAllow?: (scopeId: string) => void | Promise<void>;
        onDeny?: () => void | Promise<void>;
      }
    | {
        variant: "destructive";
        title: string;
        subtitle?: string;
        /** Exact irreversible command shown verbatim. */
        command?: string;
        /** Optional custom command display (e.g. RunBox, PermissionFileRow, or null when no subject). */
        commandNode?: ReactNode;
        reason?: string;
        /** Optional confirmation prompt shown on step 2 of destructive two-step confirmation. */
        confirmPrompt?: string;
        /** Optional custom deny control (e.g. Menu with 「拒绝」 and 「拒绝并说明…」). */
        denySlot?: ReactNode;
        /** Optional replacement for the footer action row (e.g. inline reject-reason LineInput). */
        footerOverride?: ReactNode;
        onAllow?: () => void | Promise<void>;
        onDeny?: () => void | Promise<void>;
      }
    | {
        variant: "question";
        subtitle?: string;
        questions: readonly ApprovalQuestion[];
        onAnswer?: (answers: readonly ApprovalQuestionAnswer[], summary: string) => void | Promise<void>;
        onSkip?: () => void | Promise<void>;
      }
    | {
        variant: "error";
        title: string;
        subtitle?: string;
        command?: string;
        outputPreview?: string;
        inspectLabel?: string;
        retryLabel?: string;
        onInspect?: () => void;
        onRetry?: () => void | Promise<void>;
      }
  );

const DEFAULT_SCOPES: readonly ApprovalScopeOption[] = [
  { id: "once", label: "只这一次", allowText: "允许这一次" },
  { id: "session", label: "这个会话里都允许", allowText: "这个会话里都允许" },
  { id: "always", label: "以后都允许", allowText: "以后都允许", warning: true },
];

/** Map a pending permission `InteractionView` into `ApprovalCardProps`. */
export function permissionInteractionToApprovalProps(
  interaction: Extract<InteractionView, { kind: "permission" }>,
  callbacks: {
    onAllow: (scope: PermissionScope) => void | Promise<void>;
    onDeny: () => void | Promise<void>;
    onHandBack?: () => void | Promise<void>;
  },
  opts?: { bare?: boolean; holdMs?: number; headerTrailing?: ReactNode },
): ApprovalCardProps {
  const words = permissionToolWords(interaction.tool);
  const offered = scopesOffered(interaction);
  const onHandBack = interaction.canHandBack ? callbacks.onHandBack : undefined;
  if (interaction.destructive) {
    return {
      variant: "destructive",
      title: words.title,
      subtitle: interaction.reason,
      command: interaction.summary,
      reason: interaction.destructiveReason,
      bare: opts?.bare,
      holdMs: opts?.holdMs,
      headerTrailing: opts?.headerTrailing,
      onAllow: () => callbacks.onAllow("once"),
      onDeny: callbacks.onDeny,
      onHandBack,
    };
  }
  return {
    variant: "permission",
    title: words.title,
    subtitle: interaction.reason,
    command: interaction.summary,
    scopes: offered.map((o) => ({
      id: o.scope,
      label: SCOPE_WORDS[o.scope].pill,
      allowText: SCOPE_WORDS[o.scope].allow,
      detail: o.detail,
      warning: o.warning,
    })),
    bare: opts?.bare,
    holdMs: opts?.holdMs,
    headerTrailing: opts?.headerTrailing,
    onAllow: (scopeId) => callbacks.onAllow(scopeId as PermissionScope),
    onDeny: callbacks.onDeny,
    onHandBack,
  };
}

/**
 * Single-line settled receipt after an approval, question, or error action resolves
 * (ui-guidelines 5.11, design-system 6): check + text line, no bordered box, and
 * no pop animation on remount (`fresh` animates only when resolved in this view).
 */
export function ApprovalReceipt({
  text,
  time,
  size = "sm",
  fresh = false,
}: {
  text: string;
  /** Optional clock time shown after 「·」, e.g. 「14:32」 (layout 13.5, multiplatform). */
  time?: string;
  size?: "xs" | "sm";
  /** True only when transitioning live from an open card in this mount. */
  fresh?: boolean;
}) {
  return (
    <p
      data-approval-receipt=""
      className={cn(
        "flex min-w-0 items-center gap-1.5 text-secondary",
        size === "xs" ? "text-xs" : "text-sm",
        fresh && "motion-appear",
      )}
    >
      <StatusMark state="done" pop={fresh} />
      <span className="min-w-0 flex-1 truncate">
        {text}
        {time ? <span className="text-tertiary tabular-nums">{` · ${time}`}</span> : null}
      </span>
    </p>
  );
}

/** Shared monospace command display block for permission, destructive, and error cards. */
export function ApprovalCommand({ command }: { command: string }) {
  return (
    <pre className="m-0 overflow-x-auto rounded-md border-hairline border-border bg-surface-sunken px-3 py-2 font-mono text-xs leading-5 break-all whitespace-pre-wrap text-text select-text">
      <span aria-hidden className="text-tertiary select-none">
        ${" "}
      </span>
      {command}
    </pre>
  );
}

/**
 * Shared destructive warning line (design-system 4.2, 6; layout 13.5):
 * one warning-coloured line「改不回来：<reason>」with no explanation sentence,
 * matching iOS `PermissionForm` and the desktop mockup.
 */
export function ApprovalDestructiveWarning({ reason, denyOnly = false }: { reason?: string; denyOnly?: boolean }) {
  const line = destructiveLine(reason);
  return (
    <div className="flex items-start gap-1.5 text-sm text-warning">
      <AlertIcon aria-hidden className="mt-0.5 size-3.5 shrink-0 text-warning" />
      <span>{denyOnly ? `${line} · 这里只能拒绝` : line}</span>
    </div>
  );
}

function allowedScopeReceipt(scope: ApprovalScopeOption, cmdLabel: string): string {
  const prefix =
    scope.id === "once"
      ? "已允许这一次"
      : scope.id === "session"
        ? "已在这个会话里都允许"
        : scope.id === "always"
          ? "已设为以后都允许"
          : `已${scope.allowText}`;
  const what = scope.id === "always" && scope.detail ? scope.detail : cmdLabel;
  return what ? `${prefix}：${what}` : prefix;
}

type ResolvePhase =
  | { kind: "open" }
  | { kind: "busy"; action: string }
  | { kind: "holding"; action: string; doneWord: string; receipt: string }
  | { kind: "settled"; receipt: string };

function useApprovalResolution(holdMs: number, resolved: boolean, suppressError: boolean) {
  const [phase, setPhase] = useState<ResolvePhase>({ kind: "open" });
  const [error, setError] = useState<string | null>(null);
  const timerRef = useRef<number | undefined>(undefined);

  useEffect(() => {
    if (resolved && timerRef.current !== undefined) {
      window.clearTimeout(timerRef.current);
      timerRef.current = undefined;
    }
  }, [resolved]);

  useEffect(
    () => () => {
      if (timerRef.current !== undefined) window.clearTimeout(timerRef.current);
    },
    [],
  );

  const run = async (
    action: string,
    doneWord: string,
    receipt: string,
    fn?: () => void | Promise<void>,
  ) => {
    if (phase.kind !== "open") return;
    setError(null);
    setPhase({ kind: "busy", action });
    try {
      await fn?.();
      if (holdMs <= 0) {
        setPhase({ kind: "settled", receipt });
        return;
      }
      setPhase({ kind: "holding", action, doneWord, receipt });
      timerRef.current = window.setTimeout(() => {
        timerRef.current = undefined;
        setPhase({ kind: "settled", receipt });
      }, holdMs);
    } catch (e) {
      setPhase({ kind: "open" });
      if (!suppressError) setError(e instanceof Error ? e.message : String(e));
    }
  };

  return { phase, error, clearError: () => setError(null), run };
}

/**
 * Approval, destructive, question, and error cards (design-system 6):
 * - All buttons inside the card zone are light (never solid ink primary).
 * - Destructive actions never allow in one click and never offer wider scopes.
 * - Resolving locks the button into 「已允许」/「已拒绝」/「已重试」, holds for
 *   900 ms (`holdMs`), then settles into a single-line `<ApprovalReceipt>`.
 */
export function ApprovalCard(props: ApprovalCardProps) {
  const holdMs = props.holdMs ?? APPROVAL_HOLD_MS;
  const [startedResolved] = useState(() => Boolean(props.resolved));
  const { phase, error, clearError, run } = useApprovalResolution(holdMs, Boolean(props.resolved), Boolean(props.suppressError));

  // Permission scope selection
  const permScopes =
    props.variant === "permission"
      ? props.scopes !== undefined
        ? props.scopes
        : DEFAULT_SCOPES
      : DEFAULT_SCOPES;
  const isControlledScope = props.variant === "permission" && props.onScopeChange !== undefined;
  const allowUnselected = props.variant === "permission" && Boolean(props.allowUnselectedScope);
  const [uncontrolledScopeId, setUncontrolledScopeId] = useState<string | undefined>(() =>
    allowUnselected ? undefined : permScopes[0]?.id,
  );
  const effectiveScopeId = isControlledScope ? props.selectedScope : uncontrolledScopeId;
  const currentScope =
    permScopes.find((s) => s.id === effectiveScopeId) ?? (allowUnselected ? undefined : permScopes[0]);
  const selectScope = (next: string | undefined) => {
    if (isControlledScope) props.onScopeChange?.(next);
    else setUncontrolledScopeId(next);
  };

  // Destructive two-step confirm state (Esc cancels step 2 before composer interrupt or panel close, layout 13.9).
  const [confirmingDestructive, setConfirmingDestructive] = useState(false);
  useEffect(() => {
    if (!confirmingDestructive) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing || e.defaultPrevented) return;
      if (document.querySelector('[role="dialog"], [role="alertdialog"], dialog[open], [role="menu"], [data-popover-popup]')) return;
      e.preventDefault();
      e.stopPropagation();
      setConfirmingDestructive(false);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [confirmingDestructive]);

  // Question stepper state
  const questions = props.variant === "question" ? props.questions : [];
  const [step, setStep] = useState(0);
  const [answers, setAnswers] = useState<ApprovalQuestionAnswer[]>(() =>
    questions.map(() => ({ optionId: null, freeText: "" })),
  );

  if (props.resolved) {
    const fallbackReceipt =
      phase.kind === "holding" || phase.kind === "settled" ? phase.receipt : "已处理";
    return <ApprovalReceipt text={props.receipt ?? fallbackReceipt} fresh={!startedResolved} />;
  }

  if (phase.kind === "settled") {
    return <ApprovalReceipt text={phase.receipt} fresh />;
  }

  const externalBusy = props.externalBusy ?? null;
  const locked = phase.kind !== "open" || externalBusy !== null;
  const activeAction = phase.kind !== "open" ? phase.action : externalBusy;
  const busyFor = (key: string) =>
    (phase.kind === "busy" && phase.action === key) || externalBusy === key;
  const doneFor = (key: string) =>
    phase.kind === "holding" && phase.action === key ? phase.doneWord : undefined;

  const wrap = (inner: ReactNode) => {
    const card = (
      <Card padding="sm">
        <div className="flex flex-col gap-3">
          {inner}
          {error ? (
            <Notice tone="error" onDismiss={clearError}>
              {error}
            </Notice>
          ) : null}
        </div>
      </Card>
    );
    return (
      <div data-approval-card={props.variant} className="min-w-0">
        {props.bare ? card : <Tray>{card}</Tray>}
      </div>
    );
  };

  if (props.variant === "error") {
    const retryLabel = props.retryLabel ?? "让 Leader 重试";
    const retryReceipt = `已${retryLabel}：${props.command ?? props.title}`;
    return wrap(
      <>
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2">
            <StatusMark state="error" />
            <span className="sr-only">出错</span>
            <div className="min-w-0">
              <h3 tabIndex={-1} data-card-heading="" className="truncate text-base font-medium text-text outline-none">{props.title}</h3>
              {props.subtitle ? (
                <p className="mt-0.5 text-xs text-secondary">{props.subtitle}</p>
              ) : null}
            </div>
          </div>
          {props.headerTrailing}
        </div>
        {props.command ? <ApprovalCommand command={props.command} /> : null}
        {props.outputPreview ? (
          <pre className="m-0 max-h-28 overflow-y-auto rounded-md px-3 py-2 font-mono text-xs leading-4.5 break-words whitespace-pre-wrap text-secondary select-text surface-error-log">
            {props.outputPreview}
          </pre>
        ) : null}
        <div className="flex flex-wrap items-center justify-end gap-2">
          {props.onInspect ? (
            <Button size="sm" variant="outline" disabled={locked} onClick={props.onInspect}>
              {props.inspectLabel ?? "看报错"}
            </Button>
          ) : null}
          {props.onRetry ? (
            <Button
              size="sm"
              variant="outline"
              busy={busyFor("retry")}
              done={doneFor("retry")}
              disabled={locked && activeAction !== "retry"}
              onClick={() => void run("retry", "已重试", retryReceipt, props.onRetry)}
            >
              {retryLabel}
            </Button>
          ) : null}
        </div>
      </>,
    );
  }

  if (props.variant === "question") {
    const q = questions[step];
    const current = answers[step] ?? { optionId: null, freeText: "" };
    const isLast = step >= questions.length - 1;
    const canNext = Boolean(current.optionId || current.freeText.trim());

    const updateAnswer = (next: ApprovalQuestionAnswer) => {
      setAnswers((prev) => prev.map((item, idx) => (idx === step ? next : item)));
    };

    const submitAll = () => {
      const summaryParts = answers
        .map((ans, idx) => {
          if (ans.freeText.trim()) return ans.freeText.trim();
          const opt = questions[idx]?.options.find((o) => o.id === ans.optionId);
          return opt?.label ?? "";
        })
        .filter(Boolean);
      const summary = summaryParts.length > 0 ? `已回答：${summaryParts.join(" / ")}` : "已提交回答";
      void run("submit", "已回答", summary, () => props.onAnswer?.(answers, summary));
    };

    return wrap(
      <>
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0">
            <h3 tabIndex={-1} data-card-heading="" className="text-base font-medium text-text outline-none">{q?.title ?? "提问"}</h3>
            <p className="mt-0.5 text-xs text-secondary tabular-nums">
              {questions.length > 1
                ? `第 ${step + 1} / ${questions.length} 题`
                : props.subtitle ?? "请回复"}
            </p>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {props.headerTrailing}
            <StatusMark state="needs" />
          </div>
        </div>
        {q ? (
          <div role="radiogroup" aria-label={q.title} className="flex flex-col gap-1">
            {q.options.map((opt) => {
              const picked = current.optionId === opt.id;
              return (
                <label
                  key={opt.id}
                  className={cn(
                    "relative flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm text-text transition-colors duration-instant ease-out focus-within:ring-2 focus-within:ring-inset focus-within:ring-focus/45",
                    picked ? "bg-selected" : "hover:bg-hover active:bg-selected",
                    locked && "cursor-default",
                  )}
                >
                  <input
                    type="radio"
                    name={`approval-q-${step}`}
                    value={opt.id}
                    checked={picked}
                    disabled={locked}
                    onChange={() => updateAnswer({ optionId: opt.id, freeText: "" })}
                    className="sr-only"
                  />
                  <span
                    aria-hidden
                    className={cn(
                      "inline-grid size-4 shrink-0 place-items-center rounded-full border-hairline transition-colors duration-fast",
                      picked ? "border-ink bg-ink" : "border-border-strong bg-transparent",
                    )}
                  >
                    <span
                      className={cn(
                        "size-1.5 rounded-full bg-on-ink transition-transform duration-base ease-snappy",
                        picked ? "scale-100" : "scale-0",
                      )}
                    />
                  </span>
                  <span className="min-w-0 flex-1">{opt.label}</span>
                  {opt.recommended ? (
                    <span className="shrink-0 text-xs text-tertiary">推荐</span>
                  ) : null}
                </label>
              );
            })}
            {q.allowFreeText !== false ? (
              <div className="flex min-h-ctl-md items-center gap-2 rounded-md border-hairline border-border bg-surface-sunken px-2 py-1">
                <span
                  aria-hidden
                  className={cn(
                    "inline-grid size-4 shrink-0 place-items-center rounded-full border-hairline",
                    current.freeText.trim() ? "border-ink bg-ink" : "border-border",
                  )}
                >
                  <span
                    className={cn(
                      "size-1.5 rounded-full bg-on-ink transition-transform duration-base ease-snappy",
                      current.freeText.trim() ? "scale-100" : "scale-0",
                    )}
                  />
                </span>
                <input
                  type="text"
                  aria-label="自己写"
                  disabled={locked}
                  value={current.freeText}
                  placeholder="自己写…"
                  onChange={(e) =>
                    updateAnswer({
                      optionId: e.currentTarget.value.trim() ? null : current.optionId,
                      freeText: e.currentTarget.value,
                    })
                  }
                  className="min-w-0 flex-1 bg-transparent text-sm text-text outline-none placeholder:text-placeholder"
                />
              </div>
            ) : null}
          </div>
        ) : null}
        <div className="flex items-center justify-between gap-2 border-t-hairline border-border pt-2">
          <div aria-hidden className="inline-flex items-center gap-1.5">
            {questions.map((item, idx) => (
              <span
                key={item.id ?? item.title}
                className={cn(
                  "rounded-full transition-all duration-base ease-out",
                  idx === step
                    ? "size-2 border-2 border-ink"
                    : idx < step
                      ? "size-1.5 bg-tertiary"
                      : "size-1.5 border border-tertiary",
                )}
              />
            ))}
          </div>
          <div className="flex items-center gap-1.5">
            <Button
              size="sm"
              variant="ghost"
              disabled={locked}
              onClick={() => {
                if (!isLast) setStep((s) => s + 1);
                else void run("skip", "已跳过", "已跳过本次提问", props.onSkip);
              }}
            >
              跳过
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={!canNext || (locked && activeAction !== "submit")}
              busy={busyFor("submit")}
              done={doneFor("submit")}
              onClick={() => {
                if (!isLast) setStep((s) => s + 1);
                else submitAll();
              }}
            >
              {isLast ? "提交回答" : "继续"}
            </Button>
          </div>
        </div>
        {props.onHandBack ? (
          <div className="flex items-center border-t-hairline border-border pt-2">
            <Button
              size="sm"
              variant="ghost"
              busy={busyFor("handBack")}
              done={doneFor("handBack")}
              disabled={locked && !busyFor("handBack")}
              onClick={() => void run("handBack", "已交回", "已交给电脑处理", props.onHandBack)}
            >
              交给电脑处理
            </Button>
          </div>
        ) : null}
      </>,
    );
  }

  if (props.variant === "destructive") {
    const commandBlock =
      props.commandNode !== undefined
        ? props.commandNode
        : props.command
          ? <ApprovalCommand command={props.command} />
          : null;
    const cmdLabel = props.command ?? props.title;
    return wrap(
      <>
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2">
            <StatusMark state="needs" />
            <span className="sr-only">待批准</span>
            <h3 tabIndex={-1} data-card-heading="" className="min-w-0 flex-1 truncate text-base font-medium text-text outline-none">{props.title}</h3>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {props.headerAction}
            {props.headerTrailing}
          </div>
        </div>
        {commandBlock}
        {props.subtitle ? <p className="text-sm text-secondary">{props.subtitle}</p> : null}
        <ApprovalDestructiveWarning reason={props.reason} denyOnly={!props.onAllow} />
        {props.footerOverride ? (
          props.footerOverride
        ) : (
          <div className="flex flex-wrap items-center justify-between gap-2">
            {confirmingDestructive ? (
              <>
                <span className="min-w-0 flex-1 text-xs font-medium text-danger">
                  {props.confirmPrompt ?? "确认执行不可逆操作？"}
                </span>
                <div className="flex shrink-0 items-center gap-1.5">
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={locked}
                    onClick={() => setConfirmingDestructive(false)}
                  >
                    取消
                  </Button>
                  <Button
                    size="sm"
                    variant="danger"
                    busy={busyFor("allow")}
                    done={doneFor("allow")}
                    disabled={locked && !busyFor("allow")}
                    onClick={() =>
                      void run(
                        "allow",
                        "已允许",
                        `已允许这一次：${cmdLabel}`,
                        props.onAllow,
                      )
                    }
                  >
                    确认允许这一次
                  </Button>
                </div>
              </>
            ) : (
              <>
                {props.leftAction ? (
                  <div className="flex shrink-0 items-center gap-1.5">{props.leftAction}</div>
                ) : null}
                <div className="ml-auto flex items-center gap-1.5">
                  {props.denySlot ?? (
                    <Button
                      size="sm"
                      variant="secondary"
                      busy={busyFor("deny")}
                      done={doneFor("deny")}
                      disabled={locked && !busyFor("deny")}
                      onClick={() =>
                        void run("deny", "已拒绝", cmdLabel ? `已拒绝：${cmdLabel}` : "已拒绝", props.onDeny)
                      }
                    >
                      拒绝
                    </Button>
                  )}
                  {props.onAllow ? (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={locked}
                      onClick={() => setConfirmingDestructive(true)}
                    >
                      核对并允许…
                    </Button>
                  ) : null}
                </div>
              </>
            )}
          </div>
        )}
        {!props.footerOverride && !confirmingDestructive && props.onHandBack ? (
          <div className="flex items-center border-t-hairline border-border pt-2">
            <Button
              size="sm"
              variant="ghost"
              busy={busyFor("handBack")}
              done={doneFor("handBack")}
              disabled={locked && !busyFor("handBack")}
              onClick={() => void run("handBack", "已交回", "已交给电脑处理", props.onHandBack)}
            >
              交给电脑处理
            </Button>
          </div>
        ) : null}
      </>,
    );
  }

  // variant === "permission"
  const commandBlock =
    props.commandNode !== undefined
      ? props.commandNode
      : props.command
        ? <ApprovalCommand command={props.command} />
        : null;
  const cmdLabel = props.command ?? props.title;
  const showScopePill = permScopes.length > 0 && (permScopes.length > 1 || !currentScope);
  return wrap(
    <>
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <StatusMark state="needs" />
          <span className="sr-only">待批准</span>
          <h3 tabIndex={-1} data-card-heading="" className="min-w-0 flex-1 truncate text-base font-medium text-text outline-none">{props.title}</h3>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {props.headerAction}
          {props.headerTrailing}
        </div>
      </div>
      {commandBlock}
      {props.subtitle ? <p className="text-sm text-secondary">{props.subtitle}</p> : null}
      {props.footerOverride ? (
        props.footerOverride
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5">
            {props.leftAction}
            {showScopePill ? (
              <Pill
                label="范围"
                tone={currentScope?.warning ? "warning" : "default"}
                disabled={locked}
                menu={
                  <MenuChoices
                    label="允许的范围"
                    value={currentScope?.id ?? ""}
                    options={permScopes.map((s) => ({
                      value: s.id,
                      label: s.allowText,
                      detail: s.detail,
                      warning: s.warning,
                    }))}
                    onChange={(next) => selectScope(next || undefined)}
                  />
                }
              >
                {currentScope ? `范围：${currentScope.label}` : "选择允许范围"}
              </Pill>
            ) : null}
          </div>
          <div className="flex items-center gap-1.5">
            {props.denySlot ?? (
              <Button
                size="sm"
                variant="secondary"
                busy={busyFor("deny")}
                done={doneFor("deny")}
                disabled={locked && !busyFor("deny")}
                onClick={() =>
                  void run("deny", "已拒绝", cmdLabel ? `已拒绝：${cmdLabel}` : "已拒绝", props.onDeny)
                }
              >
                拒绝
              </Button>
            )}
            {currentScope ? (
              <Button
                size="sm"
                variant="outline"
                busy={busyFor("allow")}
                done={doneFor("allow")}
                disabled={locked && !busyFor("allow")}
                onClick={() =>
                  void run(
                    "allow",
                    "已允许",
                    allowedScopeReceipt(currentScope, cmdLabel),
                    () => props.onAllow?.(currentScope.id),
                  )
                }
              >
                {currentScope.allowText}
              </Button>
            ) : null}
          </div>
        </div>
      )}
      {!props.footerOverride && props.onHandBack ? (
        <div className="flex items-center border-t-hairline border-border pt-2">
          <Button
            size="sm"
            variant="ghost"
            busy={busyFor("handBack")}
            done={doneFor("handBack")}
            disabled={locked && !busyFor("handBack")}
            onClick={() => void run("handBack", "已交回", "已交给电脑处理", props.onHandBack)}
          >
            交给电脑处理
          </Button>
        </div>
      ) : null}
    </>,
  );
}
