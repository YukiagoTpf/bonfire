import { useEffect, useState, type ReactNode } from "react";

import { useHub, useTransport } from "@/model/hub";
import { lastWords, projectKeepers } from "@/model/selectors";
import { EmptyState } from "@/ui/EmptyState";
import { Notice } from "@/ui/Notice";

import { SessionView } from "../../session/SessionView";
import { useShort } from "./useForm";

type Handoff = { state: "idle" } | { state: "done"; text: string } | { state: "failed"; text: string };

/**
 * The SuperAgent's page (docs/redesign.md section 8) as layout F shows it
 * beside the current one. Come from a project's page, its input has a line
 * 「交给 acme-api Keeper ›」 (the swipe's rule 6): one tap passes the
 * SuperAgent's latest note to that project's Keeper. A demo on fake data:
 * it sends the note as a message to the Keeper.
 */
export function SuperAgentPane({ project, onBack, headerActions }: { project?: string; onBack?: () => void; headerActions?: ReactNode }) {
  const hub = useHub();
  const transport = useTransport();
  const agent = hub.sessions.find((s) => s.role === "super");
  const short = useShort();
  const [handoff, setHandoff] = useState<Handoff>({ state: "idle" });
  // A new project, a new line.
  const [shownFor, setShownFor] = useState(project);
  if (shownFor !== project) {
    setShownFor(project);
    setHandoff({ state: "idle" });
  }
  useEffect(() => {
    if (handoff.state !== "done") return;
    const timer = setTimeout(() => setHandoff({ state: "idle" }), 2000);
    return () => clearTimeout(timer);
  }, [handoff]);

  if (!agent) return <EmptyState title="没有 SuperAgent" detail="在 Firelink 上配好以后，它在这里记想法、答问题。" />;
  const keeper = project ? projectKeepers(hub, project)[0] : undefined;
  const accessory =
    !project || !keeper ? undefined : handoff.state === "done" ? (
      <Notice tone="done">{handoff.text}</Notice>
    ) : handoff.state === "failed" ? (
      <Notice tone="error" onDismiss={() => setHandoff({ state: "idle" })}>
        {handoff.text}
      </Notice>
    ) : (
      <Notice
        tone="info"
        live={false}
        onOpen={() => {
          const note = lastWords(hub, agent.id) || agent.brief?.now || "";
          transport.askKeeper(project, `SuperAgent 记下的想法：${note}`).then(
            () => setHandoff({ state: "done", text: `已交给 ${project} Keeper` }),
            (e: unknown) => setHandoff({ state: "failed", text: `没交给 ${project} Keeper：${e instanceof Error ? e.message : String(e)}` }),
          );
        }}
      >
        交给 {project} Keeper
      </Notice>
    );
  return <SessionView sessionId={agent.id} showConnection={false} compactControls="auto" onBack={onBack} headerActions={headerActions} composerAccessory={accessory} shortHeader={short} />;
}
