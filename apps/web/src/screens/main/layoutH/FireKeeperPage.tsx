import { useState } from "react";

import { fireKeeperForList, hiddenFireKeeperForList } from "@/model/home";
import { useHub } from "@/model/hub";
import { RUNTIME_DISABLED_MESSAGE } from "@/model/machine";
import { keeperHome } from "@/model/selectors";
import { isLiveOrUserTroubled } from "@/model/trouble";
import type { FireKeeperSwapView, HubSnapshot } from "@/model/types";
import { NAMES } from "@/model/names";
import { agentName } from "@/model/words";
import { refParts } from "@/net/fleet";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { EmptyState } from "@/ui/EmptyState";
import { FireKeeperAvatar } from "@/ui/FireKeeperAvatar";
import { BackButton } from "@/ui/BackButton";
import { BackIcon, ComputerIcon, ForwardIcon, TerminalIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice, type NoticeTone } from "@/ui/Notice";

import { eligibleFireKeeperEnvs } from "../../project/projectState";
import { SessionView } from "../../session/SessionView";
import { useTerminalActions } from "../../terminal/TerminalOverlay";
import { ConnectionLine } from "../parts";
import { leaderGroups } from "./fleet";
import { HubPluginApprovalNotice } from "../../plugins/HubPluginApprovalNotice";
import { PairRequestCards } from "../PairRequests";
import "./safeArea.css";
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
  onOpen,
  onOpenProject,
  elsewhere,
  initialStartSheet = false,
  initialSwapSheet = false,
  onOpenPlugins,
  showConnection = true,
  onBack,
  backLabel = "Bonfire",
  showHeader = false,
  terminalInHeader = false,
  safeTop = false,
  safeBottom = false,
}: {
  onOpen?: (id: string) => void;
  onOpenProject?: (projectId: string) => void;
  elsewhere?: { detail: string; label: string; go?: () => void };
  /** Gallery hook to preview the open 「开一个 Fire Keeper」 sheet. */
  initialStartSheet?: boolean;
  initialSwapSheet?: boolean;
  onOpenPlugins?: () => void;
  /** Shows the offline cache line above the conversation (off on Layout I, which renders it at shell level). */
  showConnection?: boolean;
  /** Phone push navigation: show compact nav bar with back button. */
  onBack?: () => void;
  backLabel?: string;
  /** Show compact nav bar header even without back button (Fold right pane). */
  showHeader?: boolean;
  /** The host's own header carries 「打开终端」 and 「回到电脑」 (layout I), so no strip under it. */
  terminalInHeader?: boolean;
  safeTop?: boolean;
  safeBottom?: boolean;
}) {
  const hub = useHub();
  const [startOpen, setStartOpen] = useState(initialStartSheet);
  const [swapOpen, setSwapOpen] = useState(initialSwapSheet);
  const [viewingEnded, setViewingEnded] = useState(false);
  const [submitted, setSubmitted] = useState<{ message: string; before?: FireKeeperSwapView }>();
  const [terminalNotice, setTerminalNotice] = useState<{ tone: NoticeTone; text: string }>();

  const running = fireKeeperForList(hub);
  const hiddenFk = running ? undefined : hiddenFireKeeperForList(hub);
  const terminal = useTerminalActions(running, (tone, text) => setTerminalNotice({ tone, text }));
  const ended = hub.sessions.filter((s) => s.role === "super" && !s.paneUnverified && !isLiveOrUserTroubled(hub, s));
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

  const withHeader = showHeader || Boolean(onBack);
  const fleet = fleetLine(hub);
  const renderNavBar = () => {
    if (!withHeader) return null;
    return (
      <header
        data-safe-top={safeTop ? "" : undefined}
        className="shrink-0 border-b border-border bg-bg"
      >
        <div className="flex min-h-11 items-center gap-2 px-2 py-1">
          {onBack ? (
            <BackButton label={backLabel} ariaLabel={`回到列表（${backLabel}）`} maxWidth="sm" onClick={onBack} />
          ) : (
            <span className="w-1" />
          )}
          <FireKeeperAvatar size="sm" />
          <div className="flex min-w-0 flex-1 flex-col">
            <h1 className="truncate text-base font-medium text-text">{NAMES.superAgent}</h1>
            {running?.attention === "working" ? (
              <p className="truncate text-xs text-working-text">正在回复</p>
            ) : fleet ? (
              <p className="truncate text-xs text-secondary tabular-nums">{fleet}</p>
            ) : null}
          </div>
          {terminal.open ? <IconButton icon={TerminalIcon} label="打开终端" size="sm" variant="ghost" onClick={terminal.open} /> : null}
          {terminal.focus ? <IconButton icon={ComputerIcon} label="回到电脑" size="sm" variant="ghost" disabled={terminal.busy} onClick={terminal.focus} /> : null}
        </div>
      </header>
    );
  };

  if (viewingEnded && previous) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        <header
          data-safe-top={safeTop ? "" : undefined}
          className={cn(
            "shrink-0 border-b bg-bg transition-colors duration-fast ease-out",
            endedEdge.edge ? "border-border" : "border-transparent",
          )}
        >
          <div className="flex h-11 items-center gap-2 px-2">
            <IconButton icon={BackIcon} label="返回 Fire Keeper" onClick={() => setViewingEnded(false)} />
            <h2 className="min-w-0 flex-1 truncate text-base font-medium text-text">上次的 Fire Keeper 对话</h2>
          </div>
        </header>
        <div className="min-h-0 flex-1" onScrollCapture={endedEdge.onScrollCapture}>
          <SessionView
            sessionId={previous.id}
            header={false}
            showTerminalStrip={false}
            showConnection={false}
            compactControls="auto"
            teamTab={false}
            safeBottom={safeBottom}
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
        {renderNavBar()}
        {terminalNotice ? (
          <div className="mx-auto w-full max-w-chat px-4 pt-2">
            <Notice tone={terminalNotice.tone} onDismiss={() => setTerminalNotice(undefined)}>
              {terminalNotice.text}
            </Notice>
          </div>
        ) : null}
        {showConnection ? <ConnectionLine /> : null}
        <HubPluginApprovalNotice onOpen={onOpenPlugins} />
        {onBack ? <PairRequestCards /> : null}
        {swapNotice}
        <div className="min-h-0 flex-1">
          <SessionView
            key={running.id}
            sessionId={running.id}
            header={false}
            showTerminalStrip={!withHeader && !terminalInHeader}
            showConnection={false}
            compactControls="auto"
            teamTab={false}
            safeBottom={safeBottom}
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

  if (hiddenFk) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        {renderNavBar()}
        <HubPluginApprovalNotice onOpen={onOpenPlugins} />
        {onBack ? <PairRequestCards /> : null}
        {swapNotice}
        <div
          data-fire-keeper-hidden=""
          data-safe-bottom={safeBottom ? "" : undefined}
          className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 overflow-y-auto px-4 py-6"
        >
          <FireKeeperAvatar size="xl" />
          <EmptyState
            title={NAMES.superAgent}
            detail="在电脑上运行，认不出窗格。在电脑上的 herdr 里打开它；同一个文件夹里只开一个 Codex 就能认出来。"
          />
        </div>
      </div>
    );
  }

  const canStart = hasLedger && isOwner && runtimeEnvs.length > 0 && !blockStart;

  let detail = elsewhere?.detail ?? `还没有 ${NAMES.superAgent}。`;
  if (hasLedger) {
    if (!isOwner) detail = `还没有 ${NAMES.superAgent}，需由 owner 设备开启`;
    else if (runtimeEnvs.length === 0) detail = hub.envs.length > 0
      ? RUNTIME_DISABLED_MESSAGE
      : `还没有电脑连接到 Firelink；需要一台在线且启用了运行时的电脑才能开启 ${NAMES.superAgent}`;
    else detail = `随手记、问问题，由你确认后转交给各项目的 ${NAMES.keeperWord}。`;
  }

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      {renderNavBar()}
      <HubPluginApprovalNotice onOpen={onOpenPlugins} />
      {onBack ? <PairRequestCards /> : null}
      {swapNotice}
    <div data-safe-bottom={safeBottom ? "" : undefined} className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 overflow-y-auto px-4 py-6">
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

/** 「3 个 Keeper · 6 个 Leader 在跑」 (ui-guidelines 11.8, with layout H's names); nothing when there is nothing. */
export function fleetLine(hub: HubSnapshot): string {
  const smiths = keeperHome(hub).keepers.length;
  const leaders = leaderGroups(hub).reduce((n, g) => n + g.leaders.filter((l) => !l.ended).length, 0);
  return [smiths ? `${smiths} 个 ${NAMES.keeperWord}` : "", leaders ? `${leaders} 个 Leader 工作中` : ""].filter(Boolean).join(" · ");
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
  herdr_missing: "这台电脑没装 herdr。装好 herdr 后再试",
  herdr_too_old: "这台电脑的 herdr 太旧。在电脑上运行 herdr update 后再试",
  herdr_down: "herdr 没在运行，在电脑上打开 herdr 后再试",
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

/** Layout H's line when there is no Fire Keeper: dispatching goes through a project's Keeper (docs/layout.md 12.3). */
export const NO_FIRE_KEEPER_H = { detail: `${NAMES.superAgent} 未开启。可在项目里新建任务，交给 ${NAMES.keeperWord}。`, label: "去项目" };
