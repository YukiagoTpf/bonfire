import { useState } from "react";

import { resolveFireKeeperAvatar } from "@/model/avatarImage";
import { useFireKeeperAvatar, useMediaUrl } from "@/model/hub";
import type { FireKeeperAvatarView } from "@/model/types";

import { cn } from "./cn";

export type FireKeeperAvatarSize = "xs" | "sm" | "capsule" | "md" | "lg" | "xl";

const TILE: Record<FireKeeperAvatarSize, string> = {
  xs: "size-5",
  sm: "size-6",
  capsule: "size-7",
  md: "size-9",
  lg: "size-12",
  xl: "size-20",
};

const GLYPH: Record<FireKeeperAvatarSize, string> = {
  xs: "h-3.5 w-2.5",
  sm: "h-4 w-3",
  capsule: "h-4.5 w-3.5",
  md: "h-6 w-4",
  lg: "h-7 w-5",
  xl: "h-12 w-8",
};

/**
 * The Fire Keeper's round avatar (docs/layout.md 12.3): renders the synced
 * `fire_keeper` persona image when set on the hub, otherwise falls back to the
 * app icon (`bonfire-mark`) on a round ember badge. Always clipped to a circle.
 */
export function FireKeeperAvatar({
  size = "sm",
  avatar,
  halo = false,
  className,
}: {
  size?: FireKeeperAvatarSize;
  /** Override for standalone showcases/tests; defaults to the live hub's synced avatar. */
  avatar?: FireKeeperAvatarView | null;
  /** Soft warm glow behind the hero avatar (xl size only). */
  halo?: boolean;
  className?: string;
}) {
  const synced = useFireKeeperAvatar();
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const resolved = resolveFireKeeperAvatar(avatar === undefined ? synced : (avatar ?? undefined));
  const rawCustomUrl = resolved.kind === "custom" ? resolved.url : undefined;
  const media = useMediaUrl(rawCustomUrl);
  const customUrl = media.url && !media.failed && failedUrl !== media.url ? media.url : null;

  return (
    <span
      aria-hidden
      data-fire-keeper-avatar={customUrl ? "custom" : "default"}
      className={cn(
        "relative isolate inline-flex shrink-0 items-center justify-center rounded-full",
        TILE[size],
        customUrl
          ? "bg-surface-sunken"
          : size === "lg" || size === "xl"
            ? "bg-ember/12 text-ember"
            : "border border-border bg-surface text-ember",
        className,
      )}
    >
      {halo && size === "xl" ? <span className="ember-halo pointer-events-none absolute -inset-12 -z-10" /> : null}
      {customUrl ? (
        <img
          src={customUrl}
          alt=""
          draggable={false}
          onError={() => setFailedUrl(customUrl)}
          className="size-full rounded-full object-cover"
        />
      ) : (
        <span className={cn("bonfire-mark inline-block", GLYPH[size])} />
      )}
    </span>
  );
}
