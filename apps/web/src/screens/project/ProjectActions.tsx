import { useId, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { NAMES } from "@/model/names";
import { isListed, projectKeepers, sessionName, sessionProjectKey } from "@/model/selectors";
import { failureText } from "@/model/transport";
import type { ProjectView, SessionView as Session } from "@/model/types";
import { ProjectAvatar } from "@/ui/Avatar";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Disclosure } from "@/ui/Disclosure";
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
        <div className="flex flex-col gap-1.5">
          <label htmlFor={inputId} className="text-xs text-secondary">
            项目名字
          </label>
          <input
            id={inputId}
            type="text"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              if (error) setError(null);
            }}
            placeholder="输入新的项目名"
            className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm text-text outline-none placeholder:text-tertiary focus:border-focus"
          />
          {len > NAME_MAX ? <p className="text-xs text-danger">项目名最多 {NAME_MAX} 字</p> : null}
        </div>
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

/** Merge source project into another canonical project on this hub (owner only, docs/layout.md §12.7). */
export function MergeProjectSheet({
  source,
  open,
  onOpenChange,
  onMerged,
}: {
  source: ProjectView;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onMerged: (targetId: string, targetName: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [target, setTarget] = useState<ProjectView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const candidates = hub.projects.filter((p) => p.id !== source.id);

  const runMerge = async () => {
    if (!target) return;
    setError(null);
    try {
      const merged = await transport.mergeProjects(source.id, target.id);
      onOpenChange(false);
      onMerged(merged.id, merged.name);
    } catch (e: unknown) {
      setError(failureText("没合并成", e));
    }
  };

  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange} title="合并到别的项目">
        <div className="flex flex-col gap-3">
          <p className="text-sm text-secondary">{`选一个目标项目，把「${source.name}」的流水、沉淀、任务、会话和目录合并过去。`}</p>
          {error ? (
            <Notice tone="error" onDismiss={() => setError(null)}>
              {error}
            </Notice>
          ) : null}
          {candidates.length === 0 ? (
            <p className="text-sm text-secondary">本 Firelink 上没有别的可合并项目。</p>
          ) : (
            <Card padding="none">
              <ul className="divide-y divide-border">
                {candidates.map((p) => (
                  <li key={p.id}>
                    <ListRow
                      avatar={<ProjectAvatar project={p.name} projectId={p.id} repoAvatar={p.repoAvatar} size="sm" />}
                      title={p.name}
                      subtitle={p.machines.length > 0 ? p.machines.join(" · ") : undefined}
                      chevron
                      label={`合并到 ${p.name}`}
                      onOpen={() => setTarget(p)}
                    />
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </div>
      </Sheet>
      <ConfirmDialog
        open={Boolean(target)}
        onOpenChange={(next) => {
          if (!next) setTarget(null);
        }}
        title={target ? `把「${source.name}」合并到「${target.name}」？` : "合并项目"}
        description="流水、沉淀、任务、会话和目录都会搬过去，合并后不能撤销。"
        confirmLabel="合并项目"
        onConfirm={runMerge}
      />
    </>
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
    <div className="flex flex-col gap-3">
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
