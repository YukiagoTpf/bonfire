import type { MachineView } from "@/model/types";

import { cn } from "../cn";
import { ComputerIcon } from "../icons";
import { StatusMark } from "./StatusMark";

export interface MachineChipProps {
  /** Machine display name, e.g. `my-mac` or `build-box`. */
  name: string;
  /** Online status; offline chips step down to sunken muted styling (design-system 4.2). Default true. */
  online?: boolean;
  /** Count of running sessions on this machine, formatted as 「N 在跑」 when > 0. */
  running?: number;
  /** Custom trailing meta label; overrides the default 「离线」 / 「N 在跑」 / 「空闲」. */
  label?: string;
  /** Optional click handler; turns the chip into a tactile button. */
  onClick?: () => void;
  /** Optional accessible name override when interactive. */
  ariaLabel?: string;
}

/** Map a `MachineView` (and optional running count) to `MachineChipProps`. */
export function machineChipProps(
  machine: Pick<MachineView, "name" | "online">,
  running?: number,
): MachineChipProps {
  return {
    name: machine.name,
    online: machine.online,
    running,
  };
}

/**
 * Compact machine status chip (design-system 4.2, 7.4):
 * computer icon + online/offline mark + machine name + running/idle/offline meta.
 */
export function MachineChip({
  name,
  online = true,
  running = 0,
  label,
  onClick,
  ariaLabel,
}: MachineChipProps) {
  const meta = label !== undefined ? label : !online ? "离线" : running > 0 ? `${running} 个工作中` : "空闲";
  const shell = cn(
    "inline-flex min-h-ctl-sm max-w-full items-center gap-1.5 rounded-md border-hairline border-border px-2 text-xs whitespace-nowrap",
    online ? "bg-surface text-text shadow-xs" : "bg-surface-sunken text-secondary",
    onClick && "press cursor-pointer outline-none hover:bg-hover active:bg-selected focus-visible:ring-2 focus-visible:ring-focus/45",
  );

  const inner = (
    <>
      <ComputerIcon aria-hidden className={cn("size-3.5 shrink-0", online ? "text-secondary" : "text-tertiary")} />
      <StatusMark state={online ? "online" : "offline"} />
      <span className={cn("truncate font-medium", online ? "text-text" : "text-secondary")}>{name}</span>
      {meta ? (
        <span className={cn("shrink-0 tabular-nums", online ? "text-secondary" : "text-tertiary")}>{meta}</span>
      ) : null}
    </>
  );

  if (onClick) {
    return (
      <button
        type="button"
        data-machine-chip=""
        data-online={online ? "true" : "false"}
        aria-label={ariaLabel ?? `${name}，${meta}`}
        onClick={onClick}
        className={shell}
      >
        {inner}
      </button>
    );
  }

  return (
    <span data-machine-chip="" data-online={online ? "true" : "false"} className={shell}>
      {inner}
    </span>
  );
}
