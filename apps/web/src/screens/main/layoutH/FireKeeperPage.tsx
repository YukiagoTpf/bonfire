import { useHub } from "@/model/hub";
import { keeperHome } from "@/model/selectors";
import type { HubSnapshot } from "@/model/types";
import { NAMES } from "@/model/names";
import { BonfireMark } from "@/ui/BonfireMark";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";
import { Notice } from "@/ui/Notice";

import { SessionView } from "../../session/SessionView";
import { leaderGroups } from "./fleet";

/**
 * The Fire Keeper's page (docs/layout.md section 12; the SuperAgent of
 * docs/redesign.md section 8): its conversation, full width, without a header of its own,
 * since the shell's bar above already says whose page this is. Above the
 * conversation, scrolling with it, the app's bonfire in a soft glow, the
 * name and one line on the fleet: what greets a quiet page, and what the
 * top of a long one ends in.
 * The conversation reads as a chat (docs/layout.md 12.4): SessionView's chat
 * mode, bubbles on both sides, handoffs as cards.
 * `newChat`: the bar's 「新建会话」 was pressed; the demo cannot start one
 * and says so above the input. `onOpen`: a sent handoff's line opens that
 * Smith.
 * With no Fire Keeper (the protocol has no such role yet, so a real
 * Firelink never has one): where work goes instead, the Smiths, and a
 * light button there (docs/layout.md 12.4). `elsewhere`: that line and
 * button; layout H's goes to the Agents page.
 */
export function FireKeeperPage({
  newChat,
  onDismissNewChat,
  onOpen,
  elsewhere,
}: {
  newChat: boolean;
  onDismissNewChat: () => void;
  onOpen?: (id: string) => void;
  elsewhere?: { detail: string; label: string; go?: () => void };
}) {
  const hub = useHub();
  const agent = hub.sessions.find((s) => s.role === "super");
  if (!agent)
    return (
      <div className="flex h-full flex-col items-center justify-center gap-2">
        <BonfireMark size="xl" ember />
        <EmptyState
          title={NAMES.superAgent}
          detail={elsewhere?.detail ?? `还没有 ${NAMES.superAgent}。`}
          action={
            elsewhere?.go ? (
              <Button size="sm" onClick={elsewhere.go}>
                {elsewhere.label}
              </Button>
            ) : undefined
          }
        />
      </div>
    );
  return (
    <SessionView
      sessionId={agent.id}
      header={false}
      showConnection={false}
      compactControls="auto"
      teamTab={false}
      chat
      onOpenSession={onOpen}
      intro={<FireKeeperIntro empty={!hub.details[agent.id]?.turns.length} />}
      composerAccessory={
        newChat ? (
          <Notice tone="info" onDismiss={onDismissNewChat}>
            演示里还不能新建会话
          </Notice>
        ) : undefined
      }
    />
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
      <BonfireMark size="xl" ember />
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
