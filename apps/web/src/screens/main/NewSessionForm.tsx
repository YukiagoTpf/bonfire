import { useEffect, useId, useState, type FormEvent } from "react";

import {
  isLocalMachineTarget,
  locationForTarget,
  machineTargets,
  RUNTIME_DISABLED_MESSAGE,
  targetByKey,
} from "@/model/machine";
import { HostUnavailableError, MaybeDoneError, failureText, type LauncherOption, type Transport } from "@/model/transport";
import type { EnvView, MachineView, ProjectLocationView } from "@/model/types";
import { pickDefaultLauncher } from "@/screens/project/projectState";
import { Button } from "@/ui/Button";
import { Disclosure } from "@/ui/Disclosure";
import { EmptyState } from "@/ui/EmptyState";
import { Field } from "@/ui/Field";
import { ComputerIcon } from "@/ui/icons";
import { Input } from "@/ui/Input";
import { Notice } from "@/ui/Notice";
import { ScrollArea } from "@/ui/ScrollArea";
import { Select } from "@/ui/Select";

/**
 * 「新建会话」 (owner, StartSession without a role): choose a machine or WSL
 * distribution, then launcher and directory. Machine targets use the runtime
 * env sharing their filesystem; herdr is never a launch target. Plugin envs
 * remain available when explicitly supplied.
 */
export default function NewSessionForm({
  envs,
  machines = [],
  initialEnvKey,
  machineId,
  locations = [],
  transport,
  close,
  closeLabel = "返回本机",
  opened,
  initialError,
  initialErrorDetail,
}: {
  envs: EnvView[];
  machines?: MachineView[];
  initialEnvKey?: string;
  machineId?: string;
  locations?: ProjectLocationView[];
  transport: Transport;
  close(): void;
  closeLabel?: string;
  opened(id: string): void;
  initialError?: string;
  initialErrorDetail?: string;
}) {
  const targets = machineTargets(envs, machines, { includePlugins: true, includeOfflineMachines: true });
  const initial = targetByKey(targets, initialEnvKey)
    ?? locations.map((location) => targets.find((target) => locationForTarget([location], target))).find(Boolean)
    ?? targets.find((target) => isLocalMachineTarget(target, machineId))
    ?? targets.find((target) => target.kind === "machine" && target.machineId === machineId)
    ?? targets.find((target) => !target.blocked)
    ?? targets[0];
  const [selectedKey, setSelectedKey] = useState(() => initial?.key ?? "");
  const [typed, setCwd] = useState<string>();
  const [launcher, setLauncher] = useState("");
  const [retryCount, setRetryCount] = useState(0);
  const [resolved, setResolved] = useState<{ key: string; list: LauncherOption[]; error?: string }>();
  const [error, setError] = useState(initialError ?? "");
  const [errorDetail, setErrorDetail] = useState(initialErrorDetail ?? "");
  const [busy, setBusy] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const target = targetByKey(targets, selectedKey) ?? initial;
  const environment = target?.env;
  const computer = environment?.machineId;
  const envID = environment?.envId;
  const requestKey = `${target?.key ?? ""}#${retryCount}`;
  const location = locationForTarget(locations, target);
  const cwd = typed ?? location?.dir ?? "";
  const launcherID = useId();
  const directoryID = useId();
  const environmentID = useId();

  useEffect(() => {
    if (!computer || !envID || target?.blocked) return;
    let alive = true;
    void transport.listLaunchers(computer, envID).then((list) => {
      if (!alive) return;
      setResolved({ key: requestKey, list });
      setLauncher(pickDefaultLauncher(list));
    }).catch((cause: unknown) => {
      if (alive) setResolved({ key: requestKey, list: [], error: failureText("无法读取启动配置", cause) });
    });
    return () => { alive = false; };
  }, [computer, envID, requestKey, target?.blocked, transport]);

  if (targets.length === 0) {
    return (
      <EmptyState
        icon={ComputerIcon}
        title="没有可用的电脑"
        detail="需要至少一台电脑连接到 Firelink 后才能新建会话。"
        action={<Button variant="secondary" onClick={close}>{closeLabel}</Button>}
      />
    );
  }

  const options = resolved?.key === requestKey ? resolved : undefined;
  const machineCount = new Set(targets.filter((item) => item.kind === "machine").map((item) => item.machineId)).size;
  const envOptions = targets.map((item) => {
    const baseLabel = item.kind === "plugin"
      ? `${item.machineName} · ${item.env?.name || item.env?.envId}`
      : item.wsl ? `${item.machineName} · WSL (${item.wsl})` : item.machineName;
    const label = isLocalMachineTarget(item, machineId) ? `本机 · ${baseLabel}` : baseLabel;
    const detail = [
      item.kind === "plugin" ? "插件" : "",
      item.blocked === "offline" ? "离线" : "",
    ].filter(Boolean);
    return { value: item.key, label, detail: detail.join(" · ") };
  });
  const launcherOptions = (options?.list ?? []).map((item) => ({
    value: item.name,
    label: item.name,
  }));
  const canStart = Boolean(
    target && environment && !target.blocked && cwd.trim()
    && options?.list.some((entry) => entry.name === launcher)
    && !busy && !uncertain,
  );
  const shownError = error || options?.error || "";
  const offline = target?.blocked === "offline";
  const noRuntime = target?.blocked === "runtime-missing";

  const start = () => {
    if (!target || !environment || !canStart) return;
    setBusy(true);
    setError("");
    setErrorDetail("");
    void transport.startSession({ machineId: environment.machineId, envId: environment.envId, cwd: cwd.trim(), launcher })
      .then((session) => opened(session.id))
      .catch((cause: unknown) => {
        if (cause instanceof MaybeDoneError) setUncertain(true);
        setError(failureText("没开成会话", cause));
        setErrorDetail(cause instanceof HostUnavailableError ? (cause.detail ?? "") : "");
      }).finally(() => setBusy(false));
  };

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    start();
  };

  return (
    <form className="flex flex-col gap-4" onSubmit={handleSubmit}>
      <Field id={environmentID} label={machineCount > 1 ? "电脑与 WSL" : "电脑"} disabled={busy}>
        <Select
          value={target?.key ?? null}
          onValueChange={(next) => {
            setSelectedKey(next);
            setCwd(undefined);
            setLauncher("");
            setError("");
            setErrorDetail("");
            setUncertain(false);
          }}
          options={envOptions}
          placeholder="选择电脑"
        />
      </Field>
      <Field id={launcherID} label="启动配置" disabled={busy || !options?.list.length || Boolean(target?.blocked)}>
        <Select
          value={launcher || null}
          onValueChange={setLauncher}
          options={launcherOptions}
          placeholder={noRuntime || offline ? "这台电脑不能启动" : options ? "没有可用配置" : "正在读取"}
        />
      </Field>
      <Field id={directoryID} label="工作目录" description="输入所选电脑文件系统里的绝对路径" disabled={busy}>
        <Input
          mono
          value={cwd}
          onChange={(event) => setCwd(event.target.value)}
          placeholder="输入所选电脑里的绝对路径"
        />
      </Field>
      {noRuntime ? (
        <Notice tone="warning">{RUNTIME_DISABLED_MESSAGE}</Notice>
      ) : offline ? (
        <Notice tone="warning">这台电脑现在不在线，等它上线后再启动；不会改用其他环境。</Notice>
      ) : shownError ? (
        <div className="flex flex-col gap-2">
          <Notice
            tone="error"
            onRetry={options?.error && !error ? () => setRetryCount((n) => n + 1) : undefined}
            retryText="重试"
          >
            {shownError}
          </Notice>
          {error && errorDetail ? (
            <Disclosure summary="技术细节">
              <div className="rounded-md bg-surface-sunken">
                <ScrollArea orientation="both" aria-label="报错技术细节" viewportClassName="max-h-40">
                  <pre className="p-2 font-mono text-xs whitespace-pre text-secondary">{errorDetail}</pre>
                </ScrollArea>
              </div>
            </Disclosure>
          ) : null}
        </div>
      ) : null}
      <div className="flex items-center justify-end gap-2 pt-2">
        <Button variant="ghost" disabled={busy} onClick={close}>{closeLabel}</Button>
        <Button type="submit" variant="primary" busy={busy} disabled={!canStart}>开启会话</Button>
      </div>
    </form>
  );
}
