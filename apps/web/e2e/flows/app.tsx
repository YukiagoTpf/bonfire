import { createRoot } from "react-dom/client";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { START_SCENARIO } from "@/dev/fixtures/start";
import { TransportProvider } from "@/model/hub";
import { LocalMachine } from "@/model/localMachine";
import type { StartSessionInput } from "@/model/transport";
import { MainScreen } from "@/screens/main/MainScreen";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { ToastProvider } from "@/ui/Toast";
import { TooltipProvider } from "@/ui/Tooltip";
import "@/styles/index.css";

const SESSION = "codex:w-login-1";

declare global {
  interface Window {
    flow: {
      starts: StartSessionInput[];
      receiveQuestion: () => void;
      receivePermission: () => void;
      turnState: () => string | undefined;
    };
  }
}

class FlowTransport extends FakeTransport {
  readonly starts: StartSessionInput[] = [];

  override startSession(input: StartSessionInput) {
    this.starts.push(structuredClone(input));
    return super.startSession(input);
  }
}

const PHONE_LEADER = "claude:l-login";
const mode = new URLSearchParams(location.search).get("scenario");
const transport = new FlowTransport(mode === "conversation" ? {
  ...SCENARIOS.busy,
  snapshot() {
    const snapshot = SCENARIOS.busy.snapshot();
    // Start with the same writable conversation at every viewport.
    const session = snapshot.sessions.find((entry) => entry.id === SESSION)!;
    session.role = "solo";
    delete session.parentId;
    return snapshot;
  },
} : mode === "phone-session" ? {
  ...SCENARIOS["headless-offer"],
  fake: { terminalSessionIds: [PHONE_LEADER] },
} : mode === "idle-board" ? {
  ...SCENARIOS["android-parity"],
  snapshot() {
    const snapshot = SCENARIOS["android-parity"].snapshot();
    const boardEnvs = new Set(snapshot.boards.map((b) => b.id));
    snapshot.sessions = snapshot.sessions.map((s) => {
      const parts = s.id.split("/");
      const envKey = parts.length >= 3 ? `${parts[0]}/${parts[1]}` : "";
      return boardEnvs.has(envKey) ? { ...s, attention: "quiet" } : s;
    });
    snapshot.boards = snapshot.boards.map((b) => ({
      ...b,
      waiting: 0,
      lanes: b.lanes.map((lane) => ({
        ...lane,
        waiting: 0,
        cards: lane.cards.map((c) => ({ ...c, attention: "quiet" })),
      })),
    }));
    return snapshot;
  },
} : {
  ...START_SCENARIO,
  snapshot() {
    const snapshot = START_SCENARIO.snapshot();
    if (mode === "without-worktrees") {
      const remote = snapshot.envs.find((env) => env.machineId === "m-2" && env.envId === "runtime")!;
      remote.caps = remote.caps.filter((cap) => cap !== "worktrees");
    }
    return snapshot;
  },
});

window.flow = {
  starts: transport.starts,
  receiveQuestion: () => transport.receiveInteraction(SESSION, {
    kind: "question",
    id: "ix-flow-question",
    state: "pending",
    questions: [{
      header: "下一步",
      question: "接下来先看哪里？",
      multiSelect: false,
      options: [{ label: "先看日志" }, { label: "先看测试" }],
    }],
  }),
  receivePermission: () => transport.receiveInteraction(SESSION, {
    kind: "permission",
    id: "ix-flow-perm",
    tool: "shell",
    summary: "npm run lint",
    scopes: ["once", "session"],
    state: "pending",
  }),
  turnState: () => transport.getSnapshot().details[SESSION]?.turns.at(-1)?.state,
};

const initialPlace =
  mode === "conversation"
    ? { page: "agents" as const, session: SESSION }
    : mode === "phone-session"
      ? { page: "agents" as const, session: PHONE_LEADER }
      : undefined;

createRoot(document.getElementById("root")!).render(
  <TooltipProvider>
    <LiveRegionProvider>
      <ToastProvider>
        <LocalMachine value={{ spaceId: "flow", machineId: "m-1" }}>
          <TransportProvider transport={transport}>
            <MainScreen initial={initialPlace} />
          </TransportProvider>
        </LocalMachine>
      </ToastProvider>
    </LiveRegionProvider>
  </TooltipProvider>,
);
