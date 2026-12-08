import { useEffect, useState } from "react";

import { TransportProvider } from "@/model/hub";
import type { HubSnapshot } from "@/model/types";
import { normalizeSpaceOrigin, PairError } from "@/net/pairing";
import { MainScreen } from "@/screens/main/MainScreen";
import type { Place } from "@/screens/main/parts";
import {
  SERVING_SPACE_ID,
  SpaceManager,
  SpacesProvider,
  useSpaces,
  type ExtraSpaceRecord,
} from "@/spaces";

import { FakeTransport } from "../FakeTransport";
import { SCENARIOS, type Scenario } from "../fixtures/scenarios";

/**
 * Controllable FakeTransport wrapper for multi-space gallery states and
 * Playwright E2E tests. Placeholder data only (`my-mac`, `work-box`, `acme-api`,
 * `hub.example.com`, `work.example.com`).
 */
class SpaceFakeTransport extends FakeTransport {
  private liveConnected: boolean;
  private cachedAt?: number;
  private lastBase: HubSnapshot | null = null;
  private cachedSnap: HubSnapshot | null = null;
  private readonly extraListeners = new Set<() => void>();
  onReconnect?: () => void;

  constructor(scenario: Scenario, connected: boolean, cachedAt?: number) {
    super(scenario);
    this.liveConnected = connected;
    this.cachedAt = cachedAt;
    const baseGet = this.getSnapshot;
    this.getSnapshot = (): HubSnapshot => {
      const base = baseGet();
      if (this.cachedSnap && this.lastBase === base) return this.cachedSnap;
      this.lastBase = base;
      this.cachedSnap = {
        ...base,
        hub: {
          ...base.hub,
          connected: this.liveConnected,
          cachedAt: this.liveConnected ? undefined : (this.cachedAt ?? base.hub.cachedAt ?? base.now - 15 * 60_000),
        },
      };
      return this.cachedSnap;
    };
    const baseSub = this.subscribe;
    this.subscribe = (listener: () => void): (() => void) => {
      const off = baseSub(listener);
      this.extraListeners.add(listener);
      return () => {
        off();
        this.extraListeners.delete(listener);
      };
    };
  }

  setConnected(connected: boolean, cachedAt?: number): void {
    if (this.liveConnected === connected && cachedAt === undefined) return;
    this.liveConnected = connected;
    if (!connected) this.cachedAt = cachedAt ?? Date.now();
    this.cachedSnap = null;
    for (const l of this.extraListeners) l();
  }

  override reconnect(): void {
    this.onReconnect?.();
  }
}

/** Fixed 14:15 timestamp matching docs/spaces.md §3.2 cache line example. */
export const CACHE_14_15 = new Date(2026, 10, 29, 14, 15, 0).getTime();

export function buildPersonalScenario(waiting: boolean): Scenario {
  return {
    title: "个人空间",
    snapshot: () => {
      const base = (waiting ? SCENARIOS.default : SCENARIOS.calm).snapshot();
      const sessions = base.sessions.map((s) =>
        s.role === "super" ? { ...s, id: "personal-fk", title: "个人日程和项目整理" } : s,
      );
      const details = { ...base.details };
      const oldSuper = base.sessions.find((s) => s.role === "super");
      if (oldSuper && details[oldSuper.id]) {
        details["personal-fk"] = details[oldSuper.id]!;
      }
      return {
        ...base,
        hub: { ...base.hub, name: "个人" },
        sessions,
        details,
      };
    },
  };
}

/** The company space; `offlineAt` shows it as unreachable with a cache from that time (docs/spaces.md 3.2). */
export function buildCompanyScenario(waiting: boolean, offlineAt?: number): Scenario {
  return {
    title: "公司空间",
    snapshot: () => {
      const base = (waiting ? SCENARIOS.default : SCENARIOS.calm).snapshot();
      const companyMachines = [
        {
          id: "m-work-1",
          name: "work-box",
          online: true,
          build: 0, latestBuild: 0, updatesItself: false, behind: false, canUpdate: false, setupProblems: 0,
        },
      ];
      const workProject = {
        id: "proj-work-acme",
        name: "acme-api",
        keys: ["git:work.example.com/team/acme-api"],
        pinned: true,
        machines: ["work-box"],
        dirs: ["/srv/work/acme-api"],
        locations: [{ machineId: "m-work-1", machineName: "work-box", envId: "native", dir: "/srv/work/acme-api" }],
        createdAt: base.now - 86_400_000,
        rev: 1,
      };
      const baseSuper = base.sessions.find((s) => s.role === "super");
      const baseKeeper = base.sessions.find((s) => s.role === "keeper");
      const baseLeader = base.sessions.find((s) => s.role === "leader");
      const sessions = [
        ...(baseSuper
          ? [
              {
                ...baseSuper,
                id: "work-fk",
                machine: "work-box",
                title: "公司发布排期与值班",
                project: "acme-api",
                projectId: "proj-work-acme",
              },
            ]
          : []),
        ...(baseKeeper
          ? [
              {
                ...baseKeeper,
                id: "work-keeper-acme",
                machine: "work-box",
                project: "acme-api",
                projectId: "proj-work-acme",
                title: "公司 acme-api Keeper",
              },
            ]
          : []),
        ...(baseLeader
          ? [
              {
                ...baseLeader,
                id: "work-leader-acme",
                machine: "work-box",
                project: "acme-api",
                projectId: "proj-work-acme",
                parentId: baseKeeper ? "work-keeper-acme" : undefined,
                title: "公司内部 acme-api 权限审计",
                brief: { goal: "公司内部 acme-api 权限审计", now: "等值班人确认权限范围" },
                attention: waiting ? ("waiting" as const) : ("quiet" as const),
              },
            ]
          : []),
      ];
      const details: HubSnapshot["details"] = {};
      if (baseSuper && base.details[baseSuper.id]) details["work-fk"] = base.details[baseSuper.id]!;
      if (baseKeeper && base.details[baseKeeper.id]) {
        details["work-keeper-acme"] = { ...base.details[baseKeeper.id]!, turns: [] };
      }
      if (baseLeader && base.details[baseLeader.id]) details["work-leader-acme"] = base.details[baseLeader.id]!;
      return {
        ...base,
        hub: { ...base.hub, name: "公司", ...(offlineAt ? { connected: false, cachedAt: offlineAt } : {}) },
        machines: companyMachines,
        envs: [
          {
            machineId: "m-work-1",
            machineName: "work-box",
            envId: "native",
            name: "work-box",
            online: true,
            hostState: "ready",
            launchable: true,
            hostKind: "runtime",
            caps: ["runtime", "ledger"],
          },
        ],
        projects: [workProject],
        ledgers: {},
        tasks: [],
        sessions,
        details,
      };
    },
  };
}

export const WORK_DEMO_SPACE: ExtraSpaceRecord = {
  id: "space-work",
  url: "https://work.example.com:8443",
  hubId: "hub-work",
  hubName: "公司",
  deviceId: "dev-work-demo",
  role: "owner",
  token: "demo-work-token",
  icon: "work",
  color: "blue",
};

export interface SpacesDemoProps {
  /** Whether the company space is already paired at start. */
  withCompany?: boolean;
  /** Whether the company space starts reachable. */
  companyReachable?: boolean;
  /** Whether the company space starts active and immediately drops to show its cache line. */
  activeCompanyDropped?: boolean;
  /** Whether the inactive company space has a waiting item (red dot). */
  companyWaiting?: boolean;
  /** Initial place for the active space (e.g. open Settings or Add Space sheet). */
  initialPlace?: Place;
  /** Optional probe timeout override for E2E fallback tests. */
  probeTimeoutMs?: number;
}

interface SpacesDemoHandle {
  dropCompany: () => void;
  restoreCompany: () => void;
  checkReachability: () => void;
}

declare global {
  interface Window {
    bonfireSpacesDemo?: SpacesDemoHandle;
  }
}

function SpacesShell({
  manager,
  initialPlace,
  initialSpaceId,
}: {
  manager: SpaceManager;
  initialPlace?: Place;
  initialSpaceId: string;
}) {
  const spaces = useSpaces();
  if (!spaces) return null;
  const saved = manager.getPlace(spaces.activeId);
  const startPlace = saved ?? (spaces.activeId === initialSpaceId ? initialPlace : undefined);
  return (
    <TransportProvider transport={spaces.activeTransport}>
      <MainScreen
        key={spaces.activeId}
        initial={startPlace}
        onPlace={(p) => manager.setPlace(spaces.activeId, p)}
      />
    </TransportProvider>
  );
}

/**
 * Multi-space demo wrapper backed entirely by FakeTransport instances.
 * Powers the `spaces/*` gallery states and `e2e/spaces.spec.ts`.
 */
export function SpacesDemo({
  withCompany = true,
  companyReachable = true,
  activeCompanyDropped = false,
  companyWaiting = true,
  initialPlace,
  probeTimeoutMs = 200,
}: SpacesDemoProps) {
  const [state] = useState(() => {
    const serving = new SpaceFakeTransport(buildPersonalScenario(false), true);
    let companyTransport: SpaceFakeTransport | null = null;
    const manager = new SpaceManager({
      servingName: "个人",
      servingTransport: serving,
      storage: null,
      initialServingAppearance: { icon: "home", color: "slate" },
      initialExtra: withCompany ? [WORK_DEMO_SPACE] : [],
      initialActiveId: activeCompanyDropped ? WORK_DEMO_SPACE.id : SERVING_SPACE_ID,
      probeTimeoutMs,
      reachabilityIntervalMs: 60 * 60_000,
      createTransport: (_record) => {
        const startOnline = activeCompanyDropped ? true : companyReachable;
        const t = new SpaceFakeTransport(buildCompanyScenario(companyWaiting), startOnline, CACHE_14_15);
        companyTransport = t;
        return { transport: t, stop: () => undefined };
      },
      pairSpace: async (input) => {
        const origin = normalizeSpaceOrigin(input.url);
        const code = input.code.trim();
        if (!code || code === "bad-code") {
          throw new PairError("配对码不对、过期了或者用过了，在服务器上再生成一个");
        }
        return {
          id: "space-work",
          url: origin,
          hubId: "hub-work",
          hubName: "公司",
          deviceId: "dev-work-paired",
          role: "owner",
          token: "paired-work-token",
          icon: input.icon,
          color: input.color,
        };
      },
    });
    manager.start();
    if (activeCompanyDropped) {
      manager.selectSpace(WORK_DEMO_SPACE.id);
      (companyTransport as SpaceFakeTransport | null)?.setConnected(false, CACHE_14_15);
    }
    return {
      manager,
      getCompany: () => companyTransport,
    };
  });

  useEffect(() => {
    window.bonfireSpacesDemo = {
      dropCompany: () => state.getCompany()?.setConnected(false, CACHE_14_15),
      restoreCompany: () => state.getCompany()?.setConnected(true),
      checkReachability: () => state.manager.checkReachability(),
    };
    return () => {
      delete window.bonfireSpacesDemo;
    };
  }, [state]);

  return (
    <SpacesProvider manager={state.manager}>
      <SpacesShell
        manager={state.manager}
        initialPlace={initialPlace}
        initialSpaceId={activeCompanyDropped ? WORK_DEMO_SPACE.id : SERVING_SPACE_ID}
      />
    </SpacesProvider>
  );
}
