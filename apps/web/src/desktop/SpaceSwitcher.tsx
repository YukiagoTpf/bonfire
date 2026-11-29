import { projectColorIndex } from "@/model/projectColor";
import { BonfireMark } from "@/ui/BonfireMark";
import { SpaceRelayIcon } from "@/ui/icons";
import { Tooltip } from "@/ui/Tooltip";

import type { DesktopState } from "./bridge";

const badgeColors = [
  "bg-project-0/20", "bg-project-1/20", "bg-project-2/20", "bg-project-3/20", "bg-project-4/20",
  "bg-project-5/20", "bg-project-6/20", "bg-project-7/20", "bg-project-8/20", "bg-project-9/20",
];

function Badge({ id }: { id: string }) {
  return <span aria-hidden className={`grid size-6 shrink-0 place-items-center rounded-md ${badgeColors[projectColorIndex(id)]}`}>
    <BonfireMark size="sm" />
  </span>;
}

export function SpaceSwitcher({ state, switching, onSelect }: {
  state: DesktopState;
  switching: boolean;
  onSelect: (id: string) => void;
}) {
  const { current, spaces, relay, attention } = state;
  if (!current || spaces.length < 2) return null;
  const relayLabel = relay ? `经${relay}中转` : undefined;
  return (
    <section aria-label="空间切换" data-space-switcher=""
      className="flex min-h-11 shrink-0 items-center gap-2 border-b border-border px-2 py-1.5">
      <div className="flex min-w-0 flex-1 items-center gap-1.5">
        <Badge id={current.id} />
        <span className="min-w-0 truncate text-sm font-medium">{current.label}</span>
        {relayLabel && <span className="shrink-0 text-secondary">
          <SpaceRelayIcon aria-hidden className="size-3.5" />
          <span className="sr-only">{relayLabel}</span>
        </span>}
      </div>
      <div className="flex max-w-1/2 shrink-0 flex-wrap justify-end gap-0.5">
        {spaces.filter((space) => space.id !== current.id).map((space) => {
          const waiting = attention.includes(space.id);
          const hint = waiting ? `${space.label}，有待回答` : space.label;
          return (
            <Tooltip key={space.id} label={hint}>
              <button type="button" aria-label={`切换到空间 ${hint}`} disabled={switching} onClick={() => onSelect(space.id)}
                data-space-switch={space.id}
                className="relative grid size-8 shrink-0 cursor-pointer place-items-center rounded-md hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus disabled:cursor-default">
                <Badge id={space.id} />
                {waiting && <span aria-hidden data-space-dot={space.id}
                  className="absolute top-0.5 right-0.5 size-2 rounded-full bg-waiting ring-2 ring-surface" />}
              </button>
            </Tooltip>
          );
        })}
      </div>
    </section>
  );
}
