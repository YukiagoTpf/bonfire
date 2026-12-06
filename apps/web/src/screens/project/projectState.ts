// Pure helpers for ProjectPage, ledger tabs, task sorting and Fire Keeper launch
// (docs/layout.md §12.7). Tested directly in projectState.test.ts.

import type { LauncherOption } from "@/model/transport";
import type { EnvView, LedgerNote, LedgerNoteKind, ProjectLocationView, TaskState, TaskView } from "@/model/types";
import { LEDGER_NOTE_KINDS, LEDGER_NOTE_KIND_WORD } from "@/model/words";

const pad = (n: number) => String(n).padStart(2, "0");

/**
 * Formats a project checkout location (docs/layout.md §12.7):
 * `my-mac · /home/me/project`, or with non-native env `my-mac · wsl:Ubuntu · /home/me/project`.
 */
export function formatLocation(loc: ProjectLocationView): string {
  const showEnv = loc.envId && loc.envId !== "native" && loc.envId !== "runtime";
  return showEnv ? `${loc.machineName} · ${loc.envId} · ${loc.dir}` : `${loc.machineName} · ${loc.dir}`;
}

/** 24h timestamp for ledger rows: today `HH:mm`, earlier `MM/DD HH:mm` (ui-guidelines 11.6). */
export function ledgerTime(at: number, now: number): string {
  const d = new Date(at);
  const n = new Date(now);
  const clock = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  if (d.getFullYear() === n.getFullYear() && d.getMonth() === n.getMonth() && d.getDate() === n.getDate()) return clock;
  return `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${clock}`;
}

/** Short git SHA (first 7 characters) for git ledger entries (docs/layout.md §12.7). */
export function shortCommit(ref: string): string {
  return ref.trim().slice(0, 7);
}

export interface NoteGroup {
  kind: LedgerNoteKind;
  label: string;
  notes: LedgerNote[];
}

/**
 * Groups notes by fixed kind order (决定 / 约定 / 待决 / 踩坑), omitting empty
 * groups (ui-guidelines 5.1). Within each group, unreviewed notes come first,
 * then newest updatedAt first; optional `steadyIds` holds row order during
 * interactive edits (ui-guidelines 7.10).
 */
export function groupNotes(notes: readonly LedgerNote[], steadyIds?: ReadonlyMap<string, number>): NoteGroup[] {
  const active = notes.filter((n) => !n.deleted);
  const out: NoteGroup[] = [];
  for (const kind of LEDGER_NOTE_KINDS) {
    const list = active.filter((n) => n.kind === kind);
    if (list.length === 0) continue;
    list.sort((a, b) => {
      if (steadyIds) {
        const ia = steadyIds.get(a.id);
        const ib = steadyIds.get(b.id);
        if (ia !== undefined && ib !== undefined) return ia - ib;
        if (ia !== undefined) return -1;
        if (ib !== undefined) return 1;
      }
      if (a.reviewed !== b.reviewed) return a.reviewed ? 1 : -1;
      return b.updatedAt - a.updatedAt || a.id.localeCompare(b.id);
    });
    out.push({ kind, label: LEDGER_NOTE_KIND_WORD[kind], notes: list });
  }
  return out;
}

const ACTIVE_TASK_RANK: Partial<Record<TaskState, number>> = {
  interrupted: 0,
  waiting: 1,
  review: 2,
  working: 3,
  planning: 4,
};

/**
 * Splits project tasks into active (interrupted -> waiting -> review -> working -> planning,
 * ties by updatedAt desc) and ended (done + failed, folded under 「已完成 N 个」).
 */
export function partitionTasks(tasks: readonly TaskView[]): { active: TaskView[]; ended: TaskView[] } {
  const active: TaskView[] = [];
  const ended: TaskView[] = [];
  for (const t of tasks) {
    if (t.state === "done" || t.state === "failed") ended.push(t);
    else active.push(t);
  }
  active.sort((a, b) => (ACTIVE_TASK_RANK[a.state] ?? 9) - (ACTIVE_TASK_RANK[b.state] ?? 9) || b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));
  ended.sort((a, b) => b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));
  return { active, ended };
}

/** One-line task acceptance summary: 「验收 2/3 · 2 份证据 · 1 份未看」 (docs/layout.md §12.7). */
export function taskAcceptanceSummary(task: TaskView): string {
  const parts: string[] = [];
  const criteria = task.acceptance.criteria;
  if (criteria.length > 0) {
    const met = criteria.filter((c) => c.met).length;
    parts.push(`验收 ${met}/${criteria.length}`);
  }
  const evidence = task.acceptance.evidence;
  if (evidence.length > 0) {
    parts.push(`${evidence.length} 份证据`);
    const unreviewed = evidence.filter((e) => !e.reviewed).length;
    if (unreviewed > 0) parts.push(`${unreviewed} 份未看`);
  }
  return parts.join(" · ");
}

export type NoteConflictResult = { kind: "updated"; server: LedgerNote } | { kind: "deleted" };

/** Classifies a SaveLedgerNote `conflict` after refetching latest notes (ui-guidelines 5.12). */
export function resolveNoteConflict(noteId: string, latestNotes: readonly LedgerNote[]): NoteConflictResult {
  const server = latestNotes.find((n) => n.id === noteId && !n.deleted);
  return server ? { kind: "updated", server } : { kind: "deleted" };
}

/** Online local runtime environments eligible to host Fire Keeper (excludes herdr and chained hubs). */
export function eligibleFireKeeperEnvs(envs: readonly EnvView[]): EnvView[] {
  return envs.filter((e) => e.online && e.hostKind === "runtime" && !e.chained);
}

/** Default Fire Keeper launcher: first Claude launcher, else the first configured launcher. */
export function pickDefaultLauncher(launchers: readonly LauncherOption[]): string {
  return launchers.find((l) => l.agent === "claude")?.name ?? launchers[0]?.name ?? "";
}

export function fireKeeperSwapLaunchers(launchers: readonly LauncherOption[], current: string | undefined, agent: string, sameEnv: boolean) {
  const eligible = launchers.filter((l) => !sameEnv || (current ? l.name !== current : l.agent !== agent));
  return [...eligible.filter((l) => l.agent !== agent), ...eligible.filter((l) => l.agent === agent)];
}
