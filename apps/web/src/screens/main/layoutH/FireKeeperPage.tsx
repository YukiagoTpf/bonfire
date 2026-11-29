import { useState } from "react";

import { useHub } from "@/model/hub";
import { keeperHome } from "@/model/selectors";
import type { HubSnapshot } from "@/model/types";
import { NAMES } from "@/model/names";
import { Button } from "@/ui/Button";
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
  onOpenPlugins?: () => void;
  /** Shows the offline cache line above the conversation (off on Layout I, which renders it at shell level). */
  showConnection?: boolean;
}) {
  const hub = useHub();
  const [startOpen, setStartOpen] = useState(initialStartSheet);
  const [viewingEnded, setViewingEnded] = useState(false);

  const running = hub.sessions.find((s) => s.role === "super" && !s.ended);
  const previous = hub.sessions
    .filter((s) => s.role === "super" && s.ended)
    .sort((a, b) => b.updatedAt - a.updatedAt)[0];

  if (running) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        {showConnection ? <ConnectionLine /> : null}
        <HubPluginApprovalNotice onOpen={onOpenPlugins} />
        <div className="min-h-0 flex-1">
          <SessionView
            sessionId={running.id}
            header={false}
            showConnection={false}
            compactControls="auto"
            teamTab={false}
            chat
            onOpenSession={onOpen}
            onOpenProject={onOpenProject}
            intro={<FireKeeperIntro empty={!hub.details[running.id]?.turns.length} />}
            composerAccessory={
              newChat ? (
                <Notice tone="info" onDismiss={onDismissNewChat}>
                  演示里还不能新建会话
                </Notice>
              ) : undefined
            }
          />
        </div>
      </div>
    );
  }

  if (viewingEnded && previous) {
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border bg-surface px-2">
          <IconButton icon={BackIcon} label="返回 Fire Keeper" onClick={() => setViewingEnded(false)} />
          <h2 className="min-w-0 flex-1 truncate text-sm font-medium text-text">上次的 Fire Keeper 对话</h2>
        </header>
        <div className="min-h-0 flex-1">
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

  const hasLedger = hub.hub.caps.ledger;
  const isOwner = hub.hub.role === "owner";
  const runtimeEnvs = eligibleFireKeeperEnvs(hub.envs);
  const canStart = hasLedger && isOwner && runtimeEnvs.length > 0;

  let detail = elsewhere?.detail ?? `还没有 ${NAMES.superAgent}。`;
  if (hasLedger) {
    if (!isOwner) detail = `还没有 ${NAMES.superAgent}，需由 owner 设备开启`;
    else if (runtimeEnvs.length === 0) detail = `需要一台在线且启用了运行时的电脑才能开启 ${NAMES.superAgent}`;
    else detail = `随手记、问问题，由你确认后转交给各项目的 ${NAMES.keeperWord}。`;
  }

  return (
    <div className="flex h-full flex-col">
      <HubPluginApprovalNotice onOpen={onOpenPlugins} />
    <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-4">
      <FireKeeperAvatar size="xl" halo />
      <EmptyState
        title={NAMES.superAgent}
        detail={detail}
        action={
          <div className="flex flex-wrap items-center justify-center gap-2">
            {canStart ? (
              <Button variant="primary" size="sm" onClick={() => setStartOpen(true)}>
                {`开一个 ${NAMES.superAgent}`}
              </Button>
            ) : null}
            {elsewhere?.go ? (
              <Button variant="secondary" size="sm" onClick={elsewhere.go}>
                {elsewhere.label}
              </Button>
            ) : null}
          </div>
        }
      />
      {hasLedger && previous ? (
        <button
          type="button"
          onClick={() => setViewingEnded(true)}
          className="inline-flex min-h-9 cursor-pointer items-center gap-1 rounded-md px-2 text-xs text-secondary outline-none hover:text-text focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:min-h-11"
        >
          <span>看上次的对话</span>
          <ForwardIcon aria-hidden className="size-3.5 shrink-0" />
        </button>
      ) : null}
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

function FireKeeperIntro({ empty }: { empty: boolean }) {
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
    </div>
  );
}

/** Layout H's line and button when there is no Fire Keeper: the Smiths are on the Agents page. */
export const NO_FIRE_KEEPER_H = { detail: `还没有 ${NAMES.superAgent}。派活找各项目的 ${NAMES.keeperWord}，在 Agents 页。`, label: "去 Agents" };
