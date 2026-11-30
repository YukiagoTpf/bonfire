import { useEffect, useId, useState } from "react";

import { useHub, useTransport } from "@/model/hub";
import { useLocalMachine } from "@/model/localMachine";
import { ConflictError, MaybeDoneError, failureText, type LauncherOption } from "@/model/transport";
import type { FireKeeperSwapChoice, SessionView } from "@/model/types";
import { agentName } from "@/model/words";
import { refParts } from "@/net/fleet";
import { Button } from "@/ui/Button";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { Spinner } from "@/ui/Spinner";

import { eligibleFireKeeperEnvs, fireKeeperSwapLaunchers, pickDefaultLauncher } from "../../project/projectState";

const ENV_KEY = "bonfire.fireKeeper.env.v1";
const CWD_KEY = "bonfire.fireKeeper.cwd.v1";

function readPref(key: string): string {
  try {
    return typeof window !== "undefined" ? (window.localStorage.getItem(key) ?? "") : "";
  } catch {
    return "";
  }
}

function writePref(key: string, val: string): void {
  try {
    if (typeof window !== "undefined") window.localStorage.setItem(key, val);
  } catch {
    // Ignore storage quota errors.
  }
}

/**
 * Sheet for 「开一个 Fire Keeper」 (docs/layout.md §12.7):
 * - Lists only online local `runtime` environments (excludes herdr & chained hubs).
 * - Fetches launchers via ListLaunchers and defaults to Claude.
 * - Shows required monospace working directory input when env does not advertise
 *   `ledger` capability yet; hides it once daemon handles `~/.bonfire/fire-keeper/`.
 * - On `ConflictError` (already running or starting), closes sheet so the live Fire Keeper shows.
 */
const envKeyOf = (e: { machineId: string; envId: string }) => `${e.machineId}/${e.envId}`;

export function StartFireKeeperSheet({ open, onOpenChange, swap, onSubmitted }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  swap?: SessionView;
  onSubmitted?: (message: string) => void;
}) {
  const hub = useHub();
  const transport = useTransport();
  const localMachine = useLocalMachine()?.machineId;
  const envSelectId = useId();
  const launcherSelectId = useId();
  const cwdInputId = useId();

  const envs = eligibleFireKeeperEnvs(hub.envs).filter((env) => !swap || env.caps.includes("fire_keeper_swap"));
  const current = swap && refParts(swap.id);
  const swapAgent = swap?.agent;
  const swapLauncher = swap?.launcher;

  const [selectedEnvKey, setSelectedEnvKey] = useState<string>(() => {
    if (current) return envKeyOf(current);
    const saved = readPref(ENV_KEY);
    const local = envs.filter((env) => env.machineId === localMachine);
    if (local.length) return envKeyOf(local.find((env) => envKeyOf(env) === saved) ?? local[0]!);
    if (saved && envs.some((e) => envKeyOf(e) === saved)) return saved;
    const first = envs[0];
    return first ? envKeyOf(first) : "";
  });
  const selectedEnv = envs.find((e) => envKeyOf(e) === selectedEnvKey) ?? envs[0];
  const machineId = selectedEnv?.machineId;
  const envId = selectedEnv?.envId;
  const sameEnv = !!(current && selectedEnv && envKeyOf(current) === envKeyOf(selectedEnv));
  const needsCwd = !swap && (!selectedEnv || !selectedEnv.caps.includes("ledger"));

  const [retryNonce, setRetryNonce] = useState(0);
  const loadKey = open && selectedEnv ? `${envKeyOf(selectedEnv)}#${retryNonce}` : "";
  const [loaded, setLoaded] = useState<{ key: string; options: LauncherOption[]; error: string | null } | null>(null);
  const [pickedLauncher, setPickedLauncher] = useState("");
  const [cwd, setCwd] = useState(() => readPref(CWD_KEY));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [handoff, setHandoff] = useState<FireKeeperSwapChoice>("wait");

  useEffect(() => {
    if (!open || !machineId || !envId || !loadKey) return;
    let cancelled = false;
    transport
      .listLaunchers(machineId, envId)
      .then((list) => {
        if (cancelled) return;
        const options = swapAgent ? fireKeeperSwapLaunchers(list, swapLauncher, swapAgent, sameEnv) : list;
        setLoaded({ key: loadKey, options, error: null });
        setPickedLauncher(swapAgent ? options[0]?.name ?? "" : pickDefaultLauncher(options));
      })
      .catch((e: unknown) => {
        if (cancelled) return;
        setLoaded({ key: loadKey, options: [], error: failureText("没读出启动配置", e) });
        setPickedLauncher("");
      });
    return () => {
      cancelled = true;
    };
  }, [open, machineId, envId, loadKey, transport, sameEnv, swapAgent, swapLauncher]);

  const loadingLaunchers = Boolean(loadKey && loaded?.key !== loadKey);
  const launchers = loaded?.key === loadKey ? loaded.options : [];
  const launcherError = loaded?.key === loadKey ? loaded.error : null;
  const launcher = launchers.some((l) => l.name === pickedLauncher) ? pickedLauncher : swap ? launchers[0]?.name ?? "" : pickDefaultLauncher(launchers);

  const trimmedCwd = cwd.trim();
  const canSubmit = Boolean(
    selectedEnv &&
      launcher &&
      !loadingLaunchers &&
      hub.hub.connected &&
      (!needsCwd || trimmedCwd.length > 0),
  );

  const submit = async () => {
    if (!selectedEnv || !canSubmit || busy) return;
    setBusy(true);
    setError(null);
    try {
      const target = {
        machineId: selectedEnv.machineId,
        envId: selectedEnv.envId,
        launcher,
      };
      if (swap) {
        await transport.swapFireKeeper({ ...target, previous: swap.id, handoff: swap.fireKeeperBusy ? handoff : "wait" });
        onSubmitted?.("正在准备换 agent…");
      } else {
        writePref(ENV_KEY, envKeyOf(selectedEnv));
        if (needsCwd && trimmedCwd) writePref(CWD_KEY, trimmedCwd);
        await transport.startFireKeeper({ ...target, ...(needsCwd ? { cwd: trimmedCwd } : {}) });
      }
      onOpenChange(false);
    } catch (e: unknown) {
      if (swap && e instanceof MaybeDoneError) {
        onSubmitted?.(e.message);
        onOpenChange(false);
        return;
      }
      if (e instanceof ConflictError) {
        onOpenChange(false);
        return;
      }
      setError(failureText(swap ? "没开始换 agent" : "没开启成", e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }} title={swap ? "换 agent" : "开一个 Fire Keeper"}>
      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-1.5">
          <label htmlFor={envSelectId} className="text-xs text-secondary">
            电脑与环境
          </label>
          <select
            id={envSelectId}
            disabled={busy}
            value={selectedEnv ? envKeyOf(selectedEnv) : ""}
            onChange={(e) => {
              setSelectedEnvKey(e.target.value);
              setError(null);
            }}
            className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm text-text outline-none focus:border-focus"
          >
            {envs.map((env) => (
              <option key={envKeyOf(env)} value={envKeyOf(env)}>
                {`${env.machineName} · ${env.name}${env.machineId === localMachine ? " · 本机" : ""}`}
              </option>
            ))}
          </select>
        </div>
        {swap && selectedEnv && !sameEnv ? (
          <Notice tone="warning">笔记留在原来的电脑或环境。</Notice>
        ) : null}

        <div className="flex flex-col gap-1.5">
          <label htmlFor={launcherSelectId} className="text-xs text-secondary">
            启动配置
          </label>
          {loadingLaunchers ? (
            <output className="flex min-h-9 items-center gap-2 rounded-lg border border-border bg-surface px-3 text-sm text-secondary">
              <Spinner size="sm" />
              <span>正在读取启动配置</span>
            </output>
          ) : launcherError ? (
            <Notice
              tone="error"
              onRetry={selectedEnv ? () => setRetryNonce((n) => n + 1) : undefined}
              retryLabel="重试读取启动配置"
            >
              {launcherError}
            </Notice>
          ) : launchers.length === 0 ? (
            <p className="text-sm text-secondary">{swap ? "这个环境没有可换的启动配置。" : "这台电脑的运行时没有可用的启动配置。"}</p>
          ) : (
            <select
              id={launcherSelectId}
              disabled={busy}
              value={launcher}
              onChange={(e) => setPickedLauncher(e.target.value)}
              className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm text-text outline-none focus:border-focus"
            >
              {launchers.map((l) => (
                <option key={l.name} value={l.name}>
                  {swap ? `${agentName(l.agent as SessionView["agent"])} · ${l.name}` : l.description ? `${l.name} · ${l.description}` : l.name}
                </option>
              ))}
            </select>
          )}
        </div>

        {swap?.fireKeeperBusy ? (
          <fieldset disabled={busy} className="flex flex-col gap-2 text-sm">
            <legend className="mb-2 text-xs text-secondary">Fire Keeper 正在工作</legend>
            {([
              ["wait", "等这一轮结束"],
              ["interrupt", "中断后交接"],
              ["skip", "跳过交接并结束旧会话"],
            ] as const).map(([choice, label]) => (
              <label key={choice} className="flex min-h-9 items-center gap-2">
                <input type="radio" name={launcherSelectId} checked={handoff === choice} onChange={() => setHandoff(choice)} />
                {label}
              </label>
            ))}
          </fieldset>
        ) : null}

        {needsCwd ? (
          <div className="flex flex-col gap-1.5">
            <label htmlFor={cwdInputId} className="text-xs text-secondary">
              工作目录
            </label>
            <input
              id={cwdInputId}
              type="text"
              value={cwd}
              onChange={(e) => {
                setCwd(e.target.value);
                if (error) setError(null);
              }}
              placeholder="~/.bonfire/fire-keeper"
              className="w-full rounded-lg border border-border bg-surface px-3 py-2 font-mono text-sm text-text outline-none placeholder:text-tertiary focus:border-focus"
            />
            <p className="text-xs text-secondary">用于保存 Fire Keeper 的记忆文件，需为该环境允许访问的目录。</p>
          </div>
        ) : null}

        {error ? (
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        ) : null}

        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" disabled={busy} onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button variant="primary" busy={busy} disabled={!canSubmit} onClick={() => void submit()}>
            {swap ? "换" : "开启 Fire Keeper"}
          </Button>
        </div>
      </div>
    </Sheet>
  );
}
