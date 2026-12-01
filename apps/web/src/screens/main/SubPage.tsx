import type { ReactNode } from "react";

import { BackButton } from "@/ui/BackButton";
import { cn } from "@/ui/cn";
import { BackIcon, type Icon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";

import "./layoutH/safeArea.css";
import { useScreenScroll } from "./layoutH/useScreenScroll";
import { useScrollEdgeKey } from "./layoutH/useScrollEdge";

/** Small icon badge for sidebar and management list rows. */
export function Glyph({ icon: IconGlyph }: { icon: Icon }) {
  return (
    <span aria-hidden className="flex size-7 items-center justify-center rounded-md bg-surface-sunken text-secondary">
      <IconGlyph className="size-4" />
    </span>
  );
}

/** A pushed page: back, its title, its content scrolling. */
export function SubPage({
  title,
  onBack,
  backLabel,
  scrollKey,
  short,
  children,
}: {
  title: string;
  onBack: () => void;
  backLabel?: string;
  scrollKey?: string;
  short: boolean;
  children: ReactNode;
}) {
  const { edge, onScrollCapture } = useScrollEdgeKey(scrollKey ?? title);
  const { scroller, onScroll } = useScreenScroll(scrollKey ?? `sub:${title}`);
  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header
        data-safe-top=""
        className={cn(
          "shrink-0 border-b bg-bg transition-colors duration-fast ease-out",
          edge ? "border-border" : "border-transparent",
        )}
      >
        <div className={cn("flex items-center gap-2 px-2", short ? "min-h-11 py-1" : "min-h-12 py-1")}>
          {backLabel ? (
            <BackButton label={backLabel} ariaLabel={`返回 ${backLabel}`} onClick={onBack} maxWidth="sm" />
          ) : (
            <IconButton icon={BackIcon} label="返回" insetFocus onClick={onBack} />
          )}
          <h1 className="min-w-0 flex-1 truncate text-lg font-medium text-text">{title}</h1>
        </div>
      </header>
      <div
        ref={scroller}
        onScroll={onScroll}
        onScrollCapture={onScrollCapture}
        data-safe-bottom=""
        className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-6"
      >
        <div className="mx-auto w-full max-w-chat">{children}</div>
      </div>
    </div>
  );
}
