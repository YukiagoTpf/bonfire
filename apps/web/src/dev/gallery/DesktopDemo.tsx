import { useRef, useState } from "react";

import type { DesktopBridge, LocalStatus, SignInResult } from "@/desktop/bridge";
import { DesktopFrame, DesktopSheet, type DesktopPlatform } from "@/desktop/DesktopFrame";
import { UpdatePrompt } from "@/desktop/UpdatePrompt";
import LocalPanel from "@/desktop/LocalPanel";
import { PairForm } from "@/desktop/PairForm";
import { useHub, useTransport } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import { hostProblemMessage } from "@/model/transport";
import type { EnvHostState, HubSnapshot } from "@/model/types";
import { MainScreen } from "@/screens/main/MainScreen";
import NewSession from "@/screens/main/NewSessionForm";
import { SpaceSwitcher, SpaceSwitcherInToolbar, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";
import { CloseIcon } from "@/ui/icons";

import { SCENARIOS, type Scenario } from "../fixtures/scenarios";
import { Demo } from "./Demo";
import { buildCompanyScenario, buildPersonalScenario, CACHE_14_15 } from "./SpacesDemo";
import qr from "./desktop-review-qr.png";
import "./desktop-demo.css";

type SignInState = "address" | "requesting" | "waiting" | "approved" | "denied" | "expired" | "retry" | "code";
type Panel = "add" | "local";

/** Two spaces in the title bar with each space's own data (docs/spaces.md 3.1-3.2). */
export interface DesktopSpaces {
  /** The space open at start. */
  active: "personal" | "company";
  /** The company space is reached through the personal Firelink. */
  relayed?: boolean;
  /** The company space cannot be reached; it shows its cache. */
  companyOffline?: boolean;
}

const SPACE_PERSONAL: SpaceSwitcherEntry = { id: "personal", name: "个人", icon: "home", color: "slate", hasWaiting: false };
const SPACE_COMPANY: SpaceSwitcherEntry = { id: "company", name: "公司", icon: "work", color: "blue", hasWaiting: true };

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
function buildDesktopSnapshot(baseScenario: Scenario = SCENARIOS.default, herdrHostState?: EnvHostState): HubSnapshot {
  const base = baseScenario.snapshot();
  const idMap = new Map<string, string>();
  for (const s of base.sessions) {
    if (s.machine !== "my-mac") continue;
    const envId = s.id === "claude:s-slog" ? "wsl:Ubuntu" : "native";
    idMap.set(s.id, `m-1/${envId}/${s.id}`);
  }
  const mapId = (id: string) => idMap.get(id) ?? id;
  const mapOpt = (id?: string) => (id ? mapId(id) : undefined);

  const envs = [...base.envs];
  if (herdrHostState) {
    const herdr = envs.find((e) => e.machineId === "m-1" && e.hostKind === "herdr");
    if (herdr) {
      herdr.online = herdrHostState === "ready";
      herdr.hostState = herdrHostState;
      herdr.launchable = true;
    }
  }
  const nativeIdx = envs.findIndex((e) => e.machineId === "m-1" && e.envId === "native");
  const wslEnv = {
    machineId: "m-1",
    machineName: "my-mac",
    envId: "wsl:Ubuntu",
    name: "wsl:Ubuntu",
    online: true,
    hostState: "ready" as const,
    launchable: true,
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
        ...(turn.launchedWorkers ? { launchedWorkers: turn.launchedWorkers.map(mapId) } : {}),
        blocks: turn.blocks.map((block) =>
          block.kind === "leader" ? { ...block, sessionId: mapId(block.sessionId) } : block,
        ),
      })),
    };
  }

  const tasks = base.tasks.map((t) => ({
    ...t,
    leaderSessionId: mapId(t.leaderSessionId),
    ...(t.leaderSessionIds ? { leaderSessionIds: t.leaderSessionIds.map(mapId) } : {}),
  }));

  return { ...base, envs, sessions, details, tasks };
}

const DESKTOP_SCENARIO: Scenario = {
  title: SCENARIOS.default.title,
  snapshot: () => buildDesktopSnapshot(),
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
  initialLaunching = false,
  initialLaunchEnv,
  initialLaunchError,
  initialLaunchErrorDetail,
  spaces,
  update,
}: {
  platform: DesktopPlatform;
  bridge: ReturnType<typeof createDesktopReviewBridge>;
  initialPanel?: Panel;
  initialLaunching?: boolean;
  initialLaunchEnv?: string;
  initialLaunchError?: string;
  initialLaunchErrorDetail?: string;
  spaces?: DesktopSpaces;
  update?: number;
}) {
  const snapshot = useHub();
  const transport = useTransport();
  const [open, setOpen] = useState<Panel | null>(initialPanel ?? null);
  const entries = spaces ? { personal: SPACE_PERSONAL, company: SPACE_COMPANY } : { personal, company };
  const [active, setActive] = useState(spaces?.active === "company" ? entries.company : entries.personal);
  const [spaceScenarios] = useState(() =>
    spaces
      ? {
          personal: buildPersonalScenario(false),
          company: buildCompanyScenario(true, spaces.companyOffline ? CACHE_14_15 : undefined),
        }
      : undefined,
  );
  const [session, setSession] = useState<string>();
  const [launching, setLaunching] = useState(initialLaunching);
  const [launchEnv, setLaunchEnv] = useState<string | undefined>(initialLaunchEnv);
  const add = useRef<HTMLButtonElement>(null);
  const local = useRef<HTMLButtonElement>(null);

  const canLaunch = snapshot.envs.length > 0;
  const openSession = (id: string) => {
    setSession(id);
    setOpen(null);
  };

  const switcher = (
    <SpaceSwitcher
      variant="toolbar"
      snapshot={{
        active: { ...active, hasWaiting: false },
        visible: [entries.personal, entries.company].map((e) => (e.id === active.id ? { ...e, hasWaiting: false } : e)),
      }}
      onSelect={(id) => setActive(id === entries.company.id ? entries.company : entries.personal)}
      relayedBy={spaces?.relayed && active.id === entries.company.id ? entries.personal.name : undefined}
      onAdd={() => setOpen("add")}
      addRef={add}
    />
  );

  const localMachineId = !spaces || active.id === entries.personal.id ? reviewLocal.machineId : undefined;

  return (
    <DesktopFrame
      platform={platform}
      windowControls={<ReviewWindowControls platform={platform} />}
      switcher={switcher}
      update={update ? <UpdatePrompt update={{ build: update, applying: false }} apply={reviewApply} failed={() => {}} /> : undefined}
      localRef={local}
      localStatus="online"
      onLocal={() => setOpen("local")}
    >
      <SpaceSwitcherInToolbar value>
        <LocalMachine value={{ spaceId: active.id, machineId: localMachineId, inDesktop: true }}>
          {spaceScenarios ? (
            <Demo key={active.id} scenario={active.id === entries.company.id ? spaceScenarios.company : spaceScenarios.personal}>
              <MainScreen key={session ?? active.id} initial={session ? { page: "agents", session } : undefined} />
            </Demo>
          ) : (
            <MainScreen key={session ?? active.id} initial={session ? { page: "agents", session } : undefined} />
          )}
        </LocalMachine>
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
        newSession={canLaunch ? (envKey) => {
          setLaunchEnv(envKey);
          setLaunching(true);
        } : undefined}
        launcher={launching ? (
          <NewSession
            envs={snapshot.envs}
            machines={snapshot.machines}
            initialEnvKey={launchEnv}
            machineId={reviewLocal.machineId}
            locations={snapshot.projects[0]?.locations}
            transport={transport}
            initialError={initialLaunchError}
            initialErrorDetail={initialLaunchErrorDetail}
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

// The review page has no shell to restart into: show the busy state for good.
const reviewApply = () => new Promise<boolean>(() => {});

export function DesktopDemo({
  platform = "mac",
  paired = false,
  panel,
  signIn = "address",
  spaces,
  update,
  scenario,
  herdrHostState,
  initialLaunching = false,
  initialLaunchEnv,
}: {
  platform?: DesktopPlatform;
  update?: number;
  paired?: boolean;
  panel?: Panel;
  signIn?: SignInState;
  spaces?: DesktopSpaces;
  scenario?: Scenario;
  herdrHostState?: EnvHostState;
  initialLaunching?: boolean;
  initialLaunchEnv?: string;
}) {
  const [open, setOpen] = useState<Panel | null>(panel ?? null);
  const [bridge] = useState(() => createDesktopReviewBridge(signIn));
  const local = useRef<HTMLButtonElement>(null);
  const demoScenario: Scenario = scenario
    ? { ...scenario, snapshot: () => buildDesktopSnapshot(scenario, herdrHostState) }
    : herdrHostState
      ? { ...DESKTOP_SCENARIO, snapshot: () => buildDesktopSnapshot(SCENARIOS.default, herdrHostState) }
      : DESKTOP_SCENARIO;
  const problem = scenario?.fake?.startHostProblem;
  const launchError = problem ? hostProblemMessage(problem) : undefined;
  const launchErrorDetail = problem?.detail;

  return (
    <div data-desktop-review="">
      {paired ? (
        <Demo scenario={demoScenario}>
          <PairedDesktop
            platform={platform}
            bridge={bridge}
            initialPanel={panel}
            initialLaunching={initialLaunching}
            initialLaunchEnv={initialLaunchEnv ?? (initialLaunching ? "m-1/herdr" : undefined)}
            initialLaunchError={launchError}
            initialLaunchErrorDetail={launchErrorDetail}
            spaces={spaces}
            update={update}
          />
        </Demo>
      ) : (
        <DesktopFrame
          platform={platform}
          windowControls={<ReviewWindowControls platform={platform} />}
          localRef={local}
          localStatus="offline"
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
