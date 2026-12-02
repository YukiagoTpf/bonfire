import { useState } from "react";

import { useTransport } from "@/model/hub";
import { cleanSessionTitle, sessionActions } from "@/model/sessionActions";
import { failureText, MaybeDoneError } from "@/model/transport";
import type { HubSnapshot, SessionView } from "@/model/types";
import { Button } from "@/ui/Button";
import { Field } from "@/ui/Field";
import { ArchiveIcon, MuteIcon, RenameIcon, UnarchiveIcon, UnmuteIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { MenuItem } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";

type SessionNotify = (notice: { tone: NoticeTone; text: string }) => void;

function useSessionActionTask(
  hub: HubSnapshot["hub"],
  session: SessionView | undefined,
  notify: SessionNotify,
) {
  const transport = useTransport();
  const [busy, setBusy] = useState<{ id: string }>();
  const id = session?.id;
  const busyHere = Boolean(id && busy?.id === id);
  const disabled = !hub.connected || busyHere;

  async function run(action: () => Promise<void>, errorLabel: string, done: string, progress?: string) {
    if (!id || disabled) return;
    const task = { id };
    setBusy(task);
    if (progress) notify({ tone: "progress", text: progress });
    try {
      await action();
      notify({ tone: "done", text: done });
    } catch (error) {
      notify({ tone: "error", text: failureText(errorLabel, error) });
    } finally {
      setBusy((now) => (now === task ? undefined : now));
    }
  }

  return { transport, busyHere, disabled, run };
}

export function useSessionCompact(
  hub: HubSnapshot["hub"],
  session: SessionView | undefined,
  notify: SessionNotify,
) {
  const { transport, busyHere, disabled, run } = useSessionActionTask(hub, session, notify);
  if (!session) return { canCompact: false, compactDisabled: true, compacting: false, onCompact: () => {} };
  const { id } = session;
  const actions = sessionActions(hub, session);
  return {
    canCompact: actions.compact,
    compactDisabled: disabled || actions.compactBusy,
    compacting: busyHere || actions.compactBusy,
    onCompact: () => {
      void run(() => transport.compactSession(id), "上下文没压缩", "已发出压缩请求", "正在压缩上下文…");
    },
  };
}

export function useSessionMenuActions(
  hub: HubSnapshot["hub"],
  session: SessionView | undefined,
  notify: SessionNotify,
) {
  const { transport, disabled, run } = useSessionActionTask(hub, session, notify);
  const [renameId, setRenameId] = useState<string>();
  if (!session) return { items: null, hasItems: false, sheet: null };
  const { id, muted, archived } = session;
  const actions = sessionActions(hub, session);
  const hasItems = Boolean(actions.rename || actions.organize);

  return {
    hasItems,
    items: hasItems ? (
      <>
        {actions.rename ? <MenuItem icon={RenameIcon} disabled={disabled} onSelect={() => setRenameId(id)}>改名字</MenuItem> : null}
        {actions.organize ? (
          <>
            <MenuItem
              icon={muted ? UnmuteIcon : MuteIcon}
              disabled={disabled}
              onSelect={() => void run(() => transport.setSessionMuted(id, !muted), muted ? "没取消静音" : "没静音", muted ? "已取消静音" : "已静音")}
            >
              {muted ? "取消静音" : "静音"}
            </MenuItem>
            <MenuItem
              icon={archived ? UnarchiveIcon : ArchiveIcon}
              disabled={disabled}
              onSelect={() => void run(() => transport.archiveSession(id, !archived), archived ? "没取消归档" : "没归档", archived ? "已取消归档" : "已归档")}
            >
              {archived ? "取消归档" : "归档"}
            </MenuItem>
          </>
        ) : null}
      </>
    ) : null,
    sheet: renameId === id && actions.rename ? <SessionTitleSheet key={id} session={session} onClose={() => setRenameId(undefined)} /> : null,
  };
}

export function SessionTitleSheet({ session, onClose }: { session: SessionView; onClose: () => void }) {
  const transport = useTransport();
  const original = session.agentTitle ?? (session.titleByUser ? "" : session.title);
  const shown = session.titleByUser ? session.title : original;
  const [title, setTitle] = useState(shown);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [uncertain, setUncertain] = useState(false);
  const invalid = [...cleanSessionTitle(title)].length > 100;

  async function save(value: string) {
    if (busy || uncertain) return;
    const clean = cleanSessionTitle(value);
    if (clean === shown || (!clean && !session.titleByUser)) { onClose(); return; }
    if ([...clean].length > 100) return;
    setBusy(true);
    setError("");
    try {
      await transport.setSessionTitle(session.id, clean);
      onClose();
    } catch (reason) {
      setUncertain(reason instanceof MaybeDoneError);
      setError(failureText("名字没改成", reason));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet open title="改名字" onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <form className="flex flex-col gap-4" onSubmit={(event) => { event.preventDefault(); void save(title); }}>
        <Field label="名字" disabled={busy || uncertain} description="自己起的名字会同步到这台 Firelink 上的其他设备。" error={invalid ? "名字最长 100 个字" : undefined}>
          <Input value={title} placeholder={original || "名字"} onChange={(event) => setTitle(event.target.value)} />
        </Field>
        {session.titleByUser && original ? <p className="break-words text-sm text-secondary">{`Agent 的标题：${original}`}</p> : null}
        {error ? <Notice tone="error">{error}</Notice> : null}
        <div className="flex flex-wrap justify-end gap-2">
          {session.titleByUser ? <Button disabled={busy || uncertain} onClick={() => void save("")}>用 Agent 的标题</Button> : null}
          <Button variant="primary" type="submit" busy={busy} disabled={invalid || busy || uncertain}>保存</Button>
        </div>
      </form>
    </Sheet>
  );
}
