import { useState } from "react";

import { LocalMachine } from "@/model/localMachine";
import type { HubSnapshot } from "@/model/types";
import { MainScreen } from "@/screens/main/MainScreen";
import { machineGroupsOf, soloBranchKey, soloSessionsOf, treeReposOf } from "@/screens/main/layoutI/model";
import { machineExpansionStorageKey } from "@/spaces/storage";

import { SCENARIOS, type Scenario } from "../fixtures/scenarios";
import { Demo } from "./Demo";
import type { GalleryState } from "./registry";

/**
 * Each computer's 「独行」 row (docs/layout.md 12.1), in the main screen at
 * every width. A scene keeps its fold state in a space of its own, written
 * before the first render, so one scene's choice never leaks into another
 * scene or into the gallery scan.
 */
function SoloScene({ scenario, space, open }: { scenario: Scenario; space: string; open: boolean }) {
  useState(() => {
    const hub = scenario.snapshot();
    const groups = machineGroupsOf(hub, treeReposOf(hub), soloSessionsOf(hub));
    const choices = Object.fromEntries(groups.flatMap((g) => [[g.key, true], [soloBranchKey(g.key), open]]));
    try {
      window.localStorage.setItem(machineExpansionStorageKey(space), JSON.stringify(choices));
    } catch {
      // Without storage every group falls back to its default.
    }
    return null;
  });
  return (
    <LocalMachine value={{ spaceId: space }}>
      <Demo scenario={scenario}>
        <MainScreen initial={{ page: "fire-keeper" }} />
      </Demo>
    </LocalMachine>
  );
}

/** The day without anyone waiting: solo sessions that asked are at work instead. */
function noneAsking(hub: HubSnapshot): HubSnapshot {
  return {
    ...hub,
    sessions: hub.sessions.map((s) =>
      s.role === "solo" && s.attention === "waiting" ? { ...s, attention: "working", escalation: undefined } : s,
    ),
  };
}

/** No solo sessions at all: no 「独行」 row under any computer. */
function noSolo(hub: HubSnapshot): HubSnapshot {
  return { ...hub, sessions: hub.sessions.filter((s) => s.role !== "solo") };
}

function scene(title: string, space: string, open: boolean, tweak?: (hub: HubSnapshot) => HubSnapshot): GalleryState {
  const base = SCENARIOS.default;
  const scenario: Scenario = tweak ? { ...base, title, snapshot: () => tweak(base.snapshot()) } : base;
  return { title, render: () => <SoloScene scenario={scenario} space={`review-solo-${space}`} open={open} /> };
}

export const SOLO_STATES: Record<string, GalleryState> = {
  folded: scene("独行收起：等你的红圈和件数", "folded", false),
  open: scene("独行展开：会话缩进一级", "open", true),
  working: scene("独行收起：没有等你，只有在跑的", "working", false, noneAsking),
  none: scene("没有独行会话：不出这一行", "none", false, noSolo),
};
