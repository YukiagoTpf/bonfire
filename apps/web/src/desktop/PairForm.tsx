import { useEffect, useRef, useState, type FormEvent } from "react";

import { Button } from "@/ui/Button";
import { Notice } from "@/ui/Notice";

import type { DesktopBridge, PairInput, PairTarget, SignInTicket } from "./bridge";
import { parseInvite, readInvite } from "./pairing";

type Phase = "address" | "starting" | "waiting" | "retry" | "code";
const emptyInput: PairInput = { address: "", pin: "", code: "" };

function reason(error: unknown, fallback: string) {
  return (error instanceof Error && error.message.split("Error: ").at(-1)) || fallback;
}

export function PairForm({ bridge, local, onDone }: {
  bridge: DesktopBridge;
  local?: PairTarget;
  onDone: () => void;
}) {
  const [input, setInput] = useState<PairInput>(() => ({ ...emptyInput, ...local }));
  const [phase, setPhase] = useState<Phase>(local ? "starting" : "address");
  const [ticket, setTicket] = useState<SignInTicket>();
  const [message, setMessage] = useState("");
  const [pinOpen, setPinOpen] = useState(false);
  const [pairing, setPairing] = useState(false);
  const autoStarted = useRef(false);
  const busy = useRef(false);
  const generation = useRef(0);
  const lastTarget = useRef<PairTarget | null>(null);
  const heading = useRef<HTMLHeadingElement>(null);

  const wait = async (next: SignInTicket, run: number) => {
    try {
      const result = await bridge.waitForSignIn(next.id);
      if (generation.current !== run) return;
      setTicket(undefined);
      if (result === "approved") onDone();
      else {
        setMessage(result === "expired" ? "登录请求已过期" : "登录请求已被拒绝");
        setPhase("retry");
      }
    } catch (error) {
      if (generation.current === run) setMessage(reason(error, "无法读取批准结果，请继续等待"));
    }
  };

  const start = async (target: PairTarget | null) => {
    if (busy.current) return;
    busy.current = true;
    const run = ++generation.current;
    lastTarget.current = target;
    setPhase("starting");
    setMessage("");
    try {
      const next = await bridge.startSignIn(target);
      if (generation.current !== run) return;
      if (!next) {
        setPhase("code");
        return;
      }
      setTicket(next);
      setPhase("waiting");
      void wait(next, run);
    } catch (error) {
      if (generation.current === run) {
        setMessage(reason(error, "无法申请登录，请重试"));
        setPhase(target ? "address" : "retry");
      }
    } finally {
      if (generation.current === run) busy.current = false;
    }
  };

  useEffect(() => {
    if (local && !autoStarted.current) {
      autoStarted.current = true;
      void start(null);
    }
  });
  useEffect(() => {
    if (ticket?.id) heading.current?.focus();
  }, [ticket?.id]);

  const useCode = () => {
    ++generation.current;
    busy.current = false;
    setMessage("");
    setTicket(undefined);
    setPhase("code");
    void bridge.cancelSignIn().catch(() => {});
  };

  const change = (key: keyof PairInput, value: string) => {
    setInput((current) => ({ ...current, [key]: value }));
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy.current) return;
    if (phase !== "code") {
      void start({ address: input.address, pin: input.pin });
      return;
    }
    busy.current = true;
    setPairing(true);
    setMessage("");
    void bridge.pair(input).then(() => {
      setInput(emptyInput);
      onDone();
    }).catch((error: unknown) => {
      setMessage(reason(error, "无法配对，请检查 Firelink 地址和设备码"));
    }).finally(() => {
      busy.current = false;
      setPairing(false);
    });
  };

  const addressField = <label className="flex flex-col gap-1">
    Firelink 地址
    <input data-desktop-input="" required placeholder="https://hub.example.com" value={input.address} onChange={(e) => change("address", e.target.value)} />
  </label>;
  const pinField = <label className="flex flex-col gap-1">
    证书指纹（自签证书必填）
    <input data-desktop-input="" placeholder="sha256:…" value={input.pin} onChange={(e) => change("pin", e.target.value)} />
  </label>;

  return (
    <main className="mx-auto mt-8 w-full max-w-md p-6">
      {phase === "waiting" && ticket ? (
        <section className="flex flex-col items-center gap-4">
          <h1 ref={heading} tabIndex={-1} className="text-xl font-medium">在手机上批准</h1>
          <p className="text-sm text-secondary">用 Bonfire 扫码，核对四位数后批准</p>
          <p className="font-mono text-3xl tabular-nums" aria-label={ticket.code.split("").join(" ")}>{ticket.code}</p>
          <img src={ticket.qr} alt="Bonfire 登录二维码" width={256} height={256} className="max-w-full h-auto rounded-lg" />
          {message && <Notice tone="error" onRetry={() => {
            setMessage("");
            void wait(ticket, generation.current);
          }} retryText="继续等待">{message}</Notice>}
          <Button variant="ghost" onClick={useCode}>用配对码</Button>
        </section>
      ) : (
        <>
          <h1 className="mb-6 text-xl font-medium">连接 Firelink</h1>
          {phase === "retry" || phase === "starting" ? (
            <div className="flex flex-col gap-4">
              {phase === "starting" ? <Notice tone="progress">正在申请登录</Notice> :
                <>
                  <Notice tone="error">{message}</Notice>
                  <Button variant="primary" onClick={() => void start(lastTarget.current)}>重新申请</Button>
                </>}
              <Button variant="ghost" onClick={useCode}>用配对码</Button>
            </div>
          ) : (
            <form className="flex flex-col gap-4" onSubmit={submit}>
              {addressField}
              {phase === "code" ? (
                <>
                  <label className="flex flex-col gap-1">
                    设备配对码
                    <input data-desktop-input="" required type="password" value={input.code} onChange={(e) => change("code", e.target.value)}
                      onPaste={(e) => {
                        const pasted = e.clipboardData.getData("text");
                        if (!pasted.trim().startsWith("bonfire:")) return;
                        e.preventDefault();
                        try { setInput(parseInvite(pasted)); setMessage(""); } catch { setMessage("配对链接无效"); }
                      }} />
                  </label>
                  {pinField}
                  <label className="text-sm text-secondary">
                    从二维码图片读入
                    <input className="mt-1 block w-full" type="file" accept="image/png,image/jpeg,image/webp" onChange={(e) => {
                      const file = e.currentTarget.files?.[0];
                      if (file) void readInvite(file).then((invite) => {
                        setInput(invite);
                        setMessage("");
                      }).catch(() => setMessage("无法读到 Firelink 配对二维码"));
                    }} />
                  </label>
                  <Button type="submit" variant="primary" busy={pairing}>配对</Button>
                  <Button variant="ghost" disabled={pairing} onClick={() => {
                    setMessage("");
                    setPhase("address");
                  }}>用手机批准</Button>
                </>
              ) : (
                <>
                  {pinOpen ? pinField : <Button variant="ghost" onClick={() => setPinOpen(true)}>填写证书指纹</Button>}
                  <Button type="submit" variant="primary">申请登录</Button>
                  <Button variant="ghost" onClick={useCode}>用配对码</Button>
                </>
              )}
              {message && <Notice tone="error">{message}</Notice>}
            </form>
          )}
        </>
      )}
    </main>
  );
}
