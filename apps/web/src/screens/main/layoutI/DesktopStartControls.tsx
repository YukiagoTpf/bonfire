import { useState } from "react";

import { modelName } from "@/model/format";
import type { LauncherOption, ModelOption } from "@/model/transport";
import type { AgentKind } from "@/model/types";
import { permissionModeName } from "@/model/words";
import { AgentMark } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { Field } from "@/ui/Field";
import { BranchIcon, DoneIcon, ExpandIcon, ProjectKeeperIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Popover } from "@/ui/Popover";
import { Separator } from "@/ui/Separator";
import { Tooltip } from "@/ui/Tooltip";

import { DANGEROUS_PERMISSION_MODES, normalizeAgentKind } from "../start/startModel";
import { sanitizeBranchName } from "../start/worktreeSlug";

/** Desktop canonical agent full names (layout.md 13.10). */
export const DESKTOP_AGENT_LABEL: Record<AgentKind, string> = {
  claude: "Claude Code",
  codex: "Codex",
  pi: "Pi",
  agy: "Antigravity",
  grok: "Grok",
};

export const DESKTOP_AGENT_ORDER: readonly AgentKind[] = ["claude", "codex", "pi", "agy", "grok"];

export function desktopAgentLabel(agent: AgentKind): string {
  return DESKTOP_AGENT_LABEL[agent] ?? agent;
}

const pillBase =
  "inline-flex h-ctl-sm max-w-full shrink-0 cursor-pointer items-center gap-1.5 rounded-full px-2 text-sm whitespace-nowrap outline-none select-none transition-colors duration-fast hover:bg-hover focus-visible:ring-2 focus-visible:ring-focus/45";

const choiceRow =
  "flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-sm outline-none transition-colors duration-instant hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45";

/**
 * Agent picker pill shared by WelcomePage (13.4) and CreateSessionPopover (13.7):
 * lists all 5 known agents (installed selectable; missing greyed with 「未安装」),
 * plus `<project> Keeper` as the last option on WelcomePage.
 */
export function DesktopAgentPill({
  launchers,
  launchersLoaded,
  activeLauncher,
  keeperMode,
  allowKeeper,
  keeperLabel,
  onSelectLauncher,
  onSelectKeeper,
}: {
  launchers: readonly LauncherOption[];
  launchersLoaded: boolean;
  activeLauncher?: LauncherOption;
  keeperMode?: boolean;
  allowKeeper?: boolean;
  keeperLabel?: string;
  onSelectLauncher: (name: string) => void;
  onSelectKeeper?: () => void;
}) {
  const [open, setOpen] = useState(false);

  const byKind = new Map<AgentKind, LauncherOption>();
  for (const item of launchers) {
    const kind = normalizeAgentKind(item.agent || item.name);
    if (!byKind.has(kind)) byKind.set(kind, item);
  }
  const activeKind: AgentKind = activeLauncher
    ? normalizeAgentKind(activeLauncher.agent || activeLauncher.name)
    : "claude";

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      ariaLabel="选择 Agent"
      className="w-60"
      trigger={
        <button
          type="button"
          data-start-agent-pill=""
          data-keeper-mode={keeperMode ? "true" : undefined}
          className={cn(pillBase, "text-text")}
        >
          {keeperMode ? (
            <>
              <ProjectKeeperIcon aria-hidden className="size-3.5 text-secondary" />
              <span className="truncate font-medium">{keeperLabel ?? "Keeper"}</span>
            </>
          ) : (
            <>
              <AgentMark agent={activeKind} />
              <span className="truncate font-medium">{desktopAgentLabel(activeKind)}</span>
            </>
          )}
          <ExpandIcon aria-hidden className="size-3.5 text-tertiary" />
        </button>
      }
    >
      <ul data-agent-picker-list="" className="-m-3 flex flex-col gap-0.5">
        {DESKTOP_AGENT_ORDER.map((kind) => {
          const launcher = byKind.get(kind);
          const installed = Boolean(launcher);
          const selected = !keeperMode && Boolean(launcher && launcher.name === activeLauncher?.name);
          return (
            <li key={kind}>
              <button
                type="button"
                disabled={!installed}
                data-agent-option={kind}
                onClick={() => {
                  if (!launcher) return;
                  onSelectLauncher(launcher.name);
                  setOpen(false);
                }}
                className={cn(
                  choiceRow,
                  installed ? "text-text" : "cursor-not-allowed text-disabled hover:bg-transparent",
                  selected && "bg-selected font-medium",
                )}
              >
                <AgentMark agent={kind} />
                <span className="min-w-0 flex-1 truncate">{desktopAgentLabel(kind)}</span>
                {!installed && launchersLoaded ? (
                  <span className="shrink-0 text-xs text-tertiary">未安装</span>
                ) : selected ? (
                  <DoneIcon aria-hidden className="size-3.5 text-text" />
                ) : null}
              </button>
            </li>
          );
        })}
        {allowKeeper && onSelectKeeper ? (
          <>
            <li className="my-1 px-1">
              <Separator />
            </li>
            <li>
              <button
                type="button"
                data-agent-option="keeper"
                onClick={() => {
                  onSelectKeeper();
                  setOpen(false);
                }}
                className={cn(choiceRow, "text-text", keeperMode && "bg-selected font-medium")}
              >
                <ProjectKeeperIcon aria-hidden className="size-4 text-secondary" />
                <span className="min-w-0 flex-1 truncate">{keeperLabel ?? "Keeper"}</span>
                {keeperMode ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
              </button>
            </li>
          </>
        ) : null}
      </ul>
    </Popover>
  );
}

/**
 * 3-column Model / Effort / Permission popover + standalone non-default permission pill
 * (layout.md 13.4, 13.5, 13.7). Selecting an option updates state without closing the
 * popover so users can configure all three dimensions in one pass.
 */
export function DesktopModelAndPermissionPills({
  modelOptions,
  model,
  onModelChange,
  effortOptions,
  effort,
  onEffortChange,
  permissionOptions,
  permissionMode,
  onPermissionChange,
}: {
  modelOptions: readonly ModelOption[];
  model: string;
  onModelChange: (value: string) => void;
  effortOptions: readonly string[];
  effort: string;
  onEffortChange: (value: string) => void;
  permissionOptions: readonly string[];
  permissionMode: string;
  onPermissionChange: (value: string) => void;
}) {
  const [open, setOpen] = useState(false);

  const activeModelOption = modelOptions.find((m) => m.value === model);
  const modelLabel = activeModelOption
    ? modelName(activeModelOption.value)
    : model
      ? modelName(model)
      : "默认模型";
  const effortLabel = effortOptions.length > 0 ? effort || "默认" : "";
  const pillText = effortLabel ? `${modelLabel} · ${effortLabel}` : modelLabel;

  const defaultPermission = permissionOptions[0] ?? "";
  const showPermPill = Boolean(permissionMode && defaultPermission && permissionMode !== defaultPermission);
  const dangerousPerm = DANGEROUS_PERMISSION_MODES.has(permissionMode);

  const hasModel = modelOptions.length > 0 || Boolean(model);
  const hasEffort = effortOptions.length > 0;
  const hasPermission = permissionOptions.length > 0;

  if (!hasModel && !hasEffort && !hasPermission) return null;

  return (
    <>
      <Popover
        open={open}
        onOpenChange={setOpen}
        side="top"
        align="start"
        ariaLabel="模型、思考强度、权限模式"
        className="w-auto max-w-2xl"
        trigger={
          <button
            type="button"
            data-start-model-pill=""
            className={cn(pillBase, "text-secondary hover:text-text")}
          >
            <span className="truncate">{pillText}</span>
            <ExpandIcon aria-hidden className="size-3.5 text-tertiary" />
          </button>
        }
      >
        <div
          data-three-col-picker=""
          className="-m-2 flex flex-col gap-3 sm:flex-row sm:items-start"
        >
          <section aria-label="模型" className="min-w-40">
            <h3 className="px-2 pb-1 text-xs font-medium text-secondary">模型</h3>
            <ul className="flex flex-col gap-0.5">
              {modelOptions.length > 0 ? (
                modelOptions.map((item) => {
                  const selected = item.value === model;
                  return (
                    <li key={item.value}>
                      <button
                        type="button"
                        data-model-option={item.value}
                        onClick={() => onModelChange(item.value)}
                        className={cn(choiceRow, "text-text", selected && "bg-selected font-medium")}
                      >
                        <span className="min-w-0 flex-1 truncate">{modelName(item.value)}</span>
                        {selected ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
                      </button>
                    </li>
                  );
                })
              ) : (
                <li className="px-2 py-1 text-sm text-secondary">{modelLabel}</li>
              )}
            </ul>
          </section>

          {hasEffort ? (
            <section aria-label="思考强度" className="min-w-28 border-t border-border pt-2 sm:border-t-0 sm:border-l sm:pt-0 sm:pl-3">
              <h3 className="px-2 pb-1 text-xs font-medium text-secondary">思考强度</h3>
              <ul className="flex flex-col gap-0.5">
                {effortOptions.map((level) => {
                  const selected = level === effort;
                  return (
                    <li key={level}>
                      <button
                        type="button"
                        data-effort-option={level}
                        onClick={() => onEffortChange(level)}
                        className={cn(choiceRow, "text-text", selected && "bg-selected font-medium")}
                      >
                        <span className="min-w-0 flex-1 truncate">{level}</span>
                        {selected ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ) : null}

          {hasPermission ? (
            <section aria-label="权限模式" className="min-w-36 border-t border-border pt-2 sm:border-t-0 sm:border-l sm:pt-0 sm:pl-3">
              <h3 className="px-2 pb-1 text-xs font-medium text-secondary">权限模式</h3>
              <ul className="flex flex-col gap-0.5">
                {permissionOptions.map((mode) => {
                  const selected = mode === permissionMode;
                  const warn = DANGEROUS_PERMISSION_MODES.has(mode);
                  return (
                    <li key={mode}>
                      <button
                        type="button"
                        data-permission-option={mode}
                        onClick={() => onPermissionChange(mode)}
                        className={cn(
                          choiceRow,
                          warn ? "text-warning" : "text-text",
                          selected && "bg-selected font-medium",
                        )}
                      >
                        <span className="min-w-0 flex-1 truncate">{permissionModeName(mode)}</span>
                        {selected ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ) : null}
        </div>
      </Popover>

      {showPermPill ? (
        <Tooltip label="权限模式">
          <button
            type="button"
            data-start-permission-pill={permissionMode}
            data-permission-warning={dangerousPerm ? "true" : undefined}
            onClick={() => setOpen(true)}
            className={cn(
              pillBase,
              dangerousPerm
                ? "border-hairline border-warning/50 bg-surface-raised font-medium text-warning"
                : "border-hairline border-border bg-surface-raised text-secondary hover:text-text",
            )}
          >
            <span>{permissionModeName(permissionMode)}</span>
          </button>
        </Tooltip>
      ) : null}
    </>
  );
}

/**
 * Compact worktree choice pill (layout.md 13.4 & 13.7):
 * - WelcomePage: 「新 worktree」 / 「项目目录」
 * - Create Leader: 「同一个 worktree」 / 「新 worktree」
 * - Create Worker: 「Leader 的 worktree」 / 「新 worktree」
 */
export function DesktopWorktreePill({
  enabled,
  onToggle,
  onLabel = "新 worktree",
  offLabel = "项目目录",
  branch,
  autoSlug,
  onBranchChange,
  base,
  defaultBase,
  onBaseChange,
}: {
  enabled: boolean;
  onToggle: (next: boolean) => void;
  onLabel?: string;
  offLabel?: string;
  branch?: string;
  autoSlug?: string;
  onBranchChange?: (next: string) => void;
  base?: string;
  defaultBase?: string;
  onBaseChange?: (next: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const effectiveBranch = sanitizeBranchName(branch ?? "") || autoSlug || "";

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      ariaLabel="worktree 选项"
      className="w-64"
      trigger={
        <button
          type="button"
          data-start-worktree-pill=""
          data-worktree-state={enabled ? "on" : "off"}
          className={cn(pillBase, enabled ? "text-text" : "text-secondary hover:text-text")}
        >
          <BranchIcon aria-hidden className="size-3.5 text-tertiary" />
          <span className="truncate">{enabled ? onLabel : offLabel}</span>
          <ExpandIcon aria-hidden className="size-3.5 text-tertiary" />
        </button>
      }
    >
      <div className="-m-2 flex flex-col gap-2">
        <ul className="flex flex-col gap-0.5">
          <li>
            <button
              type="button"
              data-worktree-choice="on"
              onClick={() => onToggle(true)}
              className={cn(choiceRow, "text-text", enabled && "bg-selected font-medium")}
            >
              <span className="min-w-0 flex-1 truncate">{onLabel}</span>
              {enabled ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
            </button>
          </li>
          <li>
            <button
              type="button"
              data-worktree-choice="off"
              onClick={() => {
                onToggle(false);
                setOpen(false);
              }}
              className={cn(choiceRow, "text-text", !enabled && "bg-selected font-medium")}
            >
              <span className="min-w-0 flex-1 truncate">{offLabel}</span>
              {!enabled ? <DoneIcon aria-hidden className="size-3.5 text-text" /> : null}
            </button>
          </li>
        </ul>

        {enabled && onBranchChange ? (
          <div className="flex flex-col gap-2 border-t border-border pt-2">
            <Field label="分支名">
              <Input
                size="sm"
                value={branch ?? ""}
                placeholder={autoSlug || "分支名"}
                onChange={(e) => onBranchChange(e.target.value)}
              />
            </Field>
            {onBaseChange ? (
              <Field label="基于分支">
                <Input
                  size="sm"
                  value={base ?? ""}
                  placeholder={defaultBase || "HEAD"}
                  onChange={(e) => onBaseChange(e.target.value)}
                />
              </Field>
            ) : null}
            {effectiveBranch ? (
              <p className="truncate font-mono text-xs text-tertiary">{effectiveBranch}</p>
            ) : null}
          </div>
        ) : null}
      </div>
    </Popover>
  );
}
