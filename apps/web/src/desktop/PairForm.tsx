import { useEffect, useId, useRef, useState, type ClipboardEvent, type FormEvent } from "react";

import { BonfireMark } from "@/ui/BonfireMark";
import { Button } from "@/ui/Button";
import { Disclosure } from "@/ui/Disclosure";
import { Field } from "@/ui/Field";
import { DoneIcon, PastePairingIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Notice } from "@/ui/Notice";
import { Separator } from "@/ui/Separator";
import { Spinner } from "@/ui/Spinner";

import type { DesktopBridge, PairInput, PairTarget, SignInTicket } from "./bridge";
import { parseInvite, readInvite } from "./pairing";

type Phase = "address" | "requesting" | "waiting" | "approved" | "denied" | "expired" | "retry" | "code";
const emptyInput: PairInput = { address: "", pin: "", code: "" };
const ticketSeconds = 300;

function reason(error: unknown, fallback: string) {
  return (error instanceof Error && error.message.split("Error: ").at(-1)) || fallback;
}

function validAddress(address: string) {
  if (!address || address.length > 2048) return false;
  try {
    const url = new URL(address.includes("://") ? address : `https://${address}`);
    return url.protocol === "https:" && !url.username && !url.password && url.pathname === "/" && !url.search && !url.hash;
  } catch {
    return false;
  }
}

function remaining(expiresAt: number) {
  return Math.min(ticketSeconds, Math.max(0, Math.ceil((expiresAt - Date.now()) / 1000)));
}

function Countdown({ expiresAt }: { expiresAt: number }) {
  const [seconds, setSeconds] = useState(() => remaining(expiresAt));
  useEffect(() => {
    const refresh = () => setSeconds(remaining(expiresAt));
    refresh();
    const timer = window.setInterval(refresh, 250);
    return () => window.clearInterval(timer);
  }, [expiresAt]);
  const time = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
  return (
    <div className="flex w-full flex-col gap-2">
      <div className="flex items-center justify-between gap-2 text-xs text-secondary tabular-nums">
        <span>{seconds ? "剩余时间" : "正在确认结果"}</span>
        <span role="timer">{time}</span>
      </div>
      <progress data-desktop-countdown="" aria-label="登录请求剩余时间" max={ticketSeconds} value={seconds} />
      <output className="sr-only" aria-live="polite">
        {seconds === 0 ? "正在确认登录结果" : seconds <= 30 ? "登录请求即将到期" : "正在等待手机批准，登录请求 5 分钟内有效"}
      </output>
    </div>
  );
}

/**
 * Desktop sign-in and Firelink pairing card (docs/desktop.md §2, §5; ui-guidelines 9.8).
 * Used standalone on the sunken window background and inside the 「添加 Firelink」 sheet.
 */
export function PairForm({ bridge, local, onDone, inSheet = false, prefill, scanQr }: {
  bridge: Pick<DesktopBridge, "pair"> & Partial<Pick<DesktopBridge, "startSignIn" | "waitForSignIn" | "cancelSignIn">>;
  local?: PairTarget;
  onDone?: () => void;
  inSheet?: boolean;
  prefill?: PairInput;
  scanQr?: () => Promise<string | null>;
}) {
  const codeOnly = !bridge.startSignIn;
  const [input, setInput] = useState<PairInput>(() => ({ ...emptyInput, ...local, ...prefill }));
  const [phase, setPhase] = useState<Phase>(codeOnly ? "code" : local ? "requesting" : "address");
  const [ticket, setTicket] = useState<SignInTicket>();
  const [message, setMessage] = useState("");
  const [addressError, setAddressError] = useState("");
  const [pinOpen, setPinOpen] = useState(() => Boolean(prefill?.pin || local?.pin));
  const [scanning, setScanning] = useState(false);
  const [pairing, setPairing] = useState(false);
  const [legacy, setLegacy] = useState(false);
  const autoStarted = useRef(false);
  const busy = useRef(false);
  const generation = useRef(0);
  const lastTarget = useRef<PairTarget | null>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const qrFileRef = useRef<HTMLInputElement>(null);
  const previousPhase = useRef(phase);
  const addressID = useId();
  const codeID = useId();

  const wait = async (next: SignInTicket, run: number) => {
    if (!bridge.waitForSignIn) return;
    try {
      const result = await bridge.waitForSignIn(next.id);
      if (generation.current !== run) return;
      setTicket(undefined);
      setPhase(result);
    } catch (error) {
      if (generation.current === run) setMessage(reason(error, "无法读取批准结果，请继续等待"));
    }
  };

  const start = async (target: PairTarget | null) => {
    if (!bridge.startSignIn || busy.current) return;
    busy.current = true;
    const run = ++generation.current;
    lastTarget.current = target;
    setPhase("requesting");
    setMessage("");
    setLegacy(false);
    try {
      const next = await bridge.startSignIn(target);
      if (generation.current !== run) return;
      if (!next) {
        setLegacy(true);
        setPhase("code");
        return;
      }
      setTicket({ ...next, expiresAt: next.expiresAt ?? Date.now() + ticketSeconds * 1000 });
      setPhase("waiting");
      void wait(next, run);
    } catch (error) {
      if (generation.current === run) {
        setMessage(reason(error, "无法申请登录，请重新申请"));
        setPhase(target ? "address" : "retry");
      }
    } finally {
      if (generation.current === run) busy.current = false;
    }
  };

  useEffect(() => {
    if (!codeOnly && local && !autoStarted.current) {
      autoStarted.current = true;
      void start(null);
    }
  });
  useEffect(() => {
    if (phase !== previousPhase.current && phase !== "code" && previousPhase.current !== "code") heading.current?.focus();
    if (phase === "code" && previousPhase.current !== "code" && previousPhase.current !== "address") {
      document.getElementById(codeID)?.querySelector("input")?.focus();
    }
    previousPhase.current = phase;
  }, [phase, codeID]);
  useEffect(() => {
    if (codeOnly || phase !== "approved" || !onDone) return;
    const closeWhenHidden = () => { if (document.hidden) onDone(); };
    // Clear the old pane even when Electron delays the visibility event.
    const timeout = window.setTimeout(onDone, 1500);
    document.addEventListener("visibilitychange", closeWhenHidden);
    closeWhenHidden();
    return () => {
      window.clearTimeout(timeout);
      document.removeEventListener("visibilitychange", closeWhenHidden);
    };
  }, [codeOnly, phase, onDone]);

  const useCode = () => {
    if (pairing) return;
    ++generation.current;
    busy.current = false;
    setMessage("");
    setAddressError("");
    setTicket(undefined);
    setLegacy(false);
    setPhase(phase === "code" ? "address" : "code");
    void bridge.cancelSignIn?.().catch(() => {});
  };

  const change = (key: keyof PairInput, value: string) => {
    if (key === "address") setAddressError("");
    setInput((current) => ({ ...current, [key]: value }));
  };

  const loadInvite = (invite: PairInput) => {
    setInput(invite);
    setPinOpen(Boolean(invite.pin));
    setMessage("");
    setAddressError("");
  };

  const pasteInvite = (event: ClipboardEvent<HTMLInputElement>) => {
    const pasted = event.clipboardData.getData("text");
    if (!pasted.trim().startsWith("bonfire:")) return;
    event.preventDefault();
    try {
      loadInvite(parseInvite(pasted));
    } catch {
      setMessage("配对链接无效，请重新复制");
    }
  };
  const scan = async () => {
    if (!scanQr || busy.current) return;
    busy.current = true;
    setScanning(true);
    setMessage("");
    try {
      const result = await scanQr();
      if (result) {
        try { loadInvite(parseInvite(result)); } catch { setMessage("请选择 Firelink 的设备配对二维码"); }
      }
    } catch (error) {
      setMessage(reason(error, "无法读取配对二维码"));
    } finally {
      busy.current = false;
      setScanning(false);
    }
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy.current) return;
    const address = input.address.trim();
    if (!validAddress(address)) {
      setAddressError("请输入 Firelink 的 HTTPS 地址");
      document.getElementById(addressID)?.focus();
      return;
    }
    if (phase !== "code") {
      void start({ address, pin: input.pin });
      return;
    }
    busy.current = true;
    setPairing(true);
    setMessage("");
    void bridge.pair({ ...input, address }).then(() => {
      setInput(emptyInput);
      setPhase("approved");
      if (codeOnly) onDone?.();
    }).catch((error: unknown) => {
      setMessage(reason(error, "无法配对，请检查 Firelink 地址和设备码"));
    }).finally(() => {
      busy.current = false;
      setPairing(false);
    });
  };

  const codeOpen = phase === "code";
  const showAddress = phase === "address" || codeOpen;
  const canRetry = phase === "denied" || phase === "expired" || phase === "retry";
  const title = phase === "waiting" ? "在手机上批准" : phase === "approved" ? "已登录 Firelink" : "连接 Firelink";
  const Heading = inSheet ? "h2" : "h1";

  return (
    <section
      data-desktop-pair-card=""
      data-in-sheet={inSheet || undefined}
      className={inSheet ? "w-full pt-2" : "w-full max-w-dialog rounded-xl border border-border bg-surface p-6 shadow-card"}
    >
      <div key={showAddress ? "input" : phase} data-desktop-sign-in={phase} className="flex flex-col gap-4 motion-fade">
        <div className="flex flex-col items-center gap-2 text-center">
          {phase === "approved" ? (
            <span
              data-desktop-sign-in-hero=""
              className="flex size-14 items-center justify-center rounded-full bg-new-tint text-new-text motion-appear"
            >
              <DoneIcon aria-hidden className="size-7" />
            </span>
          ) : phase === "requesting" ? (
            <span className="flex size-14 items-center justify-center rounded-full bg-surface-sunken">
              <Spinner size="lg" />
            </span>
          ) : (
            !inSheet && phase === "address" && (
              <span className="relative isolate inline-flex items-center justify-center">
                <span aria-hidden className="ember-halo pointer-events-none absolute -inset-8 -z-10" />
                <BonfireMark size="md" ember />
              </span>
            )
          )}
          <Heading ref={heading} tabIndex={-1} className="text-xl font-medium text-text outline-none">
            {title}
          </Heading>
          {phase === "address" && <p className="text-sm text-secondary">输入你的 Firelink 地址，在手机上批准登录。</p>}
          {phase === "waiting" && <p className="text-sm text-secondary">用 Bonfire 扫码或打开手机上的登录请求，核对四位数。</p>}
          {phase === "requesting" && <output className="text-sm text-secondary">正在申请登录</output>}
          {phase === "approved" && <output className="text-sm text-secondary">正在打开空间</output>}
        </div>
        {phase === "waiting" && ticket && (
          <div key={ticket.id} className="flex flex-col items-center gap-3">
            <div data-desktop-sign-in-hero="" className="flex flex-col items-center gap-3 motion-appear">
              <div className="rounded-lg border border-border bg-surface p-3">
                <img src={ticket.qr} alt="Bonfire 登录二维码" width={176} height={176} className="block h-auto max-w-full rounded-sm" />
              </div>
              <p className="text-3xl font-medium tracking-widest text-text tabular-nums" aria-label={ticket.code.split("").join(" ")}>
                {ticket.code}
              </p>
            </div>
            <Countdown expiresAt={ticket.expiresAt} />
            {message && (
              <Notice
                tone="error"
                onRetry={() => {
                  setMessage("");
                  void wait(ticket, generation.current);
                }}
                retryText="继续等待"
              >
                {message}
              </Notice>
            )}
          </div>
        )}
        {canRetry && (
          <div className="flex flex-col gap-3">
            <Notice tone="error">
              {phase === "expired"
                ? "登录请求已过期，请重新申请"
                : phase === "denied"
                  ? "手机拒绝了登录请求，可以重新申请"
                  : message}
            </Notice>
            <Button variant="primary" size="lg" className="w-full" onClick={() => void start(lastTarget.current)}>
              重新申请
            </Button>
          </div>
        )}
        {showAddress ? (
          <form className="flex flex-col gap-4" onSubmit={submit}>
            {legacy && <Notice tone="info">这个 Firelink 需要用配对码登录</Notice>}
            <Field id={addressID} label="Firelink 地址" error={addressError || undefined}>
              <Input
                mono
                placeholder="https://hub.example.com"
                value={input.address}
                autoCapitalize="off"
                autoComplete="url"
                spellCheck={false}
                inputMode="url"
                aria-required="true"
                onChange={(e) => change("address", e.target.value)}
                onPaste={codeOnly ? pasteInvite : undefined}
              />
            </Field>
            {!codeOpen && (
              <Button type="submit" variant="primary" size="lg" className="w-full">
                申请登录
              </Button>
            )}
            <div className="flex flex-col">
              <Separator />
              <div className="py-1">
                {codeOnly ? (
                  <div className="flex flex-col gap-3 py-2">
                    <Field label="设备配对码">
                      <Input mono required type="password" autoComplete="off" value={input.code} leading={<PastePairingIcon />}
                        onChange={(e) => change("code", e.target.value)} onPaste={pasteInvite} />
                    </Field>
                    {scanQr && <div><Button size="sm" variant="secondary" disabled={pairing} busy={scanning} onClick={() => void scan()}>扫码</Button></div>}
                  </div>
                ) : <Disclosure look="row" open={codeOpen} onOpenChange={useCode} summary="用配对码登录">
                  <div id={codeID} className="flex flex-col gap-3 px-2 pt-2 pb-3">
                    <Field label="设备配对码">
                      <Input
                        mono
                        required={codeOpen}
                        type="password"
                        leading={<PastePairingIcon />}
                        autoComplete="off"
                        value={input.code}
                        onChange={(e) => change("code", e.target.value)}
                        onPaste={pasteInvite}
                      />
                    </Field>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-sm text-secondary">读取配对二维码图片</span>
                      <input
                        ref={qrFileRef}
                        type="file"
                        accept="image/png,image/jpeg,image/webp"
                        tabIndex={-1}
                        aria-hidden="true"
                        className="sr-only"
                        onChange={(e) => {
                          const file = e.currentTarget.files?.[0];
                          e.currentTarget.value = "";
                          if (file) {
                            void readInvite(file).then(loadInvite).catch(() => setMessage("无法读取配对二维码，请检查图片"));
                          }
                        }}
                      />
                      <Button size="sm" variant="secondary" onClick={() => qrFileRef.current?.click()}>
                        选择图片
                      </Button>
                    </div>
                  </div>
                </Disclosure>}
              </div>
              <Separator />
              <div className="pt-1">
                <Disclosure look="row" open={pinOpen} onOpenChange={setPinOpen} summary="高级选项">
                  <div className="px-2 pt-2 pb-1">
                    <Field label="证书指纹（自签证书必填）">
                      <Input mono placeholder="sha256:…" value={input.pin} onChange={(e) => change("pin", e.target.value)} />
                    </Field>
                  </div>
                </Disclosure>
              </div>
            </div>
            {message && <Notice tone="error">{message}</Notice>}
            {codeOpen && (
              <Button type="submit" variant="primary" size="lg" className="w-full" busy={pairing} disabled={scanning}>
                配对
              </Button>
            )}
          </form>
        ) : (
          phase !== "approved" && (
            <div className="flex flex-col">
              <Separator />
              <div className="py-1">
                <Disclosure look="row" open={false} onOpenChange={useCode} summary="用配对码登录">
                  {null}
                </Disclosure>
              </div>
              <Separator />
              <div className="pt-1">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    ++generation.current;
                    busy.current = false;
                    setTicket(undefined);
                    setMessage("");
                    setPhase("address");
                    void bridge.cancelSignIn?.().catch(() => {});
                  }}
                >
                  更改 Firelink 地址
                </Button>
              </div>
            </div>
          )
        )}
      </div>
    </section>
  );
}
