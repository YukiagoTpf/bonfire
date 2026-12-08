// A question's options as the screens show them (ui-polish U4): the
// recommended one first, marked 「推荐」. Pure; tests in choices.test.ts.
//
// For now the recommended option is read from its label, where agents
// write it ("… (Recommended)"), and the mark is taken out of the label so
// it is never shown twice. This is a stopgap: once the protocol carries a
// field for it, set `recommended` from that field and delete MARK and the
// label parsing below.

export interface Choice {
  label: string;
  detail?: string;
  preview?: string;
  recommended: boolean;
}

/** The agent's own mark at the end of a label; goes when the protocol has the field (see above). */
const MARK = /\s*[(（]\s*(?:recommended|推荐)\s*[)）]\s*$/iu;

export function choicesOf(options: ReadonlyArray<{ label: string; description?: string; recommended?: boolean; preview?: string }>): Choice[] {
  const choices = options.map((o) => ({
    label: o.label.replace(MARK, ""),
    detail: o.description,
    ...(o.preview ? { preview: o.preview } : {}),
    recommended: Boolean(o.recommended) || MARK.test(o.label),
  }));
  // Stable: the recommended first, the rest in the agent's order.
  return [...choices.filter((c) => c.recommended), ...choices.filter((c) => !c.recommended)];
}

/** One question's answer: the options picked, and what the user wrote. */
export interface QuestionAnswer {
  picked: string[];
  own: string;
}

export function questionHasPreviews(options: ReadonlyArray<{ preview?: string }>): boolean {
  return options.some((o) => Boolean(o.preview));
}

export function answered(a: QuestionAnswer | undefined, requiresPick = false): boolean {
  if (!a) return false;
  return requiresPick ? a.picked.length > 0 : Boolean(a.picked.length > 0 || a.own.trim());
}

/** 「GitHub Actions cache」, several joined with 「、」. */
export function answerWords(a: QuestionAnswer | undefined): string {
  if (!a) return "";
  return [...a.picked, ...(a.own.trim() ? [a.own.trim()] : [])].join("、");
}

/** The whole card's answer, one question after another, joined with 「；」. */
export function answerText(answers: ReadonlyArray<QuestionAnswer | undefined>): string {
  return answers.map(answerWords).join("；");
}
