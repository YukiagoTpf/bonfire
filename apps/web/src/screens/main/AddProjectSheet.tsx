import { useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type RefObject } from "react";

import {
  addProjectFailureText,
  addProjectTargets,
  defaultAddProjectTarget,
  duplicateRemotesOf,
  findEnclosingCheckout,
  folderInputPrefix,
  formatHomePath,
  groupFolderSuggestions,
  isPathQuery,
  isLocalProjectTarget,
  locationMatchesTarget,
  normalizePathKey,
  parentPathWithSep,
} from "@/model/addProject";
import { RUNTIME_DISABLED_MESSAGE, targetByKey } from "@/model/machine";
import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { projectById } from "@/model/selectors";
import type { AgentKind, FolderEntryView, FolderListView, ProjectView } from "@/model/types";
import { agentName } from "@/model/words";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { Field } from "@/ui/Field";
import { BranchIcon, ComputerIcon, DoneIcon, ForwardIcon, ProjectIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Input } from "@/ui/Input";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { Select } from "@/ui/Select";
import { Sheet } from "@/ui/Sheet";
import { Spinner } from "@/ui/Spinner";

const LAST_ENV_STORAGE_KEY = "bonfire.addProject.lastEnv.v1";

function loadLastEnvKey(): string | undefined {
  try {
    return typeof window !== "undefined" ? window.localStorage.getItem(LAST_ENV_STORAGE_KEY) || undefined : undefined;
  } catch {
    return undefined;
  }
}

function saveLastEnvKey(key: string): void {
  try {
    if (typeof window === "undefined") return;
    window.localStorage.setItem(LAST_ENV_STORAGE_KEY, key);
  } catch {
    // Ignore storage failures.
  }
}

function isCoarsePointer(): boolean {
  return typeof window !== "undefined" && typeof window.matchMedia === "function" && window.matchMedia("(pointer: coarse)").matches;
}

function isFinePointer(): boolean {
  return typeof window !== "undefined" && typeof window.matchMedia === "function" && window.matchMedia("(pointer: fine)").matches;
}

/**
 * Reusable 「添加项目」 sheet (Layout I & Layout H, v2 spec):
 * - Computer/environment picker (online envs with `"folders"` cap)
 * - Single search-or-path box (`/` / `~` / `\\` / `C:` lists subfolders with Tab/→ completion)
 * - Grouped suggestions (`在跑的 agent` / `herdr 工作区` / `最近` / `其他检出`)
 * - Desktop local native env only: light `选择文件夹…` calling `window.bonfireDesktop.pickFolder()`
 * - In-sheet one-line error mapping & post-add project navigation.
 */
export function AddProjectSheet({
  open,
  onOpenChange,
  onAdded,
  onOpenProject,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onAdded: (project: ProjectView) => void;
  onOpenProject: (projectId: string) => void;
}) {
  const hub = useHub();
  const targets = addProjectTargets(hub.envs, hub.machines);
  const hasTargets = targets.length > 0;
  const inputRef = useRef<HTMLInputElement>(null);

  return (
    <Sheet
      open={open}
      onOpenChange={onOpenChange}
      title="添加项目"
      layout={hasTargets ? "fill" : "scroll"}
      initialFocus={(openType, panel) => {
        if (openType !== "touch" && isFinePointer() && inputRef.current) {
          return inputRef.current;
        }
        return panel;
      }}
    >
      {open ? (
        <AddProjectBody
          inputRef={inputRef}
          onCancel={() => onOpenChange(false)}
          onAdded={onAdded}
          onOpenProject={onOpenProject}
        />
      ) : null}
    </Sheet>
  );
}

function AddProjectBody({
  inputRef,
  onCancel,
  onAdded,
  onOpenProject,
}: {
  inputRef: RefObject<HTMLInputElement | null>;
  onCancel: () => void;
  onAdded: (project: ProjectView) => void;
  onOpenProject: (projectId: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachineId = useLocalMachine()?.machineId;
  const targets = useMemo(() => addProjectTargets(hub.envs, hub.machines), [hub.envs, hub.machines]);

  const [selectedTargetKey, setSelectedTargetKey] = useState(() => {
    const picked = defaultAddProjectTarget(targets, localMachineId, loadLastEnvKey(), hub.envs);
    return picked?.key ?? "";
  });
  const selectedTarget =
    targetByKey(targets, selectedTargetKey) ??
    defaultAddProjectTarget(targets, localMachineId, loadLastEnvKey(), hub.envs);
  const selectedEnv = selectedTarget?.env;
  const activeKey = selectedTarget?.key ?? "";

  const [queryText, setQueryText] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [reloadTick, setReloadTick] = useState(0);
  const [listState, setListState] = useState<{
    key: string;
    envKey: string;
    result?: FolderListView;
    error?: string;
  }>({ key: "", envKey: "" });
  const [knownByEnv, setKnownByEnv] = useState<Record<string, FolderEntryView[]>>({});
  const [pickedPath, setPickedPath] = useState<string>("");
  const [pickedEntry, setPickedEntry] = useState<FolderEntryView | undefined>();
  const [highlightedIndex, setHighlightedIndex] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [pickingNative, setPickingNative] = useState(false);
  const [submitError, setSubmitError] = useState<string | undefined>();

  const envFieldId = useId();
  const inputFieldId = useId();

  const pathMode = isPathQuery(queryText);

  useEffect(() => {
    if (!queryText.trim()) return;
    const timer = setTimeout(() => setDebouncedQuery(queryText), 150);
    return () => clearTimeout(timer);
  }, [queryText]);

  const effectiveQuery = queryText.trim() ? debouncedQuery : "";
  const requestKey = activeKey ? `${activeKey}#${isPathQuery(effectiveQuery) ? "p" : "q"}#${effectiveQuery}#${reloadTick}` : "";

  useEffect(() => {
    if (!selectedEnv || !activeKey || selectedTarget?.blocked) return;
    let alive = true;
    const isPath = isPathQuery(effectiveQuery);
    void transport
      .browseFolders({
        machineId: selectedEnv.machineId,
        envId: selectedEnv.envId,
        path: isPath ? effectiveQuery.trim() : "",
        query: isPath ? "" : effectiveQuery.trim(),
        limit: 50,
      })
      .then((result) => {
        if (!alive) return;
        setListState({ key: requestKey, envKey: activeKey, result });
        setHighlightedIndex(0);
        if (!isPath || result.folders.length > 0) {
          setKnownByEnv((prev) => {
            const existing = prev[activeKey] ?? [];
            const merged = new Map<string, FolderEntryView>();
            for (const item of existing) merged.set(normalizePathKey(item.path), item);
            for (const item of result.folders) merged.set(normalizePathKey(item.path), item);
            return { ...prev, [activeKey]: [...merged.values()] };
          });
        }
      })
      .catch((cause: unknown) => {
        if (!alive) return;
        const message = cause instanceof Error ? cause.message : String(cause);
        setListState((prev) => ({
          key: requestKey,
          envKey: activeKey,
          result: prev.envKey === activeKey ? prev.result : undefined,
          error: message,
        }));
      });
    return () => {
      alive = false;
    };
  }, [activeKey, effectiveQuery, requestKey, selectedEnv, selectedTarget?.blocked, transport]);

  const loadingList = Boolean(requestKey && listState.key !== requestKey);
  const currentError = listState.key === requestKey ? listState.error : undefined;
  const activeResult = listState.envKey === activeKey ? listState.result : undefined;
  const knownEntries = useMemo(() => (activeKey ? knownByEnv[activeKey] ?? [] : []), [activeKey, knownByEnv]);
  const folders = useMemo(() => activeResult?.folders ?? [], [activeResult]);
  const home = activeResult?.home;
  const resolvedDir = activeResult?.dir ?? "";
  const suggestionsGroups = useMemo(() => {
    if (pathMode) return [];
    const groups = groupFolderSuggestions(folders);
    const items: Array<{ key: string; label: string; rows: Array<{ entry: FolderEntryView; index: number }> }> = [];
    let offset = 0;
    for (const group of groups) {
      const rows = group.entries.map((entry, idx) => ({ entry, index: offset + idx }));
      offset += group.entries.length;
      items.push({ key: group.key, label: group.label, rows });
    }
    return items;
  }, [folders, pathMode]);
  const flatEntries = useMemo(
    () => (pathMode ? folders : suggestionsGroups.flatMap((g) => g.rows.map((r) => r.entry))),
    [folders, pathMode, suggestionsGroups],
  );
  const sharedRemotes = useMemo(() => duplicateRemotesOf(folders, hub.projects), [folders, hub.projects]);

  const canPickNativeFolder =
    isLocalProjectTarget(selectedTarget, localMachineId) &&
    typeof window !== "undefined" &&
    typeof window.bonfireDesktop?.pickFolder === "function";

  const matchedEntry = useMemo(() => {
    if (!pickedPath) return undefined;
    if (pickedEntry && normalizePathKey(pickedEntry.path) === normalizePathKey(pickedPath)) return pickedEntry;
    const key = normalizePathKey(pickedPath);
    return folders.find((f) => normalizePathKey(f.path) === key) ?? knownEntries.find((f) => normalizePathKey(f.path) === key);
  }, [folders, knownEntries, pickedEntry, pickedPath]);

  const enclosingCheckout = useMemo(
    () => (pickedPath ? findEnclosingCheckout(pickedPath, knownEntries) : undefined),
    [knownEntries, pickedPath],
  );

  // Also check hub projects directly when a folder came from typed input or native dialog.
  const matchedExistingProjectId = useMemo(() => {
    if (matchedEntry?.projectId) return matchedEntry.projectId;
    if (!pickedPath || !selectedTarget) return undefined;
    const targetKey = normalizePathKey(pickedPath);
    return hub.projects.find((p) =>
      p.locations.some((l) => locationMatchesTarget(l, selectedTarget) && normalizePathKey(l.dir) === targetKey),
    )?.id;
  }, [hub.projects, matchedEntry, pickedPath, selectedTarget]);

  const targetDir = useMemo(() => {
    if (pickedPath) return pickedPath;
    if (pathMode && queryText.trim()) return queryText.trim();
    return "";
  }, [pathMode, pickedPath, queryText]);

  const selectEntry = (entry: FolderEntryView) => {
    if (entry.projectId) {
      onOpenProject(entry.projectId);
      return;
    }
    setSubmitError(undefined);
    setPickedPath(entry.path);
    setPickedEntry(entry);
  };

  const drillIntoFolder = (path: string) => {
    const next = folderInputPrefix(path);
    setSubmitError(undefined);
    setQueryText(next);
    setDebouncedQuery(next);
    setPickedPath(path);
    inputRef.current?.focus();
  };

  const stepToParent = () => {
    if (!resolvedDir) return;
    const parent = parentPathWithSep(resolvedDir);
    if (!parent) return;
    setSubmitError(undefined);
    setQueryText(parent);
    setDebouncedQuery(parent);
    setPickedPath(parent.length > 1 ? parent.replace(/[\\/]+$/u, "") : parent);
    inputRef.current?.focus();
  };

  const handleNativePick = async () => {
    if (!canPickNativeFolder || pickingNative || submitting) return;
    const picker = window.bonfireDesktop?.pickFolder;
    if (!picker) return;
    setPickingNative(true);
    setSubmitError(undefined);
    try {
      const picked = await picker();
      if (!picked) return;
      setPickedPath(picked);
      setPickedEntry(undefined);
      setQueryText(picked);
      setDebouncedQuery(picked);
    } finally {
      setPickingNative(false);
    }
  };

  const handleInputKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return;
    if (flatEntries.length > 0 && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      event.preventDefault();
      const delta = event.key === "ArrowDown" ? 1 : -1;
      setHighlightedIndex((prev) => (prev + delta + flatEntries.length) % flatEntries.length);
      return;
    }
    const active = flatEntries[highlightedIndex];
    if (!active || !pathMode) return;
    if (event.key === "Tab" && !event.shiftKey) {
      const completed = folderInputPrefix(active.path);
      if (queryText !== completed) {
        event.preventDefault();
        drillIntoFolder(active.path);
      }
      return;
    }
    if (event.key === "ArrowRight" && !isCoarsePointer()) {
      const el = event.currentTarget;
      const atEnd = el.selectionStart === queryText.length && el.selectionEnd === queryText.length;
      const completed = folderInputPrefix(active.path);
      if (atEnd && queryText !== completed) {
        event.preventDefault();
        drillIntoFolder(active.path);
      }
    }
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!selectedEnv || !selectedTarget || selectedTarget.blocked || !targetDir || submitting) return;
    if (matchedExistingProjectId) {
      onOpenProject(matchedExistingProjectId);
      return;
    }
    setSubmitting(true);
    setSubmitError(undefined);
    saveLastEnvKey(selectedTarget.key);
    try {
      const project = await transport.addProject({
        machineId: selectedEnv.machineId,
        envId: selectedEnv.envId,
        dir: targetDir,
      });
      onAdded(project);
    } catch (error) {
      setSubmitError(addProjectFailureText(error));
    } finally {
      setSubmitting(false);
    }
  };

  if (targets.length === 0) {
    return (
      <div className="flex flex-col gap-4">
        <Notice tone="info">需要至少一台在线且支持浏览目录的电脑，现在没有可用的电脑。</Notice>
        <div className="flex justify-end">
          <Button variant="secondary" onClick={onCancel}>
            关闭
          </Button>
        </div>
      </div>
    );
  }

  const envOptions = targets.map((target) => {
    const baseLabel = target.kind === "plugin"
      ? `${target.machineName} · ${target.env?.name || target.env?.envId}`
      : target.wsl ? `${target.machineName} · WSL (${target.wsl})` : target.machineName;
    const label = isLocalProjectTarget(target, localMachineId) ? `本机 · ${baseLabel}` : baseLabel;
    const detail = [
      target.kind === "plugin" ? "插件" : "",
      target.blocked === "runtime-missing"
        ? "未启用运行时"
        : target.blocked === "offline"
          ? "离线"
          : target.blocked === "folders-unsupported" ? "不支持浏览目录" : "",
    ].filter(Boolean);
    return { value: target.key, label, detail: detail.join(" · ") };
  });

  const isGitSummary = Boolean(matchedEntry?.git || enclosingCheckout);
  const summaryBranch = matchedEntry?.branch || enclosingCheckout?.branch;
  const summaryRemote = matchedEntry?.remote || enclosingCheckout?.remote;
  const summaryLine = isGitSummary
    ? ["git 检出", summaryBranch, summaryRemote].filter(Boolean).join(" · ")
    : "不是 git 仓库，按文件夹名建项目";

  const renderEntryRow = (entry: FolderEntryView, index: number) => {
    const isHighlighted = index === highlightedIndex;
    const isSelected = Boolean(pickedPath && normalizePathKey(pickedPath) === normalizePathKey(entry.path));
    const isAdded = Boolean(entry.projectId);
    const showSharedRemote = Boolean(entry.remote && sharedRemotes.has(entry.remote) && !isAdded);
    const metaParts: string[] = [];
    if (entry.source === "running" && entry.agent) metaParts.push(`${agentName(entry.agent as AgentKind)} 工作中`);
    if (showSharedRemote) metaParts.push("同一仓库的另一个检出");
    const secondaryLine = metaParts.join(" · ");

    return (
      <li
        key={`${entry.source}:${entry.path}`}
        className={cn(
          "mx-1 flex items-center rounded-md",
          isSelected ? "bg-selected" : isHighlighted ? "bg-hover" : "hover:bg-hover active:bg-selected",
        )}
      >
        <button
          type="button"
          data-folder-entry={entry.path}
          aria-pressed={isSelected || undefined}
          onClick={() => selectEntry(entry)}
          className={cn(
            "flex min-h-ctl-row min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md py-1.5 pl-2 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
            pathMode && !isAdded ? "pr-1" : "pr-2",
          )}
        >
          {entry.git ? (
            <BranchIcon aria-hidden className="size-4 shrink-0 text-secondary" />
          ) : (
            <ProjectIcon aria-hidden className="size-4 shrink-0 text-secondary" />
          )}
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className={cn("min-w-0 truncate text-base text-text", isSelected && "font-medium")}>{entry.name}</span>
              {entry.branch ? <Badge tone="neutral">{entry.branch}</Badge> : null}
            </span>
            <span className="truncate font-mono text-xs text-secondary">{formatHomePath(entry.path, home)}</span>
            {secondaryLine ? <span className="truncate text-xs text-tertiary">{secondaryLine}</span> : null}
          </span>
          {isAdded ? <Badge tone="neutral">已添加</Badge> : isSelected ? <DoneIcon aria-hidden className="size-4 shrink-0 text-ink" /> : null}
        </button>
        {pathMode && !isAdded ? (
          <IconButton
            icon={ForwardIcon}
            size="sm"
            variant="ghost"
            label={`进入 ${entry.name}`}
            onClick={() => drillIntoFolder(entry.path)}
          />
        ) : null}
      </li>
    );
  };

  return (
    <form className="flex min-h-0 flex-1 flex-col gap-3" onSubmit={(e) => void handleSubmit(e)}>
      <div className="flex shrink-0 flex-col gap-3">
        <Field id={envFieldId} label="电脑与 WSL" disabled={submitting}>
          <Select
            value={activeKey || null}
            onValueChange={(next) => {
              const nextTarget = targetByKey(targets, next);
              setSelectedTargetKey(next);
              if (nextTarget && !nextTarget.blocked) saveLastEnvKey(next);
              setQueryText("");
              setDebouncedQuery("");
              setPickedPath("");
              setPickedEntry(undefined);
              setSubmitError(undefined);
            }}
            options={envOptions}
            placeholder="选择电脑"
          />
        </Field>

        <div className="flex flex-col gap-2">
          <Field id={inputFieldId} label="文件夹" disabled={submitting}>
            <Input
              ref={inputRef}
              mono={pathMode}
              value={queryText}
              onChange={(event) => {
                const next = event.target.value;
                setQueryText(next);
                setSubmitError(undefined);
                if (isPathQuery(next)) {
                  setPickedEntry(undefined);
                }
              }}
              onKeyDown={handleInputKeyDown}
              placeholder="搜索，或输入路径（如 ~/code/app）"
            />
          </Field>
          {canPickNativeFolder ? (
            <div className="flex items-center justify-between gap-2">
              <Button
                type="button"
                variant="secondary"
                size="sm"
                busy={pickingNative}
                disabled={submitting}
                onClick={() => void handleNativePick()}
              >
                选择文件夹…
              </Button>
            </div>
          ) : null}
        </div>

        {pathMode && resolvedDir ? (
          <div className="flex items-center justify-between gap-2 rounded-md bg-surface-sunken px-3 py-1.5">
            <span className="min-w-0 truncate font-mono text-xs text-secondary">{formatHomePath(resolvedDir, home)}</span>
            {parentPathWithSep(resolvedDir) ? (
              <Button type="button" variant="ghost" size="sm" onClick={stepToParent}>
                上一级
              </Button>
            ) : null}
          </div>
        ) : null}
      </div>

      <div className="flex min-h-24 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-surface">
        {selectedTarget?.blocked === "runtime-missing" ? (
          <div className="p-3">
            <Notice tone="warning">{RUNTIME_DISABLED_MESSAGE}</Notice>
          </div>
        ) : selectedTarget?.blocked === "offline" ? (
          <div className="p-3">
            <Notice tone="warning">这台电脑现在不在线，等它上线后再添加项目。</Notice>
          </div>
        ) : selectedTarget?.blocked === "folders-unsupported" ? (
          <div className="p-3">
            <Notice tone="warning">这个运行时还不支持浏览目录或添加项目。请升级电脑上的 bonfire；不会改用 herdr。</Notice>
          </div>
        ) : currentError ? (
          <div className="p-2">
            <Notice
              tone="error"
              onRetry={() => setReloadTick((n) => n + 1)}
              retryText="重试"
              retryLabel="重新读取目录"
            >
              {currentError}
            </Notice>
          </div>
        ) : loadingList && folders.length === 0 ? (
          <output className="m-auto flex items-center justify-center gap-2 px-4 py-6 text-sm text-secondary">
            <Spinner size="sm" />
            <span>正在读取目录…</span>
          </output>
        ) : folders.length === 0 ? (
          <p className="m-auto px-4 py-6 text-center text-sm text-secondary">
            {pathMode ? "这个路径下没有子文件夹" : "没有找到匹配的文件夹"}
          </p>
        ) : (
          <ScrollArea aria-label="文件夹列表" className="min-h-0 flex-1" edgeFade fadeFrom="surface">
            <div className="flex flex-col gap-2 py-2">
              {pathMode ? (
                <ul aria-label="子文件夹" className="flex flex-col gap-0.5">
                  {folders.map((entry, idx) => renderEntryRow(entry, idx))}
                </ul>
              ) : (
                suggestionsGroups.map((group) => (
                  <section key={group.key} aria-label={group.label} className="flex flex-col gap-1">
                    <h3 className="px-3 text-xs font-medium text-secondary">{group.label}</h3>
                    <ul className="flex flex-col gap-0.5">
                      {group.rows.map(({ entry, index }) => renderEntryRow(entry, index))}
                    </ul>
                  </section>
                ))
              )}
              {activeResult?.more ? (
                <p className="px-3 pt-1 text-xs text-tertiary">还有更多匹配结果，继续输入可缩小范围</p>
              ) : null}
            </div>
          </ScrollArea>
        )}
      </div>

      <div className="flex shrink-0 flex-col gap-3">
        {targetDir ? (
          <div className="flex flex-col gap-1 rounded-lg bg-surface-sunken px-3 py-2" data-selected-folder="">
            <div className="flex items-center gap-1.5 text-xs text-text">
              <ComputerIcon aria-hidden className="size-3.5 shrink-0 text-secondary" />
              <span className="min-w-0 flex-1 font-mono break-all select-text">{formatHomePath(targetDir, home)}</span>
            </div>
            <p className="text-xs text-secondary">{summaryLine}</p>
            {enclosingCheckout ? (
              <p className="text-xs text-secondary">{`在 ${enclosingCheckout.name} 检出里`}</p>
            ) : null}
          </div>
        ) : null}

        {submitError ? (
          <Notice tone="error" onDismiss={() => setSubmitError(undefined)}>
            {submitError}
          </Notice>
        ) : null}

        <div className="flex items-center justify-end gap-2 pt-1">
          <Button type="button" variant="ghost" disabled={submitting} onClick={onCancel}>
            取消
          </Button>
          <Button type="submit" variant="primary" busy={submitting} disabled={!targetDir || !selectedEnv || Boolean(selectedTarget?.blocked) || submitting}>
            {matchedExistingProjectId ? `打开 ${projectById(hub, matchedExistingProjectId)?.name ?? "项目"}` : "添加项目"}
          </Button>
        </div>
      </div>
    </form>
  );
}
