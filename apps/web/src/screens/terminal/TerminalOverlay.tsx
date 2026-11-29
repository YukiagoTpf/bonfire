import { createContext, lazy, Suspense, use, useEffect, useRef, useState, type ReactNode } from "react";

import { useTransport } from "@/model/hub";
import { failureText } from "@/model/transport";
import type { SessionView } from "@/model/types";
import { BackIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import type { NoticeTone } from "@/ui/Notice";

import { Layer } from "../main/layoutH/Layer";

const TerminalPage = lazy(() => import("./TerminalPage"));
const OpenTerminal = createContext<((session: SessionView) => void) | null>(null);

/** Leave the conversation mounted so returning keeps its draft and scroll. */
export function TerminalOverlay({ children, initial }: { children?: ReactNode; initial?: SessionView }) {
  const [terminal, setTerminal] = useState(initial);
  const overlay = useRef<HTMLDialogElement>(null);
  const from = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (terminal) {
      const dialog = overlay.current;
      if (dialog && !dialog.open) dialog.showModal();
    }
    else from.current?.focus();
  }, [terminal]);
  const close = () => setTerminal(undefined);
  return (
    <OpenTerminal value={(session) => {
      from.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      setTerminal(session);
    }}>
      {children ? <Layer hidden={!!terminal}>{children}</Layer> : null}
      {terminal ? (
        <dialog ref={overlay} aria-label="终端" onCancel={(event) => event.preventDefault()} className="fixed inset-0 m-0 h-full max-h-none w-full max-w-none bg-bg p-0 outline-none">
          <Suspense fallback={
            <div className="flex h-full items-start gap-2 bg-bg p-2">
              <IconButton icon={BackIcon} label="回到会话" onClick={close} />
              <output className="py-2 text-sm text-secondary">正在打开终端</output>
            </div>
          }>
            <TerminalPage key={terminal.id} session={terminal} onBack={close} />
          </Suspense>
        </dialog>
      ) : null}
    </OpenTerminal>
  );
}

export function useTerminalActions(session: SessionView | undefined, note: (tone: NoticeTone, text: string) => void) {
  const transport = useTransport();
  const open = use(OpenTerminal);
  const pending = useRef(false);
  const [busy, setBusy] = useState(false);
  const access = session && !session.ended ? transport.terminalAccess(session.id) : undefined;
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
    focus: access?.focus ? focus : undefined,
    busy,
  };
}
