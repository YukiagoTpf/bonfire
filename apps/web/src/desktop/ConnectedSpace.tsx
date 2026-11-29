import { useEffect, useState, useSyncExternalStore } from "react";

import { AccountContext } from "@/model/account";
import { TransportProvider } from "@/model/hub";
import { HubTransport } from "@/net/HubTransport";
import { MainScreen } from "@/screens/main/MainScreen";
import { TooltipProvider } from "@/ui/Tooltip";

import type { DesktopBridge, Space } from "./bridge";
import { desktopSocket } from "./socket";

export default function ConnectedSpace({ space, bridge, initialRoute }: { space: Space; bridge: DesktopBridge; initialRoute?: string }) {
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

  if (!transport) return <div className="p-6 text-sm text-secondary">正在打开连接</div>;
  if (rejected) return <div role="alert" className="p-6 text-sm">{rejected === 4400 ? "Firelink 协议版本不兼容" : "Firelink 拒绝连接，请重新配对"}</div>;
  return <SpaceScreen transport={transport} bridge={bridge} initialRoute={initialRoute} />;
}

function SpaceScreen({ transport, bridge, initialRoute }: { transport: HubTransport; bridge: DesktopBridge; initialRoute?: string }) {
  const snapshot = useSyncExternalStore(
    (listener) => transport.subscribe(listener),
    () => transport.getSnapshot(),
  );
  const [route, setRoute] = useState(initialRoute);
  useEffect(() => bridge.onRoute(setRoute), [bridge]);
  const waiting = snapshot.sessions.filter((entry) => !entry.ended && entry.attention === "waiting").length;
  const connected = snapshot.hub.connected;
  useEffect(() => bridge.connection(connected, waiting), [bridge, connected, waiting]);
  const target = route && snapshot.sessions.some((entry) => entry.id === route) ? route : undefined;
  return (
    <TooltipProvider>
      <TransportProvider transport={transport}>
        <AccountContext value={{ signOut: () => bridge.forget() }}>
          <MainScreen key={target ?? "workspace"} initial={target ? { page: "agents", session: target } : undefined} />
        </AccountContext>
      </TransportProvider>
    </TooltipProvider>
  );
}
