import { lazy, StrictMode, Suspense, useEffect, useState, type FormEvent } from "react";
import { createRoot } from "react-dom/client";

import { applyTheme } from "@/app/theme";
import { Button } from "@/ui/Button";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { WorkspaceVisible } from "@/ui/paneVisible";
import "@/styles/index.css";

import type { DesktopState, PairInput } from "./bridge";
import LocalPanel from "./LocalPanel";
import { parseInvite, readInvite } from "./pairing";
import "./desktop.css";

const ConnectedSpace = lazy(() => import("./ConnectedSpace"));
const bridge = window.bonfireDesktop;
const emptyState: DesktopState = { active: null, current: null, spaces: [], focused: false, homeHub: null,
  local: { state: "unknown", installed: false, running: false, ipcReachable: false, busy: false, action: null } };

function Desktop() {
  const [state, setState] = useState<DesktopState>(emptyState);
  const [loaded, setLoaded] = useState(false);
  const [adding, setAdding] = useState(false);
  const [localOpen, setLocalOpen] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    let live = true;
    const off = bridge.onState(setState);
    void bridge.bootstrap().then((info) => {
      if (!live) return;
      setState(info);
      setLoaded(true);
    }).catch(() => { if (live) setError("无法读取桌面空间"); });
    return () => { live = false; off(); };
  }, []);

  if (!loaded) return <main className="p-8 text-secondary">{error || "正在打开 Bonfire"}</main>;
  const machineId = state.current?.id === state.homeHub ? state.local.machineId : undefined;
  const otherHome = state.current?.id !== state.homeHub && state.spaces.some((space) => space.id === state.homeHub)
    ? state.homeHub : null;
  return (
    <div data-desktop-shell="">
      <header data-desktop-toolbar="" className="border-b border-border bg-surface">
        {state.spaces.length > 0 && (
          <select
            aria-label="Firelink 空间"
            className="min-w-32 max-w-80 rounded-md border border-border bg-bg px-3 py-1"
            value={state.current?.id ?? ""}
            onChange={(event) => {
              setError("");
              void bridge.switchSpace(event.currentTarget.value).catch(() => setError("无法切换 Firelink 空间"));
            }}
          >
            {!state.current && <option value="" disabled>选择 Firelink</option>}
            {state.spaces.map((space) => <option key={space.id} value={space.id}>{space.label} · {space.origin.replace("https://", "")}{space.id === state.homeHub ? " · 本机" : ""}</option>)}
          </select>
        )}
        {state.current && <button type="button" className="rounded-md px-2 py-1 hover:bg-bg" onClick={() => setAdding((value) => !value)}>
          {adding ? "收起配对" : "添加 Firelink"}
        </button>}
        <Button variant="ghost" size="sm" data-desktop-local-compact={state.current ? "" : undefined} onClick={() => setLocalOpen(true)}>本机</Button>
        {error && <span role="alert" className="text-danger">{error}</span>}
      </header>
      <div data-desktop-content="">
        {state.current && (
          <WorkspaceVisible value={state.focused && !adding && !localOpen}>
            <Suspense fallback={<div className="p-6 text-sm text-secondary">正在打开空间</div>}>
              <ConnectedSpace key={state.current.id} space={state.current} bridge={bridge} initialRoute={state.route} local={state.local}
                machineId={machineId} homeHub={otherHome} localOpen={localOpen} setLocalOpen={setLocalOpen} />
            </Suspense>
          </WorkspaceVisible>
        )}
        {(adding || !state.current) && (
          <div data-desktop-pair-area="" className="bg-bg" inert={localOpen}>
            <PairForm onDone={() => setAdding(false)} />
          </div>
        )}
        {!state.current && localOpen && <LocalPanel bridge={bridge} local={state.local} homeHub={otherHome} close={() => setLocalOpen(false)} />}
      </div>
    </div>
  );
}

function PairForm({ onDone }: { onDone: () => void }) {
  const [input, setInput] = useState<PairInput>({ address: "", code: "", pin: "" });
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const change = (key: keyof PairInput, value: string) => {
    setInput((current) => ({ ...current, [key]: value }));
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setMessage("");
    void bridge.pair(input).then(() => {
      setInput({ address: "", code: "", pin: "" });
      onDone();
    }).catch((error: unknown) => {
      const reason = error instanceof Error ? error.message.split("Error: ").at(-1) : undefined;
      setMessage(reason || "无法配对，请检查 Firelink 地址和设备码");
    }).finally(() => setBusy(false));
  };
  return (
    <main className="mx-auto mt-8 w-full max-w-md p-6">
      <h1 className="mb-6 text-xl font-medium">连接 Firelink</h1>
      <form className="flex flex-col gap-4" onSubmit={submit}>
        <label className="flex flex-col gap-1">
          Firelink 地址
          <input data-desktop-input="" required placeholder="https://hub.example.com" value={input.address} onChange={(e) => change("address", e.target.value)} />
        </label>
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
        <label className="flex flex-col gap-1">
          证书指纹（自签证书必填）
          <input data-desktop-input="" placeholder="sha256:…" value={input.pin} onChange={(e) => change("pin", e.target.value)} />
        </label>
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
        <Button type="submit" disabled={busy}>
          {busy ? "正在配对" : "配对"}
        </Button>
        {message && <p role="alert" className="text-sm text-danger">{message}</p>}
      </form>
    </main>
  );
}

const root = document.getElementById("root");
if (!root || !bridge) throw new Error("missing desktop bridge");
applyTheme("system");
createRoot(root).render(<StrictMode><LiveRegionProvider><Desktop /></LiveRegionProvider></StrictMode>);
