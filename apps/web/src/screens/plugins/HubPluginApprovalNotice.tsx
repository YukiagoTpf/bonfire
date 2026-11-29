import { useHub } from "@/model/hub";
import { hubPluginApprovalNoticeText, liveHubPluginApprovals } from "@/net/hubPluginData";
import { Notice } from "@/ui/Notice";

/** Warning line on Fire Keeper / Agents; opens the plugin page card (docs/layout.md 12.8). */
export function HubPluginApprovalNotice({ onOpen, padded = true }: { onOpen?: () => void; padded?: boolean }) {
  const hub = useHub();
  const pending = liveHubPluginApprovals(hub.pluginApprovals, hub.now);
  const text = hubPluginApprovalNoticeText(pending);
  if (!text || !onOpen) return null;
  const line = (
    <Notice tone="warning" onOpen={onOpen}>
      {text}
    </Notice>
  );
  if (!padded) return line;
  return <div className="px-3 pt-2">{line}</div>;
}
