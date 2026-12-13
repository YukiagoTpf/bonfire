import { useEffect, useMemo, useRef, useState, type ReactElement } from "react";

import { useHub, useTransport } from "@/model/hub";
import { sessionEnv } from "@/model/selectors";
import {
  failureText,
  type LauncherOption,
  type ModelOption,
  type StartLeaderInput,
  type StartWorkerInput,
} from "@/model/transport";
import type { AgentKind, SessionView as Session } from "@/model/types";
import { AgentMark } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { composerField } from "@/ui/ComposerAttachments";
import { CloseIcon, DoneIcon, ExpandIcon, SendIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { Popover } from "@/ui/Popover";
import { Tooltip } from "@/ui/Tooltip";

import { nameOf } from "../layoutH/names";
import {
  effortsForStartModel,
  normalizeAgentKind,
  permissionModesForStartAgent,
} from "../start/startModel";
import {
  DEFAULT_BASE_BRANCH,
  firstSentenceTitle,
  randomHex4,
  sanitizeBranchName,
  worktreeSlug,
} from "../start/worktreeSlug";
import {
  desktopAgentLabel,
  DesktopAgentPill,
  DesktopModelAndPermissionPills,
  DesktopWorktreePill,
} from "./DesktopStartControls";
import { MOD } from "./keys";
import type { DesktopTaskItem } from "./taskModel";

const pillBase =
  "inline-flex h-ctl-sm max-w-full shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-2 text-sm whitespace-nowrap outline-none select-none transition-colors duration-fast hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus/45";

const choiceRow =
  "flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-sm outline-none transition-colors duration-instant hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45";

function leaderLabel(leader: Session, taskTitle: string): string {
  const raw = nameOf(leader);
  if (raw && raw !== taskTitle) return raw;
  return desktopAgentLabel(leader.agent);
}

/**
 * Anchored popover for 「+ Leader」 and 「+ Worker」 (layout.md 13.7):
 * - Header: 「新建 Leader」 or 「新建 Worker」 + Close (no explanatory prose).
 * - Prompt textarea (placeholder 「描述任务…」, ⌘↵ sends).
 * - Pills: owner Leader (only for Worker when task has >1 Leaders), Agent (5 agents),
 *   3-column Model/Effort/Permission (+ non-default permission pill), Worktree
 *   (Worker: 「Leader 的 worktree」/「新 worktree」; Leader: 「同一个 worktree」/「新 worktree」).
 */
export function CreateSessionPopover({
  kind,
  task,
  defaultOwnerLeaderId,
  trigger,
  tooltip,
  open: controlledOpen,
  defaultOpen = false,
  onOpenChange,
  onCreated,
}: {
  kind: "leader" | "worker";
  task: DesktopTaskItem;
  /** Default parent Leader for a new Worker (defaults to first Leader of the task). */
  defaultOwnerLeaderId?: string;
  trigger: ReactElement;
  tooltip?: string;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  onCreated: (session: Session) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const open = controlledOpen ?? uncontrolledOpen;
  const setOpen = (next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };

  const leaders = task.leaders.length > 0 ? task.leaders : task.allLeaders;
  const fallbackLeader = leaders[0];
  const [pickedOwnerId, setPickedOwnerId] = useState<string | undefined>(defaultOwnerLeaderId ?? fallbackLeader?.id);
  const ownerLeader = useMemo(
    () =>
      leaders.find((l) => l.id === pickedOwnerId) ??
      leaders.find((l) => l.id === defaultOwnerLeaderId) ??
      fallbackLeader,
    [defaultOwnerLeaderId, fallbackLeader, leaders, pickedOwnerId],
  );

  const directEnv = ownerLeader ? sessionEnv(hub, ownerLeader.id) : undefined;
  const machineRef = directEnv?.machineId ?? ownerLeader?.machineId ?? task.machineId ?? ownerLeader?.machine;
  const matchesMachine = (e: { machineId: string; machineName: string }) =>
    Boolean(machineRef) && (e.machineId === machineRef || e.machineName === machineRef);
  const env =
    directEnv ??
    hub.envs.find((e) => matchesMachine(e) && e.hostKind === "runtime") ??
    hub.envs.find(matchesMachine);
  const machineId = env?.machineId ?? (ownerLeader?.machineId || task.machineId);
  const envId = env?.envId ?? "native";
  const canWorktree = Boolean(env?.caps.includes("worktrees"));

  const [prompt, setPrompt] = useState("");
  const [launchers, setLaunchers] = useState<LauncherOption[]>([]);
  const [launchersLoaded, setLaunchersLoaded] = useState(false);
  const [selectedLauncherName, setSelectedLauncherName] = useState("");
  const [modelOptions, setModelOptions] = useState<ModelOption[]>([]);
  const [model, setModel] = useState("");
  const [effort, setEffort] = useState("");
  const [permissionMode, setPermissionMode] = useState("");
  const [worktreeOn, setWorktreeOn] = useState(false);
  const [branchOverride, setBranchOverride] = useState("");
  const [baseOverride, setBaseOverride] = useState("");
  const [fallbackHex] = useState(() => randomHex4());
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const activeLauncher = useMemo(() => {
    if (launchers.length === 0) return undefined;
    return (
      launchers.find((l) => l.name === selectedLauncherName) ??
      launchers.find((l) => normalizeAgentKind(l.agent || l.name) === (ownerLeader?.agent ?? "claude")) ??
      launchers[0]
    );
  }, [launchers, ownerLeader?.agent, selectedLauncherName]);

  const activeKind: AgentKind = activeLauncher
    ? normalizeAgentKind(activeLauncher.agent || activeLauncher.name)
    : (ownerLeader?.agent ?? "claude");

  const activeModelOption = useMemo(
    () => modelOptions.find((m) => m.value === model),
    [model, modelOptions],
  );
  const effortOptions = useMemo(
    () => effortsForStartModel(activeKind, activeModelOption),
    [activeKind, activeModelOption],
  );
  const permissionOptions = useMemo(
    () => permissionModesForStartAgent({ agentPermissionModes: env?.agentPermissionModes }, activeKind),
    [activeKind, env?.agentPermissionModes],
  );
  const effectivePermissionMode =
    permissionMode && permissionOptions.includes(permissionMode)
      ? permissionMode
      : (permissionOptions[0] ?? "");

  // Focus prompt textarea whenever the popover opens.
  useEffect(() => {
    if (!open) return;
    const frame = requestAnimationFrame(() => textareaRef.current?.focus());
    return () => cancelAnimationFrame(frame);
  }, [open]);

  // Load launchers on the task's machine/env when opened.
  useEffect(() => {
    if (!open || !machineId || !transport.listLaunchers) return;
    let alive = true;
    void transport
      .listLaunchers(machineId, envId)
      .then((res) => {
        if (!alive) return;
        setLaunchers(res);
        setLaunchersLoaded(true);
      })
      .catch(() => {
        if (!alive) return;
        setLaunchersLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, [envId, machineId, open, transport]);

  // Load start models whenever the active launcher changes while open.
  useEffect(() => {
    if (!open || !machineId || !activeLauncher || !transport.listStartModels) return;
    const launcherName = activeLauncher.name;
    const agentKind = normalizeAgentKind(activeLauncher.agent || launcherName);
    let alive = true;
    void transport
      .listStartModels(machineId, envId, launcherName)
      .then((list) => {
        if (!alive) return;
        setModelOptions(list);
        const defModel = list.find((m) => m.current)?.value ?? list[0]?.value ?? "";
        setModel(defModel);
        const defOpt = list.find((m) => m.value === defModel);
        const effs = effortsForStartModel(agentKind, defOpt);
        setEffort(effs.includes("medium") ? "medium" : (effs[0] ?? ""));
      })
      .catch(() => {
        if (!alive) return;
        setModelOptions([]);
      });
    return () => {
      alive = false;
    };
  }, [activeLauncher, envId, machineId, open, transport]);

  const autoSlug = useMemo(
    () => worktreeSlug(prompt, { role: "leader", now: hub.now, fallbackHex }),
    [fallbackHex, hub.now, prompt],
  );
  const defaultBase = ownerLeader?.worktree?.base || DEFAULT_BASE_BRANCH;
  const trimmed = prompt.trim();
  const canSubmit = Boolean(trimmed && ownerLeader && !sending && (activeLauncher || kind === "worker"));

  const handleSubmit = () => {
    if (!canSubmit || !ownerLeader) return;
    setSending(true);
    setError(null);

    const branch = sanitizeBranchName(branchOverride) || autoSlug;
    const base = baseOverride.trim() || defaultBase;
    const worktree = worktreeOn && canWorktree ? { create: true, branch, base } : undefined;
    const title = firstSentenceTitle(trimmed, kind === "worker" ? "新 Worker" : task.title);

    if (kind === "worker") {
      if (!transport.startWorker) {
        setSending(false);
        setError("这台 Firelink 还不支持直接开 Worker");
        return;
      }
      const input: StartWorkerInput = {
        parentId: ownerLeader.id,
        title,
        prompt: trimmed,
        ...(activeLauncher ? { launcher: activeLauncher.name } : {}),
        ...(!worktree && ownerLeader.cwd ? { cwd: ownerLeader.cwd } : {}),
        ...(model ? { model } : {}),
        ...(effort ? { effort } : {}),
        ...(effectivePermissionMode ? { permissionMode: effectivePermissionMode } : {}),
        ...(worktree ? { worktree } : {}),
      };
      void transport
        .startWorker(input)
        .then((session) => {
          setPrompt("");
          setBranchOverride("");
          setBaseOverride("");
          setWorktreeOn(false);
          setOpen(false);
          onCreated(session);
        })
        .catch((cause: unknown) => {
          setError(failureText("没建起 Worker", cause));
        })
        .finally(() => setSending(false));
      return;
    }

    if (!transport.startLeader || !activeLauncher || !machineId) {
      setSending(false);
      setError("这台 Firelink 还不支持新建 Leader");
      return;
    }
    const leaderCwd = worktree
      ? (ownerLeader.worktree?.repoRoot ?? ownerLeader.cwd ?? "")
      : (ownerLeader.cwd ?? "");
    const input: StartLeaderInput = {
      machineId,
      envId,
      launcher: activeLauncher.name,
      cwd: leaderCwd,
      ...(task.projectId ? { projectId: task.projectId } : {}),
      ...(task.task ? { taskId: task.task.id } : {}),
      title,
      prompt: trimmed,
      ...(model ? { model } : {}),
      ...(effort ? { effort } : {}),
      ...(permissionMode ? { permissionMode } : {}),
      ...(worktree ? { worktree } : {}),
    };
    void transport
      .startLeader(input)
      .then((session) => {
        setPrompt("");
        setBranchOverride("");
        setBaseOverride("");
        setWorktreeOn(false);
        setOpen(false);
        onCreated(session);
      })
      .catch((cause: unknown) => {
        setError(failureText("没建起 Leader", cause));
      })
      .finally(() => setSending(false));
  };

  const titleWord = kind === "worker" ? "新建 Worker" : "新建 Leader";

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setError(null);
      }}
      side="bottom"
      align="end"
      tooltip={tooltip}
      ariaLabel={titleWord}
      className="w-136 max-w-xl"
      trigger={trigger}
    >
      <div data-create-session-popover={kind} className="-m-1 flex flex-col gap-3">
        <div className="flex items-center gap-2">
          <h2 className="min-w-0 flex-1 text-base font-medium text-text">{titleWord}</h2>
          <IconButton
            icon={CloseIcon}
            size="sm"
            variant="ghost"
            label="关闭"
            hint="Esc"
            data-close-create-popover=""
            onClick={() => setOpen(false)}
          />
        </div>

        <div className="flex flex-col gap-2 rounded-lg border-hairline border-border bg-surface p-2">
          <textarea
            ref={textareaRef}
            data-create-prompt=""
            rows={3}
            value={prompt}
            placeholder="描述任务…"
            aria-label="描述任务"
            onChange={(e) => {
              setPrompt(e.target.value);
              if (error) setError(null);
            }}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === "Enter" && !e.nativeEvent.isComposing) {
                e.preventDefault();
                handleSubmit();
              }
            }}
            className={cn(composerField, "min-h-20")}
          />

          <div data-create-controls="" className="flex items-end gap-2 pt-1">
            <div data-create-pills="" className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
              {kind === "worker" && leaders.length > 1 && ownerLeader ? (
                <OwnerLeaderPill
                  leaders={leaders}
                  taskTitle={task.title}
                  selected={ownerLeader}
                  onSelect={setPickedOwnerId}
                />
              ) : null}

              <DesktopAgentPill
                launchers={launchers}
                launchersLoaded={launchersLoaded}
                activeLauncher={activeLauncher}
                onSelectLauncher={(name) => {
                  setSelectedLauncherName(name);
                  setModel("");
                  setEffort("");
                }}
              />

              <DesktopModelAndPermissionPills
                modelOptions={modelOptions}
                model={model}
                onModelChange={(nextModel) => {
                  setModel(nextModel);
                  const opt = modelOptions.find((m) => m.value === nextModel);
                  const nextEffs = effortsForStartModel(activeKind, opt);
                  if (effort && !nextEffs.includes(effort)) {
                    setEffort(nextEffs.includes("medium") ? "medium" : (nextEffs[0] ?? ""));
                  }
                }}
                effortOptions={effortOptions}
                effort={effort}
                onEffortChange={setEffort}
                permissionOptions={permissionOptions}
                permissionMode={effectivePermissionMode}
                onPermissionChange={setPermissionMode}
              />

              {canWorktree ? (
                <DesktopWorktreePill
                  enabled={worktreeOn}
                  onToggle={setWorktreeOn}
                  onLabel="新 worktree"
                  offLabel={kind === "worker" ? "Leader 的 worktree" : "同一个 worktree"}
                  branch={branchOverride}
                  autoSlug={autoSlug}
                  onBranchChange={setBranchOverride}
                  base={baseOverride}
                  defaultBase={defaultBase}
                  onBaseChange={setBaseOverride}
                />
              ) : null}
            </div>

            <Tooltip label={canSubmit ? `发送（${MOD}↵）` : "描述任务后发送"}>
              <span className="shrink-0">
                <button
                  type="button"
                  data-create-send=""
                  disabled={!canSubmit}
                  aria-label="发送"
                  onClick={handleSubmit}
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

        {error ? (
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        ) : null}
      </div>
    </Popover>
  );
}

function OwnerLeaderPill({
  leaders,
  taskTitle,
  selected,
  onSelect,
}: {
  leaders: readonly Session[];
  taskTitle: string;
  selected: Session;
  onSelect: (leaderId: string) => void;
}) {
  const [open, setOpen] = useState(false);

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      ariaLabel="选择 Leader"
      className="w-56"
      trigger={
        <button
          type="button"
          data-create-owner-pill=""
          className={cn(pillBase, "text-text")}
        >
          {/* Visible role prefix: the Leader name may fall back to the agent label, which would read like the agent pill next to it. */}
          <span className="text-tertiary">Leader</span>
          <AgentMark agent={selected.agent} />
          <span className="max-w-32 truncate font-medium">{leaderLabel(selected, taskTitle)}</span>
          <ExpandIcon aria-hidden className="size-3.5 text-tertiary" />
        </button>
      }
    >
      <div className="-m-2 flex flex-col gap-1">
        <p className="px-2 pt-1 text-xs font-medium text-secondary">Leader</p>
        <ul className="flex flex-col gap-0.5">
          {leaders.map((leader) => {
            const isSelected = leader.id === selected.id;
            return (
              <li key={leader.id}>
                <button
                  type="button"
                  data-owner-leader-option={leader.id}
                  onClick={() => {
                    onSelect(leader.id);
                    setOpen(false);
                  }}
                  className={cn(choiceRow, "text-text", isSelected && "bg-selected font-medium")}
                >
                  <AgentMark agent={leader.agent} />
                  <span className="min-w-0 flex-1 truncate">{leaderLabel(leader, taskTitle)}</span>
                  {isSelected ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
                </button>
              </li>
            );
          })}
        </ul>
      </div>
    </Popover>
  );
}
