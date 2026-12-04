import { MaybeDoneError } from "./transport";
import type { EnvView, FolderEntryView, HubSnapshot, ProjectView } from "./types";

export const ADD_PROJECT_MAYBE = "可能已经加上了，看看项目列表";

/** An environment supports browsing and adding folders when online and advertising `"folders"`. */
export function canAddProjectEnv(env: EnvView): boolean {
  return env.online && env.caps.includes("folders");
}

/** Online environments eligible for 「添加项目」 (excludes plugin/offline envs without `"folders"`). */
export function eligibleAddProjectEnvs(envs: readonly EnvView[]): EnvView[] {
  return envs.filter(canAddProjectEnv);
}

/** Whether the hub, role, connection state, and online envs permit showing 「添加项目」 (v2 spec). */
export function canAddProject(hub: HubSnapshot["hub"], envs: readonly EnvView[]): boolean {
  return Boolean(hub.caps.addProject) && hub.role === "owner" && hub.connected && envs.some(canAddProjectEnv);
}

/** True only when the selected environment is the desktop shell's local machine native env (not WSL or runtime of another machine). */
export function isLocalNativeEnv(env: EnvView | undefined, localMachineId: string | undefined): boolean {
  return Boolean(env && localMachineId && env.machineId === localMachineId && env.envId === "native");
}

/** Environment display label in the 「添加项目」 computer picker (`my-mac`, `my-mac · wsl:Ubuntu`, `my-mac · herdr`). */
export function addProjectEnvLabel(env: EnvView): string {
  if (env.envId === "native") return env.machineName;
  if (env.envId.startsWith("wsl:")) return `${env.machineName} · ${env.envId}`;
  return `${env.machineName} · ${env.name || env.envId}`;
}

export function envKey(env: Pick<EnvView, "machineId" | "envId">): string {
  return `${env.machineId}/${env.envId}`;
}

/** Default env: desktop local machine's native env first, then most recently used, then first eligible runtime, else first eligible env. */
export function defaultAddProjectEnv(
  envs: readonly EnvView[],
  localMachineId?: string,
  lastUsedKey?: string,
): EnvView | undefined {
  const eligible = eligibleAddProjectEnvs(envs);
  if (eligible.length === 0) return undefined;
  if (localMachineId) {
    const localNative = eligible.find((e) => e.machineId === localMachineId && e.envId === "native");
    if (localNative) return localNative;
  }
  if (lastUsedKey) {
    const recent = eligible.find((e) => envKey(e) === lastUsedKey);
    if (recent) return recent;
  }
  return eligible.find((e) => e.hostKind === "runtime") ?? eligible[0];
}

/** Detects whether user text should trigger typed-path browsing instead of suggestion search. */
export function isPathQuery(raw: string): boolean {
  const trimmed = raw.trimStart();
  if (!trimmed) return false;
  return /^(?:\/|~|\\|[A-Za-z]:)/u.test(trimmed);
}

function stripTrailingSeparators(path: string): string {
  if (path === "/" || /^[A-Za-z]:[\\/]*$/u.test(path)) return path.replace(/[\\/]+$/u, (m) => m[0] ?? "");
  return path.replace(/[\\/]+$/u, "");
}

function isWindowsPath(path: string): boolean {
  return /^[A-Za-z]:/u.test(path) || path.startsWith("\\\\");
}

/** Normalizes a path for comparison (forward slashes, case-insensitive on Windows paths, trimmed trailing separator). */
export function normalizePathKey(path: string): string {
  const win = isWindowsPath(path);
  let normalized = path.replace(/\\/gu, "/");
  if (normalized.length > 1 && !/^[A-Za-z]:\/$/u.test(normalized)) {
    normalized = normalized.replace(/\/+$/u, "");
  }
  return win ? normalized.toLowerCase() : normalized;
}

/** Formats an absolute folder path with the environment's home directory shortened to `~`. */
export function formatHomePath(path: string, home?: string): string {
  if (!path) return "";
  if (!home) return path;
  const cleanHome = stripTrailingSeparators(home);
  if (!cleanHome) return path;
  const win = isWindowsPath(path) || isWindowsPath(cleanHome);
  const cmpPath = win ? path.toLowerCase() : path;
  const cmpHome = win ? cleanHome.toLowerCase() : cleanHome;
  if (cmpPath === cmpHome) return "~";
  if (cmpPath.startsWith(cmpHome)) {
    const next = path[cleanHome.length];
    if (next === "/" || next === "\\") {
      return `~${path.slice(cleanHome.length)}`;
    }
  }
  return path;
}

/** Last non-empty path component, used as default project name or enclosing checkout label. */
export function pathTailName(path: string): string {
  const clean = stripTrailingSeparators(path);
  if (!clean) return path;
  return clean.split(/[\\/]/u).findLast(Boolean) ?? clean;
}

/** Returns parent folder with trailing separator for browsing/stepping up, or undefined at filesystem root. */
export function parentPathWithSep(path: string): string | undefined {
  const sep = path.includes("\\") ? "\\" : "/";
  const clean = stripTrailingSeparators(path);
  if (!clean || clean === "/" || /^[A-Za-z]:$/u.test(clean)) return undefined;
  const idx = Math.max(clean.lastIndexOf("/"), clean.lastIndexOf("\\"));
  if (idx < 0) return undefined;
  if (idx === 0) return "/";
  const head = clean.slice(0, idx);
  if (/^[A-Za-z]:$/u.test(head)) return `${head}${sep}`;
  return `${head}${sep}`;
}

/** Appends a child separator to enter a folder during keyboard/click path completion. */
export function folderInputPrefix(path: string): string {
  if (!path) return "";
  if (path.endsWith("/") || path.endsWith("\\")) return path;
  return `${path}${path.includes("\\") ? "\\" : "/"}`;
}

/** True when `ancestor` is a strict parent directory of `target` (depth > 0). */
export function isStrictAncestorPath(ancestor: string, target: string): boolean {
  const a = normalizePathKey(ancestor);
  const t = normalizePathKey(target);
  if (!a || !t || a === t) return false;
  const prefix = a.endsWith("/") ? a : `${a}/`;
  return t.startsWith(prefix);
}

/**
 * Looks up whether `targetPath` sits inside a stricter ancestor git checkout
 * among known folder entries (so subfolders display `在 <checkout name> 检出里`).
 */
export function findEnclosingCheckout(
  targetPath: string,
  knownEntries: readonly FolderEntryView[],
): FolderEntryView | undefined {
  let best: FolderEntryView | undefined;
  for (const entry of knownEntries) {
    if (!entry.git) continue;
    if (!isStrictAncestorPath(entry.path, targetPath)) continue;
    if (!best || entry.path.length > best.path.length) best = entry;
  }
  return best;
}

export type SuggestionGroupKey = "running" | "workspace" | "recent" | "scan";

export interface FolderSuggestionGroup {
  key: SuggestionGroupKey;
  label: string;
  entries: FolderEntryView[];
}

const SUGGESTION_GROUP_META: ReadonlyArray<{ key: SuggestionGroupKey; label: string }> = [
  { key: "running", label: "在跑的 agent" },
  { key: "workspace", label: "herdr 工作区" },
  { key: "recent", label: "最近" },
  { key: "scan", label: "其他检出" },
];

/** Groups empty-path suggestions in protocol priority order, omitting empty groups. */
export function groupFolderSuggestions(entries: readonly FolderEntryView[]): FolderSuggestionGroup[] {
  const buckets: Record<SuggestionGroupKey, FolderEntryView[]> = {
    running: [],
    workspace: [],
    recent: [],
    scan: [],
  };
  for (const entry of entries) {
    if (entry.source === "running" || entry.source === "workspace" || entry.source === "recent" || entry.source === "scan") {
      buckets[entry.source].push(entry);
    } else {
      buckets.scan.push(entry);
    }
  }
  return SUGGESTION_GROUP_META
    .map(({ key, label }) => ({ key, label, entries: buckets[key] }))
    .filter((group) => group.entries.length > 0);
}

/** Normalized remotes that appear on >1 checkout or already exist on an existing hub project. */
export function duplicateRemotesOf(
  entries: readonly FolderEntryView[],
  projects: readonly ProjectView[],
): ReadonlySet<string> {
  const counts = new Map<string, number>();
  for (const entry of entries) {
    if (!entry.remote) continue;
    counts.set(entry.remote, (counts.get(entry.remote) ?? 0) + 1);
  }
  const existingRemotes = new Set(projects.map((p) => p.remote).filter((r): r is string => Boolean(r)));
  const shared = new Set<string>();
  for (const [remote, count] of counts) {
    if (count > 1 || existingRemotes.has(remote)) shared.add(remote);
  }
  return shared;
}

export function mapBrowseFoldersHubError(code: string, message?: string): string {
  switch (code) {
    case "not_found":
      return "找不到这个文件夹";
    case "forbidden":
      return "这台电脑的设置不允许访问这个文件夹";
    case "env_offline":
      return "这台电脑现在不在线";
    case "unsupported":
      return "这台电脑还不支持浏览目录";
    case "disconnected":
      return "连不上 Firelink，再点一次";
    case "timeout":
      return "读取目录超时，再试一次";
    case "invalid":
      return message?.trim() || "不能打开这个路径";
    default:
      return message?.trim() || "没法读取目录，再试一次";
  }
}

export function mapAddProjectHubError(code: string, message?: string): string {
  switch (code) {
    case "not_found":
      return "找不到这个文件夹";
    case "forbidden":
      return "这台电脑的设置不允许用这个文件夹";
    case "env_offline":
      return "这台电脑现在不在线";
    case "unsupported":
      return "没加成：这台电脑还不支持添加项目";
    case "disconnected":
      return "没加成：连不上 Firelink，再点一次";
    case "invalid":
      return `没加成：${message?.trim() || "这个路径不能作为项目"}`;
    default:
      return `没加成：${message?.trim() || "Firelink 出错了，再试一次"}`;
  }
}

const STANDALONE_ADD_PROJECT_MESSAGES = new Set([
  "找不到这个文件夹",
  "这台电脑的设置不允许用这个文件夹",
  "这台电脑现在不在线",
]);

/** Formats an `addProject` rejection into the exact single-line copy defined in spec v2. */
export function addProjectFailureText(error: unknown): string {
  if (error instanceof MaybeDoneError) return error.message;
  const text = error instanceof Error ? error.message.trim() : String(error).trim();
  if (!text) return "没加成：再试一次";
  if (STANDALONE_ADD_PROJECT_MESSAGES.has(text) || text.startsWith("没加成：")) return text;
  return `没加成：${text}`;
}
