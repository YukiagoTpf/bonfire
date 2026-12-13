import { useEffect, useMemo, useRef, useState } from "react";

import { attachmentKind } from "@/model/attachments";
import { attachmentSendBlock } from "@/model/draftFiles";
import { prepareDraftFile } from "@/model/draftImage";
import { modelName } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { machineScopeKey, RUNTIME_DISABLED_MESSAGE, RUNTIME_OFFLINE_MESSAGE, scopeForSession } from "@/model/machine";
import { useDraftId } from "@/model/messageId";
import { NAMES } from "@/model/names";
import { canOpenNewSession, projectById, projectKeepers, projectRuntimeIssue, sessionProjectKey, smithMachine } from "@/model/selectors";
import { failureText, putBack, type UploadedFile } from "@/model/transport";
import type { HubSnapshot, SessionView } from "@/model/types";
import { permissionModeName } from "@/model/words";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { AttachmentStrip, type ComposerAttachment } from "@/ui/ComposerAttachments";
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

export interface AddedProjectRequest {
  projectId: string;
  seq: number;
}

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

const isStandardEnv = (id: string) => id === "native" || id === "runtime" || id.startsWith("wsl:");

/** Find the live Keeper matching the exact picked machine + env (never falling back across envs such as WSL -> native). */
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
        machineScopeKey(k.machineId || scope.machineId, k.envId) === machineScopeKey(target.machineId, target.envId);
      if (!sameScope || !isStandardEnv(k.envId) || !isStandardEnv(target.envId)) return false;
    }
    return true;
  });
}

interface DefaultKeeperResolution {
  target?: StartProjectTarget;
  legacyProjectId?: string;
  fallbackNote?: string;
}

/** Full location key (`proj@machine/env`) so even the first location of a project never loses its machine on fallback. */
function keeperLocationKey(target: StartProjectTarget): string {
  return `${target.projectId}@${target.machineKey}`;
}

/**
 * Pick default Keeper target preserving full `proj@machine/env` location:
 * explicit > remembered last Keeper (with visible fallback if that location is gone/offline) > most recent Keeper session.
 */
function resolveDefaultKeeperTarget(
  hub: HubSnapshot,
  targets: readonly StartProjectTarget[],
  given: string | undefined,
  seedMachineId: string | undefined,
  seedEnvId: string | undefined,
  lastKeeperKey: string | undefined,
): DefaultKeeperResolution {
  const mostRecentKeeperTarget = (onlineOnly = false): StartProjectTarget | undefined => {
    const keepers = hub.sessions
      .filter((s) => s.role === "keeper")
      .sort((a, b) => Number(!b.ended) - Number(!a.ended) || b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));
    for (const k of keepers) {
      const pid = sessionProjectKey(hub, k);
      if (!pid) continue;
      const exact = targets.find(
        (t) =>
          t.projectId === pid
          && (!onlineOnly || t.online)
          && ((k.machineId && t.machineId === k.machineId && (!k.envId || t.envId === k.envId))
            || (!k.machineId && t.machineLabel === k.machine)),
      );
      if (exact) return exact;
      const byProj = targets.find((t) => t.projectId === pid && (!onlineOnly || t.online));
      if (byProj) return byProj;
    }
    return undefined;
  };

  if (given) {
    const exact = (seedMachineId && seedEnvId
      ? targets.find(
          (t) =>
            t.projectId === given
            && t.machineId === seedMachineId
            && machineScopeKey(t.machineId, t.envId) === machineScopeKey(seedMachineId, seedEnvId),
        )
      : undefined)
      ?? (seedMachineId
        ? targets.find((t) => t.projectId === given && t.machineId === seedMachineId)
        : undefined)
      ?? targets.find((t) => t.key === given || keeperLocationKey(t) === given)
      ?? targets.find((t) => t.projectId === given && t.online)
      ?? targets.find((t) => t.projectId === given);
    return { target: exact, legacyProjectId: exact?.projectId ?? given };
  }

  if (lastKeeperKey) {
    const exact = targets.find((t) => keeperLocationKey(t) === lastKeeperKey || t.key === lastKeeperKey);
    if (exact) {
      if (exact.online) return { target: exact, legacyProjectId: exact.projectId };
      const fallback =
        targets.find((t) => t.projectId === exact.projectId && t.key !== exact.key && t.online)
        ?? mostRecentKeeperTarget(true)
        ?? targets.find((t) => t.online);
      if (fallback) {
        return {
          target: fallback,
          legacyProjectId: fallback.projectId,
          fallbackNote: `上次的电脑（${exact.machineLabel}）当前不在线，已切到 ${fallback.machineLabel} · ${fallback.projectName}`,
        };
      }
      return { target: exact, legacyProjectId: exact.projectId };
    }

    const atIdx = lastKeeperKey.indexOf("@");
    const rememberedProjectId = atIdx > 0 ? lastKeeperKey.slice(0, atIdx) : lastKeeperKey;
    const sameProjectOnline = targets.find((t) => t.projectId === rememberedProjectId && t.online);
    const sameProjectAny = targets.find((t) => t.projectId === rememberedProjectId);
    const fallback = sameProjectOnline ?? sameProjectAny ?? mostRecentKeeperTarget(true) ?? targets.find((t) => t.online) ?? targets[0];
    if (fallback) {
      const hadSpecificLocation = atIdx > 0 || fallback.projectId !== rememberedProjectId;
      return {
        target: fallback,
        legacyProjectId: fallback.projectId,
        ...(hadSpecificLocation
          ? { fallbackNote: `上次的 Keeper 位置已不可用，已切到 ${fallback.machineLabel} · ${fallback.projectName}` }
          : {}),
      };
    }
    if (hub.projects.some((p) => p.id === rememberedProjectId)) {
      return { legacyProjectId: rememberedProjectId };
    }
  }

  const recent = mostRecentKeeperTarget(true) ?? mostRecentKeeperTarget(false);
  if (recent) return { target: recent, legacyProjectId: recent.projectId };
  const first = targets.find((t) => t.online) ?? targets[0];
  return { target: first, legacyProjectId: first?.projectId ?? hub.projects[0]?.id };
}

/**
 * Unified phone & Fold dispatch sheet (design-system 7.3):
 * - Drag-to-dismiss bottom sheet on narrow screens (OverlaySheet).
 * - Mode switch: 「给 Keeper / 自己开」 (「自己开」 hidden when device cannot launch sessions).
 * - Shared target pill (defaults to last Keeper with full location), ONE shared message field across modes,
 *   attach, single solid 「发送」.
 * - 「自己开」 reveals role, agent, model/effort/permissions and worktree by reusing `useStartSession`.
 */
export function DispatchSheet({
  open,
  onOpenChange,
  onOpen,
  project: given,
  initialMode = "keeper",
  seed,
  addedProject,
  onOpenAddProject,
  belowTitleBar = false,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onOpen: OpenSession;
  project?: string;
  initialMode?: DispatchMode;
  seed?: StartPageSeed;
  /** Newly added project from AddProjectSheet while DispatchSheet stays open; selects it in place. */
  addedProject?: AddedProjectRequest;
  onOpenAddProject?: () => void;
  /** Render below the custom Electron desktop title bar when opened inside DesktopFrame. */
  belowTitleBar?: boolean;
}) {
  const hub = useHub();
  const canLaunch = canOpenNewSession(hub);
  const effectiveInitialMode: DispatchMode = initialMode === "manual" && canLaunch ? "manual" : "keeper";
  const [mode, setMode] = useState<DispatchMode>(effectiveInitialMode);
  const [wasOpen, setWasOpen] = useState(open);
  const [busy, setBusy] = useState(false);

  if (open !== wasOpen) {
    setWasOpen(open);
    if (open && mode !== effectiveInitialMode) setMode(effectiveInitialMode);
  }

  return (
    <OverlaySheet
      open={open}
      onOpenChange={(next) => {
        if (busy) return;
        onOpenChange(next);
      }}
      side="auto"
      layout="scroll"
      belowTitleBar={belowTitleBar}
      header={
        <div className="flex h-12 shrink-0 items-center gap-2 border-b-hairline border-border px-4">
          <span className="shrink-0 text-lg font-medium text-text">
            <OverlaySheetTitle>新建任务</OverlaySheetTitle>
          </span>
          <div className="flex min-w-0 flex-1 justify-end">
            {canLaunch ? (
              <Tabs
                label="新建任务方式"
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
            render={<IconButton icon={CloseIcon} label="关闭新建任务" size="sm" shape="round" variant="ghost" noTooltip />}
          />
        </div>
      }
    >
      {open ? (
        <DispatchSheetBody
          key={`${given ?? seed?.projectId ?? ""}|${seed?.machineId ?? ""}|${seed?.envId ?? ""}|${seed?.dir ?? ""}|${seed?.role ?? ""}`}
          mode={canLaunch ? mode : "keeper"}
          given={given}
          seed={seed}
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

function DispatchSheetBody({
  mode,
  given,
  seed,
  addedProject,
  onBusyChange,
  onClose,
  onOpen,
  onOpenAddProject,
}: {
  mode: DispatchMode;
  given?: string;
  seed?: StartPageSeed;
  addedProject?: AddedProjectRequest;
  onBusyChange: (busy: boolean) => void;
  onClose: () => void;
  onOpen: OpenSession;
  onOpenAddProject?: () => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const draftId = useDraftId();
  // Single shared draft across 「给 Keeper」 and 「自己开」 so typed text survives mode switches.
  const [sharedDraft, setSharedDraft] = useDispatchDraft();
  const externalDraft = useMemo(
    () => ({ value: sharedDraft, setValue: setSharedDraft }),
    [setSharedDraft, sharedDraft],
  );

  const mergedSeed = useMemo<StartPageSeed | undefined>(() => {
    if (seed) return seed;
    if (given) return { projectId: given };
    return undefined;
  }, [given, seed]);

  const start = useStartSession({
    seed: mergedSeed,
    enabled: mode === "manual",
    externalDraft,
    onStarted: (id) => {
      onClose();
      onOpen(id);
    },
  });

  // Exclude synthetic folder targets without a canonical projectId when choosing a Keeper target.
  const keeperTargets = useMemo(() => start.targets.filter((t) => Boolean(t.projectId)), [start.targets]);

  // Resolve default Keeper target preserving full `proj@machine/env` location.
  const defaultKeeper = useMemo(
    () =>
      resolveDefaultKeeperTarget(
        hub,
        keeperTargets,
        given ?? seed?.projectId,
        seed?.machineId,
        seed?.envId,
        start.prefs.lastKeeperKey,
      ),
    [given, hub, keeperTargets, seed?.envId, seed?.machineId, seed?.projectId, start.prefs.lastKeeperKey],
  );
  const [pickedTargetKey, setPickedTargetKey] = useState<string | undefined>(() => defaultKeeper.target?.key);
  const [userPicked, setUserPicked] = useState(false);
  const [legacyProjectId, setLegacyProjectId] = useState<string | undefined>(defaultKeeper.legacyProjectId);
  const [appliedAddSeq, setAppliedAddSeq] = useState<number>(addedProject?.seq ?? 0);

  // Keeper send & optional attachments (re-uploaded or cleared on target switch; never sent to a different target).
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

  const clearKeeperFiles = () => {
    for (const item of keeperFilesRef.current) {
      keeperUploadControllers.current.get(item.id)?.abort();
      if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
    }
    keeperUploadControllers.current.clear();
    setKeeperFiles([]);
  };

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
          prev.map((att) =>
            att.id === item.id && att.sessionId === sessionId ? { ...att, state: "done", uploaded, error: undefined } : att,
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
        if (keeperUploadControllers.current.get(item.id) === controller) {
          keeperUploadControllers.current.delete(item.id);
        }
      }
    })();
  };

  const reconcileKeeperFilesForTarget = (nextTarget: StartProjectTarget | undefined, nextProjectId: string) => {
    const current = keeperFilesRef.current;
    if (current.length === 0) return;
    const nextKeeper = keeperForTarget(hub, nextProjectId, nextTarget);
    const nextSessionId = nextKeeper?.id ?? "";
    const mismatched = current.filter((item) => item.sessionId !== nextSessionId);
    if (mismatched.length === 0) return;

    for (const item of mismatched) {
      keeperUploadControllers.current.get(item.id)?.abort();
      keeperUploadControllers.current.delete(item.id);
    }

    if (nextKeeper && transport.canUpload(nextKeeper.id)) {
      const nextItems = mismatched.map((item) => ({
        ...item,
        sessionId: nextKeeper.id,
        state: "uploading" as const,
        uploaded: undefined,
        error: undefined,
      }));
      const byId = new Map(nextItems.map((item) => [item.id, item]));
      setKeeperFiles((prev) => prev.map((item) => byId.get(item.id) ?? item));
      for (const item of nextItems) {
        runKeeperUpload(item, nextKeeper.id);
      }
      return;
    }

    clearKeeperFiles();
    setKeeperResult({ tone: "error", text: "已切换目标，新目标暂不支持发附件，已清空原附件" });
  };

  const handlePickTarget = (next: StartProjectTarget) => {
    setPickedTargetKey(next.key);
    setUserPicked(true);
    setLegacyProjectId(next.projectId);
    setKeeperResult(null);
    reconcileKeeperFilesForTarget(next, next.projectId);
    // Picking a Keeper target must not pollute 「自己开」 recents.
    start.handleSelectProject(next, { recordRecent: mode === "manual" });
  };

  // Select a project added from AddProjectSheet while keeping DispatchSheet open in place.
  const pendingAddedTarget = addedProject && addedProject.seq !== appliedAddSeq
    ? (start.targets.find((t) => t.projectId === addedProject.projectId && t.online)
      ?? start.targets.find((t) => t.projectId === addedProject.projectId))
    : undefined;
  const pendingAddedLegacy = Boolean(
    !pendingAddedTarget
      && addedProject
      && addedProject.seq !== appliedAddSeq
      && hub.projects.some((p) => p.id === addedProject.projectId),
  );
  if (addedProject && addedProject.seq !== appliedAddSeq && (pendingAddedTarget || pendingAddedLegacy)) {
    setAppliedAddSeq(addedProject.seq);
    setUserPicked(true);
    setKeeperResult(null);
    if (pendingAddedTarget) {
      setPickedTargetKey(pendingAddedTarget.key);
      setLegacyProjectId(pendingAddedTarget.projectId);
    } else {
      setLegacyProjectId(addedProject.projectId);
    }
  }
  const syncedAddSeqRef = useRef<number>(addedProject?.seq ?? 0);
  const syncAddedSideEffects = useRef<() => void>(() => {});
  useEffect(() => {
    syncAddedSideEffects.current = () => {
      if (!addedProject) return;
      const target =
        start.targets.find((t) => t.projectId === addedProject.projectId && t.online)
        ?? start.targets.find((t) => t.projectId === addedProject.projectId);
      reconcileKeeperFilesForTarget(target, target?.projectId ?? addedProject.projectId);
      if (target) start.handleSelectProject(target, { recordRecent: mode === "manual" });
    };
  });
  useEffect(() => {
    if (appliedAddSeq === syncedAddSeqRef.current) return;
    syncedAddSeqRef.current = appliedAddSeq;
    syncAddedSideEffects.current();
  }, [appliedAddSeq]);

  const keeperTarget =
    (pickedTargetKey ? keeperTargets.find((t) => t.key === pickedTargetKey) : undefined)
    ?? defaultKeeper.target
    ?? (start.target?.projectId ? start.target : undefined)
    ?? keeperTargets[0];

  const activeTarget = mode === "manual" ? start.target : keeperTarget;
  const project = activeTarget?.projectId || legacyProjectId || hub.projects[0]?.id || "";
  const fallbackNote = !userPicked && mode === "keeper" ? defaultKeeper.fallbackNote : undefined;

  const isBusy = keeperBusy || start.sending;
  useEffect(() => {
    onBusyChange(isBusy);
    return () => onBusyChange(false);
  }, [isBusy, onBusyChange]);

  const keeper = keeperForTarget(hub, project, activeTarget);
  const projectName = activeTarget?.projectName ?? projectById(hub, project)?.name ?? project;
  const keeperName = NAMES.keeper(projectName);
  const keeperWhere = keeper
    ? `发给 ${keeperName} · ${keeper.machine} · ${keeper.attention === "working" ? "工作中，等这轮结束再发" : "空闲"}`
    : `还没有 ${keeperName}，会在 ${activeTarget?.machineLabel ?? smithMachine(hub, project, activeTarget?.machineKey) ?? "这台电脑"} 上开一个`;

  const runtimeIssue = project && !keeper ? projectRuntimeIssue(hub, project, activeTarget?.machineKey) : undefined;
  const keeperBlocking = runtimeIssue === "missing"
    ? RUNTIME_DISABLED_MESSAGE
    : runtimeIssue === "offline"
      ? RUNTIME_OFFLINE_MESSAGE
      : !keeper && activeTarget && !activeTarget.online
        ? `${activeTarget.machineLabel} 现在不在线，等它上线后再新建任务。`
        : undefined;

  const canAttachKeeper = Boolean(keeper && transport.canUpload(keeper.id));
  const keeperUploadBlock = attachmentSendBlock(keeperFiles, keeperBusy);
  const deliverableUploads = keeper
    ? keeperFiles.filter((f) => f.state === "done" && Boolean(f.uploaded) && f.sessionId === keeper.id)
    : [];
  const hasStaleSessionFiles = Boolean(keeper && keeperFiles.some((f) => f.sessionId !== keeper.id));
  const keeperFileDeliveryBlock = keeperFiles.length > 0
    ? !keeper
      ? "当前目标没有工作中的 Keeper，无法随消息发送附件，请先移除附件"
      : hasStaleSessionFiles
        ? "Keeper 已重启，原有附件无法直接发送，请重新添加附件"
        : undefined
    : undefined;

  const currentDraft = start.effectiveDraft;
  const trimmedKeeper = currentDraft.trim();
  const canSendKeeper = Boolean(
    project
      && (trimmedKeeper.length > 0 || deliverableUploads.length > 0)
      && !keeperBusy
      && !keeperBlocking
      && !keeperUploadBlock
      && !keeperFileDeliveryBlock,
  );

  const composition = useComposerComposition(currentDraft);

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
    const uploaded = deliverableUploads.flatMap((f) => (f.uploaded ? [f.uploaded] : []));
    // Never drop attached files via askKeeper (which cannot carry attachments).
    if (keeperFiles.length > 0 && (!keeper || uploaded.length !== keeperFiles.length)) {
      setKeeperResult({
        tone: "error",
        text: keeper
          ? "Keeper 已重启，原有附件无法直接发送，请重新添加附件"
          : "当前目标没有工作中的 Keeper，无法随消息发送附件，请先移除附件",
      });
      return;
    }
    const targetKey = activeTarget ? keeperLocationKey(activeTarget) : project;
    setKeeperBusy(true);
    setKeeperResult(null);
    start.setDraft("");

    const req = keeper && uploaded.length > 0
      ? transport.send(keeper.id, text, undefined, draftId.for(text), uploaded).then(() => {
          draftId.sent();
          return keeper.id;
        })
      : transport.askKeeper(project, text, activeTarget?.machineKey);

    req.then(
      (opened) => {
        start.updatePrefs((prev) => rememberLastKeeper(prev, targetKey));
        clearKeeperFiles();
        if (opened && !keeper) {
          onClose();
          onOpen(opened);
          return;
        }
        setKeeperResult({ tone: "done", text: `已发给 ${keeperName}` });
      },
      (cause: unknown) => {
        if (putBack(cause)) start.setDraft(text);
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
        detail="先添加一个项目文件夹，就能在这里新建任务或会话。"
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

  const canAttach = mode === "manual" ? start.canUploadHere : canAttachKeeper;
  const activeAttachments = mode === "manual" ? start.attachments : keeperFiles;
  const sendDisabled = mode === "manual" ? Boolean(start.sendBlocked) : !canSendKeeper;

  const agentPill = start.activeLauncher ? (
    <Pill
      label="Agent"
      unclamped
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
      unclamped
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
      unclamped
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
      unclamped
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
        {(mode === "manual" ? start.targets : keeperTargets).length > 0 ? (
          <div className="flex items-center">
            <ProjectPicker
              targets={mode === "manual" ? start.targets : keeperTargets}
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
              setUserPicked(true);
              setLegacyProjectId(next);
              setKeeperResult(null);
              reconcileKeeperFilesForTarget(undefined, next);
            }}
            options={hub.projects.map((p) => ({ value: p.id, label: p.name }))}
          />
        ) : null}
        <p className="px-1 text-xs text-secondary">
          {mode === "manual" ? projectSubtitleForMode(start.target, start.effectiveRole) : keeperWhere}
        </p>
        {fallbackNote ? (
          <div data-keeper-fallback="">
            <Notice tone="info" live={false}>
              {fallbackNote}
            </Notice>
          </div>
        ) : null}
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
        <AttachmentStrip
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
          start.setDraft(val);
          if (mode === "keeper" && keeperResult?.tone === "error") setKeeperResult(null);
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
      {mode === "keeper" && (keeperBlocking ?? keeperFileDeliveryBlock) ? (
        <Notice tone="warning">{keeperBlocking ?? keeperFileDeliveryBlock}</Notice>
      ) : null}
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
