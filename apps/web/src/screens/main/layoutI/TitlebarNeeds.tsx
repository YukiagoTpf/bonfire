import { useState } from "react";

import { StatusMark } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { ForwardIcon } from "@/ui/icons";
import { Popover } from "@/ui/Popover";

import type { DesktopNeedItem } from "./taskModel";

/**
 * Titlebar 「待处理 N」 button and popover list (layout.md 13.3).
 * Hidden when there are no pending items; clicking a row jumps straight
 * to the corresponding task or Worker conversation.
 */
export function TitlebarNeeds({
  needs,
  onSelect,
}: {
  needs: readonly DesktopNeedItem[];
  onSelect: (item: DesktopNeedItem) => void;
}) {
  const [open, setOpen] = useState(false);

  if (needs.length === 0) return null;

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="bottom"
      align="end"
      ariaLabel={`待处理 ${needs.length}`}
      className="w-80"
      trigger={
        <Button
          size="sm"
          variant="outline"
          data-titlebar-needs=""
          aria-label={`待处理 ${needs.length}`}
        >
          <StatusMark state="needs" slot={false} />
          <span>待处理</span>
          <span className="text-secondary tabular-nums">{needs.length}</span>
        </Button>
      }
    >
      <ul data-titlebar-needs-list="" className="-m-3 flex flex-col gap-0.5">
        {needs.map((item) => (
          <li key={item.key}>
            <button
              type="button"
              data-need-row={item.key}
              onClick={() => {
                setOpen(false);
                onSelect(item);
              }}
              className="flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left outline-none transition-colors duration-instant hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
            >
              <StatusMark state="needs" leading />
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-2">
                  <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">{item.title}</span>
                  <span className="shrink-0 text-xs text-secondary">{item.label}</span>
                </span>
                {item.taskTitle && item.taskTitle !== item.title ? (
                  <span className="block truncate text-xs text-secondary">{item.taskTitle}</span>
                ) : null}
              </span>
              <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
            </button>
          </li>
        ))}
      </ul>
    </Popover>
  );
}
