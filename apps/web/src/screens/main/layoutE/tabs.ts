import { ComputerIcon, NowIcon, ProjectIcon, type Icon } from "@/ui/icons";

/** Layout E's three places, the same on the phone's tabs and the Fold's rail. */
export type Tab = "now" | "projects" | "machines";

export const TABS: ReadonlyArray<{ value: Tab; label: string; icon: Icon }> = [
  { value: "now", label: "现在", icon: NowIcon },
  { value: "projects", label: "项目", icon: ProjectIcon },
  { value: "machines", label: "电脑", icon: ComputerIcon },
];
