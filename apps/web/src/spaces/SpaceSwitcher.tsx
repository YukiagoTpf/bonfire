import { createContext, use, type ReactNode, type RefObject } from "react";

import { cn } from "@/ui/cn";
import { IconButton } from "@/ui/IconButton";
import { AddIcon, SpaceRelayIcon } from "@/ui/icons";
import { Tooltip } from "@/ui/Tooltip";

import { useSpaceManager, useSpaces } from "./context";
import { SpaceBadge } from "./SpaceBadge";
import type { SpaceSummary } from "./types";

export type SpaceSwitcherEntry = Pick<SpaceSummary, "id" | "name" | "icon" | "color" | "hasWaiting">;
interface SwitcherInput {
  snapshot?: { visible: readonly SpaceSwitcherEntry[]; active: SpaceSwitcherEntry };
  onSelect?: (spaceId: string) => void;
  relayedBy?: string;
  disabled?: boolean;
}

export const SpaceSwitcherInToolbar = createContext(false);

/**
 * Space switcher (docs/spaces.md §3.1, docs/layout.md §12):
 * - Hidden in sidebar/drawer when only one space is visible (or when mounted in desktop toolbar).
 * - Desktop toolbar variant shows space pills (`h-ctl-sm rounded-md px-2 text-sm`, active `bg-selected`)
 *   and always keeps the `+` add action.
 * - Rail/drawer variants show the active space on the left and compact switch buttons on the right.
 */
export function SpaceSwitcher({
  variant = "rail",
  snapshot: overrideSnapshot,
  onSelect: overrideSelect,
  relayedBy: overrideRelay,
  disabled: overrideDisabled,
  className,
  fallback = null,
  onAdd,
  addRef,
}: SwitcherInput & {
  variant?: "drawer" | "rail" | "toolbar";
  className?: string;
  fallback?: ReactNode;
  onAdd?: () => void;
  addRef?: RefObject<HTMLButtonElement | null>;
}) {
  const ctxSnapshot = useSpaces();
  const manager = useSpaceManager();
  const inToolbar = use(SpaceSwitcherInToolbar);
  const snapshot = overrideSnapshot ?? ctxSnapshot;
  const select = overrideSelect ?? manager?.selectSpace;
  const disabled = overrideDisabled;
  const toolbar = variant === "toolbar";

  if ((inToolbar && !toolbar) || !snapshot || (!onAdd && snapshot.visible.length <= 1)) return fallback;

  const { active, visible } = snapshot;

  if (toolbar) {
    return (
      <section
        aria-label="空间切换"
        data-space-switcher=""
        data-active-space={active.id}
        className={cn("flex min-w-0 max-w-full items-center gap-1", className)}
      >
        <div className="flex min-w-0 items-center gap-1 overflow-x-auto">
          {visible.map((space) => {
            const isActive = space.id === active.id;
            const label = isActive
              ? `${space.name}（当前空间）`
              : space.hasWaiting
                ? `切换到空间 ${space.name}，有待回答`
                : `切换到空间 ${space.name}`;
            return (
              <button
                key={space.id}
                type="button"
                data-space-switch={isActive ? undefined : space.id}
                aria-current={isActive ? "true" : undefined}
                aria-label={label}
                disabled={disabled}
                onClick={() => {
                  if (!isActive) select?.(space.id);
                }}
                className={cn(
                  "inline-flex h-ctl-sm max-w-44 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-sm whitespace-nowrap outline-none select-none press focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus disabled:cursor-not-allowed disabled:opacity-50",
                  isActive ? "bg-selected font-medium text-text" : "text-secondary hover:bg-hover hover:text-text active:bg-selected",
                )}
              >
                <SpaceBadge icon={space.icon} color={space.color} size="xs" muted={!isActive} />
                <span className="min-w-0 truncate">{space.name}</span>
                {isActive && overrideRelay ? (
                  <span className="shrink-0 text-secondary">
                    <SpaceRelayIcon aria-hidden className="size-3.5" />
                    <span className="sr-only">经{overrideRelay}中转</span>
                  </span>
                ) : null}
                {!isActive && space.hasWaiting ? (
                  <span aria-hidden data-space-dot={space.id} className="size-2 shrink-0 rounded-full bg-waiting" />
                ) : null}
              </button>
            );
          })}
        </div>
        {onAdd && <IconButton ref={addRef} icon={AddIcon} label="添加 Firelink…" size="sm" variant="ghost" onClick={onAdd} aria-haspopup="dialog" />}
      </section>
    );
  }

  const others = visible.filter((s) => s.id !== active.id);
  const isDrawer = variant === "drawer";

  return (
    <section
      aria-label="空间切换"
      data-space-switcher=""
      data-active-space={active.id}
      className={cn(
        "flex shrink-0 items-center gap-2 border-b border-border",
        isDrawer ? "min-h-14 px-4 py-2" : "min-h-11 px-3 py-1.5",
        className,
      )}
    >
      <div className="flex min-w-0 flex-1 items-center gap-2">
        <SpaceBadge icon={active.icon} color={active.color} size={isDrawer ? "sm" : "xs"} />
        <span className={cn("min-w-0 truncate font-medium text-text", isDrawer ? "text-base" : "text-sm")}>
          {active.name}
        </span>
        {overrideRelay ? (
          <span className="shrink-0 text-secondary">
            <SpaceRelayIcon aria-hidden className="size-3.5" />
            <span className="sr-only">经{overrideRelay}中转</span>
          </span>
        ) : null}
      </div>
      <div className="flex max-w-1/2 shrink-0 flex-wrap items-center justify-end gap-1">
        {others.map((space) => {
          const label = space.hasWaiting ? `切换到空间 ${space.name}，有待回答` : `切换到空间 ${space.name}`;
          return (
            <Tooltip key={space.id} label={space.hasWaiting ? `${space.name} · 有待回答` : space.name}>
              <button
                type="button"
                data-space-switch={space.id}
                aria-label={label}
                disabled={disabled}
                onClick={() => select?.(space.id)}
                className={cn(
                  "relative inline-flex shrink-0 cursor-pointer items-center justify-center rounded-md outline-none select-none press hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus",
                  isDrawer ? "size-ctl-md" : "size-ctl-sm",
                )}
              >
                <SpaceBadge icon={space.icon} color={space.color} size="xs" muted />
                {space.hasWaiting ? (
                  <span
                    aria-hidden
                    data-space-dot={space.id}
                    className={cn(
                      "absolute top-0.5 right-0.5 size-2 rounded-full bg-waiting ring-2",
                      isDrawer ? "ring-surface" : "ring-surface-sunken",
                    )}
                  />
                ) : null}
              </button>
            </Tooltip>
          );
        })}
      </div>
      {onAdd && <IconButton ref={addRef} icon={AddIcon} label="添加 Firelink…" size="sm" variant="ghost" onClick={onAdd} aria-haspopup="dialog" />}
    </section>
  );
}
