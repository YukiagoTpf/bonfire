import { useState, type ReactNode } from "react";

import { TransportProvider } from "@/model/hub";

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
