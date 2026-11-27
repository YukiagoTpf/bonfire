import { useHub } from "@/model/hub";
import { EmptyState } from "@/ui/EmptyState";
import { Notice } from "@/ui/Notice";

import { SessionView } from "../../session/SessionView";
import { H_NAMES } from "./names";

/**
 * The Fire Keeper's page (layout H; the SuperAgent of docs/redesign.md
 * section 8): its conversation, full width, without a header of its own,
 * since the shell's bar above already says whose page this is.
 * `newChat`: the bar's 「新建会话」 was pressed; the demo cannot start one
 * and says so above the input.
 */
export function FireKeeperPage({ newChat, onDismissNewChat }: { newChat: boolean; onDismissNewChat: () => void }) {
  const hub = useHub();
  const agent = hub.sessions.find((s) => s.role === "super");
  if (!agent) return <EmptyState title={`没有 ${H_NAMES.superAgent}`} detail={`在 Firelink 上配好以后，${H_NAMES.superAgent} 在这里记想法、答问题。`} />;
  return (
    <SessionView
      sessionId={agent.id}
      header={false}
      showConnection={false}
      compactControls="auto"
      teamTab={false}
      composerAccessory={
        newChat ? (
          <Notice tone="info" onDismiss={onDismissNewChat}>
            演示里还不能新建会话
          </Notice>
        ) : undefined
      }
    />
  );
}
