import { use } from "react";

import { SpaceSwitcherInToolbar } from "@/spaces/SpaceSwitcher";

import { DispatchSheet, type AddedProjectRequest, type DispatchMode } from "../layoutH/DispatchSheet";
import type { OpenSession } from "../parts";
import type { StartPageSeed } from "../start/StartPage";

export type DesktopDispatchMode = DispatchMode;

/**
 * Desktop ⌘N / 「+」 dispatch side sheet (design-system 7.3, 7.4):
 * Reuses the unified `DispatchSheet` (`useStartSession`, exact `keeperForTarget`,
 * remembered location, shared draft and attachments) with desktop title-bar inset.
 */
export function DesktopDispatchSheet({
  open,
  onOpenChange,
  onOpen,
  initialMode = "keeper",
  seed,
  addedProject,
  onOpenAddProject,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onOpen: OpenSession;
  initialMode?: DesktopDispatchMode;
  seed?: StartPageSeed;
  addedProject?: AddedProjectRequest;
  onOpenAddProject?: () => void;
}) {
  const inElectronToolbar = use(SpaceSwitcherInToolbar);
  return (
    <DispatchSheet
      open={open}
      onOpenChange={onOpenChange}
      onOpen={onOpen}
      initialMode={initialMode}
      seed={seed}
      addedProject={addedProject}
      onOpenAddProject={onOpenAddProject}
      belowTitleBar={inElectronToolbar}
    />
  );
}
