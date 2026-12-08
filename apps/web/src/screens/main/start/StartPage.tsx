import { useEffect, useMemo, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { modelName } from "@/model/format";
import { failureText, type LauncherOption } from "@/model/transport";
import type { AgentKind } from "@/model/types";
import { permissionModeName } from "@/model/words";
import { useActiveSpace, useSpaceDraft } from "@/spaces";
import { BackButton } from "@/ui/BackButton";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { Composer, type ComposerHandle } from "@/ui/Composer";
import type { ComposerAttachment } from "@/ui/ComposerAttachments";
import { EmptyState } from "@/ui/EmptyState";
import { ComputerIcon, ExpandIcon, SubagentIcon, TeamIcon, TerminalIcon } from "@/ui/icons";
import { Menu, MenuChoices } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Pill } from "@/ui/Pill";
import { Tabs } from "@/ui/Tabs";

import "../layoutH/safeArea.css";
import { ProjectPicker } from "./ProjectPicker";
import {
  DANGEROUS_PERMISSION_MODES,
  launcherDisplayName,
  normalizeAgentKind,
  pickInitialTarget,
  projectSubtitleForMode,
  runningMainCheckoutLeader,
  startAgentSpec,
  startProjectTargets,
  type StartProjectTarget,
} from "./startModel";
import {
  agentMachineKey,
  initialWorktreeForProject,
  loadStartPrefs,
  recordRecentProject,
  rememberAgentChoice,
  rememberProjectRole,
  rememberProjectWorktree,
  saveStartPrefs,
  worktreeAfterRoleSwitch,
  type StartPrefs,
  type StartRole,
} from "./startPrefs";
import { WorktreeControl } from "./WorktreeControl";
import { DEFAULT_BASE_BRANCH, firstSentenceTitle, sanitizeBranchName, worktreePath, worktreeSlug } from "./worktreeSlug";

export interface StartPageSeed {
  projectId?: string;
  machineId?: string;
  role?: StartRole;
  /** Preview/gallery helper: open the 电脑·项目 picker on mount. */
  openProjectPicker?: boolean;
  /** Preview/gallery helper: seed the first message so the worktree slug shows at once. */
  initialDraft?: string;
  /** Preview/gallery helper: override initial worktree state. */
  initialWorktree?: boolean;
}

const FALLBACK_LAUNCHERS: LauncherOption[] = [
  { name: "claude-code", agent: "claude", description: "Claude Code" },
  { name: "codex", agent: "codex", description: "Codex" },
  { name: "agy", agent: "agy", description: "Agy" },
];

const ROLE_ITEMS: ReadonlyArray<{ value: StartRole; label: string }> = [
  { value: "leader", label: "Leader" },
  { value: "session", label: "会话" },
];

/**
 * Unified start page (开始页, Phase 1 interactive mockup):
 * - Single page with segmented role switch 「Leader ｜ 会话」
 * - Desktop (Layout I): centered column inside the main area; pill row above composer
 *   in fixed order: 电脑·项目, role, agent, Model, Effort, Permissions, worktree
 * - Phone / Fold (Layout H): heading in upper space + stacked picker rows (电脑·项目,
 *   role, agent) + Model/Effort/Permissions/worktree pills + composer at bottom
 */
export function StartPage(props: {
  layout: "desktop" | "phone" | "fold";
  seed?: StartPageSeed;
  backLabel?: string;
  onBack?: () => void;
  onStarted: (sessionId: string) => void;
  onOpenAddProject?: () => void;
}) {
  const seedKey = `${props.seed?.projectId ?? ""}|${props.seed?.machineId ?? ""}|${props.seed?.role ?? ""}`;
  return <StartPageInner key={seedKey} {...props} />;
}

function StartPageInner({
  layout,
  seed,
  backLabel = "Bonfire",
  onBack,
  onStarted,
  onOpenAddProject,
}: {
  layout: "desktop" | "phone" | "fold";
  seed?: StartPageSeed;
  backLabel?: string;
  onBack?: () => void;
  onStarted: (sessionId: string) => void;
  onOpenAddProject?: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const activeSpace = useActiveSpace();
  const spaceId = activeSpace?.id ?? "default";

  const targets = useMemo(() => startProjectTargets(hub, localMachine), [hub, localMachine]);
  const [prefs, setPrefs] = useState<StartPrefs>(() => loadStartPrefs(spaceId));

  const updatePrefs = (updater: (prev: StartPrefs) => StartPrefs) => {
    setPrefs((prev) => {
      const next = updater(prev);
      saveStartPrefs(spaceId, next);
      return next;
    });
  };

  const initialTarget = useMemo(
    () =>
      pickInitialTarget(targets, {
        projectId: seed?.projectId,
        machineId: seed?.machineId,
        lastProjectKey: prefs.lastProjectKey,
        recentProjects: prefs.recentProjects,
      }),
    [prefs.lastProjectKey, prefs.recentProjects, seed?.machineId, seed?.projectId, targets],
  );

  const [selectedKey, setSelectedKey] = useState<string>(() => initialTarget?.key ?? "");
  const target: StartProjectTarget | undefined =
    targets.find((item) => item.key === selectedKey) ?? initialTarget;

  const projectKey = target?.key ?? "none";

  const [role, setRole] = useState<StartRole>(() => {
    if (seed?.role) return seed.role;
    if (initialTarget && prefs.roleByProject[initialTarget.key]) return prefs.roleByProject[initialTarget.key]!;
    return "leader";
  });

  const [worktreeOn, setWorktreeOn] = useState<boolean>(() => {
    if (seed?.initialWorktree !== undefined) return Boolean(initialTarget?.isGit && seed.initialWorktree);
    if (!initialTarget) return false;
    return initialWorktreeForProject({
      role: seed?.role ?? prefs.roleByProject[initialTarget.key] ?? "leader",
      isGit: initialTarget.isGit,
      remembered: prefs.worktreeByProject[initialTarget.key],
      defaultOff: initialTarget.defaultWorktreeOff,
    });
  });

  const [branchOverride, setBranchOverride] = useState("");
  const [baseBranch, setBaseBranch] = useState(() => initialTarget?.branch || DEFAULT_BASE_BRANCH);
  const [pickerOpen, setPickerOpen] = useState(() => Boolean(seed?.openProjectPicker));

  // Per-project draft via shared space draft store (decision 4).
  const [spaceDraft, setSpaceDraft] = useSpaceDraft(`start:${projectKey}`);
  const [seededDraftApplied, setSeededDraftApplied] = useState(false);
  const effectiveDraft = !seededDraftApplied && !spaceDraft && seed?.initialDraft ? seed.initialDraft : spaceDraft;
  const setDraft = (next: string) => {
    if (!seededDraftApplied) setSeededDraftApplied(true);
    setSpaceDraft(next);
  };

  const [attachments, setAttachments] = useState<ComposerAttachment[]>([]);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const composerRef = useRef<ComposerHandle>(null);

  // Launchers loaded per selected computer/env.
  const [launchersState, setLaunchersState] = useState<{ key: string; list: LauncherOption[] }>({
    key: "",
    list: FALLBACK_LAUNCHERS,
  });
  const envRequestKey = target ? `${target.machineId}/${target.envId}` : "";

  useEffect(() => {
    if (!target || !target.online) return;
    let alive = true;
    void transport
      .listLaunchers(target.machineId, target.envId)
      .then((list) => {
        if (!alive) return;
        setLaunchersState({ key: envRequestKey, list: list.length > 0 ? list : FALLBACK_LAUNCHERS });
      })
      .catch(() => {
        if (!alive) return;
        setLaunchersState({ key: envRequestKey, list: FALLBACK_LAUNCHERS });
      });
    return () => {
      alive = false;
    };
  }, [envRequestKey, target, transport]);

  const launchers = launchersState.key === envRequestKey ? launchersState.list : FALLBACK_LAUNCHERS;
  const machineKey = target?.machineKey ?? "default";

  const [selectedLauncherName, setSelectedLauncherName] = useState<string>(() => prefs.launcherByMachine[machineKey] ?? "");
  const activeLauncher =
    launchers.find((l) => l.name === selectedLauncherName)
    ?? launchers.find((l) => l.name === prefs.launcherByMachine[machineKey])
    ?? launchers[0]
    ?? FALLBACK_LAUNCHERS[0]!;

  const activeAgent: AgentKind = normalizeAgentKind(activeLauncher.agent || activeLauncher.name);
  const agentSpec = startAgentSpec(activeAgent);
  const rememberedAgent = prefs.agentByMachine[agentMachineKey(machineKey, activeAgent)];

  const [modelOverride, setModelOverride] = useState<string | undefined>();
  const [effortOverride, setEffortOverride] = useState<string | undefined>();
  const [permOverride, setPermOverride] = useState<string | undefined>();

  const model = (modelOverride && agentSpec.models.includes(modelOverride) ? modelOverride : undefined)
    ?? (rememberedAgent?.model && agentSpec.models.includes(rememberedAgent.model) ? rememberedAgent.model : undefined)
    ?? agentSpec.models[0]
    ?? "";

  const effort = agentSpec.efforts.length === 0
    ? ""
    : (effortOverride && agentSpec.efforts.includes(effortOverride) ? effortOverride : undefined)
      ?? (rememberedAgent?.effort && agentSpec.efforts.includes(rememberedAgent.effort) ? rememberedAgent.effort : undefined)
      ?? agentSpec.efforts[Math.min(2, agentSpec.efforts.length - 1)]
      ?? agentSpec.efforts[0]
      ?? "";

  const permissionMode = agentSpec.permissionModes.length === 0
    ? ""
    : (permOverride && agentSpec.permissionModes.includes(permOverride) ? permOverride : undefined)
      ?? (rememberedAgent?.permissionMode && agentSpec.permissionModes.includes(rememberedAgent.permissionMode) ? rememberedAgent.permissionMode : undefined)
      ?? agentSpec.permissionModes[0]
      ?? "";

  const handleSelectProject = (next: StartProjectTarget) => {
    setSelectedKey(next.key);
    setError(null);
    setBranchOverride("");
    setBaseBranch(next.branch || DEFAULT_BASE_BRANCH);
    const nextRole = prefs.roleByProject[next.key] ?? role;
    setRole(nextRole);
    setWorktreeOn(
      initialWorktreeForProject({
        role: nextRole,
        isGit: next.isGit,
        remembered: prefs.worktreeByProject[next.key],
        defaultOff: next.defaultWorktreeOff,
      }),
    );
    setModelOverride(undefined);
    setEffortOverride(undefined);
    setPermOverride(undefined);
    setSelectedLauncherName(prefs.launcherByMachine[next.machineKey] ?? "");
    updatePrefs((prev) => recordRecentProject(prev, next.key));
  };

  const handleRoleChange = (nextRole: StartRole) => {
    setRole(nextRole);
    setError(null);
    if (target) {
      setWorktreeOn(
        worktreeAfterRoleSwitch({
          nextRole,
          isGit: target.isGit,
          remembered: prefs.worktreeByProject[target.key],
          defaultOff: target.defaultWorktreeOff,
        }),
      );
      updatePrefs((prev) => rememberProjectRole(prev, target.key, nextRole));
    }
  };

  const handleLauncherChange = (name: string) => {
    setSelectedLauncherName(name);
    setModelOverride(undefined);
    setEffortOverride(undefined);
    setPermOverride(undefined);
    const picked = launchers.find((l) => l.name === name);
    const nextAgent = normalizeAgentKind(picked?.agent || name);
    updatePrefs((prev) => rememberAgentChoice(prev, machineKey, nextAgent, {}, name));
  };

  const handleModelChange = (nextModel: string) => {
    setModelOverride(nextModel);
    updatePrefs((prev) => rememberAgentChoice(prev, machineKey, activeAgent, { model: nextModel }, activeLauncher.name));
  };

  const handleEffortChange = (nextEffort: string) => {
    setEffortOverride(nextEffort);
    updatePrefs((prev) => rememberAgentChoice(prev, machineKey, activeAgent, { effort: nextEffort }, activeLauncher.name));
  };

  const handlePermissionChange = (nextMode: string) => {
    setPermOverride(nextMode);
    updatePrefs((prev) => rememberAgentChoice(prev, machineKey, activeAgent, { permissionMode: nextMode }, activeLauncher.name));
  };

  const handleWorktreeToggle = (next: boolean) => {
    if (!target?.isGit) return;
    setWorktreeOn(next);
    updatePrefs((prev) => rememberProjectWorktree(prev, target.key, next));
  };

  const autoSlug = worktreeSlug(effectiveDraft, { role, now: hub.now });
  const resolvedBranch = sanitizeBranchName(branchOverride) || autoSlug;

  const mainCheckoutLeader = target ? runningMainCheckoutLeader(hub, target) : undefined;
  const showMainCheckoutWarning = Boolean(role === "leader" && !worktreeOn && mainCheckoutLeader);

  const handleAddFiles = (files: File[]) => {
    const added: ComposerAttachment[] = files.map((file, idx) => ({
      id: `att-${Date.now()}-${idx}-${file.name}`,
      name: file.name,
      size: file.size,
      previewUrl: file.type.startsWith("image/") ? URL.createObjectURL(file) : undefined,
      state: "done",
    }));
    setAttachments((prev) => [...prev, ...added]);
  };

  const handleRemoveAttachment = (id: string) => {
    setAttachments((prev) => prev.filter((item) => item.id !== id));
  };

  const handleSend = (text: string) => {
    if (!target || sending) return false;
    if (!target.online) {
      setError(`${target.machineLabel} 现在不在线，等它上线后再启动。`);
      return false;
    }
    const cleanText = text.trim();
    const promptText = cleanText || (attachments.length > 0 ? `发送了 ${attachments.length} 个附件` : "");
    if (!promptText) return false;

    setSending(true);
    setError(null);

    const worktree = target.isGit && worktreeOn
      ? {
          branch: resolvedBranch,
          baseBranch,
          dir: worktreePath(target.dir, resolvedBranch),
        }
      : undefined;

    const payload = {
      machineId: target.machineId,
      envId: target.envId,
      launcher: activeLauncher.name,
      cwd: target.dir,
      projectId: target.projectId,
      prompt: promptText,
      model,
      effort: effort || undefined,
      permissionMode: permissionMode || undefined,
      worktree,
    };

    updatePrefs((prev) => recordRecentProject(rememberProjectRole(prev, target.key, role), target.key));

    const startPromise = role === "leader" && transport.startLeader
      ? transport.startLeader({ ...payload, title: firstSentenceTitle(promptText, `${target.projectName} 任务`) })
      : transport.startSession(payload);

    void startPromise
      .then((session) => {
        setSpaceDraft("");
        setSeededDraftApplied(true);
        setAttachments([]);
        onStarted(session.id);
      })
      .catch((cause: unknown) => {
        setDraft(text);
        setError(failureText(role === "leader" ? "没开成 Leader" : "没开成会话", cause));
      })
      .finally(() => {
        setSending(false);
      });
  };

  if (targets.length === 0) {
    return (
      <div data-start-page={layout} className="flex h-full min-h-0 flex-col bg-bg">
        {layout === "phone" && onBack ? (
          <header data-safe-top="" className="flex h-11 shrink-0 items-center px-2">
            <BackButton label={backLabel} onClick={onBack} />
          </header>
        ) : null}
        <div className="grid min-h-0 flex-1 place-items-center px-4">
          <EmptyState
            icon={ComputerIcon}
            title="还没有可用的项目"
            detail="先添加一个项目文件夹，就能在这里直接开 Leader 或会话。"
            action={
              onOpenAddProject ? (
                <Button variant="primary" onClick={onOpenAddProject}>
                  添加项目
                </Button>
              ) : undefined
            }
          />
        </div>
      </div>
    );
  }

  const heading = target ? `在 ${target.projectName} 里做什么？` : "做什么？";
  const subtitle = projectSubtitleForMode(target, role);
  const placeholder = role === "leader" ? "说说要做的事，第一句会当成任务标题" : "输入首条消息";
  const sendLabel = role === "leader" ? "启动 Leader" : "启动会话";

  const agentPill = (
    <Pill
      label="Agent"
      menu={
        <MenuChoices
          label="Agent"
          value={activeLauncher.name}
          options={launchers.map((item) => ({
            value: item.name,
            label: launcherDisplayName(item),
          }))}
          onChange={handleLauncherChange}
        />
      }
    >
      {launcherDisplayName(activeLauncher)}
    </Pill>
  );

  const modelPill = model ? (
    <Pill
      label="模型"
      menu={
        <MenuChoices
          label="模型"
          value={model}
          options={agentSpec.models.map((item) => ({
            value: item,
            label: modelName(item),
          }))}
          onChange={handleModelChange}
        />
      }
    >
      {modelName(model)}
    </Pill>
  ) : null;

  const effortPill = effort ? (
    <Pill
      label="思考强度"
      menu={
        <MenuChoices
          label="思考强度"
          value={effort}
          options={agentSpec.efforts.map((item) => ({
            value: item,
            label: item,
          }))}
          onChange={handleEffortChange}
        />
      }
    >
      {effort}
    </Pill>
  ) : null;

  const permissionsPill = permissionMode ? (
    <Pill
      label="权限模式"
      tone={DANGEROUS_PERMISSION_MODES.has(permissionMode) ? "warning" : "default"}
      menu={
        <MenuChoices
          label="权限模式"
          value={permissionMode}
          options={agentSpec.permissionModes.map((item) => ({
            value: item,
            label: permissionModeName(item),
            warning: DANGEROUS_PERMISSION_MODES.has(item),
          }))}
          onChange={handlePermissionChange}
        />
      }
    >
      {permissionModeName(permissionMode)}
    </Pill>
  ) : null;

  const worktreePill = target ? (
    <WorktreeControl
      isGit={target.isGit}
      enabled={worktreeOn}
      onToggle={handleWorktreeToggle}
      branch={branchOverride}
      autoSlug={autoSlug}
      onBranchChange={setBranchOverride}
      baseBranch={baseBranch}
      branches={target.branches}
      onBaseBranchChange={setBaseBranch}
      repoDir={target.dir}
      side="top"
    />
  ) : null;

  const warningNotice = showMainCheckoutWarning && mainCheckoutLeader ? (
    <div data-start-main-warning="">
      <Notice
        tone="warning"
        live={false}
        action={
          target?.isGit ? (
            <Button type="button" size="sm" variant="secondary" onClick={() => handleWorktreeToggle(true)}>
              开 worktree
            </Button>
          ) : undefined
        }
      >
        {`Leader「${mainCheckoutLeader.brief?.goal || mainCheckoutLeader.title}」正在主目录里运行，不开 worktree 会共用同一份文件`}
      </Notice>
    </div>
  ) : null;

  const errorNotice = error ? (
    <Notice tone="error" onDismiss={() => setError(null)}>
      {error}
    </Notice>
  ) : null;

  const noticeSlot = errorNotice ?? warningNotice;
  const hasContent = effectiveDraft.trim().length > 0 || attachments.length > 0;
  const startSendBlocked = !target?.online
    ? `${target?.machineLabel ?? "电脑"}不在线`
    : !hasContent
      ? role === "leader"
        ? "说说要做的事，或添加图片/文件"
        : "输入首条消息，或添加图片/文件"
      : undefined;

  const composerNode = (
    <Composer
      ref={composerRef}
      value={effectiveDraft}
      onChange={setDraft}
      onSend={handleSend}
      placeholder={placeholder}
      sendLabel={sendLabel}
      sendBlocked={startSendBlocked}
      sending={sending}
      showPicker
      attachments={attachments}
      onAddFiles={handleAddFiles}
      onRemoveAttachment={handleRemoveAttachment}
      notice={noticeSlot}
    />
  );

  // Desktop (Layout I): centered column in main area, single pill row above composer.
  if (layout === "desktop") {
    return (
      <div data-start-page="desktop" className="flex h-full min-h-0 flex-col overflow-y-auto bg-bg px-6 py-8">
        <div className="mx-auto my-auto flex w-full max-w-chat flex-col gap-6 pb-8">
          <div className="flex flex-col gap-1.5">
            <h1 className="text-2xl font-medium text-text">{heading}</h1>
            <p className="text-sm text-secondary">{subtitle}</p>
          </div>

          <div className="flex flex-col gap-3">
            {/* Fixed order (decision 2): 电脑·项目, role, agent, Model, Effort, Permissions, worktree */}
            <div data-start-pill-row="" className="flex flex-wrap items-center gap-1.5">
              <ProjectPicker
                targets={targets}
                selected={target}
                recentKeys={prefs.recentProjects}
                open={pickerOpen}
                onOpenChange={setPickerOpen}
                onSelect={handleSelectProject}
                onAddFolder={onOpenAddProject}
                canBrowseLocal={Boolean(localMachine)}
                variant="pill"
                presentation="popover"
                side="bottom"
              />
              <Tabs
                label="启动模式"
                variant="segmented"
                value={role}
                onChange={handleRoleChange}
                items={ROLE_ITEMS}
              />
              {agentPill}
              {modelPill}
              {effortPill}
              {permissionsPill}
              {worktreePill}
            </div>

            {composerNode}
          </div>
        </div>
      </div>
    );
  }

  // Phone & Fold (Layout H): heading above, stacked picker rows + pills + composer at bottom.
  const isPhone = layout === "phone";
  return (
    <div data-start-page={layout} className="flex h-full min-h-0 flex-col bg-bg">
      {isPhone && onBack ? (
        <header data-safe-top="" className="flex h-11 shrink-0 items-center gap-2 px-2">
          <BackButton label={backLabel} onClick={onBack} />
        </header>
      ) : null}

      <div className="flex min-h-0 flex-1 flex-col justify-center overflow-y-auto px-4 py-4">
        <div className="mx-auto flex w-full max-w-chat flex-col gap-1.5 px-1">
          <h1 className={cn("font-medium text-text", isPhone ? "text-xl" : "text-2xl")}>{heading}</h1>
          <p className="text-sm text-secondary">{subtitle}</p>
        </div>
      </div>

      <div
        data-safe-composer={isPhone ? "" : undefined}
        className={cn(
          "mx-auto flex w-full max-w-chat shrink-0 flex-col gap-3 px-4 pt-2",
          !isPhone && "pb-3",
        )}
      >
        <div className="overflow-hidden rounded-xl border border-border bg-surface divide-y divide-border">
          <ProjectPicker
            targets={targets}
            selected={target}
            recentKeys={prefs.recentProjects}
            open={pickerOpen}
            onOpenChange={setPickerOpen}
            onSelect={handleSelectProject}
            onAddFolder={onOpenAddProject}
            variant="row"
            presentation="sheet"
            side="top"
          />

          <div className="flex min-h-ctl-row items-center justify-between gap-3 px-3 py-1.5">
            <span className="flex min-w-0 items-center gap-3 text-sm text-text">
              <span aria-hidden className="flex size-6 shrink-0 items-center justify-center rounded-md bg-control text-secondary">
                {role === "leader" ? <TeamIcon className="size-4" /> : <TerminalIcon className="size-4" />}
              </span>
              <span className="truncate">角色</span>
            </span>
            <Tabs
              label="启动模式"
              variant="segmented"
              value={role}
              onChange={handleRoleChange}
              items={ROLE_ITEMS}
            />
          </div>

          <Menu
            align="end"
            side="top"
            trigger={
              <button
                type="button"
                data-start-agent-row=""
                aria-label={`选择 Agent，现在是 ${launcherDisplayName(activeLauncher)}`}
                className="flex min-h-ctl-row w-full cursor-pointer items-center gap-3 px-3 py-2 text-left outline-none select-none transition-colors duration-fast hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
              >
                <span aria-hidden className="flex size-6 shrink-0 items-center justify-center rounded-md bg-control text-secondary">
                  <SubagentIcon className="size-4" />
                </span>
                <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">
                  {launcherDisplayName(activeLauncher)}
                </span>
                <ExpandIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
              </button>
            }
          >
            <MenuChoices
              label="Agent"
              value={activeLauncher.name}
              options={launchers.map((item) => ({
                value: item.name,
                label: launcherDisplayName(item),
              }))}
              onChange={handleLauncherChange}
            />
          </Menu>
        </div>

        <div data-start-pill-row="" className={cn("flex flex-wrap items-center", isPhone ? "gap-1" : "gap-1.5")}>
          {modelPill}
          {effortPill}
          {permissionsPill}
          {worktreePill}
        </div>

        {composerNode}
      </div>
    </div>
  );
}
