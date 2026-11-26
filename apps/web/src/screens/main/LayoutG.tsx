import { LayoutPlaceholder } from "./LayoutPlaceholder";

/**
 * G「微操」 (the layout candidates E/F/G, docs/web-ui.md section 5): a
 * placeholder until it is built. `LayoutX` is the main screen;
 * `LayoutXSession` is its session page, for /dev/frame/session/<state>.
 */
export function LayoutG({ initialSession: _initialSession }: { initialSession?: string }) {
  return <LayoutPlaceholder title="布局 G：微操（建造中）" />;
}

export function LayoutGSession({ sessionId }: { sessionId: string }) {
  return <LayoutPlaceholder title="布局 G：微操（建造中）· 会话页" sessionId={sessionId} />;
}
