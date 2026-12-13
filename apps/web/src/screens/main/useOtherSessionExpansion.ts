import { useState } from "react";

import { useTransport } from "@/model/hub";

// Keep explicit choices across navigation and remounts, scoped to this connection's lifetime.
const choices = new WeakMap<ReturnType<typeof useTransport>, ReadonlyMap<string, boolean>>();

export function useOtherSessionExpansion() {
  const transport = useTransport();
  const [state, setState] = useState(() => ({ transport, overrides: choices.get(transport) }));
  const overrides = state.transport === transport ? state.overrides : choices.get(transport);
  if (state.transport !== transport) setState({ transport, overrides });
  return (machine: string, expandedByDefault: boolean) => {
    const open = overrides?.get(machine) ?? expandedByDefault;
    const toggle = () => {
      const next = new Map(choices.get(transport)).set(machine, !open);
      choices.set(transport, next);
      setState({ transport, overrides: next });
    };
    return { open, toggle };
  };
}
