// Pure Firelink plugin-approval mapping (docs/protocol.md §11.14, docs/layout.md §12.8, ui-guidelines 6.7).

import type { HubPluginToolApprovalView, Role, SessionView } from "@/model/types";
import type { HubPluginToolApproval as PHubPluginToolApproval } from "@/protocol/bonfire/v1/hub_plugins_pb";

import { sessionKey } from "./fleet";
import { pluginRoleLabel } from "./pluginData";

export function mapHubPluginToolApproval(pb: PHubPluginToolApproval): HubPluginToolApprovalView {
  const call = pb.call;
  return {
    id: pb.id,
    pluginId: call?.pluginId ?? "",
    command: call?.command ?? "",
    args: call ? [...call.args] : [],
    sessionKey: sessionKey(call?.session),
    expiresAtMs: Number(pb.expiresAtMs),
    pending: pb.pending,
  };
}

/** Pending add/update by id; a finish event ({id} without pending) removes the card. */
export function applyHubPluginToolApproval(
  current: readonly HubPluginToolApprovalView[],
  incoming: HubPluginToolApprovalView,
): HubPluginToolApprovalView[] {
  if (!incoming.id) return [...current];
  if (!incoming.pending) return current.filter((item) => item.id !== incoming.id);
  const rest = current.filter((item) => item.id !== incoming.id);
  return [...rest, incoming];
}

/** Full-page replace from HubPluginApprovals; drops empty ids and duplicates. */
export function replaceHubPluginApprovals(incoming: readonly HubPluginToolApprovalView[]): HubPluginToolApprovalView[] {
  const seen = new Set<string>();
  const out: HubPluginToolApprovalView[] = [];
  for (const item of incoming) {
    if (!item.id || !item.pending || seen.has(item.id)) continue;
    seen.add(item.id);
    out.push(item);
  }
  return out;
}

export function removeHubPluginApproval(current: readonly HubPluginToolApprovalView[], id: string): HubPluginToolApprovalView[] {
  return current.filter((item) => item.id !== id);
}

/** Live pending calls: still pending and not past expires_at_ms. */
export function liveHubPluginApprovals(
  items: readonly HubPluginToolApprovalView[] | undefined,
  nowMs: number,
): HubPluginToolApprovalView[] {
  if (!items) return [];
  return items.filter((item) => item.pending && (item.expiresAtMs <= 0 || nowMs < item.expiresAtMs));
}

/**
 * Pretty-print tool args as JSON. Each arg is parsed as JSON when it is valid
 * JSON; otherwise kept as a string. Never truncated.
 */
export function prettyPluginArgs(args: readonly string[]): string {
  const parsed = args.map((raw) => {
    try {
      return JSON.parse(raw) as unknown;
    } catch {
      return raw;
    }
  });
  return JSON.stringify(parsed, null, 2);
}

/** Notice on Fire Keeper / Agents. Notice itself draws the › chevron. */
export function hubPluginApprovalNoticeText(approvals: readonly HubPluginToolApprovalView[]): string | null {
  if (approvals.length === 0) return null;
  if (approvals.length === 1) {
    const name = approvals[0]?.pluginId.trim() || "插件";
    return `Firelink 插件 ${name} 要你批准 1 个操作`;
  }
  return `Firelink 插件要你批准 ${approvals.length} 个操作`;
}

const ROLE_TO_PLUGIN: Record<Role, string> = {
  super: "fire_keeper",
  keeper: "keeper",
  leader: "leader",
  worker: "worker",
  solo: "solo",
};

export function hubPluginCallContext(
  approval: HubPluginToolApprovalView,
  sessions: readonly SessionView[],
): { sessionTitle: string; roleLabel: string } {
  const session = sessions.find((s) => s.id === approval.sessionKey);
  if (session) {
    return {
      sessionTitle: session.title || approval.sessionKey,
      roleLabel: pluginRoleLabel(ROLE_TO_PLUGIN[session.role] ?? session.role),
    };
  }
  return { sessionTitle: approval.sessionKey, roleLabel: "" };
}
