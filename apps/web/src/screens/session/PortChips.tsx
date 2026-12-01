import { use, useCallback, useEffect, useMemo, useRef, useState, type ComponentType, type ReactNode } from "react";

import { useOptionalTransport } from "@/model/hub";
import { namedPorts, PortOpenerContext } from "@/model/ports";
import { failureText } from "@/model/transport";
import type { SessionView } from "@/model/types";
import { refParts } from "@/net/fleet";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { WebIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";

interface ProbedState {
  scope: string;
  titles: Readonly<Record<number, string | null>>;
}

/**
 * Quiet localhost-port pills rendered under a finished assistant reply when
 * the session runs in a `tunnel`-capable environment on an owner device and
 * a platform `PortOpener` is provided (docs/protocol.md §9.6).
 */
export function PortChips({
  session,
  text,
  streaming = false,
  Wrapper,
}: {
  session?: SessionView;
  text?: string;
  streaming?: boolean;
  /** Optional container component rendered only when at least one port chip displays. */
  Wrapper?: ComponentType<{ children: ReactNode }>;
}) {
  const opener = use(PortOpenerContext);
  const transport = useOptionalTransport();
  const allowed = Boolean(opener && session && text && !streaming && transport?.canForwardPorts(session));
  const parts = session ? refParts(session.id) : null;
  const ports = useMemo(() => (allowed && text ? namedPorts(text) : []), [allowed, text]);
  const validSource = Boolean(allowed && parts?.machineId && parts.envId && ports.length > 0);
  const machineId = parts?.machineId ?? "";
  const envId = parts?.envId ?? "";
  const portKey = ports.map((entry) => entry.port).join(",");
  const scope = validSource ? `${machineId}\0${envId}\0${portKey}` : "";

  const mountedRef = useRef(true);
  const activeScopeRef = useRef(scope);

  const [openingPort, setOpeningPort] = useState<number | null>(null);
  const [openError, setOpenError] = useState<string | null>(null);
  const [probed, setProbed] = useState<ProbedState>({ scope: "", titles: {} });

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    activeScopeRef.current = scope;
  }, [scope]);

  const probePorts = useCallback(
    (isStale?: () => boolean) => {
      if (!validSource || !opener) return;
      const runScope = scope;
      for (const { port } of ports) {
        void opener
          .title(machineId, envId, port)
          .then(
            (title) => title,
            () => null,
          )
          .then((title) => {
            if (!mountedRef.current || isStale?.() || activeScopeRef.current !== runScope) return;
            setProbed((prev) => ({
              scope: runScope,
              titles: { ...(prev.scope === runScope ? prev.titles : {}), [port]: title },
            }));
          });
      }
    },
    [validSource, opener, scope, ports, machineId, envId],
  );

  useEffect(() => {
    let cancelled = false;
    probePorts(() => cancelled);
    return () => {
      cancelled = true;
    };
  }, [probePorts]);

  if (!validSource || !opener) return null;

  const titles = probed.scope === scope ? probed.titles : {};

  async function onOpenPort(port: number, path: string) {
    if (!opener || openingPort !== null) return;
    setOpeningPort(port);
    setOpenError(null);
    try {
      await opener.open(machineId, envId, port, path);
    } catch (error) {
      setOpenError(failureText("打不开页面", error));
    } finally {
      setOpeningPort(null);
      probePorts();
    }
  }

  const content = (
    <div data-port-chips="" className="flex min-w-0 flex-col gap-1.5">
      <div className="flex flex-wrap items-center gap-2">
        {ports.map(({ port, path }) => {
          const hasResult = Object.hasOwn(titles, port);
          const result = hasResult ? titles[port] : undefined;
          const down = result === null;
          const chipLabel = down
            ? `:${port} · 没在运行`
            : result && result.trim()
              ? `:${port} · ${result.trim()}`
              : `:${port}`;
          return (
            <Button
              key={port}
              size="sm"
              shape="pill"
              variant={down ? "ghost" : "secondary"}
              busy={openingPort === port}
              disabled={openingPort !== null}
              data-port-chip={String(port)}
              data-port-down={down ? "true" : undefined}
              onClick={() => void onOpenPort(port, path)}
            >
              <WebIcon aria-hidden />
              <span className={cn("max-w-56 truncate tabular-nums", down && "text-tertiary")}>{chipLabel}</span>
            </Button>
          );
        })}
      </div>
      {openError ? (
        <Notice tone="error" onDismiss={() => setOpenError(null)}>
          {openError}
        </Notice>
      ) : null}
    </div>
  );

  return Wrapper ? <Wrapper>{content}</Wrapper> : content;
}
