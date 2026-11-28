// How the user answered a card, in the protocol's words (docs/protocol.md
// §7.2). Pure; tests in mapping.test.ts.

import { create } from "@bufbuild/protobuf";

import type { Resolution } from "@/model/transport";
import { choicesOf, type QuestionAnswer } from "@/model/choices";
import {
  AnswerSchema,
  AnswersSchema,
  DialogChoiceSchema,
  PermissionDecisionSchema,
  PermissionScope,
  PlanDecisionSchema,
  ResolutionSchema,
  type Interaction,
  type Question,
  type Resolution as PResolution,
} from "@/protocol/bonfire/v1/types_pb";

const SCOPE = { once: PermissionScope.ONCE, session: PermissionScope.SESSION, always: PermissionScope.ALWAYS } as const;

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
      // A runtime agent's own options: the one that means this (docs/protocol.md §7.2).
      const want = r.allow ? `allow_${scope}` : "deny_once";
      const option = p?.options.find((o) => o.kind === want) ?? (r.allow ? undefined : p?.options.find((o) => o.kind.startsWith("deny") || o.kind.startsWith("reject")));
      return create(ResolutionSchema, {
        decision: {
          case: "permission",
          value: create(PermissionDecisionSchema, {
            allow: r.allow,
            scope: scope ? SCOPE[scope] : PermissionScope.UNSPECIFIED,
            message: r.message ?? "",
            optionId: option?.id ?? "",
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
    case "plan":
      return create(ResolutionSchema, {
        decision: {
          case: "plan",
          value: create(PlanDecisionSchema, { approve: r.approve, action: r.approve ? "approve" : "revise", feedback: r.feedback ?? "" }),
        },
      });
    case "dialog": {
      const rev = ix.content.case === "dialog" ? ix.content.value.rev : "";
      return create(ResolutionSchema, { decision: { case: "dialog", value: create(DialogChoiceSchema, { optionKey: r.key, rev }) } });
    }
  }
}
