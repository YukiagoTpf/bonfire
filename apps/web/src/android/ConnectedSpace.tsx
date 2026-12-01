import { useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";

import type { Space } from "@/desktop/bridge";
import { desktopSocket } from "@/desktop/socket";
import { AccountContext } from "@/model/account";
import { TransportProvider } from "@/model/hub";
import { PortOpenerContext } from "@/model/ports";
import { projectColorIndex } from "@/model/projectColor";
import { HubTransport } from "@/net/HubTransport";
import { MainScreen } from "@/screens/main/MainScreen";
import type { PairRequestRoutes } from "@/screens/main/PairRequests";
import { RemoveFirelink } from "@/screens/main/ManagePage";
import type { Place } from "@/screens/main/parts";
import { NativeSpacesContext } from "@/spaces/context";
import { SPACE_COLORS, type SpaceSummary } from "@/spaces/types";
import { Notice } from "@/ui/Notice";

import type { AndroidBridge, AndroidRoute, AndroidState } from "./bridge";
import { routePlace } from "./routes";
import type { AndroidSpaceStore } from "./storage";
import { androidPersonaWriter, androidPortOpener, hasFeature } from "./nativeFeatures";
import { androidUploader } from "./upload";

export interface RouteRequest {
  id: number;
  route: AndroidRoute;
  spaceId?: string;
}

export interface ConnectedSpaceProps {
  bridge: AndroidBridge;
  state: AndroidState;
  space: Space;
  store: AndroidSpaceStore;
  route?: RouteRequest;
  routeApplied(id: number): void;
  selectSpace(id: string): void;
  forget(): Promise<void>;
  foreground(): boolean;
  ready(): void;
  addSpace: ReactNode;
  pairRequestRoutes?: PairRequestRoutes;
}

export default function ConnectedSpace(props: ConnectedSpaceProps) {
  const { bridge, space, foreground } = props;
  const [transport, setTransport] = useState<HubTransport>();
  const [rejected, setRejected] = useState(0);
  const personaWrites = hasFeature(props.state.features, "persona");
  useEffect(() => {
    let live = true;
    let visible = foreground();
    const hub = new HubTransport({
      url: space.origin,
      expectedHubId: space.id,
      spaceId: space.id,
      deviceId: space.deviceId,
      hubName: space.label,
      appVersion: BONFIRE_APP_VERSION,
      platform: "android",
      announcePairRequests: true,
      socket: () => desktopSocket(bridge),
      uploader: androidUploader(bridge),
      ...(personaWrites ? { personaWriter: androidPersonaWriter(bridge) } : {}),
      visible: foreground,
      onVisibility: (listener) => bridge.onState((state) => {
        if (visible === state.foreground) return;
        visible = state.foreground;
        if (state.current?.id === space.id) listener();
      }),
      onRejected: setRejected,
    });
    hub.start();
    queueMicrotask(() => { if (live) setTransport(hub); });
    return () => { live = false; hub.stop(); };
  }, [bridge, foreground, space.id, space.deviceId, space.origin, space.label, personaWrites]);

  if (!transport) return <Opening />;
  return <SpaceScreen {...props} transport={transport} rejected={rejected} />;
}

function SpaceScreen({ bridge, state, space, store, route, routeApplied, selectSpace, transport, forget, ready, rejected, addSpace, pairRequestRoutes }: ConnectedSpaceProps & {
  transport: HubTransport;
  rejected: number;
}) {
  const snapshot = useSyncExternalStore(transport.subscribe, transport.getSnapshot);
  const [navigation, setNavigation] = useState(() => ({ id: 0, place: store.getPlace(space.id) }));
  if (route && route.id > navigation.id && (!route.spaceId || route.spaceId === space.id)) {
    const place = routePlace(route.route, snapshot.sessions, snapshot.projects);
    if (place) setNavigation({ id: route.id, place });
  }
  const ports = hasFeature(state.features, "ports");
  const portOpener = useMemo(() => (ports ? androidPortOpener(bridge) : null), [bridge, ports]);
  useEffect(ready, [ready]);
  useEffect(() => {
    if (navigation.id) routeApplied(navigation.id);
  }, [navigation.id, routeApplied]);

  const spaces = useMemo(() => {
    const visible = state.spaces.map((entry): SpaceSummary => ({
      id: entry.id,
      name: entry.label,
      icon: "globe",
      color: SPACE_COLORS[projectColorIndex(entry.id) % SPACE_COLORS.length]?.id ?? "slate",
      isServing: false,
      reachability: "reachable",
      hasWaiting: state.attention.includes(entry.id),
    }));
    const active = visible.find((entry) => entry.id === space.id);
    return active ? {
      snapshot: { active, activeId: active.id, all: visible, visible, activeTransport: transport },
      selectSpace,
      store,
    } : null;
  }, [selectSpace, space.id, state.attention, state.spaces, store, transport]);

  return (
    <NativeSpacesContext value={spaces}>
      <TransportProvider transport={transport}>
        <PortOpenerContext value={portOpener}>
          <AccountContext value={{ signOut: forget }}>
            {rejected ? (
              <main className="mx-auto flex min-h-dvh w-full max-w-chat flex-col gap-4 p-6">
                <Notice tone="error">{rejected === 4400 ? "Firelink 协议版本不兼容" : "Firelink 拒绝连接，请重新配对"}</Notice>
                <RemoveFirelink />
                {addSpace}
              </main>
            ) : (
              <MainScreen key={navigation.id} initial={navigation.place} onPlace={(place: Place) => store.setPlace(space.id, place)}
                pairRequestRoutes={pairRequestRoutes} />
            )}
          </AccountContext>
        </PortOpenerContext>
      </TransportProvider>
    </NativeSpacesContext>
  );
}

function Opening() {
  return <main className="mx-auto w-full max-w-md p-6"><Notice tone="progress">正在打开 Bonfire</Notice></main>;
}
