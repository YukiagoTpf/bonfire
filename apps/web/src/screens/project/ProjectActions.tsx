import { useId, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { NAMES } from "@/model/names";
import { isListed, projectKeepers, sessionName, sessionProjectKey } from "@/model/selectors";
import { failureText } from "@/model/transport";
import type { ProjectView, SessionView as Session } from "@/model/types";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Disclosure } from "@/ui/Disclosure";
import { Field } from "@/ui/Field";
import { Input } from "@/ui/Input";
import { ListRow } from "@/ui/ListRow";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";

import { LeaderRow, SmithRow, SoloRow, type AskControls } from "../main/layoutH/rows";
import type { OpenSession } from "../main/parts";

const NAME_MAX = 128;

/** Rename canonical project sheet (owner only, docs/layout.md §12.7). */
export function RenameProjectSheet({
  project,
  open,
  onOpenChange,
}: {
  project: ProjectView;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const announce = useAnnounce();
  const inputId = useId();
  const [name, setName] = useState(project.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const trimmed = name.trim();
  const len = [...trimmed].length;
  const valid = len >= 1 && len <= NAME_MAX;

  const submit = async () => {
    if (busy || !valid) return;
    if (!hub.hub.connected) {
      setError("现在离线，连上 Firelink 后再改名");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await transport.renameProject(project.id, trimmed);
      announce(`项目已改名为 ${trimmed}`);
      onOpenChange(false);
    } catch (e: unknown) {
      setError(failureText("没改名成", e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }} title="改项目名">
      <div className="flex flex-col gap-4">
        <Field
          id={inputId}
          label="项目名字"
          error={len > NAME_MAX ? `项目名最多 ${NAME_MAX} 字` : undefined}
          disabled={busy}
        >
          <Input
            type="text"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              if (error) setError(null);
            }}
            placeholder="输入新的项目名"
          />
        </Field>
        {error ? (
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        ) : null}
        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" disabled={busy} onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button variant="primary" busy={busy} disabled={!valid || !hub.hub.connected} onClick={() => void submit()}>
            保存项目名
          </Button>
        </div>
      </div>
    </Sheet>
  );
}

const byStart = (a: Session, b: Session) => a.startedAt - b.startedAt || a.id.localeCompare(b.id);
const live = (s: Session) => isListed(s) && s.role !== "worker" && s.role !== "super";

/** Sessions tab for Layout H ProjectPage (Smith, Leaders, Solo, Ended). */
export function ProjectSessionsTab({
  project,
  asks,
  onOpen,
}: {
  project: ProjectView;
  asks: AskControls;
  onOpen: OpenSession;
}) {
  const hub = useHub();
  const [dispatchTo, setDispatchTo] = useState<string | null>(null);
  const keepers = projectKeepers(hub, project.id);
  const mine = hub.sessions.filter((s) => sessionProjectKey(hub, s) === project.id);
  const leaders = mine.filter((s) => s.role === "leader" && live(s)).sort(byStart);
  const solo = mine.filter((s) => s.role === "solo" && live(s)).sort(byStart);
  const ended = mine.filter((s) => s.role !== "worker" && s.role !== "super" && s.ended).sort((a, b) => b.updatedAt - a.updatedAt);

  return (
    <div className="flex flex-col gap-6">
      {keepers.length > 0 ? (
        <Card padding="none">
          <ul className="divide-y divide-border">
            {keepers.map((k) => (
              <li key={k.id}>
                <SmithRow
                  keeper={k}
                  asks={asks}
                  onOpen={onOpen}
                  dispatching={dispatchTo === k.id}
                  onDispatch={(on) => setDispatchTo(on ? k.id : null)}
                />
              </li>
            ))}
          </ul>
        </Card>
      ) : (
        <p className="px-1 text-sm text-secondary">{`还没有 ${NAMES.keeper(project.name)}。派活给它时会开一个。`}</p>
      )}

      {leaders.length > 0 ? (
        <section aria-label="Leader" className="flex flex-col gap-2">
          <SectionHeader inset title="Leader" />
          <Card padding="none">
            <ul className="divide-y divide-border">
              {leaders.map((l) => (
                <li key={l.id}>
                  <LeaderRow leader={l} asks={asks} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </Card>
        </section>
      ) : null}

      {solo.length > 0 ? (
        <section aria-label="独行" className="flex flex-col gap-2">
          <SectionHeader inset title="独行" />
          <Card padding="none">
            <ul className="divide-y divide-border">
              {solo.map((s) => (
                <li key={s.id}>
                  <SoloRow session={s} asks={asks} onOpen={onOpen} />
                </li>
              ))}
            </ul>
          </Card>
        </section>
      ) : null}

      <EndedSessionsDisclosure sessions={ended} onOpen={onOpen} />
    </div>
  );
}

/** Ended sessions folded at bottom of ProjectPage (Layout H 「会话」 and Layout I 「项目」 tab). */
export function EndedSessionsDisclosure({ sessions, onOpen }: { sessions: readonly Session[]; onOpen: OpenSession }) {
  if (sessions.length === 0) return null;
  return (
    <Disclosure summary={<span>{`已完成 ${sessions.length} 个`}</span>}>
      <Card padding="none">
        <ul aria-label="已结束的会话" className="divide-y divide-border">
          {sessions.map((s) => (
            <li key={s.id}>
              <ListRow
                title={sessionName(s)}
                subtitle={s.brief?.outcome || s.machine}
                chevron
                label={`已结束会话 ${sessionName(s)}`}
                onOpen={() => onOpen(s.id)}
              />
            </li>
          ))}
        </ul>
      </Card>
    </Disclosure>
  );
}
