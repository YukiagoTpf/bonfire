// Pure plugin-management mapping, revision ordering, validation, and display
// helpers (docs/protocol.md §11.13, docs/layout.md §12.8, ui-guidelines 6.5, 6.6).

import { create } from "@bufbuild/protobuf";

import type {
  HubSnapshot,
  InstalledPluginView,
  PluginApprovalView,
  PluginAuditEntryView,
  PluginAuditPageView,
  PluginMachineStateView,
  PluginManifestView,
  PluginSecretView,
  PluginSettingType,
  PluginSettingView,
  PluginSourceKind,
  PluginSourceTrust,
  PluginSourceView,
} from "@/model/types";
import {
  PluginSourceSchema,
  type InstalledPlugin as PInstalledPlugin,
  type PluginApproval as PPluginApproval,
  type PluginAuditEntry as PPluginAuditEntry,
  type PluginAuditPage as PPluginAuditPage,
  type PluginManifest as PPluginManifest,
  type PluginSecret as PPluginSecret,
  type PluginSetting as PPluginSetting,
  type PluginSource as PPluginSource,
  type PluginState as PPluginState,
} from "@/protocol/bonfire/v1/plugins_pb";

export const MAX_PLUGIN_SECRET_BYTES = 64 * 1024;
export const MAX_PLUGIN_CONFIG_BYTES = 16 * 1024;
export const PLUGIN_AUDIT_PAGE_LIMIT = 50;
/** Catalog / request key for Firelink's own plugins (matches hub `hubPluginTarget`). */
export const HUB_PLUGIN_KEY = "@hub";
export const FIRELINK_LABEL = "Firelink";

const PLUGIN_ID_RE = /^[a-z0-9][a-z0-9-]{0,31}$/u;
const COMMIT_HEX_RE = /^(?:[0-9a-f]{40}|[0-9a-f]{64})$/u;
const SCP_URL_RE = /^(?:[A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*:[^:\s].*$/u;
const INT64_MIN = -9_223_372_036_854_775_808n;
const INT64_MAX = 9_223_372_036_854_775_807n;

/** Owner devices on hubs confirming the `plugins` capability may open Plugins (ui-guidelines 1.11). */
export function canManagePlugins(hub: Pick<HubSnapshot["hub"], "role" | "caps">): boolean {
  return hub.role === "owner" && hub.caps.plugins;
}

/** Owner devices that also negotiated `hub_plugins` may manage Firelink's own plugins (protocol §11.14). */
export function canManageHubPlugins(hub: Pick<HubSnapshot["hub"], "role" | "caps">): boolean {
  return canManagePlugins(hub) && hub.caps.hubPlugins;
}

export function isHubPluginTarget(machineId: string): boolean {
  return machineId === HUB_PLUGIN_KEY;
}

/** PluginRequest identity: Firelink uses hub=true and an empty machine_id. */
export function pluginRequestTarget(machineId: string): { machineId: string; hub: boolean } {
  if (isHubPluginTarget(machineId)) return { machineId: "", hub: true };
  return { machineId, hub: false };
}

export function pluginCatalogKey(state: Pick<PluginMachineStateView, "machineId" | "hub">): string {
  return state.hub ? HUB_PLUGIN_KEY : state.machineId;
}

/** Display name for a catalog or audit row: Firelink when the hub flag or @hub key is set. */
export function pluginSourceLabel(hub: boolean | undefined, machineId: string, machineName?: string): string {
  if (hub || isHubPluginTarget(machineId)) return FIRELINK_LABEL;
  return machineName || machineId;
}

/** Applies a full-replacement PluginState snapshot if its revision is not older than the one already stored. */
export function applyPluginState(
  current: Record<string, PluginMachineStateView>,
  incoming: PluginMachineStateView,
): Record<string, PluginMachineStateView> {
  const key = pluginCatalogKey(incoming);
  if (!key) return current;
  const stored: PluginMachineStateView = incoming.hub ? { ...incoming, machineId: HUB_PLUGIN_KEY } : incoming;
  const existing = current[key];
  if (existing && existing.revision > 0 && stored.revision > 0 && stored.revision < existing.revision) {
    return current;
  }
  return { ...current, [key]: stored };
}

function asSourceKind(raw: string): PluginSourceKind {
  return raw === "dir" ? "dir" : "git";
}

function asSourceTrust(raw: string): PluginSourceTrust {
  return raw === "pinned" ? "pinned" : "ask";
}

function asSettingType(raw: string): PluginSettingType {
  if (raw === "path" || raw === "bool" || raw === "int") return raw;
  return "string";
}

export function mapPluginSource(pb: PPluginSource): PluginSourceView {
  return {
    name: pb.name,
    kind: asSourceKind(pb.kind),
    url: pb.url,
    path: pb.path,
    ref: pb.ref,
    trust: asSourceTrust(pb.trust),
    commits: [...pb.commits],
  };
}

export function toProtoPluginSource(source: PluginSourceView): PPluginSource {
  return create(PluginSourceSchema, {
    name: source.name.trim(),
    kind: source.kind,
    url: source.kind === "git" ? source.url.trim() : "",
    path: source.kind === "dir" ? source.path.trim() : "",
    ref: source.kind === "git" ? source.ref.trim() || "main" : "",
    trust: source.kind === "dir" ? "ask" : source.trust,
    commits: source.kind === "git" && source.trust === "pinned" ? source.commits : [],
  });
}

export function mapPluginManifest(pb: PPluginManifest): PluginManifestView {
  return {
    pluginId: pb.pluginId,
    version: pb.version,
    source: pb.source,
    commit: pb.commit,
    provides: [...pb.provides],
    permissions: [...pb.permissions],
    mcpServers: pb.mcpServers.map((s) => ({ name: s.name, roles: [...s.roles] })),
    description: pb.description,
  };
}

function mapPluginSetting(pb: PPluginSetting): PluginSettingView {
  return {
    name: pb.name,
    type: asSettingType(pb.type),
    description: pb.description,
    ...(pb.defaultValue !== undefined ? { defaultValue: pb.defaultValue } : {}),
    ...(pb.value !== undefined ? { value: pb.value } : {}),
  };
}

function mapPluginSecret(pb: PPluginSecret): PluginSecretView {
  return {
    name: pb.name,
    description: pb.description,
    set: pb.set,
  };
}

function mapInstalledPlugin(pb: PInstalledPlugin): InstalledPluginView {
  return {
    manifest: pb.manifest
      ? mapPluginManifest(pb.manifest)
      : { pluginId: "", version: "", source: "", commit: "", provides: [], permissions: [], mcpServers: [], description: "" },
    config: pb.config.map(mapPluginSetting),
    secrets: pb.secrets.map(mapPluginSecret),
    problems: [...pb.problems],
  };
}

export function mapPluginState(pb: PPluginState): PluginMachineStateView {
  const hub = pb.hub;
  return {
    machineId: hub ? pb.machineId || HUB_PLUGIN_KEY : pb.machineId,
    revision: Number(pb.revision),
    online: pb.online,
    supported: pb.supported,
    sources: pb.sources.map(mapPluginSource),
    installed: pb.installed.map(mapInstalledPlugin),
    problems: [...pb.problems],
    ...(hub ? { hub: true } : {}),
  };
}

export function mapPluginApproval(pb: PPluginApproval): PluginApprovalView {
  return {
    token: pb.token,
    expiresAtMs: Number(pb.expiresAtMs),
    ...(pb.before ? { before: mapPluginManifest(pb.before) } : {}),
    after: pb.after
      ? mapPluginManifest(pb.after)
      : { pluginId: "", version: "", source: "", commit: "", provides: [], permissions: [], mcpServers: [], description: "" },
    manifestSha256: pb.manifestSha256,
    packageSha256: pb.packageSha256,
  };
}

function mapAuditEntry(pb: PPluginAuditEntry): PluginAuditEntryView {
  return {
    id: Number(pb.id),
    tsMs: Number(pb.tsMs),
    deviceId: pb.deviceId,
    machineId: pb.machineId,
    pluginId: pb.pluginId,
    action: pb.action,
    result: pb.result,
    ...(pb.hub ? { hub: true } : {}),
  };
}

export function mapPluginAuditPage(pb: PPluginAuditPage): PluginAuditPageView {
  return {
    entries: pb.entries.map(mapAuditEntry),
    nextBeforeId: Number(pb.nextBeforeId),
  };
}

/** First 8 chars of a commit hash, or empty string for dir sources with no commit. */
export function shortCommit(commit: string): string {
  const clean = commit.trim();
  if (!clean) return "";
  return clean.length <= 8 ? clean : clean.slice(0, 8);
}

/** First 16 chars of a SHA-256 hash for compact preview display. */
export function shortHash(hash: string): string {
  const clean = hash.trim();
  if (!clean) return "";
  return clean.length <= 16 ? clean : clean.slice(0, 16);
}

/** Permissions introduced by this install or upgrade (for highlighting in PluginApprovalSheet). */
export function addedPermissions(approval: PluginApprovalView): Set<string> {
  const prev = new Set(approval.before?.permissions ?? []);
  return new Set(approval.after.permissions.filter((p) => !prev.has(p)));
}

/** True once the approval token's expiry timestamp has been reached. */
export function isApprovalExpired(approval: PluginApprovalView, nowMs: number): boolean {
  return approval.expiresAtMs > 0 && nowMs >= approval.expiresAtMs;
}

/** Matches daemon pluginstore.Setting.validateValue (internal/pluginstore/manifest.go). */
export function validateSettingValue(
  type: PluginSettingType,
  raw: string,
): { ok: true; value: string } | { ok: false; error: string } {
  if (raw.includes("\0")) return { ok: false, error: "不能包含空字符" };
  const encoded = new TextEncoder().encode(raw);
  if (encoded.byteLength > MAX_PLUGIN_CONFIG_BYTES) return { ok: false, error: "内容太长（最多 16 KB）" };
  switch (type) {
    case "bool":
      if (raw !== "true" && raw !== "false") return { ok: false, error: "只能是 true 或 false" };
      return { ok: true, value: raw };
    case "int": {
      const trimmed = raw.trim();
      if (!/^[+-]?\d+$/u.test(trimmed)) return { ok: false, error: "请填写整数" };
      try {
        const parsed = BigInt(trimmed);
        if (parsed < INT64_MIN || parsed > INT64_MAX) return { ok: false, error: "整数超出范围" };
        return { ok: true, value: parsed.toString() };
      } catch {
        return { ok: false, error: "请填写整数" };
      }
    }
    case "path": {
      const trimmed = raw.trim();
      if (!isAbsolutePath(trimmed)) return { ok: false, error: "请填写绝对路径（以 / 或盘符开头）" };
      return { ok: true, value: trimmed };
    }
    case "string":
      return { ok: true, value: raw };
  }
}

function isAbsolutePath(p: string): boolean {
  return p.startsWith("/") || /^[A-Za-z]:[\\/]/u.test(p);
}

/**
 * Validates and encodes a write-only secret into a mutable Uint8Array.
 * Callers must pass the buffer to wipeBytes() in a finally block after sending
 * (ui-guidelines 6.5).
 */
export function validatePluginSecretInput(
  raw: string,
): { ok: true; bytes: Uint8Array } | { ok: false; error: string } {
  const trimmed = raw.replace(/\r?\n$/u, "");
  if (trimmed.length === 0) return { ok: false, error: "密钥不能为空" };
  if (trimmed.includes("\0")) return { ok: false, error: "密钥不能包含空字符" };
  const bytes = new TextEncoder().encode(trimmed);
  if (bytes.byteLength === 0) return { ok: false, error: "密钥不能为空" };
  if (bytes.byteLength > MAX_PLUGIN_SECRET_BYTES) {
    wipeBytes(bytes);
    return { ok: false, error: "密钥太长（最多 64 KB）" };
  }
  return { ok: true, bytes };
}

/** Zeroes a secret byte buffer in place (ui-guidelines 6.5). */
export function wipeBytes(bytes: Uint8Array): void {
  bytes.fill(0);
}

/** Validates a git or dir source matching daemon Source.Validated (internal/pluginstore/source.go). */
export function validateSourceInput(source: PluginSourceView): string | null {
  const name = source.name.trim();
  if (!PLUGIN_ID_RE.test(name)) {
    return "来源名只能用小写字母、数字和短横线，且以字母或数字开头（最多 32 字）";
  }
  if (source.kind === "dir") {
    const dirPath = source.path.trim();
    if (!isAbsolutePath(dirPath)) return "本机目录来源需要填写绝对路径";
    if (dirPath.length > 4096) return "目录路径太长";
    return null;
  }
  const url = source.url.trim();
  if (!url) return "请填写仓库地址";
  if (url.length > 4096 || /[\r\n\0]/u.test(url)) return "仓库地址格式不对";
  if (!isValidGitUrl(url)) return "仓库地址需要是 https、ssh 或本机绝对路径，且不含密码或查询参数";
  const ref = source.ref.trim();
  if (ref.length > 255) return "分支或标签名太长";
  if (source.trust === "pinned") {
    if (source.commits.length === 0) return "固定提交模式至少要填一个完整提交号";
    if (source.commits.length > 256) return "固定提交最多 256 个";
    for (const c of source.commits) {
      if (!COMMIT_HEX_RE.test(c)) return "固定提交号必须是 40 位或 64 位小写十六进制哈希";
    }
  }
  return null;
}

function isValidGitUrl(raw: string): boolean {
  if (isAbsolutePath(raw)) return true;
  if (!raw.includes("://")) return SCP_URL_RE.test(raw);
  try {
    const u = new URL(raw);
    if (u.search || u.hash) return false;
    if (u.protocol === "https:" || u.protocol === "http:") {
      return Boolean(u.hostname) && !u.username && !u.password;
    }
    if (u.protocol === "ssh:") {
      return Boolean(u.hostname) && !u.password;
    }
    return false;
  } catch {
    return false;
  }
}

const ROLE_LABELS: Record<string, string> = {
  fire_keeper: "Fire Keeper",
  keeper: "Keeper",
  leader: "Leader",
  worker: "Worker",
  solo: "其他会话",
};

export function pluginRoleLabel(role: string): string {
  return ROLE_LABELS[role] ?? role;
}

const PROVIDE_LABELS: Record<string, string> = {
  agent_tools: "agent 工具",
  environment: "环境",
  agent: "agent 适配",
  ledger_source: "账本数据源",
  tools: "命令工具",
  ui: "界面",
  events: "事件订阅",
  notify: "通知",
};

export function pluginProvideLabel(provide: string): string {
  return PROVIDE_LABELS[provide] ?? provide;
}

const AUDIT_ACTION_LABELS: Record<string, string> = {
  state: "查看目录",
  available: "查看可用插件",
  install: "安装",
  upgrade: "升级",
  remove: "卸载",
  set_config: "修改配置",
  set_secret: "设置密钥",
  add_source: "添加来源",
  remove_source: "移除来源",
};

export function pluginAuditActionLabel(action: string): string {
  return AUDIT_ACTION_LABELS[action] ?? action;
}

const AUDIT_RESULT_LABELS: Record<string, string> = {
  ok: "成功",
  confirmation_required: "等待确认",
  forbidden: "无权限",
  unsupported: "不支持",
  env_offline: "电脑离线",
  not_found: "未找到",
  invalid: "参数无效",
  expired: "确认已过期",
  prompt_changed: "内容已变化",
  too_large: "超出大小限制",
  rate_limited: "待确认过多",
  refused: "已拒绝",
  internal: "服务出错",
};

export function pluginAuditResultLabel(result: string): string {
  return AUDIT_RESULT_LABELS[result] ?? result;
}

/** Maps hub/daemon plugin error codes into plain Chinese messages (ui-guidelines 5.4, 6.5). */
export function formatPluginError(code: string, message: string): string {
  if (code === "forbidden" && /tls/iu.test(message)) {
    return "设置密钥需要客户端与电脑都通过 TLS（HTTPS / WSS）连接 Firelink";
  }
  switch (code) {
    case "forbidden":
      return "只有 owner 设备可以管理插件";
    case "unsupported":
      return "这台电脑不支持远程管理插件（需升级本机 bonfire，且不支持串联 Firelink）";
    case "env_offline":
      return "这台电脑离线了，连上后再试";
    case "not_found":
      return "找不到这个插件、来源或配置项";
    case "invalid":
      return "提交的参数有误，请核对后再试";
    case "expired":
      return "这次确认已过期或已使用，请重新预览";
    case "prompt_changed":
      return "插件内容或来源已变化，与刚才预览不一致，请重新预览";
    case "too_large":
      return "内容超出大小限制";
    case "rate_limited":
      return "待处理的确认太多，稍后再试";
    case "refused":
      return "电脑拒绝了这项插件操作，请检查来源或本机配置";
    case "disconnected":
      return "连不上 Firelink，再试一次";
    case "timeout":
      return "等待电脑回应超时";
    default:
      return message || "操作没完成，再试一次";
  }
}
