import { useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { projectById, projectKeepers, smithMachine } from "@/model/selectors";
import { NAMES } from "@/model/names";
import { failureText, putBack } from "@/model/transport";
import { LineInput } from "@/ui/LineInput";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";

import type { OpenSession } from "../parts";
import { useDispatchDraft } from "../place";

/**
 * 「派活」 from the bar (layout H): pick the project, write one line, and
 * it goes to that project's Smith (one is opened when it has none). The
 * project starts at `project`, else the first. What happened is said here.
 */
export function DispatchSheet({ open, onOpenChange, onOpen, project: given }: { open: boolean; onOpenChange: (open: boolean) => void; onOpen: OpenSession; project?: string }) {
  const hub = useHub();
  const transport = useTransport();
  const [picked, setPicked] = useState<string | undefined>();
  const project = picked ?? given ?? hub.projects[0]?.id ?? "";
  const [result, setResult] = useState<{ tone: "done" | "error"; text: string } | null>(null);
  // Kept by MainScreen: crossing 600 px (a Fold opened or closed) keeps what was written.
  const [draft, setDraft] = useDispatchDraft();
  const keeper = project ? projectKeepers(hub, project)[0] : undefined;
  const projectName = projectById(hub, project)?.name ?? project;
  const name = NAMES.keeper(projectName);
  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setResult(null);
          setPicked(undefined);
        }
        onOpenChange(next);
      }}
      title="派活"
    >
      <div className="flex flex-col gap-4">
        {hub.projects.length > 1 ? (
          <Tabs label="项目" value={project} onChange={setPicked} items={hub.projects.map((p) => ({ value: p.id, label: p.name }))} />
        ) : null}
        {project ? (
          <div className="flex flex-col gap-2">
            <LineInput
              value={draft}
              onChange={setDraft}
              focusOnMount
              placeholder={`派活给 ${name}`}
              sendLabel={`发给 ${name}`}
              onSend={(text) => {
                setResult(null);
                transport.askKeeper(project, text).then(
                  (opened) => {
                    // A Smith started for this opens right away; one that was running says where it went.
                    if (opened && !keeper) {
                      onOpenChange(false);
                      onOpen(opened);
                      return;
                    }
                    setResult({ tone: "done", text: `已发给 ${name}` });
                  },
                  (e: unknown) => {
                    if (putBack(e)) setDraft(text);
                    setResult({ tone: "error", text: failureText("没发出去", e) });
                  },
                );
              }}
            />
            <p className="text-xs text-secondary">
              {keeper ? `${keeper.machine} · ${keeper.attention === "working" ? "工作中，等这轮结束再发" : "空闲"}` : `还没有 ${name}，会在 ${smithMachine(hub, project) ?? "这台电脑"} 上开一个`}
            </p>
            {result ? (
              <Notice
                tone={result.tone}
                onOpen={
                  result.tone === "done" && keeper
                    ? () => {
                        onOpenChange(false);
                        onOpen(keeper.id);
                      }
                    : undefined
                }
                onDismiss={() => setResult(null)}
              >
                {result.text}
              </Notice>
            ) : null}
          </div>
        ) : (
          <p className="text-sm text-secondary">还没有项目。先在电脑上开一个会话。</p>
        )}
      </div>
    </Sheet>
  );
}
