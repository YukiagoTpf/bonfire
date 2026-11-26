import { useRef, useState } from "react";

import { useHold, useSteadyList } from "@/app/useSteadyList";
import { keeperRow } from "@/model/cards";
import { useHub, useTransport } from "@/model/hub";
import type { SessionView as Session } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { cn } from "@/ui/cn";
import { Composer } from "@/ui/Composer";
import { Disclosure } from "@/ui/Disclosure";
import { LineInput } from "@/ui/LineInput";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";

import { WaitingCard } from "../../cards/WaitingCard";
import { SessionRow, type OpenSession } from "../parts";
import { LeaderLine } from "./LeaderLine";
import type { RepoPage } from "./model";
import { moveFocusOn, openTarget, useWaiting } from "./useWaiting";

/**
 * One Keeper's page (19-claude P3): its own row on top, then what waits on
 * the user in this repo, answered right there, then its Leaders, one row
 * each, then the repo's solo sessions folded. The phone pages through
 * these; the Fold shows one on its left half.
 */
export function RepoPageBody({
  page,
  selectedId,
  onOpen,
  active,
}: {
  page: RepoPage;
  selectedId?: string;
  onOpen: OpenSession;
  /** The page on screen: only it reads out new 等你 (the others are inert). */
  active: boolean;
}) {
  const hub = useHub();
  const root = useRef<HTMLDivElement>(null);
  const { held, bind } = useHold();
  const { shown: waiting, dataFor, answerOn } = useWaiting(page.waiting, held, "repo", (id) => moveFocusOn(root.current, id), active);
  const leaders = useSteadyList(page.leaders, (l) => l.id, held);
  const keeper = page.keeper;
  const row = keeper ? keeperRow(hub, keeper) : undefined;
  const nothing = waiting.length === 0 && page.leaders.length === 0 && page.solo.length === 0;

  return (
    <div ref={root} {...bind} className="flex min-h-full flex-col pb-4">
      {keeper && row ? (
        <ListRow
          size="lg"
          avatar={<ProjectAvatar project={page.project} />}
          title={row.name}
          qualifier={row.where}
          subtitle={row.state.text + (row.state.detail ? ` · ${row.state.detail}` : "")}
          detail={row.words || undefined}
          tone={row.state.tone}
          selected={selectedId === keeper.id}
          label={`${row.name}${row.where ? ` · ${row.where}` : ""}，${row.state.text}`}
          onOpen={() => onOpen(keeper.id)}
        />
      ) : (
        <ListRow size="lg" avatar={<ProjectAvatar project={page.project} />} title={page.project} subtitle="还没有 Keeper" label={`${page.project}，还没有 Keeper`} onOpen={() => {}} />
      )}

      {waiting.length ? (
        <section aria-label={`${page.project} 等你`} className="flex flex-col gap-3 px-3">
          <SectionHeader inset title="等你" count={waiting.length} />
          {waiting.map((s) => {
            const data = dataFor(s);
            return (
              <div key={s.id} data-waiting={s.id}>
                <WaitingCard data={data} selected={s.id === selectedId} onOpen={() => onOpen(openTarget(hub, s))} onAnswer={answerOn(s, data)} />
              </div>
            );
          })}
        </section>
      ) : null}

      {leaders.length ? (
        <section aria-label={`${page.project} 的 Leader`} data-after-waiting="" className="flex flex-col">
          <SectionHeader title="Leader" count={leaders.length} />
          <ul className="flex flex-col">
            {leaders.map((l) => (
              <li key={l.id}>
                <LeaderLine leader={l} selected={l.id === selectedId} onOpen={() => onOpen(l.id)} />
              </li>
            ))}
          </ul>
        </section>
      ) : null}

      {page.solo.length ? <SoloFold solo={page.solo} selectedId={selectedId} onOpen={onOpen} /> : null}

      {nothing ? <p className="px-4 pt-4 text-sm text-secondary">没有在跑的 Leader，也没有等你的。在下面跟它说一件事。</p> : null}
    </div>
  );
}

function SoloFold({ solo, selectedId, onOpen }: { solo: Session[]; selectedId?: string; onOpen: OpenSession }) {
  return (
    <div className="px-2 pt-3">
      <Disclosure summary={<span>独行 · {solo.length} 个会话</span>}>
        <ul className="-mx-2">
          {solo.map((s) => (
            <li key={s.id}>
              <SessionRow session={s} selected={s.id === selectedId} onOpen={onOpen} omitProject />
            </li>
          ))}
        </ul>
      </Disclosure>
    </div>
  );
}

/**
 * The input at the bottom of a repo page: talk to this Keeper (19-claude
 * P3). Sending stays on the page and says where it went, with a way to
 * look (agy note 6, as for F): the user may be clearing 等你 or sending
 * to several repos in a row. Drafts are kept per repo by the caller.
 */
export function KeeperInput({
  page,
  draft,
  onDraft,
  onOpen,
  short,
  line = false,
}: {
  page: RepoPage;
  draft: string;
  onDraft: (text: string) => void;
  onOpen: OpenSession;
  short: boolean;
  /** One light line instead of the composer: beside a session whose send button is the screen's one solid button (1.6). */
  line?: boolean;
}) {
  const transport = useTransport();
  const [sent, setSent] = useState<{ key: string; ok: boolean; text: string } | null>(null);
  const name = `${page.project} Keeper`;
  const notice =
    sent && sent.key === page.key ? (
      sent.ok ? (
        <Notice tone="done" onDismiss={() => setSent(null)} onOpen={page.keeper ? () => page.keeper && onOpen(page.keeper.id) : undefined}>
          已发给 {name}
        </Notice>
      ) : (
        <Notice tone="error" onDismiss={() => setSent(null)}>
          {sent.text}
        </Notice>
      )
    ) : null;
  const send = (text: string) => {
    const key = page.key;
    transport.askKeeper(page.project, text).then(
      () => setSent({ key, ok: true, text }),
      (e: unknown) => {
        onDraft(text);
        setSent({ key, ok: false, text: `没发出去：${e instanceof Error ? e.message : String(e)}` });
      },
    );
  };
  return (
    <div className={cn("border-t border-border bg-bg px-3", short ? "pt-1.5 pb-2" : "pt-2 pb-3")}>
      {line ? (
        <div className="flex flex-col gap-1.5">
          {notice}
          <LineInput value={draft} onChange={onDraft} placeholder={`跟 ${name} 说`} sendLabel={`发给 ${name}`} onSend={send} />
        </div>
      ) : (
        <Composer value={draft} onChange={onDraft} placeholder={`跟 ${name} 说`} sendLabel={`发给 ${name}`} notice={notice} onSend={send} />
      )}
    </div>
  );
}
