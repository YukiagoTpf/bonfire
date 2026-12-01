import { useEffect, useId, useState } from "react";

import { MaybeDoneError, failureText, type LauncherOption, type Transport } from "@/model/transport";
import type { EnvView, ProjectLocationView } from "@/model/types";
import { pickDefaultLauncher } from "@/screens/project/projectState";
import { Button } from "@/ui/Button";
import { Notice } from "@/ui/Notice";

const keyOf = (env: EnvView) => `${env.machineId}/${env.envId}`;

/**
 * 「新建会话」 (owner, StartSession without a role): computer and environment,
 * launcher, directory. Used by the desktop's 「本机」 panel and layout I.
 * `machineId` is preferred (this computer); `locations`, a project's
 * directories, fill the directory for the picked environment until the
 * user types one.
 */
export default function NewSessionForm({ envs, machineId, locations = [], transport, close, closeLabel = "返回本机", opened }: {
  envs: EnvView[]; machineId?: string; locations?: ProjectLocationView[]; transport: Transport; close(): void; closeLabel?: string; opened(id: string): void;
}) {
  const at = (option: EnvView) => locations.some((l) => l.machineId === option.machineId && l.envId === option.envId);
  const initial = envs.find((option) => option.machineId === machineId && at(option))
    ?? envs.find((option) => option.machineId === machineId && option.hostKind === "runtime")
    ?? envs.find((option) => option.machineId === machineId) ?? envs.find(at) ?? envs[0];
  const [selected, setSelected] = useState(() => initial ? keyOf(initial) : "");
  const [typed, setCwd] = useState<string>();
  const [launcher, setLauncher] = useState("");
  const [resolved, setResolved] = useState<{ key: string; list: LauncherOption[]; error?: string }>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const environment = envs.find((option) => keyOf(option) === selected);
  const envID = environment?.envId;
  const computer = environment?.machineId;
  const cwd = typed ?? locations.find((l) => l.machineId === computer && l.envId === envID)?.dir ?? "";
  const launcherID = useId();
  const directoryID = useId();
  const environmentID = useId();
  useEffect(() => {
    if (!computer || !envID) return;
    let alive = true;
    void transport.listLaunchers(computer, envID).then((list) => {
      if (!alive) return;
      setResolved({ key: selected, list });
      setLauncher(pickDefaultLauncher(list));
    }).catch((cause: unknown) => {
      if (alive) setResolved({ key: selected, list: [], error: failureText("无法读取启动配置", cause) });
    });
    return () => { alive = false; };
  }, [computer, envID, selected, transport]);

  const options = resolved?.key === selected ? resolved : undefined;
  const canStart = Boolean(environment && cwd.trim() && options?.list.some((entry) => entry.name === launcher) && !busy && !uncertain);
  const start = () => {
    if (!environment || !canStart) return;
    setBusy(true);
    setError("");
    void transport.startSession({ machineId: environment.machineId, envId: environment.envId, cwd: cwd.trim(), launcher })
      .then((session) => opened(session.id))
      .catch((cause: unknown) => {
        if (cause instanceof MaybeDoneError) setUncertain(true);
        setError(failureText("没开成会话", cause));
      }).finally(() => setBusy(false));
  };
  const field = "w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm text-text focus:border-focus";
  return (
    <div className="flex flex-col gap-4">
      <label htmlFor={environmentID} className="flex flex-col gap-1 text-sm">电脑与环境
        <select id={environmentID} className={field} value={selected} disabled={busy} onChange={(event) => setSelected(event.target.value)}>
          {envs.map((env) => <option key={keyOf(env)} value={keyOf(env)}>{env.machineName} · {env.name}{env.machineId === machineId ? " · 本机" : ""}</option>)}
        </select>
      </label>
      <label htmlFor={launcherID} className="flex flex-col gap-1 text-sm">启动配置
        <select id={launcherID} className={field} value={launcher} disabled={busy || !options?.list.length} onChange={(event) => setLauncher(event.target.value)}>
          {!options?.list.length && <option value="">{options ? "没有可用配置" : "正在读取"}</option>}
          {options?.list.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
        </select>
      </label>
      <label htmlFor={directoryID} className="flex flex-col gap-1 text-sm">工作目录
        <input id={directoryID} className={field} value={cwd} disabled={busy} onChange={(event) => setCwd(event.target.value)} placeholder="输入所选环境里的绝对路径" />
      </label>
      {(error || options?.error) && <Notice tone="error">{error || options?.error}</Notice>}
      <div className="flex justify-end gap-2">
        <Button variant="ghost" disabled={busy} onClick={close}>{closeLabel}</Button>
        <Button variant="primary" busy={busy} disabled={!canStart} onClick={start}>开启会话</Button>
      </div>
    </div>
  );
}
