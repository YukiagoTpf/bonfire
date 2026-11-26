import { cva } from "class-variance-authority";

import { projectColorIndex } from "@/model/projectColor";

import { cn } from "./cn";
import { ProjectIcon, SuperAgentIcon } from "./icons";

// Static class lists, so Tailwind sees every one (docs/layout.md section 5).
const SOLID = [
  "bg-project-0",
  "bg-project-1",
  "bg-project-2",
  "bg-project-3",
  "bg-project-4",
  "bg-project-5",
  "bg-project-6",
  "bg-project-7",
  "bg-project-8",
  "bg-project-9",
] as const;
const TINT = [
  "bg-project-0/15",
  "bg-project-1/15",
  "bg-project-2/15",
  "bg-project-3/15",
  "bg-project-4/15",
  "bg-project-5/15",
  "bg-project-6/15",
  "bg-project-7/15",
  "bg-project-8/15",
  "bg-project-9/15",
] as const;

const tile = cva("relative inline-flex shrink-0 items-center justify-center rounded-lg", {
  variants: {
    size: {
      xs: "size-5 rounded-md text-xs [&_svg]:size-3",
      sm: "size-6 text-sm [&_svg]:size-3.5",
      md: "size-9 text-lg [&_svg]:size-4.5",
      lg: "size-11 text-2xl [&_svg]:size-5",
    },
  },
  defaultVariants: { size: "md" },
});

export type AvatarSize = "xs" | "sm" | "md" | "lg";
export type AgentKind = "claude" | "codex" | "pi" | "grok" | "agy" | (string & {});

/** A project: its colour and a white folder (no initials, docs/layout.md section 5). */
export function ProjectAvatar({ project, size }: { project: string; size?: AvatarSize }) {
  return (
    <span aria-hidden className={cn(tile({ size }), SOLID[projectColorIndex(project)], "text-on-project")}>
      <ProjectIcon fill="currentColor" strokeWidth={1.5} />
    </span>
  );
}

/** Claude's mark, drawn: the ✳ character falls back to an emoji (ui-guidelines 1.10). */
function ClaudeMark() {
  return (
    <svg viewBox="0 0 16 16" className="size-2.5" aria-hidden>
      <g stroke="currentColor" strokeWidth="2.2" strokeLinecap="round">
        <line x1="8" y1="2" x2="8" y2="14" />
        <line x1="2" y1="8" x2="14" y2="8" />
        <line x1="3.8" y1="3.8" x2="12.2" y2="12.2" />
        <line x1="12.2" y1="3.8" x2="3.8" y2="12.2" />
      </g>
    </svg>
  );
}

const AGENT_TEXT: Record<string, string> = { codex: ">_", pi: "π", grok: "x", agy: "ag" };

export function AgentMark({ agent }: { agent: AgentKind }) {
  if (agent === "claude") return <ClaudeMark />;
  return <span className="font-mono text-[9px] leading-none">{AGENT_TEXT[agent] ?? agent.slice(0, 2)}</span>;
}

/**
 * A session: its task emoji on the project's light colour, the agent's
 * mark in the corner; before the emoji is chosen, the project's tile
 * (docs/layout.md section 5, task mode). The state is not drawn here.
 */
export function SessionAvatar({
  project,
  agent,
  emoji,
  size,
  badge = true,
}: {
  project: string;
  agent: AgentKind;
  emoji?: string;
  size?: AvatarSize;
  /** The agent's mark in the corner; off for the small Leader faces on a Keeper row (layout 11.6). */
  badge?: boolean;
}) {
  const color = projectColorIndex(project);
  return (
    <span aria-hidden className="relative inline-flex shrink-0">
      {emoji ? (
        <span className={cn(tile({ size }), TINT[color])}>{emoji}</span>
      ) : (
        <span className={cn(tile({ size }), SOLID[color], "text-on-project")}>
          <ProjectIcon fill="currentColor" strokeWidth={1.5} />
        </span>
      )}
      {badge ? (
        <span className="absolute -right-1 -bottom-1 flex size-4 items-center justify-center rounded-full border border-border bg-surface text-secondary">
          <AgentMark agent={agent} />
        </span>
      ) : null}
    </span>
  );
}

/** The SuperAgent: not a project's, so no project colour; a neutral tile. */
export function SuperAgentAvatar({ size }: { size?: AvatarSize }) {
  return (
    <span aria-hidden className={cn(tile({ size }), "border border-border bg-surface-sunken text-text")}>
      <SuperAgentIcon />
    </span>
  );
}
