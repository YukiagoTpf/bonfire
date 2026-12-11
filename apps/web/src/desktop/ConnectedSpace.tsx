import { useEffect, useState, useSyncExternalStore, type RefObject } from "react";

import { AccountContext } from "@/model/account";
import { TransportProvider } from "@/model/hub";
import { LocalMachine, runsOnMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { HubTransport } from "@/net/HubTransport";
import { MainScreen } from "@/screens/main/MainScreen";
import NewSession from "@/screens/main/NewSessionForm";
import { Notice } from "@/ui/Notice";
import { SkeletonRow } from "@/ui/Skeleton";

import type { DesktopBridge, LocalMachineIdentity, LocalStatus, Space } from "./bridge";
import LocalPanel from "./LocalPanel";
import { desktopSocket } from "./socket";

interface Props {
  space: Space;
  bridge: DesktopBridge;
  initialRoute?: string;
  local: LocalStatus;
  machineId?: string;
  localIdentity?: LocalMachineIdentity;
  homeHub: string | null;
  localOpen: boolean;
  setLocalOpen(open: boolean): void;
  localRef: RefObject<HTMLButtonElement | null>;
}

/**
 * Connected desktop space wrapper: binds `HubTransport`, reports desktop focus/attention
 * to the Electron bridge, and wires the 「本机」 side panel and 「新建会话」 sheet.
 */
export default function ConnectedSpace(props: Props) {
  const { space, bridge } = props;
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
      <div className="mx-auto flex w-full max-w-chat flex-col gap-3 p-6">
        {rejected ? (
          <Notice tone="error">
            {rejected === 4400 ? "Firelink 协议版本不兼容" : "Firelink 拒绝连接，请重新配对"}
          </Notice>
        ) : (
          <>
            <Notice tone="progress">正在打开连接</Notice>
            <SkeletonRow />
          </>
        )}
      </div>
      <LocalPanel bridge={bridge} local={props.local} homeHub={props.homeHub} open={props.localOpen}
        close={() => props.setLocalOpen(false)} finalFocus={props.localRef} />
    </>
  );
  return <SpaceScreen transport={transport} {...props} />;
}

/** Desktop tray / dock counts: excludes pane-unverified (hidden) sessions just like the sidebar and home model. */
export function spaceAttentionCounts(
  snapshot: HubSnapshot,
  machineId?: string,
): { waiting: number; localWorking: number | undefined; localWaiting: number | undefined } {
  const waiting = snapshot.sessions.filter(
    (entry) => !entry.paneUnverified && !entry.ended && entry.attention === "waiting",
  ).length;
  const localSessions =
    machineId && snapshot.machines.some((machine) => machine.id === machineId && machine.online && !machine.chained)
      ? snapshot.sessions.filter(
          (entry) => !entry.paneUnverified && !entry.ended && !entry.sleeping && runsOnMachine(entry.id, machineId),
        )
      : undefined;
  return {
    waiting,
    localWorking: localSessions?.filter((entry) => entry.attention === "working").length,
    localWaiting: localSessions?.filter((entry) => entry.attention === "waiting").length,
  };
}

function SpaceScreen({ transport, space, bridge, initialRoute, local, machineId, localIdentity, homeHub, localOpen, setLocalOpen, localRef }: Props & { transport: HubTransport }) {
  const snapshot = useSyncExternalStore(
    (listener) => transport.subscribe(listener),
    () => transport.getSnapshot(),
  );
  const [route, setRoute] = useState(initialRoute);
  const [launching, setLaunching] = useState(false);
  const [launchEnv, setLaunchEnv] = useState<string>();
  useEffect(() => bridge.onRoute(setRoute), [bridge]);
  const { waiting, localWorking, localWaiting } = spaceAttentionCounts(snapshot, machineId);
  const connected = snapshot.hub.connected;
  useEffect(() => bridge.connection(connected, waiting, localWorking, localWaiting), [bridge, connected, waiting, localWorking, localWaiting]);
  const target = route && snapshot.sessions.some((entry) => entry.id === route) ? route : undefined;
  const canNewSession = connected && snapshot.hub.role === "owner" && snapshot.envs.length > 0;
  const openSession = (id: string) => { setRoute(id); setLocalOpen(false); };
  return (
    <TransportProvider transport={transport}>
      <AccountContext value={{ signOut: () => bridge.forget() }}>
        <LocalMachine value={{ spaceId: space.id, machineId, identity: localIdentity, inDesktop: true }}>
          <div data-desktop-space-enter="" className="h-full motion-fade">
            <MainScreen key={target ?? "workspace"} initial={target ? { page: "agents", session: target } : undefined} />
          </div>
          <LocalPanel
            local={local}
            machineId={machineId}
            snapshot={snapshot}
            homeHub={homeHub}
            bridge={bridge}
            open={localOpen}
            close={() => setLocalOpen(false)}
            onClosed={() => { setLaunching(false); setLaunchEnv(undefined); }}
            finalFocus={localRef}
            openSession={openSession}
            newSession={canNewSession ? (envKey) => {
              setLaunchEnv(envKey);
              setLaunching(true);
            } : undefined}
            launcher={launching ? (
              <NewSession
                envs={snapshot.envs}
                machines={snapshot.machines}
                initialEnvKey={launchEnv}
                machineId={machineId}
                transport={transport}
                close={() => { setLaunching(false); setLaunchEnv(undefined); }}
                opened={openSession}
              />
            ) : undefined}
          />
        </LocalMachine>
      </AccountContext>
    </TransportProvider>
  );
}
