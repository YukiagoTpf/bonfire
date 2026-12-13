import { useMemo, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { failureText } from "@/model/transport";
import { StatusMark } from "@/ui/agent";
import { ProjectAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import {
  AttachmentPicker,
  AttachmentStrip,
  composerActions,
  composerField,
  composerShell,
  pasteAttachments,
} from "@/ui/ComposerAttachments";
import { AddIcon, DoneIcon, ExpandIcon, ForwardIcon, SendIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";
import { Popover } from "@/ui/Popover";
import { ScrollArea } from "@/ui/ScrollArea";
import { Separator } from "@/ui/Separator";
import { Tooltip } from "@/ui/Tooltip";

import { useStartSession, type StartPageSeed } from "../start/useStartSession";
import {
  DesktopAgentPill,
  DesktopModelAndPermissionPills,
  DesktopWorktreePill,
} from "./DesktopStartControls";
import { MOD } from "./keys";
import { TaskCard } from "./TaskCard";
import {
  buildDesktopModel,
  sortTasksForWelcome,
  type DesktopModel,
  type DesktopNeedItem,
} from "./taskModel";

/**
 * Desktop Welcome Page (layout.md 13.4, design-system 7.4):
 * - Project selector as the page heading (no greeting, no local status line).
 * - Large task composer with attach, Agent (5 agents + `<project> Keeper` last),
 *   3-column Model/Effort/Permission, non-default permission pill, worktree pill,
 *   and the single solid Send button (⌘↵ sends).
 * - 「待处理」 rows and 2-column 「任务」 cards sorted by error > needs > working > new > idle.
 */
export function WelcomePage({
  model: providedModel,
  seed,
  onStarted,
  onOpenProjectKeeper,
  onOpenTask,
  onSelectNeed,
  onOpenAddProject,
}: {
  model?: DesktopModel;
  seed?: StartPageSeed;
  onStarted: (sessionId: string) => void;
  onOpenProjectKeeper: (projectKey: string, smithId?: string) => void;
  onOpenTask: (taskId: string) => void;
  onSelectNeed: (item: DesktopNeedItem) => void;
  onOpenAddProject?: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachineId = useLocalMachine()?.machineId;
  const derivedModel = useMemo(
    () => providedModel ?? buildDesktopModel(hub, localMachineId),
    [hub, localMachineId, providedModel],
  );

  const startSeed = useMemo<StartPageSeed>(
    () => ({ ...seed, role: seed?.role ?? "leader" }),
    [seed],
  );
  const start = useStartSession({
    seed: startSeed,
    onStarted,
  });

  const [keeperMode, setKeeperMode] = useState(false);
  const [keeperSending, setKeeperSending] = useState(false);
  const [keeperError, setKeeperError] = useState<string | null>(null);
  const [projectPickerOpen, setProjectPickerOpen] = useState(false);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  const target = start.target;
  const allowKeeper = Boolean(hub.hub.caps.teams && target?.projectId);
  const effectiveKeeperMode = allowKeeper && keeperMode;
  const keeperLabel = target ? `${target.projectName} Keeper` : "Keeper";

  const trimmedDraft = start.effectiveDraft.trim();
  const canSubmit = effectiveKeeperMode
    ? Boolean(target?.projectId && trimmedDraft.length > 0 && !keeperSending)
    : !start.sendBlocked && !start.sending;
  const activeError = effectiveKeeperMode ? keeperError : start.error;

  const submit = () => {
    if (!canSubmit) return;
    if (effectiveKeeperMode && target?.projectId) {
      const text = trimmedDraft;
      const requestId = `keeper-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
      setKeeperSending(true);
      setKeeperError(null);
      start.setDraft("");
      void transport
        .askKeeper(target.projectId, text, target.machineKey, requestId)
        .then((keeperId) => {
          onOpenProjectKeeper(target.projectId, keeperId);
        })
        .catch((cause: unknown) => {
          start.setDraft(text);
          setKeeperError(failureText("没发给 Keeper", cause));
        })
        .finally(() => {
          setKeeperSending(false);
        });
      return;
    }
    start.handleSend(start.effectiveDraft);
  };

  const sortedTasks = useMemo(
    () => sortTasksForWelcome(derivedModel.tasks),
    [derivedModel.tasks],
  );

  const uniqueMachines = useMemo(
    () => new Set(start.targets.map((t) => t.machineKey)).size,
    [start.targets],
  );

  return (
    <ScrollArea
      aria-label="欢迎页"
      className="h-full min-h-0"
      viewportClassName="*:min-w-0! *:w-full"
      edgeFade
      fadeFrom="bg"
    >
      <div
        data-welcome-page=""
        className="mx-auto flex w-full max-w-3xl flex-col gap-6 px-6 py-8"
      >
        <div className="flex items-center gap-2">
          {target ? (
            <Popover
              open={projectPickerOpen}
              onOpenChange={setProjectPickerOpen}
              side="bottom"
              align="start"
              ariaLabel="选择项目"
              className="w-72"
              trigger={
                <button
                  type="button"
                  data-welcome-project-picker=""
                  className="inline-flex min-h-ctl-md cursor-pointer items-center gap-2 rounded-lg px-2 py-1 text-left outline-none transition-colors duration-fast hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus/45"
                >
                  <ProjectAvatar project={target.projectName} projectId={target.projectId} size="sm" />
                  <h1 className="truncate text-xl font-medium text-text">{target.projectName}</h1>
                  <ExpandIcon aria-hidden className="size-4 text-secondary" />
                </button>
              }
            >
              <ul data-welcome-project-list="" className="-m-3 flex flex-col gap-0.5">
                {start.targets.map((item) => {
                  const selected = item.key === target.key;
                  return (
                    <li key={item.key}>
                      <button
                        type="button"
                        data-welcome-project-option={item.projectId || item.key}
                        onClick={() => {
                          start.handleSelectProject(item);
                          setProjectPickerOpen(false);
                        }}
                        className={cn(
                          "flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm text-text outline-none transition-colors duration-instant hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                          selected && "bg-selected font-medium",
                        )}
                      >
                        <ProjectAvatar project={item.projectName} projectId={item.projectId} size="xs" />
                        <span className="min-w-0 flex-1">
                          <span className="block truncate">{item.projectName}</span>
                          {uniqueMachines > 1 ? (
                            <span className="block truncate text-xs font-normal text-tertiary">{item.machineLabel}</span>
                          ) : null}
                        </span>
                        {selected ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
                      </button>
                    </li>
                  );
                })}
                {onOpenAddProject ? (
                  <>
                    <li className="my-1 px-1">
                      <Separator />
                    </li>
                    <li>
                      <button
                        type="button"
                        data-welcome-add-project=""
                        onClick={() => {
                          setProjectPickerOpen(false);
                          onOpenAddProject();
                        }}
                        className="flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm text-secondary outline-none transition-colors duration-instant hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                      >
                        <AddIcon aria-hidden className="size-4 text-secondary" />
                        <span>添加项目</span>
                      </button>
                    </li>
                  </>
                ) : null}
              </ul>
            </Popover>
          ) : (
            <div className="flex w-full items-center justify-between gap-2">
              <h1 className="text-xl font-medium text-text">新建任务</h1>
              {onOpenAddProject ? (
                <Button size="sm" variant="outline" onClick={onOpenAddProject}>
                  <AddIcon aria-hidden />
                  添加项目
                </Button>
              ) : null}
            </div>
          )}
        </div>

        <div data-welcome-composer="" className={composerShell}>
          {!effectiveKeeperMode ? (
            <AttachmentStrip
              attachments={start.attachments}
              onRemove={start.handleRemoveAttachment}
              onRetry={start.handleRetryAttachment}
            />
          ) : null}

          <textarea
            ref={textareaRef}
            data-welcome-input=""
            rows={3}
            value={start.effectiveDraft}
            placeholder="描述任务，@ 引用文件"
            aria-label="描述任务"
            onChange={(e) => {
              start.setDraft(e.target.value);
              if (keeperError) setKeeperError(null);
            }}
            onPaste={(e) => {
              if (!effectiveKeeperMode && start.canUploadHere) {
                pasteAttachments(e, (files) => start.handleAddFiles(files));
              }
            }}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === "Enter" && !e.nativeEvent.isComposing) {
                e.preventDefault();
                submit();
              }
            }}
            className={cn(composerField, "min-h-24")}
          />

          <div className={composerActions}>
            {!effectiveKeeperMode && start.canUploadHere ? (
              <AttachmentPicker onFiles={(files) => start.handleAddFiles(files)} />
            ) : null}

            <DesktopAgentPill
              launchers={start.launchers}
              launchersLoaded={start.launchersLoaded}
              activeLauncher={start.activeLauncher}
              keeperMode={effectiveKeeperMode}
              allowKeeper={allowKeeper}
              keeperLabel={keeperLabel}
              onSelectLauncher={(name) => {
                setKeeperMode(false);
                start.handleLauncherChange(name);
              }}
              onSelectKeeper={() => setKeeperMode(true)}
            />

            {!effectiveKeeperMode ? (
              <>
                <DesktopModelAndPermissionPills
                  modelOptions={start.modelOptions}
                  model={start.model}
                  onModelChange={start.handleModelChange}
                  effortOptions={start.effortOptions}
                  effort={start.effort}
                  onEffortChange={start.handleEffortChange}
                  permissionOptions={start.permissionOptions}
                  permissionMode={start.permissionMode}
                  onPermissionChange={start.handlePermissionChange}
                />

                {start.showWorktreePill && start.canUserLeaders ? (
                  <DesktopWorktreePill
                    enabled={start.effectiveWorktreeOn}
                    onToggle={start.handleWorktreeToggle}
                    onLabel="新 worktree"
                    offLabel="项目目录"
                    branch={start.branchOverride}
                    autoSlug={start.autoSlug}
                    onBranchChange={start.setBranchOverride}
                    base={start.baseOverride}
                    defaultBase={start.detectedBase}
                    onBaseChange={start.setBaseOverride}
                  />
                ) : null}
              </>
            ) : null}

            <span className="flex-1" />

            <Tooltip label={canSubmit ? `发送（${MOD}↵）` : start.sendBlocked || "描述任务后发送"}>
              <span>
                <button
                  type="button"
                  data-welcome-send=""
                  disabled={!canSubmit}
                  aria-label="发送"
                  onClick={submit}
                  className={cn(
                    "inline-flex size-ctl-sm shrink-0 items-center justify-center rounded-full outline-none transition-colors duration-fast focus-visible:ring-2 focus-visible:ring-focus/45",
                    canSubmit
                      ? "cursor-pointer bg-ink text-on-ink bevel-primary hover:bg-ink-hover active:bg-ink-pressed"
                      : "cursor-not-allowed bg-control text-disabled",
                  )}
                >
                  <SendIcon aria-hidden className="size-4" />
                </button>
              </span>
            </Tooltip>
          </div>
        </div>

        {activeError ? (
          <Notice
            tone="error"
            onDismiss={() => {
              if (effectiveKeeperMode) setKeeperError(null);
              else start.setError(null);
            }}
          >
            {activeError}
          </Notice>
        ) : null}

        {!effectiveKeeperMode && start.showMainCheckoutWarning && start.mainCheckoutLeader ? (
          <Notice tone="info">
            {`${start.mainCheckoutLeader.title} 正在项目目录里运行，开新 worktree 可以避免改到同一份文件。`}
          </Notice>
        ) : null}

        {derivedModel.needs.length > 0 ? (
          <section aria-label="待处理" data-welcome-needs="" className="flex flex-col gap-2">
            <h2 className="px-1 text-xs font-medium text-secondary">待处理</h2>
            <ul className="flex flex-col gap-1">
              {derivedModel.needs.map((item) => (
                <li key={item.key}>
                  <button
                    type="button"
                    data-welcome-need={item.key}
                    onClick={() => onSelectNeed(item)}
                    className="flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-lg border-hairline border-border bg-surface px-3 py-2 text-left outline-none transition-colors duration-instant hover:border-border-strong hover:bg-surface-raised focus-visible:ring-2 focus-visible:ring-focus/45"
                  >
                    <StatusMark state="needs" leading />
                    <span className="min-w-0 truncate text-base font-medium text-text">{item.title}</span>
                    <span className="shrink-0 text-xs text-secondary">{item.label}</span>
                    <span className="flex-1" />
                    {item.taskTitle && item.taskTitle !== item.title ? (
                      <span className="min-w-0 truncate text-sm text-secondary">{item.taskTitle}</span>
                    ) : null}
                    <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                  </button>
                </li>
              ))}
            </ul>
          </section>
        ) : null}

        {sortedTasks.length > 0 ? (
          <section aria-label="任务" data-welcome-tasks="" className="flex flex-col gap-2">
            <h2 className="px-1 text-xs font-medium text-secondary">任务</h2>
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {sortedTasks.map((task) => (
                <TaskCard key={task.id} task={task} now={hub.now} onOpen={onOpenTask} />
              ))}
            </div>
          </section>
        ) : null}
      </div>
    </ScrollArea>
  );
}
