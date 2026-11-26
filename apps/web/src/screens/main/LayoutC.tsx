import { useState } from "react";

import { useWide } from "@/app/useWide";
import { useHub } from "@/model/hub";
import { byAttention, isListed, projectCounts, sessionById } from "@/model/selectors";
import type { SessionView as Session } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { EmptyState } from "@/ui/EmptyState";
import { Tabs } from "@/ui/Tabs";
import { StateCounts } from "@/ui/StateCounts";

import { SessionView } from "../session/SessionView";
import { AskKeeperSheet } from "./AskKeeperSheet";
import { AppBar, AskKeeperBox, KeeperRow, LedgerView, NoSessions, SessionRow, TaskList } from "./parts";

type Area = "inbox" | "projects" | "ledger";

const DAY = 24 * 3_600_000;

/** 等你, 新进展, 工作中, 最近 (quiet but moved in the last day), by project. */
function inboxGroups(sessions: Session[], now: number) {
  const listed = sessions.filter((s) => isListed(s) && (s.attention !== "quiet" || now - s.updatedAt < DAY)).sort(byAttention);
  const byProject = new Map<string, Session[]>();
  for (const s of listed) byProject.set(s.project, [...(byProject.get(s.project) ?? []), s]);
  // Projects with the most urgent session first.
  return [...byProject].sort(([, a], [, b]) => byAttention(a[0] as Session, b[0] as Session));
}

/**
 * C: inbox. On the left, what to look at across projects (等你, 新进展,
 * 工作中, 最近), grouped by project; the chosen session in the middle.
 * Projects and the ledger are switched to from the top.
 *
 * 768 px and up: list and session side by side. Narrower: the list is the
 * page, a session covers it.
 */
export function LayoutC({ initialSession }: { initialSession?: string }) {
  const hub = useHub();
  const wide = useWide(768);
  const [area, setArea] = useState<Area>("inbox");
  const [selected, setSelected] = useState<string | undefined>(initialSession);
  const [project, setProject] = useState(hub.projects[0]?.id ?? "");
  const [asking, setAsking] = useState(false);
  const session = sessionById(hub, selected);

  const open = (id: string) => {
    setSelected(id);
    setArea("inbox");
  };

  const switcher = (
    <div className="px-4 pb-2">
      <Tabs
        label="要看的事、项目或账本"
        stretch
        value={area}
        onChange={setArea}
        items={[
          { value: "inbox", label: "要看的事" },
          { value: "projects", label: "项目" },
          { value: "ledger", label: "账本" },
        ]}
      />
    </div>
  );

  const groups = inboxGroups(hub.sessions, hub.now);
  const inbox = (
    <aside aria-label="要看的事" className="flex h-full min-h-0 w-full min-w-0 flex-col border-r border-border bg-surface md:w-96 md:shrink-0">
      <AppBar onAskKeeper={() => setAsking(true)} />
      {switcher}
      <div className="min-h-0 flex-1 overflow-y-auto pb-6">
        {hub.sessions.length === 0 ? (
          <NoSessions onAskKeeper={() => setAsking(true)} />
        ) : groups.length === 0 ? (
          <EmptyState title="都在自己跑，没有等你的" detail="新的进展和要你定的事会出现在这里。" />
        ) : (
          groups.map(([name, list]) => {
            const counts = projectCounts(hub, name);
            return (
              <section key={name} aria-label={name}>
                <h2 className="flex items-center gap-2 px-4 pt-4 pb-1 text-xs text-secondary">
                  <ProjectAvatar project={name} size="sm" />
                  <span className="min-w-0 flex-1 truncate">{name}</span>
                  <StateCounts waiting={counts.waiting} working={counts.working} fresh={counts.fresh} />
                </h2>
                <ul>
                  {list.map((s) =>
                    s.role === "keeper" ? (
                      <li key={s.id}>
                        <KeeperRow keeper={s} selected={s.id === selected} onOpen={open} />
                      </li>
                    ) : (
                      <li key={s.id}>
                        <SessionRow session={s} selected={s.id === selected} onOpen={open} omitProject />
                      </li>
                    ),
                  )}
                </ul>
              </section>
            );
          })
        )}
      </div>
    </aside>
  );

  const projects = (
    // oxlint-disable-next-line bonfire/spacing-scale -- 40 px under the project list: off the 2.4 scale; moving it changes the layout, so it waits for a decision
    <div className="mx-auto flex max-w-3xl flex-col gap-3 pb-10">
      <div className="px-4 pt-4">
        <Tabs label="项目" value={project} onChange={setProject} items={hub.projects.map((p) => ({ value: p.id, label: p.name }))} />
      </div>
      {project ? (
        <>
          <div className="px-4">
            <AskKeeperBox project={project} onOpen={open} />
          </div>
          <TaskList project={project} selectedId={selected} onOpen={open} />
        </>
      ) : null}
    </div>
  );

  const ledger = (
    <div className="mx-auto max-w-3xl py-4">
      <LedgerView projectIds={hub.projects.map((p) => p.id)} />
    </div>
  );

  const sessionPane = session ? (
    <SessionView key={session.id} sessionId={session.id} showConnection={!wide} onOpenSession={open} onBack={wide ? undefined : () => setSelected(undefined)} />
  ) : (
    <EmptyState title="选一件事" detail="左边是各项目里要你看的事。" />
  );

  if (!wide) {
    if (session && area === "inbox") return <div className="h-dvh bg-bg">{sessionPane}</div>;
    return (
      <div className="flex h-dvh min-h-0 flex-col bg-bg">
        {area === "inbox" ? (
          inbox
        ) : (
          <>
            <div className="bg-surface">
              <AppBar onAskKeeper={() => setAsking(true)} />
              {switcher}
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto">{area === "projects" ? projects : ledger}</div>
          </>
        )}
        <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={open} />
      </div>
    );
  }
  return (
    <div className="flex h-dvh min-h-0 bg-bg">
      <div className="flex">{inbox}</div>
      <main className="min-w-0 flex-1 overflow-y-auto">{area === "inbox" ? sessionPane : area === "projects" ? projects : ledger}</main>
      <AskKeeperSheet open={asking} onOpenChange={setAsking} onOpen={open} />
    </div>
  );
}
