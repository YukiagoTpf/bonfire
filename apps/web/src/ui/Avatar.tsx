import { cva } from "class-variance-authority";
import { useId, useState } from "react";

import { useMediaUrl, usePersonaUrl, useProjectRepoAvatar } from "@/model/hub";
import { modelFamily, safePersonaUrl, safeRepoAvatarUrl, type PersonaFamily } from "@/model/personas";
import { projectColorIndex } from "@/model/projectColor";

import { AGENT_LOGO_ID, agentLogos } from "./agentLogos.gen";
import { cn } from "./cn";
import { ProjectIcon, SoloIcon, SuperAgentIcon } from "./icons";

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

const FAMILY_BORDER: Record<PersonaFamily, string> = {
  claude: "border-family-claude",
  gpt: "border-family-gpt",
  deepseek: "border-family-deepseek",
  gemini: "border-family-gemini",
  kimi: "border-family-kimi",
  qwen: "border-family-qwen",
  glm: "border-family-glm",
  grok: "border-family-grok",
  mistral: "border-family-mistral",
  llama: "border-family-llama",
  minimax: "border-family-minimax",
  doubao: "border-family-doubao",
  other: "border-family-other",
};

const tile = cva("relative inline-flex shrink-0 items-center justify-center rounded-md", {
  variants: {
    size: {
      xs: "size-4.5 rounded-sm text-xs [&_svg]:size-3",
      sm: "size-6 text-sm [&_svg]:size-3.5",
      md: "size-8 text-base [&_svg]:size-4",
      lg: "size-11 text-2xl [&_svg]:size-5",
    },
  },
  defaultVariants: { size: "md" },
});

const BADGE_SIZE: Record<AvatarSize, string> = {
  xs: "-right-0.5 -bottom-0.5 size-3.5",
  sm: "-right-1 -bottom-1 size-4",
  md: "-right-1 -bottom-1 size-4",
  lg: "-right-1 -bottom-1 size-5",
};

export type AvatarSize = "xs" | "sm" | "md" | "lg";
export type AgentKind = "claude" | "codex" | "pi" | "grok" | "agy" | (string & {});

/**
 * A project: its repo avatar on a white backing with a thin border when the
 * hub has one, else its colour and a white folder (no initials, docs/layout.md section 5).
 */
export function ProjectAvatar({
  project,
  projectId,
  repoAvatar,
  size,
  round = false,
  leading = false,
}: {
  project: string;
  projectId?: string;
  /** Explicit repo avatar URL (or null to force folder fallback); undefined uses synced hub data. */
  repoAvatar?: string | null;
  size?: AvatarSize;
  /** Clip to a circle instead of the default rounded square. */
  round?: boolean;
  leading?: boolean;
}) {
  const syncedRepoAvatar = useProjectRepoAvatar(project, projectId);
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const rawUrl = safeRepoAvatarUrl(repoAvatar === undefined ? syncedRepoAvatar : (repoAvatar ?? undefined));
  const media = useMediaUrl(rawUrl);
  const imgUrl = media.url && !media.failed && failedUrl !== media.url ? media.url : undefined;

  if (imgUrl) {
    return (
      <span
        aria-hidden
        data-row-leading={leading ? "" : undefined}
        data-project-avatar="repo"
        className={cn(
          tile({ size }),
          round ? "rounded-full" : null,
          "overflow-hidden border border-border bg-avatar-backing",
        )}
      >
        <img
          src={imgUrl}
          alt=""
          draggable={false}
          onError={() => setFailedUrl(imgUrl)}
          className="size-full object-cover"
        />
      </span>
    );
  }

  return (
    <span
      aria-hidden
      data-row-leading={leading ? "" : undefined}
      data-project-avatar="folder"
      className={cn(tile({ size }), round ? "rounded-full" : null, SOLID[projectColorIndex(project)], "text-on-project")}
    >
      <ProjectIcon fill="currentColor" strokeWidth={1.5} />
    </span>
  );
}

/**
 * The agent's brand logo (design/agent-logos, docs/multiplatform.md 3.6): Claude and
 * Antigravity in their own colours, Codex, Pi and Grok in the text colour. The only colour
 * that is not a state (design-system 2.2). Unknown agents show their first two letters.
 */
export function AgentMark({
  agent,
  size = "sm",
}: {
  agent: AgentKind;
  /** `xs` (10 px) inside avatar corner badges and agent circles; `sm` (14 px) standalone on cards, tabs and pickers. */
  size?: "xs" | "sm";
}) {
  // Antigravity's logo has masks and filters; ids must be unique per rendered copy.
  const prefix = useId().replace(/[^\w-]/g, "") + "-";
  const logo = Object.hasOwn(agentLogos, agent) ? agentLogos[agent] : undefined;
  if (!logo) {
    return (
      <span data-agent-mark={agent} className="font-mono text-2xs leading-none text-secondary">
        {agent.slice(0, 2)}
      </span>
    );
  }
  return (
    <svg
      viewBox={logo.viewBox}
      fill="currentColor"
      data-agent-mark={agent}
      className={cn("shrink-0", size === "xs" ? "size-2.5" : "size-3.5 text-secondary")}
      aria-hidden
      // Static markup generated from the repo's own logo files, never from data.
      dangerouslySetInnerHTML={{ __html: logo.body.replaceAll(AGENT_LOGO_ID, prefix) }}
    />
  );
}

/**
 * A session: its task emoji on the project's light colour (or the project's
 * repo avatar / folder tile when no emoji is set), with the model family's
 * persona image (ringed in its family colour) or the agent's mark in the
 * corner (docs/layout.md section 5, task mode). State is never drawn here.
 */
export function SessionAvatar({
  project,
  projectId,
  agent,
  model = "",
  emoji,
  repoAvatar,
  persona,
  size,
  badge = true,
}: {
  project: string;
  projectId?: string;
  agent: AgentKind;
  /** Session model string used to pick the persona family (falls back to agent when empty). */
  model?: string;
  emoji?: string;
  /** Explicit repo avatar URL (or null); undefined uses synced hub data when emoji is absent. */
  repoAvatar?: string | null;
  /** Explicit persona image URL (or null to force AgentMark fallback); undefined uses synced hub data. */
  persona?: string | null;
  size?: AvatarSize;
  /** Corner badge (persona image or agent mark); off for the small Leader faces on a Keeper row (layout 11.6). */
  badge?: boolean;
}) {
  const color = projectColorIndex(project);
  const family = modelFamily(model, agent);
  const syncedPersona = usePersonaUrl(badge ? family : undefined);
  const [failedPersonaUrl, setFailedPersonaUrl] = useState<string | null>(null);
  const rawPersona = badge ? safePersonaUrl(persona === undefined ? syncedPersona : (persona ?? undefined)) : undefined;
  const personaMedia = useMediaUrl(rawPersona);
  const personaUrl =
    badge && personaMedia.url && !personaMedia.failed && failedPersonaUrl !== personaMedia.url
      ? personaMedia.url
      : undefined;
  const badgeSize = BADGE_SIZE[size ?? "md"];

  return (
    <span aria-hidden className="relative inline-flex shrink-0">
      {emoji ? (
        <span className={cn(tile({ size }), TINT[color])}>{emoji}</span>
      ) : (
        <ProjectAvatar project={project} projectId={projectId} repoAvatar={repoAvatar} size={size} />
      )}
      {badge ? (
        personaUrl ? (
          <span
            data-session-badge="persona"
            data-persona-family={family}
            className={cn(
              "absolute flex items-center justify-center overflow-hidden rounded-full border-[1.5px] bg-surface",
              badgeSize,
              FAMILY_BORDER[family],
            )}
          >
            <img
              src={personaUrl}
              alt=""
              draggable={false}
              onError={() => setFailedPersonaUrl(personaUrl)}
              className="size-full rounded-full object-cover"
            />
          </span>
        ) : (
          <span
            data-session-badge="mark"
            className={cn(
              "absolute flex items-center justify-center rounded-full border border-border bg-surface text-secondary",
              badgeSize,
            )}
          >
            <AgentMark agent={agent} size="xs" />
          </span>
        )
      ) : null}
    </span>
  );
}

/** The SuperAgent: not a project's, so no project colour; a neutral tile. */
/** The 「独行」 row under a computer (docs/layout.md 12.1): a neutral tile with a dashed circle, never the project folder (1.9). */
export function SoloAvatar({ size, leading = false }: { size?: AvatarSize; leading?: boolean }) {
  return (
    <span aria-hidden data-row-leading={leading ? "" : undefined} data-solo-avatar="" className={cn(tile({ size }), "border border-border bg-surface text-secondary")}>
      <SoloIcon strokeWidth={1.75} />
    </span>
  );
}

export function SuperAgentAvatar({ size }: { size?: AvatarSize }) {
  return (
    <span aria-hidden className={cn(tile({ size }), "border border-border bg-surface-sunken text-text")}>
      <SuperAgentIcon />
    </span>
  );
}
