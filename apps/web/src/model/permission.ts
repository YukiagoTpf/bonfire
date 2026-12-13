// A permission card's scopes (ui-guidelines 6.4): allowing more than once
// takes a deliberate extra step, and a destructive action is never allowed
// for good. Pure; tests in permission.test.ts.

import type { InteractionView, PermissionScope } from "./types";

type Permission = Extract<InteractionView, { kind: "permission" }>;

/** The scope's words on the pill and the allow button; once answered see model/answered.ts. */
export const SCOPE_WORDS: Record<PermissionScope, { pill: string; allow: string }> = {
  once: { pill: "只这一次", allow: "允许这一次" },
  session: { pill: "这个会话里", allow: "这个会话里都允许" },
  always: { pill: "以后都允许", allow: "以后都允许" },
};

export interface ScopeChoice {
  scope: PermissionScope;
  /** What it lets through, in the agent's words when it has them. */
  detail?: string;
  /** Lets more through than this one action: in the warning colour. */
  warning: boolean;
}

/**
 * The scopes the card offers, narrowest first: only those it has (a
 * runtime agent may not allow just this once). A destructive action is
 * allowed once at most: a session rule would let the next one through
 * without a card (the daemon refuses wider ones too).
 */
export function scopesOffered(permission: Permission): ScopeChoice[] {
  const order: PermissionScope[] = ["once", "session", "always"];
  return order
    .filter((scope) => permission.scopes.includes(scope))
    .filter((scope) => !(scope !== "once" && permission.destructive))
    .map((scope) => ({
      scope,
      detail: scope === "always" ? permission.alwaysNote : scope === "session" ? "这个会话里同样的操作不再问" : undefined,
      warning: scope === "always",
    }));
}

/** Allowing what cannot be undone takes a yes first (ui-guidelines 6.1, 6.4; iOS PermissionForm). */
export function allowNeedsConfirm(permission: Permission): boolean {
  return Boolean(permission.destructive);
}

/** What a destructive permission's card says, with the daemon's reason when it gives one (design-system 6, layout 13.5). */
export function destructiveLine(reason?: string): string {
  const trimmed = reason?.trim();
  return trimmed ? `改不回来：${trimmed}` : "改不回来";
}

/**
 * The confirm before allowing it: the daemon's reason names the command
 * that counts (「rm -rf out」会递归或强制删除文件), which may not be the
 * summary's first line.
 */
export function destructiveConfirm(permission: Permission): string {
  return permission.destructiveReason ? `${permission.destructiveReason}，做了就改不回来。` : `「${permission.summary}」做了就改不回来。`;
}
