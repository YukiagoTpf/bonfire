import type { ComponentProps, ReactNode, RefObject } from "react";

import { BonfireMark } from "@/ui/BonfireMark";
import { Button } from "@/ui/Button";
import { ComputerIcon } from "@/ui/icons";
import { Sheet } from "@/ui/Sheet";

import "./desktop.css";

export type DesktopPlatform = "mac" | "windows" | "other";

export function DesktopFrame({ platform, switcher, windowControls, update, localRef, onLocal, children }: {
  platform: DesktopPlatform;
  switcher?: ReactNode;
  windowControls?: ReactNode;
  /** The restart-to-update prompt, shown before 「本机」. */
  update?: ReactNode;
  localRef?: RefObject<HTMLButtonElement | null>;
  onLocal?: () => void;
  children: ReactNode;
}) {
  return (
    <div data-desktop-shell="" data-platform={platform} className="bg-tray">
      <header data-desktop-toolbar="" className="bg-tray text-text">
        {windowControls}
        <span className="flex shrink-0 items-center gap-2 text-sm font-medium text-text">
          <BonfireMark size="sm" /><span data-desktop-app-name="">Bonfire</span>
        </span>
        {switcher && <div data-desktop-switcher="" className="flex min-w-0 items-center pl-1">{switcher}</div>}
        <span className="flex-1" />
        {update}
        {onLocal && <Button ref={localRef} size="sm" variant="ghost" onClick={onLocal} aria-haspopup="dialog">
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
