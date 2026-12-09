import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { addProjectFailureText, normalizePathKey } from "@/model/addProject";
import { attachmentKind } from "@/model/attachments";
import { attachmentSendBlock } from "@/model/draftFiles";
import { prepareDraftFile } from "@/model/draftImage";
import { modelName } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { isWslHostEnvId, RUNTIME_DISABLED_MESSAGE } from "@/model/machine";
import {
  failureText,
  type LauncherOption,
  type ModelOption,
  type StartLeaderInput,
  type StartSessionInput,
  type UploadedFile,
} from "@/model/transport";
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
  effortsForStartModel,
  launcherDisplayName,
  normalizeAgentKind,
  permissionModesForStartAgent,
  pickInitialTarget,
  projectSubtitleForMode,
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
import { WorktreeControl } from "./WorktreeControl";
import { firstSentenceTitle, randomHex4, sanitizeBranchName, worktreeSlug } from "./worktreeSlug";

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
  /** Preview/gallery helper: deterministic 4-hex suffix for Chinese fallback screenshots. */
  initialFallbackHex?: string;
}

interface StartAttachment extends ComposerAttachment {
  file: File;
  mime: string;
  uploaded?: UploadedFile;
  envKey: string;
}

interface FolderGitInfo {
  isGit: boolean;
  branch?: string;
}

const ROLE_ITEMS: ReadonlyArray<{ value: StartRole; label: string }> = [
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
 * Unified start page (开始页):
 * - Desktop (Layout I): centered column inside the main area; pill row above composer
 *   in fixed order: 电脑·项目, role, agent, Model, Effort, Permissions, worktree
 * - Phone / Fold (Layout H): heading in upper space + stacked picker rows (电脑·项目,
 *   role, agent) + Model/Effort/Permissions/worktree pills + composer at bottom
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
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const activeSpace = useActiveSpace();
  const spaceId = activeSpace?.id ?? "default";
  const canUserLeaders = Boolean(hub.hub.caps.userLeaders);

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
    if (!canUserLeaders) return "session";
    if (seed?.role) return seed.role;
    if (initialTarget && prefs.roleByProject[initialTarget.key]) return prefs.roleByProject[initialTarget.key]!;
    return "leader";
  });
  const effectiveRole: StartRole = canUserLeaders ? role : "session";

  const [worktreeOn, setWorktreeOn] = useState<boolean>(() => {
    if (!canUserLeaders || !initialTarget?.envCaps.includes("worktrees")) return false;
    if (seed?.initialWorktree !== undefined) return Boolean(initialTarget.isGit && seed.initialWorktree);
    return initialWorktreeForProject({
      role: seed?.role ?? prefs.roleByProject[initialTarget.key] ?? "leader",
      isGit: initialTarget.isGit,
      remembered: prefs.worktreeByProject[initialTarget.key],
      defaultOff: initialTarget.defaultWorktreeOff,
    });
  });

  const [branchOverride, setBranchOverride] = useState("");
  const [baseOverride, setBaseOverride] = useState("");
  const [pickerOpen, setPickerOpen] = useState(() => Boolean(seed?.openProjectPicker));
  const [browsingLocal, setBrowsingLocal] = useState(false);

  // Per-project fallback 4-hex suffix generated once per draft so Chinese input does not flicker.
  const [defaultFallbackHex] = useState(() => seed?.initialFallbackHex ?? randomHex4());
  const [fallbackHexByKey, setFallbackHexByKey] = useState<Record<string, string>>(() => ({
    [initialTarget?.key ?? "none"]: defaultFallbackHex,
  }));
  const currentFallbackHex = fallbackHexByKey[projectKey] ?? defaultFallbackHex;

  // Per-project draft via shared space draft store.
  const [spaceDraft, setSpaceDraft] = useSpaceDraft(`start:${projectKey}`);
  const [seededDraftApplied, setSeededDraftApplied] = useState(false);
  const effectiveDraft = !seededDraftApplied && !spaceDraft && seed?.initialDraft ? seed.initialDraft : spaceDraft;
  const setDraft = (next: string) => {
    if (!seededDraftApplied) setSeededDraftApplied(true);
    setSpaceDraft(next);
  };

  const [attachments, setAttachments] = useState<StartAttachment[]>([]);
  const attachmentsRef = useRef<StartAttachment[]>([]);
  const uploadControllers = useRef(new Map<string, AbortController>());
  const [sending, setSending] = useState(false);
  const sendingRef = useRef(false);
  const [error, setError] = useState<string | null>(null);
  const composerRef = useRef<ComposerHandle>(null);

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

  // Live git info per selected location via BrowseFolders (suggestions query + path fallback).
  const [folderInfoByKey, setFolderInfoByKey] = useState<Record<string, FolderGitInfo>>({});
  const folderKey = target ? `${target.machineId}/${target.envId}|${normalizePathKey(target.dir)}` : "";
  const canQueryFolders = Boolean(
    target?.online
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

  // Live launchers + takes_files loaded per selected computer/env.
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
  const launcherQueryKey = target && target.online && target.hasRuntime ? `${envRequestKey}#${launcherReload}` : "";

  useEffect(() => {
    if (!target || !target.online || !target.hasRuntime || !launcherQueryKey) return;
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
  }, [launcherQueryKey, target, transport]);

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

  // Live models & per-model efforts loaded via ListModels{machine_id, env_id, launcher}.
  const [modelsState, setModelsState] = useState<{ key: string; list: ModelOption[] }>({
    key: "",
    list: [],
  });
  const modelRequestKey =
    target && target.online && target.hasRuntime && activeLauncher
      ? `${target.machineId}/${target.envId}/${activeLauncher.name}`
      : "";

  useEffect(() => {
    if (!target || !target.online || !target.hasRuntime || !activeLauncher || !modelRequestKey) return;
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
  }, [activeLauncher, modelRequestKey, target, transport]);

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

  // Attachment uploads via POST /v1/uploads?env=<machine>/<env>&name=<name>.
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

  const handleSelectProject = (next: StartProjectTarget) => {
    setSelectedKey(next.key);
    setFallbackHexByKey((prev) => (prev[next.key] ? prev : { ...prev, [next.key]: randomHex4() }));
    setError(null);
    setBranchOverride("");
    setBaseOverride("");
    const nextRole: StartRole = canUserLeaders ? (prefs.roleByProject[next.key] ?? effectiveRole) : "session";
    setRole(nextRole);
    const nextSupportsWt = canUserLeaders && next.envCaps.includes("worktrees");
    const nextFolderKey = `${next.machineId}/${next.envId}|${normalizePathKey(next.dir)}`;
    const nextGit = folderInfoByKey[nextFolderKey]?.isGit ?? next.isGit;
    setWorktreeOn(
      nextSupportsWt
        ? initialWorktreeForProject({
            role: nextRole,
            isGit: nextGit,
            remembered: prefs.worktreeByProject[next.key],
            defaultOff: next.defaultWorktreeOff,
          })
        : false,
    );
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
    updatePrefs((prev) => recordRecentProject(prev, next.key));
  };

  const handleRoleChange = (nextRole: StartRole) => {
    if (!canUserLeaders) return;
    setRole(nextRole);
    setError(null);
    if (target) {
      setWorktreeOn(
        envSupportsWorktrees
          ? worktreeAfterRoleSwitch({
              nextRole,
              isGit: liveIsGit,
              remembered: prefs.worktreeByProject[target.key],
              defaultOff: target.defaultWorktreeOff,
            })
          : false,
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

  // Desktop local machine only: native OS folder picker via existing desktop bridge.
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

  const handleSend = (text: string) => {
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
      projectId: target.projectId,
      prompt: cleanText,
      ...(model ? { model } : {}),
      ...(effort ? { effort } : {}),
      ...(permissionMode ? { permissionMode } : {}),
      ...(uploadedFiles.length > 0 ? { attachments: uploadedFiles } : {}),
      ...(worktree ? { worktree } : {}),
    };

    updatePrefs((prev) => recordRecentProject(rememberProjectRole(prev, target.key, effectiveRole), target.key));

    const startPromise = effectiveRole === "leader" && canUserLeaders && transport.startLeader
      ? transport.startLeader({
          ...payload,
          title: cleanText ? firstSentenceTitle(cleanText, `${target.projectName} 任务`) : `${target.projectName} 任务`,
        } satisfies StartLeaderInput)
      : transport.startSession(payload);

    void startPromise
      .then((session) => {
        setSpaceDraft("");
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
            detail={canUserLeaders ? "先添加一个项目文件夹，就能在这里直接开 Leader 或会话。" : "先添加一个项目文件夹，就能在这里直接开会话。"}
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
  const subtitle = projectSubtitleForMode(target, effectiveRole);
  const placeholder = effectiveRole === "leader" ? "说说要做的事，第一句会当成任务标题" : "输入首条消息";
  const sendLabel = effectiveRole === "leader" ? "启动 Leader" : "启动会话";

  const agentPill = activeLauncher ? (
    <Pill
      label="Agent"
      menu={
        launchers.length > 1 ? (
          <MenuChoices
            label="Agent"
            value={activeLauncher.name}
            options={launchers.map((item) => ({
              value: item.name,
              label: launcherDisplayName(item),
            }))}
            onChange={handleLauncherChange}
          />
        ) : undefined
      }
    >
      {launcherDisplayName(activeLauncher)}
    </Pill>
  ) : null;

  const modelPill = model ? (
    <Pill
      label="模型"
      menu={
        modelOptions.length > 0 ? (
          <MenuChoices
            label="模型"
            value={model}
            options={modelOptions.map((item) => ({
              value: item.value,
              label: modelName(item.value),
              ...(item.description ? { detail: item.description } : {}),
            }))}
            onChange={handleModelChange}
          />
        ) : undefined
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
          options={effortOptions.map((item) => ({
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
          options={permissionOptions.map((item) => ({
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

  const worktreePill = showWorktreePill && target ? (
    <WorktreeControl
      isGit={liveIsGit}
      enabled={effectiveWorktreeOn}
      onToggle={handleWorktreeToggle}
      branch={branchOverride}
      autoSlug={autoSlug}
      onBranchChange={setBranchOverride}
      base={baseOverride}
      defaultBase={detectedBase}
      onBaseChange={setBaseOverride}
      repoDir={target.dir}
      side="top"
    />
  ) : null;

  const warningNotice = target && !target.hasRuntime ? (
    <Notice tone="warning" live={false}>
      {RUNTIME_DISABLED_MESSAGE}
    </Notice>
  ) : showMainCheckoutWarning && mainCheckoutLeader ? (
    <div data-start-main-warning="">
      <Notice
        tone="warning"
        live={false}
        action={
          showWorktreePill && liveIsGit ? (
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

  const attachmentError = attachments.find((item) => item.state === "failed")?.error;
  const errorNotice = error ? (
    <Notice tone="error" onDismiss={() => setError(null)}>
      {error}
    </Notice>
  ) : attachmentError ? (
    <Notice tone="error" live={false}>
      {attachmentError}
    </Notice>
  ) : launcherError ? (
    <Notice
      tone="error"
      onRetry={() => setLauncherReload((n) => n + 1)}
      retryText="重试"
      retryLabel="重新读取 Agent 列表"
    >
      {launcherError}
    </Notice>
  ) : null;

  const noticeSlot = errorNotice ?? warningNotice;
  const uploadBlock = attachmentSendBlock(attachments, sending);
  const hasContent = effectiveDraft.trim().length > 0 || attachments.length > 0;
  const startSendBlocked = !target?.hasRuntime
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
      showPicker={canUploadHere}
      attachments={attachments}
      onAddFiles={canUploadHere ? handleAddFiles : undefined}
      onRemoveAttachment={handleRemoveAttachment}
      onRetryAttachment={canUploadHere ? handleRetryAttachment : undefined}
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
                targets={targets}
                selected={target}
                recentKeys={prefs.recentProjects}
                open={pickerOpen}
                onOpenChange={setPickerOpen}
                onSelect={handleSelectProject}
                onAddFolder={onOpenAddProject}
                onBrowseLocal={canBrowseLocal ? () => void handleBrowseLocal() : undefined}
                browsingLocal={browsingLocal}
                variant="pill"
                presentation="popover"
                side="bottom"
              />
              {canUserLeaders ? (
                <Tabs
                  label="启动模式"
                  variant="segmented"
                  value={effectiveRole}
                  onChange={handleRoleChange}
                  items={ROLE_ITEMS}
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
            targets={targets}
            selected={target}
            recentKeys={prefs.recentProjects}
            open={pickerOpen}
            onOpenChange={setPickerOpen}
            onSelect={handleSelectProject}
            onAddFolder={onOpenAddProject}
            onBrowseLocal={canBrowseLocal ? () => void handleBrowseLocal() : undefined}
            browsingLocal={browsingLocal}
            variant="row"
            presentation="sheet"
            side="top"
          />

          {canUserLeaders ? (
            <div className="flex min-h-ctl-row items-center justify-between gap-3 px-3 py-1.5">
              <span className="flex min-w-0 items-center gap-3 text-sm text-text">
                <span aria-hidden className="flex size-6 shrink-0 items-center justify-center rounded-md bg-control text-secondary">
                  {effectiveRole === "leader" ? <TeamIcon className="size-4" /> : <TerminalIcon className="size-4" />}
                </span>
                <span className="truncate">角色</span>
              </span>
              <Tabs
                label="启动模式"
                variant="segmented"
                value={effectiveRole}
                onChange={handleRoleChange}
                items={ROLE_ITEMS}
              />
            </div>
          ) : null}

          {activeLauncher ? (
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
