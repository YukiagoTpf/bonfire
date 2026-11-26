// What a card says once it is answered, one way everywhere (ui-guidelines
// 5.11, 6.4): the home page's cards, a Leader's brief and the session page
// all take their words from here. Pure; tests in answered.test.ts.

import type { Resolution } from "./transport";
import type { InteractionView, PermissionScope } from "./types";

/**
 * Allowed, with the scope in the same words as its button (11.8): 允许这一次,
 * 这个会话里都允许, 以后都允许.
 */
const ALLOWED: Record<PermissionScope, string> = {
  once: "已允许这一次",
  session: "已在这个会话里都允许",
  always: "已设为以后都允许",
};

/** The card's one line once answered: 「已允许这一次：npm test」「已拒绝：npm test（先跑单测）」「已回答：自建 S3」. */
export function answeredLine(interaction: InteractionView): string {
  switch (interaction.kind) {
    case "permission": {
      if (interaction.state === "denied") return `已拒绝：${interaction.summary}${interaction.message ? `（${interaction.message}）` : ""}`;
      const scope = interaction.scope ?? "once";
      const what = scope === "always" && interaction.alwaysNote ? interaction.alwaysNote : interaction.summary;
      return `${ALLOWED[scope]}：${what}`;
    }
    case "question":
      return `已回答：${interaction.answer ?? ""}`;
    case "plan":
      return interaction.state === "rejected" ? "已打回计划" : "已批准计划";
    case "dialog":
      return `已选：${interaction.chosen ?? ""}`;
  }
}

/** The card as it will be once `resolution` goes through (what the Firelink will send back). */
export function resolved(interaction: InteractionView, resolution: Resolution): InteractionView {
  if (interaction.kind === "permission" && resolution.kind === "permission") {
    return resolution.allow
      ? { ...interaction, state: "allowed", scope: resolution.scope ?? "once", message: undefined }
      : { ...interaction, state: "denied", scope: undefined, message: resolution.message };
  }
  if (interaction.kind === "question" && resolution.kind === "answer") return { ...interaction, state: "answered", answer: resolution.text };
  if (interaction.kind === "plan" && resolution.kind === "plan") return { ...interaction, state: resolution.approve ? "approved" : "rejected" };
  if (interaction.kind === "dialog" && resolution.kind === "dialog") {
    return { ...interaction, state: "chosen", chosen: interaction.options.find((o) => o.key === resolution.key)?.label ?? resolution.key };
  }
  return interaction;
}

/** The line a card will say once `resolution` goes through: read out at once, shown on the home card. */
export function resolutionLine(interaction: InteractionView, resolution: Resolution): string {
  return answeredLine(resolved(interaction, resolution));
}

/** What to say under a card when its answer did not go through: what failed, then why (5.4). */
export function failedLine(resolution: Resolution, reason: string): string {
  const what =
    resolution.kind === "permission"
      ? resolution.allow
        ? "没允许成"
        : "没拒绝成"
      : resolution.kind === "answer"
        ? "没回答成"
        : resolution.kind === "plan"
          ? resolution.approve
            ? "没批准成"
            : "没打回成"
          : "没选成";
  return `${what}：${reason}`;
}
