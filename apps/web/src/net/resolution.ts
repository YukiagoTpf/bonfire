// How the user answered a card, in the protocol's words (docs/protocol.md
// §7.2). Pure; tests in mapping.test.ts.

import { create } from "@bufbuild/protobuf";

import type { Resolution } from "@/model/transport";
import { choicesOf, type QuestionAnswer } from "@/model/choices";
import { SCOPE_WORDS } from "@/model/permission";
import {
  AnswerSchema,
  AnswersSchema,
  DialogChoiceSchema,
  FormDecisionSchema,
  HandBackSchema,
  InteractionVia,
  PermissionDecisionSchema,
  PermissionScope,
  PlanDecisionSchema,
  PlanMode,
  ResolutionSchema,
  type Interaction,
  type Question,
  type Resolution as PResolution,
} from "@/protocol/bonfire/v1/types_pb";

const SCOPE = { once: PermissionScope.ONCE, session: PermissionScope.SESSION, always: PermissionScope.ALWAYS } as const;

/** A denial, narrowest first: this once, else close the card, else for good. */
const DENY_ORDER = ["deny_once", "cancel", "deny_always"];

/** The label the card shows for an option: its 「(Recommended)」 taken out (model/choices.ts). */
const shownLabel = (label: string) => choicesOf([{ label }])[0]?.label ?? label;

/**
 * One question's answer back from the words on the card: the options
 * picked (joined with 「、」, model/choices.ts) and anything else as text.
 * The card sends the parts themselves when it has them.
 */
function readAnswer(q: Question, words: string): QuestionAnswer {
  const shown = new Set(q.options.flatMap((o) => [o.label, shownLabel(o.label)]));
  const picked: string[] = [];
  const own: string[] = [];
  for (const part of words.split("、")) {
    const p = part.trim();
    if (!p) continue;
    if (shown.has(p)) picked.push(p);
    else own.push(p);
  }
  // A single choice takes one option; the rest of the words are the user's.
  if (!q.multiSelect && picked.length > 1) own.unshift(...picked.splice(1));
  return { picked, own: own.join("、") };
}

/** The option an answer names, by the label the card showed. */
function optionValue(q: Question, label: string): string {
  const o = q.options.find((x) => x.label === label || shownLabel(x.label) === label);
  return o ? o.value || o.label : label;
}

export function resolutionOf(ix: Interaction, r: Resolution): PResolution {
  switch (r.kind) {
    case "permission": {
      const p = ix.content.case === "permission" ? ix.content.value : undefined;
      const scope = r.allow ? (r.scope ?? "once") : undefined;
      if (r.allow && ix.via === InteractionVia.RUNTIME && !p?.options.length) throw new Error("这个 agent 没有提供允许的选项");
      // A runtime agent's own options: every answer names one, and never a wider one than asked (docs/protocol.md §7.2).
      let optionId = "";
      if (p && p.options.length > 0) {
        const option = r.allow ? p.options.find((o) => o.kind === `allow_${scope}`) : DENY_ORDER.map((kind) => p.options.find((o) => o.kind === kind)).find(Boolean);
        if (!option) throw new Error(r.allow ? `这个 agent 不能「${SCOPE_WORDS[scope ?? "once"].allow}」` : "这个 agent 不能在这里拒绝，去电脑上处理");
        optionId = option.id;
      }
      return create(ResolutionSchema, {
        decision: {
          case: "permission",
          value: create(PermissionDecisionSchema, {
            allow: r.allow,
            scope: scope ? SCOPE[scope] : PermissionScope.UNSPECIFIED,
            message: r.message ?? "",
            optionId,
          }),
        },
      });
    }
    case "answer": {
      const questions = ix.content.case === "question" ? ix.content.value.questions : [];
      const parts = r.answers ?? (questions.length > 1 ? r.text.split("；") : [r.text]).map((words, i) => (questions[i] ? readAnswer(questions[i], words) : { picked: [], own: words }));
      return create(ResolutionSchema, {
        decision: {
          case: "answers",
          value: create(AnswersSchema, {
            answers: questions.map((q, i) => {
              const a = parts[i] ?? { picked: [], own: "" };
              return create(AnswerSchema, { question: q.question, questionId: q.id, selected: a.picked.map((label) => optionValue(q, label)), text: a.own.trim() });
            }),
          }),
        },
      });
    }
    case "plan": {
      const edits = r.mode === "acceptEdits" || r.mode === "accept-edits";
      return create(ResolutionSchema, {
        decision: {
          case: "plan",
          // Always a mode: none read as auto on herdr Claude. Asking each step is the default (iOS PlanForm).
          value: create(PlanDecisionSchema, {
            approve: r.approve,
            action: r.approve ? "approve" : "revise",
            mode: r.approve ? (edits ? PlanMode.ACCEPT_EDITS : PlanMode.DEFAULT) : PlanMode.UNSPECIFIED,
            feedback: r.feedback ?? "",
          }),
        },
      });
    }
    case "dialog": {
      const rev = ix.content.case === "dialog" ? ix.content.value.rev : "";
      return create(ResolutionSchema, { decision: { case: "dialog", value: create(DialogChoiceSchema, { optionKey: r.key, rev }) } });
    }
    case "form":
      return create(ResolutionSchema, {
        decision: {
          case: "form",
          value: create(FormDecisionSchema, {
            action: r.action,
            contentJson: r.action === "accept" ? (r.contentJson ?? "{}") : "",
          }),
        },
      });
    case "handBack":
      if (ix.via === InteractionVia.RUNTIME) throw new Error("这个问题不能交给电脑处理");
      return create(ResolutionSchema, { decision: { case: "handBack", value: create(HandBackSchema) } });
  }
}
