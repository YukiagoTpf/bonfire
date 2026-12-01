import { useRef, useState } from "react";

import type { DesktopBridge, LocalStatus, SignInResult } from "@/desktop/bridge";
import { DesktopFrame, DesktopSheet, type DesktopPlatform } from "@/desktop/DesktopFrame";
import LocalPanel from "@/desktop/LocalPanel";
import { PairForm } from "@/desktop/PairForm";
import { useHub, useTransport } from "@/model/hub";
import type { HubSnapshot } from "@/model/types";
import { MainScreen } from "@/screens/main/MainScreen";
import NewSession from "@/screens/main/NewSessionForm";
import { SpaceSwitcher, SpaceSwitcherInToolbar, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";
import { CloseIcon } from "@/ui/icons";

import { SCENARIOS, type Scenario } from "../fixtures/scenarios";
import { Demo } from "./Demo";
import qr from "./desktop-review-qr.png";
import "./desktop-demo.css";

type SignInState = "address" | "requesting" | "waiting" | "approved" | "denied" | "expired" | "retry" | "code";
type Panel = "add" | "local";

export const reviewPairTarget = { address: "https://hub.example.com", pin: "" };
export const reviewLocal: LocalStatus = {
  state: "running", machineId: "m-1", version: "0.4.0", installed: true, running: true, ipcReachable: true, busy: false, action: null,
};
const unpairedLocal: LocalStatus = {
  state: "stopped", version: "0.4.0", installed: true, running: false, ipcReachable: false, busy: false, action: "start",
};
const personal: SpaceSwitcherEntry = { id: "personal", name: "个人空间", icon: "laptop", color: "blue", hasWaiting: false };
const company: SpaceSwitcherEntry = { id: "company", name: "团队空间", icon: "work", color: "teal", hasWaiting: true };

/**
 * Adds a WSL environment and machine-prefixed session keys on `m-1` (`my-mac`)
 * so `desktop/local-paired` exercises environments (incl. WSL), running agents
 * with state marks, and launching a new session without changing shared fixtures.
 */
function buildDesktopSnapshot(): HubSnapshot {
  const base = SCENARIOS.default.snapshot();
  const idMap = new Map<string, string>();
  for (const s of base.sessions) {
    if (s.machine !== "my-mac") continue;
    const envId = s.id === "claude:s-slog" ? "wsl:Ubuntu" : "native";
    idMap.set(s.id, `m-1/${envId}/${s.id}`);
  }
  const mapId = (id: string) => idMap.get(id) ?? id;
  const mapOpt = (id?: string) => (id ? mapId(id) : undefined);

  const envs = [...base.envs];
  const nativeIdx = envs.findIndex((e) => e.machineId === "m-1" && e.envId === "native");
  const wslEnv = {
    machineId: "m-1",
    machineName: "my-mac",
    envId: "wsl:Ubuntu",
    name: "wsl:Ubuntu",
    online: true,
    hostKind: "runtime",
    caps: ["ledger"],
  };
  if (nativeIdx >= 0) envs.splice(nativeIdx + 1, 0, wslEnv);
  else envs.unshift(wslEnv);

  const sessions = base.sessions.map((s) => ({
    ...s,
    id: mapId(s.id),
    parentId: mapOpt(s.parentId),
    escalation: s.escalation?.card
      ? { ...s.escalation, card: { ...s.escalation.card, sessionId: mapId(s.escalation.card.sessionId) } }
      : s.escalation,
    handoffs: s.handoffs?.map((h) => ({ ...h, smithId: mapOpt(h.smithId) })),
  }));

  const details: HubSnapshot["details"] = {};
  for (const [id, detail] of Object.entries(base.details)) {
    details[mapId(id)] = {
      ...detail,
      turns: detail.turns.map((turn) => ({
        ...turn,
        blocks: turn.blocks.map((block) =>
          block.kind === "leader" ? { ...block, sessionId: mapId(block.sessionId) } : block,
        ),
      })),
    };
  }

  const tasks = base.tasks.map((t) => ({
    ...t,
    leaderSessionId: mapId(t.leaderSessionId),
  }));

  return { ...base, envs, sessions, details, tasks };
}

const DESKTOP_SCENARIO: Scenario = {
  title: SCENARIOS.default.title,
  snapshot: buildDesktopSnapshot,
};

export function createDesktopReviewBridge(state: SignInState, gates?: { request: Promise<void>; approval: Promise<SignInResult> }):
  Pick<DesktopBridge, "startSignIn" | "waitForSignIn" | "cancelSignIn" | "pair" | "localAction" | "switchSpace"> {
  let requests = 0;
  const pending = new Promise<never>(() => {});
  return {
    async startSignIn() {
      ++requests;
      await gates?.request;
      if (state === "requesting") return pending;
      if (state === "retry" && requests === 1) throw new Error("这台电脑上的 Bonfire 没连上 Firelink，请重新申请");
      if (state === "code") return null;
      return { id: `review-${requests}`, code: "3817", qr, expiresAt: Date.now() + 300_000 };
    },
    async waitForSignIn() {
      if (gates) return gates.approval;
      if (requests === 1 && (state === "approved" || state === "denied" || state === "expired")) return state;
      return pending;
    },
    async cancelSignIn() {},
    async pair() {},
    async localAction() {},
    async switchSpace() {},
  };
}

function ReviewWindowControls({ platform }: { platform: DesktopPlatform }) {
  if (platform === "mac") return <span data-review-window-buttons="mac" aria-hidden><i /><i /><i /></span>;
  return <span data-review-window-buttons="windows" aria-hidden>
    <span><i data-review-minimize="" /></span>
    <span><i data-review-maximize="" /></span>
    <span><CloseIcon className="size-4" /></span>
  </span>;
}

function PairedDesktop({
  platform,
  bridge,
  initialPanel,
}: {
  platform: DesktopPlatform;
  bridge: ReturnType<typeof createDesktopReviewBridge>;
  initialPanel?: Panel;
}) {
  const snapshot = useHub();
  const transport = useTransport();
  const [open, setOpen] = useState<Panel | null>(initialPanel ?? null);
  const [active, setActive] = useState(personal);
  const [session, setSession] = useState<string>();
  const [launching, setLaunching] = useState(false);
  const [launchEnv, setLaunchEnv] = useState<string>();
  const add = useRef<HTMLButtonElement>(null);
  const local = useRef<HTMLButtonElement>(null);

  const launchEnvs = snapshot.envs.filter((env) => env.online && (env.hostKind === "runtime" || env.hostKind === "herdr"));
  const openSession = (id: string) => {
    setSession(id);
    setOpen(null);
  };

  const switcher = (
    <SpaceSwitcher
      variant="toolbar"
      snapshot={{ active, visible: [personal, company] }}
      onSelect={(id) => setActive(id === company.id ? company : personal)}
      onAdd={() => setOpen("add")}
      addRef={add}
    />
  );

  return (
    <DesktopFrame
      platform={platform}
      windowControls={<ReviewWindowControls platform={platform} />}
      switcher={switcher}
      localRef={local}
      onLocal={() => setOpen("local")}
    >
      <SpaceSwitcherInToolbar value>
        <MainScreen key={session ?? active.id} initial={session ? { page: "agents", session } : undefined} />
      </SpaceSwitcherInToolbar>
      <DesktopSheet
        open={open === "add"}
        title="添加 Firelink"
        finalFocus={add}
        onOpenChange={(next) => {
          if (!next) {
            void bridge.cancelSignIn();
            setOpen(null);
          }
        }}
      >
        <PairForm bridge={bridge} inSheet />
      </DesktopSheet>
      <LocalPanel
        open={open === "local"}
        bridge={bridge}
        local={reviewLocal}
        snapshot={snapshot}
        machineId={reviewLocal.machineId}
        finalFocus={local}
        close={() => setOpen(null)}
        onClosed={() => {
          setLaunching(false);
          setLaunchEnv(undefined);
        }}
        openSession={openSession}
        newSession={launchEnvs.length ? (envKey) => {
          setLaunchEnv(envKey);
          setLaunching(true);
        } : undefined}
        launcher={launching ? (
          <NewSession
            envs={launchEnvs}
            initialEnvKey={launchEnv}
            machineId={reviewLocal.machineId}
            transport={transport}
            close={() => {
              setLaunching(false);
              setLaunchEnv(undefined);
            }}
            opened={openSession}
          />
        ) : undefined}
      />
    </DesktopFrame>
  );
}

export function DesktopDemo({ platform = "mac", paired = false, panel, signIn = "address" }: {
  platform?: DesktopPlatform;
  paired?: boolean;
  panel?: Panel;
  signIn?: SignInState;
}) {
  const [open, setOpen] = useState<Panel | null>(panel ?? null);
  const [bridge] = useState(() => createDesktopReviewBridge(signIn));
  const local = useRef<HTMLButtonElement>(null);

  return (
    <div data-desktop-review="">
      {paired ? (
        <Demo scenario={DESKTOP_SCENARIO}>
          <PairedDesktop platform={platform} bridge={bridge} initialPanel={panel} />
        </Demo>
      ) : (
        <DesktopFrame
          platform={platform}
          windowControls={<ReviewWindowControls platform={platform} />}
          localRef={local}
          onLocal={() => setOpen("local")}
        >
          <main data-desktop-pair-area="" className="bg-surface-sunken p-6">
            <PairForm bridge={bridge} local={signIn === "address" ? undefined : reviewPairTarget} />
          </main>
          <LocalPanel open={open === "local"} bridge={bridge} local={unpairedLocal} finalFocus={local} close={() => setOpen(null)} />
        </DesktopFrame>
      )}
    </div>
  );
}
