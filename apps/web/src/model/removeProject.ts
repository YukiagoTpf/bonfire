import type { HubView } from "./types";

/**
 * Shown when a RemoveProject request timed out or was still in flight on disconnect.
 * Contains no retry prompt ("再点一次") and uses direct phrasing so `failureText`
 * renders it verbatim.
 */
export const REMOVE_PROJECT_MAYBE = "可能已经移除了，看看项目列表";

/** Confirmation dialog title for removing a project. */
export function removeProjectConfirmTitle(name: string): string {
  return `移除项目「${name}」？`;
}

/** Confirmation dialog description matching docs/ui-guidelines.md and protocol §5.9. */
export const REMOVE_PROJECT_CONFIRM_BODY =
  "只从列表里拿掉，文件夹不动。会话会归到上一级项目或「其他会话」；任务和账本保留，再添加这个文件夹就会回来。";

/**
 * Owner-only action hidden when the hub does not advertise both `ledger` and
 * `remove_project` capabilities (or on older hubs / guest viewers).
 */
export function canRemoveProject(hub: HubView): boolean {
  return Boolean(hub.caps.ledger && hub.caps.removeProject && hub.role === "owner");
}

/**
 * Translates Firelink Hub error codes from `RemoveProject` into concise reason copy
 * consumed by `failureText("没移除成", e)`.
 */
export function mapRemoveProjectHubError(code: string, message?: string): string {
  switch (code) {
    case "not_found":
      return "找不到这个项目，可能已经移除了";
    case "permission_denied":
    case "forbidden":
      return "只有主人能移除";
    case "disconnected":
      return "连不上 Firelink，再试一次";
    case "unsupported":
      return "当前 Firelink 还不支持移除项目";
    case "invalid_argument":
    case "invalid":
      return message?.trim() || "参数不对";
    case "unavailable":
    case "internal":
      return message?.trim() || "Firelink 出错了";
    default:
      return message?.trim() || "Firelink 出错了";
  }
}
