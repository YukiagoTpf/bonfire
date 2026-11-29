import { useCallback, useEffect, useState, type FormEvent } from "react";

import { rowTime } from "@/model/format";
import { useHub, useTransport, useWatchPlugins } from "@/model/hub";
import { failureText } from "@/model/transport";
import type {
  InstalledPluginView,
  PluginApprovalView,
  PluginAuditEntryView,
  PluginMachineStateView,
  PluginManifestView,
  PluginSourceKind,
  PluginSourceTrust,
  PluginSourceView,
} from "@/model/types";
import { liveHubPluginApprovals } from "@/net/hubPluginData";
import {
  canManageHubPlugins,
  canManagePlugins,
  FIRELINK_LABEL,
  HUB_PLUGIN_KEY,
  isHubPluginTarget,
  PLUGIN_AUDIT_PAGE_LIMIT,
  pluginAuditActionLabel,
  pluginAuditResultLabel,
  pluginProvideLabel,
  pluginRoleLabel,
  pluginSourceLabel,
  shortCommit,
  validateSourceInput,
} from "@/net/pluginData";
import { BonfireMark } from "@/ui/BonfireMark";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";
import { AddIcon, ComputerIcon, DeleteIcon, ForwardIcon, MoreIcon, PluginIcon, RetryIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";
import { StateLabel } from "@/ui/StatusDot";
import { Tabs } from "@/ui/Tabs";

import { Glyph, SubPage } from "../main/ManagePage";
import { HubPluginApprovalCard } from "./HubPluginApprovalCard";
import { PluginApprovalSheet } from "./PluginApprovalSheet";
import { PluginDetailView } from "./PluginDetailView";

export interface PluginsInitial {
  machineId?: string;
  pluginId?: string;
  toolApprovalId?: string;
  secretName?: string;
  secretError?: string;
  approval?: PluginApprovalView;
  approvalMode?: "install" | "upgrade";
  approvalExpired?: "expired" | "changed";
  addSourceOpen?: boolean;
  availableSource?: string;
  removePluginOpen?: boolean;
}

export interface PluginsPageProps {
  onBack: () => void;
  short: boolean;
  initial?: PluginsInitial;
}

interface MachineChoice {
  id: string;
  name: string;
  online: boolean;
  chained: boolean;
  hub?: boolean;
}

/**
 * Owner-only machine plugin management page (docs/layout.md 12.8):
 * per-machine installed plugins with problem notices, sources (list/add/remove/browse),
 * two-step install/upgrade preview sheet, and paged audit log.
 */
export function PluginsPage({ onBack, short, initial }: PluginsPageProps) {
  const hub = useHub();
  const transport = useTransport();
  const allowed = canManagePlugins(hub.hub);

  useWatchPlugins(allowed);

  // Firelink first when hub_plugins is confirmed, then machines online-first then alphabetical.
  const machines: MachineChoice[] = (() => {
    const list: MachineChoice[] = [];
    if (canManageHubPlugins(hub.hub)) {
      list.push({ id: HUB_PLUGIN_KEY, name: FIRELINK_LABEL, online: hub.hub.connected, chained: false, hub: true });
    }
    const byId = new Map<string, MachineChoice>();
    for (const m of hub.machines) {
      byId.set(m.id, { id: m.id, name: m.name, online: m.online, chained: Boolean(m.chained) });
    }
    for (const st of Object.values(hub.plugins)) {
      if (st.hub || isHubPluginTarget(st.machineId)) continue;
      if (!byId.has(st.machineId)) {
        byId.set(st.machineId, { id: st.machineId, name: st.machineId, online: st.online, chained: false });
      }
    }
    const rest = [...byId.values()].sort((a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name));
    return [...list, ...rest];
  })();
  const pendingApprovals = liveHubPluginApprovals(hub.pluginApprovals, hub.now);

  const [selectedMachineId, setSelectedMachineId] = useState<string>(() => initial?.machineId ?? machines[0]?.id ?? "");
  const activeMachine = machines.find((m) => m.id === selectedMachineId) ?? machines[0];
  const machineId = activeMachine?.id ?? "";
  const machineName = activeMachine?.name ?? machineId;
  const machineState: PluginMachineStateView | undefined = machineId ? hub.plugins[machineId] : undefined;

  // Detail sub-view
  const [selectedPluginId, setSelectedPluginId] = useState<string | null>(() => initial?.pluginId ?? null);
  const selectedPlugin: InstalledPluginView | undefined =
    selectedPluginId && machineState
      ? machineState.installed.find((p) => p.manifest.pluginId === selectedPluginId)
      : undefined;

  // Refresh & general page notice
  const [refreshing, setRefreshing] = useState(false);
  const [pageNotice, setPageNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);

  // Add source sheet
  const [addSourceOpen, setAddSourceOpen] = useState(Boolean(initial?.addSourceOpen));
  const [sourceKind, setSourceKind] = useState<PluginSourceKind>("git");
  const [sourceName, setSourceName] = useState("");
  const [sourceUrl, setSourceUrl] = useState("");
  const [sourcePath, setSourcePath] = useState("");
  const [sourceRef, setSourceRef] = useState("main");
  const [sourceTrust, setSourceTrust] = useState<PluginSourceTrust>("ask");
  const [sourceCommits, setSourceCommits] = useState("");
  const [addSourceBusy, setAddSourceBusy] = useState(false);
  const [addSourceError, setAddSourceError] = useState<string | null>(null);

  // Remove source confirm dialog
  const [removingSource, setRemovingSource] = useState<PluginSourceView | null>(null);

  // Available plugins sheet
  const [availableSource, setAvailableSource] = useState<string | null>(initial?.availableSource ?? null);
  const [availableList, setAvailableList] = useState<PluginManifestView[]>([]);
  const [availableLoading, setAvailableLoading] = useState(false);
  const [availableError, setAvailableError] = useState<string | null>(null);
  const [installingId, setInstallingId] = useState<string | null>(null);

  // Install approval preview sheet
  const [installApproval, setInstallApproval] = useState<{
    machineId: string;
    pluginId: string;
    source: string;
    approval: PluginApprovalView;
    expiredReason?: "expired" | "changed" | null;
  } | null>(() =>
    initial?.approval && (initial.approvalMode ?? "install") === "install"
      ? {
          machineId: initial.machineId ?? machines[0]?.id ?? "",
          pluginId: initial.approval.after.pluginId,
          source: initial.approval.after.source,
          approval: initial.approval,
          expiredReason: initial.approvalExpired ?? null,
        }
      : null,
  );

  // Audit log state
  const [auditEntries, setAuditEntries] = useState<PluginAuditEntryView[]>([]);
  const [auditNextBeforeId, setAuditNextBeforeId] = useState(0);
  const [auditLoaded, setAuditLoaded] = useState(false);
  const [auditLoading, setAuditLoading] = useState(false);
  const [auditLoadingMore, setAuditLoadingMore] = useState(false);
  const [auditError, setAuditError] = useState<string | null>(null);

  const loadAuditFirst = useCallback(async () => {
    if (!allowed) return;
    setAuditLoading(true);
    setAuditError(null);
    try {
      const page = await transport.listPluginAudit(0, PLUGIN_AUDIT_PAGE_LIMIT);
      setAuditEntries(page.entries);
      setAuditNextBeforeId(page.nextBeforeId);
      setAuditLoaded(true);
    } catch (e) {
      setAuditError(failureText("没拉到审计记录", e));
    } finally {
      setAuditLoading(false);
    }
  }, [allowed, transport]);

  useEffect(() => {
    if (!allowed) return;
    let cancelled = false;
    void transport
      .listPluginAudit(0, PLUGIN_AUDIT_PAGE_LIMIT)
      .then((page) => {
        if (cancelled) return;
        setAuditEntries(page.entries);
        setAuditNextBeforeId(page.nextBeforeId);
        setAuditLoaded(true);
        setAuditError(null);
      })
      .catch((e: unknown) => {
        if (cancelled) return;
        setAuditError(failureText("没拉到审计记录", e));
        setAuditLoaded(true);
      });
    return () => {
      cancelled = true;
    };
  }, [allowed, transport]);

  const loadAuditMore = async () => {
    if (!allowed || auditLoadingMore || auditNextBeforeId <= 0) return;
    setAuditLoadingMore(true);
    setAuditError(null);
    try {
      const page = await transport.listPluginAudit(auditNextBeforeId, PLUGIN_AUDIT_PAGE_LIMIT);
      setAuditEntries((prev) => {
        const seen = new Set(prev.map((e) => e.id));
        const extra = page.entries.filter((e) => !seen.has(e.id));
        return [...prev, ...extra];
      });
      setAuditNextBeforeId(page.nextBeforeId);
    } catch (e) {
      setAuditError(failureText("没加载到更多审计记录", e));
    } finally {
      setAuditLoadingMore(false);
    }
  };

  const openAvailable = async (srcName: string) => {
    if (!machineId) return;
    setAvailableSource(srcName);
    setAvailableList([]);
    setAvailableError(null);
    setAvailableLoading(true);
    try {
      const plugins = await transport.listAvailablePlugins(machineId, srcName);
      setAvailableList(plugins);
    } catch (e) {
      setAvailableError(failureText("没拉到可用插件", e));
    } finally {
      setAvailableLoading(false);
    }
  };

  useEffect(() => {
    const srcName = initial?.availableSource;
    if (!srcName || !machineId) return;
    let cancelled = false;
    void transport
      .listAvailablePlugins(machineId, srcName)
      .then((plugins) => {
        if (cancelled) return;
        setAvailableList(plugins);
        setAvailableError(null);
        setAvailableLoading(false);
      })
      .catch((e: unknown) => {
        if (cancelled) return;
        setAvailableError(failureText("没拉到可用插件", e));
        setAvailableLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [initial?.availableSource, machineId, transport]);

  if (!allowed) {
    return (
      <SubPage title="插件" onBack={onBack} short={short}>
        <EmptyState title="当前不可管理插件" detail="只有 owner 设备在支持插件管理的 Firelink 上才能使用这一页。" />
      </SubPage>
    );
  }

  // Determine machine online & supported state from catalog + fleet. Firelink is the hub itself.
  const isHubTarget = Boolean(activeMachine?.hub);
  const isOnline = activeMachine
    ? isHubTarget
      ? hub.hub.connected
      : activeMachine.online && (machineState ? machineState.online : true)
    : false;
  const isSupported = activeMachine
    ? isHubTarget
      ? true
      : !activeMachine.chained && (machineState ? machineState.supported : true)
    : false;
  const canWriteMachine = isOnline && isSupported && hub.hub.connected;

  // When a plugin detail is selected, render PluginDetailView.
  if (selectedPlugin && activeMachine) {
    return (
      <PluginDetailView
        machineId={activeMachine.id}
        machineName={activeMachine.name}
        plugin={selectedPlugin}
        canWrite={isOnline && isSupported}
        short={short}
        onBack={() => setSelectedPluginId(null)}
        initialSecretName={initial?.secretName}
        initialSecretError={initial?.secretError}
        initialApproval={initial?.approvalMode === "upgrade" ? initial.approval : undefined}
        initialApprovalExpired={initial?.approvalMode === "upgrade" ? initial.approvalExpired : undefined}
        initialRemoveOpen={initial?.removePluginOpen}
      />
    );
  }

  const handleRefresh = async () => {
    if (!machineId || refreshing || !hub.hub.connected) return;
    setRefreshing(true);
    setPageNotice(null);
    try {
      await transport.refreshPluginState(machineId);
      setPageNotice({ tone: "done", text: `已刷新 ${isHubTarget ? FIRELINK_LABEL : machineName} 的插件目录` });
    } catch (e) {
      setPageNotice({ tone: "error", text: failureText("没刷新成", e) });
    } finally {
      setRefreshing(false);
    }
  };

  const resetAddSourceForm = () => {
    setSourceKind("git");
    setSourceName("");
    setSourceUrl("");
    setSourcePath("");
    setSourceRef("main");
    setSourceTrust("ask");
    setSourceCommits("");
    setAddSourceError(null);
  };

  const handleAddSource = async (event: FormEvent) => {
    event.preventDefault();
    if (!machineId || !canWriteMachine || addSourceBusy) return;
    const commits = sourceCommits
      .split(/[\s,]+/u)
      .map((s) => s.trim())
      .filter(Boolean);
    const candidate: PluginSourceView = {
      name: sourceName.trim(),
      kind: sourceKind,
      url: sourceKind === "git" ? sourceUrl.trim() : "",
      path: sourceKind === "dir" ? sourcePath.trim() : "",
      ref: sourceKind === "git" ? sourceRef.trim() || "main" : "",
      trust: sourceKind === "dir" ? "ask" : sourceTrust,
      commits: sourceKind === "git" && sourceTrust === "pinned" ? commits : [],
    };
    const err = validateSourceInput(candidate);
    if (err) {
      setAddSourceError(err);
      return;
    }
    setAddSourceBusy(true);
    setAddSourceError(null);
    try {
      await transport.addPluginSource(machineId, candidate);
      setAddSourceOpen(false);
      resetAddSourceForm();
      setPageNotice({ tone: "done", text: `已添加来源 ${candidate.name}` });
      void loadAuditFirst();
    } catch (e) {
      setAddSourceError(failureText("没添加成", e));
    } finally {
      setAddSourceBusy(false);
    }
  };

  const handleRemoveSource = async (source: PluginSourceView) => {
    if (!machineId) return;
    try {
      await transport.removePluginSource(machineId, source.name);
      setPageNotice({ tone: "done", text: `已移除来源 ${source.name}` });
      void loadAuditFirst();
    } catch (e) {
      setPageNotice({ tone: "error", text: failureText("没移除成", e) });
    }
  };

  const handleStartInstall = async (manifest: PluginManifestView) => {
    if (!machineId || !availableSource || !canWriteMachine || installingId) return;
    setInstallingId(manifest.pluginId);
    setAvailableError(null);
    try {
      const result = await transport.installPlugin(machineId, manifest.pluginId, availableSource);
      if (result.kind === "approval") {
        // Close available sheet first so we never stack two sheets (ui-guidelines 8.3).
        setAvailableSource(null);
        setInstallApproval({
          machineId,
          pluginId: manifest.pluginId,
          source: availableSource,
          approval: result.approval,
          expiredReason: null,
        });
      } else {
        setAvailableSource(null);
        setPageNotice({ tone: "done", text: `已安装 ${manifest.pluginId}` });
        void loadAuditFirst();
      }
    } catch (e) {
      setAvailableError(failureText("没拉到安装预览", e));
    } finally {
      setInstallingId(null);
    }
  };

  const installedIds = new Set((machineState?.installed ?? []).map((p) => p.manifest.pluginId));
  const machineNameById = new Map(machines.map((m) => [m.id, m.name]));

  return (
    <SubPage title="插件" onBack={onBack} short={short}>
      <div className="flex flex-col gap-4">
        {!hub.hub.connected ? (
          <Notice tone="warning">没连上 Firelink，当前只读展示缓存的插件目录。</Notice>
        ) : null}

        {pendingApprovals.length > 0 ? (
          <section aria-label="待批准的 Firelink 插件调用" className="flex flex-col gap-2">
            {pendingApprovals.map((item) => (
              <HubPluginApprovalCard
                key={item.id}
                approval={item}
                onLost={(text) => setPageNotice({ tone: "warning", text })}
              />
            ))}
          </section>
        ) : null}

        {machines.length === 0 ? (
          <EmptyState title="还没有连上电脑" detail="先在电脑上配对并启动 bonfire，之后就可以在这里管理插件。" />
        ) : (
          <>
            {/* Machine switcher / header */}
            <section aria-label="选择电脑" className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <SectionHeader inset title="电脑" />
                {isOnline && isSupported ? (
                  <IconButton
                    size="sm"
                    icon={RetryIcon}
                    label="刷新插件目录"
                    busy={refreshing}
                    disabled={!hub.hub.connected}
                    onClick={() => void handleRefresh()}
                  />
                ) : null}
              </div>
              <div className="flex flex-wrap gap-2">
                {machines.map((m) => {
                  const selected = m.id === machineId;
                  return (
                    <button
                      key={m.id}
                      type="button"
                      aria-pressed={selected}
                      onClick={() => {
                        setSelectedMachineId(m.id);
                        setSelectedPluginId(null);
                        setPageNotice(null);
                      }}
                      className={cn(
                        "flex min-h-9 cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-sm transition-colors duration-fast outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus",
                        selected
                          ? "border-border-strong bg-selected font-medium text-text"
                          : "border-border bg-surface text-secondary hover:bg-hover hover:text-text",
                      )}
                    >
                      {m.hub ? <BonfireMark size="sm" /> : <ComputerIcon aria-hidden className="size-3.5 shrink-0" />}
                      <span className="truncate">{m.name}</span>
                      <span className="text-xs">
                        <StateLabel tone={m.online ? "new" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>
                      </span>
                    </button>
                  );
                })}
              </div>
            </section>

            {pageNotice ? (
              <Notice tone={pageNotice.tone} onDismiss={() => setPageNotice(null)}>
                {pageNotice.text}
              </Notice>
            ) : null}

            {/* Offline or unsupported machine states (Firelink uses the hub disconnect notice). */}
            {!isHubTarget && !isOnline ? (
              <Notice tone="info">这台电脑离线了，连上后才能管理插件。</Notice>
            ) : !isHubTarget && !isSupported ? (
              <Notice tone="info">这台电脑不支持远程管理插件（需升级本机 bonfire，且不支持串联 Firelink 里的电脑）。</Notice>
            ) : (
              <>
                {/* Machine-level problems */}
                {machineState && machineState.problems.length > 0 ? (
                  <div className="flex flex-col gap-2">
                    {[...new Set(machineState.problems)].map((problem) => (
                      <Notice key={problem} tone="warning">
                        {problem}
                      </Notice>
                    ))}
                  </div>
                ) : null}

                {/* Installed plugins */}
                <section aria-label="已安装插件" className="flex flex-col gap-2">
                  <SectionHeader inset title="已安装" />
                  {!machineState ? (
                    <Card>
                      <p className="py-4 text-center text-sm text-secondary">正在同步 {machineName} 的插件目录…</p>
                    </Card>
                  ) : machineState.installed.length === 0 ? (
                    <EmptyState
                      title={isHubTarget ? "Firelink 还没装插件" : "这台电脑还没装插件"}
                      detail={
                        machineState.sources.length > 0
                          ? "可以从下方已配置的来源里浏览并安装插件。"
                          : "先添加一个插件来源，再从来源里浏览并安装插件。"
                      }
                      action={
                        machineState.sources.length > 0 ? (
                          <Button
                            variant="secondary"
                            size="sm"
                            disabled={!canWriteMachine}
                            onClick={() => {
                              const first = machineState.sources[0];
                              if (first) void openAvailable(first.name);
                            }}
                          >
                            浏览可用插件
                          </Button>
                        ) : (
                          <Button
                            variant="secondary"
                            size="sm"
                            disabled={!canWriteMachine}
                            onClick={() => {
                              resetAddSourceForm();
                              setAddSourceOpen(true);
                            }}
                          >
                            添加来源
                          </Button>
                        )
                      }
                    />
                  ) : (
                    <Card padding="none">
                      <ul className="divide-y divide-border">
                        {machineState.installed.map((item) => {
                          const m = item.manifest;
                          const commitShort = shortCommit(m.commit);
                          const mcpSummary = m.mcpServers
                            .map((srv) => `${srv.name}（${srv.roles.map(pluginRoleLabel).join("、")}）`)
                            .join(" · ");
                          return (
                            <li key={m.pluginId} className="flex flex-col">
                              <button
                                type="button"
                                aria-label={`打开插件 ${m.pluginId}`}
                                onClick={() => setSelectedPluginId(m.pluginId)}
                                className="flex min-h-12 w-full cursor-pointer items-center gap-3 px-4 py-3 text-left transition-colors duration-fast outline-none hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
                              >
                                <Glyph icon={PluginIcon} />
                                <div className="min-w-0 flex-1">
                                  <div className="flex flex-wrap items-center gap-2">
                                    <code className="font-mono text-sm font-medium text-text">{m.pluginId}</code>
                                    {m.version ? (
                                      <code className="rounded-md bg-surface-sunken px-1.5 py-0.5 font-mono text-xs text-secondary">
                                        {m.version}
                                      </code>
                                    ) : null}
                                    {commitShort ? (
                                      <code className="font-mono text-xs text-secondary">{commitShort}</code>
                                    ) : null}
                                  </div>
                                  <p className="mt-0.5 truncate text-xs text-secondary">
                                    {m.source ? (
                                      <>
                                        来源 <code className="font-mono">{m.source}</code>
                                      </>
                                    ) : null}
                                    {m.source && m.provides.length > 0 ? " · " : null}
                                    {m.provides.length > 0 ? m.provides.map(pluginProvideLabel).join("、") : null}
                                  </p>
                                  {mcpSummary ? (
                                    <p className="mt-0.5 truncate text-xs text-secondary">
                                      MCP：<span className="font-mono">{mcpSummary}</span>
                                    </p>
                                  ) : null}
                                </div>
                                <ForwardIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
                              </button>
                              {item.problems.length > 0 ? (
                                <div className="flex flex-col gap-1.5 px-4 pb-3">
                                  {[...new Set(item.problems)].map((problem) => (
                                    <Notice key={`${m.pluginId}-${problem}`} tone="warning">
                                      {problem}
                                    </Notice>
                                  ))}
                                </div>
                              ) : null}
                            </li>
                          );
                        })}
                      </ul>
                    </Card>
                  )}
                </section>

                {/* Sources per machine */}
                <section aria-label="插件来源" className="flex flex-col gap-2">
                  <div className="flex items-center justify-between gap-2">
                    <SectionHeader inset title="来源" />
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={!canWriteMachine}
                      onClick={() => {
                        resetAddSourceForm();
                        setAddSourceOpen(true);
                      }}
                    >
                      <AddIcon aria-hidden />
                      添加来源
                    </Button>
                  </div>
                  {!machineState || machineState.sources.length === 0 ? (
                    <Card>
                      <p className="text-sm text-secondary">还没有配置插件来源。添加来源后就能查看并安装里面的插件。</p>
                    </Card>
                  ) : (
                    <Card padding="none">
                      <ul className="divide-y divide-border">
                        {machineState.sources.map((src) => {
                          const trustLabel =
                            src.trust === "pinned" ? `固定提交（${src.commits.length} 个）` : "每次确认";
                          return (
                            <li key={src.name} className="flex items-center gap-2 pr-2">
                              <button
                                type="button"
                                aria-label={`查看来源 ${src.name} 的可用插件`}
                                onClick={() => void openAvailable(src.name)}
                                className="flex min-h-12 min-w-0 flex-1 cursor-pointer flex-col gap-0.5 py-3 pl-4 text-left transition-colors duration-fast outline-none hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
                              >
                                <div className="flex flex-wrap items-center gap-2">
                                  <code className="font-mono text-sm font-medium text-text">{src.name}</code>
                                  <span className="rounded-md bg-surface-sunken px-1.5 py-0.5 text-xs text-secondary">
                                    {src.kind === "dir" ? "本机目录" : "git"}
                                  </span>
                                  {src.kind === "git" && src.ref ? (
                                    <code className="font-mono text-xs text-secondary">{src.ref}</code>
                                  ) : null}
                                  <span className="text-xs text-secondary">{trustLabel}</span>
                                </div>
                                <code className="truncate font-mono text-xs text-secondary select-text">
                                  {src.kind === "dir" ? src.path : src.url}
                                </code>
                              </button>
                              <Menu trigger={<IconButton size="sm" icon={MoreIcon} label={`来源 ${src.name} 的更多操作`} noTooltip />}>
                                <MenuItem icon={PluginIcon} onSelect={() => void openAvailable(src.name)}>
                                  查看可用插件
                                </MenuItem>
                                <MenuItem icon={DeleteIcon} danger disabled={!canWriteMachine} onSelect={() => setRemovingSource(src)}>
                                  移除来源
                                </MenuItem>
                              </Menu>
                            </li>
                          );
                        })}
                      </ul>
                    </Card>
                  )}
                </section>
              </>
            )}

            {/* Paged audit log */}
            <section aria-label="插件审计记录" className="flex flex-col gap-2 pt-2">
              <div className="flex items-center justify-between gap-2">
                <SectionHeader inset title="审计" />
                <IconButton
                  size="sm"
                  icon={RetryIcon}
                  label="刷新审计记录"
                  busy={auditLoading}
                  disabled={!hub.hub.connected}
                  onClick={() => void loadAuditFirst()}
                />
              </div>
              {auditError ? (
                <Notice tone="error" onRetry={() => void loadAuditFirst()} retryLabel="重试加载审计记录">
                  {auditError}
                </Notice>
              ) : null}
              {!auditLoaded && auditLoading ? (
                <Card>
                  <p className="py-4 text-center text-sm text-secondary">正在加载审计记录…</p>
                </Card>
              ) : auditEntries.length === 0 ? (
                <Card>
                  <p className="text-sm text-secondary">还没有插件操作记录。</p>
                </Card>
              ) : (
                <Card padding="none">
                  <ul className="divide-y divide-border">
                    {auditEntries.map((entry) => {
                      const auditSource = pluginSourceLabel(entry.hub, entry.machineId, machineNameById.get(entry.machineId));
                      const failed = entry.result !== "ok" && entry.result !== "confirmation_required";
                      const hubEntry = Boolean(entry.hub) || isHubPluginTarget(entry.machineId);
                      return (
                        <li key={entry.id} className="flex flex-col gap-1 px-4 py-2">
                          <div className="flex items-center justify-between gap-2">
                            <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-sm">
                              <span className="font-medium text-text">{pluginAuditActionLabel(entry.action)}</span>
                              {entry.pluginId ? <code className="font-mono text-xs text-text">{entry.pluginId}</code> : null}
                              <span className={failed ? "text-xs text-danger" : "text-xs text-secondary"}>
                                {pluginAuditResultLabel(entry.result)}
                              </span>
                            </div>
                            <span className="shrink-0 font-mono text-xs text-secondary tabular-nums">
                              {rowTime(entry.tsMs, hub.now)}
                            </span>
                          </div>
                          <p className="truncate text-xs text-secondary">
                            {auditSource ? (
                              hubEntry ? (
                                <>来源 {auditSource}</>
                              ) : (
                                <>
                                  电脑 <code className="font-mono">{auditSource}</code>
                                </>
                              )
                            ) : null}
                            {auditSource && entry.deviceId ? " · " : null}
                            {entry.deviceId ? (
                              <>
                                设备 <code className="font-mono">{entry.deviceId}</code>
                              </>
                            ) : null}
                          </p>
                        </li>
                      );
                    })}
                  </ul>
                  {auditNextBeforeId > 0 ? (
                    <div className="flex justify-center border-t border-border p-3">
                      <Button size="sm" variant="secondary" busy={auditLoadingMore} disabled={!hub.hub.connected} onClick={() => void loadAuditMore()}>
                        加载更多
                      </Button>
                    </div>
                  ) : null}
                </Card>
              )}
            </section>
          </>
        )}
      </div>

      {/* Add source sheet */}
      <Sheet
        open={addSourceOpen}
        onOpenChange={(next) => {
          if (addSourceBusy) return;
          setAddSourceOpen(next);
          if (!next) resetAddSourceForm();
        }}
        title="添加来源"
      >
        <form className="flex flex-col gap-3" onSubmit={(e) => void handleAddSource(e)}>
          <Tabs
            label="来源类型"
            value={sourceKind}
            onChange={(next) => {
              setSourceKind(next);
              setAddSourceError(null);
            }}
            items={[
              { value: "git", label: "git 仓库" },
              { value: "dir", label: "本机目录" },
            ]}
          />
          <div className="flex flex-col gap-1">
            <label htmlFor="plugin-src-name" className="text-xs text-secondary">
              名称（小写字母、数字和短横线）
            </label>
            <input
              id="plugin-src-name"
              type="text"
              value={sourceName}
              disabled={addSourceBusy}
              placeholder="internal"
              onChange={(e) => {
                setSourceName(e.target.value);
                setAddSourceError(null);
              }}
              className="h-9 w-full rounded-lg border border-border bg-surface-sunken px-3 font-mono text-sm text-text outline-none focus:border-border-strong"
            />
          </div>
          {sourceKind === "git" ? (
            <>
              <div className="flex flex-col gap-1">
                <label htmlFor="plugin-src-url" className="text-xs text-secondary">
                  仓库地址
                </label>
                <input
                  id="plugin-src-url"
                  type="text"
                  value={sourceUrl}
                  disabled={addSourceBusy}
                  placeholder="https://example.com/team/plugins.git"
                  onChange={(e) => {
                    setSourceUrl(e.target.value);
                    setAddSourceError(null);
                  }}
                  className="h-9 w-full rounded-lg border border-border bg-surface-sunken px-3 font-mono text-sm text-text outline-none focus:border-border-strong"
                />
              </div>
              <div className="flex flex-col gap-1">
                <label htmlFor="plugin-src-ref" className="text-xs text-secondary">
                  分支或标签
                </label>
                <input
                  id="plugin-src-ref"
                  type="text"
                  value={sourceRef}
                  disabled={addSourceBusy}
                  placeholder="main"
                  onChange={(e) => {
                    setSourceRef(e.target.value);
                    setAddSourceError(null);
                  }}
                  className="h-9 w-full rounded-lg border border-border bg-surface-sunken px-3 font-mono text-sm text-text outline-none focus:border-border-strong"
                />
              </div>
              <div className="flex flex-col gap-1">
                <span className="text-xs text-secondary">信任策略</span>
                <Tabs
                  label="信任策略"
                  value={sourceTrust}
                  onChange={(next) => {
                    setSourceTrust(next);
                    setAddSourceError(null);
                  }}
                  items={[
                    { value: "ask", label: "每次确认" },
                    { value: "pinned", label: "固定提交" },
                  ]}
                />
              </div>
              {sourceTrust === "pinned" ? (
                <div className="flex flex-col gap-1">
                  <label htmlFor="plugin-src-commits" className="text-xs text-secondary">
                    允许的完整提交号（每行一个，40 或 64 位十六进制）
                  </label>
                  <textarea
                    id="plugin-src-commits"
                    rows={3}
                    value={sourceCommits}
                    disabled={addSourceBusy}
                    placeholder="0123456789abcdef0123456789abcdef01234567"
                    onChange={(e) => {
                      setSourceCommits(e.target.value);
                      setAddSourceError(null);
                    }}
                    className="w-full rounded-lg border border-border bg-surface-sunken p-2 font-mono text-xs text-text outline-none focus:border-border-strong"
                  />
                </div>
              ) : null}
            </>
          ) : (
            <div className="flex flex-col gap-1">
              <label htmlFor="plugin-src-path" className="text-xs text-secondary">
                本机目录绝对路径
              </label>
              <input
                id="plugin-src-path"
                type="text"
                value={sourcePath}
                disabled={addSourceBusy}
                placeholder="/opt/local-plugins"
                onChange={(e) => {
                  setSourcePath(e.target.value);
                  setAddSourceError(null);
                }}
                className="h-9 w-full rounded-lg border border-border bg-surface-sunken px-3 font-mono text-sm text-text outline-none focus:border-border-strong"
              />
              <p className="text-xs text-secondary">本机目录来源固定使用每次确认策略。</p>
            </div>
          )}
          {addSourceError ? (
            <Notice tone="error" onDismiss={() => setAddSourceError(null)}>
              {addSourceError}
            </Notice>
          ) : null}
          <div className="flex justify-end gap-2 pt-2">
            <Button
              variant="ghost"
              disabled={addSourceBusy}
              onClick={() => {
                setAddSourceOpen(false);
                resetAddSourceForm();
              }}
            >
              取消
            </Button>
            <Button type="submit" variant="primary" busy={addSourceBusy} disabled={!canWriteMachine}>
              保存来源
            </Button>
          </div>
        </form>
      </Sheet>

      {/* Available plugins in a source sheet */}
      <Sheet
        open={Boolean(availableSource)}
        onOpenChange={(next) => {
          if (installingId) return;
          if (!next) {
            setAvailableSource(null);
            setAvailableError(null);
          }
        }}
        title={availableSource ? `来源 ${availableSource}` : "可用插件"}
      >
        <div className="flex flex-col gap-3">
          {availableError ? (
            <Notice
              tone="error"
              onRetry={availableSource ? () => void openAvailable(availableSource) : undefined}
              retryLabel="重试拉取可用插件"
            >
              {availableError}
            </Notice>
          ) : null}
          {availableLoading ? (
            <p className="py-6 text-center text-sm text-secondary">正在读取可用插件…</p>
          ) : availableList.length === 0 && !availableError ? (
            <EmptyState title="这个来源里没有可用插件" detail="确认来源根目录包含插件清单后重试。" />
          ) : (
            <ul className="flex flex-col gap-2">
              {availableList.map((candidate) => {
                const already = installedIds.has(candidate.pluginId);
                const commitShort = shortCommit(candidate.commit);
                return (
                  <li key={candidate.pluginId} className="flex flex-col gap-2 rounded-lg border border-border bg-surface p-3">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <code className="font-mono text-sm font-medium text-text">{candidate.pluginId}</code>
                          {candidate.version ? (
                            <code className="rounded-md bg-surface-sunken px-1.5 py-0.5 font-mono text-xs text-secondary">
                              {candidate.version}
                            </code>
                          ) : null}
                          {commitShort ? <code className="font-mono text-xs text-secondary">{commitShort}</code> : null}
                        </div>
                        {candidate.description ? <p className="mt-1 text-xs text-secondary">{candidate.description}</p> : null}
                        {candidate.provides.length > 0 ? (
                          <p className="mt-1 text-xs text-secondary">
                            扩展点：{candidate.provides.map(pluginProvideLabel).join("、")}
                          </p>
                        ) : null}
                        {candidate.mcpServers.length > 0 ? (
                          <p className="mt-0.5 text-xs text-secondary">
                            MCP：
                            <span className="font-mono">
                              {candidate.mcpServers
                                .map((srv) => `${srv.name}（${srv.roles.map(pluginRoleLabel).join("、")}）`)
                                .join(" · ")}
                            </span>
                          </p>
                        ) : null}
                      </div>
                      {already ? (
                        <span className="shrink-0 rounded-md bg-surface-sunken px-2 py-1 text-xs text-secondary">已安装</span>
                      ) : (
                        <Button
                          size="sm"
                          variant="secondary"
                          busy={installingId === candidate.pluginId}
                          disabled={!canWriteMachine || (installingId !== null && installingId !== candidate.pluginId)}
                          onClick={() => void handleStartInstall(candidate)}
                        >
                          安装
                        </Button>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </Sheet>

      {/* Install preview confirmation sheet */}
      <PluginApprovalSheet
        open={Boolean(installApproval)}
        mode="install"
        approval={installApproval?.approval ?? null}
        initialExpiredReason={installApproval?.expiredReason ?? null}
        onOpenChange={(next) => {
          if (!next) setInstallApproval(null);
        }}
        onConfirm={async (token) => {
          if (!installApproval) return;
          await transport.installPlugin(installApproval.machineId, installApproval.pluginId, installApproval.source, token);
          setPageNotice({ tone: "done", text: `已安装 ${installApproval.pluginId}` });
          void loadAuditFirst();
        }}
        onRePreview={async () => {
          if (!installApproval) return null;
          const res = await transport.installPlugin(installApproval.machineId, installApproval.pluginId, installApproval.source);
          if (res.kind === "approval") {
            setInstallApproval((cur) => (cur ? { ...cur, approval: res.approval, expiredReason: null } : null));
            return res.approval;
          }
          setPageNotice({ tone: "done", text: `已安装 ${installApproval.pluginId}` });
          void loadAuditFirst();
          return null;
        }}
      />

      {/* Remove source confirm dialog (ui-guidelines 6.1, 6.3) */}
      <ConfirmDialog
        open={Boolean(removingSource)}
        onOpenChange={(next) => {
          if (!next) setRemovingSource(null);
        }}
        title={removingSource ? `移除来源「${removingSource.name}」？` : "移除来源？"}
        description="已安装的插件会继续运行，但之后无法再从这个来源升级。"
        confirmLabel="移除来源"
        onConfirm={async () => {
          if (removingSource) await handleRemoveSource(removingSource);
        }}
      />
    </SubPage>
  );
}
