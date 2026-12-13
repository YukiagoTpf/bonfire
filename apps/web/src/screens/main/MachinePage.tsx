import { useState } from "react";

import { homeSessions } from "@/model/boards";
import { useHub, useTransport } from "@/model/hub";
import { hiddenSessionsOnMachine, isListed } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import { failureText } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { BoardEntryRow } from "@/screens/board/BoardEntryRow";
import { ProjectAvatar } from "@/ui/Avatar";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";
import { ComputerIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { StateLabel } from "@/ui/StatusDot";

import { HiddenSessionsLine } from "./HiddenSessionsLine";
import { LeaderRow, SmithRow, SoloRow, type AskControls } from "./layoutH/rows";
import type { OpenSession } from "./parts";
import { SetupList, setupProblemsCount } from "./SetupList";
import { SubPage } from "./SubPage";

const noop = () => {};

const EMPTY_ASKS: AskControls = {
  askOf: () => undefined,
  held: () => false,
  answered: () => false,
  expanded: null,
  toggle: noop,
  collapse: noop,
};

export const isLiveSession = (s: Session) => isListed(s) && s.role !== "worker" && s.role !== "super";
export const bySessionStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);

/** A session in the right kind of row: a Keeper with 「派活」, a Leader in two lines, the rest as solo rows. */
function AnyRow({
  session,
  asks,
  onOpen,
  dispatchTo,
  onDispatchTo,
}: {
  session: Session;
  asks: AskControls;
  onOpen: OpenSession;
  dispatchTo: string | null;
  onDispatchTo: (id: string | null) => void;
}) {
  if (session.role === "keeper") {
    return (
      <SmithRow
        keeper={session}
        asks={asks}
        look="inset"
        onOpen={onOpen}
        dispatching={dispatchTo === session.id}
        onDispatch={(on) => onDispatchTo(on ? session.id : null)}
      />
    );
  }
  if (session.role === "leader") return <LeaderRow leader={session} asks={asks} look="inset" onOpen={onOpen} project />;
  return <SoloRow session={session} asks={asks} look="inset" onOpen={onOpen} />;
}

/** A group of inset rounded rows, under a title; none when empty (ui-guidelines 5.1). */
export function SessionGroup({
  title,
  sessions,
  ...rest
}: {
  title?: string;
  sessions: Session[];
  asks: AskControls;
  onOpen: OpenSession;
  dispatchTo: string | null;
  onDispatchTo: (id: string | null) => void;
}) {
  if (sessions.length === 0) return null;
  return (
    <section aria-label={title} className="flex flex-col gap-1.5">
      {title ? <SectionHeader title={title} inset /> : null}
      <div className="rounded-lg bg-surface-sunken py-1">
        <ul className="flex flex-col gap-0.5">
          {sessions.map((s) => (
            <li key={s.id}>
              <AnyRow session={s} {...rest} />
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}

/**
 * A computer (docs/layout.md §3.4): online/build status, self-update action
 * when `canUpdate`, environment readiness checklist (`SetupList`), its projects,
 * and what runs there. Shared across Layout H pages, Layout I settings, and review scenes.
 */
export function MachinePage({
  name,
  asks = EMPTY_ASKS,
  onOpen = noop,
  onOpenProject,
  onOpenBoard,
  onStartMachine,
  onBack,
  backLabel,
  short,
}: {
  name: string;
  asks?: AskControls;
  onOpen?: OpenSession;
  onOpenProject?: (projectId: string) => void;
  onOpenBoard?: (boardId: string) => void;
  onStartMachine?: (machineId: string) => void;
  onBack: () => void;
  backLabel?: string;
  short: boolean;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const [updating, setUpdating] = useState(false);
  const [notice, setNotice] = useState<{ tone: NoticeTone; text: string } | null>(null);

  const machine = hub.machines.find((m) => m.name === name);
  const problems = setupProblemsCount(machine);
  const here = homeSessions(hub)
    .filter((s) => s.machine === name && isLiveOrUserTroubled(hub, s) && s.role !== "worker" && s.role !== "super")
    .sort(bySessionStart);
  const hiddenHere = hiddenSessionsOnMachine(hub, machine ?? { id: name, name });
  const boardsHere = machine ? hub.boards.filter((b) => b.machineId === machine.id) : [];
  const projectsHere = hub.projects.filter((p) => p.machines.includes(name));
  const shared = { asks, onOpen, dispatchTo, onDispatchTo: setDispatchTo };

  async function onUpdateMachine() {
    if (!machine || updating) return;
    setUpdating(true);
    setNotice(null);
    try {
      const reply = await transport.updateMachine(machine.id);
      setNotice({ tone: "info", text: reply.message || "正在更新" });
    } catch (error) {
      setNotice({ tone: "error", text: failureText("没更新成", error) });
    } finally {
      setUpdating(false);
    }
  }

  return (
    <SubPage title={name} onBack={onBack} backLabel={backLabel} scrollKey={`machine:${name}`} short={short}>
      <div className="flex flex-col gap-6">
        <div className="flex flex-col gap-3 px-1">
          <div className="flex flex-wrap items-center gap-2 text-xs text-secondary tabular-nums">
            <StateLabel tone={machine?.online ? "new" : "offline"}>{machine?.online ? "在线" : "离线"}</StateLabel>
            {machine?.chained ? <Badge tone="neutral">传火</Badge> : null}
            {machine && machine.build > 0 ? <span>{`build ${machine.build}`}</span> : null}
            {machine?.behind ? <Badge tone="warning">旧版</Badge> : null}
            {problems > 0 ? <Badge tone="warning">{`${problems} 项没就绪`}</Badge> : null}
          </div>
          {machine?.canUpdate || (onStartMachine && machine?.online && hub.hub.role === "owner" && hub.hub.connected) ? (
            <div className="flex flex-wrap items-center gap-2">
              {onStartMachine && machine?.online && hub.hub.role === "owner" && hub.hub.connected ? (
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => onStartMachine(machine.id)}
                >
                  在这台电脑上开始
                </Button>
              ) : null}
              {machine?.canUpdate ? (
                <Button
                  size="sm"
                  variant="secondary"
                  busy={updating}
                  disabled={updating || !hub.hub.connected}
                  onClick={() => void onUpdateMachine()}
                >
                  {machine.latestBuild > 0 ? `更新到 build ${machine.latestBuild}` : "更新"}
                </Button>
              ) : null}
            </div>
          ) : null}
          {notice ? (
            <Notice tone={notice.tone} onDismiss={() => setNotice(null)}>
              {notice.text}
            </Notice>
          ) : null}
        </div>

        {machine && (machine.setup?.length || problems > 0) ? (
          <section aria-label="就绪情况" className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between gap-2 px-1">
              <h2 className="text-xs font-medium text-secondary">就绪情况</h2>
              {problems > 0 ? (
                <Badge tone="warning">{`${problems} 项没就绪`}</Badge>
              ) : (
                <span className="text-xs text-new-text">都好了</span>
              )}
            </div>
            <SetupList items={machine.setup} />
          </section>
        ) : null}

        {projectsHere.length > 0 && onOpenProject ? (
          <section aria-label="项目" className="flex flex-col gap-1.5">
            <SectionHeader title="项目" inset />
            <div className="rounded-lg bg-surface-sunken py-1">
              <ul className="flex flex-col gap-0.5">
                {projectsHere.map((p) => {
                  const dir = p.locations.find((l) => l.machineName === name)?.dir;
                  return (
                    <li key={p.id}>
                      <ListRow
                        look="inset"
                        avatar={<ProjectAvatar project={p.name} projectId={p.id} repoAvatar={p.repoAvatar} size="sm" />}
                        title={p.name}
                        subtitle={dir ? <span className="font-mono text-tertiary">{dir}</span> : undefined}
                        chevron
                        label={`打开项目 ${p.name}`}
                        onOpen={() => onOpenProject(p.id)}
                      />
                    </li>
                  );
                })}
              </ul>
            </div>
          </section>
        ) : null}

        {boardsHere.length > 0 && onOpenBoard ? (
          <section aria-label="看板" className="flex flex-col gap-1.5">
            <SectionHeader title="看板" inset />
            <div className="rounded-lg bg-surface-sunken py-1">
              <ul className="flex flex-col gap-0.5">
                {boardsHere.map((board) => (
                  <li key={board.id}>
                    <BoardEntryRow board={board} onOpen={onOpenBoard} />
                  </li>
                ))}
              </ul>
            </div>
          </section>
        ) : null}

        {here.length === 0 && boardsHere.length === 0 ? <EmptyState icon={ComputerIcon} title="这台电脑上没有工作中的会话" /> : null}
        <SessionGroup title="Keeper" sessions={here.filter((s) => s.role === "keeper")} {...shared} />
        <SessionGroup title="Leader" sessions={here.filter((s) => s.role === "leader")} {...shared} />
        <SessionGroup title="其他会话" sessions={here.filter((s) => s.role === "solo")} {...shared} />
        <HiddenSessionsLine sessions={hiddenHere} />
      </div>
    </SubPage>
  );
}
