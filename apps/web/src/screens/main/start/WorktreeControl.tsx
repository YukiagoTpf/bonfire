import { useId } from "react";

import { formatHomePath } from "@/model/addProject";
import { cn } from "@/ui/cn";
import { Field } from "@/ui/Field";
import { BranchIcon, ExpandIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Popover } from "@/ui/Popover";
import { Switch } from "@/ui/Switch";
import { Tooltip } from "@/ui/Tooltip";

import { sanitizeBranchName, worktreePath } from "./worktreeSlug";

/**
 * 「新开 worktree」 pill and popover:
 * - Disabled with a clear tooltip reason when the folder is not a git repo.
 * - When ON, shows the branch slug right on the pill; clicking opens a popover
 *   with toggle switch, editable branch name, editable base branch text input,
 *   and path preview.
 */
export function WorktreeControl({
  isGit,
  enabled,
  onToggle,
  branch,
  autoSlug,
  onBranchChange,
  base,
  defaultBase,
  onBaseChange,
  repoDir,
  side = "top",
}: {
  isGit: boolean;
  enabled: boolean;
  onToggle: (next: boolean) => void;
  /** User-edited branch name, or empty string to track `autoSlug`. */
  branch: string;
  autoSlug: string;
  onBranchChange: (next: string) => void;
  /** User-edited base branch/commit/tag, or empty to use `defaultBase` / HEAD. */
  base: string;
  /** Detected current branch from folder check, if known. */
  defaultBase?: string;
  onBaseChange: (next: string) => void;
  repoDir: string;
  side?: "top" | "bottom";
}) {
  const branchInputId = useId();
  const baseInputId = useId();

  const effectiveBranch = sanitizeBranchName(branch) || autoSlug;
  const effectiveBase = base.trim() || defaultBase?.trim() || "";
  const preview = worktreePath(repoDir, effectiveBranch);
  const shortPreview = formatHomePath(preview, "/home/me");

  if (!isGit) {
    return (
      <Tooltip label="不是 git 仓库，不能新开 worktree">
        <span className="inline-flex">
          <button
            type="button"
            disabled
            data-start-worktree-pill=""
            data-worktree-state="disabled"
            aria-label="主目录，不可新开 worktree：不是 git 仓库"
            className="inline-flex h-ctl-sm shrink-0 cursor-not-allowed items-center gap-1 rounded-full px-2 text-sm text-tertiary whitespace-nowrap disabled:opacity-45 select-none"
          >
            <BranchIcon aria-hidden className="size-3.5 shrink-0" />
            <span>主目录</span>
          </button>
        </span>
      </Tooltip>
    );
  }

  const trigger = (
    <button
      type="button"
      data-start-worktree-pill=""
      data-worktree-state={enabled ? "on" : "off"}
      aria-pressed={enabled}
      aria-label={
        enabled
          ? `新开 worktree 已开启，分支 ${effectiveBranch}${effectiveBase ? `，基于 ${effectiveBase}` : ""}`
          : "主目录，未开启 worktree"
      }
      className={cn(
        "relative inline-flex h-ctl-sm max-w-full shrink-0 cursor-pointer items-center gap-1 rounded-full px-2 text-sm whitespace-nowrap outline-none select-none transition-colors duration-fast ease-out press focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-1 focus-visible:ring-offset-bg pointer-coarse:after:absolute pointer-coarse:after:inset-x-0 pointer-coarse:after:-inset-y-1",
        enabled
          ? "bg-selected text-text ring-1 ring-inset ring-border-strong/55 hover:bg-control-hover data-[popup-open]:bg-selected"
          : "text-tertiary hover:bg-hover hover:text-secondary data-[popup-open]:bg-selected data-[popup-open]:text-text",
      )}
    >
      <BranchIcon aria-hidden className={cn("size-3.5 shrink-0", enabled ? "text-ink" : "text-tertiary")} />
      {enabled ? (
        <>
          <span className="shrink-0 font-medium">新开 worktree</span>
          <span aria-hidden className="shrink-0 text-tertiary">·</span>
          <span className="min-w-0 truncate font-mono text-xs text-text">{effectiveBranch}</span>
        </>
      ) : (
        <span className="shrink-0">主目录</span>
      )}
      <ExpandIcon aria-hidden className={cn("size-3.5 shrink-0", enabled ? "text-secondary" : "text-tertiary")} />
    </button>
  );

  return (
    <Popover
      side={side}
      align="start"
      tooltip={
        enabled
          ? `分支 ${effectiveBranch}${effectiveBase ? `（基于 ${effectiveBase}）` : ""} · ${shortPreview}`
          : "开启后在独立分支与目录中工作"
      }
      ariaLabel="worktree 设置"
      trigger={trigger}
    >
      <div className="flex w-72 flex-col gap-3">
        <Switch
          checked={enabled}
          onCheckedChange={onToggle}
          label="新开 worktree"
          description="在独立目录和分支里工作，不影响主目录"
        />
        {enabled ? (
          <div className="flex flex-col gap-3 border-t border-border pt-3">
            <Field id={branchInputId} label="分支名" description="默认由首条消息生成，可直接改名">
              <Input
                size="sm"
                mono
                value={branch}
                placeholder={autoSlug}
                onChange={(e) => onBranchChange(e.target.value)}
              />
            </Field>
            <Field id={baseInputId} label="基于分支" description="可填分支、标签或提交，留空基于当前分支">
              <Input
                size="sm"
                mono
                value={base}
                placeholder={defaultBase || "当前分支"}
                onChange={(e) => onBaseChange(e.target.value)}
              />
            </Field>
            <div className="flex flex-col gap-1 rounded-md bg-surface-sunken px-3 py-2">
              <span className="text-xs text-tertiary">工作目录</span>
              <span className="font-mono text-xs break-all text-secondary select-text">{shortPreview}</span>
            </div>
          </div>
        ) : null}
      </div>
    </Popover>
  );
}
