import { use, useEffect, useState, useSyncExternalStore } from "react";

import { AccountContext } from "@/model/account";
import { TransportProvider } from "@/model/hub";
import { LocalMachine, runsOnMachine } from "@/model/localMachine";
import { SidebarStart } from "@/model/sidebarStart";
import { HubTransport } from "@/net/HubTransport";
import { MainScreen } from "@/screens/main/MainScreen";

import type { DesktopBridge, LocalStatus, Space } from "./bridge";
import LocalPanel, { localLabel } from "./LocalPanel";
import NewSession from "./NewSession";
import { desktopSocket } from "./socket";

interface Props {
  space: Space;
  bridge: DesktopBridge;
  initialRoute?: string;
  local: LocalStatus;
  machineId?: string;
  homeHub: string | null;
  localOpen: boolean;
  setLocalOpen(open: boolean): void;
}

export default function ConnectedSpace(props: Props) {
  const { space, bridge } = props;
  const sidebarStart = use(SidebarStart);
  const [transport, setTransport] = useState<HubTransport>();
  const [rejected, setRejected] = useState(0);
  useEffect(() => {
    let live = true;
    let focused = document.hasFocus();
    const t = new HubTransport({
      url: space.origin,
      expectedHubId: space.id,
      deviceId: space.deviceId,
      hubName: space.label,
      appVersion: BONFIRE_APP_VERSION,
      platform: "desktop",
      socket: () => desktopSocket(bridge),
      visible: () => focused && document.visibilityState === "visible",
      onVisibility: (listener) => bridge.onState((state) => {
        if (focused === state.focused) return;
        focused = state.focused;
        listener();
      }),
      onRejected: setRejected,
    });
    t.start();
    queueMicrotask(() => { if (live) setTransport(t); });
    return () => { live = false; t.stop(); };
  }, [space.id, space.deviceId, space.origin, space.label, bridge]);

  if (!transport || rejected) return (
    <>
      {sidebarStart && <aside className="w-56 border-r border-border bg-surface-sunken">{sidebarStart}</aside>}
      <div role={rejected ? "alert" : undefined} className="p-6 text-sm text-secondary">
        {!rejected ? "正在打开连接" : rejected === 4400 ? "Firelink 协议版本不兼容" : "Firelink 拒绝连接，请重新配对"}
      </div>
      {props.localOpen && <LocalPanel bridge={bridge} local={props.local} homeHub={props.homeHub} close={() => props.setLocalOpen(false)} />}
    </>
  );
  return <SpaceScreen transport={transport} {...props} />;
}

function SpaceScreen({ transport, bridge, initialRoute, local, machineId, homeHub, localOpen, setLocalOpen }: Props & { transport: HubTransport }) {
  const snapshot = useSyncExternalStore(
    (listener) => transport.subscribe(listener),
    () => transport.getSnapshot(),
  );
  const [route, setRoute] = useState(initialRoute);
  const [launching, setLaunching] = useState(false);
  useEffect(() => bridge.onRoute(setRoute), [bridge]);
  const waiting = snapshot.sessions.filter((entry) => !entry.ended && entry.attention === "waiting").length;
  const connected = snapshot.hub.connected;
  const localSessions = machineId && snapshot.machines.some((machine) => machine.id === machineId && machine.online && !machine.chained)
    ? snapshot.sessions.filter((entry) => !entry.ended && !entry.sleeping && runsOnMachine(entry.id, machineId)) : undefined;
  const localWorking = localSessions?.filter((entry) => entry.attention === "working").length;
  const localWaiting = localSessions?.filter((entry) => entry.attention === "waiting").length;
  useEffect(() => bridge.connection(connected, waiting, localWorking, localWaiting), [bridge, connected, waiting, localWorking, localWaiting]);
  const target = route && snapshot.sessions.some((entry) => entry.id === route) ? route : undefined;
  const envs = snapshot.envs.filter((env) => env.online && (env.hostKind === "runtime" || env.hostKind === "herdr"));
  const openSession = (id: string) => { setRoute(id); setLaunching(false); setLocalOpen(false); };
  return (
    <TransportProvider transport={transport}>
      <AccountContext value={{ signOut: () => bridge.forget() }}>
        <LocalMachine value={{ machineId, label: localLabel[local.state], open: () => setLocalOpen(true) }}>
          <div className="h-full" inert={localOpen}>
            <MainScreen key={target ?? "workspace"} initial={target ? { page: "agents", session: target } : undefined} />
          </div>
          {localOpen && <div hidden={launching}>
            <LocalPanel local={local} machineId={machineId} snapshot={snapshot} homeHub={homeHub} bridge={bridge}
              close={() => setLocalOpen(false)} openSession={openSession}
              newSession={connected && snapshot.hub.role === "owner" && envs.length ? () => setLaunching(true) : undefined} />
          </div>}
          {launching && <NewSession envs={envs} machineId={machineId} transport={transport} close={() => setLaunching(false)} opened={openSession} />}
        </LocalMachine>
      </AccountContext>
    </TransportProvider>
  );
}
