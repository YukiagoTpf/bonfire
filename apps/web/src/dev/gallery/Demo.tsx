import { useState, type ReactNode } from "react";

import { TransportProvider } from "@/model/hub";
import { SessionView } from "@/screens/session/SessionView";

import { FakeTransport } from "../FakeTransport";
import type { Scenario } from "../fixtures/scenarios";

/**
 * A fake Firelink playing one scenario, for everything under it. Its
 * timers are short and end by themselves, so it is not disposed on
 * unmount (StrictMode's test unmount would cut a stream short).
 */
export function Demo({ scenario, children }: { scenario: Scenario; children: ReactNode }) {
  const [transport] = useState(() => new FakeTransport(scenario));
  return <TransportProvider transport={transport}>{children}</TransportProvider>;
}

/**
 * The session page on its own, as layout D shows it (no Workers, no
 * 「队伍」); links to other sessions open in place.
 */
export function SessionDemo({ initial }: { initial: string }) {
  const [stack, setStack] = useState<string[]>([initial]);
  const current = stack.at(-1) ?? initial;
  return (
    <div className="h-dvh">
      <SessionView
        key={current}
        sessionId={current}
        teamTab={false}
        onOpenSession={(id) => setStack((s) => [...s, id])}
        onBack={stack.length > 1 ? () => setStack((s) => s.slice(0, -1)) : undefined}
      />
    </div>
  );
}
