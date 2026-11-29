import { useState } from "react";

import { useHub } from "@/model/hub";
import { NAMES } from "@/model/names";
import { LineInput } from "@/ui/LineInput";
import { Sheet } from "@/ui/Sheet";

import { nameOf } from "../layoutH/names";
import { sessionState, type Repo } from "./model";
import { StateMark, STATE_WORDS } from "./StateMark";

interface Entry {
  key: string;
  label: string;
  where: string;
  state?: ReturnType<typeof sessionState>;
  go: () => void;
}

/**
 * ⌘K: jump to a project, project page, or Leader by name (docs/layout.md 12.5, 12.7).
 * It only moves: nothing here answers or runs anything. Enter takes the first match.
 */
export function Palette({
  open,
  onOpenChange,
  repos,
  onRepo,
  onProjectPage,
  onSession,
  onFireKeeper,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  repos: Repo[];
  onRepo: (key: string) => void;
  onProjectPage?: (key: string) => void;
  onSession: (id: string) => void;
  onFireKeeper: () => void;
}) {
  const hub = useHub();
  const hasLedger = hub.hub.caps.ledger;
  const [query, setQuery] = useState("");
  const close = () => {
    onOpenChange(false);
    setQuery("");
  };
  const entries: Entry[] = [
    { key: "fire-keeper", label: NAMES.superAgent, where: "", go: onFireKeeper },
    ...repos.flatMap((r): Entry[] => {
      const workspace: Entry = {
        key: `repo:${r.key}`,
        label: r.where ? `${r.project} · ${r.where}` : r.project,
        where: r.machine,
        go: () => onRepo(r.key),
      };
      if (hasLedger && !r.isSolo && r.projectId && onProjectPage) {
        return [
          workspace,
          {
            key: `project:${r.key}`,
            label: `${r.project} · 项目页`,
            where: r.machine,
            go: () => onProjectPage(r.key),
          },
        ];
      }
      return [workspace];
    }),
    ...repos.flatMap((r) =>
      [...r.leaders.filter((l) => !l.ended), ...r.solo.filter((s) => !s.ended)].map((s) => ({
        key: s.id,
        label: nameOf(s),
        where: r.project,
        state: sessionState(hub, s),
        go: () => onSession(s.id),
      })),
    ),
  ];
  const q = query.trim().toLowerCase();
  const found = (q ? entries.filter((e) => `${e.label} ${e.where}`.toLowerCase().includes(q)) : entries).slice(0, 30);
  return (
    <Sheet open={open} onOpenChange={(next) => (next ? onOpenChange(true) : close())} title="跳到">
      <div className="flex min-h-0 flex-col gap-2">
        <LineInput
          value={query}
          onChange={setQuery}
          clearOnSend={false}
          focusOnMount
          placeholder={hasLedger ? "项目、项目页或 Leader 的名字" : "仓库或 Leader 的名字"}
          sendLabel="跳到第一个"
          onSend={() => {
            const first = found[0];
            if (!first) return;
            first.go();
            close();
          }}
        />
        <ul aria-label="跳到哪里" className="-mx-2 flex flex-col">
          {found.map((e) => (
            <li key={e.key}>
              <button
                type="button"
                onClick={() => {
                  e.go();
                  close();
                }}
                aria-label={[e.label, e.where, e.state && e.state !== "idle" ? STATE_WORDS[e.state] : ""].filter(Boolean).join("，")}
                className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm text-text transition-colors duration-fast outline-none hover:bg-hover focus-visible:outline-2 focus-visible:outline-focus"
              >
                {e.state ? <StateMark state={e.state} /> : <span className="w-3" />}
                <span className="min-w-0 flex-1 truncate">{e.label}</span>
                {e.where ? <span className="shrink-0 text-xs text-secondary">{e.where}</span> : null}
              </button>
            </li>
          ))}
          {found.length === 0 ? <li className="px-2 py-2 text-sm text-secondary">{hasLedger ? "没有叫这个的项目或 Leader" : "没有叫这个的仓库或 Leader"}</li> : null}
        </ul>
      </div>
    </Sheet>
  );
}
