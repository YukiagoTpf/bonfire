import { useState } from "react";

import { CLOSE } from "@/net/closeCodes";
import { forgetPairing, loadPairing, savePairing, type Pairing } from "@/net/pairing";
import { EmptyState } from "@/ui/EmptyState";
import { lazyComponent } from "@/ui/lazyComponent";
import { PageChunkError } from "@/ui/PageChunkError";
import { Spinner } from "@/ui/Spinner";
import { ToastProvider } from "@/ui/Toast";

import { PairScreen } from "./PairScreen";

/** Full-viewport placeholder while the paired app chunk loads (ui-guidelines 5.2, 5.3, 9.7). */
function AppLoading() {
  return (
    <main data-loading-chunk="app" className="flex min-h-dvh items-center justify-center bg-bg">
      <output className="flex items-center gap-2 text-sm text-secondary">
        <Spinner size="sm" />
        <span>正在连上 Firelink</span>
      </output>
    </main>
  );
}

const connectedApp = lazyComponent<{
  pairing: Pairing;
  onSignedOut: () => void;
  onTurnedAway: (code: number) => void;
}>(
  () => import("./ConnectedApp"),
  () => <AppLoading />,
  () => <PageChunkError />,
);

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

  const content = stuck ? (
    <main className="flex min-h-dvh items-center justify-center bg-bg">
      <EmptyState title="没连上 Firelink" detail={stuck} />
    </main>
  ) : !pairing ? (
    <PairScreen
      said={said}
      onPaired={(p) => {
        savePairing(p);
        setSaid(undefined);
        setPairing(p);
      }}
    />
  ) : (
    <ConnectedAppView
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
  return <ToastProvider>{content}</ToastProvider>;
}

const ConnectedAppView = connectedApp.Component;
