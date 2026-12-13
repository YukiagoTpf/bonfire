import { useState, type ReactNode, type RefObject } from "react";

import { runsOnMachine } from "@/model/localMachine";
import { useNames } from "@/model/names";
import { isLaunchEnv } from "@/model/selectors";
import type { EnvView, HubSnapshot } from "@/model/types";
import { agentName } from "@/model/words";
import { refParts } from "@/net/fleet";
import { sessionState, type IState } from "@/screens/main/layoutI/model";
import { StateMark } from "@/screens/main/layoutI/StateMark";
import { SessionAvatar } from "@/ui/Avatar";
import { Badge } from "@/ui/Badge";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { AlertIcon, AskKeeperIcon, ComputerIcon } from "@/ui/icons";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";
import { SectionHeader } from "@/ui/SectionHeader";
import { Separator } from "@/ui/Separator";
import { SkeletonRow } from "@/ui/Skeleton";
import { Spinner } from "@/ui/Spinner";
import { StateLabel, type StateTone } from "@/ui/StatusDot";

import type { DesktopBridge, LocalAction, LocalStatus } from "./bridge";
import { DesktopSheet } from "./DesktopFrame";

const localLabel: Record<LocalStatus["state"], string> = {
  running: "运行中", stopped: "已停止", missing: "未安装", unknown: "状态待确认",
};

const daemonTone: Record<Exclude<LocalStatus["state"], "unknown">, StateTone> = {
  running: "new",
  stopped: "offline",
  missing: "offline",
};

const agentStateWord: Partial<Record<IState, string>> = {
  asks: "待处理",
  error: "出错了",
  working: "工作中",
  unseen: "新进展",
};

const agentStateClass: Partial<Record<IState, string>> = {
  asks: "text-waiting-text",
  error: "text-danger",
  working: "text-working-text",
  unseen: "text-secondary",
};

const findings: Record<string, string> = {
  cli_unavailable: "无法运行随包的本机状态检查。",
  ipc_unavailable: "发现服务或连接，但本机 IPC 没有正常响应。",
  binary_missing: "发现服务定义，但程序文件缺失。",
  files_present: "发现本机数据或程序文件，服务安装状态待确认。",
  service_unknown: "无法确认现有服务属于这份 Bonfire 安装。",
  custom_home: "当前使用自定义 BONFIRE_HOME，服务安装和启动请用原来的配置。",
};

const isWslEnv = (env: EnvView) => env.envId.startsWith("wsl:") || env.name.toLowerCase().includes("wsl");

const envDisplayName = (env: EnvView) => (env.envId.startsWith("wsl:") ? env.name.replace(/^wsl:/i, "") || env.envId : env.name);

const envSubtitle = (env: EnvView) => {
  if (isWslEnv(env)) return env.hostKind === "herdr" ? "WSL · herdr" : "WSL 运行时";
  if (env.hostKind === "runtime") return "运行时环境";
  return env.hostKind;
};

interface Props {
  local: LocalStatus;
  bridge: Pick<DesktopBridge, "localAction" | "switchSpace">;
  open: boolean;
  close(): void;
  onClosed?: () => void;
  finalFocus?: RefObject<HTMLElement | null>;
  snapshot?: HubSnapshot;
  machineId?: string;
  homeHub?: string | null;
  openSession?(id: string): void;
  newSession?(envKey?: string): void;
  launcher?: ReactNode;
}

/**
 * Desktop 「本机」 side panel (docs/desktop.md §4–5, docs/layout.md §12.5):
 * daemon state, local environments (including WSL), running agents with
 * state marks, and the nested 「新建会话」 form.
 */
export default function LocalPanel({ local, bridge, open, close, onClosed, finalFocus, snapshot, machineId, homeHub, openSession, newSession, launcher }: Props) {
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const names = useNames();
  const machine = snapshot?.machines.find((item) => item.id === machineId && !item.chained);
  const envs = machine && snapshot ? snapshot.envs.filter((env) => env.machineId === machine.id && !env.chained) : [];
  const sessions = machine && snapshot ? snapshot.sessions.filter((session) =>
    runsOnMachine(session.id, machine.id) && !session.ended && !session.sleeping && session.attention !== "archived") : [];
  const loadingSnapshot = Boolean(local.machineId && !snapshot);
  const versionText = local.version ? `${local.version}${local.build ? ` (${local.build})` : ""}` : "";

  const action = (value: LocalAction) => {
    setError("");
    setPending(true);
    void bridge.localAction(value).catch(() => setError("操作未确认，请查看本机状态。"))
      .finally(() => setPending(false));
  };

  return (
    <DesktopSheet title={launcher ? "新建会话" : "本机"} open={open} onOpenChange={(next) => { if (!next) close(); }} onClosed={onClosed} finalFocus={finalFocus}>
      <div key={launcher ? "launcher" : "overview"} data-desktop-local-panel="" className="flex flex-col gap-6 motion-fade">
        {launcher ?? <>
          <section aria-label="本机服务状态" className="flex flex-col gap-2">
            <SectionHeader inset title="本机服务" />
            <Card padding="none">
              <div className="flex flex-col gap-3 p-4">
                <div className="flex items-center gap-3">
                  <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-md bg-surface-sunken text-secondary">
                    <ComputerIcon className="size-4" />
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-base font-medium text-text">{machine?.name ?? "Bonfire 本机服务"}</p>
                    <div className="flex flex-wrap items-center gap-1.5 text-xs text-secondary tabular-nums">
                      {local.state === "unknown" ? (
                        <span className="inline-flex items-center gap-1 text-warning">
                          <AlertIcon aria-hidden className="size-3.5 shrink-0" />
                          <span>{localLabel[local.state]}</span>
                        </span>
                      ) : (
                        <StateLabel tone={daemonTone[local.state]}>{localLabel[local.state]}</StateLabel>
                      )}
                      {versionText ? <span>· {versionText}</span> : null}
                      {machine?.behind ? <Badge tone="warning">旧版</Badge> : null}
                      {machine && machine.setupProblems > 0 ? <Badge tone="warning">{`${machine.setupProblems} 项没就绪`}</Badge> : null}
                    </div>
                  </div>
                  {(local.action || local.busy || pending) ? (
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={!local.action || pending}
                      busy={local.busy || pending}
                      onClick={() => { if (local.action) action(local.action); }}
                    >
                      {local.action === "install" ? "安装本机服务" : local.action === "start" ? "启动本机服务" : "正在处理"}
                    </Button>
                  ) : null}
                </div>
                {local.finding && findings[local.finding] ? (
                  <Notice tone={local.finding === "custom_home" ? "info" : "warning"}>{findings[local.finding]}</Notice>
                ) : null}
                {local.state === "running" && !local.machineId ? (
                  <p className="text-sm text-secondary">
                    在终端用机器配对码运行 <code className="rounded-xs bg-surface-sunken px-1 py-0.5 font-mono text-xs text-text">bonfire kindle</code>，把本机连到 Firelink。
                  </p>
                ) : null}
                {error ? <Notice tone="error" onDismiss={() => setError("")}>{error}</Notice> : null}
              </div>
              {homeHub ? (
                <>
                  <Separator />
                  <ul className="divide-y divide-border">
                    <li>
                      <ListRow
                        title="打开本机空间"
                        subtitle="切回本机服务所在的 Firelink 空间"
                        chevron
                        label="打开本机空间"
                        onOpen={() => void bridge.switchSpace(homeHub).then(close).catch(() => setError("无法打开本机空间，请重试"))}
                      />
                    </li>
                  </ul>
                </>
              ) : null}
            </Card>
          </section>

          {loadingSnapshot ? (
            <>
              <section aria-label="本机环境" className="flex flex-col gap-2">
                <SectionHeader inset title="环境" />
                <Card padding="none">
                  <SkeletonRow />
                </Card>
              </section>
              <section aria-label="本机工作中的 agent" className="flex flex-col gap-2">
                <SectionHeader inset title="工作中的 agent" />
                <Card padding="none">
                  <SkeletonRow />
                  <SkeletonRow />
                </Card>
              </section>
            </>
          ) : null}

          {machine ? (
            <section aria-label="本机环境" className="flex flex-col gap-2">
              <SectionHeader inset title="环境" count={envs.length || undefined} />
              {envs.length ? (
                <Card padding="none">
                  <ul className="divide-y divide-border">
                    {envs.map((env) => {
                      const wsl = isWslEnv(env);
                      const titleText = envDisplayName(env);
                      const subtitleText = envSubtitle(env);
                      const envKey = `${env.machineId}/${env.envId}`;
                      const launchable = Boolean(newSession && isLaunchEnv(env));
                      const herdrStarting = !env.online && env.launchable && env.hostState === "starting";
                      const herdrDown = !env.online && env.launchable && env.hostState === "down";
                      const statusText = env.online
                        ? "在线"
                        : herdrStarting
                          ? "正在启动 herdr…"
                          : herdrDown
                            ? "herdr 未运行"
                            : "离线";
                      const titleNode = (
                        <span className="inline-flex min-w-0 items-center gap-1.5">
                          <span className="truncate">{titleText}</span>
                          {wsl ? <Badge tone="neutral">WSL</Badge> : null}
                        </span>
                      );
                      const statusNode = env.online ? (
                        <StateLabel tone="new">{statusText}</StateLabel>
                      ) : herdrStarting ? (
                        <span className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-secondary">
                          <Spinner size="sm" />
                          <span>{statusText}</span>
                        </span>
                      ) : herdrDown ? (
                        <StateLabel tone="idle">{statusText}</StateLabel>
                      ) : (
                        <StateLabel tone="offline">{statusText}</StateLabel>
                      );
                      if (launchable) {
                        return (
                          <li key={env.envId}>
                            <ListRow
                              title={titleNode}
                              subtitle={subtitleText}
                              aside={statusNode}
                              chevron
                              label={`在 ${titleText} 开启会话，${statusText}`}
                              onOpen={() => newSession?.(envKey)}
                            />
                          </li>
                        );
                      }
                      return (
                        <li key={env.envId} className="flex min-h-ctl-row items-center justify-between gap-3 px-4 py-1.5">
                          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                            <span className="text-base text-text">{titleNode}</span>
                            <span className="text-xs text-secondary">{subtitleText}</span>
                          </span>
                          <span className="shrink-0">{statusNode}</span>
                        </li>
                      );
                    })}
                  </ul>
                </Card>
              ) : (
                <EmptyState icon={ComputerIcon} title="本机还没有可用环境" detail="连上运行中的本机服务后，可用环境会显示在这里。" />
              )}
            </section>
          ) : null}

          {(machine || newSession) ? (
            <section aria-label="本机工作中的 agent" className="flex flex-col gap-2">
              <SectionHeader
                inset
                title="工作中的 agent"
                count={sessions.length || undefined}
                trailing={newSession && sessions.length > 0 ? <Button size="sm" variant="secondary" onClick={() => newSession()}>新建会话</Button> : undefined}
              />
              {sessions.length ? (
                <Card padding="none">
                  <ul className="divide-y divide-border">
                    {sessions.map((session) => {
                      const state = snapshot ? sessionState(snapshot, session, true) : "idle";
                      const title = names.session(session);
                      const parts = refParts(session.id);
                      const wslTag = parts?.envId.startsWith("wsl:") ? "WSL" : undefined;
                      const statusWord = agentStateWord[state];
                      const subParts = [
                        session.project || undefined,
                        agentName(session.agent),
                        wslTag,
                      ].filter(Boolean);
                      const subtitleText = subParts.join(" · ");
                      const labelParts = [...subParts, statusWord].filter(Boolean);
                      const stateAside = statusWord ? (
                        <span className="inline-flex items-center gap-1.5 self-center text-xs whitespace-nowrap">
                          <StateMark state={state} slot={false} />
                          <span className={agentStateClass[state]}>{statusWord}</span>
                        </span>
                      ) : undefined;
                      return (
                        <li key={session.id}>
                          <ListRow
                            avatar={
                              session.role === "super" ? (
                                <FireKeeperAvatar size="sm" />
                              ) : (
                                <SessionAvatar
                                  project={session.project}
                                  projectId={session.projectId}
                                  agent={session.agent}
                                  model={session.model}
                                  emoji={session.emoji}
                                  repoAvatar={session.repoAvatar}
                                  size="sm"
                                />
                              )
                            }
                            title={title}
                            subtitle={subtitleText}
                            aside={stateAside}
                            chevron={Boolean(openSession)}
                            label={`${title}，${labelParts.join("，")}`}
                            onOpen={() => openSession?.(session.id)}
                          />
                        </li>
                      );
                    })}
                  </ul>
                </Card>
              ) : (
                <EmptyState
                  icon={AskKeeperIcon}
                  title="本机没有正在运行的 agent"
                  detail={newSession ? "可以从这里新建一个会话，或在项目里新建任务。" : undefined}
                  action={newSession ? <Button variant="secondary" onClick={() => newSession()}>新建会话</Button> : undefined}
                />
              )}
            </section>
          ) : null}
        </>}
      </div>
    </DesktopSheet>
  );
}
