import { create } from "@bufbuild/protobuf";

import { sessionKey, type Fleet } from "@/net/fleet";
import { ProjectLocationSchema, ProjectSchema, type Project } from "@/protocol/bonfire/v1/ledger_pb";
import {
  Attention,
  BoardColumnSchema,
  BoardSchema,
  BriefSchema,
  DialogSchema,
  EnvSchema,
  EnvStatus,
  EscalationSchema,
  FormRequestSchema,
  HostStatus,
  InteractionSchema,
  InteractionState,
  InteractionVia,
  MachineSchema,
  PermissionOptionSchema,
  PermissionRequestSchema,
  PermissionScope,
  PlanReviewSchema,
  QuestionSchema,
  QuestionsSchema,
  SessionRefSchema,
  SessionRole,
  SessionState,
  SessionSummarySchema,
  SessionTroubleKind,
  SessionTroubleSchema,
  SessionWorktreeSchema,
  TeamCountsSchema,
  TodoItemSchema,
  TodoStatus,
  WorktreeState,
  type Env,
  type Interaction,
  type Machine,
  type SessionRef,
  type SessionSummary,
} from "@/protocol/bonfire/v1/types_pb";

import { buildHomeModel, type HomeModel } from "./home";
import type { HubSnapshot, InteractionView, SessionView } from "./types";

const ROLE_MAP: Record<SessionView["role"], SessionRole> = {
  super: SessionRole.FIRE_KEEPER,
  keeper: SessionRole.KEEPER,
  leader: SessionRole.LEADER,
  worker: SessionRole.WORKER,
  solo: SessionRole.UNSPECIFIED,
};

const ATTENTION_MAP: Record<SessionView["attention"], Attention> = {
  waiting: Attention.WAITING_ON_YOU,
  working: Attention.RUNNING,
  new: Attention.NEW,
  quiet: Attention.QUIET,
  archived: Attention.ARCHIVED,
};

const SCOPE_MAP: Record<"once" | "session" | "always", PermissionScope> = {
  once: PermissionScope.ONCE,
  session: PermissionScope.SESSION,
  always: PermissionScope.ALWAYS,
};

const WORKTREE_MAP: Record<NonNullable<SessionView["worktree"]>["state"], WorktreeState> = {
  active: WorktreeState.ACTIVE,
  ask: WorktreeState.ASK,
  kept: WorktreeState.KEPT,
  removed: WorktreeState.REMOVED,
};

const TODO_MAP: Record<"pending" | "in_progress" | "done", TodoStatus> = {
  pending: TodoStatus.PENDING,
  in_progress: TodoStatus.IN_PROGRESS,
  done: TodoStatus.DONE,
};

function toBigIntMs(value: number | undefined): bigint {
  if (!value || !Number.isFinite(value) || value <= 0) return 0n;
  return BigInt(Math.trunc(value));
}

function buildInteractionContent(ix: InteractionView): Interaction["content"] {
  switch (ix.kind) {
    case "permission": {
      const isShell = ix.tool === "shell";
      const toolName = isShell ? "Bash" : ix.tool;
      const summary = ix.summary.trim();
      const input = isShell && summary ? JSON.stringify({ command: summary }) : "";
      const options = ix.scopes.includes("once")
        ? [create(PermissionOptionSchema, { kind: "allow_once", destructive: Boolean(ix.destructive) })]
        : [];
      return {
        case: "permission",
        value: create(PermissionRequestSchema, {
          toolName,
          summary: ix.summary,
          input,
          destructive: Boolean(ix.destructive),
          scopes: ix.scopes.map((s) => SCOPE_MAP[s]),
          options,
        }),
      };
    }
    case "question":
      return {
        case: "question",
        value: create(QuestionsSchema, {
          questions: ix.questions.map((q) => create(QuestionSchema, { question: q.question, header: q.header ?? "" })),
        }),
      };
    case "plan":
      return {
        case: "plan",
        value: create(PlanReviewSchema, { planMarkdown: ix.markdown }),
      };
    case "dialog":
      return {
        case: "dialog",
        value: create(DialogSchema, { header: ix.title, question: ix.detail || ix.title }),
      };
    case "form":
      return {
        case: "form",
        value: create(FormRequestSchema, { title: ix.title, message: ix.message ?? "" }),
      };
  }
}

/**
 * Synthesizes a protocol Fleet from a View-only HubSnapshot (FakeTransport / fixtures).
 * Real HubTransport snapshots already carry `snapshot.homeFleet` and skip this path.
 */
export function fleetFromSnapshot(hub: HubSnapshot): { fleet: Fleet; sessionIdByKey: Map<string, string> } {
  const machines = new Map<string, Machine>();
  const machineIdByName = new Map<string, string>();
  for (const m of hub.machines) {
    machineIdByName.set(m.name, m.id);
    machines.set(
      m.id,
      create(MachineSchema, {
        machineId: m.id,
        name: m.name,
        online: m.online,
        daemonBuild: BigInt(Math.max(0, Math.trunc(m.build))),
        hubId: m.chained ? "chained" : "",
      }),
    );
  }

  const resolveMachineId = (machineId: string | undefined, machineName: string | undefined): string => {
    if (machineId) return machineId;
    if (machineName && machineIdByName.has(machineName)) return machineIdByName.get(machineName)!;
    const id = machineName || "unknown";
    if (!machines.has(id)) {
      machines.set(id, create(MachineSchema, { machineId: id, name: machineName || id, online: true }));
    }
    return id;
  };

  const boardByEnvKey = new Map(hub.boards.map((b) => [`${b.machineId}/${b.envId}`, b]));
  const envs = new Map<string, Env>();
  for (const e of hub.envs) {
    const machineId = resolveMachineId(e.machineId, e.machineName);
    const key = `${machineId}/${e.envId}`;
    const board = boardByEnvKey.get(key);
    envs.set(
      key,
      create(EnvSchema, {
        machineId,
        envId: e.envId,
        name: board?.name || e.name || "",
        hostKind: e.hostKind ?? "runtime",
        status: e.online ? EnvStatus.ONLINE : EnvStatus.OFFLINE,
        ...(board
          ? {
              board: create(BoardSchema, {
                columns: (board.columns.length ? board.columns : [{ id: "default", name: "看板", droppable: false, confirm: false }]).map((c) =>
                  create(BoardColumnSchema, { id: c.id, name: c.name, droppable: c.droppable, confirm: c.confirm }),
                ),
              }),
            }
          : {}),
      }),
    );
  }
  for (const board of hub.boards) {
    const machineId = resolveMachineId(board.machineId, undefined);
    const key = `${machineId}/${board.envId}`;
    if (envs.has(key)) continue;
    envs.set(
      key,
      create(EnvSchema, {
        machineId,
        envId: board.envId,
        name: board.name,
        hostKind: "plugin",
        status: EnvStatus.ONLINE,
        board: create(BoardSchema, {
          columns: (board.columns.length ? board.columns : [{ id: "default", name: "看板", droppable: false, confirm: false }]).map((c) =>
            create(BoardColumnSchema, { id: c.id, name: c.name, droppable: c.droppable, confirm: c.confirm }),
          ),
        }),
      }),
    );
  }

  const projects = new Map<string, Project>();
  for (const p of hub.projects) {
    const locs = p.locations.length
      ? p.locations.map((loc) =>
          create(ProjectLocationSchema, {
            machineId: resolveMachineId(loc.machineId, loc.machineName),
            envId: loc.envId || "native",
            dir: loc.dir,
          }),
        )
      : p.machines.map((machineName) =>
          create(ProjectLocationSchema, {
            machineId: resolveMachineId(undefined, machineName),
            envId: "native",
            dir: p.dirs[0] ?? "",
          }),
        );
    projects.set(
      p.id,
      create(ProjectSchema, {
        id: p.id,
        name: p.name,
        pinned: Boolean(p.pinned),
        createdAtMs: toBigIntMs(p.createdAt),
        locations: locs,
      }),
    );
  }

  const refBySessionId = new Map<string, SessionRef>();
  const sessionIdByKey = new Map<string, string>();
  for (const s of hub.sessions) {
    const slash1 = s.id.indexOf("/");
    const slash2 = slash1 > 0 ? s.id.indexOf("/", slash1 + 1) : -1;
    const idMachine = slash2 > slash1 ? s.id.slice(0, slash1) : undefined;
    const idEnv = slash2 > slash1 ? s.id.slice(slash1 + 1, slash2) : undefined;
    const machineId = resolveMachineId(s.machineId ?? idMachine, s.machine);
    const envId = s.envId || idEnv || "native";
    const ref = create(SessionRefSchema, { machineId, envId, sessionId: s.id });
    refBySessionId.set(s.id, ref);
    sessionIdByKey.set(sessionKey(ref), s.id);
  }

  const sessions = new Map<string, SessionSummary>();
  for (const s of hub.sessions) {
    const ref = refBySessionId.get(s.id)!;
    const key = sessionKey(ref);
    const parentRef = s.parentId ? refBySessionId.get(s.parentId) : undefined;
    const escFromRef = s.escalation?.fromId ? refBySessionId.get(s.escalation.fromId) : undefined;
    const machineOnline = machines.get(ref.machineId)?.online ?? true;
    const state = s.ended || !machineOnline
      ? SessionState.OFFLINE
      : s.attention === "waiting"
        ? SessionState.NEEDS_YOU
        : s.attention === "working"
          ? SessionState.WORKING
          : s.attention === "new"
            ? SessionState.UNREAD
            : SessionState.IDLE;
    sessions.set(
      key,
      create(SessionSummarySchema, {
        ref,
        title: s.title,
        cwd: s.cwd ?? "",
        workspaceName: s.project,
        projectId: s.projectId ?? "",
        role: ROLE_MAP[s.role],
        parent: parentRef,
        attention: ATTENTION_MAP[s.attention],
        state,
        hostStatus: s.paneUnverified
          ? HostStatus.PANE_UNVERIFIED
          : s.ended
            ? HostStatus.NOT_RUNNING
            : s.attention === "working"
              ? HostStatus.WORKING
              : HostStatus.IDLE,
        doneAtMs: s.ended ? toBigIntMs(s.updatedAt || hub.now) : 0n,
        updatedAtMs: toBigIntMs(s.updatedAt),
        turnStartedAtMs: toBigIntMs(s.turnStartedAt),
        activity: s.activity ?? "",
        brief: s.brief
          ? create(BriefSchema, {
              goal: s.brief.goal ?? "",
              now: s.brief.now ?? "",
              outcome: s.brief.outcome ?? "",
              ask: s.brief.ask ?? "",
            })
          : undefined,
        escalation: s.escalation
          ? create(EscalationSchema, {
              text: s.escalation.text,
              atMs: toBigIntMs(s.escalation.at),
              from: escFromRef,
              interactionId: s.escalation.card?.interactionId ?? "",
            })
          : undefined,
        trouble: s.trouble
          ? create(SessionTroubleSchema, {
              kind: s.trouble.kind === "interrupted" ? SessionTroubleKind.INTERRUPTED : SessionTroubleKind.STALLED,
              sinceMs: toBigIntMs(s.trouble.sinceMs),
              parentTold: Boolean(s.trouble.parentTold),
              step: s.trouble.step ?? "",
              batchId: s.trouble.batchId ?? "",
              batchSize: s.trouble.batchSize ?? 0,
            })
          : undefined,
        worktree: s.worktree
          ? create(SessionWorktreeSchema, {
              state: WORKTREE_MAP[s.worktree.state],
              branch: s.worktree.branch,
              base: s.worktree.base ?? "",
              dir: s.worktree.dir,
            })
          : undefined,
        team: s.workers
          ? create(TeamCountsSchema, {
              workers: s.workers.total,
              working: s.workers.working,
              waiting: s.workers.waiting,
              failed: s.workers.failed,
            })
          : undefined,
        todos: (s.todos ?? []).map((t) => create(TodoItemSchema, { text: t.text, status: TODO_MAP[t.status] })),
      }),
    );
  }

  const interactions = new Map<string, Interaction>();
  const addInteraction = (sessionId: string, ix: InteractionView, createdAtMs: number) => {
    if (ix.state !== "pending" || interactions.has(ix.id)) return;
    const ref = refBySessionId.get(sessionId);
    if (!ref) return;
    interactions.set(
      ix.id,
      create(InteractionSchema, {
        id: ix.id,
        session: ref,
        state: InteractionState.PENDING,
        via: InteractionVia.SCREEN,
        title: ix.kind === "dialog" || ix.kind === "form" ? ix.title : "",
        createdAtMs: toBigIntMs(createdAtMs),
        content: buildInteractionContent(ix),
      }),
    );
  };

  for (const [sessionId, detail] of Object.entries(hub.details)) {
    const owner = hub.sessions.find((s) => s.id === sessionId);
    const created = owner?.escalation?.at ?? owner?.updatedAt ?? hub.now;
    for (const turn of detail.turns) {
      for (const block of turn.blocks) {
        if (block.kind === "interaction") addInteraction(sessionId, block.interaction, created);
      }
    }
  }

  const fleet: Fleet = {
    rev: 1n,
    machines,
    envs,
    sessions,
    interactions,
    personas: new Map(),
    projects,
    tasks: new Map(),
  };
  return { fleet, sessionIdByKey };
}

function mapIds(model: HomeModel, idOf: (key: string) => string): HomeModel {
  const mapRow = (row: HomeModel["needYou"]["visible"][number]) => ({
    ...row,
    targetSessionId: idOf(row.targetSessionId),
    ...(row.interactionSessionId ? { interactionSessionId: idOf(row.interactionSessionId) } : {}),
    ...(row.worker ? { worker: { ...row.worker, id: idOf(row.worker.id) } } : {}),
  });
  return {
    needYou: {
      visible: model.needYou.visible.map(mapRow),
      overflow: model.needYou.overflow.map(mapRow),
    },
    fireKeeper: {
      ...model.fireKeeper,
      ...(model.fireKeeper.sessionId ? { sessionId: idOf(model.fireKeeper.sessionId) } : {}),
    },
    machines: model.machines.map((m) => ({
      ...m,
      projects: m.projects.map((p) => ({
        ...p,
        ...(p.keeperSessionId ? { keeperSessionId: idOf(p.keeperSessionId) } : {}),
      })),
      ...(m.soloSessionIds ? { soloSessionIds: m.soloSessionIds.map(idOf) } : {}),
    })),
    ...(model.localOverview
      ? {
          localOverview: {
            ...model.localOverview,
            groups: model.localOverview.groups.map((g) => ({
              ...g,
              sessions: g.sessions.map((s) => ({ ...s, id: idOf(s.id) })),
            })),
          },
        }
      : {}),
  };
}

/**
 * Computes the shared HomeModel for a HubSnapshot via `buildHomeModel`.
 * Uses `hub.homeFleet` directly on real HubTransport connections, and synthesizes
 * a Fleet from the snapshot in fixtures/tests.
 */
export function homeModelOf(
  hub: HubSnapshot,
  opts: { localMachineId?: string; pinnedOverrides?: ReadonlyMap<string, boolean> } = {},
): HomeModel {
  const pinnedOverrides = opts.pinnedOverrides ?? (hub.homeFleet
    ? new Map(hub.projects.map((p) => [p.id, Boolean(p.pinned)]))
    : undefined);
  const options = {
    now: hub.now,
    localMachineId: opts.localMachineId,
    ledger: hub.hub.caps.ledger,
    owner: hub.hub.role === "owner",
    worktrees: Boolean(hub.hub.caps.userLeaders),
    trouble: Boolean(hub.hub.caps.trouble),
    pinnedOverrides,
    canRespond: hub.hub.connected,
  };
  if (hub.homeFleet) {
    return buildHomeModel(hub.homeFleet, options);
  }
  const { fleet, sessionIdByKey } = fleetFromSnapshot(hub);
  const raw = buildHomeModel(fleet, options);
  return mapIds(raw, (key) => sessionIdByKey.get(key) ?? key);
}
