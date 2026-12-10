import { lazy, StrictMode, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createRoot } from "react-dom/client";

import { preventWindowFileDrop } from "@/app/fileDrop";
import { applyTheme } from "@/app/theme";
import { desktopLocalIdentity } from "@/model/localMachine";
import { projectColorIndex } from "@/model/projectColor";
import { SpaceSwitcher, SpaceSwitcherInToolbar, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";
import { SPACE_COLORS } from "@/spaces/types";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { OpenActionsContext, type OpenActions } from "@/ui/openActions";
import { WorkspaceVisible } from "@/ui/paneVisible";
import { ToastProvider, useToast } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";
import "@/styles/index.css";

import type { DesktopState, PairTarget } from "./bridge";
import { DesktopFrame, DesktopSheet, type DesktopPlatform } from "./DesktopFrame";
import LocalPanel from "./LocalPanel";
import { PairForm } from "./PairForm";
import { UpdatePrompt } from "./UpdatePrompt";

const ConnectedSpace = lazy(() => import("./ConnectedSpace"));
const bridge = window.bonfireDesktop;
const platform: DesktopPlatform = navigator.platform.startsWith("Mac") ? "mac" :
  navigator.platform.startsWith("Win") ? "windows" : "other";

function Desktop() {
  const [state, setState] = useState<DesktopState>();
  const [initialised, setInitialised] = useState(false);
  const [panel, setPanel] = useState<"pair" | "local" | null>(null);
  const [localPairing, setLocalPairing] = useState<PairTarget>();
  const [switching, setSwitching] = useState(false);
  const [error, setError] = useState("");
  const addRef = useRef<HTMLButtonElement>(null);
  const localRef = useRef<HTMLButtonElement>(null);
  const finishPairing = useCallback(() => setPanel((current) => current === "pair" ? null : current), []);
  const localIdentity = useMemo(() => desktopLocalIdentity(state?.local, state?.homeHub), [state?.local, state?.homeHub]);

  useEffect(() => {
    let live = true;
    const off = bridge.onState(setState);
    void bridge.bootstrap().then((info) => {
      if (!live) return;
      setState(info);
      setLocalPairing(info.localPairing);
      if (info.localPairing && info.current) setPanel("pair");
      setInitialised(true);
    }).catch(() => { if (live) setError("无法读取桌面空间，请重新打开 Bonfire"); });
    return () => { live = false; off(); };
  }, []);

  if (!initialised || !state) return (
    <DesktopFrame platform={platform}>
      <main className="mx-auto w-full max-w-md p-6">
        <Notice tone={error ? "error" : "progress"}>{error || "正在打开 Bonfire"}</Notice>
      </main>
    </DesktopFrame>
  );

  const machineId = state.current?.id === state.homeHub ? state.local.machineId : undefined;
  const otherHome = state.current?.id !== state.homeHub && state.spaces.some((space) => space.id === state.homeHub)
    ? state.homeHub : null;
  const switchSpace = (id: string) => {
    setError("");
    setSwitching(true);
    void bridge.switchSpace(id).catch(() => setError("无法切换 Firelink 空间，请重试")).finally(() => setSwitching(false));
  };
  const visible = state.spaces.map((space): SpaceSwitcherEntry => ({
    id: space.id,
    name: space.label,
    icon: space.id === state.homeHub ? "laptop" : "globe",
    color: SPACE_COLORS[projectColorIndex(space.id) % SPACE_COLORS.length]?.id ?? "slate",
    hasWaiting: state.attention.includes(space.id),
  }));
  const active = visible.find((space) => space.id === state.current?.id);
  const localOpen = panel === "local";
  const closeLocal = () => setPanel(null);
  const setLocalOpen = (open: boolean) => setPanel(open ? "local" : null);
  const closePairing = () => {
    setPanel(null);
    void bridge.cancelSignIn().catch(() => {});
  };
  const switcher = active && (
    <SpaceSwitcher variant="toolbar" snapshot={{ active, visible }} onSelect={switchSpace} relayedBy={state.relay}
      disabled={switching} onAdd={() => setPanel("pair")} addRef={addRef} />
  );
  const update = state.update && bridge.applyUpdate && (
    <UpdatePrompt update={state.update} apply={bridge.applyUpdate} failed={() => setError("新版本没装上，先继续用当前版本，稍后会再试")} />
  );
  const local = <LocalPanel bridge={bridge} local={state.local} homeHub={otherHome} open={localOpen} close={closeLocal} finalFocus={localRef} />;

  const localStatus = state.local.state === "running"
    ? "online" as const
    : state.local.state === "unknown"
      ? "error" as const
      : "offline" as const;

  return (
    <DesktopFrame platform={platform} switcher={switcher} update={update} localRef={localRef} localStatus={localStatus} onLocal={() => setLocalOpen(true)}>
      {error && <div className="absolute inset-x-4 top-4 z-20 mx-auto max-w-md"><Notice tone="error" onDismiss={() => setError("")}>{error}</Notice></div>}
      {state.current ? (
        <>
          <WorkspaceVisible value={state.focused && !panel}>
            <SpaceSwitcherInToolbar value>
              <Suspense fallback={<>
                <div className="p-6 text-sm text-secondary">正在打开空间</div>
                {local}
              </>}>
                <ConnectedSpace key={state.current.id} space={state.current} bridge={bridge} initialRoute={state.route} local={state.local}
                  machineId={machineId} localIdentity={localIdentity} homeHub={otherHome}
                  localOpen={localOpen} setLocalOpen={setLocalOpen} localRef={localRef} />
              </Suspense>
            </SpaceSwitcherInToolbar>
          </WorkspaceVisible>
          <DesktopSheet title="添加 Firelink" open={panel === "pair"} finalFocus={addRef}
            onOpenChange={(open) => { if (!open) closePairing(); }} onClosed={() => setLocalPairing(undefined)}>
            <PairForm bridge={bridge} local={localPairing} onDone={finishPairing} inSheet />
          </DesktopSheet>
        </>
      ) : (
        <>
          <main data-desktop-pair-area="" className="p-6">
            <PairForm bridge={bridge} local={localPairing} />
          </main>
          {local}
        </>
      )}
    </DesktopFrame>
  );
}

/** Links in replies, cards and briefs open in the system browser through the shell. */
function DesktopLinks({ children }: { children: ReactNode }) {
  const toast = useToast();
  const showError = toast.error;
  const actions = useMemo<OpenActions | null>(() => {
    const open = bridge.openExternal;
    if (!open) return null;
    return {
      external: (url) => {
        void open(url).then((opened) => { if (!opened) showError("无法打开链接"); }, () => showError("无法打开链接"));
      },
    };
  }, [showError]);
  return <OpenActionsContext value={actions}>{children}</OpenActionsContext>;
}

const root = document.getElementById("root");
if (!root || !bridge) throw new Error("missing desktop bridge");
preventWindowFileDrop();
applyTheme("system");
createRoot(root).render(
  <StrictMode>
    <LiveRegionProvider>
      <ToastProvider>
        <TooltipProvider>
          <DesktopLinks>
            <Desktop />
          </DesktopLinks>
        </TooltipProvider>
      </ToastProvider>
    </LiveRegionProvider>
  </StrictMode>,
);
