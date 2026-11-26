import { useState, type ReactNode } from "react";

import { useHub, useTransport } from "@/model/hub";
import { lastWords } from "@/model/selectors";
import { EmptyState } from "@/ui/EmptyState";
import { Notice } from "@/ui/Notice";

import { SessionView } from "../../session/SessionView";

/**
 * The SuperAgent, to the right of whatever page the user is on. Coming
 * from a project's session, a line under its input hands the latest idea
 * to that project's Keeper (the SuperAgent swipe, rule 6; a demo on the
 * fake data: it sends the SuperAgent's last words to the Keeper).
 */
export function SuperPane({
  fromProject,
  onBack,
  headerActions,
}: {
  /** The project of the session the user came from, if any. */
  fromProject?: string;
  onBack?: () => void;
  headerActions?: ReactNode;
}) {
  const hub = useHub();
  const superId = hub.sessions.find((s) => s.role === "super")?.id;
  if (!superId) return <EmptyState title="没有 SuperAgent" detail="在设置里打开 SuperAgent 以后，想法记在这里。" />;
  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <div className="min-h-0 flex-1">
        <SessionView sessionId={superId} showConnection={false} teamTab={false} compactControls="auto" onBack={onBack} headerActions={headerActions} />
      </div>
      {fromProject ? <Handoff key={fromProject} project={fromProject} superId={superId} /> : null}
    </div>
  );
}

function Handoff({ project, superId }: { project: string; superId: string }) {
  const hub = useHub();
  const transport = useTransport();
  const [state, setState] = useState<"idle" | "busy" | "done" | { error: string }>("idle");
  const words = lastWords(hub, superId);
  const keeper = hub.sessions.find((s) => s.role === "keeper" && s.project === project && !s.ended);
  if (!keeper) return null;
  return (
    <div className="border-t border-border bg-bg px-3 py-2">
      {state === "done" ? (
        <Notice tone="done" onDismiss={() => setState("idle")}>
          已交给 {project} Keeper
        </Notice>
      ) : typeof state === "object" ? (
        <Notice tone="error" onDismiss={() => setState("idle")}>
          没交过去：{state.error}
        </Notice>
      ) : (
        <Notice
          tone={state === "busy" ? "progress" : "info"}
          live={false}
          onOpen={
            state === "busy"
              ? undefined
              : () => {
                  setState("busy");
                  transport.askKeeper(project, words ? `SuperAgent 记下的想法：${words}` : "看一下 SuperAgent 里记的想法").then(
                    () => setState("done"),
                    (e: unknown) => setState({ error: e instanceof Error ? e.message : String(e) }),
                  );
                }
          }
        >
          交给 {project} Keeper
        </Notice>
      )}
    </div>
  );
}
