import { agoFor, clock } from "@/model/format";
import { relativeToCwd, STEP_VERB } from "@/model/process";
import type { HubSnapshot, SessionView, ToolCall } from "@/model/types";
import type { ActivityItem, ActivityTone, StatusMarkState, TeamTreeCompletedItem, TeamTreeNode } from "@/ui/agent";
import { attentionToStatus, sessionsToTeamTree } from "@/ui/agent";

import { nameOf } from "../main/layoutH/names";
import { sessionState } from "../main/layoutI/model";

export interface WorkersSubbarSummary {
  label: string;
  mark: StatusMarkState;
  running: number;
  needs: number;
  errors: number;
  total: number;
}

/**
 * Summarize a Leader's Workers for the single phone/fold sub-bar (design-system 7.2):
 * e.g. 「2 个 Worker 在跑 · 1 个等你」.
 */
export function summarizeWorkersSubbar(hub: HubSnapshot, workers: readonly SessionView[]): WorkersSubbarSummary {
  let running = 0;
  let needs = 0;
  let errors = 0;

  for (const worker of workers) {
    const state = sessionState(hub, worker, true);
    if (state === "asks") needs += 1;
    else if (state === "error") errors += 1;
    else if (!worker.ended && state === "working") running += 1;
  }

  const parts: string[] = [];
  if (running > 0) parts.push(`${running} 个 Worker 工作中`);
  if (needs > 0) parts.push(parts.length > 0 ? `${needs} 个待处理` : `${needs} 个 Worker 待处理`);
  if (errors > 0) parts.push(parts.length > 0 ? `${errors} 个出错` : `${errors} 个 Worker 出错`);

  const label = parts.length > 0 ? parts.join(" · ") : `${workers.length} 个 Worker`;
  const mark: StatusMarkState =
    errors > 0 ? "error" : needs > 0 ? "needs" : running > 0 ? "working" : "idle";

  return { label, mark, running, needs, errors, total: workers.length };
}

/**
 * Build the Leader -> Worker hierarchy for `TeamTree` inside the phone Worker sheet (design-system 6, 7.2).
 * Active workers sit under their Leader; ended workers fold into `completed`.
 */
export function buildLeaderTeamTree(
  hub: HubSnapshot,
  leader: SessionView,
  workers: readonly SessionView[],
): { nodes: TeamTreeNode[]; completed: TeamTreeCompletedItem[] } {
  const activeWorkers = workers.filter((w) => !w.ended);
  const endedWorkers = workers.filter((w) => w.ended);
  const nodes = sessionsToTeamTree([leader, ...activeWorkers], hub.now);
  const completed: TeamTreeCompletedItem[] = endedWorkers.map((w) => ({
    id: w.id,
    title: nameOf(w),
    elapsed: w.updatedAt ? agoFor(Math.max(0, hub.now - w.updatedAt)) : undefined,
  }));
  return { nodes, completed };
}

interface RawActivity {
  at: number;
  item: ActivityItem;
}

const TOOL_ACTIVITY_ACTION: Record<ToolCall["kind"], string> = {
  read: "看了",
  edit: "改了",
  run: "跑了",
  search: "搜了",
  web: "查了",
  agent: "派了",
  tasks: "更新了",
  other: STEP_VERB.other,
};

function formatActivityTime(at: number, now: number): string {
  const delta = Math.max(0, now - at);
  if (delta < 60_000) return "刚刚";
  if (delta < 3_600_000) return agoFor(delta);
  return clock(at);
}

/**
 * Derive recent team activity items for `Activity` inside the phone Worker sheet (design-system 6, 7.2):
 * pulls recent tool calls, pending asks, errors, and live briefs from the Leader and its Workers, newest first.
 */
export function buildTeamActivity(
  hub: HubSnapshot,
  leader: SessionView,
  workers: readonly SessionView[],
  limit = 10,
): ActivityItem[] {
  const entries: RawActivity[] = [];
  const members = [leader, ...workers];

  for (const member of members) {
    const actor = member.id === leader.id ? "Leader" : nameOf(member);
    const detail = hub.details[member.id];
    let addedFromTurns = 0;

    if (detail) {
      for (let t = detail.turns.length - 1; t >= 0 && addedFromTurns < 3; t -= 1) {
        const turn = detail.turns[t]!;
        for (let b = turn.blocks.length - 1; b >= 0 && addedFromTurns < 3; b -= 1) {
          const block = turn.blocks[b]!;
          if (block.kind === "tools") {
            for (let c = block.calls.length - 1; c >= 0 && addedFromTurns < 3; c -= 1) {
              const call = block.calls[c]!;
              const at = call.endedAt ?? call.startedAt ?? turn.endedAt ?? turn.startedAt;
              const tone: ActivityTone = call.failed ? "error" : call.running ? "working" : "neutral";
              const target = call.summary ? relativeToCwd(call.summary, member.cwd) : undefined;
              const suffix = call.failed ? "· 失败" : call.running ? "· 工作中" : undefined;
              entries.push({
                at,
                item: {
                  id: `${member.id}:${call.id}`,
                  actor,
                  action: TOOL_ACTIVITY_ACTION[call.kind],
                  target,
                  mono: Boolean(target),
                  suffix,
                  tone,
                  time: formatActivityTime(at, hub.now),
                },
              });
              addedFromTurns += 1;
            }
          } else if (block.kind === "interaction" && block.interaction.state === "pending") {
            const at = member.updatedAt || turn.startedAt;
            const target =
              block.interaction.kind === "permission"
                ? relativeToCwd(block.interaction.summary, member.cwd)
                : block.interaction.kind === "question"
                  ? block.interaction.questions[0]?.question
                  : block.interaction.kind === "form"
                    ? block.interaction.title
                    : undefined;
            entries.push({
              at,
              item: {
                id: `${member.id}:${block.interaction.id}`,
                actor,
                action: block.interaction.kind === "permission" ? "请求批准" : "发来提问",
                target,
                mono: block.interaction.kind === "permission" && Boolean(target),
                tone: "needs",
                time: formatActivityTime(at, hub.now),
              },
            });
            addedFromTurns += 1;
          }
        }
      }
    }

    if (addedFromTurns === 0) {
      const state = sessionState(hub, member, true);
      const status = attentionToStatus(member.attention, { error: state === "error", ended: member.ended });
      const tone: ActivityTone =
        status === "error" ? "error" : status === "needs" ? "needs" : status === "working" ? "working" : "neutral";
      const summary = member.brief?.ask ?? member.brief?.now ?? member.brief?.outcome ?? member.activity;
      if (summary) {
        const at = member.updatedAt || member.turnStartedAt || member.startedAt;
        entries.push({
          at,
          item: {
            id: `${member.id}:summary`,
            actor,
            action: status === "needs" ? "待处理" : status === "error" ? "遇到出错" : status === "working" ? "工作中" : "最近进展",
            target: summary,
            tone,
            time: formatActivityTime(at, hub.now),
          },
        });
      }
    }
  }

  entries.sort((a, b) => b.at - a.at || a.item.id.localeCompare(b.item.id));
  return entries.slice(0, limit).map((e) => e.item);
}
