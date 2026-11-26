import { LayoutPlaceholder } from "./LayoutPlaceholder";

/**
 * F「快」 (the layout candidates E/F/G, docs/web-ui.md section 5): a
 * placeholder until it is built. `LayoutX` is the main screen;
 * `LayoutXSession` is its session page, for /dev/frame/session/<state>.
 */
export function LayoutF({ initialSession: _initialSession }: { initialSession?: string }) {
  return <LayoutPlaceholder title="布局 F：快（建造中）" />;
}

export function LayoutFSession({ sessionId }: { sessionId: string }) {
  return <LayoutPlaceholder title="布局 F：快（建造中）· 会话页" sessionId={sessionId} />;
}
