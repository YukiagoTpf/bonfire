import { createContext, use, useEffect, useId, useRef, useState, type ReactNode } from "react";

import { useTransport } from "@/model/hub";
import { runsOnMachine, useLocalMachine } from "@/model/localMachine";
import { failureText } from "@/model/transport";
import type { SessionView } from "@/model/types";
import { useBackHandler } from "@/ui/back";
import { Button } from "@/ui/Button";
import { BackIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { lazyComponent } from "@/ui/lazyComponent";
import { Notice, type NoticeTone } from "@/ui/Notice";

import { Layer } from "../main/layoutH/Layer";

const terminalPage = lazyComponent<{ session: SessionView; docked: boolean; onBack: () => void }>(
  () => import("./TerminalPage"),
  ({ docked, onBack }) => (
    <div data-loading-chunk="terminal" className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex h-11 shrink-0 items-center gap-2 border-b border-border bg-bg px-2">
        <IconButton icon={BackIcon} size="sm" variant="ghost" label="回到会话" noTooltip={docked} onClick={onBack} />
        <span className="min-w-0 flex-1 truncate text-base font-medium text-text">终端</span>
      </header>
      <div className="min-h-0 flex-1 bg-surface-sunken p-3 sm:p-4">
        <Notice tone="progress" live={false}>正在打开终端</Notice>
      </div>
    </div>
  ),
  ({ onBack }, retry) => (
    <div className="flex h-full items-center justify-center bg-bg p-4">
      <div className="flex w-full max-w-md flex-col items-start gap-4">
        <Notice tone="error">终端没打开，网络可能断开或页面已更新。</Notice>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="secondary" onClick={retry}>
            重试
          </Button>
          <Button size="sm" variant="ghost" onClick={onBack}>
            回到会话
          </Button>
        </div>
      </div>
    </div>
  ),
);
const OpenTerminal = createContext<((session: SessionView) => void) | null>(null);
interface DockSelection {
  slot?: string;
  select: (slot: string) => void;
  initial?: SessionView;
}
const DockContext = createContext<DockSelection | null>(null);

/** The transport holds one terminal. Opening a dock supersedes any other dock. */
export function TerminalDockProvider({ children, initial }: { children: ReactNode; initial?: SessionView }) {
  const [slot, select] = useState<string>();
  return <DockContext value={{ slot, select, initial }}>{children}</DockContext>;
}

export function TerminalDock({ children, sessionId }: { children: ReactNode; sessionId?: string }) {
  const dock = use(DockContext);
  const initial = dock?.initial?.id === sessionId ? dock?.initial : undefined;
  return <TerminalOverlay initial={initial} dock={dock}>{children}</TerminalOverlay>;
}

/** Leave the conversation mounted so returning keeps its draft and scroll. */
export function TerminalOverlay({ children, initial, dock = null }: { children?: ReactNode; initial?: SessionView; dock?: DockSelection | null }) {
  const [terminal, setTerminal] = useState(initial);
  const slot = useId();
  const active = terminal && (!dock?.slot || dock.slot === slot) ? terminal : undefined;
  const overlay = useRef<HTMLDialogElement>(null);
  const pane = useRef<HTMLDivElement>(null);
  const from = useRef<HTMLElement | null>(null);
  const docked = !!dock;
  useEffect(() => {
    if (active && docked) pane.current?.querySelector<HTMLButtonElement>("button")?.focus();
    else if (active) {
      const dialog = overlay.current;
      if (dialog && !dialog.open) dialog.showModal();
    }
  }, [active, docked]);
  useEffect(() => {
    // Give a gallery pane opened by its initial state an owner as well.
    if (active && dock && !dock.slot) dock.select(slot);
  }, [active, dock, slot]);
  useEffect(() => {
    if (!terminal) from.current?.focus();
  }, [terminal]);
  const close = () => setTerminal(undefined);
  useBackHandler(Boolean(active && !docked), () => { close(); return true; });
  const TerminalPage = terminalPage.Component;
  const content = active ? <TerminalPage key={active.id} session={active} docked={docked} onBack={close} /> : null;
  const conversation = children ? <Layer hidden={!!active}>{children}</Layer> : null;
  return (
    <OpenTerminal value={(session) => {
      from.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      dock?.select(slot);
      setTerminal(session);
    }}>
      {docked ? (
        <div className="relative isolate h-full min-h-0 min-w-0">
          {conversation}
          {content ? <div ref={pane} className="absolute inset-0 z-10 overflow-hidden bg-bg motion-fade">{content}</div> : null}
        </div>
      ) : (
        <>
          {conversation}
          {content ? (
            <dialog ref={overlay} aria-label="终端" onCancel={(event) => event.preventDefault()} className="fixed inset-0 m-0 h-full max-h-none w-full max-w-none bg-bg p-0 outline-none motion-fade">
              {content}
            </dialog>
          ) : null}
        </>
      )}
    </OpenTerminal>
  );
}

export function useTerminalActions(session: SessionView | undefined, note: (tone: NoticeTone, text: string) => void) {
  const transport = useTransport();
  const open = use(OpenTerminal);
  const local = useLocalMachine();
  const identity = local?.identity;
  // A chained fleet prefixes each machine ID with its source hub ID (protocol 11.7).
  const localMachineId = identity && (identity.hubId === local?.spaceId ? identity.machineId : `${identity.hubId}:${identity.machineId}`);
  const onThisComputer = session && localMachineId && runsOnMachine(session.id, localMachineId);
  const pending = useRef(false);
  const [busy, setBusy] = useState(false);
  const access = session && !session.ended && !session.paneUnverified ? transport.terminalAccess(session.id) : undefined;
  const focus = async () => {
    if (!session || pending.current) return;
    pending.current = true;
    setBusy(true);
    try {
      const result = await transport.returnToComputer(session.id);
      const messages = [
        result.focused ? "电脑上已切到这个会话" : "已交回电脑",
        result.released ? "已交还终端" : "",
        result.handedBack ? `${result.handedBack} 个问题交回终端` : "",
      ];
      note("done", messages.filter(Boolean).join(" · "));
    } catch (e) {
      note("error", failureText("没切过去", e));
    } finally {
      pending.current = false;
      setBusy(false);
    }
  };
  return {
    open: access?.mirror && session && open ? () => open(session) : undefined,
    focus: access?.focus && !onThisComputer ? focus : undefined,
    busy,
  };
}
