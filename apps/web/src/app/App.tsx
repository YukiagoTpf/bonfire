import { useEffect, useMemo, useRef, useState } from "react";

import { AccountContext, type Account } from "@/model/account";
import { TransportProvider } from "@/model/hub";
import { HubTransport } from "@/net/HubTransport";
import { CLOSE } from "@/net/link";
import { clientUrl, forgetPairing, loadPairing, logout, savePairing, type Pairing } from "@/net/pairing";
import { MainScreen } from "@/screens/main/MainScreen";
import { EmptyState } from "@/ui/EmptyState";
import { TooltipProvider } from "@/ui/Tooltip";

import { PairScreen } from "./PairScreen";

/**
 * The development server's pairing (vite.config.ts): with BONFIRE_DEV_TOKEN
 * it adds the token to what it passes to the hub, so there is nothing to
 * pair. Always undefined in the production build.
 */
const DEV_PAIRING: Pairing | undefined = BONFIRE_DEV_DEVICE_ID ? { hub_id: "", hub_name: "Firelink", device_id: BONFIRE_DEV_DEVICE_ID, role: "owner" } : undefined;

/** Why the hub turned this browser away, and whether pairing again helps (docs/protocol.md §3.3). */
function turnedAway(code: number): { said: string; pairAgain: boolean } {
  switch (code) {
    case CLOSE.auth:
      return { said: "这个浏览器的配对失效了，重新配对一次", pairAgain: true };
    case CLOSE.revoked:
      return { said: "这个浏览器在 Firelink 上被移除了，要用就重新配对", pairAgain: true };
    case CLOSE.version:
      return { said: "Firelink 和这个网页的版本对不上，刷新页面；还不行就升级 Firelink", pairAgain: false };
    default:
      return { said: "连接被 Firelink 挤掉了，刷新页面再连", pairAgain: false };
  }
}

/**
 * The production app: pairing, then the main screen on the real
 * connection to the Firelink this page is served from (docs/web-ui.md 8).
 * The gallery and the fixtures are left out of this build (docs/web-ui.md 6).
 */
export function App() {
  const [pairing, setPairing] = useState<Pairing | undefined>(() => loadPairing() ?? DEV_PAIRING);
  const [said, setSaid] = useState<string | undefined>();
  const [stuck, setStuck] = useState<string | undefined>();

  if (stuck) {
    return (
      <main className="flex min-h-dvh items-center justify-center bg-bg">
        <EmptyState title="没连上 Firelink" detail={stuck} />
      </main>
    );
  }
  if (!pairing) {
    return (
      <PairScreen
        said={said}
        onPaired={(p) => {
          savePairing(p);
          setSaid(undefined);
          setPairing(p);
        }}
      />
    );
  }
  return (
    <Connected
      key={pairing.device_id}
      pairing={pairing}
      onSignedOut={() => {
        forgetPairing(pairing.device_id);
        setPairing(undefined);
      }}
      onTurnedAway={(code) => {
        const { said: why, pairAgain } = turnedAway(code);
        if (!pairAgain) {
          setStuck(why);
          return;
        }
        forgetPairing(pairing.device_id);
        setSaid(why);
        setPairing(undefined);
      }}
    />
  );
}

function Connected({ pairing, onSignedOut, onTurnedAway }: { pairing: Pairing; onSignedOut: () => void; onTurnedAway: (code: number) => void }) {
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

  if (!transport) return null;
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
