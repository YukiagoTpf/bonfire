import { useEffect, useMemo, useRef, useState } from "react";

import { AccountContext, type Account } from "@/model/account";
import { TransportProvider } from "@/model/hub";
import { HubTransport } from "@/net/HubTransport";
import { clientUrl, logout, type Pairing } from "@/net/pairing";
import { MainScreen } from "@/screens/main/MainScreen";
import { Spinner } from "@/ui/Spinner";
import { TooltipProvider } from "@/ui/Tooltip";

/** Full-viewport placeholder while ConnectedApp or HubTransport initializes (ui-guidelines 5.2, 5.3, 9.7). */
export function ConnectingShell() {
  return (
    <main data-loading-chunk="app" className="flex min-h-dvh items-center justify-center bg-bg">
      <output className="flex items-center gap-2 text-sm text-secondary">
        <Spinner size="sm" />
        <span>正在连上 Firelink</span>
      </output>
    </main>
  );
}

/**
 * The paired app: owns HubTransport (WebSocket + protobuf) and MainScreen.
 * Lazy-loaded from App.tsx so unpaired browsers never download the hub stack
 * or the main layouts on the pairing screen.
 */
export default function ConnectedApp({
  pairing,
  onSignedOut,
  onTurnedAway,
}: {
  pairing: Pairing;
  onSignedOut: () => void;
  onTurnedAway: (code: number) => void;
}) {
  const [transport, setTransport] = useState<HubTransport | null>(null);
  const turnedAwayRef = useRef(onTurnedAway);
  const signedOutRef = useRef(onSignedOut);
  /** Signing out: the hub closes this browser's sockets with 4410 as it revokes it, which is not news here. */
  const leaving = useRef(false);
  useEffect(() => {
    turnedAwayRef.current = onTurnedAway;
    signedOutRef.current = onSignedOut;
  });

  // Made in an effect, so StrictMode's second mount gets a fresh one: a stopped link never dials again.
  useEffect(() => {
    const t = new HubTransport({
      url: clientUrl(),
      deviceId: pairing.device_id,
      hubName: pairing.hub_name || "Firelink",
      appVersion: BONFIRE_APP_VERSION,
      onRejected: (code) => queueMicrotask(() => (leaving.current ? undefined : turnedAwayRef.current(code))),
    });
    t.start();
    setTransport(t);
    return () => t.stop();
  }, [pairing]);

  const account = useMemo<Account | null>(
    () =>
      transport && {
        signOut: async () => {
          leaving.current = true;
          try {
            await logout();
          } catch (e) {
            leaving.current = false;
            throw e;
          }
          transport.stop();
          signedOutRef.current();
        },
      },
    [transport],
  );

  if (!transport) return <ConnectingShell />;
  return (
    <TooltipProvider>
      <TransportProvider transport={transport}>
        <AccountContext value={account}>
          <MainScreen />
        </AccountContext>
      </TransportProvider>
    </TooltipProvider>
  );
}
