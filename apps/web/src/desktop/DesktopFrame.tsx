import type { ComponentProps, ReactNode, RefObject } from "react";

import { BonfireMark } from "@/ui/BonfireMark";
import { Button } from "@/ui/Button";
import { ComputerIcon } from "@/ui/icons";
import { Sheet } from "@/ui/Sheet";

import "./desktop.css";

export type DesktopPlatform = "mac" | "windows" | "other";

export function DesktopFrame({ platform, switcher, windowControls, localRef, onLocal, children }: {
  platform: DesktopPlatform;
  switcher?: ReactNode;
  windowControls?: ReactNode;
  localRef?: RefObject<HTMLButtonElement | null>;
  onLocal?: () => void;
  children: ReactNode;
}) {
  return (
    <div data-desktop-shell="" data-platform={platform}>
      <header data-desktop-toolbar="" className="border-b border-border bg-surface">
        {windowControls}
        <span className="flex shrink-0 items-center gap-2 text-sm font-medium">
          <BonfireMark size="sm" /><span data-desktop-app-name="">Bonfire</span>
        </span>
        {switcher && <div data-desktop-switcher="" className="flex min-w-0 items-center border-l border-border pl-3">{switcher}</div>}
        <span className="flex-1" />
        {onLocal && <Button ref={localRef} variant="ghost" onClick={onLocal} aria-haspopup="dialog">
          <ComputerIcon aria-hidden />本机
        </Button>}
      </header>
      <div data-desktop-content="">{children}</div>
    </div>
  );
}

export function DesktopSheet(props: ComponentProps<typeof Sheet>) {
  return <Sheet {...props} closeLabel="关闭" belowTitleBar />;
}
