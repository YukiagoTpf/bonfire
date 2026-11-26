import { useRef, useState, type ReactNode } from "react";

import { useHold } from "@/app/useSteadyList";
import { keeperRow } from "@/model/cards";
import { useHub } from "@/model/hub";
import { byAttention, isListed, keeperHome, projectCounts, projectKeepers } from "@/model/selectors";
import { ATTENTION_WORD } from "@/model/words";
import { ProjectAvatar } from "@/ui/Avatar";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { AddIcon, BackIcon, ComputerIcon, HomeRulesIcon, TerminalIcon, type Icon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";
import { StateCounts } from "@/ui/StateCounts";
import { StateLabel } from "@/ui/StatusDot";

import { KeeperRow } from "../../cards/KeeperRow";
import { WaitingCard } from "../../cards/WaitingCard";
import { SessionRow, type OpenSession } from "../parts";
import { LeaderTile } from "./LeaderTile";
import { useWaitingQueue } from "./useWaitingQueue";

/** Where the phone and the Fold are, under a session page. 「现在」 is home; the drawer leads to the rest. */
export type Route =
  | { kind: "home" }
  | { kind: "waiting" }
  | { kind: "solo" }
  | { kind: "project"; id: string }
  | { kind: "machine"; name: string }
  | { kind: "manage" };

/**
 * Layout F has no tab bar: 项目, 电脑 and 管理 are in a drawer from the top
 * left (19-agy M2). Each row goes to its page; the drawer closes.
 */
export function NavDrawer({ open, onOpenChange, onRoute }: { open: boolean; onOpenChange: (open: boolean) => void; onRoute: (route: Route) => void }) {
  const hub = useHub();
  const go = (route: Route) => {
    onOpenChange(false);
    onRoute(route);
  };
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="Bonfire" side="start">
      <div className="-mx-4 -mt-4 flex flex-col">
        <SectionHeader title="项目" count={hub.projects.length} />
        <ul>
          {hub.projects.map((p) => {
            const counts = projectCounts(hub, p.id);
            return (
              <li key={p.id}>
                <ListRow
                  avatar={<ProjectAvatar project={p.name} size="sm" />}
                  title={p.name}
                  meta={<StateCounts waiting={counts.waiting} working={counts.working} fresh={counts.fresh} />}
                  label={`项目 ${p.name}`}
                  onOpen={() => go({ kind: "project", id: p.id })}
                />
              </li>
            );
          })}
        </ul>
        <SectionHeader title="电脑" count={hub.machines.length} />
        <ul>
          {hub.machines.map((m) => (
            <li key={m.id}>
              <ListRow
                avatar={<DrawerGlyph icon={ComputerIcon} />}
                title={m.name}
                meta={
                  <span className="text-xs">
                    <StateLabel tone={m.online ? "new" : "offline"}>{m.online ? "在线" : "离线"}</StateLabel>
                  </span>
                }
                label={`电脑 ${m.name}，${m.online ? "在线" : "离线"}`}
                onOpen={() => go({ kind: "machine", name: m.name })}
              />
            </li>
          ))}
        </ul>
        <SectionHeader title="管理" />
        <ul>
          <li>
            <ListRow avatar={<DrawerGlyph icon={HomeRulesIcon} />} title="管理" subtitle="首页规则、添加电脑、添加设备" chevron label="管理" onOpen={() => go({ kind: "manage" })} />
          </li>
        </ul>
      </div>
    </Sheet>
  );
}

function DrawerGlyph({ icon: IconGlyph }: { icon: Icon }) {
  return (
    <span aria-hidden className="flex size-6 items-center justify-center rounded-lg bg-surface-sunken text-secondary">
      <IconGlyph className="size-3.5" />
    </span>
  );
}

/** A page under 「现在」: back, its title, its content scrolling. */
export function SubPage({ title, onBack, short, children }: { title: string; onBack: () => void; short: boolean; children: ReactNode }) {
  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className={short ? "flex min-h-12 items-center gap-2 px-2 py-1" : "flex min-h-14 items-center gap-2 px-2 py-2"}>
        <IconButton icon={BackIcon} label="回到现在" onClick={onBack} />
        <h1 className="min-w-0 flex-1 truncate text-base font-medium text-text">{title}</h1>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-6">{children}</div>
    </div>
  );
}

/** Every 等你, from 「还有 N 件 ›」. */
export function WaitingPage({ onOpen, onBack, short }: { onOpen: OpenSession; onBack: () => void; short: boolean }) {
  const root = useRef<HTMLDivElement>(null);
  const { held, bind } = useHold();
  const queue = useWaitingQueue({ held, root });
  return (
    <SubPage title={`等你 ${queue.waiting.length}`} onBack={onBack} short={short}>
      <div ref={root} {...bind} className="flex flex-col gap-3 pt-1">
        {queue.waiting.length === 0 ? <p className="px-1 pt-2 text-sm text-secondary">没有等你的</p> : null}
        {queue.waiting.map((s) => {
          const data = queue.dataFor(s);
          return (
            <div key={s.id} data-waiting={s.id}>
              <WaitingCard data={data} onOpen={() => onOpen(s.id)} onAnswer={queue.answerOn(s, data)} />
            </div>
          );
        })}
      </div>
    </SubPage>
  );
}

/** A project: its Keeper(s), live Leaders, solo sessions (docs/layout.md 11.4). */
export function ProjectPage({ project, onOpen, onBack, short }: { project: string; onOpen: OpenSession; onBack: () => void; short: boolean }) {
  const hub = useHub();
  const keepers = projectKeepers(hub, project);
  const leaders = hub.sessions.filter((s) => s.project === project && s.role === "leader" && isListed(s)).sort(byAttention);
  const solo = hub.sessions.filter((s) => s.project === project && s.role === "solo" && isListed(s)).sort(byAttention);
  return (
    <SubPage title={project} onBack={onBack} short={short}>
      <div className="flex flex-col gap-3">
        {keepers.length ? (
          <Card padding="none">
            <ul className="divide-y divide-border">
              {keepers.map((k) => (
                <li key={k.id}>
                  <KeeperRow data={keeperRow(hub, k)} onOpen={() => onOpen(k.id)} />
                </li>
              ))}
            </ul>
          </Card>
        ) : (
          <p className="px-1 pt-2 text-sm text-secondary">还没有 Keeper。在「现在」底下跟它说一件事，会开一个。</p>
        )}
        {leaders.length ? (
          <section aria-label="在跑的 Leader" className="flex flex-col gap-3">
            <SectionHeader inset title="在跑的 Leader" count={leaders.length} />
            {leaders.map((l) => (
              <LeaderTile key={l.id} leader={l} onOpen={() => onOpen(l.id)} />
            ))}
          </section>
        ) : null}
        {solo.length ? (
          <section aria-label="独行" className="flex flex-col gap-1">
            <SectionHeader inset title="独行" count={solo.length} />
            <Card padding="none">
              <ul>
                {solo.map((s) => (
                  <li key={s.id}>
                    <SessionRow session={s} selected={false} onOpen={onOpen} omitProject />
                  </li>
                ))}
              </ul>
            </Card>
          </section>
        ) : null}
      </div>
    </SubPage>
  );
}

/** 独行: sessions without a team, by attention (docs/layout.md 11.2). */
export function SoloPage({ onOpen, onBack, short }: { onOpen: OpenSession; onBack: () => void; short: boolean }) {
  const hub = useHub();
  const solo = keeperHome(hub).solo;
  const groups = (["new", "working", "quiet"] as const).map((attention) => ({ attention, list: solo.filter((s) => s.attention === attention) })).filter((g) => g.list.length);
  return (
    <SubPage title="独行" onBack={onBack} short={short}>
      <div className="-mx-3">
        {groups.map((g) => (
          <section key={g.attention} aria-label={ATTENTION_WORD[g.attention]}>
            <SectionHeader title={g.attention === "quiet" ? "安静" : ATTENTION_WORD[g.attention]} count={g.list.length} />
            <ul>
              {g.list.map((s) => (
                <li key={s.id}>
                  <SessionRow session={s} selected={false} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </SubPage>
  );
}

/** A computer: what runs on it, by attention. */
export function MachinePage({ name, onOpen, onBack, short }: { name: string; onOpen: OpenSession; onBack: () => void; short: boolean }) {
  const hub = useHub();
  const machine = hub.machines.find((m) => m.name === name);
  const sessions = hub.sessions.filter((s) => s.machine === name && isListed(s)).sort(byAttention);
  return (
    <SubPage title={name} onBack={onBack} short={short}>
      <div className="-mx-3 flex flex-col">
        <p className="px-4 pb-2 text-xs text-secondary">
          <StateLabel tone={machine?.online ? "new" : "offline"}>{machine?.online ? "在线" : "离线"}</StateLabel>
        </p>
        {sessions.length === 0 ? (
          <EmptyState title="这台电脑上没有在跑的会话" />
        ) : (
          <ul>
            {sessions.map((s) => (
              <li key={s.id}>
                <SessionRow session={s} selected={false} onOpen={onOpen} />
              </li>
            ))}
          </ul>
        )}
      </div>
    </SubPage>
  );
}

const MANAGE: ReadonlyArray<{ title: string; icon: Icon }> = [
  { title: "自己开一个会话", icon: TerminalIcon },
  { title: "首页规则", icon: HomeRulesIcon },
  { title: "添加电脑", icon: ComputerIcon },
  { title: "添加设备", icon: AddIcon },
];

/** 管理: the rows the apps have there; the demo has none of their pages yet, and says so. */
export function ManagePage({ onBack, short }: { onBack: () => void; short: boolean }) {
  const [said, setSaid] = useState<string | null>(null);
  return (
    <SubPage title="管理" onBack={onBack} short={short}>
      <div className="-mx-3 flex flex-col gap-2">
        <ul>
          {MANAGE.map((item) => (
            <li key={item.title}>
              <ListRow avatar={<DrawerGlyph icon={item.icon} />} title={item.title} chevron label={item.title} onOpen={() => setSaid(item.title)} />
            </li>
          ))}
        </ul>
        {said ? (
          <div className="px-3">
            <Notice key={said} tone="info" onDismiss={() => setSaid(null)}>
              演示里还没有「{said}」这一页
            </Notice>
          </div>
        ) : null}
      </div>
    </SubPage>
  );
}

