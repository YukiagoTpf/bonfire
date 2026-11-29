// A hub's fleet as this page mirrors it (docs/protocol.md §5): the hub
// computes everything and the page applies its updates in order. Pure, as
// iOS's Fleet.swift; tests in mapping.test.ts.

import type { FleetUpdate, Persona } from "@/protocol/bonfire/v1/client_pb";
import type { Project, Task } from "@/protocol/bonfire/v1/ledger_pb";
import type { Env, Interaction, Machine, SessionRef, SessionSummary } from "@/protocol/bonfire/v1/types_pb";

/** "machine/env/session": a session's key within one hub, and its id on the screens. */
export function sessionKey(ref: SessionRef | undefined): string {
  return ref ? `${ref.machineId}/${ref.envId}/${ref.sessionId}` : "";
}

/** A key back into its parts; the session id may hold slashes of its own. */
export function refParts(key: string): { machineId: string; envId: string; sessionId: string } {
  const [machineId = "", envId = "", ...rest] = key.split("/");
  return { machineId, envId, sessionId: rest.join("/") };
}

export interface Fleet {
  rev: bigint;
  machines: ReadonlyMap<string, Machine>;
  /** By "machine/env". */
  envs: ReadonlyMap<string, Env>;
  /** By "machine/env/session". */
  sessions: ReadonlyMap<string, SessionSummary>;
  interactions: ReadonlyMap<string, Interaction>;
  personas: ReadonlyMap<string, Persona>;
  /** Canonical projects assigned by an L1+ hub (by Project.id). */
  projects: ReadonlyMap<string, Project>;
  /** Canonical tasks owned by Leaders on an L1+ hub (by Task.id). */
  tasks: ReadonlyMap<string, Task>;
}

export const EMPTY_FLEET: Fleet = {
  rev: 0n,
  machines: new Map(),
  envs: new Map(),
  sessions: new Map(),
  interactions: new Map(),
  personas: new Map(),
  projects: new Map(),
  tasks: new Map(),
};

/** The fleet after one update: a full one starts over; deletions last. */
export function applyFleet(fleet: Fleet, u: FleetUpdate): Fleet {
  const base = u.full ? EMPTY_FLEET : fleet;
  const machines = new Map(base.machines);
  const envs = new Map(base.envs);
  const sessions = new Map(base.sessions);
  const interactions = new Map(base.interactions);
  const personas = new Map(base.personas);
  const projects = new Map(base.projects);
  const tasks = new Map(base.tasks);
  for (const m of u.machines) machines.set(m.machineId, m);
  for (const e of u.envs) envs.set(`${e.machineId}/${e.envId}`, e);
  for (const s of u.sessions) sessions.set(sessionKey(s.ref), s);
  for (const i of u.interactions) interactions.set(i.id, i);
  for (const p of u.personas) personas.set(p.family, p);
  for (const p of u.projects) projects.set(p.id, p);
  for (const t of u.tasks) tasks.set(t.id, t);
  for (const d of u.deleted) {
    const maps: Record<string, Map<string, unknown>> = {
      machine: machines,
      env: envs,
      session: sessions,
      interaction: interactions,
      persona: personas,
      project: projects,
      task: tasks,
    };
    maps[d.kind]?.delete(d.key);
  }
  const rev = u.full ? u.rev : u.rev > fleet.rev ? u.rev : fleet.rev;
  return { rev, machines, envs, sessions, interactions, personas, projects, tasks };
}
