import { useEffect, useMemo, useRef, useState } from "react";

import { attachmentKind } from "@/model/attachments";
import { attachmentSendBlock } from "@/model/draftFiles";
import { prepareDraftFile } from "@/model/draftImage";
import { modelName } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { RUNTIME_DISABLED_MESSAGE, RUNTIME_OFFLINE_MESSAGE } from "@/model/machine";
import { useDraftId } from "@/model/messageId";
import { NAMES } from "@/model/names";
import { canOpenNewSession, projectById, projectKeepers, projectRuntimeIssue, sessionProjectKey, smithMachine } from "@/model/selectors";
import { failureText, putBack, type UploadedFile } from "@/model/transport";
import type { HubSnapshot } from "@/model/types";
import { permissionModeName } from "@/model/words";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ComposerAttachments, type ComposerAttachment } from "@/ui/ComposerAttachments";
import { EmptyState } from "@/ui/EmptyState";
import { enterAction } from "@/ui/enterToSend";
import { AskKeeperIcon, AttachIcon, CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { MenuChoices } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { OverlaySheet, OverlaySheetClose, OverlaySheetTitle } from "@/ui/Overlay";
import { Pill } from "@/ui/Pill";
import { Select } from "@/ui/Select";
import { Tabs } from "@/ui/Tabs";
import { Textarea } from "@/ui/Textarea";
import { useComposerComposition } from "@/ui/useComposerComposition";

import type { OpenSession } from "../parts";
import { useDispatchDraft } from "../place";
import { ProjectPicker } from "../start/ProjectPicker";
import {
  DANGEROUS_PERMISSION_MODES,
  launcherDisplayName,
  projectSubtitleForMode,
  type StartProjectTarget,
} from "../start/startModel";
import { rememberLastKeeper } from "../start/startPrefs";
import { START_ROLE_ITEMS, useStartSession, type StartPageSeed } from "../start/useStartSession";
import { WorktreeControl } from "../start/WorktreeControl";

export type DispatchMode = "keeper" | "manual";

interface KeeperAttachment extends ComposerAttachment {
  file: File;
  mime: string;
  uploaded?: UploadedFile;
  sessionId: string;
}

const MODE_ITEMS: ReadonlyArray<{ value: DispatchMode; label: string }> = [
  { value: "keeper", label: "给 Keeper" },
  { value: "manual", label: "自己开" },
];

const MAX_FILES = 10;
const MB = 1024 * 1024;

function fileLimitMb(mime: string): number {
  return mime.startsWith("image/") ? 20 : mime.startsWith("video/") ? 500 : 100;
}

/** Pick default project key for 「给 Keeper」: explicit > remembered last Keeper > most recent Keeper session. */
function defaultKeeperProjectId(
  hub: HubSnapshot,
  targets: readonly StartProjectTarget[],
  given: string | undefined,
  lastKeeperKey: string | undefined,
): string | undefined {
  if (given) return given;
  if (lastKeeperKey) {
    const match = targets.find((t) => t.key === lastKeeperKey || t.projectId === lastKeeperKey);
    if (match) return match.projectId;
    if (hub.projects.some((p) => p.id === lastKeeperKey)) return lastKeeperKey;
  }
  const keepers = hub.sessions
    .filter((s) => s.role === "keeper")
    .sort((a, b) => Number(!b.ended) - Number(!a.ended) || b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));
  for (const k of keepers) {
    const pid = sessionProjectKey(hub, k);
    if (pid && (targets.some((t) => t.projectId === pid) || hub.projects.some((p) => p.id === pid))) {
      return pid;
    }
  }
  return targets[0]?.projectId ?? hub.projects[0]?.id;
}

/**
 * Unified phone & Fold dispatch sheet (design-system 7.3):
 * - Drag-to-dismiss bottom sheet on narrow screens (OverlaySheet).
 * - Mode switch: 「给 Keeper / 自己开」 (「自己开」 hidden when device cannot launch sessions).
 * - Shared target pill (defaults to last Keeper), message field, attach, single solid 「发送」.
 * - 「自己开」 reveals role, agent, model/effort/permissions and worktree by reusing `useStartSession`.
 */
export function DispatchSheet({
  open,
  onOpenChange,
  onOpen,
  project: given,
  initialMode = "keeper",
  seed,
  onOpenAddProject,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onOpen: OpenSession;
  project?: string;
  initialMode?: DispatchMode;
  seed?: StartPageSeed;
  onOpenAddProject?: () => void;
}) {
  const hub = useHub();
  const canLaunch = canOpenNewSession(hub);
  const effectiveInitialMode: DispatchMode = initialMode === "manual" && canLaunch ? "manual" : "keeper";
  const [mode, setMode] = useState<DispatchMode>(effectiveInitialMode);
  const [busy, setBusy] = useState(false);

  // Sync mode when sheet opens with a specific initialMode (e.g. from ProjectScreen / MachinePage).
  const prevOpen = useRef(false);
  if (open && !prevOpen.current) {
    if (mode !== effectiveInitialMode) setMode(effectiveInitialMode);
  }
  prevOpen.current = open;

  return (
    <OverlaySheet
      open={open}
      onOpenChange={(next) => {
        if (busy) return;
        onOpenChange(next);
      }}
      side="auto"
      layout="scroll"
      header={
        <div className="flex h-12 shrink-0 items-center gap-2 border-b-hairline border-border px-4">
          <OverlaySheetTitle className="shrink-0 text-lg font-medium text-text">派活</OverlaySheetTitle>
          <div className="flex min-w-0 flex-1 justify-end">
            {canLaunch ? (
              <Tabs
                label="派活方式"
                variant="segmented"
                value={mode}
                onChange={(next) => {
                  if (!busy) setMode(next);
                }}
                items={MODE_ITEMS}
              />
            ) : null}
          </div>
          <OverlaySheetClose
            render={<IconButton icon={CloseIcon} label="关闭派活" size="sm" shape="round" variant="ghost" noTooltip />}
          />
        </div>
      }
    >
      {open ? (
        <DispatchSheetBody
          key={`${given ?? seed?.projectId ?? ""}|${seed?.machineId ?? ""}|${seed?.role ?? ""}`}
          mode={canLaunch ? mode : "keeper"}
          given={given}
          seed={seed}
          onBusyChange={setBusy}
          onClose={() => onOpenChange(false)}
          onOpen={onOpen}
          onOpenAddProject={onOpenAddProject}
        />
      ) : null}
    </OverlaySheet>
  );
}

function DispatchSheetBody({
  mode,
  given,
  seed,
  onBusyChange,
  onClose,
  onOpen,
  onOpenAddProject,
}: {
  mode: DispatchMode;
  given?: string;
  seed?: StartPageSeed;
  onBusyChange: (busy: boolean) => void;
  onClose: () => void;
  onOpen: OpenSession;
  onOpenAddProject?: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const draftId = useDraftId();
  const [keeperDraft, setKeeperDraft] = useDispatchDraft();

  const mergedSeed = useMemo<StartPageSeed | undefined>(() => {
    if (seed) return seed;
    if (given) return { projectId: given };
    return undefined;
  }, [given, seed]);

  const start = useStartSession({
    seed: mergedSeed,
    enabled: mode === "manual",
    onStarted: (id) => {
      onClose();
      onOpen(id);
    },
  });

  // Resolve default Keeper target (explicit > lastKeeperKey > most recent Keeper session).
  const initialKeeperId = useMemo(
    () => defaultKeeperProjectId(hub, start.targets, given ?? seed?.projectId, start.prefs.lastKeeperKey),
    [given, hub, seed?.projectId, start.prefs.lastKeeperKey, start.targets],
  );
  const [pickedTargetKey, setPickedTargetKey] = useState<string | undefined>(() => {
    if (!initialKeeperId) return undefined;
    return start.targets.find((t) => t.projectId === initialKeeperId || t.key === initialKeeperId)?.key;
  });
  const [legacyProjectId, setLegacyProjectId] = useState<string | undefined>(initialKeeperId);

  const keeperTarget =
    (pickedTargetKey ? start.targets.find((t) => t.key === pickedTargetKey) : undefined)
    ?? (initialKeeperId ? start.targets.find((t) => t.projectId === initialKeeperId || t.key === initialKeeperId) : undefined)
    ?? start.target;

  const activeTarget = mode === "manual" ? start.target : keeperTarget;
  const project = activeTarget?.projectId ?? legacyProjectId ?? hub.projects[0]?.id ?? "";

  const handlePickTarget = (next: StartProjectTarget) => {
    setPickedTargetKey(next.key);
    setLegacyProjectId(next.projectId);
    setKeeperResult(null);
    start.handleSelectProject(next);
  };

  // Keeper send & optional attachments (when a live Keeper supports uploads).
  const [keeperBusy, setKeeperBusy] = useState(false);
  const [keeperResult, setKeeperResult] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  const [keeperFiles, setKeeperFiles] = useState<KeeperAttachment[]>([]);
  const keeperFilesRef = useRef<KeeperAttachment[]>([]);
  const keeperUploadControllers = useRef(new Map<string, AbortController>());
  const fileInputRef = useRef<HTMLInputElement>(null);
  const fieldRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    keeperFilesRef.current = keeperFiles;
  }, [keeperFiles]);

  useEffect(() => {
    const controllers = keeperUploadControllers.current;
    return () => {
      for (const c of controllers.values()) c.abort();
      controllers.clear();
      for (const item of keeperFilesRef.current) {
        if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
      }
    };
  }, []);

  const isBusy = keeperBusy || start.sending;
  useEffect(() => {
    onBusyChange(isBusy);
    return () => onBusyChange(false);
  }, [isBusy, onBusyChange]);

  const keeper = project ? projectKeepers(hub, project)[0] : undefined;
  const projectName = activeTarget?.projectName ?? projectById(hub, project)?.name ?? project;
  const keeperName = NAMES.keeper(projectName);
  const keeperWhere = keeper
    ? `发给 ${keeperName} · ${keeper.machine} · ${keeper.attention === "working" ? "工作中，等这轮结束再发" : "空闲"}`
    : `还没有 ${keeperName}，会在 ${activeTarget?.machineLabel ?? smithMachine(hub, project) ?? "这台电脑"} 上开一个`;

  const runtimeIssue = project && !keeper ? projectRuntimeIssue(hub, project) : undefined;
  const keeperBlocking = runtimeIssue === "missing"
    ? RUNTIME_DISABLED_MESSAGE
    : runtimeIssue === "offline"
      ? RUNTIME_OFFLINE_MESSAGE
      : undefined;

  const canAttachKeeper = Boolean(keeper && transport.canUpload(keeper.id));
  const keeperUploadBlock = attachmentSendBlock(keeperFiles, keeperBusy);
  const trimmedKeeper = keeperDraft.trim();
  const canSendKeeper = Boolean(
    project
      && (trimmedKeeper.length > 0 || keeperFiles.some((f) => f.uploaded))
      && !keeperBusy
      && !keeperBlocking
      && !keeperUploadBlock,
  );

  const currentDraft = mode === "manual" ? start.effectiveDraft : keeperDraft;
  const composition = useComposerComposition(currentDraft);

  const runKeeperUpload = (item: KeeperAttachment, sessionId: string) => {
    keeperUploadControllers.current.get(item.id)?.abort();
    const controller = new AbortController();
    keeperUploadControllers.current.set(item.id, controller);
    const { signal } = controller;
    void (async () => {
      try {
        const { blob, name } = await prepareDraftFile(item.file, item.name, signal);
        signal.throwIfAborted();
        const uploaded = await transport.upload(sessionId, blob, name, signal);
        if (signal.aborted) return;
        setKeeperFiles((prev) =>
          prev.map((att) => (att.id === item.id ? { ...att, state: "done", uploaded, error: undefined } : att)),
        );
      } catch (cause) {
        if (signal.aborted) return;
        const reason = cause instanceof Error ? cause.message : String(cause);
        setKeeperFiles((prev) =>
          prev.map((att) =>
            att.id === item.id ? { ...att, state: "failed", uploaded: undefined, error: `${att.name} 没传上去：${reason}` } : att,
          ),
        );
      } finally {
        if (keeperUploadControllers.current.get(item.id) === controller) {
          keeperUploadControllers.current.delete(item.id);
        }
      }
    })();
  };

  const handleKeeperFiles = (files: File[]) => {
    if (!keeper || !canAttachKeeper) return;
    let firstError: string | undefined;
    const added: KeeperAttachment[] = [];
    for (const file of files) {
      const mime = file.type || "application/octet-stream";
      const limit = fileLimitMb(mime);
      if (file.size > limit * MB) {
        firstError ??= `${file.name} 超过 ${limit} MB`;
        continue;
      }
      if (keeperFilesRef.current.length + added.length >= MAX_FILES) {
        firstError ??= `${file.name} 没加上，一条消息最多加 ${MAX_FILES} 个文件`;
        break;
      }
      const previewUrl = attachmentKind(mime, file.name) === "image" ? URL.createObjectURL(file) : undefined;
      added.push({
        id: crypto.randomUUID(),
        file,
        name: file.name,
        mime,
        size: file.size,
        previewUrl,
        state: "uploading",
        sessionId: keeper.id,
      });
    }
    if (firstError) setKeeperResult({ tone: "error", text: firstError });
    if (added.length > 0) {
      setKeeperFiles((prev) => [...prev, ...added]);
      for (const item of added) runKeeperUpload(item, keeper.id);
    }
  };

  const handleRemoveKeeperFile = (id: string) => {
    keeperUploadControllers.current.get(id)?.abort();
    keeperUploadControllers.current.delete(id);
    setKeeperFiles((prev) => {
      const hit = prev.find((item) => item.id === id);
      if (hit?.previewUrl) URL.revokeObjectURL(hit.previewUrl);
      return prev.filter((item) => item.id !== id);
    });
  };

  const handleRetryKeeperFile = (id: string) => {
    if (!keeper || !canAttachKeeper) return;
    const hit = keeperFilesRef.current.find((item) => item.id === id);
    if (!hit || hit.state !== "failed") return;
    const next: KeeperAttachment = { ...hit, sessionId: keeper.id, state: "uploading", error: undefined };
    setKeeperFiles((prev) => prev.map((item) => (item.id === id ? next : item)));
    runKeeperUpload(next, keeper.id);
  };

  const submitKeeper = () => {
    if (!canSendKeeper) return;
    const text = trimmedKeeper;
    const uploaded = keeperFiles.flatMap((f) => (f.uploaded ? [f.uploaded] : []));
    const targetKey = activeTarget?.key ?? project;
    setKeeperBusy(true);
    setKeeperResult(null);
    setKeeperDraft("");

    const req = keeper && uploaded.length > 0
      ? transport.send(keeper.id, text, undefined, draftId.for(text), uploaded).then(() => {
          draftId.sent();
          return keeper.id;
        })
      : transport.askKeeper(project, text, activeTarget?.machineKey);

    req.then(
      (opened) => {
        start.updatePrefs((prev) => rememberLastKeeper(prev, targetKey));
        for (const item of keeperFilesRef.current) {
          keeperUploadControllers.current.get(item.id)?.abort();
          if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
        }
        keeperUploadControllers.current.clear();
        setKeeperFiles([]);
        if (opened && !keeper) {
          onClose();
          onOpen(opened);
          return;
        }
        setKeeperResult({ tone: "done", text: `已发给 ${keeperName}` });
      },
      (cause: unknown) => {
        if (putBack(cause)) setKeeperDraft(text);
        setKeeperResult({ tone: "error", text: failureText("没发出去", cause) });
      },
    ).finally(() => setKeeperBusy(false));
  };

  const submitCurrent = () => {
    if (mode === "manual") {
      start.handleSend(start.effectiveDraft);
    } else {
      submitKeeper();
    }
  };

  if (start.targets.length === 0 && hub.projects.length === 0) {
    return (
      <EmptyState
        icon={AskKeeperIcon}
        title="还没有项目"
        detail="先添加一个项目文件夹，就能在这里派活或开会话。"
        action={
          onOpenAddProject ? (
            <Button
              variant="secondary"
              onClick={() => {
                onClose();
                onOpenAddProject();
              }}
            >
              添加项目
            </Button>
          ) : undefined
        }
      />
    );
  }

  const canAttach = mode === "manual" ? start.canUploadHere : canAttachKeeper;
  const activeAttachments = mode === "manual" ? start.attachments : keeperFiles;
  const sendDisabled = mode === "manual" ? Boolean(start.sendBlocked) : !canSendKeeper;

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
          options={start.effortOptions.map((item) => ({ value: item, label: item }))}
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

  const worktreePill = start.showWorktreePill && start.target ? (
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
      repoDir={start.target.dir}
      side="top"
    />
  ) : null;

  const manualWarning = start.target && !start.target.hasRuntime ? (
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

  const manualError = start.error ? (
    <Notice tone="error" onDismiss={() => start.setError(null)}>
      {start.error}
    </Notice>
  ) : start.launcherError ? (
    <Notice tone="error" onRetry={start.reloadLaunchers} retryText="重试" retryLabel="重新读取 Agent 列表">
      {start.launcherError}
    </Notice>
  ) : null;

  return (
    <form
      data-dispatch-sheet={mode}
      onSubmit={(e) => {
        e.preventDefault();
        submitCurrent();
      }}
      className="flex flex-col gap-3"
    >
      <div className="flex flex-col gap-1.5">
        {start.targets.length > 0 ? (
          <div className="flex items-center">
            <ProjectPicker
              targets={start.targets}
              selected={activeTarget}
              recentKeys={start.prefs.recentProjects}
              open={start.pickerOpen}
              onOpenChange={start.setPickerOpen}
              onSelect={handlePickTarget}
              onAddFolder={onOpenAddProject}
              onBrowseLocal={start.canBrowseLocal ? () => void start.handleBrowseLocal() : undefined}
              browsingLocal={start.browsingLocal}
              variant="pill"
              presentation="sheet"
              side="bottom"
            />
          </div>
        ) : hub.projects.length > 1 ? (
          <Select
            value={project}
            onValueChange={(next) => {
              setLegacyProjectId(next);
              setKeeperResult(null);
            }}
            options={hub.projects.map((p) => ({ value: p.id, label: p.name }))}
          />
        ) : null}
        <p className="px-1 text-xs text-secondary">
          {mode === "manual" ? projectSubtitleForMode(start.target, start.effectiveRole) : keeperWhere}
        </p>
      </div>

      {mode === "manual" ? (
        <Card padding="sm">
          <div className="flex flex-col gap-2">
            {start.canUserLeaders ? (
              <div className="flex items-center justify-between gap-2">
                <span className="text-sm text-secondary">角色</span>
                <Tabs
                  label="启动模式"
                  variant="segmented"
                  value={start.effectiveRole}
                  onChange={start.handleRoleChange}
                  items={START_ROLE_ITEMS}
                />
              </div>
            ) : null}
            {agentPill || modelPill || effortPill || permissionsPill || worktreePill ? (
              <div data-start-pill-row="" className="flex flex-wrap items-center gap-1.5">
                {agentPill}
                {modelPill}
                {effortPill}
                {permissionsPill}
                {worktreePill}
              </div>
            ) : null}
          </div>
        </Card>
      ) : null}

      {activeAttachments.length > 0 ? (
        <ComposerAttachments
          attachments={activeAttachments}
          onRemove={mode === "manual" ? start.handleRemoveAttachment : handleRemoveKeeperFile}
          onRetry={mode === "manual" ? start.handleRetryAttachment : handleRetryKeeperFile}
        />
      ) : null}

      <Textarea
        ref={fieldRef}
        variant="filled"
        autoGrow
        rows={4}
        maxRows={7}
        aria-label={mode === "manual" ? "输入首条消息" : `给 ${keeperName} 的话`}
        placeholder={
          mode === "manual"
            ? start.effectiveRole === "leader"
              ? "说说要做的事，第一句会当成任务标题"
              : "输入首条消息"
            : "交代目标或要查的问题…"
        }
        value={currentDraft}
        onChange={(event) => {
          const val = event.currentTarget.value;
          composition.markEdit(val);
          if (mode === "manual") {
            start.setDraft(val);
          } else {
            setKeeperDraft(val);
            if (keeperResult?.tone === "error") setKeeperResult(null);
          }
        }}
        {...composition.handlers}
        onKeyDown={(event) => {
          const action = enterAction(composition.keyDown(event), false);
          if (action) {
            event.preventDefault();
            submitCurrent();
          }
        }}
      />

      {mode === "manual" ? manualError ?? manualWarning : null}
      {mode === "keeper" && keeperBlocking ? <Notice tone="warning">{keeperBlocking}</Notice> : null}
      {mode === "keeper" && keeperResult ? (
        <Notice
          tone={keeperResult.tone}
          onOpen={
            keeperResult.tone === "done" && keeper
              ? () => {
                  onClose();
                  onOpen(keeper.id);
                }
              : undefined
          }
          onDismiss={() => setKeeperResult(null)}
        >
          {keeperResult.text}
        </Notice>
      ) : null}

      <div className="flex items-center justify-between gap-2 pt-1">
        <div>
          {canAttach ? (
            <>
              <input
                ref={fileInputRef}
                type="file"
                multiple
                className="sr-only"
                aria-label="选择要上传的附件"
                onChange={(event) => {
                  const files = event.currentTarget.files ? Array.from(event.currentTarget.files) : [];
                  event.currentTarget.value = "";
                  if (files.length === 0) return;
                  if (mode === "manual") start.handleAddFiles(files);
                  else handleKeeperFiles(files);
                }}
              />
              <IconButton
                icon={AttachIcon}
                size="sm"
                variant="ghost"
                label="添加附件"
                disabled={isBusy}
                onClick={() => fileInputRef.current?.click()}
              />
            </>
          ) : null}
        </div>
        <Button type="submit" variant="primary" size="lg" busy={isBusy} disabled={sendDisabled}>
          发送
        </Button>
      </div>
    </form>
  );
}
