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
const MEDIA_SESSION = "claude:s-slog";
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
} : mode === "media-delayed" ? {
  ...SCENARIOS.media,
  snapshot() {
    const snapshot = SCENARIOS.media.snapshot();
    const detail = snapshot.details[MEDIA_SESSION];
    if (detail) {
      detail.turns = [
        {
          id: "turn-media-delayed",
          cause: "you",
          prompt: "检查带延迟图片和视频的布局稳定性。",
          attachments: [
            {
              id: "11111111111111111111111111111111",
              name: "layout-before.png",
              mime: "image/png",
              size: 42_000,
              width: 160,
              height: 100,
              url: "/v1/blobs/11111111111111111111111111111111?session=my-mac%2Fnative%2Fclaude%3As-slog",
            },
          ],
          startedAt: Date.now() - 120_000,
          endedAt: Date.now() - 60_000,
          state: "done",
          blocks: [
            {
              kind: "files",
              id: "b-meta-image",
              files: [
                {
                  id: "22222222222222222222222222222222",
                  name: "layout-after.png",
                  mime: "image/png",
                  size: 48_000,
                  width: 480,
                  height: 300,
                  url: "/v1/blobs/22222222222222222222222222222222?session=my-mac%2Fnative%2Fclaude%3As-slog",
                },
              ],
            },
            { kind: "text", id: "b-after-meta", text: "第一段结论：已知尺寸图片下方的正文。" },
            {
              kind: "files",
              id: "b-nometa-image",
              files: [
                {
                  id: "33333333333333333333333333333333",
                  name: "no-meta.png",
                  mime: "image/png",
                  size: 32_000,
                  url: "/v1/blobs/33333333333333333333333333333333?session=my-mac%2Fnative%2Fclaude%3As-slog",
                },
              ],
            },
            { kind: "text", id: "b-after-nometa", text: "第二段结论：无尺寸元数据图片下方的正文。" },
            {
              kind: "files",
              id: "b-broken-image",
              files: [
                {
                  id: "44444444444444444444444444444444",
                  name: "broken.png",
                  mime: "image/png",
                  size: 12_000,
                  width: 160,
                  height: 100,
                  url: "/v1/blobs/44444444444444444444444444444444?session=my-mac%2Fnative%2Fclaude%3As-slog",
                },
              ],
            },
            { kind: "text", id: "b-after-broken", text: "第三段结论：加载失败图片下方的正文。" },
            {
              kind: "files",
              id: "b-delayed-video",
              files: [
                {
                  id: "55555555555555555555555555555555",
                  name: "clip.webm",
                  mime: "video/webm",
                  size: 9_639,
                  width: 160,
                  height: 90,
                  url: "/v1/blobs/55555555555555555555555555555555?session=my-mac%2Fnative%2Fclaude%3As-slog",
                },
              ],
            },
            { kind: "text", id: "b-after-video", text: "第四段结论：视频下方的正文。" },
          ],
        },
      ];
    }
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
    : mode === "media-delayed"
      ? { page: "agents" as const, session: MEDIA_SESSION }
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
