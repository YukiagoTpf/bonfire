import { LayoutA } from "./LayoutA";
import { LayoutB } from "./LayoutB";
import { LayoutC } from "./LayoutC";
import { LayoutD } from "./LayoutD";

/**
 * The wide main screen's layout candidates (docs/web-ui.md section 5): the user clicks
 * through them in the gallery (?variant=A|B|C|D, D by default). When one is chosen, the
 * others are deleted and docs/layout.md records the choice.
 */
export type LayoutVariant = "A" | "B" | "C" | "D";

/** D first: it is the default. */
export const LAYOUT_VARIANTS: ReadonlyArray<{ value: LayoutVariant; label: string }> = [
  { value: "D", label: "D Keeper 优先" },
  { value: "A", label: "A 侧栏 + 会话" },
  { value: "B", label: "B 项目主页" },
  { value: "C", label: "C 收件箱" },
];

export function MainScreen({ variant, initialSession }: { variant: LayoutVariant; initialSession?: string }) {
  switch (variant) {
    case "A":
      return <LayoutA initialSession={initialSession} />;
    case "B":
      return <LayoutB initialSession={initialSession} />;
    case "C":
      return <LayoutC initialSession={initialSession} />;
    case "D":
      return <LayoutD initialSession={initialSession} />;
  }
}
