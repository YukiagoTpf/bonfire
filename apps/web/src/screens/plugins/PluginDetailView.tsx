import { useState, type FormEvent } from "react";

import { useHub, useTransport } from "@/model/hub";
import { failureText } from "@/model/transport";
import type { InstalledPluginView, PluginApprovalView, PluginSecretView, PluginSettingView } from "@/model/types";
import {
  pluginProvideLabel,
  pluginRoleLabel,
  shortCommit,
  validatePluginSecretInput,
  validateSettingValue,
  wipeBytes,
} from "@/net/pluginData";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Checkbox } from "@/ui/Checkbox";
import { Field } from "@/ui/Field";
import { SecretIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";
import { Switch } from "@/ui/Switch";

import { SubPage } from "../main/ManagePage";
import { PluginApprovalSheet } from "./PluginApprovalSheet";

export interface PluginDetailViewProps {
  machineId: string;
  machineName: string;
  plugin: InstalledPluginView;
  canWrite: boolean;
  short: boolean;
  onBack: () => void;
  /** Optional initial sheet state for gallery inspection. */
  initialSecretName?: string;
  initialSecretError?: string;
  initialApproval?: PluginApprovalView;
  initialApprovalExpired?: "expired" | "changed";
  initialRemoveOpen?: boolean;
}

function settingServerValue(s: PluginSettingView): string {
  return s.value ?? s.defaultValue ?? (s.type === "bool" ? "false" : "");
}

/**
 * Installed plugin detail page (docs/layout.md 12.8):
 * - manifest overview + doctor problems as neutral/warning notices
 * - schema-driven config form (string, path, bool, int)
 * - write-only secrets with secure password input cleared after send (ui-guidelines 6.5)
 * - upgrade (direct or preview/confirm sheet) & destructive uninstall with purge toggle (6.1, 6.3, 6.6)
 */
export function PluginDetailView({
  machineId,
  machineName,
  plugin,
  canWrite,
  short,
  onBack,
  initialSecretName,
  initialSecretError,
  initialApproval,
  initialApprovalExpired,
  initialRemoveOpen = false,
}: PluginDetailViewProps) {
  const hub = useHub();
  const transport = useTransport();
  const { manifest } = plugin;

  // Config form state (stores only user edits; pristine fields derive live from server catalog)
  const [overrides, setOverrides] = useState<Record<string, string>>({});
  const [configBusy, setConfigBusy] = useState(false);
  const [configNotice, setConfigNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});

  // Write-only secret sheet state
  const [editingSecret, setEditingSecret] = useState<PluginSecretView | null>(() =>
    initialSecretName ? (plugin.secrets.find((s) => s.name === initialSecretName) ?? null) : null,
  );
  const [secretDraft, setSecretDraft] = useState("");
  const [secretBusy, setSecretBusy] = useState(false);
  const [secretError, setSecretError] = useState<string | null>(initialSecretError ?? null);
  const [secretDone, setSecretDone] = useState<string | null>(null);

  // Upgrade & approval sheet state
  const [upgradeBusy, setUpgradeBusy] = useState(false);
  const [lifecycleNotice, setLifecycleNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);
  const [approval, setApproval] = useState<PluginApprovalView | null>(initialApproval ?? null);
  const [approvalExpired, setApprovalExpired] = useState<"expired" | "changed" | null>(initialApprovalExpired ?? null);

  // Destructive uninstall sheet state
  const [removeOpen, setRemoveOpen] = useState(initialRemoveOpen);
  const [purge, setPurge] = useState(false);
  const [removeBusy, setRemoveBusy] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);

  const valueOf = (s: PluginSettingView): string => overrides[s.name] ?? settingServerValue(s);

  const dirtySettings = plugin.config.filter((s) => valueOf(s) !== settingServerValue(s));

  const handleSaveConfig = async (event: FormEvent) => {
    event.preventDefault();
    if (!canWrite || configBusy || dirtySettings.length === 0) return;

    const errors: Record<string, string> = {};
    const validated: Array<{ name: string; value: string }> = [];
    for (const setting of dirtySettings) {
      const check = validateSettingValue(setting.type, valueOf(setting));
      if (!check.ok) {
        errors[setting.name] = check.error;
      } else {
        validated.push({ name: setting.name, value: check.value });
      }
    }
    setFieldErrors(errors);
    if (Object.keys(errors).length > 0) return;

    setConfigBusy(true);
    setConfigNotice(null);
    try {
      for (const item of validated) {
        await transport.setPluginConfig(machineId, manifest.pluginId, item.name, item.value);
      }
      setOverrides({});
      setConfigNotice({ tone: "done", text: "已保存配置" });
    } catch (e) {
      setConfigNotice({ tone: "error", text: failureText("没保存成", e) });
    } finally {
      setConfigBusy(false);
    }
  };

  const closeSecretSheet = () => {
    // Always wipe in-memory secret string when closing (ui-guidelines 6.5).
    setSecretDraft("");
    setSecretError(null);
    setEditingSecret(null);
  };

  const handleSaveSecret = async (event: FormEvent) => {
    event.preventDefault();
    if (!editingSecret || !canWrite || secretBusy) return;
    const raw = secretDraft;
    const check = validatePluginSecretInput(raw);
    if (!check.ok) {
      setSecretError(check.error);
      return;
    }
    const bytes = check.bytes;
    // Clear the input field immediately before awaiting network round-trip (ui-guidelines 6.5).
    setSecretDraft("");
    setSecretBusy(true);
    setSecretError(null);
    try {
      await transport.setPluginSecret(machineId, manifest.pluginId, editingSecret.name, bytes);
      setSecretDone(`已更新密钥 ${editingSecret.name}`);
      setEditingSecret(null);
    } catch (e) {
      setSecretError(failureText("没设成", e));
    } finally {
      wipeBytes(bytes);
      setSecretDraft("");
      setSecretBusy(false);
    }
  };

  const handleUpgrade = async () => {
    if (!canWrite || upgradeBusy) return;
    setUpgradeBusy(true);
    setLifecycleNotice(null);
    try {
      const result = await transport.upgradePlugin(machineId, manifest.pluginId);
      if (result.kind === "approval") {
        setApproval(result.approval);
        setApprovalExpired(null);
      } else {
        setLifecycleNotice({ tone: "done", text: "已升级到最新版本" });
      }
    } catch (e) {
      setLifecycleNotice({ tone: "error", text: failureText("没升级成", e) });
    } finally {
      setUpgradeBusy(false);
    }
  };

  const handleRemove = async () => {
    if (!canWrite || removeBusy) return;
    setRemoveBusy(true);
    setRemoveError(null);
    try {
      await transport.removePlugin(machineId, manifest.pluginId, purge);
      setRemoveOpen(false);
      onBack();
    } catch (e) {
      setRemoveError(failureText("没卸载成", e));
    } finally {
      setRemoveBusy(false);
    }
  };

  const commitShort = shortCommit(manifest.commit);
  const canMutateNow = canWrite && hub.hub.connected;

  return (
    <SubPage title={manifest.pluginId} onBack={onBack} short={short}>
      <div className="flex flex-col gap-6">
        {plugin.problems.length > 0 ? (
          <div className="flex flex-col gap-2">
            {[...new Set(plugin.problems)].map((problem) => (
              <Notice key={problem} tone="warning">
                {problem}
              </Notice>
            ))}
          </div>
        ) : null}

        <Card>
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <code className="font-mono text-base font-medium text-text">{manifest.pluginId}</code>
              {manifest.version ? (
                <Badge tone="neutral">
                  <code className="font-mono">{manifest.version}</code>
                </Badge>
              ) : null}
              <span className="text-xs text-secondary">{machineName}</span>
            </div>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-secondary">
              {manifest.source ? (
                <span>
                  来源：<code className="font-mono text-text">{manifest.source}</code>
                </span>
              ) : null}
              {commitShort ? (
                <span>
                  提交：<code className="font-mono text-text">{commitShort}</code>
                </span>
              ) : null}
              {manifest.provides.length > 0 ? (
                <span>扩展点：{manifest.provides.map(pluginProvideLabel).join("、")}</span>
              ) : null}
            </div>
            {manifest.mcpServers.length > 0 ? (
              <div className="flex flex-col gap-1">
                <p className="text-xs text-secondary">MCP 服务</p>
                <ul className="flex flex-col gap-1">
                  {manifest.mcpServers.map((srv) => (
                    <li key={srv.name} className="flex flex-wrap items-center gap-2 text-xs">
                      <code className="font-mono text-text">{srv.name}</code>
                      <span className="text-secondary">→ {srv.roles.map(pluginRoleLabel).join("、")}</span>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
            {manifest.permissions.length > 0 ? (
              <div className="flex flex-col gap-1.5">
                <p className="text-xs text-secondary">已声明权限</p>
                <div className="flex flex-wrap gap-1.5">
                  {manifest.permissions.map((perm) => (
                    <Badge key={perm} tone="neutral">
                      <code className="font-mono">{perm}</code>
                    </Badge>
                  ))}
                </div>
              </div>
            ) : null}
          </div>
        </Card>

        {plugin.config.length > 0 ? (
          <section aria-label="插件配置" className="flex flex-col gap-2">
            <SectionHeader inset title="配置" />
            <Card>
              <form className="flex flex-col gap-4" onSubmit={(e) => void handleSaveConfig(e)}>
                {plugin.config.map((setting) => {
                  const value = valueOf(setting);
                  const inputId = `plugin-cfg-${manifest.pluginId}-${setting.name}`;
                  const err = fieldErrors[setting.name];
                  const settingLabel = (
                    <span className="inline-flex items-center gap-2">
                      <code className="font-mono text-sm font-medium text-text">{setting.name}</code>
                      <Badge tone="neutral">
                        <code className="font-mono">{setting.type}</code>
                      </Badge>
                    </span>
                  );
                  if (setting.type === "bool") {
                    return (
                      <div key={setting.name} className="flex flex-col gap-1.5">
                        <div className="flex items-start justify-between gap-3">
                          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                            {settingLabel}
                            {setting.description ? <p className="text-xs text-secondary">{setting.description}</p> : null}
                          </div>
                          <Switch
                            id={inputId}
                            checked={value === "true"}
                            disabled={!canMutateNow || configBusy}
                            aria-label={setting.name}
                            onCheckedChange={(checked) => {
                              setOverrides((cur) => ({ ...cur, [setting.name]: checked ? "true" : "false" }));
                              setFieldErrors((cur) => {
                                const { [setting.name]: _drop, ...rest } = cur;
                                return rest;
                              });
                            }}
                          />
                        </div>
                        {err ? (
                          <p role="alert" className="text-xs text-danger">
                            {err}
                          </p>
                        ) : null}
                      </div>
                    );
                  }
                  return (
                    <Field
                      key={setting.name}
                      id={inputId}
                      label={settingLabel}
                      description={setting.description}
                      error={err}
                      disabled={!canMutateNow || configBusy}
                    >
                      <Input
                        type="text"
                        mono={setting.type === "path" || setting.type === "int"}
                        inputMode={setting.type === "int" ? "numeric" : undefined}
                        value={value}
                        placeholder={
                          setting.defaultValue !== undefined
                            ? `默认 ${setting.defaultValue}`
                            : setting.type === "path"
                              ? "/opt/plugins/example"
                              : setting.type === "int"
                                ? "填写整数"
                                : "填写配置值"
                        }
                        onChange={(e) => {
                          const nextVal = e.target.value;
                          setOverrides((cur) => ({ ...cur, [setting.name]: nextVal }));
                          setFieldErrors((cur) => {
                            const { [setting.name]: _drop, ...rest } = cur;
                            return rest;
                          });
                        }}
                      />
                    </Field>
                  );
                })}
                {configNotice ? (
                  <Notice tone={configNotice.tone} onDismiss={() => setConfigNotice(null)}>
                    {configNotice.text}
                  </Notice>
                ) : null}
                <div className="flex justify-end pt-1">
                  <Button type="submit" variant="primary" size="sm" busy={configBusy} disabled={!canMutateNow || dirtySettings.length === 0}>
                    保存配置
                  </Button>
                </div>
              </form>
            </Card>
          </section>
        ) : null}

        {plugin.secrets.length > 0 ? (
          <section aria-label="插件密钥" className="flex flex-col gap-2">
            <SectionHeader inset title="密钥（只写）" />
            <Card padding="none">
              <ul className="divide-y divide-border">
                {plugin.secrets.map((sec) => (
                  <li key={sec.name} className="flex min-h-ctl-row flex-wrap items-center gap-3 px-4 py-3">
                    <span aria-hidden className="flex size-7 shrink-0 items-center justify-center rounded-md bg-surface-sunken text-secondary">
                      <SecretIcon className="size-4" />
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <code className="font-mono text-base font-medium text-text">{sec.name}</code>
                        <Badge tone={sec.set ? "success" : "neutral"}>{sec.set ? "已设置" : "未设置"}</Badge>
                      </div>
                      {sec.description ? <p className="mt-0.5 text-sm text-secondary">{sec.description}</p> : null}
                    </div>
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={!canMutateNow}
                      onClick={() => {
                        setSecretDraft("");
                        setSecretError(null);
                        setSecretDone(null);
                        setEditingSecret(sec);
                      }}
                    >
                      {sec.set ? "更换" : "设置"}
                    </Button>
                  </li>
                ))}
              </ul>
            </Card>
            {secretDone ? (
              <Notice tone="done" onDismiss={() => setSecretDone(null)}>
                {secretDone}
              </Notice>
            ) : null}
          </section>
        ) : null}

        <section aria-label="插件维护" className="flex flex-col gap-2">
          <SectionHeader inset title="操作" />
          <Card>
            <div className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center gap-2">
                <Button variant="secondary" busy={upgradeBusy} disabled={!canMutateNow} onClick={() => void handleUpgrade()}>
                  升级插件
                </Button>
                <Button
                  variant="danger"
                  disabled={!canMutateNow}
                  onClick={() => {
                    setPurge(false);
                    setRemoveError(null);
                    setRemoveOpen(true);
                  }}
                >
                  卸载插件
                </Button>
              </div>
              {lifecycleNotice ? (
                <Notice tone={lifecycleNotice.tone} onDismiss={() => setLifecycleNotice(null)}>
                  {lifecycleNotice.text}
                </Notice>
              ) : null}
            </div>
          </Card>
        </section>
      </div>

      {/* Write-only secret sheet (ui-guidelines 6.5) */}
      <Sheet
        open={Boolean(editingSecret)}
        onOpenChange={(open) => {
          if (secretBusy) return;
          if (!open) closeSecretSheet();
        }}
        title={editingSecret ? `${editingSecret.set ? "更换" : "设置"}密钥` : "设置密钥"}
      >
        {editingSecret ? (
          <form className="flex flex-col gap-4" onSubmit={(e) => void handleSaveSecret(e)}>
            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-2">
                <code className="font-mono text-base font-medium text-text">{editingSecret.name}</code>
                <Badge tone={editingSecret.set ? "success" : "neutral"}>{editingSecret.set ? "已设置" : "未设置"}</Badge>
              </div>
              {editingSecret.description ? <p className="text-sm text-secondary">{editingSecret.description}</p> : null}
            </div>
            <Field
              id="plugin-secret-input"
              label="新密钥（保存后不会再次显示）"
              disabled={secretBusy || !canMutateNow}
            >
              <Input
                mono
                type="password"
                autoComplete="off"
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                value={secretDraft}
                placeholder="输入密钥值"
                onChange={(e) => {
                  setSecretDraft(e.target.value);
                  setSecretError(null);
                }}
              />
            </Field>
            {secretError ? (
              <Notice tone="error" onDismiss={() => setSecretError(null)}>
                {secretError}
              </Notice>
            ) : null}
            <div className="flex justify-end gap-2">
              <Button variant="ghost" disabled={secretBusy} onClick={closeSecretSheet}>
                取消
              </Button>
              <Button type="submit" variant="primary" busy={secretBusy} disabled={!canMutateNow || secretDraft.trim().length === 0}>
                保存密钥
              </Button>
            </div>
          </form>
        ) : null}
      </Sheet>

      {/* Permission-growing upgrade preview sheet (ui-guidelines 6.6) */}
      <PluginApprovalSheet
        open={Boolean(approval)}
        mode="upgrade"
        approval={approval}
        initialExpiredReason={approvalExpired}
        onOpenChange={(next) => {
          if (!next) {
            setApproval(null);
            setApprovalExpired(null);
          }
        }}
        onConfirm={async (token) => {
          await transport.upgradePlugin(machineId, manifest.pluginId, token);
          setLifecycleNotice({ tone: "done", text: "已升级到最新版本" });
        }}
        onRePreview={async () => {
          const res = await transport.upgradePlugin(machineId, manifest.pluginId);
          if (res.kind === "approval") {
            setApproval(res.approval);
            setApprovalExpired(null);
            return res.approval;
          }
          setLifecycleNotice({ tone: "done", text: "已升级到最新版本" });
          return null;
        }}
      />

      {/* Destructive uninstall sheet with purge toggle (ui-guidelines 6.1, 6.3) */}
      <Sheet
        open={removeOpen}
        onOpenChange={(next) => {
          if (removeBusy) return;
          setRemoveOpen(next);
        }}
        title={`卸载 ${manifest.pluginId}`}
      >
        <div className="flex flex-col gap-4">
          <p className="text-sm text-secondary">
            确定要从 {machineName} 卸载 <code className="font-mono text-text">{manifest.pluginId}</code> 吗？卸载后该插件提供的工具与功能会立即停用。
          </p>
          <div className="rounded-lg bg-surface-sunken p-3">
            <Checkbox
              id="plugin-remove-purge"
              checked={purge}
              disabled={removeBusy}
              onCheckedChange={setPurge}
              label="同时删除数据"
              description="一并清除这个插件保存的配置、密钥和数据，删除后不能恢复。"
            />
          </div>
          {removeError ? (
            <Notice tone="error" onDismiss={() => setRemoveError(null)}>
              {removeError}
            </Notice>
          ) : null}
          <div className="flex justify-end gap-2">
            <Button variant="ghost" disabled={removeBusy} onClick={() => setRemoveOpen(false)}>
              取消
            </Button>
            <Button variant="danger" busy={removeBusy} disabled={!canMutateNow} onClick={() => void handleRemove()}>
              卸载插件
            </Button>
          </div>
        </div>
      </Sheet>
    </SubPage>
  );
}
