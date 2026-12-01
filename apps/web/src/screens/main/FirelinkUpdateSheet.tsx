import { useHub } from "@/model/hub";
import type { HubView } from "@/model/types";
import { FIRELINK_UPDATE_COMMAND } from "@/model/updates";
import { Button } from "@/ui/Button";
import { Sheet } from "@/ui/Sheet";

import { CopyableCommand } from "./CopyableCommand";

type HubUpdate = NonNullable<HubView["firelinkUpdate"]>;

/** Owners only see a Firelink update row when a positive build is advertised. */
export function hasFirelinkUpdate(hub: Pick<HubView, "role" | "firelinkUpdate">): boolean {
  return hub.role === "owner" && (hub.firelinkUpdate?.build ?? 0) > 0;
}

/** Human-readable update label matching Android (`0.4.0（build 412）`, or `build 412`). */
export function firelinkUpdateLabel(update: HubUpdate): string {
  const version = update.version.trim();
  return version ? `${version}（build ${update.build}）` : `build ${update.build}`;
}

/**
 * Newer Firelink notice sheet (docs/protocol.md §3.6): clients cannot upgrade the
 * server binary themselves, so owners get the current/target build and a
 * copyable server command with clear restart expectations.
 */
export function FirelinkUpdateSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { hub } = useHub();
  const update = hub.firelinkUpdate;
  if (!hasFirelinkUpdate(hub) || !update) return null;

  const running = hub.connected ? hub.serverVersion?.trim() : "";

  return (
    <Sheet open={open} onOpenChange={onOpenChange} title="Firelink 有新版">
      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-1">
          {running ? <p className="text-sm text-secondary">{`当前版本 ${running}`}</p> : null}
          <p className="text-base font-medium text-text">{`新版本 ${firelinkUpdateLabel(update)}`}</p>
        </div>
        <div className="flex flex-col gap-2">
          <p className="text-sm text-secondary">在服务器上运行：</p>
          <CopyableCommand command={FIRELINK_UPDATE_COMMAND} label="更新命令" />
          <p className="text-sm text-secondary">核对签名后换上新版并重启 Firelink，客户端会自动重连。</p>
        </div>
        <div className="flex justify-end pt-2">
          <Button variant="primary" onClick={() => onOpenChange(false)}>
            好
          </Button>
        </div>
      </div>
    </Sheet>
  );
}
