import { FitAddon } from "@xterm/addon-fit";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { use, useEffect, useRef, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useNames } from "@/model/names";
import type { TerminalConnection, TerminalFrame, TerminalSize, TerminalStatus } from "@/model/terminal";
import { failureText } from "@/model/transport";
import type { SessionView } from "@/model/types";
import { Badge, type BadgeTone } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { BackIcon, ComputerIcon, MoreIcon, ReleaseTerminalIcon, RetryIcon, TakeTerminalIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Menu, MenuItem } from "@/ui/Menu";
import { Notice, type NoticeTone } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { WorkspaceVisible } from "@/ui/paneVisible";

import { useTerminalActions } from "./TerminalOverlay";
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

const MODE_BADGE: Record<TerminalStatus["mode"], BadgeTone> = {
  connecting: "neutral",
  offline: "danger",
  mirror: "neutral",
  control: "info",
  busy: "warning",
  taken: "warning",
  unsupported: "neutral",
  ended: "neutral",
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
      if (status.reason === "pane_unverified") return "无法确认会话所在的窗格，终端已关闭。";
      if (status.reason === "terminal_input_failed") return "终端输入失败，连接已关闭。";
      if (status.reason === "lease_expired") return "连接超时，终端已关闭。";
      return "终端已结束。";
  }
}

function noticeToneFor(status: TerminalStatus): NoticeTone {
  if (status.error) return "error";
  if (status.mode === "busy" || status.mode === "taken" || status.mode === "offline") return "warning";
  return "info";
}

/** Converts a resolved CSS colour (`#rgb`, `#rrggbb`, `rgb(...)`) to `rgba(...)` for xterm. */
export function withAlpha(color: string | undefined, alpha: number): string | undefined {
  if (!color) return undefined;
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6})$/iu.exec(color);
  if (hex) {
    const raw = hex[1] ?? "";
    const full = raw.length === 3 ? raw.replace(/./gu, (c) => c + c) : raw;
    const r = Number.parseInt(full.slice(0, 2), 16);
    const g = Number.parseInt(full.slice(2, 4), 16);
    const b = Number.parseInt(full.slice(4, 6), 16);
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }
  const rgb = /^rgba?\(\s*(\d{1,3})[\s,]+(\d{1,3})[\s,]+(\d{1,3})/iu.exec(color);
  if (rgb) return `rgba(${rgb[1]}, ${rgb[2]}, ${rgb[3]}, ${alpha})`;
  return undefined;
}

/** Builds xterm's theme strictly from app CSS tokens so light and dark terminals match the app surface. */
export function buildTerminalTheme(readToken: (name: string) => string | undefined, dark: boolean): ITheme {
  const foreground = readToken("--text");
  const background = readToken("--surface-sunken");
  const focus = readToken("--focus");
  const selectionBackground = withAlpha(focus, 0.28);
  const selectionInactiveBackground = withAlpha(focus, 0.16);
  const ansi: ITheme = dark
    ? {
        black: readToken("--surface-raised"),
        red: readToken("--diff-removed"),
        green: readToken("--diff-added"),
        yellow: readToken("--warning"),
        blue: focus,
        magenta: readToken("--project-5"),
        cyan: readToken("--project-1"),
        white: readToken("--idle-text"),
        brightBlack: readToken("--offline-text"),
        brightRed: readToken("--danger"),
        brightGreen: readToken("--new-text"),
        brightYellow: readToken("--working-text"),
        brightBlue: readToken("--link"),
        brightMagenta: readToken("--project-6"),
        brightCyan: readToken("--project-1"),
        brightWhite: foreground,
      }
    : {
        black: foreground,
        red: readToken("--danger"),
        green: readToken("--diff-added"),
        yellow: readToken("--warning"),
        blue: readToken("--link"),
        magenta: readToken("--project-5"),
        cyan: readToken("--project-2"),
        white: readToken("--text-secondary"),
        brightBlack: readToken("--text-secondary"),
        brightRed: readToken("--diff-removed"),
        brightGreen: readToken("--new-text"),
        brightYellow: readToken("--working-text"),
        brightBlue: focus,
        brightMagenta: readToken("--project-6"),
        brightCyan: readToken("--project-1"),
        brightWhite: foreground,
      };
  return {
    foreground,
    background,
    cursor: foreground,
    cursorAccent: background,
    selectionBackground,
    selectionInactiveBackground,
    ...ansi,
  };
}

function isDarkTheme(): boolean {
  const theme = document.documentElement.dataset.theme;
  if (theme === "dark") return true;
  if (theme === "light") return false;
  return typeof window !== "undefined" && window.matchMedia("(prefers-color-scheme: dark)").matches;
}

function readTerminalTheme(element: HTMLElement): ITheme {
  const styles = getComputedStyle(element);
  return buildTerminalTheme((name) => {
    const value = styles.getPropertyValue(name).trim();
    return value || undefined;
  }, isDarkTheme());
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

function TouchKeyBar({ onKey, onPaste }: { onKey: (bytes: string) => void; onPaste: () => void }) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const [fade, setFade] = useState({ start: false, end: false });

  useEffect(() => {
    const wrap = wrapRef.current;
    if (!wrap) return;
    const target = wrap.querySelector("[data-base-ui-scroll-area-viewport]") ?? wrap.firstElementChild;
    if (!target) return;
    const sync = () => {
      const start = target.hasAttribute("data-overflow-x-start");
      const end = target.hasAttribute("data-overflow-x-end");
      setFade((prev) => (prev.start === start && prev.end === end ? prev : { start, end }));
    };
    sync();
    const observer = new MutationObserver(sync);
    observer.observe(target, { attributes: true, attributeFilter: ["data-overflow-x-start", "data-overflow-x-end"] });
    return () => observer.disconnect();
  }, []);

  return (
    <div ref={wrapRef} className="relative hidden shrink-0 border-t border-border bg-surface-sunken pointer-coarse:block">
      <div
        aria-hidden
        className={cn(
          "pointer-events-none absolute inset-y-0 left-0 z-10 w-6 bg-linear-to-r from-surface-sunken to-transparent transition-opacity duration-fast",
          fade.start ? "opacity-100" : "opacity-0",
        )}
      />
      <ScrollArea orientation="horizontal" aria-label="终端按键栏" className="max-w-full" viewportClassName="flex items-center">
        <div className="flex w-max items-center gap-1 px-2 py-1.5 sm:px-4">
          {KEYS.map((key) => (
            <Button key={key.text} size="sm" variant="ghost" aria-label={key.label} onClick={() => onKey(key.bytes)}>
              <span className="font-mono">{key.text}</span>
            </Button>
          ))}
          <Button size="sm" variant="ghost" onClick={onPaste}>
            粘贴
          </Button>
        </div>
      </ScrollArea>
      <div
        aria-hidden
        className={cn(
          "pointer-events-none absolute inset-y-0 right-0 z-10 w-6 bg-linear-to-l from-surface-sunken to-transparent transition-opacity duration-fast",
          fade.end ? "opacity-100" : "opacity-0",
        )}
      />
    </div>
  );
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
  const [hasFrame, setHasFrame] = useState(false);
  const [emptySettled, setEmptySettled] = useState(false);
  const [taking, setTaking] = useState(false);
  const [error, setError] = useState<string>();
  const [actionNotice, setActionNotice] = useState<{ tone: NoticeTone; text: string }>();
  const terminalActions = useTerminalActions(session, (tone, text) => setActionNotice({ tone, text }));
  const driving = status.mode === "control" && !!status.ready;

  useEffect(() => {
    const area = host.current;
    if (!area) return;
    const monoFont = getComputedStyle(area).fontFamily || getComputedStyle(area).getPropertyValue("--font-mono").trim();
    const terminal = new Terminal({
      disableStdin: true,
      cursorBlink: false,
      scrollback: 0,
      fontFamily: monoFont || undefined,
      fontSize: 13,
      theme: readTerminalTheme(area),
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

    const syncTheme = () => {
      terminal.options.theme = readTerminalTheme(area);
    };
    const themeObserver = new MutationObserver(syncTheme);
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    const scheme = window.matchMedia("(prefers-color-scheme: dark)");
    scheme.addEventListener("change", syncTheme);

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
        setHasFrame(true);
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
        if (!closed) {
          setEmptySettled(true);
          setStatus({ mode: "ended", reason: "session_gone", error: failureText("没连上终端", e) });
        }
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
      themeObserver.disconnect();
      scheme.removeEventListener("change", syncTheme);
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
    if (hasFrame) {
      setEmptySettled(false);
      return;
    }
    if (status.mode !== "ended" && status.mode !== "unsupported") {
      setEmptySettled(false);
      return;
    }
    const timer = setTimeout(() => setEmptySettled(true), 150);
    return () => clearTimeout(timer);
  }, [hasFrame, status.mode]);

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

  const retry = () => {
    setError(undefined);
    setActionNotice(undefined);
    connection.current?.retry();
  };

  const statusText = status.mode === "mirror" && status.driver ? `镜像 · ${status.driver} 在操作` : MODE[status.mode];
  const statusNote = terminalNotice(status);
  const canRetry = status.mode === "offline" || (status.mode === "ended" && status.reason !== "session_gone") || !!status.error;
  const showForce = access.control && status.mode === "busy";
  const showEmpty = !hasFrame && emptySettled && (status.mode === "ended" || status.mode === "unsupported");
  const showStatusBar = Boolean(actionNotice || error || (statusNote && !showEmpty) || showForce);
  const hasMore = Boolean(terminalActions.focus || canRetry);

  return (
    <section data-terminal-page="" aria-label="终端" className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex h-11 shrink-0 items-center gap-2 border-b border-border bg-bg px-2">
        <IconButton ref={back} icon={BackIcon} size="sm" variant="ghost" label="回到会话" noTooltip={docked} onClick={onBack} />
        <TerminalIcon aria-hidden className="hidden size-4 shrink-0 text-secondary sm:block" />
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <h1 className="min-w-0 truncate text-base font-medium text-text">{name}</h1>
          <Badge tone={MODE_BADGE[status.mode]} render={<output />}>
            {statusText}
          </Badge>
        </div>
        {driving ? (
          <IconButton icon={ReleaseTerminalIcon} label="交还终端" size="sm" onClick={() => connection.current?.release()} />
        ) : access.control && status.mode !== "busy" && status.mode !== "ended" && status.mode !== "unsupported" ? (
          <IconButton icon={TakeTerminalIcon} label="接管终端" size="sm" disabled={!status.ready} busy={taking} onClick={() => void take()} />
        ) : null}
        {hasMore ? (
          <Menu trigger={<IconButton icon={MoreIcon} size="sm" variant="ghost" label={`${name}的终端操作`} noTooltip />}>
            {terminalActions.focus ? (
              <MenuItem icon={ComputerIcon} disabled={terminalActions.busy} onSelect={() => void terminalActions.focus?.()}>
                回到电脑
              </MenuItem>
            ) : null}
            {canRetry ? (
              <MenuItem icon={RetryIcon} onSelect={retry}>
                重新连接终端
              </MenuItem>
            ) : null}
          </Menu>
        ) : null}
      </header>
      {showStatusBar ? (
        <div className="flex shrink-0 flex-col gap-2 bg-surface-sunken px-3 pt-3 sm:px-4">
          {actionNotice ? (
            <Notice tone={actionNotice.tone} onDismiss={() => setActionNotice(undefined)}>
              {actionNotice.text}
            </Notice>
          ) : null}
          {error ? (
            <Notice tone="error" onDismiss={() => setError(undefined)}>
              {error}
            </Notice>
          ) : null}
          {(statusNote && !showEmpty) || showForce ? (
            <div className="flex flex-wrap items-center gap-2">
              {statusNote && !showEmpty ? (
                <div className="min-w-0 flex-1">
                  <Notice
                    tone={noticeToneFor(status)}
                    onRetry={!showForce && canRetry ? retry : undefined}
                    retryText={!showForce && canRetry ? "重新连接终端" : undefined}
                  >
                    {statusNote}
                  </Notice>
                </div>
              ) : null}
              {showForce ? (
                <Button size="sm" variant="secondary" busy={taking} disabled={!status.ready} onClick={() => void take(true)}>
                  <TakeTerminalIcon aria-hidden />
                  强制接管终端
                </Button>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}
      <section aria-label="终端画面" data-terminal-grid="" className="relative min-h-0 flex-1 overflow-auto bg-surface-sunken p-3 sm:p-4">
        <div ref={host} className="h-full w-full font-mono" />
        {showEmpty ? (
          <div className="absolute inset-0 flex items-center justify-center bg-surface-sunken p-4">
            <EmptyState
              icon={TerminalIcon}
              title={MODE[status.mode]}
              detail={statusNote}
              action={
                canRetry ? (
                  <Button size="sm" variant="secondary" onClick={retry}>
                    重新连接终端
                  </Button>
                ) : undefined
              }
            />
          </div>
        ) : null}
      </section>
      {driving ? <TouchKeyBar onKey={(bytes) => connection.current?.input(bytes)} onPaste={() => void paste()} /> : null}
    </section>
  );
}
