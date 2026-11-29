import { useEffect, useState } from "react";

import { useHub } from "@/model/hub";
import { failureText, PluginApprovalExpiredError } from "@/model/transport";
import type { PluginApprovalView } from "@/model/types";
import { addedPermissions, isApprovalExpired, pluginProvideLabel, pluginRoleLabel, shortCommit, shortHash } from "@/net/pluginData";
import { Button } from "@/ui/Button";
import { CopyIcon, DoneIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";

export interface PluginApprovalSheetProps {
  open: boolean;
  mode: "install" | "upgrade";
  approval: PluginApprovalView | null;
  /** Pre-set expired/changed state (used by fixtures/tests or server rejection). */
  initialExpiredReason?: "expired" | "changed" | null;
  onOpenChange: (open: boolean) => void;
  /** Sends the confirmation token; throws PluginApprovalExpiredError on expiry/change. */
  onConfirm: (token: string) => Promise<void>;
  /** Requests a fresh preview approval when the current token expired or changed. */
  onRePreview: () => Promise<PluginApprovalView | null>;
}

/**
 * Shared two-step preview & confirmation sheet for plugin install and
 * permission-growing upgrade (docs/layout.md 12.8, ui-guidelines 6.3, 6.6).
 */
export function PluginApprovalSheet({
  open,
  mode,
  approval,
  initialExpiredReason = null,
  onOpenChange,
  onConfirm,
  onRePreview,
}: PluginApprovalSheetProps) {
  const hub = useHub();
  const [busy, setBusy] = useState<"confirm" | "preview" | null>(null);
  const [rejected, setRejected] = useState<{ token: string; reason: "expired" | "changed" } | null>(null);
  const [errorState, setErrorState] = useState<{ token: string; text: string } | null>(null);
  const [copiedHash, setCopiedHash] = useState<"manifest" | "package" | null>(null);
  const [tickNow, setTickNow] = useState<number>(0);

  // Periodically check expiry against the approval deadline while open.
  useEffect(() => {
    if (!open || !approval || approval.expiresAtMs <= 0) return;
    const timer = setInterval(() => {
      setTickNow((prev) => Math.max(prev + 1_000, Date.now()));
    }, 1_000);
    return () => clearInterval(timer);
  }, [open, approval]);

  const token = approval?.token ?? "";
  const effectiveNow = Math.max(hub.now, tickNow);
  const expiredLocally = approval ? isApprovalExpired(approval, effectiveNow) : false;
  const rejectedForToken = rejected && rejected.token === token ? rejected.reason : null;
  const staleReason: "expired" | "changed" | null = rejectedForToken ?? initialExpiredReason ?? (expiredLocally ? "expired" : null);
  const error = errorState && errorState.token === token ? errorState.text : null;

  const title = mode === "install" ? "安装预览" : "升级预览";
  const confirmVerb = mode === "install" ? "确认安装" : "确认升级";

  const handleConfirm = async () => {
    if (!approval || busy || staleReason) return;
    setBusy("confirm");
    setErrorState(null);
    try {
      await onConfirm(approval.token);
      onOpenChange(false);
    } catch (e) {
      if (e instanceof PluginApprovalExpiredError) {
        setRejected({ token: approval.token, reason: e.reason });
      } else {
        setErrorState({ token: approval.token, text: failureText(mode === "install" ? "没安装成" : "没升级成", e) });
      }
    } finally {
      setBusy(null);
    }
  };

  const handleRePreview = async () => {
    if (busy) return;
    setBusy("preview");
    setErrorState(null);
    try {
      const fresh = await onRePreview();
      if (fresh) {
        setRejected(null);
        setTickNow(hub.now);
      } else {
        // An upgrade that no longer needs confirmation completed directly.
        onOpenChange(false);
      }
    } catch (e) {
      setErrorState({ token, text: failureText("没预览成", e) });
    } finally {
      setBusy(null);
    }
  };

  const copyHash = async (kind: "manifest" | "package", value: string) => {
    if (!value) return;
    try {
      await navigator.clipboard?.writeText(value);
      setCopiedHash(kind);
      setTimeout(() => setCopiedHash((cur) => (cur === kind ? null : cur)), 1_800);
    } catch {
      // Ignore clipboard failures in restricted environments.
    }
  };

  const newPerms = approval ? addedPermissions(approval) : new Set<string>();
  const beforeCommit = approval?.before ? shortCommit(approval.before.commit) : "";
  const afterCommit = approval ? shortCommit(approval.after.commit) : "";

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        // Prevent dismissing while a confirmation request is in flight (ui-guidelines 6.3).
        if (busy) return;
        onOpenChange(next);
      }}
      title={title}
    >
      {approval ? (
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-1 rounded-lg border border-border bg-surface p-3">
            <div className="flex flex-wrap items-center gap-2">
              <code className="font-mono text-sm font-medium text-text">{approval.after.pluginId}</code>
              {approval.after.source ? (
                <span className="rounded-md bg-surface-sunken px-1.5 py-0.5 text-xs text-secondary">
                  来源 <code className="font-mono">{approval.after.source}</code>
                </span>
              ) : null}
            </div>
            <p className="text-xs text-secondary">
              版本：
              {approval.before ? (
                <>
                  <code className="font-mono text-text">{approval.before.version}</code>
                  {" → "}
                  <code className="font-mono text-text">{approval.after.version}</code>
                </>
              ) : (
                <code className="font-mono text-text">{approval.after.version}</code>
              )}
            </p>
            {beforeCommit || afterCommit ? (
              <p className="text-xs text-secondary">
                提交：
                {beforeCommit && afterCommit ? (
                  <>
                    <code className="font-mono text-text">{beforeCommit}</code>
                    {" → "}
                    <code className="font-mono text-text">{afterCommit}</code>
                  </>
                ) : (
                  <code className="font-mono text-text">{afterCommit || beforeCommit}</code>
                )}
              </p>
            ) : null}
            {approval.after.provides.length > 0 ? (
              <p className="text-xs text-secondary">
                扩展点：{approval.after.provides.map(pluginProvideLabel).join("、")}
              </p>
            ) : null}
          </div>

          <section aria-label="权限" className="flex flex-col gap-2">
            <h3 className="text-xs font-medium text-secondary">申请权限</h3>
            {approval.after.permissions.length === 0 ? (
              <p className="text-sm text-secondary">不申请额外权限</p>
            ) : (
              <ul className="flex flex-col gap-1.5">
                {approval.after.permissions.map((perm) => {
                  const isAdded = Boolean(approval.before) && newPerms.has(perm);
                  return (
                    <li
                      key={perm}
                      className="flex items-center justify-between gap-2 rounded-lg border border-border bg-surface px-3 py-2"
                    >
                      <code className="min-w-0 flex-1 break-all font-mono text-xs text-text select-text">{perm}</code>
                      {isAdded ? (
                        <span className="shrink-0 rounded-md bg-surface-sunken px-1.5 py-0.5 text-xs text-warning">新增</span>
                      ) : null}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          {approval.after.mcpServers.length > 0 ? (
            <section aria-label="MCP 服务与角色" className="flex flex-col gap-2">
              <h3 className="text-xs font-medium text-secondary">MCP 服务与角色</h3>
              <ul className="flex flex-col gap-1.5">
                {approval.after.mcpServers.map((srv) => (
                  <li
                    key={srv.name}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-xs"
                  >
                    <code className="font-mono text-text">{srv.name}</code>
                    <span className="text-secondary">{srv.roles.map(pluginRoleLabel).join("、") || "无指定角色"}</span>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}

          {approval.manifestSha256 || approval.packageSha256 ? (
            <section aria-label="校验摘要" className="flex flex-col gap-1.5 rounded-lg border border-border bg-surface p-3">
              <h3 className="text-xs font-medium text-secondary">校验摘要（SHA-256）</h3>
              {approval.manifestSha256 ? (
                <div className="flex items-center gap-2">
                  <span className="shrink-0 text-xs text-secondary">清单</span>
                  <code className="min-w-0 flex-1 truncate font-mono text-xs text-text select-text">
                    {shortHash(approval.manifestSha256)}
                  </code>
                  <IconButton
                    size="sm"
                    icon={copiedHash === "manifest" ? DoneIcon : CopyIcon}
                    label="复制清单哈希"
                    onClick={() => void copyHash("manifest", approval.manifestSha256)}
                  />
                </div>
              ) : null}
              {approval.packageSha256 ? (
                <div className="flex items-center gap-2">
                  <span className="shrink-0 text-xs text-secondary">安装包</span>
                  <code className="min-w-0 flex-1 truncate font-mono text-xs text-text select-text">
                    {shortHash(approval.packageSha256)}
                  </code>
                  <IconButton
                    size="sm"
                    icon={copiedHash === "package" ? DoneIcon : CopyIcon}
                    label="复制安装包哈希"
                    onClick={() => void copyHash("package", approval.packageSha256)}
                  />
                </div>
              ) : null}
            </section>
          ) : null}

          {staleReason ? (
            <Notice tone="warning">
              {staleReason === "changed"
                ? "插件内容或来源已变化，与刚才预览不一致。请重新预览后再确认。"
                : "这次确认令牌已过期（有效期约 2 分钟）。请重新预览后再确认。"}
            </Notice>
          ) : (
            <p className="text-xs text-secondary">确认令牌约 2 分钟内有效，仅可使用一次。</p>
          )}

          {error ? (
            <Notice tone="error" onDismiss={() => setErrorState(null)}>
              {error}
            </Notice>
          ) : null}

          <div className="flex items-center justify-end gap-2 pt-2">
            <Button variant="ghost" disabled={busy !== null} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            {staleReason ? (
              <Button variant="primary" busy={busy === "preview"} disabled={!hub.hub.connected} onClick={() => void handleRePreview()}>
                重新预览
              </Button>
            ) : (
              <Button variant="primary" busy={busy === "confirm"} disabled={!hub.hub.connected} onClick={() => void handleConfirm()}>
                {confirmVerb}
              </Button>
            )}
          </div>
        </div>
      ) : null}
    </Sheet>
  );
}
