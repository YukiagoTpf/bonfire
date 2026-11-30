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
 * Sidebar-top space switcher (docs/spaces.md §3.1, docs/layout.md §12):
 * - Hidden when only one space is visible.
 * - Left: active space's icon and name.
 * - Right: small icon buttons for other visible spaces, with a red dot
 *   only when something waits on the user there (never showing content).
 *
 * The desktop toolbar also owns the add action, even with one space.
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
  const others = visible.filter((s) => s.id !== active.id);
  const isDrawer = variant === "drawer";

  return (
    <section
      aria-label="空间切换"
      data-space-switcher=""
      data-active-space={active.id}
      className={cn(
        "flex items-center gap-2",
        toolbar ? "min-w-0 max-w-full" : "shrink-0 border-b border-border",
        !toolbar && (isDrawer ? "min-h-14 px-4 py-2" : "min-h-11 px-2 py-1.5"),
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
      <div className={cn("flex max-w-1/2 items-center gap-1", toolbar ? "min-w-0 overflow-x-auto" : "shrink-0 flex-wrap justify-end")}>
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
                  "relative inline-flex shrink-0 cursor-pointer items-center justify-center rounded-lg transition-colors duration-fast outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus",
                  isDrawer ? "size-8" : "size-7",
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
      {onAdd && <IconButton ref={addRef} icon={AddIcon} label="添加 Firelink…" size="sm" onClick={onAdd} aria-haspopup="dialog" />}
    </section>
  );
}
