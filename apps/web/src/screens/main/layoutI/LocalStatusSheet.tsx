import { useHub } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { StatusMark } from "@/ui/agent";
import { Badge } from "@/ui/Badge";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { ComputerIcon } from "@/ui/icons";
import { SectionHeader } from "@/ui/SectionHeader";
import { Sheet } from "@/ui/Sheet";

import { localHealthSummary, pickOverviewMachine } from "./localOverview";

/**
 * Browser-web 「本机」 status drawer (design-system 7.4):
 * shown when clicking the 「本机」 status button outside Electron (where `LocalPanel`
 * is mounted by `DesktopFrame`). Displays daemon, herdr, and runtime health from fleet.
 */
export function LocalStatusSheet({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const hub = useHub();
  const local = useLocalMachine();
  const selection = pickOverviewMachine(hub, local?.machineId, { inDesktop: local?.inDesktop });
  const machine = selection.machine;
  const health = localHealthSummary(hub, machine);
  const envs = [...health.runtimeEnvs, ...health.herdrEnvs];

  return (
    <Sheet open={open} onOpenChange={onOpenChange} title={selection.isLocal ? "本机" : "电脑状态"}>
      <div data-web-local-drawer="" className="flex flex-col gap-6">
        <section aria-label="服务状态" className="flex flex-col gap-2">
          <SectionHeader inset title="本机服务" />
          {machine ? (
            <Card>
              <div className="flex items-center gap-3">
                <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-md bg-surface-sunken text-secondary">
                  <ComputerIcon className="size-4" />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="truncate text-base font-medium text-text">{machine.name}</p>
                  <div className="flex flex-wrap items-center gap-1.5 text-xs text-secondary tabular-nums">
                    <StatusMark state={health.daemonOnline ? "online" : "offline"} slot={false} />
                    <span>{health.daemonOnline ? "在线" : "离线"}</span>
                    {health.daemonBuild ? <span>{`· build ${health.daemonBuild}`}</span> : null}
                    {machine.behind ? <Badge tone="warning">旧版</Badge> : null}
                  </div>
                </div>
              </div>
            </Card>
          ) : (
            <EmptyState icon={ComputerIcon} title="没有连接本机服务" detail="在桌面端或配对电脑后，可在这里查看服务和环境状态。" />
          )}
        </section>

        {machine ? (
          <section aria-label="环境状态" className="flex flex-col gap-2">
            <SectionHeader inset title="环境" count={envs.length || undefined} />
            {envs.length > 0 ? (
              <Card padding="none">
                <ul className="divide-y divide-border">
                  {envs.map((env) => {
                    const ready = machine.online && (env.online || env.hostState === "ready");
                    const starting = machine.online && !ready && env.hostState === "starting";
                    const label = ready ? "在线" : starting ? "启动中" : env.hostKind === "herdr" ? "herdr 未运行" : "离线";
                    return (
                      <li key={env.envId} className="flex min-h-ctl-row items-center justify-between gap-3 px-4 py-1.5">
                        <div className="flex min-w-0 flex-1 flex-col">
                          <span className="truncate text-sm font-medium text-text">{env.name}</span>
                          <span className="truncate text-xs text-secondary">
                            {env.hostKind === "runtime" ? "运行时" : env.hostKind}
                          </span>
                        </div>
                        <span className="inline-flex shrink-0 items-center gap-1.5 text-xs text-secondary whitespace-nowrap">
                          <StatusMark state={ready ? "online" : starting ? "working" : "offline"} slot={false} />
                          <span>{label}</span>
                        </span>
                      </li>
                    );
                  })}
                </ul>
              </Card>
            ) : (
              <EmptyState icon={ComputerIcon} title="没有可用环境" detail="这台电脑尚未上报运行时或 herdr 环境。" />
            )}
          </section>
        ) : null}
      </div>
    </Sheet>
  );
}
