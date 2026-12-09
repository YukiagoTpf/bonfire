import { formatHomePath } from "./addProject";
import type { WorktreeResultView } from "./transport";
import type { HubSnapshot, SessionView, SessionWorktreeView } from "./types";

/** Question line shown in 「需要你」 rows (layouts H and I) for ended sessions with worktree ASK. */
export const WORKTREE_ASK_QUESTION = "worktree 留着还是删？";

/** Card heading shown on the ended session when worktree.state is ASK. */
export const WORKTREE_ASK_TITLE = "worktree 留着还是删掉？";

/** Whether the ended session is asking the owner what to do with its worktree. */
export function hasWorktreeAsk(hub: Pick<HubSnapshot, "hub">, session: SessionView | undefined): boolean {
  return Boolean(
    hub.hub.caps.userLeaders
      && hub.hub.role === "owner"
      && session?.ended
      && session.attention !== "archived"
      && session.worktree?.state === "ask",
  );
}

/** Whether the session's ⋯ menu should offer 「删掉 worktree」 (state KEPT after ending). */
export function canDeleteKeptWorktree(hub: Pick<HubSnapshot, "hub">, session: SessionView | undefined): boolean {
  return Boolean(
    hub.hub.caps.userLeaders
      && hub.hub.role === "owner"
      && session?.ended
      && session.worktree?.state === "kept",
  );
}

/** Short display path for a session worktree (`.bonfire/worktrees/<name>` when present). */
export function worktreeShortPath(worktree: Pick<SessionWorktreeView, "dir" | "repoRoot">): string {
  const normalized = worktree.dir.replace(/\\/gu, "/");
  const relIdx = normalized.indexOf(".bonfire/worktrees/");
  if (relIdx >= 0) return normalized.slice(relIdx);
  if (worktree.repoRoot) {
    const root = worktree.repoRoot.replace(/\\/gu, "/").replace(/\/+$/u, "");
    if (root && normalized.startsWith(`${root}/`)) {
      return normalized.slice(root.length + 1);
    }
  }
  return formatHomePath(worktree.dir, "/home/me");
}

/**
 * Exact loss description for the force-delete confirm dialog when DELETE comes
 * back `done = false` (docs/protocol.md §5.12).
 */
export function worktreeLossDescription(
  result: Pick<WorktreeResultView, "uncommittedFiles" | "unmergedCommits">,
  base?: string,
): string {
  const parts: string[] = [];
  if (result.uncommittedFiles > 0) {
    parts.push(`有 ${result.uncommittedFiles} 个文件没提交`);
  }
  if (result.unmergedCommits > 0) {
    const target = base?.trim() || "基础分支";
    parts.push(`${parts.length === 0 ? "有 " : ""}${result.unmergedCommits} 个提交没合进 ${target}`);
  }
  if (parts.length === 0) {
    return "删掉这个 worktree 和它的改动后无法恢复。";
  }
  return `${parts.join("、")}，删掉就没了`;
}

/** Quiet one-line result after a worktree delete succeeds. */
export function worktreeDeletedNotice(result: Pick<WorktreeResultView, "branchKept">): string {
  return result.branchKept ? "已删掉 worktree，分支留着" : "已删掉 worktree";
}
