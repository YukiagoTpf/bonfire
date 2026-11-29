import { useEffect, useMemo, useRef, useState } from "react";

import { AccountContext, type Account } from "@/model/account";
import { TransportProvider } from "@/model/hub";
import { HubTransport } from "@/net/HubTransport";
import { clientUrl, logout, wsUrlForOrigin, type Pairing } from "@/net/pairing";
import { MainScreen } from "@/screens/main/MainScreen";
import { SpaceManager, SpacesProvider, useSpaces } from "@/spaces";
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

/** Drives MainScreen strictly from the active space's Transport; each space gets its own key and saved place. */
function ConnectedSpacesShell({ manager, account }: { manager: SpaceManager; account: Account | null }) {
  const spaces = useSpaces();
  if (!spaces) return <ConnectingShell />;
  return (
    <TransportProvider transport={spaces.activeTransport}>
      <AccountContext value={account}>
        <MainScreen
          key={spaces.activeId}
          initial={manager.getPlace(spaces.activeId)}
          onPlace={(place) => manager.setPlace(spaces.activeId, place)}
        />
      </AccountContext>
    </TransportProvider>
  );
}

/**
 * The paired app: owns SpaceManager (serving hub HubTransport + one HubTransport
 * per configured extra space) and MainScreen.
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
  const [bundle, setBundle] = useState<{ serving: HubTransport; manager: SpaceManager } | null>(null);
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
    const serving = new HubTransport({
      url: clientUrl(),
      deviceId: pairing.device_id,
      hubName: pairing.hub_name || "Firelink",
      appVersion: BONFIRE_APP_VERSION,
      onRejected: (code) => queueMicrotask(() => (leaving.current ? undefined : turnedAwayRef.current(code))),
    });
    serving.start();

    const manager = new SpaceManager({
      servingName: pairing.hub_name || "Firelink",
      servingTransport: serving,
      createTransport: (record, hooks) => {
        const extra = new HubTransport({
          spaceId: record.id,
          baseUrl: record.url,
          authToken: record.token,
          url: wsUrlForOrigin(record.url),
          deviceId: record.deviceId,
          hubName: record.hubName,
          appVersion: BONFIRE_APP_VERSION,
          onRejected: (code) => queueMicrotask(() => hooks.onRejected(code)),
        });
        extra.start();
        return { transport: extra, stop: () => extra.stop() };
      },
    });
    manager.start();

    setBundle({ serving, manager });
    return () => {
      manager.stop();
      serving.stop();
    };
  }, [pairing]);

  const account = useMemo<Account | null>(
    () =>
      bundle && {
        signOut: async () => {
          leaving.current = true;
          try {
            await logout();
          } catch (e) {
            leaving.current = false;
            throw e;
          }
          bundle.manager.stop();
          bundle.serving.stop();
          signedOutRef.current();
        },
      },
    [bundle],
  );

  if (!bundle) return <ConnectingShell />;
  return (
    <TooltipProvider>
      <SpacesProvider manager={bundle.manager}>
        <ConnectedSpacesShell manager={bundle.manager} account={account} />
      </SpacesProvider>
    </TooltipProvider>
  );
}
