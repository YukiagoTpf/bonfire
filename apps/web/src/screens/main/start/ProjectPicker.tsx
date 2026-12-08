import { useMemo, useState } from "react";

import { formatHomePath } from "@/model/addProject";
import { ProjectAvatar } from "@/ui/Avatar";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { AddIcon, ComputerIcon, DoneIcon, ExpandIcon, ProjectIcon, SearchIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Popover } from "@/ui/Popover";
import { ScrollArea } from "@/ui/ScrollArea";
import { Sheet } from "@/ui/Sheet";
import { Tooltip } from "@/ui/Tooltip";

import type { StartProjectTarget } from "./startModel";

interface MachineBucket {
  key: string;
  label: string;
  online: boolean;
  local: boolean;
  items: StartProjectTarget[];
}

function groupByMachine(targets: readonly StartProjectTarget[]): MachineBucket[] {
  const map = new Map<string, MachineBucket>();
  for (const item of targets) {
    const existing = map.get(item.machineKey);
    if (existing) {
      existing.items.push(item);
    } else {
      map.set(item.machineKey, {
        key: item.machineKey,
        label: item.local ? `本机 · ${item.machineLabel}` : item.machineLabel,
        online: item.online,
        local: item.local,
        items: [item],
      });
    }
  }
  return [...map.values()].sort(
    (a, b) =>
      Number(b.online) - Number(a.online)
      || Number(b.local) - Number(a.local)
      || a.label.localeCompare(b.label),
  );
}

/**
 * 「电脑·项目」 picker for the start page:
 * - Recent projects first (when not searching)
 * - Machine groups (`本机 · my-mac`, `build-box`, `my-pc · WSL`, …)
 * - Instant filter by project name, computer, or directory path
 * - Footer button 「添加文件夹…」 to open the folder browser / AddProjectSheet
 *
 * Renders as an anchored Popover on desktop and a Sheet on Fold/phone.
 */
export function ProjectPicker({
  targets,
  selected,
  recentKeys,
  open,
  onOpenChange,
  onSelect,
  onAddFolder,
  canBrowseLocal = false,
  variant = "pill",
  presentation = "popover",
  side = "bottom",
}: {
  targets: readonly StartProjectTarget[];
  selected?: StartProjectTarget;
  recentKeys: readonly string[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSelect: (target: StartProjectTarget) => void;
  onAddFolder?: () => void;
  /** Desktop local machine only: shows a light 「浏览…」 button next to 「添加文件夹…」. */
  canBrowseLocal?: boolean;
  /** "pill": desktop pill bar; "row": stacked Layout H picker row. */
  variant?: "pill" | "row";
  presentation?: "popover" | "sheet";
  side?: "top" | "bottom";
}) {
  const [query, setQuery] = useState("");
  const [browseNote, setBrowseNote] = useState(false);
  const q = query.trim().toLowerCase();

  const recentTargets = useMemo(() => {
    if (q) return [];
    const byKey = new Map(targets.map((t) => [t.key, t]));
    const ordered: StartProjectTarget[] = [];
    const seen = new Set<string>();
    for (const key of recentKeys) {
      const hit = byKey.get(key) ?? targets.find((t) => t.projectId === key);
      if (hit && !seen.has(hit.key)) {
        seen.add(hit.key);
        ordered.push(hit);
      }
    }
    for (const item of targets) {
      if (ordered.length >= 3) break;
      if (!seen.has(item.key)) {
        seen.add(item.key);
        ordered.push(item);
      }
    }
    return ordered.slice(0, 3);
  }, [q, recentKeys, targets]);

  const filtered = useMemo(() => {
    if (!q) return targets;
    return targets.filter((item) =>
      `${item.projectName} ${item.machineLabel} ${item.dir} ${item.branch}`.toLowerCase().includes(q),
    );
  }, [q, targets]);

  const groups = useMemo(() => groupByMachine(filtered), [filtered]);

  const choose = (item: StartProjectTarget) => {
    onSelect(item);
    setQuery("");
    setBrowseNote(false);
    onOpenChange(false);
  };

  const handleOpenChange = (next: boolean) => {
    if (!next) setBrowseNote(false);
    onOpenChange(next);
  };

  const renderRow = (item: StartProjectTarget, keyPrefix: string, showMachine: boolean) => {
    const active = selected?.key === item.key;
    const shortPath = formatHomePath(item.dir, "/home/me");
    return (
      <li key={`${keyPrefix}:${item.key}`}>
        <button
          type="button"
          data-start-project-option={item.key}
          aria-pressed={active || undefined}
          onClick={() => choose(item)}
          className={cn(
            "flex min-h-ctl-row w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left outline-none select-none transition-colors duration-fast",
            active ? "bg-selected text-text" : "text-text hover:bg-hover active:bg-selected",
            "focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
          )}
        >
          <ProjectAvatar project={item.projectName} projectId={item.projectId} repoAvatar={item.repoAvatar} size="xs" />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className={cn("min-w-0 truncate text-sm text-text", active && "font-medium")}>{item.projectName}</span>
              {item.isGit ? (
                <Badge tone="neutral">{item.branch}</Badge>
              ) : (
                <span className="shrink-0 text-2xs text-tertiary">非 git</span>
              )}
            </span>
            <span className="flex min-w-0 items-center gap-1.5 text-xs text-secondary">
              {showMachine ? <span className="shrink-0">{item.machineLabel}</span> : null}
              {showMachine ? <span aria-hidden className="shrink-0 text-tertiary">·</span> : null}
              <span className="min-w-0 truncate font-mono text-tertiary">{shortPath}</span>
            </span>
          </span>
          {active ? <DoneIcon aria-hidden className="size-4 shrink-0 text-ink" /> : null}
        </button>
      </li>
    );
  };

  const pickerBody = (
    <div className={cn("flex flex-col gap-2", presentation === "sheet" ? "min-h-0 flex-1" : "w-72")}>
      <Input
        size="sm"
        variant="filled"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        leading={<SearchIcon aria-hidden />}
        placeholder="搜索项目、电脑或路径"
        aria-label="搜索项目、电脑或路径"
      />
      <ScrollArea
        aria-label="项目列表"
        className={presentation === "sheet" ? "min-h-0 flex-1" : "max-h-72"}
        edgeFade
        fadeFrom="surface"
      >
        <div className="flex flex-col gap-3 py-1">
          {recentTargets.length > 0 ? (
            <section aria-label="最近" className="flex flex-col gap-0.5">
              <h3 className="px-2 text-xs font-medium text-tertiary">最近</h3>
              <ul className="flex flex-col gap-0.5">
                {recentTargets.map((item) => renderRow(item, "recent", true))}
              </ul>
            </section>
          ) : null}

          {groups.length > 0 ? (
            groups.map((group) => (
              <section key={group.key} aria-label={group.label} className={cn("flex flex-col gap-0.5", !group.online && "opacity-60")}>
                <h3 className="flex items-center gap-1.5 px-2 text-xs font-medium text-secondary">
                  <ComputerIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                  <span className="min-w-0 truncate">{group.label}</span>
                  {!group.online ? <span className="shrink-0 text-tertiary">离线</span> : null}
                </h3>
                <ul className="flex flex-col gap-0.5">
                  {group.items.map((item) => renderRow(item, `m:${group.key}`, false))}
                </ul>
              </section>
            ))
          ) : (
            <p className="px-2 py-4 text-center text-sm text-secondary">没有匹配的项目</p>
          )}
        </div>
      </ScrollArea>
      {onAddFolder || canBrowseLocal ? (
        <div className="flex flex-col gap-1 border-t border-border pt-2">
          <div className="flex items-center justify-between gap-2">
            {onAddFolder ? (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => {
                  handleOpenChange(false);
                  onAddFolder();
                }}
              >
                <AddIcon aria-hidden className="size-4" />
                添加文件夹…
              </Button>
            ) : <span />}
            {canBrowseLocal ? (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                data-start-browse-folder=""
                onClick={() => {
                  // Desktop app calls window.bonfireDesktop.pickFolder(); Phase 1 mockup keeps it a safe no-op with a quiet dev note.
                  setBrowseNote(true);
                }}
              >
                <ProjectIcon aria-hidden className="size-4" />
                浏览…
              </Button>
            ) : null}
          </div>
          {browseNote ? (
            <p className="px-2 text-xs text-tertiary">桌面端会打开系统文件夹选择器（原型占位）</p>
          ) : null}
        </div>
      ) : null}
    </div>
  );

  const labelText = selected ? `${selected.machineLabel} · ${selected.projectName}` : "选择电脑和项目";

  const triggerButton =
    variant === "pill" ? (
      <button
        type="button"
        data-start-project-trigger=""
        aria-label={`选择电脑和项目，现在是 ${labelText}`}
        className={cn(
          "relative inline-flex h-ctl-sm max-w-60 shrink-0 cursor-pointer items-center gap-1.5 rounded-full bg-control px-2 text-sm text-text whitespace-nowrap outline-none select-none transition-colors duration-fast ease-out press hover:bg-control-hover data-[popup-open]:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-1 focus-visible:ring-offset-bg",
          open && "bg-selected",
        )}
      >
        {selected ? (
          <ProjectAvatar project={selected.projectName} projectId={selected.projectId} repoAvatar={selected.repoAvatar} size="xs" />
        ) : (
          <ProjectIcon aria-hidden className="size-3.5 shrink-0 text-secondary" />
        )}
        <span className="min-w-0 truncate font-medium">{labelText}</span>
        <ExpandIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
      </button>
    ) : (
      <button
        type="button"
        data-start-project-trigger=""
        aria-label={`选择电脑和项目，现在是 ${labelText}`}
        onClick={presentation === "sheet" ? () => onOpenChange(true) : undefined}
        className="flex min-h-ctl-row w-full cursor-pointer items-center gap-3 px-3 py-2 text-left outline-none select-none transition-colors duration-fast hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
      >
        {selected ? (
          <ProjectAvatar project={selected.projectName} projectId={selected.projectId} repoAvatar={selected.repoAvatar} size="sm" />
        ) : (
          <span aria-hidden className="flex size-6 shrink-0 items-center justify-center rounded-md bg-control text-secondary">
            <ProjectIcon className="size-4" />
          </span>
        )}
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm font-medium text-text">{selected ? selected.projectName : "选择项目"}</span>
          <span className="truncate text-xs text-secondary">{selected ? selected.machineLabel : "电脑与目录"}</span>
        </span>
        <ExpandIcon aria-hidden className="size-4 shrink-0 text-tertiary" />
      </button>
    );

  if (presentation === "sheet") {
    return (
      <>
        {triggerButton}
        <Sheet
          open={open}
          onOpenChange={handleOpenChange}
          title="电脑与项目"
          layout="fill"
          initialFocus={(_, panel) => panel}
        >
          {open ? pickerBody : null}
        </Sheet>
      </>
    );
  }

  return (
    <Popover
      open={open}
      onOpenChange={handleOpenChange}
      side={side}
      align="start"
      tooltip={selected && variant === "pill" ? `${selected.machineLabel} · ${selected.projectName}（${formatHomePath(selected.dir, "/home/me")}）` : undefined}
      ariaLabel="选择电脑和项目"
      trigger={triggerButton}
    >
      {pickerBody}
    </Popover>
  );
}

/** Standalone helper for displaying a compact tooltip around a long label. */
export function StartProjectTooltip({ label, children }: { label: string; children: React.ReactElement }) {
  return <Tooltip label={label}>{children}</Tooltip>;
}
