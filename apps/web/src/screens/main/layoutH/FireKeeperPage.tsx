import { useState } from "react";

import { useHub } from "@/model/hub";
import { keeperHome } from "@/model/selectors";
import type { FireKeeperSwapView, HubSnapshot } from "@/model/types";
import { NAMES } from "@/model/names";
import { agentName } from "@/model/words";
import { refParts } from "@/net/fleet";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { BackIcon, ForwardIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";

import { eligibleFireKeeperEnvs } from "../../project/projectState";
import { SessionView } from "../../session/SessionView";
import { ConnectionLine } from "../parts";
import { leaderGroups } from "./fleet";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { StartFireKeeperSheet } from "./StartFireKeeperSheet";
import { useScrollEdgeKey } from "./useScrollEdge";

/**
 * The Fire Keeper's page (docs/layout.md 12.4, 12.7):
 * - When a running Fire Keeper exists: renders its chat conversation with
 *   hub-tracked handoff cards.
 * - When none runs and hub supports `ledger`: owner with an online local
 *   runtime gets 「开一个 Fire Keeper」 (sole primary button, 1.6); without
 *   runtime or non-owner explains why without showing the start button (1.11);
 *   an ended previous Fire Keeper is accessible read-only via 「看上次的对话 ›」.
 */
export function FireKeeperPage({
  newChat,
  onDismissNewChat,
  onOpen,
  onOpenProject,
  elsewhere,
  initialStartSheet = false,
  initialSwapSheet = false,
  onOpenPlugins,
  showConnection = true,
}: {
  newChat: boolean;
  onDismissNewChat: () => void;
  onOpen?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
  elsewhere?: { detail: string; label: string; go?: () => void };
  /** Gallery hook to preview the open 「开一个 Fire Keeper」 sheet. */
  initialStartSheet?: boolean;
  initialSwapSheet?: boolean;
  onOpenPlugins?: () => void;
  /** Shows the offline cache line above the conversation (off on Layout I, which renders it at shell level). */
  showConnection?: boolean;
}) {
  const hub = useHub();
  const [startOpen, setStartOpen] = useState(initialStartSheet);
  const [swapOpen, setSwapOpen] = useState(initialSwapSheet);
  const [viewingEnded, setViewingEnded] = useState(false);
  const [submitted, setSubmitted] = useState<{ message: string; before?: FireKeeperSwapView }>();

  const running = hub.sessions.find((s) => s.role === "super" && !s.ended);
  const ended = hub.sessions.filter((s) => s.role === "super" && s.ended);
  const previous = ended.find((s) => s.id === running?.fireKeeperReplaces) ??
    ended.sort((a, b) => b.updatedAt - a.updatedAt)[0];
  const swap = hub.fireKeeperSwap;
  const pending = submitted && swap === submitted.before ? submitted.message : undefined;
  const blockStart = !!pending || !!swap && swap.phase !== "succeeded" && swap.phase !== "failed";
  const current = running && refParts(running.id);
  const runtimeEnvs = eligibleFireKeeperEnvs(hub.envs);
  const hasLedger = hub.hub.caps.ledger;
  const isOwner = hub.hub.role === "owner";
  const canSwap = isOwner && hub.hub.caps.fireKeeperSwap && !!current && runtimeEnvs.some(
    (env) => env.machineId === current.machineId && env.envId === current.envId && env.caps.includes("fire_keeper_swap"),
  );
  const swapNotice = <FireKeeperSwapLine swap={swap} pending={pending} />;
  const historyLink = previous ? (
    <Button variant="ghost" size="sm" onClick={() => setViewingEnded(true)}>
      <span>看上次的对话</span>
      <ForwardIcon aria-hidden />
    </Button>
  ) : null;

  const endedEdge = useScrollEdgeKey(viewingEnded && previous ? previous.id : undefined);

  if (viewingEnded && previous) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        <header
          className={cn(
            "flex h-11 shrink-0 items-center gap-2 border-b bg-bg px-2 transition-colors duration-fast ease-out",
            endedEdge.edge ? "border-border" : "border-transparent",
          )}
        >
          <IconButton icon={BackIcon} label="返回 Fire Keeper" onClick={() => setViewingEnded(false)} />
          <h2 className="min-w-0 flex-1 truncate text-base font-medium text-text">上次的 Fire Keeper 对话</h2>
        </header>
        <div className="min-h-0 flex-1" onScrollCapture={endedEdge.onScrollCapture}>
          <SessionView
            sessionId={previous.id}
            header={false}
            showConnection={false}
            compactControls="auto"
            teamTab={false}
            chat
            onOpenSession={onOpen}
            onOpenProject={onOpenProject}
          />
        </div>
      </div>
    );
  }

  if (running) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        {showConnection ? <ConnectionLine /> : null}
        <HubPluginApprovalNotice onOpen={onOpenPlugins} />
        {swapNotice}
        <div className="min-h-0 flex-1">
          <SessionView
            key={running.id}
            sessionId={running.id}
            header={false}
            showConnection={false}
            compactControls="auto"
            teamTab={false}
            chat
            onOpenSession={onOpen}
            onOpenProject={onOpenProject}
            intro={
              <FireKeeperIntro empty={!hub.details[running.id]?.turns.length}>
                {running.fireKeeperReplacedAgent ? (
                  <p className="text-xs text-secondary">接替了 {agentName(running.fireKeeperReplacedAgent)} 的 Fire Keeper</p>
                ) : null}
                <div className="flex flex-wrap items-center justify-center gap-2">
                  {canSwap ? (
                    <Button variant="secondary" size="sm" disabled={blockStart || !hub.hub.connected} onClick={() => setSwapOpen(true)}>
                      换 agent
                    </Button>
                  ) : null}
                  {historyLink}
                </div>
              </FireKeeperIntro>
            }
            composerAccessory={newChat ? (
              <Notice tone="info" onDismiss={onDismissNewChat}>演示里还不能新建会话</Notice>
            ) : undefined}
          />
        </div>
        {canSwap && swapOpen ? (
          <StartFireKeeperSheet
            open
            swap={running}
            onOpenChange={setSwapOpen}
            onSubmitted={(message) => setSubmitted({ message, before: swap })}
          />
        ) : null}
      </div>
    );
  }

  const canStart = hasLedger && isOwner && runtimeEnvs.length > 0 && !blockStart;

  let detail = elsewhere?.detail ?? `还没有 ${NAMES.superAgent}。`;
  if (hasLedger) {
    if (!isOwner) detail = `还没有 ${NAMES.superAgent}，需由 owner 设备开启`;
    else if (runtimeEnvs.length === 0) detail = `需要一台在线且启用了运行时的电脑才能开启 ${NAMES.superAgent}`;
    else detail = `随手记、问问题，由你确认后转交给各项目的 ${NAMES.keeperWord}。`;
  }

  return (
    <div className="flex h-full flex-col">
      <HubPluginApprovalNotice onOpen={onOpenPlugins} />
      {swapNotice}
    <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-4">
      <FireKeeperAvatar size="xl" halo />
      <EmptyState
        title={NAMES.superAgent}
        detail={detail}
        action={
          <div className="flex flex-wrap items-center justify-center gap-2">
            {canStart ? (
              <Button variant="primary" onClick={() => setStartOpen(true)}>
                {`开一个 ${NAMES.superAgent}`}
              </Button>
            ) : null}
            {elsewhere?.go ? (
              <Button variant="secondary" onClick={elsewhere.go}>
                {elsewhere.label}
              </Button>
            ) : null}
          </div>
        }
      />
      {hasLedger ? historyLink : null}
      {canStart ? <StartFireKeeperSheet open={startOpen} onOpenChange={setStartOpen} /> : null}
    </div>
    </div>
  );
}

/** 「3 个 Smith · 6 个 Leader 在跑」 (ui-guidelines 11.8, with layout H's names); nothing when there is nothing. */
export function fleetLine(hub: HubSnapshot): string {
  const smiths = keeperHome(hub).keepers.length;
  const leaders = leaderGroups(hub).reduce((n, g) => n + g.leaders.filter((l) => !l.ended).length, 0);
  return [smiths ? `${smiths} 个 ${NAMES.keeperWord}` : "", leaders ? `${leaders} 个 Leader 在跑` : ""].filter(Boolean).join(" · ");
}

function FireKeeperIntro({ empty, children }: { empty: boolean; children?: React.ReactNode }) {
  const hub = useHub();
  const line = fleetLine(hub);
  return (
    <div className="flex flex-col items-center gap-3 pt-8 pb-4 text-center">
      <FireKeeperAvatar size="xl" halo />
      <div className="flex flex-col items-center gap-1">
        <p className="text-lg font-medium text-text">{NAMES.superAgent}</p>
        {line ? <p className="text-sm text-secondary tabular-nums">{line}</p> : null}
        {/* Nothing said yet: what it is for, not 「暂无消息」 (5.1). */}
        {empty ? <p className="pt-2 text-sm text-secondary">随手记、问问题；说「交给某个项目」，我会转给它的 {NAMES.keeperWord}</p> : null}
      </div>
      {children}
    </div>
  );
}

const SWAP_ERRORS: Record<string, string> = {
  target_unavailable: "目标启动配置不可用，请检查这台电脑的运行时设置",
  old_busy: "旧会话仍在工作，请等它结束或重新选择交接方式",
  end_failed: "没结束旧会话，请查看上次的对话",
  end_unconfirmed: "旧会话是否结束还不确定，请查看当前状态",
  start_failed: "没启动新 agent，请检查目标电脑后重新开启 Fire Keeper",
  hub_restarted: "Firelink 重启时中止了换 agent，请查看当前会话",
};

function FireKeeperSwapLine({ swap, pending }: { swap?: FireKeeperSwapView; pending?: string }) {
  if (!swap && !pending) return null;
  const phase = swap?.phase;
  const message = pending ?? (phase === "waiting" ? "等这一轮结束…" :
    phase === "handoff" ? "正在交接…" :
    phase === "ending" ? "正在结束旧会话…" :
    phase === "starting" ? "正在启动新 agent…" :
    phase === "succeeded" ? `已换成 ${swap?.agent ? agentName(swap.agent) : "新 agent"}` :
    phase === "unknown" ? "新 agent 可能已经启动，请查看当前状态" :
    SWAP_ERRORS[swap?.problem ?? ""] ?? "没换成 agent，请查看当前会话");
  return (
    <div className="mx-auto w-full max-w-chat px-4 pt-2" aria-live="polite">
      <Notice tone={pending || phase === "unknown" ? "warning" : phase === "failed" ? "error" : "info"}>
        {message}
      </Notice>
      {swap?.handoffUnconfirmed ? <Notice tone="warning">旧 agent 的交接未确认，请查看原来的笔记。</Notice> : null}
    </div>
  );
}

/** Layout H's line and button when there is no Fire Keeper: the Smiths are on the Agents page. */
export const NO_FIRE_KEEPER_H = { detail: `还没有 ${NAMES.superAgent}。派活找各项目的 ${NAMES.keeperWord}，在 Agents 页。`, label: "去 Agents" };
