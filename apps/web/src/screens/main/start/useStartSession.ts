import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { addProjectFailureText, normalizePathKey } from "@/model/addProject";
import { attachmentKind } from "@/model/attachments";
import { attachmentSendBlock } from "@/model/draftFiles";
import { prepareDraftFile } from "@/model/draftImage";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { isWslHostEnvId, machineScopeKey, RUNTIME_DISABLED_MESSAGE } from "@/model/machine";
import {
  failureText,
  type LauncherOption,
  type ModelOption,
  type StartLeaderInput,
  type StartSessionInput,
  type UploadedFile,
} from "@/model/transport";
import type { AgentKind } from "@/model/types";
import { useActiveSpace, useSpaceDraft } from "@/spaces";
import type { ComposerAttachment } from "@/ui/ComposerAttachments";

import {
  buildFolderTarget,
  effortsForStartModel,
  normalizeAgentKind,
  permissionModesForStartAgent,
  pickInitialTarget,
  runningMainCheckoutLeader,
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
import { firstSentenceTitle, randomHex4, sanitizeBranchName, worktreeSlug } from "./worktreeSlug";

export interface StartPageSeed {
  projectId?: string;
  machineId?: string;
  /** Optional environment id (e.g. `wsl:Ubuntu` or `native`) when seeding a specific location or folder. */
  envId?: string;
  /** Optional working directory path when starting directly from a recent folder. */
  dir?: string;
  /** Optional display name for an unregistered recent folder. */
  folderName?: string;
  /** Optional git branch hint for an unregistered recent folder. */
  branch?: string;
  role?: StartRole;
  /** Preview/gallery helper: open the 电脑·项目 picker on mount. */
  openProjectPicker?: boolean;
  /** Preview/gallery helper: seed the first message so the worktree slug shows at once. */
  initialDraft?: string;
  /** Preview/gallery helper: override initial worktree state. */
  initialWorktree?: boolean;
  /** Preview/gallery helper: deterministic 4-hex suffix for Chinese fallback screenshots. */
  initialFallbackHex?: string;
}

export interface StartAttachment extends ComposerAttachment {
  file: File;
  mime: string;
  uploaded?: UploadedFile;
  envKey: string;
}

interface FolderGitInfo {
  isGit: boolean;
  branch?: string;
}

export const START_ROLE_ITEMS: ReadonlyArray<{ value: StartRole; label: string }> = [
  { value: "leader", label: "Leader" },
  { value: "session", label: "会话" },
];

const MAX_FILES = 10;
const MB = 1024 * 1024;

function fileLimitMb(mime: string): number {
  return mime.startsWith("image/") ? 20 : mime.startsWith("video/") ? 500 : 100;
}

function defaultEffortFrom(efforts: readonly string[]): string {
  if (efforts.length === 0) return "";
  if (efforts.includes("high")) return "high";
  if (efforts.includes("medium")) return "medium";
  return efforts[0] ?? "";
}

/**
 * Shared state and transport logic for starting a Leader or plain session.
 * Used by both `StartPage` (desktop / fold / preview routes) and the unified
 * phone `DispatchSheet`（「自己开」 mode) so start/worktree/upload requests are
 * never duplicated (design-system 7.3).
 */
export function useStartSession({
  seed,
  enabled = true,
  externalDraft,
  onStarted,
}: {
  seed?: StartPageSeed;
  /** Set false while inactive (e.g. DispatchSheet in 「给 Keeper」 mode) to skip remote launcher/folder queries. */
  enabled?: boolean;
  /** Optional shared draft controlled by the caller (e.g. DispatchSheet keeping one draft across modes). */
  externalDraft?: { value: string; setValue: (next: string) => void };
  onStarted: (sessionId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const activeSpace = useActiveSpace();
  const spaceId = activeSpace?.id ?? "default";
  const canUserLeaders = Boolean(hub.hub.caps.userLeaders);

  const targets = useMemo(() => {
    const base = startProjectTargets(hub, localMachine);
    if (!seed?.dir) return base;
    const wantedDir = normalizePathKey(seed.dir);
    const hasExact = base.some((t) => {
      if (normalizePathKey(t.dir) !== wantedDir) return false;
      if (seed.machineId && t.machineId !== seed.machineId && t.machineName !== seed.machineId && t.machineKey !== seed.machineId) {
        return false;
      }
      if (seed.envId && t.envId !== seed.envId) {
        if (machineScopeKey(t.machineId, t.envId) !== machineScopeKey(seed.machineId || t.machineId, seed.envId)) {
          return false;
        }
      }
      return true;
    });
    if (hasExact) return base;
    const synthetic = buildFolderTarget(
      hub,
      {
        projectId: seed.projectId,
        machineId: seed.machineId,
        envId: seed.envId,
        dir: seed.dir,
        name: seed.folderName,
        branch: seed.branch,
      },
      localMachine,
    );
    return synthetic ? [synthetic, ...base] : base;
  }, [hub, localMachine, seed]);
  const [prefs, setPrefs] = useState<StartPrefs>(() => loadStartPrefs(spaceId));

  const updatePrefs = useCallback(
    (updater: (prev: StartPrefs) => StartPrefs) => {
      setPrefs((prev) => {
        const next = updater(prev);
        saveStartPrefs(spaceId, next);
        return next;
      });
    },
    [spaceId],
  );

  const initialTarget = useMemo(
    () =>
      pickInitialTarget(targets, {
        projectId: seed?.projectId,
        machineId: seed?.machineId,
        envId: seed?.envId,
        dir: seed?.dir,
        lastProjectKey: prefs.lastProjectKey,
        recentProjects: prefs.recentProjects,
      }),
    [prefs.lastProjectKey, prefs.recentProjects, seed?.dir, seed?.envId, seed?.machineId, seed?.projectId, targets],
  );

  const [selectedKey, setSelectedKey] = useState<string>(() => initialTarget?.key ?? "");
  const target: StartProjectTarget | undefined =
    targets.find((item) => item.key === selectedKey) ?? initialTarget;

  const projectKey = target?.key ?? "none";

  const targetCanLeader = Boolean(canUserLeaders && target?.projectId);
  const [role, setRole] = useState<StartRole>(() => {
    if (!canUserLeaders) return "session";
    if (seed?.role) return seed.role;
    if (initialTarget && !initialTarget.projectId) return "session";
    if (initialTarget && prefs.roleByProject[initialTarget.key]) return prefs.roleByProject[initialTarget.key]!;
    return "leader";
  });
  const effectiveRole: StartRole = targetCanLeader ? role : "session";

  const [worktreeOn, setWorktreeOn] = useState(() =>
    seed?.initialWorktree ?? initialWorktreeForProject({
      role: effectiveRole,
      remembered: initialTarget ? prefs.worktreeByProject[initialTarget.key] : undefined,
      defaultOff: initialTarget?.defaultWorktreeOff,
    }),
  );

  const [branchOverride, setBranchOverride] = useState("");
  const [baseOverride, setBaseOverride] = useState("");
  const [pickerOpen, setPickerOpen] = useState(() => Boolean(seed?.openProjectPicker));
  const [browsingLocal, setBrowsingLocal] = useState(false);

  const [defaultFallbackHex] = useState(() => seed?.initialFallbackHex ?? randomHex4());
  const [fallbackHexByKey, setFallbackHexByKey] = useState<Record<string, string>>(() => ({
    [initialTarget?.key ?? "none"]: defaultFallbackHex,
  }));
  const currentFallbackHex = fallbackHexByKey[projectKey] ?? defaultFallbackHex;

  const [spaceDraft, setSpaceDraft] = useSpaceDraft(`start:${projectKey}`);
  const [seededDraftApplied, setSeededDraftApplied] = useState(false);
  const rawDraft = externalDraft ? externalDraft.value : spaceDraft;
  const effectiveDraft = !seededDraftApplied && !rawDraft && seed?.initialDraft ? seed.initialDraft : rawDraft;
  const setDraft = (next: string) => {
    if (!seededDraftApplied) setSeededDraftApplied(true);
    if (externalDraft) externalDraft.setValue(next);
    else setSpaceDraft(next);
  };

  const [attachments, setAttachments] = useState<StartAttachment[]>([]);
  const attachmentsRef = useRef<StartAttachment[]>([]);
  const uploadControllers = useRef(new Map<string, AbortController>());
  const [sending, setSending] = useState(false);
  const sendingRef = useRef(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    attachmentsRef.current = attachments;
  }, [attachments]);

  useEffect(() => {
    const controllers = uploadControllers.current;
    return () => {
      for (const controller of controllers.values()) controller.abort();
      controllers.clear();
      for (const item of attachmentsRef.current) {
        if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
      }
    };
  }, []);

  const [folderInfoByKey, setFolderInfoByKey] = useState<Record<string, FolderGitInfo>>({});
  const folderKey = target ? `${target.machineId}/${target.envId}|${normalizePathKey(target.dir)}` : "";
  const canQueryFolders = Boolean(
    enabled
      && target?.online
      && hub.hub.caps.addProject
      && target.envCaps.includes("folders"),
  );

  useEffect(() => {
    if (!target || !folderKey || !canQueryFolders || folderInfoByKey[folderKey]) return;
    let alive = true;
    const wantedPath = normalizePathKey(target.dir);
    void (async () => {
      try {
        const suggestions = await transport.browseFolders({
          machineId: target.machineId,
          envId: target.envId,
          path: "",
          query: target.dir,
          limit: 50,
        });
        if (!alive) return;
        const direct = suggestions.folders.find((f) => normalizePathKey(f.path) === wantedPath);
        if (direct) {
          setFolderInfoByKey((prev) => ({
            ...prev,
            [folderKey]: { isGit: direct.git, ...(direct.branch ? { branch: direct.branch } : {}) },
          }));
          return;
        }
        const byPath = await transport.browseFolders({
          machineId: target.machineId,
          envId: target.envId,
          path: target.dir,
          query: "",
          limit: 50,
        });
        if (!alive) return;
        const exact = byPath.folders.find((f) => normalizePathKey(f.path) === wantedPath);
        if (exact) {
          setFolderInfoByKey((prev) => ({
            ...prev,
            [folderKey]: { isGit: exact.git, ...(exact.branch ? { branch: exact.branch } : {}) },
          }));
        }
      } catch {
        // Keep best-effort project metadata when folder inspection is unavailable.
      }
    })();
    return () => {
      alive = false;
    };
  }, [canQueryFolders, folderInfoByKey, folderKey, target, transport]);

  const liveFolderInfo = folderKey ? folderInfoByKey[folderKey] : undefined;
  const liveIsGit = liveFolderInfo ? liveFolderInfo.isGit : Boolean(target?.isGit);
  const detectedBase = liveFolderInfo?.branch || target?.branch || "";
  const envSupportsWorktrees = Boolean(target?.envCaps.includes("worktrees"));
  const showWorktreePill = Boolean(target && canUserLeaders && envSupportsWorktrees);
  const effectiveWorktreeOn = Boolean(showWorktreePill && liveIsGit && worktreeOn);

  const [launcherReload, setLauncherReload] = useState(0);
  const [launchersState, setLaunchersState] = useState<{
    key: string;
    list: LauncherOption[];
    takesFiles: boolean;
    error?: string;
  }>({
    key: "",
    list: [],
    takesFiles: false,
  });
  const envRequestKey = target ? `${target.machineId}/${target.envId}` : "";
  const launcherQueryKey = enabled && target && target.online && target.hasRuntime ? `${envRequestKey}#${launcherReload}` : "";

  useEffect(() => {
    if (!enabled || !target || !target.online || !target.hasRuntime || !launcherQueryKey) return;
    let alive = true;
    const req = transport.listLaunchersInfo
      ? transport.listLaunchersInfo(target.machineId, target.envId)
      : transport.listLaunchers(target.machineId, target.envId).then((list) => ({ launchers: list, takesFiles: false }));
    void req
      .then((res) => {
        if (!alive) return;
        setLaunchersState({ key: launcherQueryKey, list: res.launchers, takesFiles: res.takesFiles });
      })
      .catch((cause: unknown) => {
        if (!alive) return;
        setLaunchersState({
          key: launcherQueryKey,
          list: [],
          takesFiles: false,
          error: failureText("没读到可用的 Agent", cause),
        });
      });
    return () => {
      alive = false;
    };
  }, [enabled, launcherQueryKey, target, transport]);

  const launchersLoaded = Boolean(launcherQueryKey && launchersState.key === launcherQueryKey);
  const launchers = launchersLoaded ? launchersState.list : [];
  const takesFiles = launchersLoaded ? launchersState.takesFiles : false;
  const launcherError = launchersLoaded ? launchersState.error : undefined;
  const machineKey = target?.machineKey ?? "default";

  const [selectedLauncherName, setSelectedLauncherName] = useState<string>(() => prefs.launcherByMachine[machineKey] ?? "");
  const activeLauncher: LauncherOption | undefined =
    launchers.find((l) => l.name === selectedLauncherName)
    ?? launchers.find((l) => l.name === prefs.launcherByMachine[machineKey])
    ?? launchers[0];

  const activeAgent: AgentKind = normalizeAgentKind(activeLauncher?.agent || activeLauncher?.name);
  const rememberedAgent = prefs.agentByMachine[agentMachineKey(machineKey, activeAgent)];

  const [modelsState, setModelsState] = useState<{ key: string; list: ModelOption[] }>({
    key: "",
    list: [],
  });
  const modelRequestKey =
    enabled && target && target.online && target.hasRuntime && activeLauncher
      ? `${target.machineId}/${target.envId}/${activeLauncher.name}`
      : "";

  useEffect(() => {
    if (!enabled || !target || !target.online || !target.hasRuntime || !activeLauncher || !modelRequestKey) return;
    if (!transport.listStartModels) return;
    let alive = true;
    void transport
      .listStartModels(target.machineId, target.envId, activeLauncher.name)
      .then((list) => {
        if (!alive) return;
        setModelsState({ key: modelRequestKey, list });
      })
      .catch(() => {
        if (!alive) return;
        setModelsState({ key: modelRequestKey, list: [] });
      });
    return () => {
      alive = false;
    };
  }, [activeLauncher, enabled, modelRequestKey, target, transport]);

  const modelOptions = useMemo(
    () => (modelsState.key === modelRequestKey ? modelsState.list : []),
    [modelRequestKey, modelsState.key, modelsState.list],
  );
  const [modelOverride, setModelOverride] = useState<string | undefined>();
  const [effortOverride, setEffortOverride] = useState<string | undefined>();
  const [permOverride, setPermOverride] = useState<string | undefined>();

  const modelValues = useMemo(() => modelOptions.map((m) => m.value), [modelOptions]);
  const model = (modelOverride && modelValues.includes(modelOverride) ? modelOverride : undefined)
    ?? (rememberedAgent?.model && modelValues.includes(rememberedAgent.model) ? rememberedAgent.model : undefined)
    ?? modelOptions.find((m) => m.current)?.value
    ?? modelValues[0]
    ?? "";

  const selectedModelOption = modelOptions.find((m) => m.value === model);
  const effortOptions = useMemo(
    () => (activeLauncher ? effortsForStartModel(activeAgent, selectedModelOption) : []),
    [activeAgent, activeLauncher, selectedModelOption],
  );
  const effort = effortOptions.length === 0
    ? ""
    : (effortOverride && effortOptions.includes(effortOverride) ? effortOverride : undefined)
      ?? (rememberedAgent?.effort && effortOptions.includes(rememberedAgent.effort) ? rememberedAgent.effort : undefined)
      ?? defaultEffortFrom(effortOptions);

  const permissionOptions = useMemo(
    () => (activeLauncher ? permissionModesForStartAgent(target, activeAgent) : []),
    [activeAgent, activeLauncher, target],
  );
  const permissionMode = permissionOptions.length === 0
    ? ""
    : (permOverride && permissionOptions.includes(permOverride) ? permOverride : undefined)
      ?? (rememberedAgent?.permissionMode && permissionOptions.includes(rememberedAgent.permissionMode) ? rememberedAgent.permissionMode : undefined)
      ?? permissionOptions[0]
      ?? "";

  const canUploadHere = Boolean(
    target?.online
      && target.hasRuntime
      && takesFiles
      && transport.uploadForEnv
      && (transport.canUploadForEnv ? transport.canUploadForEnv(target.machineId, target.envId) : true),
  );

  const runUpload = useCallback(
    (item: StartAttachment, machineId: string, envId: string) => {
      if (!transport.uploadForEnv) return;
      uploadControllers.current.get(item.id)?.abort();
      const controller = new AbortController();
      uploadControllers.current.set(item.id, controller);
      const { signal } = controller;
      const targetEnvKey = `${machineId}/${envId}`;
      void (async () => {
        try {
          const { blob, name } = await prepareDraftFile(item.file, item.name, signal);
          signal.throwIfAborted();
          const uploaded = await transport.uploadForEnv!(machineId, envId, blob, name, signal);
          if (signal.aborted) return;
          setAttachments((prev) =>
            prev.map((att) =>
              att.id === item.id && att.envKey === targetEnvKey
                ? { ...att, state: "done", uploaded, error: undefined }
                : att,
            ),
          );
        } catch (cause) {
          if (signal.aborted) return;
          const reason = cause instanceof Error ? cause.message : String(cause);
          setAttachments((prev) =>
            prev.map((att) =>
              att.id === item.id && att.envKey === targetEnvKey
                ? { ...att, state: "failed", uploaded: undefined, error: `${att.name} 没传上去：${reason}` }
                : att,
            ),
          );
        } finally {
          if (uploadControllers.current.get(item.id) === controller) {
            uploadControllers.current.delete(item.id);
          }
        }
      })();
    },
    [transport],
  );

  const reuploadAttachmentsForEnv = (nextMachineId: string, nextEnvId: string, allowUpload: boolean) => {
    const nextEnvKey = `${nextMachineId}/${nextEnvId}`;
    const current = attachmentsRef.current;
    if (current.length === 0) return;
    const mismatched = current.filter((item) => item.envKey !== nextEnvKey);
    if (mismatched.length === 0) return;
    for (const item of mismatched) {
      uploadControllers.current.get(item.id)?.abort();
      uploadControllers.current.delete(item.id);
    }
    if (!allowUpload) {
      setAttachments((prev) =>
        prev.map((item) =>
          item.envKey !== nextEnvKey
            ? { ...item, envKey: nextEnvKey, state: "failed", uploaded: undefined, error: "切换后的电脑不支持首条消息带文件，请先移除附件" }
            : item,
        ),
      );
      return;
    }
    const nextItems = mismatched.map((item) => ({
      ...item,
      envKey: nextEnvKey,
      state: "uploading" as const,
      uploaded: undefined,
      error: undefined,
    }));
    const nextMap = new Map(nextItems.map((item) => [item.id, item]));
    setAttachments((prev) => prev.map((item) => nextMap.get(item.id) ?? item));
    for (const item of nextItems) {
      runUpload(item, nextMachineId, nextEnvId);
    }
  };

  const handleSelectProject = (next: StartProjectTarget, opts?: { recordRecent?: boolean }) => {
    setSelectedKey(next.key);
    setFallbackHexByKey((prev) => (prev[next.key] ? prev : { ...prev, [next.key]: randomHex4() }));
    setError(null);
    setBranchOverride("");
    setBaseOverride("");
    const nextRole: StartRole = canUserLeaders ? (prefs.roleByProject[next.key] ?? effectiveRole) : "session";
    setRole(nextRole);
    setWorktreeOn(initialWorktreeForProject({
      role: nextRole,
      remembered: prefs.worktreeByProject[next.key],
      defaultOff: next.defaultWorktreeOff,
    }));
    setModelOverride(undefined);
    setEffortOverride(undefined);
    setPermOverride(undefined);
    setSelectedLauncherName(prefs.launcherByMachine[next.machineKey] ?? "");
    const allowUpload = Boolean(
      next.online
        && next.hasRuntime
        && transport.uploadForEnv
        && (transport.canUploadForEnv ? transport.canUploadForEnv(next.machineId, next.envId) : true),
    );
    reuploadAttachmentsForEnv(next.machineId, next.envId, allowUpload);
    if (opts?.recordRecent !== false) {
      updatePrefs((prev) => recordRecentProject(prev, next.key));
    }
  };

  const handleRoleChange = (nextRole: StartRole) => {
    if (!canUserLeaders) return;
    setRole(nextRole);
    setError(null);
    if (target) {
      setWorktreeOn(worktreeAfterRoleSwitch({
        nextRole,
        remembered: prefs.worktreeByProject[target.key],
        defaultOff: target.defaultWorktreeOff,
      }));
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
    updatePrefs((prev) => rememberAgentChoice(prev, machineKey, activeAgent, { model: nextModel }, activeLauncher?.name));
  };

  const handleEffortChange = (nextEffort: string) => {
    setEffortOverride(nextEffort);
    updatePrefs((prev) => rememberAgentChoice(prev, machineKey, activeAgent, { effort: nextEffort }, activeLauncher?.name));
  };

  const handlePermissionChange = (nextMode: string) => {
    setPermOverride(nextMode);
    updatePrefs((prev) => rememberAgentChoice(prev, machineKey, activeAgent, { permissionMode: nextMode }, activeLauncher?.name));
  };

  const handleWorktreeToggle = (next: boolean) => {
    if (!target || !liveIsGit || !showWorktreePill) return;
    setWorktreeOn(next);
    updatePrefs((prev) => rememberProjectWorktree(prev, target.key, next));
  };

  const canBrowseLocal = Boolean(
    localMachine
      && typeof window !== "undefined"
      && typeof window.bonfireDesktop?.pickFolder === "function",
  );

  const handleBrowseLocal = async () => {
    const picker = window.bonfireDesktop?.pickFolder;
    if (!canBrowseLocal || !localMachine || !picker || browsingLocal) return;
    setBrowsingLocal(true);
    setError(null);
    try {
      const picked = await picker();
      if (!picked) return;
      const pickedKey = normalizePathKey(picked);
      const existing = targets.find((item) => item.local && normalizePathKey(item.dir) === pickedKey);
      if (existing) {
        handleSelectProject(existing);
        return;
      }
      const localRuntime = hub.envs.find(
        (env) => env.machineId === localMachine && env.hostKind === "runtime" && !isWslHostEnvId(env.envId),
      );
      if (!localRuntime) {
        setError(RUNTIME_DISABLED_MESSAGE);
        return;
      }
      if (!localRuntime.online) {
        setError("本机现在不在线，等它上线后再添加文件夹。");
        return;
      }
      const added = await transport.addProject({
        machineId: localRuntime.machineId,
        envId: localRuntime.envId,
        dir: picked,
      });
      setSelectedKey(added.id);
      setBranchOverride("");
      setBaseOverride("");
      updatePrefs((prev) => recordRecentProject(prev, added.id));
    } catch (cause: unknown) {
      setError(addProjectFailureText(cause));
    } finally {
      setBrowsingLocal(false);
    }
  };

  const autoSlug = worktreeSlug(effectiveDraft, {
    role: effectiveRole,
    now: hub.now,
    fallbackHex: currentFallbackHex,
  });
  const resolvedBranch = sanitizeBranchName(branchOverride) || autoSlug;

  const mainCheckoutLeader = target ? runningMainCheckoutLeader(hub, target) : undefined;
  const showMainCheckoutWarning = Boolean(effectiveRole === "leader" && !effectiveWorktreeOn && mainCheckoutLeader);

  const handleAddFiles = (files: File[]) => {
    if (!target || !canUploadHere) return;
    let firstError: string | undefined;
    const added: StartAttachment[] = [];
    for (const file of files) {
      const mime = file.type || "application/octet-stream";
      const limit = fileLimitMb(mime);
      if (file.size > limit * MB) {
        firstError ??= `${file.name} 超过 ${limit} MB`;
        continue;
      }
      if (attachmentsRef.current.length + added.length >= MAX_FILES) {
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
        envKey: envRequestKey,
      });
    }
    if (firstError) setError(firstError);
    if (added.length > 0) {
      setAttachments((prev) => [...prev, ...added]);
      for (const item of added) {
        runUpload(item, target.machineId, target.envId);
      }
    }
  };

  const handleRemoveAttachment = (id: string) => {
    uploadControllers.current.get(id)?.abort();
    uploadControllers.current.delete(id);
    setAttachments((prev) => {
      const removed = prev.find((item) => item.id === id);
      if (removed?.previewUrl) URL.revokeObjectURL(removed.previewUrl);
      return prev.filter((item) => item.id !== id);
    });
  };

  const handleRetryAttachment = (id: string) => {
    if (!target || !canUploadHere) return;
    const hit = attachmentsRef.current.find((item) => item.id === id);
    if (!hit || hit.state !== "failed") return;
    const next: StartAttachment = { ...hit, envKey: envRequestKey, state: "uploading", error: undefined };
    setAttachments((prev) => prev.map((item) => (item.id === id ? next : item)));
    runUpload(next, target.machineId, target.envId);
  };

  const handleSend = (text: string): boolean | void => {
    if (!target || sendingRef.current) return false;
    if (!target.hasRuntime) {
      setError(RUNTIME_DISABLED_MESSAGE);
      return false;
    }
    if (!target.online) {
      setError(`${target.machineLabel} 现在不在线，等它上线后再启动。`);
      return false;
    }
    if (!activeLauncher) {
      setError("这台电脑还没有可用的 Agent 启动配置。");
      return false;
    }
    const uploadBlock = attachmentSendBlock(attachments, sending);
    if (uploadBlock) {
      setError(uploadBlock);
      return false;
    }
    const cleanText = text.trim();
    const uploadedFiles = attachments.flatMap((item) => (item.uploaded ? [item.uploaded] : []));
    if (!cleanText && uploadedFiles.length === 0) return false;

    sendingRef.current = true;
    setSending(true);
    setError(null);

    const effectiveBase = baseOverride.trim() || detectedBase || undefined;
    const worktree = effectiveWorktreeOn
      ? {
          branch: resolvedBranch,
          ...(effectiveBase ? { base: effectiveBase } : {}),
        }
      : undefined;

    const payload: StartSessionInput = {
      machineId: target.machineId,
      envId: target.envId,
      launcher: activeLauncher.name,
      cwd: target.dir,
      ...(target.projectId ? { projectId: target.projectId } : {}),
      prompt: cleanText,
      ...(model ? { model } : {}),
      ...(effort ? { effort } : {}),
      ...(permissionMode ? { permissionMode } : {}),
      ...(uploadedFiles.length > 0 ? { attachments: uploadedFiles } : {}),
      ...(worktree ? { worktree } : {}),
    };

    if (target.projectId) {
      updatePrefs((prev) => recordRecentProject(rememberProjectRole(prev, target.key, effectiveRole), target.key));
    }

    const startPromise = effectiveRole === "leader" && targetCanLeader && transport.startLeader
      ? transport.startLeader({
          ...payload,
          title: cleanText ? firstSentenceTitle(cleanText, `${target.projectName} 任务`) : `${target.projectName} 任务`,
        } satisfies StartLeaderInput)
      : transport.startSession(payload);

    void startPromise
      .then((session) => {
        if (externalDraft) externalDraft.setValue("");
        else setSpaceDraft("");
        setSeededDraftApplied(true);
        for (const item of attachmentsRef.current) {
          uploadControllers.current.get(item.id)?.abort();
          if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
        }
        uploadControllers.current.clear();
        setAttachments([]);
        setBranchOverride("");
        setFallbackHexByKey((prev) => ({ ...prev, [projectKey]: randomHex4() }));
        onStarted(session.id);
      })
      .catch((cause: unknown) => {
        setDraft(text);
        setError(failureText(effectiveRole === "leader" ? "没开成 Leader" : "没开成会话", cause));
      })
      .finally(() => {
        sendingRef.current = false;
        setSending(false);
      });
  };

  const uploadBlock = attachmentSendBlock(attachments, sending);
  const hasContent = effectiveDraft.trim().length > 0 || attachments.length > 0;
  const sendBlocked = !target?.hasRuntime
    ? "这台电脑还没启用运行时"
    : !target.online
      ? `${target.machineLabel}不在线`
      : !activeLauncher
        ? launchersLoaded
          ? "这台电脑没有可用的启动配置"
          : "正在读取可用 Agent…"
        : uploadBlock
          ? uploadBlock
          : !hasContent
            ? effectiveRole === "leader"
              ? "说说要做的事，或添加图片/文件"
              : "输入首条消息，或添加图片/文件"
            : undefined;

  return {
    canUserLeaders: targetCanLeader,
    targets,
    prefs,
    updatePrefs,
    target,
    pickerOpen,
    setPickerOpen,
    handleSelectProject,
    effectiveRole,
    handleRoleChange,
    liveIsGit,
    detectedBase,
    showWorktreePill,
    effectiveWorktreeOn,
    branchOverride,
    setBranchOverride,
    baseOverride,
    setBaseOverride,
    autoSlug,
    handleWorktreeToggle,
    mainCheckoutLeader,
    showMainCheckoutWarning,
    launchers,
    launchersLoaded,
    launcherError,
    reloadLaunchers: () => setLauncherReload((n) => n + 1),
    activeLauncher,
    handleLauncherChange,
    modelOptions,
    model,
    handleModelChange,
    effortOptions,
    effort,
    handleEffortChange,
    permissionOptions,
    permissionMode,
    handlePermissionChange,
    attachments,
    canUploadHere,
    handleAddFiles,
    handleRemoveAttachment,
    handleRetryAttachment,
    effectiveDraft,
    setDraft,
    sending,
    error,
    setError,
    sendBlocked,
    handleSend,
    canBrowseLocal,
    browsingLocal,
    handleBrowseLocal,
  };
}
