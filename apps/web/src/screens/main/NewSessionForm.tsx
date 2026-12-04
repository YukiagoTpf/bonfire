import { useEffect, useId, useState, type FormEvent } from "react";

import { HostUnavailableError, MaybeDoneError, failureText, type LauncherOption, type Transport } from "@/model/transport";
import type { EnvView, ProjectLocationView } from "@/model/types";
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

const keyOf = (env: EnvView) => `${env.machineId}/${env.envId}`;

const envOptionDetail = (env: EnvView, localMachineId?: string) => {
  const parts = [
    env.machineId === localMachineId ? "本机" : "",
    env.envId.startsWith("wsl:") ? "WSL" : env.hostKind === "runtime" ? "运行时" : env.hostKind,
  ].filter(Boolean);
  return parts.join(" · ");
};

/**
 * 「新建会话」 (owner, StartSession without a role): computer and environment,
 * launcher, directory. Used by the desktop's 「本机」 panel and layout I.
 * `machineId` is preferred (this computer); `locations`, a project's
 * directories, fill the directory for the picked environment until the
 * user types one.
 */
export default function NewSessionForm({
  envs,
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
  const at = (option: EnvView) => locations.some((l) => l.machineId === option.machineId && l.envId === option.envId);
  const firstLoc = locations[0];
  const firstLocationEnv = firstLoc
    ? envs.find((option) => option.machineId === firstLoc.machineId && option.envId === firstLoc.envId)
    : undefined;
  const initial = (initialEnvKey ? envs.find((option) => keyOf(option) === initialEnvKey) : undefined)
    ?? firstLocationEnv
    ?? envs.find(at)
    ?? envs.find((option) => option.machineId === machineId && option.hostKind === "runtime")
    ?? envs.find((option) => option.machineId === machineId)
    ?? envs[0];
  const [selected, setSelected] = useState(() => (initial ? keyOf(initial) : ""));
  const [typed, setCwd] = useState<string>();
  const [launcher, setLauncher] = useState("");
  const [retryCount, setRetryCount] = useState(0);
  const [resolved, setResolved] = useState<{ key: string; list: LauncherOption[]; error?: string }>();
  const [error, setError] = useState(initialError ?? "");
  const [errorDetail, setErrorDetail] = useState(initialErrorDetail ?? "");
  const [busy, setBusy] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const environment = envs.find((option) => keyOf(option) === selected);
  const envID = environment?.envId;
  const computer = environment?.machineId;
  const requestKey = `${selected}#${retryCount}`;
  const cwd = typed ?? locations.find((l) => l.machineId === computer && l.envId === envID)?.dir ?? "";
  const launcherID = useId();
  const directoryID = useId();
  const environmentID = useId();

  useEffect(() => {
    if (!computer || !envID) return;
    let alive = true;
    void transport.listLaunchers(computer, envID).then((list) => {
      if (!alive) return;
      setResolved({ key: requestKey, list });
      setLauncher(pickDefaultLauncher(list));
    }).catch((cause: unknown) => {
      if (alive) setResolved({ key: requestKey, list: [], error: failureText("无法读取启动配置", cause) });
    });
    return () => { alive = false; };
  }, [computer, envID, requestKey, transport]);

  if (envs.length === 0) {
    return (
      <EmptyState
        icon={ComputerIcon}
        title="没有可用的运行环境"
        detail="需要一台在线电脑后才能新建会话。"
        action={<Button variant="secondary" onClick={close}>{closeLabel}</Button>}
      />
    );
  }

  const options = resolved?.key === requestKey ? resolved : undefined;
  const envOptions = envs.map((env) => ({
    value: keyOf(env),
    label: `${env.machineName} · ${env.name}`,
    detail: envOptionDetail(env, machineId),
  }));
  const launcherOptions = (options?.list ?? []).map((item) => ({
    value: item.name,
    label: item.name,
  }));
  const canStart = Boolean(environment && cwd.trim() && options?.list.some((entry) => entry.name === launcher) && !busy && !uncertain);
  const shownError = error || options?.error || "";
  const startingHerdr = Boolean(
    environment && !shownError && (environment.hostState === "starting" || (busy && environment.hostState === "down")),
  );

  const start = () => {
    if (!environment || !canStart) return;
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
      <Field id={environmentID} label="电脑与环境" disabled={busy}>
        <Select
          value={selected || null}
          onValueChange={(next) => {
            setSelected(next);
            setLauncher("");
            setError("");
            setErrorDetail("");
            setUncertain(false);
          }}
          options={envOptions}
          placeholder="选择电脑与环境"
        />
      </Field>
      <Field id={launcherID} label="启动配置" disabled={busy || !options?.list.length}>
        <Select
          value={launcher || null}
          onValueChange={setLauncher}
          options={launcherOptions}
          placeholder={options ? "没有可用配置" : "正在读取"}
        />
      </Field>
      <Field id={directoryID} label="工作目录" description="输入所选环境里的绝对路径" disabled={busy}>
        <Input
          mono
          value={cwd}
          onChange={(event) => setCwd(event.target.value)}
          placeholder="输入所选环境里的绝对路径"
        />
      </Field>
      {startingHerdr ? (
        <Notice tone="progress">正在启动 herdr…</Notice>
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
