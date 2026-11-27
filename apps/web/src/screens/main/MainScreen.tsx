import { LayoutA } from "./LayoutA";
import { LayoutB } from "./LayoutB";
import { LayoutC } from "./LayoutC";
import { LayoutD } from "./LayoutD";
import { LayoutE, LayoutESession } from "./LayoutE";
import { LayoutF, LayoutFSession } from "./LayoutF";
import { LayoutG, LayoutGSession } from "./LayoutG";
import { LayoutH, LayoutHSession } from "./LayoutH";
import { LayoutI, LayoutISession } from "./LayoutI";
import { LayoutJ, LayoutJSession } from "./LayoutJ";

/**
 * The main screen's layout candidates (docs/web-ui.md section 5): the user clicks
 * through them in the gallery (?variant=A…I, D by default). When one is chosen, the
 * others are deleted and docs/layout.md records the choice. A–D share the session
 * page (screens/session/SessionView); E–I each bring their own session screen too.
 */
export type LayoutVariant = "A" | "B" | "C" | "D" | "E" | "F" | "G" | "H" | "I" | "J";

/** D first: it is the default. */
export const LAYOUT_VARIANTS: ReadonlyArray<{ value: LayoutVariant; label: string }> = [
  { value: "D", label: "D Keeper 优先" },
  { value: "A", label: "A 侧栏 + 会话" },
  { value: "B", label: "B 项目主页" },
  { value: "C", label: "C 收件箱" },
  { value: "E", label: "E 稳" },
  { value: "F", label: "F 快" },
  { value: "G", label: "G 微操" },
  { value: "H", label: "H（E+F）" },
  { value: "I", label: "I（H + PC 工作区）" },
  { value: "J", label: "J（H + PC 监看墙）" },
];

/** The session screen's candidates: A–D share one page, shown as D. */
export const SESSION_VARIANTS: ReadonlyArray<{ value: LayoutVariant; label: string }> = [
  { value: "D", label: "A–D 共用" },
  { value: "E", label: "E 稳" },
  { value: "F", label: "F 快" },
  { value: "G", label: "G 微操" },
  { value: "H", label: "H（E+F）" },
  { value: "I", label: "I（H + PC 工作区）" },
  { value: "J", label: "J（H + PC 监看墙）" },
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
    case "E":
      return <LayoutE initialSession={initialSession} />;
    case "F":
      return <LayoutF initialSession={initialSession} />;
    case "G":
      return <LayoutG initialSession={initialSession} />;
    case "H":
      return <LayoutH initialSession={initialSession} />;
    case "I":
      return <LayoutI initialSession={initialSession} />;
    case "J":
      return <LayoutJ initialSession={initialSession} />;
  }
}

/** A layout's own session screen, as an element; null for A–D, which share SessionView as it is. */
export function layoutSessionScreen({ variant, sessionId }: { variant: LayoutVariant; sessionId: string }) {
  switch (variant) {
    case "E":
      return <LayoutESession sessionId={sessionId} />;
    case "F":
      return <LayoutFSession sessionId={sessionId} />;
    case "G":
      return <LayoutGSession sessionId={sessionId} />;
    case "H":
      return <LayoutHSession sessionId={sessionId} />;
    case "I":
      return <LayoutISession sessionId={sessionId} />;
    case "J":
      return <LayoutJSession sessionId={sessionId} />;
    default:
      return null;
  }
}
