import { useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { failureText, HubPluginDecideLostError } from "@/model/transport";
import type { HubPluginToolApprovalView } from "@/model/types";
import { hubPluginCallContext, prettyPluginArgs } from "@/net/hubPluginData";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";

/**
 * One pending Firelink plugin tool call (docs/layout.md 12.8, ui-guidelines 6.7).
 * Arguments start expanded; 批准 is offered only while they are on screen.
 */
export function HubPluginApprovalCard({
  approval,
  onLost,
}: {
  approval: HubPluginToolApprovalView;
  onLost?: (message: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const [expanded, setExpanded] = useState(true);
  const [busy, setBusy] = useState<"approve" | "deny" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const argsVisible = expanded;
  const pretty = prettyPluginArgs(approval.args);
  const ctx = hubPluginCallContext(approval, hub.sessions);
  const who = [ctx.roleLabel, ctx.sessionTitle].filter(Boolean).join(" · ");

  const decide = async (approve: boolean) => {
    if (approve && !argsVisible) return;
    if (busy) return;
    setBusy(approve ? "approve" : "deny");
    setError(null);
    try {
      await transport.decideHubPlugin(approval.id, approve);
    } catch (e) {
      if (e instanceof HubPluginDecideLostError) {
        onLost?.(e.message);
        setError(e.message);
        return;
      }
      setError(failureText("没处理成", e));
    } finally {
      setBusy(null);
    }
  };

  return (
    <Card accent="waiting" padding="md">
      <div className="flex flex-col gap-3">
        <div className="flex flex-col gap-0.5">
          <div className="flex flex-wrap items-baseline gap-2">
            <code className="font-mono text-base font-medium text-text">{approval.pluginId || "插件"}</code>
            <code className="font-mono text-sm text-secondary">{approval.command || "工具"}</code>
          </div>
          {who ? <p className="text-xs text-secondary">{who}</p> : null}
        </div>
        <div className="flex">
          <Button
            variant="ghost"
            size="sm"
            onClick={() => setExpanded((on) => !on)}
            aria-expanded={argsVisible}
          >
            {argsVisible ? "收起参数" : "展开参数"}
          </Button>
        </div>
        {argsVisible ? (
          <div className="overflow-hidden rounded-lg bg-surface-sunken">
            <ScrollArea edgeFade fadeFrom="sunken" aria-label="调用参数" className="max-h-60">
              <pre className="p-3 font-mono text-xs break-all whitespace-pre-wrap text-text">{pretty}</pre>
            </ScrollArea>
          </div>
        ) : null}
        {error ? <Notice tone="warning">{error}</Notice> : null}
        <div className="flex flex-wrap gap-2">
          {argsVisible ? (
            <Button variant="primary" size="sm" busy={busy === "approve"} disabled={Boolean(busy)} onClick={() => void decide(true)}>
              批准
            </Button>
          ) : null}
          <Button variant="secondary" size="sm" busy={busy === "deny"} disabled={Boolean(busy)} onClick={() => void decide(false)}>
            拒绝
          </Button>
        </div>
      </div>
    </Card>
  );
}
