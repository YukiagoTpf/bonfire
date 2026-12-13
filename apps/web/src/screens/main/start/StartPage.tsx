import { useRef } from "react";

import { modelName } from "@/model/format";
import { RUNTIME_DISABLED_MESSAGE } from "@/model/machine";
import { permissionModeName } from "@/model/words";
import { BackButton } from "@/ui/BackButton";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { Composer, type ComposerHandle } from "@/ui/Composer";
import { EmptyState } from "@/ui/EmptyState";
import { ComputerIcon, ExpandIcon, LeaderIcon, SubagentIcon, TerminalIcon } from "@/ui/icons";
import { Menu, MenuChoices } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Pill } from "@/ui/Pill";
import { Tabs } from "@/ui/Tabs";

import "../layoutH/safeArea.css";
import { ProjectPicker } from "./ProjectPicker";
import {
  DANGEROUS_PERMISSION_MODES,
  launcherDisplayName,
  projectSubtitleForMode,
} from "./startModel";
import { START_ROLE_ITEMS, useStartSession, type StartPageSeed } from "./useStartSession";
import { WorktreeControl } from "./WorktreeControl";

export type { StartPageSeed };

/**
 * Unified start page (开始页):
 * - Desktop (Layout I): centered column inside the main area; pill row above composer
 *   in fixed order: 电脑·项目, role, agent, Model, Effort, Permissions, worktree
 * - Fold / preview routes (Layout H): heading in upper space + stacked picker rows
 *   (电脑·项目, role, agent) + Model/Effort/Permissions/worktree pills + composer at bottom
 * - Capability gated: hides role & worktree pills when hub lacks `user_leaders`;
 *   hides worktree pill when env lacks `worktrees`; disables worktree pill for
 *   non-git folders.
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
  const start = useStartSession({ seed, onStarted });
  const composerRef = useRef<ComposerHandle>(null);

  if (start.targets.length === 0) {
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
            detail={start.canUserLeaders ? "先添加一个项目文件夹，就能在这里直接开 Leader 或会话。" : "先添加一个项目文件夹，就能在这里直接开会话。"}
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

  const { target, effectiveRole } = start;
  const heading = target ? `在 ${target.projectName} 里做什么？` : "做什么？";
  const subtitle = projectSubtitleForMode(target, effectiveRole);
  const placeholder = effectiveRole === "leader" ? "说说要做的事，第一句会当成任务标题" : "输入首条消息";
  const sendLabel = effectiveRole === "leader" ? "启动 Leader" : "启动会话";

  const agentPill = start.activeLauncher ? (
    <Pill
      label="Agent"
      menu={
        start.launchers.length > 1 ? (
          <MenuChoices
            label="Agent"
            value={start.activeLauncher.name}
            options={start.launchers.map((item) => ({
              value: item.name,
              label: launcherDisplayName(item),
            }))}
            onChange={start.handleLauncherChange}
          />
        ) : undefined
      }
    >
      {launcherDisplayName(start.activeLauncher)}
    </Pill>
  ) : null;

  const modelPill = start.model ? (
    <Pill
      label="模型"
      menu={
        start.modelOptions.length > 0 ? (
          <MenuChoices
            label="模型"
            value={start.model}
            options={start.modelOptions.map((item) => ({
              value: item.value,
              label: modelName(item.value),
              ...(item.description ? { detail: item.description } : {}),
            }))}
            onChange={start.handleModelChange}
          />
        ) : undefined
      }
    >
      {modelName(start.model)}
    </Pill>
  ) : null;

  const effortPill = start.effort ? (
    <Pill
      label="思考强度"
      menu={
        <MenuChoices
          label="思考强度"
          value={start.effort}
          options={start.effortOptions.map((item) => ({
            value: item,
            label: item,
          }))}
          onChange={start.handleEffortChange}
        />
      }
    >
      {start.effort}
    </Pill>
  ) : null;

  const permissionsPill = start.permissionMode ? (
    <Pill
      label="权限模式"
      tone={DANGEROUS_PERMISSION_MODES.has(start.permissionMode) ? "warning" : "default"}
      menu={
        <MenuChoices
          label="权限模式"
          value={start.permissionMode}
          options={start.permissionOptions.map((item) => ({
            value: item,
            label: permissionModeName(item),
            warning: DANGEROUS_PERMISSION_MODES.has(item),
          }))}
          onChange={start.handlePermissionChange}
        />
      }
    >
      {permissionModeName(start.permissionMode)}
    </Pill>
  ) : null;

  const worktreePill = start.showWorktreePill && target ? (
    <WorktreeControl
      isGit={start.liveIsGit}
      enabled={start.effectiveWorktreeOn}
      onToggle={start.handleWorktreeToggle}
      branch={start.branchOverride}
      autoSlug={start.autoSlug}
      onBranchChange={start.setBranchOverride}
      base={start.baseOverride}
      defaultBase={start.detectedBase}
      onBaseChange={start.setBaseOverride}
      repoDir={target.dir}
      side="top"
    />
  ) : null;

  const warningNotice = target && !target.hasRuntime ? (
    <Notice tone="warning" live={false}>
      {RUNTIME_DISABLED_MESSAGE}
    </Notice>
  ) : start.showMainCheckoutWarning && start.mainCheckoutLeader ? (
    <div data-start-main-warning="">
      <Notice
        tone="warning"
        live={false}
        action={
          start.showWorktreePill && start.liveIsGit ? (
            <Button type="button" size="sm" variant="secondary" onClick={() => start.handleWorktreeToggle(true)}>
              开 worktree
            </Button>
          ) : undefined
        }
      >
        {`Leader「${start.mainCheckoutLeader.brief?.goal || start.mainCheckoutLeader.title}」正在主目录里运行，不开 worktree 会共用同一份文件`}
      </Notice>
    </div>
  ) : null;

  const attachmentError = start.attachments.find((item) => item.state === "failed")?.error;
  const errorNotice = start.error ? (
    <Notice tone="error" onDismiss={() => start.setError(null)}>
      {start.error}
    </Notice>
  ) : attachmentError ? (
    <Notice tone="error" live={false}>
      {attachmentError}
    </Notice>
  ) : start.launcherError ? (
    <Notice
      tone="error"
      onRetry={start.reloadLaunchers}
      retryText="重试"
      retryLabel="重新读取 Agent 列表"
    >
      {start.launcherError}
    </Notice>
  ) : null;

  const noticeSlot = errorNotice ?? warningNotice;

  const composerNode = (
    <Composer
      ref={composerRef}
      value={start.effectiveDraft}
      onChange={start.setDraft}
      onSend={start.handleSend}
      placeholder={placeholder}
      sendLabel={sendLabel}
      sendBlocked={start.sendBlocked}
      sending={start.sending}
      showPicker={start.canUploadHere}
      attachments={start.attachments}
      onAddFiles={start.canUploadHere ? start.handleAddFiles : undefined}
      onRemoveAttachment={start.handleRemoveAttachment}
      onRetryAttachment={start.canUploadHere ? start.handleRetryAttachment : undefined}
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
            {/* Fixed order: 电脑·项目, role (when user_leaders), agent, Model, Effort, Permissions, worktree */}
            <div data-start-pill-row="" className="flex flex-wrap items-center gap-1.5">
              <ProjectPicker
                targets={start.targets}
                selected={target}
                recentKeys={start.prefs.recentProjects}
                open={start.pickerOpen}
                onOpenChange={start.setPickerOpen}
                onSelect={start.handleSelectProject}
                onAddFolder={onOpenAddProject}
                onBrowseLocal={start.canBrowseLocal ? () => void start.handleBrowseLocal() : undefined}
                browsingLocal={start.browsingLocal}
                variant="pill"
                presentation="popover"
                side="bottom"
              />
              {start.canUserLeaders ? (
                <Tabs
                  label="启动模式"
                  variant="segmented"
                  value={effectiveRole}
                  onChange={start.handleRoleChange}
                  items={START_ROLE_ITEMS}
                />
              ) : null}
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
            targets={start.targets}
            selected={target}
            recentKeys={start.prefs.recentProjects}
            open={start.pickerOpen}
            onOpenChange={start.setPickerOpen}
            onSelect={start.handleSelectProject}
            onAddFolder={onOpenAddProject}
            onBrowseLocal={start.canBrowseLocal ? () => void start.handleBrowseLocal() : undefined}
            browsingLocal={start.browsingLocal}
            variant="row"
            presentation="sheet"
            side="top"
          />

          {start.canUserLeaders ? (
            <div className="flex min-h-ctl-row items-center justify-between gap-3 px-3 py-1.5">
              <span className="flex min-w-0 items-center gap-3 text-sm text-text">
                <span aria-hidden className="flex size-6 shrink-0 items-center justify-center rounded-md bg-control text-secondary">
                  {effectiveRole === "leader" ? <LeaderIcon className="size-4" /> : <TerminalIcon className="size-4" />}
                </span>
                <span className="truncate">角色</span>
              </span>
              <Tabs
                label="启动模式"
                variant="segmented"
                value={effectiveRole}
                onChange={start.handleRoleChange}
                items={START_ROLE_ITEMS}
              />
            </div>
          ) : null}

          {start.activeLauncher ? (
            <Menu
              align="end"
              side="top"
              trigger={
                <button
                  type="button"
                  data-start-agent-row=""
                  aria-label={`选择 Agent，现在是 ${launcherDisplayName(start.activeLauncher)}`}
                  className="flex min-h-ctl-row w-full cursor-pointer items-center gap-3 px-3 py-2 text-left outline-none select-none transition-colors duration-fast hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                >
                  <span aria-hidden className="flex size-6 shrink-0 items-center justify-center rounded-md bg-control text-secondary">
                    <SubagentIcon className="size-4" />
                  </span>
                  <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">
                    {launcherDisplayName(start.activeLauncher)}
                  </span>
                  <ExpandIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
                </button>
              }
            >
              <MenuChoices
                label="Agent"
                value={start.activeLauncher.name}
                options={start.launchers.map((item) => ({
                  value: item.name,
                  label: launcherDisplayName(item),
                }))}
                onChange={start.handleLauncherChange}
              />
            </Menu>
          ) : null}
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
