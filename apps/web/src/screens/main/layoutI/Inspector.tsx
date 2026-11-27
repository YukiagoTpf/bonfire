import { useState } from "react";

import { useHub } from "@/model/hub";
import type { SessionView as Session } from "@/model/types";
import { CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Tabs } from "@/ui/Tabs";

import { Changes, editsOf, TeamAndTask } from "../layoutE/Inspector";
import { LedgerView, type OpenSession } from "../parts";
import { nameOf } from "../layoutH/names";
import { MOD } from "./keys";

type InspectorTab = "team" | "changes" | "ledger";

/**
 * Layout I's inspector, 332 px, opened with ⌘I (discussion 22): 队伍与任务,
 * 改动 and 账本 of whatever the focused pane shows, the Smith, a Leader or
 * the Worker open beside it. Layout E's sections, in a 40 px header.
 */
export function IInspector({ session, onOpen, onClose }: { session: Session; onOpen: OpenSession; onClose: () => void }) {
  const hub = useHub();
  const [tab, setTab] = useState<InspectorTab>("team");
  const edits = editsOf(hub, session);
  return (
    <aside aria-label={`检视：${nameOf(session)}`} className="flex w-83 shrink-0 flex-col border-l border-border bg-bg">
      <div className="flex h-10 shrink-0 items-center gap-1 border-b border-border pr-1 pl-3">
        <div className="min-w-0 flex-1">
          <Tabs
            label="检视的内容"
            value={tab}
            onChange={setTab}
            items={[
              { value: "team", label: "队伍与任务" },
              { value: "changes", label: "改动", ...(edits.length ? { count: edits.length } : {}) },
              { value: "ledger", label: "账本" },
            ]}
          />
        </div>
        <IconButton icon={CloseIcon} size="sm" label="收起检视" hint={`${MOD}I`} onClick={onClose} />
      </div>
      <p className="truncate border-b border-border px-4 py-1.5 text-xs text-secondary">{nameOf(session)}</p>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {tab === "team" ? <TeamAndTask session={session} onOpen={onOpen} /> : null}
        {tab === "changes" ? <Changes session={session} edits={edits} /> : null}
        {tab === "ledger" ? (
          <div className="py-3">
            <LedgerView projectIds={[session.project]} />
          </div>
        ) : null}
      </div>
    </aside>
  );
}
