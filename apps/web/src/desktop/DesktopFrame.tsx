import { useCallback, useMemo, useState, type ComponentProps, type ReactNode, type RefObject } from "react";

import { MOD } from "@/screens/main/layoutI/keys";
import { StatusMark, type StatusMarkState } from "@/ui/agent";
import { BonfireMark } from "@/ui/BonfireMark";
import { Button } from "@/ui/Button";
import { ComputerIcon, SearchIcon } from "@/ui/icons";
import { Kbd } from "@/ui/Kbd";
import { Sheet } from "@/ui/Sheet";

import { DesktopToolbarContext, type DesktopToolbarBridge } from "./toolbarContext";
import "./desktop.css";

export type DesktopPlatform = "mac" | "windows" | "other";

export function DesktopFrame({ platform, switcher, windowControls, update, localRef, localStatus, onLocal, onSearch, children }: {
  platform: DesktopPlatform;
  switcher?: ReactNode;
  windowControls?: ReactNode;
  /** The restart-to-update prompt, shown only when ready before 「本机」 (design-system 7.4). */
  update?: ReactNode;
  localRef?: RefObject<HTMLButtonElement | null>;
  /** Optional local daemon status mark shown inside the 「本机」 status button. */
  localStatus?: StatusMarkState;
  onLocal?: () => void;
  /** Explicit search handler; falls back to the ⌘K palette registered by layout I. */
  onSearch?: () => void;
  children: ReactNode;
}) {
  const [registeredSearch, setRegisteredSearch] = useState<(() => void) | null>(null);
  const registerSearch = useCallback((opener: (() => void) | null) => {
    setRegisteredSearch(() => opener);
  }, []);
  const toolbarBridge = useMemo<DesktopToolbarBridge>(
    () => ({ openLocal: onLocal, registerSearch }),
    [onLocal, registerSearch],
  );
  const triggerSearch = onSearch ?? registeredSearch ?? undefined;

  return (
    <DesktopToolbarContext value={toolbarBridge}>
      <div data-desktop-shell="" data-platform={platform} className="bg-tray">
        <header data-desktop-toolbar="" className="bg-tray text-text">
          {windowControls}
          <span className="flex shrink-0 items-center gap-2 text-sm font-medium text-text">
            <BonfireMark size="sm" /><span data-desktop-app-name="">Bonfire</span>
          </span>
          {switcher && <div data-desktop-switcher="" className="flex min-w-0 items-center pl-1">{switcher}</div>}
          {triggerSearch && (
            <Button
              size="sm"
              variant="ghost"
              onClick={triggerSearch}
              aria-label="搜索或跳转"
              data-desktop-search=""
            >
              <SearchIcon aria-hidden className="size-3.5 text-secondary" />
              <span className="text-secondary">搜索</span>
              <Kbd>{`${MOD}K`}</Kbd>
            </Button>
          )}
          <span className="flex-1" />
          {update}
          {onLocal && (
            <Button
              ref={localRef}
              size="sm"
              variant="outline"
              onClick={onLocal}
              aria-haspopup="dialog"
              data-desktop-local-btn=""
            >
              <ComputerIcon aria-hidden />
              {localStatus ? <StatusMark state={localStatus} slot={false} /> : null}
              本机
            </Button>
          )}
        </header>
        <div data-desktop-content="">{children}</div>
      </div>
    </DesktopToolbarContext>
  );
}

export function DesktopSheet(props: ComponentProps<typeof Sheet>) {
  return <Sheet {...props} closeLabel="关闭" belowTitleBar />;
}
