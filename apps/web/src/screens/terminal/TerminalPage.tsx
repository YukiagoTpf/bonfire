import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { use, useEffect, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useNames } from "@/model/names";
import type { TerminalConnection, TerminalFrame, TerminalSize, TerminalStatus } from "@/model/terminal";
import { failureText } from "@/model/transport";
import type { SessionView } from "@/model/types";
import { Button } from "@/ui/Button";
import { BackIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { WorkspaceVisible } from "@/ui/paneVisible";

import "./terminal.css";

const KEYS = [
  { label: "退出键", text: "Esc", bytes: "\x1b" },
  { label: "制表键", text: "Tab", bytes: "\t" },
  { label: "上方向键", text: "↑", bytes: "\x1b[A" },
  { label: "下方向键", text: "↓", bytes: "\x1b[B" },
  { label: "左方向键", text: "←", bytes: "\x1b[D" },
  { label: "右方向键", text: "→", bytes: "\x1b[C" },
  { label: "中断键", text: "Ctrl+C", bytes: "\x03" },
] as const;

const MODE: Record<TerminalStatus["mode"], string> = {
  connecting: "正在连接终端",
  offline: "连接已断开",
  mirror: "镜像",
  control: "接管中",
  busy: "镜像 · 电脑上有程序占着",
  taken: "镜像 · 接管已结束",
  unsupported: "终端流不可用",
  ended: "终端已结束",
};

function terminalNotice(status: TerminalStatus) {
  if (status.error) return status.error;
  switch (status.mode) {
    case "busy":
      return "电脑上有程序占着这个终端。现在是镜像。";
    case "taken":
      return status.reason === "program" ? "电脑上的程序接管了终端。" : status.driver ? `${status.driver} 接管了终端。` : "另一台设备接管了终端。";
    case "unsupported":
      return "这台电脑上的 herdr 不支持终端流。";
    case "offline":
      return "连不上 Firelink，正在重连。连上后会继续镜像。";
    case "ended":
      if (status.reason === "session_gone") return "会话已经不在了。";
      if (status.reason === "env_offline") return "那台电脑离线了。";
      if (status.reason === "lease_expired") return "连接超时，终端已关闭。";
      return "终端已结束。";
  }
}

/** herdr sends grid drawings. Host queries must not generate new pane input. */
function disableHostReplies(terminal: Terminal) {
  for (const id of [{ final: "c" }, { prefix: ">", final: "c" }, { final: "n" }, { prefix: "?", final: "n" },
    { intermediates: "$", final: "p" }, { prefix: "?", intermediates: "$", final: "p" }, { final: "t" }]) {
    terminal.parser.registerCsiHandler(id, () => true);
  }
  terminal.parser.registerDcsHandler({ intermediates: "$", final: "q" }, () => true);
  // No clipboard, palette queries, or terminal-controlled hyperlinks.
  for (const id of [4, 8, 10, 11, 12, 52]) terminal.parser.registerOscHandler(id, () => true);
  // Focus and mouse reports would go back to the pane rather than draw a cell.
  const reports = new Set([9, 1000, 1002, 1003, 1004, 1005, 1006, 1015, 1016]);
  terminal.parser.registerCsiHandler({ prefix: "?", final: "h" }, (params) => params.some((param) => typeof param === "number" && reports.has(param)));
}

function measure(addon: FitAddon | null): TerminalSize | undefined {
  const size = addon?.proposeDimensions();
  if (!size || !Number.isFinite(size.cols) || !Number.isFinite(size.rows)) return undefined;
  return { cols: Math.max(2, Math.min(500, size.cols)), rows: Math.max(1, Math.min(200, size.rows)) };
}

export default function TerminalPage({ session, docked, onBack }: { session: SessionView; docked: boolean; onBack: () => void }) {
  useHub(); // Access may change when the connection comes back.
  const transport = useTransport();
  const access = transport.terminalAccess(session.id);
  const name = useNames().session(session);
  const host = useRef<HTMLDivElement>(null);
  const back = useRef<HTMLButtonElement>(null);
  const xterm = useRef<Terminal | null>(null);
  const connection = useRef<TerminalConnection | null>(null);
  const fit = useRef<FitAddon | null>(null);
  const workspaceVisible = use(WorkspaceVisible);
  const [status, setStatus] = useState<TerminalStatus>({ mode: "connecting" });
  const [taking, setTaking] = useState(false);
  const [error, setError] = useState<string>();
  const driving = status.mode === "control" && !!status.ready;

  useEffect(() => {
    const area = host.current;
    if (!area) return;
    const terminal = new Terminal({
      disableStdin: true,
      cursorBlink: false,
      scrollback: 0,
      fontFamily: "ui-monospace, SFMono-Regular, Consolas, monospace",
      fontSize: 13,
      theme: { background: "#12151b", foreground: "#e6ebf2", cursor: "#dce5f1" },
    });
    const addon = new FitAddon();
    terminal.loadAddon(addon);
    disableHostReplies(terminal);
    terminal.open(area);
    terminal.textarea?.setAttribute("aria-label", "终端输入");
    if (terminal.textarea) {
      terminal.textarea.tabIndex = -1;
      terminal.textarea.readOnly = true;
    }
    terminal.attachCustomKeyEventHandler((event) => {
      if (event.key !== "Escape" || !event.shiftKey) return true;
      if (event.type === "keydown") {
        event.preventDefault();
        back.current?.focus();
      }
      return false;
    });
    xterm.current = terminal;
    fit.current = addon;

    let closed = false;
    let writing = false;
    let queuedBytes = 0;
    const frames: (TerminalFrame | null)[] = [];
    const flush = () => {
      if (closed || writing || !frames.length) return;
      const frame = frames.shift();
      if (!frame) {
        terminal.reset();
        flush();
        return;
      }
      queuedBytes -= frame.data.length;
      if (frame.full) {
        terminal.reset();
        terminal.resize(frame.cols, frame.rows);
      }
      writing = true;
      terminal.write(frame.data, () => {
        if (closed) return;
        writing = false;
        area.dataset.terminalFrame = "ready";
        flush();
      });
    };
    try {
      connection.current = transport.openTerminal(session.id, {
        status: (state) => {
          terminal.options.disableStdin = state.mode !== "control" || !state.ready;
          if (terminal.textarea) {
            terminal.textarea.readOnly = terminal.options.disableStdin;
            terminal.textarea.tabIndex = terminal.options.disableStdin ? -1 : 0;
          }
          setStatus(state);
        },
        reset: () => {
          frames.length = 0;
          queuedBytes = 0;
          frames.push(null);
          flush();
        },
        frame: (frame) => {
          if (queuedBytes + frame.data.length > 4 * 1024 * 1024 || frames.length >= 512) {
            connection.current?.retry();
            return;
          }
          queuedBytes += frame.data.length;
          frames.push(frame);
          flush();
        },
      });
    } catch (e) {
      queueMicrotask(() => {
        if (!closed) setStatus({ mode: "ended", reason: "session_gone", error: failureText("没连上终端", e) });
      });
    }
    const input = terminal.onData((data) => connection.current?.input(data));
    const resize = new ResizeObserver(() => {
      const size = measure(addon);
      if (size) connection.current?.resize(size);
    });
    resize.observe(area);
    const onWheel = (event: WheelEvent) => {
      if (terminal.options.disableStdin || event.shiftKey || !event.deltaY) return;
      event.preventDefault();
      connection.current?.scroll(Math.sign(event.deltaY) * 3);
    };
    area.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      closed = true;
      area.removeEventListener("wheel", onWheel);
      resize.disconnect();
      input.dispose();
      connection.current?.close();
      connection.current = null;
      fit.current = null;
      xterm.current = null;
      terminal.dispose();
    };
  }, [session.id, transport]);

  useEffect(() => {
    const onVisibility = () => connection.current?.visibility(workspaceVisible && document.visibilityState === "visible");
    document.addEventListener("visibilitychange", onVisibility);
    onVisibility();
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [workspaceVisible, session.id, transport]);

  async function take(force = false) {
    const size = measure(fit.current);
    if (!size || taking) return;
    setError(undefined);
    setTaking(true);
    try {
      await connection.current?.take(size, force);
    } catch (e) {
      setError(failureText("没接管成", e));
    } finally {
      setTaking(false);
    }
  }

  async function paste() {
    try {
      const terminal = xterm.current;
      if (terminal && !terminal.options.disableStdin) terminal.paste(await navigator.clipboard.readText());
    } catch {
      setError("读不到剪贴板，请在终端里用系统的粘贴功能");
    }
  }

  const notice = error ?? terminalNotice(status);
  const canRetry = status.mode === "offline" || status.mode === "ended" && status.reason !== "session_gone" || !!status.error;
  return (
    <section data-terminal-page="" aria-label="终端" className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex shrink-0 items-center gap-2 border-b border-border bg-surface px-2 py-2 sm:px-4">
        <IconButton ref={back} icon={BackIcon} label="回到会话" noTooltip={docked} onClick={onBack} />
        <TerminalIcon aria-hidden className="hidden size-4 shrink-0 text-secondary sm:block" />
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-sm font-medium text-text">{name}</h1>
          <output className="block truncate text-xs text-secondary">
            {status.mode === "mirror" && status.driver ? `镜像 · ${status.driver} 在操作` : MODE[status.mode]}
          </output>
        </div>
        {driving ? (
          <Button size="sm" onClick={() => connection.current?.release()}>交还终端</Button>
        ) : access.control && status.mode !== "busy" && status.mode !== "ended" && status.mode !== "unsupported" ? (
          <Button size="sm" disabled={!status.ready} busy={taking} onClick={() => void take()}>接管终端</Button>
        ) : null}
      </header>
      {notice || access.control && status.mode === "busy" ? (
        <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2">
          {notice ? <div className="min-w-0 flex-1"><Notice tone={error ? "error" : "warning"} onDismiss={error ? () => setError(undefined) : undefined}>{notice}</Notice></div> : null}
          {access.control && status.mode === "busy" ? (
            <Button size="sm" variant="secondary" busy={taking} disabled={!status.ready} onClick={() => void take(true)}>强制接管终端</Button>
          ) : canRetry ? (
            <Button size="sm" onClick={() => { setError(undefined); connection.current?.retry(); }}>重新连接终端</Button>
          ) : null}
        </div>
      ) : null}
      <section aria-label="终端画面" data-terminal-grid="" className="min-h-0 flex-1 overflow-auto p-3 sm:p-4">
        <div ref={host} className="h-full w-full font-mono" />
      </section>
      {driving ? (
        <div className="hidden shrink-0 flex-wrap items-center gap-1 border-t border-border bg-surface px-2 py-1.5 pointer-coarse:flex sm:px-4">
          {KEYS.map((key) => <Button key={key.text} size="sm" variant="ghost" aria-label={key.label} onClick={() => connection.current?.input(key.bytes)}>{key.text}</Button>)}
          <Button size="sm" variant="ghost" onClick={() => void paste()}>粘贴</Button>
        </div>
      ) : null}
    </section>
  );
}
