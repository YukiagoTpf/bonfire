import { lazy, StrictMode, Suspense, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";

import { applyTheme } from "@/app/theme";
import { projectColorIndex } from "@/model/projectColor";
import { SpaceSwitcherOverrides, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";
import { SPACE_COLORS } from "@/spaces/types";
import { Button } from "@/ui/Button";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { WorkspaceVisible } from "@/ui/paneVisible";
import { TooltipProvider } from "@/ui/Tooltip";
import "@/styles/index.css";

import type { DesktopState, PairTarget } from "./bridge";
import LocalPanel from "./LocalPanel";
import { PairForm } from "./PairForm";
import "./desktop.css";

const ConnectedSpace = lazy(() => import("./ConnectedSpace"));
const bridge = window.bonfireDesktop;
const emptyState: DesktopState = { active: null, current: null, spaces: [], attention: [], focused: false, homeHub: null,
  local: { state: "unknown", installed: false, running: false, ipcReachable: false, busy: false, action: null } };

function Desktop() {
  const [state, setState] = useState<DesktopState>(emptyState);
  const [loaded, setLoaded] = useState(false);
  const [adding, setAdding] = useState(false);
  const [localPairing, setLocalPairing] = useState<PairTarget>();
  const [localOpen, setLocalOpen] = useState(false);
  const [switching, setSwitching] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    let live = true;
    const off = bridge.onState(setState);
    void bridge.bootstrap().then((info) => {
      if (!live) return;
      setState(info);
      setLocalPairing(info.localPairing);
      if (info.localPairing) setAdding(true);
      setLoaded(true);
    }).catch(() => { if (live) setError("无法读取桌面空间"); });
    return () => { live = false; off(); };
  }, []);

  if (!loaded) return <main className="p-8 text-secondary">{error || "正在打开 Bonfire"}</main>;
  const machineId = state.current?.id === state.homeHub ? state.local.machineId : undefined;
  const otherHome = state.current?.id !== state.homeHub && state.spaces.some((space) => space.id === state.homeHub)
    ? state.homeHub : null;
  const switchSpace = (id: string) => {
    setError("");
    setSwitching(true);
    void bridge.switchSpace(id).catch(() => setError("无法切换 Firelink 空间")).finally(() => setSwitching(false));
  };
  const visible = state.spaces.map((space): SpaceSwitcherEntry => ({
    id: space.id,
    name: space.label,
    icon: space.id === state.homeHub ? "laptop" : "globe",
    color: SPACE_COLORS[projectColorIndex(space.id) % SPACE_COLORS.length]?.id ?? "slate",
    hasWaiting: state.attention.includes(space.id),
  }));
  const active = visible.find((space) => space.id === state.current?.id);
  const switcher = active ? {
    snapshot: { active, visible }, onSelect: switchSpace, relayedBy: state.relay, disabled: switching,
  } : null;
  const closePairing = () => {
    setAdding(false);
    setLocalPairing(undefined);
  };
  const togglePairing = () => {
    if (!adding) {
      setAdding(true);
      return;
    }
    closePairing();
    void bridge.cancelSignIn().catch(() => {});
  };
  return (
    <div data-desktop-shell="">
      <header data-desktop-toolbar="" className="border-b border-border bg-surface">
        {state.current && <Button variant="ghost" size="sm" onClick={togglePairing}>
          {adding ? "关闭配对" : "添加 Firelink"}
        </Button>}
        <Button variant="ghost" size="sm" data-desktop-local-compact={state.current && !adding ? "" : undefined} onClick={() => setLocalOpen(true)}>本机</Button>
        {error && <span role="alert" className="text-danger">{error}</span>}
      </header>
      <div data-desktop-content="">
        {state.current && (
          <div className="h-full" inert={adding && !localOpen}>
            <WorkspaceVisible value={state.focused && !adding && !localOpen}>
              <TooltipProvider>
                <SpaceSwitcherOverrides value={switcher}>
                  <Suspense fallback={<div className="p-6 text-sm text-secondary">正在打开空间</div>}>
                    <ConnectedSpace key={state.current.id} space={state.current} bridge={bridge} initialRoute={state.route} local={state.local}
                      machineId={machineId} homeHub={otherHome} localOpen={localOpen} setLocalOpen={setLocalOpen} />
                  </Suspense>
                </SpaceSwitcherOverrides>
              </TooltipProvider>
            </WorkspaceVisible>
          </div>
        )}
        {(adding || !state.current) && (
          <div data-desktop-pair-area="" className="bg-bg" inert={localOpen}>
            <PairForm bridge={bridge} local={localPairing} onDone={closePairing} />
          </div>
        )}
        {!state.current && localOpen && <LocalPanel bridge={bridge} local={state.local} homeHub={otherHome} close={() => setLocalOpen(false)} />}
      </div>
    </div>
  );
}

const root = document.getElementById("root");
if (!root || !bridge) throw new Error("missing desktop bridge");
applyTheme("system");
createRoot(root).render(<StrictMode><LiveRegionProvider><Desktop /></LiveRegionProvider></StrictMode>);
