import { useState } from "react";

import { useHub } from "@/model/hub";
import { Sheet } from "@/ui/Sheet";
import { Tabs } from "@/ui/Tabs";

import { AskKeeperBox, type OpenSession } from "./parts";

/** 「跟 Keeper 说」 from the 「+」: pick the project, write one line (layout 11.2). */
export function AskKeeperSheet({ open, onOpenChange, onOpen }: { open: boolean; onOpenChange: (open: boolean) => void; onOpen: OpenSession }) {
  const hub = useHub();
  const [project, setProject] = useState(hub.projects[0]?.id ?? "");
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="跟 Keeper 说">
      <div className="flex flex-col gap-4">
        {hub.projects.length > 1 ? (
          <Tabs label="项目" value={project} onChange={setProject} items={hub.projects.map((p) => ({ value: p.id, label: p.name }))} />
        ) : null}
        {project ? (
          <AskKeeperBox
            project={project}
            onOpen={(id) => {
              onOpenChange(false);
              onOpen(id);
            }}
          />
        ) : (
          <p className="text-sm text-secondary">还没有项目。先在电脑上开一个会话。</p>
        )}
      </div>
    </Sheet>
  );
}
