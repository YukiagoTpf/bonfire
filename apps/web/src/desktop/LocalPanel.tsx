import { useEffect, useRef, useState } from "react";

import { runsOnMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { Button } from "@/ui/Button";

import type { DesktopBridge, LocalAction, LocalStatus } from "./bridge";

export const localLabel: Record<LocalStatus["state"], string> = {
  running: "运行中", stopped: "已停止", missing: "未安装", unknown: "状态待确认",
};

const findings: Record<string, string> = {
  cli_unavailable: "无法运行随包的本机状态检查。",
  ipc_unavailable: "发现服务或连接，但本机 IPC 没有正常响应。",
  binary_missing: "发现服务定义，但程序文件缺失。",
  files_present: "发现本机数据或程序文件，服务安装状态待确认。",
  service_unknown: "无法确认现有服务属于这份 Bonfire 安装。",
  custom_home: "当前使用自定义 BONFIRE_HOME，服务安装和启动请用原来的配置。",
};

interface Props {
  local: LocalStatus;
  bridge: DesktopBridge;
  close(): void;
  snapshot?: HubSnapshot;
  machineId?: string;
  homeHub?: string | null;
  openSession?(id: string): void;
  newSession?(): void;
}

export default function LocalPanel({ local, bridge, close, snapshot, machineId, homeHub, openSession, newSession }: Props) {
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const panel = useRef<HTMLElement>(null);
  useEffect(() => {
    const previous = document.activeElement;
    panel.current?.focus();
    return () => queueMicrotask(() => { if (previous instanceof HTMLElement && previous.isConnected) previous.focus(); });
  }, []);
  const machine = snapshot?.machines.find((item) => item.id === machineId && !item.chained);
  const envs = machine && snapshot ? snapshot.envs.filter((env) => env.machineId === machine.id && !env.chained) : [];
  const sessions = machine && snapshot ? snapshot.sessions.filter((session) =>
    runsOnMachine(session.id, machine.id) && !session.ended && !session.sleeping && session.attention !== "archived") : [];
  const action = (value: LocalAction) => {
    setError("");
    setPending(true);
    void bridge.localAction(value).catch(() => setError("操作未确认，请查看本机状态。"))
      .finally(() => setPending(false));
  };
  return (
    <section aria-label="本机" data-desktop-local-panel="" ref={panel} tabIndex={-1} className="bg-bg outline-none">
      <div className="mx-auto max-w-3xl space-y-6 p-6">
        <header className="flex items-center justify-between gap-3">
          <h1 className="text-xl font-medium">本机{machine ? ` · ${machine.name}` : ""}</h1>
          <Button variant="ghost" size="sm" onClick={close}>关闭本机</Button>
        </header>
        <section aria-label="Daemon 状态" className="space-y-2 rounded-lg border border-border p-4">
          <p><strong>Daemon {localLabel[local.state]}</strong>{local.version ? ` · ${local.version}${local.build ? ` (${local.build})` : ""}` : ""}</p>
          {local.finding && findings[local.finding] ? <p className="text-sm text-secondary">{findings[local.finding]}</p> : null}
          {local.state === "running" && !local.machineId ? <p className="text-sm text-secondary">在终端用机器配对码运行 <code>bonfire kindle</code>，把本机连到 Firelink。</p> : null}
          {homeHub ? <Button variant="secondary" size="sm" onClick={() => void bridge.switchSpace(homeHub).catch(() => setError("无法打开本机空间。"))}>打开本机空间</Button> : null}
          {(local.action || local.busy || pending) && <Button disabled={!local.action || pending} busy={local.busy || pending} onClick={() => { if (local.action) action(local.action); }}>
            {local.action === "install" ? "安装 daemon" : local.action === "start" ? "启动 daemon" : "正在处理"}
          </Button>}
          {error && <p role="alert" className="text-sm text-danger">{error}</p>}
        </section>
        <section aria-label="本机环境" className="space-y-2">
          <h2 className="font-medium">环境</h2>
          {envs.length ? <ul className="divide-y divide-border rounded-lg border border-border">
            {envs.map((env) => <li key={env.envId} className="flex justify-between gap-3 px-3 py-2 text-sm">
              <span>{env.name}</span><span className="shrink-0 text-secondary">{env.online ? "在线" : "离线"}</span>
            </li>)}
          </ul> : <p className="text-sm text-secondary">{machine ? "暂时没有环境" : "本机环境会显示在它配对的 Firelink 空间"}</p>}
        </section>
        <section aria-label="本机运行中的 agent" className="space-y-2">
          <div className="flex items-center justify-between gap-2">
            <h2 className="font-medium">运行中的 agent</h2>
            {newSession && <Button size="sm" variant="secondary" onClick={newSession}>新建会话</Button>}
          </div>
          {sessions.length ? <ul className="divide-y divide-border rounded-lg border border-border">
            {sessions.map((session) => <li key={session.id}>
              <button type="button" className="flex w-full justify-between gap-3 px-3 py-2 text-left text-sm hover:bg-hover"
                onClick={() => openSession?.(session.id)}>
                <span className="truncate">{session.title || session.project || session.agent}</span>
                <span className="shrink-0 text-secondary">{session.attention === "waiting" ? "等你" : session.attention === "working" ? "工作中" : session.agent}</span>
              </button>
            </li>)}
          </ul> : <p className="text-sm text-secondary">{machine ? "暂时没有正在运行的 agent" : "连接本机空间后显示会话"}</p>}
        </section>
      </div>
    </section>
  );
}
