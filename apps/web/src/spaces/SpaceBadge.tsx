import { cva } from "class-variance-authority";

import { cn } from "@/ui/cn";
import { ComputerIcon, ProjectIcon, SpaceHomeIcon, SpaceWorkIcon, TeamIcon, WebIcon, type Icon } from "@/ui/icons";

import type { SpaceColor, SpaceIcon } from "./types";

const ICON_MAP: Record<SpaceIcon, Icon> = {
  home: SpaceHomeIcon,
  work: SpaceWorkIcon,
  laptop: ComputerIcon,
  globe: WebIcon,
  team: TeamIcon,
  folder: ProjectIcon,
};

// Uses existing contrast-verified semantic tokens (src/styles/tokens.css); never state/ember colours (ui-guidelines 4.1).
const COLOR_CLASS: Record<SpaceColor, string> = {
  slate: "bg-ink text-on-ink",
  blue: "bg-project-0 text-on-project",
  teal: "bg-project-1 text-on-project",
  indigo: "bg-project-3 text-on-project",
  violet: "bg-project-4 text-on-project",
  magenta: "bg-project-6 text-on-project",
};

const tile = cva("inline-flex shrink-0 items-center justify-center", {
  variants: {
    size: {
      xs: "size-5 rounded-md [&_svg]:size-3",
      sm: "size-6 rounded-md [&_svg]:size-3.5",
      md: "size-8 rounded-lg [&_svg]:size-4",
    },
  },
  defaultVariants: { size: "sm" },
});

export function spaceColorClass(color: SpaceColor): string {
  return COLOR_CLASS[color];
}

export function SpaceGlyph({ icon, className }: { icon: SpaceIcon; className?: string }) {
  const IconComp = ICON_MAP[icon];
  return <IconComp aria-hidden className={className} />;
}

/** Coloured icon badge representing a space (reusable in web and desktop apps). */
export function SpaceBadge({
  icon,
  color,
  size = "sm",
  muted = false,
  className,
}: {
  icon: SpaceIcon;
  color: SpaceColor;
  size?: "xs" | "sm" | "md";
  muted?: boolean;
  className?: string;
}) {
  return (
    // oxlint-disable-next-line bonfire/no-opacity-text -- This badge contains only an icon.
    <span aria-hidden className={cn(tile({ size }), COLOR_CLASS[color], muted && "opacity-75", className)}>
      <SpaceGlyph icon={icon} />
    </span>
  );
}
