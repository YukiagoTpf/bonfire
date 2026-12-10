import { useCallback, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";

import { PairForm } from "@/desktop/PairForm";
import type { PairInput } from "@/desktop/bridge";
import { parseInvite } from "@/desktop/pairing";
import { usePairRequestRoutes } from "@/screens/main/PairRequests";
import { PlatformSettings } from "@/screens/main/platformSettings";
import { SpaceSwitcher } from "@/spaces/SpaceSwitcher";
import { BackContext, BackStack } from "@/ui/back";
import { lazyComponent } from "@/ui/lazyComponent";
import { Notice } from "@/ui/Notice";
import { OpenActionsContext } from "@/ui/openActions";
import { PageChunkError } from "@/ui/PageChunkError";
import { Sheet } from "@/ui/Sheet";
import { useToast } from "@/ui/Toast";

import { AndroidSettings, UpdateBanner } from "./AndroidSettings";
import { BRIDGE_VERSION, type AndroidBridge, type AndroidState, type AndroidUpdate } from "./bridge";
import type { ConnectedSpaceProps, RouteRequest } from "./ConnectedSpace";
import { AndroidSpaceStore } from "./storage";

const { Component: ConnectedSpace } = lazyComponent<ConnectedSpaceProps>(
  () => import("./ConnectedSpace"),
  () => <Opening />,
  () => <PageChunkError />,
);

function Opening({ error, retry }: { error?: string; retry?: () => void }) {
  return (
    <main className="mx-auto w-full max-w-md p-6">
      <Notice tone={error ? "error" : "progress"} onRetry={retry} retryText="重试">{error || "正在打开 Bonfire"}</Notice>
    </main>
  );
}

export function AndroidApp({ bridge }: { bridge: AndroidBridge }) {
  const [backStack] = useState(() => new BackStack());
  const [store] = useState(() => new AndroidSpaceStore());
  const [state, setState] = useState<AndroidState>();
  const stateRef = useRef<AndroidState | undefined>(undefined);
  const [bootError, setBootError] = useState("");
  const [route, setRoute] = useState<RouteRequest>();
  const [pair, setPair] = useState<{ id: number; prefill?: PairInput }>();
  const [switching, setSwitching] = useState(false);
  const switchInProgress = useRef(false);
  const [updateBusy, setUpdateBusy] = useState(false);
  const updateRunning = useRef(false);
  const [updateReply, setUpdateReply] = useState<AndroidUpdate>();
  const nextRoute = useRef(0);
  const stateRevision = useRef(0);
  const readySent = useRef(false);
  const { error: showError, done: showDone } = useToast();
  const pairRoutes = usePairRequestRoutes({
    activeId: state?.current?.id,
    spaces: state?.spaces.map((space) => ({ id: space.id, url: space.origin, pin: space.pin, role: space.role })),
    selectSpace: (id) => bridge.switchSpace(id),
  });
  const pairRoutesRef = useRef(pairRoutes);
  useEffect(() => { pairRoutesRef.current = pairRoutes; });
  const notifyError = useRef(showError);
  useEffect(() => { notifyError.current = showError; }, [showError]);
  const ready = useCallback(() => {
    if (readySent.current) return;
    readySent.current = true;
    requestAnimationFrame(() => requestAnimationFrame(() => bridge.ready()));
  }, [bridge]);
  const foreground = useCallback(() => stateRef.current?.foreground ?? false, []);
  const routeApplied = useCallback((id: number) => {
    setRoute((pending) => pending?.id === id ? undefined : pending);
  }, []);

  const accept = useCallback((next: AndroidState) => {
    if (next.bridgeVersion !== undefined && next.bridgeVersion !== BRIDGE_VERSION) {
      setBootError("此界面需要更新 Bonfire 应用");
      return;
    }
    const previous = stateRef.current;
    if (previous) {
      const ids = new Set(next.spaces.map((space) => space.id));
      for (const space of previous.spaces) if (!ids.has(space.id)) store.clear(space.id);
      if (previous.current?.id !== next.current?.id) {
        setRoute((pending) => pending?.spaceId && pending.spaceId !== next.current?.id ? undefined : pending);
      }
    }
    ++stateRevision.current;
    stateRef.current = next;
    setUpdateReply(undefined);
    setState(next);
    setBootError("");
  }, [store]);
  const bootstrap = useCallback(async () => {
    try {
      const revision = stateRevision.current;
      bridge.hello();
      const next = await bridge.bootstrap();
      if (revision === stateRevision.current) accept(next);
    } catch {
      if (!stateRef.current) setBootError((current) => current || "无法读取 Android 空间，请重新打开 Bonfire");
    }
  }, [accept, bridge]);
  useEffect(() => {
    let mounted = true;
    const offState = bridge.onState(accept);
    const offRoute = bridge.onRoute((next) => {
      const id = ++nextRoute.current;
      if (next.kind === "pair") {
        try {
          setPair({ id, prefill: parseInvite(next.link) });
        } catch {
          notifyError.current("配对链接无效，请重新复制");
        }
      } else if (next.kind === "approve") {
        void pairRoutesRef.current.openApproveLink(next.link);
      } else if (next.kind === "pair_request") {
        // The shell switches space before it routes; read the space from the state it already sent.
        if (next.id.trim()) pairRoutesRef.current.setTarget({ id: next.id, spaceId: stateRef.current?.current?.id });
      } else {
        setRoute({ id, route: next, spaceId: stateRef.current?.current?.id });
      }
    });
    const offBack = bridge.onBack(({ id }) => {
      let handled = false;
      flushSync(() => { handled = backStack.back(); });
      bridge.backResult(id, handled);
    });
    queueMicrotask(() => { if (mounted) void bootstrap(); });
    return () => { mounted = false; offState(); offRoute(); offBack(); };
  }, [accept, backStack, bootstrap, bridge]);

  const selectSpace = useCallback((id: string) => {
    if (switchInProgress.current) return;
    switchInProgress.current = true;
    setSwitching(true);
    void bridge.switchSpace(id).catch(() => showError("无法切换 Firelink 空间")).finally(() => {
      switchInProgress.current = false;
      setSwitching(false);
    });
  }, [bridge, showError]);

  const forget = async () => {
    const id = stateRef.current?.current?.id;
    await bridge.forget();
    if (id) store.clear(id);
  };
  const runUpdate = (op: "checkUpdate" | "installUpdate") => {
    if (updateRunning.current) return;
    updateRunning.current = true;
    setUpdateBusy(true);
    const revision = stateRevision.current;
    void bridge[op]().then((next) => {
      if (revision === stateRevision.current) setUpdateReply(next);
      if (op === "checkUpdate" && next.state === "none") {
        if (next.message) showError(next.message);
        else showDone("已是最新版本");
      }
    }).catch(() => showError(op === "checkUpdate" ? "无法检查更新" : "无法更新 Bonfire")).finally(() => {
      updateRunning.current = false;
      setUpdateBusy(false);
    });
  };
  useEffect(() => {
    if (bootError || (state && !state.current)) ready();
  }, [bootError, ready, state]);

  if (!state) return <Opening error={bootError} retry={bootError ? () => {
    setBootError("");
    void bootstrap();
  } : undefined} />;

  const showPair = () => setPair({ id: ++nextRoute.current });
  const hidePair = () => setPair(undefined);
  const pairForm = <PairForm key={pair?.id} bridge={bridge} prefill={pair?.prefill} scanQr={bridge.scanQr}
    onDone={hidePair} inSheet={Boolean(state.current)} />;
  const switcher = <SpaceSwitcher variant="toolbar" onAdd={showPair} disabled={switching} />;
  const updateBanner = <UpdateBanner update={updateReply ?? state.update} busy={updateBusy} install={() => runUpdate("installUpdate")} />;
  const settings = (
    <>
      <section aria-label="空间" className="flex flex-col gap-2">
        <h2 className="px-1 text-xs font-medium text-secondary">空间</h2>
        {switcher}
      </section>
      <AndroidSettings bridge={bridge} foreground={state.foreground} checkUpdate={() => runUpdate("checkUpdate")} updateBanner={updateBanner} />
    </>
  );

  return (
    <BackContext value={backStack}>
      <OpenActionsContext value={{
        external: (url) => { void bridge.openExternal(url).catch(() => showError("无法打开链接")); },
        file: (path, name, type) => { void bridge.openFile({ path, name, type }).catch(() => showError("无法打开附件")); },
      }}>
        {state.current ? (
          <>
            <PlatformSettings value={{ section: settings, rootNotice: updateBanner }}>
              <ConnectedSpace key={`${state.current.id}:${state.current.deviceId}`} bridge={bridge} state={state} space={state.current}
                store={store} route={route} routeApplied={routeApplied} selectSpace={selectSpace} forget={forget} foreground={foreground}
                ready={ready} addSpace={switcher} pairRequestRoutes={pairRoutes} />
            </PlatformSettings>
            <Sheet title="添加 Firelink" open={pair !== undefined} onOpenChange={(open) => { if (!open) hidePair(); }}>
              {pairForm}
            </Sheet>
          </>
        ) : (
          <main className="flex min-h-dvh items-center justify-center bg-tray p-6">{pairForm}</main>
        )}
      </OpenActionsContext>
    </BackContext>
  );
}
