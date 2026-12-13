import { useEffect, useId, useMemo, useRef, useState } from "react";

import { formatHomePath } from "@/model/addProject";
import { attachmentKind } from "@/model/attachments";
import { attachmentSendBlock } from "@/model/draftFiles";
import { prepareDraftFile } from "@/model/draftImage";
import { modelName } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { machineScopeKey, RUNTIME_DISABLED_MESSAGE, RUNTIME_OFFLINE_MESSAGE, scopeForSession } from "@/model/machine";
import { useDraftId } from "@/model/messageId";
import { NAMES } from "@/model/names";
import { projectById, projectKeepers, projectRuntimeIssue, sessionById } from "@/model/selectors";
import { taskSessionTitle, type TaskEntry } from "@/model/tasks";
import {
  failureText,
  putBack,
  type LauncherOption,
  type StartLeaderInput,
  type StartWorkerInput,
  type UploadedFile,
} from "@/model/transport";
import type { AgentKind, HubSnapshot, SessionView } from "@/model/types";
import { agentName, permissionModeName } from "@/model/words";
import { ProjectAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { AttachmentStrip, type ComposerAttachment } from "@/ui/ComposerAttachments";
import { EmptyState } from "@/ui/EmptyState";
import { enterAction } from "@/ui/enterToSend";
import { Field } from "@/ui/Field";
import {
  AddIcon,
  AskKeeperIcon,
  AttachIcon,
  BranchIcon,
  CloseIcon,
  ComputerIcon,
  DoneIcon,
  ExpandIcon,
  ProjectKeeperIcon,
  SearchIcon,
  SendIcon,
} from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Input } from "@/ui/Input";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { OverlaySheet, OverlaySheetClose, OverlaySheetTitle } from "@/ui/Overlay";
import { Popover } from "@/ui/Popover";
import { Sheet } from "@/ui/Sheet";
import { useComposerComposition } from "@/ui/useComposerComposition";

import type { OpenSession } from "../parts";
import { useDispatchDraft } from "../place";
import {
  DANGEROUS_PERMISSION_MODES,
  normalizeAgentKind,
  type StartProjectTarget,
} from "../start/startModel";
import { rememberLastKeeper } from "../start/startPrefs";
import { useStartSession, type StartPageSeed } from "../start/useStartSession";
import { firstSentenceTitle, sanitizeBranchName, worktreePath } from "../start/worktreeSlug";
import type { AddedProjectRequest } from "./DispatchSheet";
import { AgentCircle } from "./SwipeableTaskRow";

export type NewTaskSheetMode =
  | { kind: "task"; machineId?: string; projectId?: string; seed?: StartPageSeed }
  | { kind: "leader"; task: TaskEntry }
  | { kind: "worker"; task: TaskEntry; defaultParentLeaderId?: string };

const CANONICAL_AGENTS: readonly AgentKind[] = ["claude", "codex", "pi", "agy", "grok"];
const DEFAULT_PERMISSION_MODES = new Set(["default", "on-request:workspace-write"]);
const MAX_FILES = 10;
const MB = 1024 * 1024;

function fileLimitMb(mime: string): number {
  return mime.startsWith("image/") ? 20 : mime.startsWith("video/") ? 500 : 100;
}

const isStandardEnv = (id: string) => id === "native" || id === "runtime" || id.startsWith("wsl:");

function keeperForTarget(
  hub: HubSnapshot,
  projectId: string,
  target: StartProjectTarget | undefined,
): SessionView | undefined {
  if (!projectId) return undefined;
  const keepers = projectKeepers(hub, projectId);
  if (keepers.length === 0) return undefined;
  if (!target) return keepers[0];
  return keepers.find((k) => {
    const scope = scopeForSession(hub, k);
    if (scope.key !== target.machineKey) return false;
    if (k.envId && target.envId && k.envId !== target.envId) {
      const sameScope =
        machineScopeKey(k.machineId || scope.machineId, k.envId) ===
        machineScopeKey(target.machineId, target.envId);
      if (!sameScope || !isStandardEnv(k.envId) || !isStandardEnv(target.envId)) return false;
    }
    return true;
  });
}

function keeperLocationKey(target: StartProjectTarget): string {
  return `${target.projectId}@${target.machineKey}`;
}

interface KeeperAttachment extends ComposerAttachment {
  file: File;
  mime: string;
  uploaded?: UploadedFile;
  sessionId: string;
}

interface TargetMachineGroup {
  key: string;
  label: string;
  online: boolean;
  items: StartProjectTarget[];
}

function groupTargetsByMachine(targets: readonly StartProjectTarget[]): TargetMachineGroup[] {
  const map = new Map<string, TargetMachineGroup>();
  for (const item of targets) {
    const existing = map.get(item.machineKey);
    if (existing) {
      existing.items.push(item);
    } else {
      map.set(item.machineKey, {
        key: item.machineKey,
        label: item.machineLabel,
        online: item.online,
        items: [item],
      });
    }
  }
  return [...map.values()].sort(
    (a, b) => Number(b.online) - Number(a.online) || a.label.localeCompare(b.label),
  );
}

interface AgentMenuEntry {
  kind: AgentKind;
  label: string;
  launcher?: LauncherOption;
  installed: boolean;
  detail?: string;
}

function buildAgentEntries(launchers: readonly LauncherOption[], loaded: boolean): AgentMenuEntry[] {
  const used = new Set<string>();
  const entries: AgentMenuEntry[] = [];

  for (const kind of CANONICAL_AGENTS) {
    const matching = launchers.filter((l) => normalizeAgentKind(l.agent || l.name) === kind);
    if (matching.length > 0) {
      for (const launcher of matching) {
        used.add(launcher.name);
        const fullName = agentName(kind);
        const desc = launcher.description?.trim();
        entries.push({
          kind,
          label: fullName,
          launcher,
          installed: true,
          ...(desc && desc !== fullName ? { detail: desc } : {}),
        });
      }
    } else if (loaded) {
      entries.push({
        kind,
        label: agentName(kind),
        installed: false,
        detail: "未安装",
      });
    }
  }

  for (const launcher of launchers) {
    if (used.has(launcher.name)) continue;
    const kind = normalizeAgentKind(launcher.agent || launcher.name);
    entries.push({
      kind,
      label: launcher.description?.trim() || agentName(kind),
      launcher,
      installed: true,
    });
  }

  return entries;
}

/**
 * Unified mobile / Fold sheet for 「新建任务」「新建 Leader」「新建 Worker」
 * (docs/layout.md 14.3, 13.4, 13.7; design-system 7.3; multiplatform 3.5, 5.1).
 */
export function NewTaskSheet({
  open,
  mode,
  onOpenChange,
  onOpen,
  addedProject,
  onOpenAddProject,
}: {
  open: boolean;
  mode: NewTaskSheetMode;
  onOpenChange: (open: boolean) => void;
  onOpen: OpenSession;
  addedProject?: AddedProjectRequest;
  onOpenAddProject?: () => void;
}) {
  const [busy, setBusy] = useState(false);

  const sheetTitle =
    mode.kind === "leader" ? "新建 Leader" : mode.kind === "worker" ? "新建 Worker" : "新建任务";

  const bodyKey =
    mode.kind === "task"
      ? `task|${mode.machineId ?? mode.seed?.machineId ?? ""}|${mode.projectId ?? mode.seed?.projectId ?? ""}`
      : `${mode.kind}|${mode.task.id}|${mode.kind === "worker" ? (mode.defaultParentLeaderId ?? "") : ""}`;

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
          <OverlaySheetTitle className="min-w-0 flex-1">
            <span className="truncate text-lg font-medium text-text">{sheetTitle}</span>
          </OverlaySheetTitle>
          <OverlaySheetClose
            render={
              <IconButton
                icon={CloseIcon}
                label={`关闭${sheetTitle}`}
                size="sm"
                shape="round"
                variant="ghost"
                noTooltip
              />
            }
          />
        </div>
      }
    >
      {open ? (
        <NewTaskSheetBody
          key={bodyKey}
          mode={mode}
          addedProject={addedProject}
          onBusyChange={setBusy}
          onClose={() => onOpenChange(false)}
          onOpen={onOpen}
          onOpenAddProject={onOpenAddProject}
        />
      ) : null}
    </OverlaySheet>
  );
}

function NewTaskSheetBody({
  mode,
  addedProject,
  onBusyChange,
  onClose,
  onOpen,
  onOpenAddProject,
}: {
  mode: NewTaskSheetMode;
  addedProject?: AddedProjectRequest;
  onBusyChange: (busy: boolean) => void;
  onClose: () => void;
  onOpen: OpenSession;
  onOpenAddProject?: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const draftId = useDraftId();
  const branchInputId = useId();
  const baseInputId = useId();
  const [sharedDraft, setSharedDraft] = useDispatchDraft();
  const [subtaskDraft, setSubtaskDraft] = useState("");

  const isTaskMode = mode.kind === "task";
  const externalDraft = useMemo(
    () =>
      isTaskMode
        ? { value: sharedDraft, setValue: setSharedDraft }
        : { value: subtaskDraft, setValue: setSubtaskDraft },
    [isTaskMode, setSharedDraft, sharedDraft, subtaskDraft],
  );

  const taskLeaders = useMemo(() => {
    if (mode.kind === "task") return [];
    const ids = mode.task.leaderIds.length > 0 ? mode.task.leaderIds : mode.task.allLeaderIds;
    return ids.map((id) => sessionById(hub, id)).filter((s): s is SessionView => Boolean(s));
  }, [hub, mode]);

  const [parentLeaderId, setParentLeaderId] = useState<string>(() => {
    if (mode.kind === "worker") {
      return mode.defaultParentLeaderId ?? taskLeaders[0]?.id ?? "";
    }
    return taskLeaders[0]?.id ?? "";
  });
  const effectiveParentLeader =
    taskLeaders.find((s) => s.id === parentLeaderId) ?? taskLeaders[0];

  const seed = useMemo<StartPageSeed | undefined>(() => {
    if (mode.kind === "task") {
      if (mode.seed) {
        return {
          ...mode.seed,
          ...(mode.machineId ? { machineId: mode.machineId } : {}),
          ...(mode.projectId ? { projectId: mode.projectId } : {}),
          role: "leader",
        };
      }
      if (mode.machineId || mode.projectId) {
        return {
          ...(mode.machineId ? { machineId: mode.machineId } : {}),
          ...(mode.projectId ? { projectId: mode.projectId } : {}),
          role: "leader",
        };
      }
      return { role: "leader" };
    }
    const baseLeader = effectiveParentLeader;
    return {
      projectId: mode.task.projectId,
      machineId: mode.task.machineId ?? baseLeader?.machineId,
      envId: baseLeader?.envId,
      role: "leader",
      initialWorktree: false,
    };
  }, [effectiveParentLeader, mode]);

  const start = useStartSession({
    seed,
    enabled: true,
    externalDraft,
    onStarted: (id) => {
      onClose();
      onOpen(id);
    },
  });

  // In task mode, allow picking any target; default prefers an online target.
  const [pickerOpen, setPickerOpen] = useState(false);
  const [pickerQuery, setPickerQuery] = useState("");
  const [modelSheetOpen, setModelSheetOpen] = useState(false);
  const [selectedKeeper, setSelectedKeeper] = useState(false);
  const [appliedAddSeq, setAppliedAddSeq] = useState(addedProject?.seq ?? 0);

  // Sync a newly added project from AddProjectSheet in place without replacing PhoneH stack.
  const pendingAddedTarget =
    addedProject && addedProject.seq !== appliedAddSeq
      ? (start.targets.find((t) => t.projectId === addedProject.projectId && t.online) ??
        start.targets.find((t) => t.projectId === addedProject.projectId))
      : undefined;
  if (addedProject && addedProject.seq !== appliedAddSeq && pendingAddedTarget) {
    setAppliedAddSeq(addedProject.seq);
  }
  const syncedAddSeqRef = useRef(addedProject?.seq ?? 0);
  const syncAddedRef = useRef<() => void>(() => {});
  useEffect(() => {
    syncAddedRef.current = () => {
      if (!addedProject) return;
      const hit =
        start.targets.find((t) => t.projectId === addedProject.projectId && t.online) ??
        start.targets.find((t) => t.projectId === addedProject.projectId);
      if (hit) start.handleSelectProject(hit, { recordRecent: true });
    };
  });
  useEffect(() => {
    if (appliedAddSeq === syncedAddSeqRef.current) return;
    syncedAddSeqRef.current = appliedAddSeq;
    syncAddedRef.current();
  }, [appliedAddSeq]);

  const activeTarget = start.target;
  const projectId = activeTarget?.projectId || (mode.kind !== "task" ? mode.task.projectId ?? "" : "");
  const projectName =
    activeTarget?.projectName ||
    (projectId ? projectById(hub, projectId)?.name : undefined) ||
    (mode.kind !== "task" ? mode.task.projectName : undefined) ||
    projectId;
  const keeper = isTaskMode && projectId ? keeperForTarget(hub, projectId, activeTarget) : undefined;
  const keeperName = NAMES.keeper(projectName);

  // Fall back to Keeper automatically only when target has no runtime for direct launch.
  const canLaunchAgent = Boolean(activeTarget?.online && activeTarget.hasRuntime);
  const effectiveKeeperMode = isTaskMode && Boolean(projectId) && (selectedKeeper || (!canLaunchAgent && Boolean(keeper)));

  // Keeper upload & send state.
  const [keeperBusy, setKeeperBusy] = useState(false);
  const [subtaskBusy, setSubtaskBusy] = useState(false);
  const [localNotice, setLocalNotice] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  const [keeperFiles, setKeeperFiles] = useState<KeeperAttachment[]>([]);
  const keeperFilesRef = useRef<KeeperAttachment[]>([]);
  const keeperControllers = useRef(new Map<string, AbortController>());
  const fileInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    keeperFilesRef.current = keeperFiles;
  }, [keeperFiles]);

  useEffect(() => {
    const controllers = keeperControllers.current;
    return () => {
      for (const c of controllers.values()) c.abort();
      controllers.clear();
      for (const item of keeperFilesRef.current) {
        if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
      }
    };
  }, []);

  const isBusy = start.sending || keeperBusy || subtaskBusy;
  useEffect(() => {
    onBusyChange(isBusy);
    return () => onBusyChange(false);
  }, [isBusy, onBusyChange]);

  const clearKeeperFiles = () => {
    for (const item of keeperFilesRef.current) {
      keeperControllers.current.get(item.id)?.abort();
      if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
    }
    keeperControllers.current.clear();
    setKeeperFiles([]);
  };

  const runKeeperUpload = (item: KeeperAttachment, sessionId: string) => {
    keeperControllers.current.get(item.id)?.abort();
    const controller = new AbortController();
    keeperControllers.current.set(item.id, controller);
    const { signal } = controller;
    void (async () => {
      try {
        const { blob, name } = await prepareDraftFile(item.file, item.name, signal);
        signal.throwIfAborted();
        const uploaded = await transport.upload(sessionId, blob, name, signal);
        if (signal.aborted) return;
        setKeeperFiles((prev) =>
          prev.map((att) =>
            att.id === item.id && att.sessionId === sessionId
              ? { ...att, state: "done", uploaded, error: undefined }
              : att,
          ),
        );
      } catch (cause) {
        if (signal.aborted) return;
        const reason = cause instanceof Error ? cause.message : String(cause);
        setKeeperFiles((prev) =>
          prev.map((att) =>
            att.id === item.id && att.sessionId === sessionId
              ? { ...att, state: "failed", uploaded: undefined, error: `${att.name} 没传上去：${reason}` }
              : att,
          ),
        );
      } finally {
        if (keeperControllers.current.get(item.id) === controller) {
          keeperControllers.current.delete(item.id);
        }
      }
    })();
  };

  const handleKeeperFiles = (files: File[]) => {
    if (!keeper || !transport.canUpload(keeper.id)) return;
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
    if (firstError) setLocalNotice({ tone: "error", text: firstError });
    if (added.length > 0) {
      setKeeperFiles((prev) => [...prev, ...added]);
      for (const item of added) runKeeperUpload(item, keeper.id);
    }
  };

  const handleRemoveKeeperFile = (id: string) => {
    keeperControllers.current.get(id)?.abort();
    keeperControllers.current.delete(id);
    setKeeperFiles((prev) => {
      const hit = prev.find((item) => item.id === id);
      if (hit?.previewUrl) URL.revokeObjectURL(hit.previewUrl);
      return prev.filter((item) => item.id !== id);
    });
  };

  const handleRetryKeeperFile = (id: string) => {
    if (!keeper || !transport.canUpload(keeper.id)) return;
    const hit = keeperFilesRef.current.find((item) => item.id === id);
    if (!hit || hit.state !== "failed") return;
    const next: KeeperAttachment = { ...hit, sessionId: keeper.id, state: "uploading", error: undefined };
    setKeeperFiles((prev) => prev.map((item) => (item.id === id ? next : item)));
    runKeeperUpload(next, keeper.id);
  };

  // Cross-computer recent online targets strip (layout 14.3).
  const recentTargets = useMemo(() => {
    const onlineTargets = start.targets.filter((t) => t.online);
    const byKey = new Map(onlineTargets.map((t) => [t.key, t]));
    const ordered: StartProjectTarget[] = [];
    const seen = new Set<string>();
    if (activeTarget) seen.add(activeTarget.key);
    for (const key of start.prefs.recentProjects) {
      const hit = byKey.get(key) ?? onlineTargets.find((t) => t.projectId === key);
      if (hit && !seen.has(hit.key)) {
        seen.add(hit.key);
        ordered.push(hit);
      }
    }
    for (const item of onlineTargets) {
      if (ordered.length >= 4) break;
      if (!seen.has(item.key)) {
        seen.add(item.key);
        ordered.push(item);
      }
    }
    return ordered.slice(0, 4);
  }, [activeTarget, start.prefs.recentProjects, start.targets]);

  const pickerGroups = useMemo(() => {
    const q = pickerQuery.trim().toLowerCase();
    const list = q
      ? start.targets.filter((item) =>
          `${item.projectName} ${item.machineLabel} ${item.dir} ${item.branch}`.toLowerCase().includes(q),
        )
      : start.targets;
    return groupTargetsByMachine(list);
  }, [pickerQuery, start.targets]);

  const agentEntries = useMemo(
    () => buildAgentEntries(start.launchers, start.launchersLoaded),
    [start.launchers, start.launchersLoaded],
  );
  const activeAgent = normalizeAgentKind(start.activeLauncher?.agent || start.activeLauncher?.name);

  const currentDraft = start.effectiveDraft;
  const trimmed = currentDraft.trim();
  const composition = useComposerComposition(currentDraft);

  // Keeper validation
  const runtimeIssue = projectId && !keeper ? projectRuntimeIssue(hub, projectId, activeTarget?.machineKey) : undefined;
  const keeperBlocking =
    runtimeIssue === "missing"
      ? RUNTIME_DISABLED_MESSAGE
      : runtimeIssue === "offline"
        ? RUNTIME_OFFLINE_MESSAGE
        : !keeper && activeTarget && !activeTarget.online
          ? `${activeTarget.machineLabel} 当前离线`
          : undefined;
  const canAttachKeeper = Boolean(keeper && transport.canUpload(keeper.id));
  const keeperUploadBlock = attachmentSendBlock(keeperFiles, keeperBusy);
  const deliverableUploads = keeper
    ? keeperFiles.filter((f) => f.state === "done" && Boolean(f.uploaded) && f.sessionId === keeper.id)
    : [];
  const canSendKeeper = Boolean(
    projectId &&
      (trimmed.length > 0 || deliverableUploads.length > 0) &&
      !keeperBusy &&
      !keeperBlocking &&
      !keeperUploadBlock,
  );

  // Leader / Worker subtask validation
  const subtaskUploads = start.attachments.flatMap((item) => (item.uploaded ? [item.uploaded] : []));
  const subtaskUploadBlock = attachmentSendBlock(start.attachments, subtaskBusy);
  const canSendSubtask = Boolean(
    activeTarget &&
      activeTarget.online &&
      activeTarget.hasRuntime &&
      start.activeLauncher &&
      (mode.kind !== "worker" || Boolean(effectiveParentLeader && !effectiveParentLeader.ended)) &&
      (trimmed.length > 0 || subtaskUploads.length > 0) &&
      !subtaskBusy &&
      !subtaskUploadBlock,
  );

  const submitKeeper = () => {
    if (!canSendKeeper || !projectId) return;
    const text = trimmed;
    const uploaded = deliverableUploads.flatMap((f) => (f.uploaded ? [f.uploaded] : []));
    const targetKey = activeTarget ? keeperLocationKey(activeTarget) : projectId;
    setKeeperBusy(true);
    setLocalNotice(null);
    start.setDraft("");

    const req =
      keeper && uploaded.length > 0
        ? transport.send(keeper.id, text, undefined, draftId.for(text), uploaded).then(() => {
            draftId.sent();
            return keeper.id;
          })
        : transport.askKeeper(projectId, text, activeTarget?.machineKey);

    req
      .then(
        (opened) => {
          start.updatePrefs((prev) => rememberLastKeeper(prev, targetKey));
          clearKeeperFiles();
          const dest = opened || keeper?.id;
          if (dest) {
            onClose();
            onOpen(dest);
            return;
          }
          setLocalNotice({ tone: "done", text: `已发给 ${keeperName}` });
        },
        (cause: unknown) => {
          if (putBack(cause)) start.setDraft(text);
          setLocalNotice({ tone: "error", text: failureText("没发出去", cause) });
        },
      )
      .finally(() => setKeeperBusy(false));
  };

  const submitSubtask = () => {
    if (mode.kind === "task" || !canSendSubtask || !activeTarget || !start.activeLauncher) return;
    const text = trimmed;
    const effectiveBase = start.baseOverride.trim() || start.detectedBase || undefined;
    const resolvedBranch = sanitizeBranchName(start.branchOverride) || start.autoSlug;
    const worktree = start.effectiveWorktreeOn
      ? {
          branch: resolvedBranch,
          ...(effectiveBase ? { base: effectiveBase } : {}),
        }
      : undefined;

    setSubtaskBusy(true);
    setLocalNotice(null);

    if (mode.kind === "leader") {
      if (!transport.startLeader) {
        setSubtaskBusy(false);
        setLocalNotice({ tone: "error", text: "这台 Firelink 不支持新建 Leader" });
        return;
      }
      const sharedCwd = effectiveParentLeader?.cwd || activeTarget.dir;
      const input: StartLeaderInput = {
        machineId: activeTarget.machineId,
        envId: activeTarget.envId,
        launcher: start.activeLauncher.name,
        cwd: worktree ? activeTarget.dir : sharedCwd,
        ...(activeTarget.projectId ? { projectId: activeTarget.projectId } : {}),
        taskId: mode.task.id,
        title: text ? firstSentenceTitle(text, `${projectName} Leader`) : `${projectName} Leader`,
        prompt: text,
        ...(start.model ? { model: start.model } : {}),
        ...(start.effort ? { effort: start.effort } : {}),
        ...(start.permissionMode ? { permissionMode: start.permissionMode } : {}),
        ...(subtaskUploads.length > 0 ? { attachments: subtaskUploads } : {}),
        ...(worktree ? { worktree } : {}),
      };
      void transport
        .startLeader(input)
        .then(
          (created) => {
            start.setDraft("");
            onClose();
            onOpen(created.id);
          },
          (cause: unknown) => {
            setLocalNotice({ tone: "error", text: failureText("没开成 Leader", cause) });
          },
        )
        .finally(() => setSubtaskBusy(false));
      return;
    }

    if (!transport.startWorker || !effectiveParentLeader) {
      setSubtaskBusy(false);
      setLocalNotice({ tone: "error", text: "这台 Firelink 不支持新建 Worker" });
      return;
    }
    const input: StartWorkerInput = {
      parentId: effectiveParentLeader.id,
      launcher: start.activeLauncher.name,
      ...(worktree ? { cwd: activeTarget.dir, worktree } : {}),
      title: text ? firstSentenceTitle(text, "新 Worker") : "新 Worker",
      prompt: text,
      ...(start.model ? { model: start.model } : {}),
      ...(start.effort ? { effort: start.effort } : {}),
      ...(start.permissionMode ? { permissionMode: start.permissionMode } : {}),
      ...(subtaskUploads.length > 0 ? { attachments: subtaskUploads } : {}),
    };
    void transport
      .startWorker(input)
      .then(
        (created) => {
          start.setDraft("");
          onClose();
          onOpen(created.id);
        },
        (cause: unknown) => {
          setLocalNotice({ tone: "error", text: failureText("没开成 Worker", cause) });
        },
      )
      .finally(() => setSubtaskBusy(false));
  };

  const submitCurrent = () => {
    if (isTaskMode) {
      if (effectiveKeeperMode) submitKeeper();
      else start.handleSend(start.effectiveDraft);
    } else {
      submitSubtask();
    }
  };

  if (isTaskMode && start.targets.length === 0 && hub.projects.length === 0) {
    return (
      <EmptyState
        icon={AskKeeperIcon}
        title="没有项目"
        detail="添加一个项目文件夹后就能新建任务。"
        action={
          onOpenAddProject ? (
            <Button variant="secondary" onClick={onOpenAddProject}>
              添加项目
            </Button>
          ) : undefined
        }
      />
    );
  }

  const canAttach = effectiveKeeperMode ? canAttachKeeper : start.canUploadHere;
  const activeAttachments = effectiveKeeperMode ? keeperFiles : start.attachments;
  const sendDisabled = isTaskMode
    ? effectiveKeeperMode
      ? !canSendKeeper
      : Boolean(start.sendBlocked)
    : !canSendSubtask;

  const isNonDefaultPerm = Boolean(
    start.permissionMode && !DEFAULT_PERMISSION_MODES.has(start.permissionMode),
  );
  const modelPillText = [
    start.model ? modelName(start.model) : "",
    start.effort && start.effort !== "default" ? start.effort : "",
  ]
    .filter(Boolean)
    .join(" · ");

  const worktreeOffLabel =
    mode.kind === "worker" ? "Leader 的 worktree" : mode.kind === "leader" ? "同一个 worktree" : "项目目录";
  const worktreePreview = activeTarget
    ? formatHomePath(
        worktreePath(activeTarget.dir, sanitizeBranchName(start.branchOverride) || start.autoSlug),
        "/home/me",
      )
    : "";

  const pillClass =
    "inline-flex h-7 max-w-full shrink-0 cursor-pointer items-center gap-1 rounded-full border-hairline border-border-strong bg-surface px-2 text-xs font-medium text-secondary whitespace-nowrap outline-none select-none press hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45";

  return (
    <form
      data-new-task-sheet={mode.kind}
      onSubmit={(e) => {
        e.preventDefault();
        submitCurrent();
      }}
      className="flex flex-col gap-3"
    >
      {isTaskMode ? (
        <div className="flex flex-col gap-2">
          <button
            type="button"
            data-start-project-trigger=""
            aria-label={
              activeTarget
                ? `选择电脑和项目，当前 ${activeTarget.machineLabel} · ${activeTarget.projectName}`
                : "选择电脑和项目"
            }
            onClick={() => setPickerOpen(true)}
            className="flex h-11 w-full cursor-pointer items-center gap-2 rounded-lg border-hairline border-border bg-surface px-3 text-left text-base font-medium text-text shadow-xs outline-none select-none press hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45"
          >
            <ComputerIcon aria-hidden className="size-4 shrink-0 text-secondary" />
            {activeTarget ? (
              <>
                <span className="truncate">{activeTarget.machineLabel}</span>
                <span aria-hidden className="shrink-0 font-normal text-tertiary">
                  ·
                </span>
                <ProjectAvatar
                  project={activeTarget.projectName}
                  projectId={activeTarget.projectId}
                  repoAvatar={activeTarget.repoAvatar}
                  size="xs"
                />
                <span className="min-w-0 flex-1 truncate">{activeTarget.projectName}</span>
              </>
            ) : (
              <span className="min-w-0 flex-1 truncate text-secondary">选择电脑和项目</span>
            )}
            <ExpandIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
          </button>

          {recentTargets.length > 0 ? (
            <div
              data-recent-targets=""
              aria-label="最近使用的项目"
              className="flex gap-1.5 overflow-x-auto overscroll-x-contain pb-0.5"
            >
              {recentTargets.map((item) => (
                <button
                  key={item.key}
                  type="button"
                  data-recent-target={item.key}
                  onClick={() => {
                    clearKeeperFiles();
                    setLocalNotice(null);
                    start.handleSelectProject(item, { recordRecent: true });
                  }}
                  className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-hairline border-border-strong bg-surface px-2 text-xs text-secondary whitespace-nowrap outline-none select-none press hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45"
                >
                  <ProjectAvatar
                    project={item.projectName}
                    projectId={item.projectId}
                    repoAvatar={item.repoAvatar}
                    size="xs"
                  />
                  <span>{`${item.machineLabel} · ${item.projectName}`}</span>
                </button>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}

      <div className="flex flex-col gap-2 rounded-2xl border-hairline border-border bg-surface p-3 shadow-xs transition-colors duration-fast ease-out focus-within:border-border-strong">
        {activeAttachments.length > 0 ? (
          <AttachmentStrip
            attachments={activeAttachments}
            onRemove={effectiveKeeperMode ? handleRemoveKeeperFile : start.handleRemoveAttachment}
            onRetry={effectiveKeeperMode ? handleRetryKeeperFile : start.handleRetryAttachment}
          />
        ) : null}

        <textarea
          rows={4}
          aria-label={isTaskMode ? "任务描述" : mode.kind === "leader" ? "Leader 任务描述" : "Worker 任务描述"}
          placeholder={isTaskMode ? "描述任务，@ 引用文件" : "描述任务…"}
          value={currentDraft}
          className="block w-full min-w-0 resize-none bg-transparent px-1 py-0.5 text-md text-text outline-none placeholder:text-placeholder"
          onChange={(event) => {
            const val = event.currentTarget.value;
            composition.markEdit(val);
            start.setDraft(val);
            if (localNotice?.tone === "error") setLocalNotice(null);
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

        <div data-new-task-controls="" className="flex flex-wrap items-center gap-1.5 pt-1">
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
                  if (effectiveKeeperMode) handleKeeperFiles(files);
                  else start.handleAddFiles(files);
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

          {mode.kind === "worker" && taskLeaders.length > 1 && effectiveParentLeader ? (
            <Menu
              trigger={
                <button type="button" data-parent-leader-pill="" className={pillClass}>
                  <AgentCircle agent={effectiveParentLeader.agent} size="xs" />
                  <span className="truncate">{taskSessionTitle(effectiveParentLeader)}</span>
                  <ExpandIcon aria-hidden className="size-3 shrink-0 text-tertiary" />
                </button>
              }
            >
              {taskLeaders.map((leader) => {
                const isSelected = leader.id === effectiveParentLeader.id;
                return (
                  <MenuItem
                    key={leader.id}
                    icon={isSelected ? DoneIcon : undefined}
                    inset={!isSelected}
                    onSelect={() => setParentLeaderId(leader.id)}
                  >
                    {taskSessionTitle(leader)}
                  </MenuItem>
                );
              })}
            </Menu>
          ) : null}

          <Menu
            trigger={
              <button type="button" data-new-task-agent="" className={pillClass}>
                {effectiveKeeperMode ? (
                  <>
                    <ProjectKeeperIcon aria-hidden className="size-3.5 shrink-0 text-secondary" />
                    <span className="truncate text-text">{keeperName}</span>
                  </>
                ) : (
                  <>
                    <AgentCircle agent={activeAgent} size="xs" />
                    <span className="truncate text-text">
                      {start.activeLauncher ? agentName(activeAgent) : "Agent"}
                    </span>
                  </>
                )}
                <ExpandIcon aria-hidden className="size-3 shrink-0 text-tertiary" />
              </button>
            }
          >
            {agentEntries.map((entry) => {
              const isSelected =
                !effectiveKeeperMode &&
                Boolean(entry.launcher && start.activeLauncher?.name === entry.launcher.name);
              return (
                <MenuItem
                  key={entry.launcher ? entry.launcher.name : `missing:${entry.kind}`}
                  icon={isSelected ? DoneIcon : undefined}
                  inset={!isSelected}
                  disabled={!entry.installed || !canLaunchAgent}
                  detail={entry.detail}
                  onSelect={() => {
                    if (!entry.launcher) return;
                    setSelectedKeeper(false);
                    setLocalNotice(null);
                    start.handleLauncherChange(entry.launcher.name);
                  }}
                >
                  {entry.label}
                </MenuItem>
              );
            })}
            {isTaskMode && projectId ? (
              <>
                {agentEntries.length > 0 ? <MenuSeparator /> : null}
                <MenuItem
                  icon={effectiveKeeperMode ? DoneIcon : ProjectKeeperIcon}
                  onSelect={() => {
                    setSelectedKeeper(true);
                    setLocalNotice(null);
                  }}
                >
                  {keeperName}
                </MenuItem>
              </>
            ) : null}
          </Menu>

          {!effectiveKeeperMode && (start.model || start.effortOptions.length > 0 || start.permissionOptions.length > 0) ? (
            <button
              type="button"
              data-new-task-model=""
              onClick={() => setModelSheetOpen(true)}
              className={pillClass}
            >
              <span className="truncate">{modelPillText || "模型"}</span>
              <ExpandIcon aria-hidden className="size-3 shrink-0 text-tertiary" />
            </button>
          ) : null}

          {!effectiveKeeperMode && isNonDefaultPerm && start.permissionMode ? (
            <button
              type="button"
              data-new-task-permission=""
              onClick={() => setModelSheetOpen(true)}
              className={cn(
                pillClass,
                DANGEROUS_PERMISSION_MODES.has(start.permissionMode) && "border-warning text-warning",
              )}
            >
              <span className="truncate">{permissionModeName(start.permissionMode)}</span>
            </button>
          ) : null}

          {!effectiveKeeperMode && start.showWorktreePill && start.liveIsGit ? (
            <Popover
              side="top"
              align="start"
              ariaLabel="worktree 设置"
              trigger={
                <button
                  type="button"
                  data-new-task-worktree={start.effectiveWorktreeOn ? "new" : "same"}
                  className={cn(pillClass, start.effectiveWorktreeOn && "text-text")}
                >
                  <BranchIcon aria-hidden className="size-3.5 shrink-0" />
                  <span className="truncate">
                    {start.effectiveWorktreeOn ? "新 worktree" : worktreeOffLabel}
                  </span>
                  <ExpandIcon aria-hidden className="size-3 shrink-0 text-tertiary" />
                </button>
              }
            >
              <div className="flex w-72 flex-col gap-3">
                <div className="flex flex-col gap-1">
                  <button
                    type="button"
                    onClick={() => start.handleWorktreeToggle(true)}
                    className={cn(
                      "flex min-h-ctl-md cursor-pointer items-center justify-between rounded-md px-2 text-sm text-text hover:bg-hover",
                      start.effectiveWorktreeOn && "bg-selected font-medium",
                    )}
                  >
                    <span>新 worktree</span>
                    {start.effectiveWorktreeOn ? <DoneIcon aria-hidden className="size-4 text-ink" /> : null}
                  </button>
                  <button
                    type="button"
                    onClick={() => start.handleWorktreeToggle(false)}
                    className={cn(
                      "flex min-h-ctl-md cursor-pointer items-center justify-between rounded-md px-2 text-sm text-text hover:bg-hover",
                      !start.effectiveWorktreeOn && "bg-selected font-medium",
                    )}
                  >
                    <span>{worktreeOffLabel}</span>
                    {!start.effectiveWorktreeOn ? <DoneIcon aria-hidden className="size-4 text-ink" /> : null}
                  </button>
                </div>
                {start.effectiveWorktreeOn ? (
                  <div className="flex flex-col gap-2 border-t-hairline border-border pt-2">
                    <Field id={branchInputId} label="分支名">
                      <Input
                        size="sm"
                        mono
                        value={start.branchOverride}
                        placeholder={start.autoSlug}
                        onChange={(e) => start.setBranchOverride(e.target.value)}
                      />
                    </Field>
                    <Field id={baseInputId} label="基于分支">
                      <Input
                        size="sm"
                        mono
                        value={start.baseOverride}
                        placeholder={start.detectedBase || "当前分支"}
                        onChange={(e) => start.setBaseOverride(e.target.value)}
                      />
                    </Field>
                    {worktreePreview ? (
                      <p className="truncate font-mono text-xs text-tertiary">{worktreePreview}</p>
                    ) : null}
                  </div>
                ) : null}
              </div>
            </Popover>
          ) : null}
        </div>
      </div>

      {!effectiveKeeperMode && start.error ? (
        <Notice tone="error" onDismiss={() => start.setError(null)}>
          {start.error}
        </Notice>
      ) : null}
      {!effectiveKeeperMode && start.launcherError ? (
        <Notice tone="error" onRetry={start.reloadLaunchers} retryText="重试" retryLabel="重新读取 Agent 列表">
          {start.launcherError}
        </Notice>
      ) : null}
      {!effectiveKeeperMode && activeTarget && !activeTarget.hasRuntime ? (
        <Notice tone="warning" live={false}>
          {RUNTIME_DISABLED_MESSAGE}
        </Notice>
      ) : null}
      {effectiveKeeperMode && keeperBlocking ? (
        <Notice tone="warning" live={false}>
          {keeperBlocking}
        </Notice>
      ) : null}
      {localNotice ? (
        <Notice tone={localNotice.tone} onDismiss={() => setLocalNotice(null)}>
          {localNotice.text}
        </Notice>
      ) : null}

      <div className="flex justify-end pt-1">
        <Button type="submit" variant="primary" size="lg" busy={isBusy} disabled={sendDisabled}>
          <SendIcon aria-hidden />
          发送
        </Button>
      </div>

      {isTaskMode ? (
        <Sheet open={pickerOpen} onOpenChange={setPickerOpen} title="电脑与项目" layout="fill">
          <div data-target-picker="" className="flex min-h-0 flex-1 flex-col gap-3">
            {start.targets.length > 4 ? (
              <Input
                size="sm"
                variant="filled"
                value={pickerQuery}
                onChange={(e) => setPickerQuery(e.target.value)}
                leading={<SearchIcon aria-hidden />}
                placeholder="搜索项目、电脑或路径"
                aria-label="搜索项目、电脑或路径"
              />
            ) : null}
            <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
              {pickerGroups.map((group) => (
                <section key={group.key} aria-label={group.label} className="flex flex-col gap-1">
                  <h3
                    className={cn(
                      "flex items-center gap-1.5 px-2 text-xs font-medium",
                      group.online ? "text-secondary" : "text-tertiary",
                    )}
                  >
                    <ComputerIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                    <span className="truncate">{group.label}</span>
                    {!group.online ? <span className="shrink-0">离线</span> : null}
                  </h3>
                  <ul className="flex flex-col gap-0.5">
                    {group.items.map((item) => {
                      const active = activeTarget?.key === item.key;
                      const offline = !item.online;
                      return (
                        <li key={item.key}>
                          <button
                            type="button"
                            disabled={offline}
                            data-target-option={item.key}
                            data-offline-target={offline ? "" : undefined}
                            onClick={() => {
                              if (offline) return;
                              clearKeeperFiles();
                              setLocalNotice(null);
                              start.handleSelectProject(item, { recordRecent: true });
                              setPickerOpen(false);
                              setPickerQuery("");
                            }}
                            className={cn(
                              "flex min-h-ctl-row w-full items-center gap-2 rounded-md px-2 py-1.5 text-left outline-none select-none",
                              offline
                                ? "cursor-not-allowed text-disabled"
                                : active
                                  ? "cursor-pointer bg-selected text-text"
                                  : "cursor-pointer text-text hover:bg-hover active:bg-selected",
                            )}
                          >
                            <ProjectAvatar
                              project={item.projectName}
                              projectId={item.projectId}
                              repoAvatar={item.repoAvatar}
                              size="xs"
                            />
                            <span className="flex min-w-0 flex-1 flex-col">
                              <span className="truncate text-sm font-medium">{item.projectName}</span>
                              <span className="truncate font-mono text-xs text-tertiary">
                                {formatHomePath(item.dir, "/home/me")}
                              </span>
                            </span>
                            {active ? <DoneIcon aria-hidden className="size-4 shrink-0 text-ink" /> : null}
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                </section>
              ))}
              {pickerGroups.length === 0 ? (
                <p className="px-2 py-4 text-center text-sm text-secondary">没有匹配的项目</p>
              ) : null}
            </div>
            {onOpenAddProject ? (
              <div className="shrink-0 border-t-hairline border-border pt-2">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setPickerOpen(false);
                    onOpenAddProject();
                  }}
                >
                  <AddIcon aria-hidden />
                  添加项目
                </Button>
              </div>
            ) : null}
          </div>
        </Sheet>
      ) : null}

      <Sheet open={modelSheetOpen} onOpenChange={setModelSheetOpen} title="模型与权限">
        <div data-model-columns="" className="flex flex-col gap-4">
          {start.modelOptions.length > 0 ? (
            <section aria-label="模型" className="flex flex-col gap-1">
              <h3 className="px-1 text-xs font-medium text-secondary">模型</h3>
              <div className="flex flex-col gap-0.5">
                {start.modelOptions.map((item) => {
                  const selected = start.model === item.value;
                  return (
                    <button
                      key={item.value}
                      type="button"
                      onClick={() => start.handleModelChange(item.value)}
                      className={cn(
                        "flex min-h-ctl-md cursor-pointer items-center justify-between gap-2 rounded-md px-2 text-left text-sm text-text hover:bg-hover",
                        selected && "bg-selected font-medium",
                      )}
                    >
                      <span className="truncate">{modelName(item.value)}</span>
                      {selected ? <DoneIcon aria-hidden className="size-4 shrink-0 text-ink" /> : null}
                    </button>
                  );
                })}
              </div>
            </section>
          ) : null}

          {start.effortOptions.length > 0 ? (
            <section aria-label="思考强度" className="flex flex-col gap-1">
              <h3 className="px-1 text-xs font-medium text-secondary">思考强度</h3>
              <div className="flex flex-wrap gap-1.5">
                {start.effortOptions.map((item) => {
                  const selected = start.effort === item;
                  return (
                    <button
                      key={item}
                      type="button"
                      onClick={() => start.handleEffortChange(item)}
                      className={cn(
                        "inline-flex h-8 cursor-pointer items-center rounded-lg border-hairline px-3 text-xs font-medium",
                        selected
                          ? "border-ink bg-ink text-on-ink"
                          : "border-border-strong bg-surface text-text hover:bg-hover",
                      )}
                    >
                      {item}
                    </button>
                  );
                })}
              </div>
            </section>
          ) : null}

          {start.permissionOptions.length > 0 ? (
            <section aria-label="权限模式" className="flex flex-col gap-1">
              <h3 className="px-1 text-xs font-medium text-secondary">权限模式</h3>
              <div className="flex flex-col gap-0.5">
                {start.permissionOptions.map((item) => {
                  const selected = start.permissionMode === item;
                  const dangerous = DANGEROUS_PERMISSION_MODES.has(item);
                  return (
                    <button
                      key={item}
                      type="button"
                      onClick={() => start.handlePermissionChange(item)}
                      className={cn(
                        "flex min-h-ctl-md cursor-pointer items-center justify-between gap-2 rounded-md px-2 text-left text-sm hover:bg-hover",
                        dangerous ? "text-warning" : "text-text",
                        selected && "bg-selected font-medium",
                      )}
                    >
                      <span className="truncate">{permissionModeName(item)}</span>
                      {selected ? <DoneIcon aria-hidden className="size-4 shrink-0 text-ink" /> : null}
                    </button>
                  );
                })}
              </div>
            </section>
          ) : null}

          {start.modelOptions.length === 0 &&
          start.effortOptions.length === 0 &&
          start.permissionOptions.length === 0 ? (
            <p className="text-sm text-secondary">没有可调项</p>
          ) : null}
        </div>
      </Sheet>
    </form>
  );
}
