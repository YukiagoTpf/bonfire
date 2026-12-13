// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { TransportProvider } from "@/model/hub";
import { SessionView } from "@/screens/session/SessionView";
import { TerminalOverlay } from "@/screens/terminal/TerminalOverlay";
import { LiveRegionProvider } from "@/ui/LiveRegion";
import { preloadMarkdown } from "@/ui/LazyMarkdown";
import { TooltipProvider } from "@/ui/Tooltip";

import { FakeTransport } from "./FakeTransport";
import { SCENARIOS, type Scenario } from "./fixtures/scenarios";

const IDLE = "claude:l-coupon";
const BUSY = "codex:w-login-1";
const QUESTION = "grok:l-ci";
const PERMISSION = "ix-codex-bench";
const OPTION = "GitHub Actions cache";
const ONCE = "允许这一次";
const STOP = "中断这一轮";
const AFTER_TURN = "等这轮结束再发";
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const question = () => screen.queryByRole("radiogroup", { name: "依赖缓存放哪？" });
const receipt = (text: string | RegExp) => waitFor(() => {
  const matches = screen.getAllByRole("article").flatMap((turn) => within(turn).queryAllByText(text));
  expect(matches).toHaveLength(1);
});

let transport: FakeTransport | undefined;

beforeEach(async () => {
  await preloadMarkdown();
  const observer = class { observe() {} unobserve() {} disconnect() {} };
  vi.stubGlobal("ResizeObserver", observer);
  vi.stubGlobal("IntersectionObserver", observer);
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  HTMLElement.prototype.scrollTo ??= () => {};
  HTMLElement.prototype.scrollIntoView ??= () => {};
  Element.prototype.getAnimations ??= () => [];
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null);
});

afterEach(() => {
  cleanup();
  transport?.dispose();
  transport = undefined;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function mount(fake: FakeTransport, sessionId: string) {
  return render(
    <TooltipProvider>
      <LiveRegionProvider>
        <TransportProvider transport={fake}>
          <TerminalOverlay>
            <SessionView sessionId={sessionId} />
          </TerminalOverlay>
        </TransportProvider>
      </LiveRegionProvider>
    </TooltipProvider>,
  );
}

function open(sessionId: string, scenario: Scenario = SCENARIOS.default) {
  const fake = new FakeTransport(scenario);
  transport = fake;
  const send = vi.spyOn(fake, "send");
  const interrupt = vi.spyOn(fake, "interrupt");
  const resolveElsewhere = fake.respond.bind(fake);
  const respond = vi.spyOn(fake, "respond");
  const view = mount(fake, sessionId);
  const user = userEvent.setup({ delay: null });
  return { fake, send, interrupt, respond, resolveElsewhere, view, user };
}

it("sends the complete multiline draft once, on Enter after Shift+Enter", async () => {
  const { fake, send, user } = open(IDLE);
  const composer = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "发消息" });
  await user.type(composer, "First line{Shift>}{Enter}{/Shift}Second line");
  expect(composer.value).toBe("First line\nSecond line");
  expect(send).not.toHaveBeenCalled();
  await user.keyboard("{Enter}");
  expect(send.mock.calls.map((args) => args.slice(0, 4))).toEqual([
    [IDLE, "First line\nSecond line", undefined, expect.stringMatching(/\S/u)],
  ]);
  await waitFor(() => expect(fake.getSnapshot().details[IDLE]?.turns.at(-1)).toMatchObject({
    clientMsgId: send.mock.calls[0]?.[3], prompt: "First line\nSecond line",
  }));
  expect(composer.value).toBe("");
});

it("commits IME text without sending, then sends it on the next physical Enter", async () => {
  const { send, user } = open(IDLE);
  const composer = screen.getByRole("textbox", { name: "发消息" });
  await user.click(composer);
  vi.spyOn(performance, "now").mockReturnValue(20);
  fireEvent.compositionStart(composer);
  fireEvent.input(composer, { target: { value: "检查登录" }, isComposing: true });
  const commit = new KeyboardEvent("keydown", { key: "Enter", code: "Enter", keyCode: 229, isComposing: true, bubbles: true });
  Object.defineProperty(commit, "timeStamp", { value: 10 });
  fireEvent(composer, commit);
  fireEvent.compositionEnd(composer, { data: "检查登录" });
  expect(send).not.toHaveBeenCalled();
  const release = new KeyboardEvent("keyup", { key: "Enter", code: "Enter", bubbles: true });
  Object.defineProperty(release, "timeStamp", { value: 11 });
  fireEvent(composer, release);
  await user.keyboard("{Enter}");
  expect(send.mock.calls.map((args) => args.slice(0, 4))).toEqual([
    [IDLE, "检查登录", undefined, expect.stringMatching(/\S/u)],
  ]);
});

it("queues by default while working and steers with Alt+Enter", async () => {
  const { send, user } = open(BUSY, SCENARIOS.busy);
  const composer = screen.getByRole("textbox", { name: AFTER_TURN });
  expect(button(/^换忙时发话/u)).toBeTruthy();
  await user.type(composer, "Queue this{Enter}");
  expect((await screen.findByRole("region", { name: "等这轮结束" })).textContent).toContain("Queue this");
  await user.type(composer, "Steer now{Alt>}{Enter}{/Alt}");
  expect(send.mock.calls.map((args) => args.slice(0, 4))).toEqual([
    [BUSY, "Queue this", "after_turn", expect.stringMatching(/\S/u)],
    [BUSY, "Steer now", "steer", expect.stringMatching(/\S/u)],
  ]);
  expect(send.mock.calls[0]?.[3]).not.toBe(send.mock.calls[1]?.[3]);
  await receipt("Steer now");
  expect(screen.getByRole("region", { name: "等这轮结束" }).textContent).not.toContain("Steer now");
});

it("interrupts the working turn and returns to the idle composer", async () => {
  const { interrupt, user } = open(BUSY, SCENARIOS.busy);
  await user.click(button(STOP));
  expect(interrupt).toHaveBeenCalledExactlyOnceWith(BUSY);
  await receipt(/^已中断/u);
  expect(screen.queryByRole("button", { name: STOP })).toBeNull();
  expect(screen.getByRole("textbox", { name: "发消息" })).toBeTruthy();
});

it("omits unsupported interrupt, steer and terminal actions while preserving queued send", async () => {
  const { send, interrupt, user } = open(BUSY, {
    ...SCENARIOS.busy,
    snapshot() {
      const snapshot = SCENARIOS.busy.snapshot();
      const session = snapshot.sessions.find((s) => s.id === BUSY)!;
      session.caps = { ...session.caps, interrupt: false, steer: false, queueSendNow: false };
      return snapshot;
    },
  });
  expect(screen.queryByRole("button", { name: STOP })).toBeNull();
  expect(screen.queryByRole("button", { name: /^换忙时发话/u })).toBeNull();
  expect(screen.queryByRole("button", { name: "打开终端" })).toBeNull();
  const composer = screen.getByRole("textbox", { name: AFTER_TURN });
  await user.type(composer, "Queue only{Alt>}{Enter}{/Alt}{Escape}");
  expect(send).not.toHaveBeenCalled();
  expect(interrupt).not.toHaveBeenCalled();
  await user.keyboard("{Enter}");
  expect(send.mock.calls[0]?.slice(0, 3)).toEqual([BUSY, "Queue only", "after_turn"]);
  expect((await screen.findByRole("region", { name: "等这轮结束" })).textContent).toContain("Queue only");
});

it("offers the terminal action when the transport supports it", async () => {
  const { fake, user } = open(IDLE, { ...SCENARIOS.default, fake: { terminalSessionIds: [IDLE] } });
  const focus = vi.spyOn(fake, "returnToComputer");
  expect(button("打开终端")).toBeTruthy();
  act(() => button(/的更多操作$/u).focus());
  await user.keyboard("{ArrowDown}");
  await user.click(await screen.findByRole("menuitem", { name: "回到电脑" }));
  expect(focus).toHaveBeenCalledExactlyOnceWith(IDLE);
  expect(await screen.findByText(/电脑上已切到这个会话/u)).toBeTruthy();
});

it("answers the selected option and replaces the question with a receipt", async () => {
  const { respond, send, user } = open(QUESTION);
  expect(screen.queryByRole("button", { name: STOP })).toBeNull();
  await user.click(screen.getByRole("radio", { name: /^GitHub Actions cache/u }));
  expect(respond).toHaveBeenCalledExactlyOnceWith(QUESTION, "ix-grok-cache", {
    kind: "answer", text: OPTION, answers: [{ picked: [OPTION], own: "" }],
  });
  await receipt(`已回答：${OPTION}`);
  expect(screen.queryByRole("radiogroup", { name: "依赖缓存放哪？" })).toBeNull();
  expect(send).not.toHaveBeenCalled();
});

it("reads a remotely answered question on screen and after reopening without resubmitting", async () => {
  const { fake, resolveElsewhere, respond, send, view } = open(QUESTION);
  expect(question()).toBeTruthy();
  await act(() => resolveElsewhere(QUESTION, "ix-grok-cache", { kind: "answer", text: OPTION }));
  expect(question()).toBeNull();
  await receipt(`已回答：${OPTION}`);
  view.unmount();
  mount(fake, QUESTION);
  expect(question()).toBeNull();
  await receipt(`已回答：${OPTION}`);
  expect(respond).not.toHaveBeenCalled();
  expect(send).not.toHaveBeenCalled();
});

it("offers advertised wider scopes, then allows once and shows its receipt", async () => {
  const { respond, user } = open(BUSY);
  act(() => button(/^换范围/u).focus());
  await user.keyboard("{ArrowDown}");
  expect(await screen.findByRole("menuitemradio", { name: /^这个会话里都允许/u })).toBeTruthy();
  expect(screen.getByRole("menuitemradio", { name: /^以后都允许/u })).toBeTruthy();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  await user.click(button(ONCE));
  expect(respond).toHaveBeenCalledExactlyOnceWith(BUSY, PERMISSION, { kind: "permission", allow: true, scope: "once" });
  await receipt("已允许这一次：npm run bench:login");
  expect(screen.queryByRole("button", { name: ONCE })).toBeNull();
});

it("omits unadvertised scopes and sends a denial with a visible receipt", async () => {
  const { respond, user } = open(BUSY, {
    ...SCENARIOS.default,
    snapshot() {
      const snapshot = SCENARIOS.default.snapshot();
      for (const block of snapshot.details[BUSY]!.turns.at(-1)!.blocks) {
        if (block.kind === "interaction" && block.interaction.kind === "permission") block.interaction.scopes = ["once"];
      }
      return snapshot;
    },
  });
  expect(button(ONCE)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^换范围/u })).toBeNull();
  act(() => button("拒绝").focus());
  await user.keyboard("{ArrowDown}");
  await user.click(await screen.findByRole("menuitem", { name: "拒绝" }));
  expect(respond).toHaveBeenCalledExactlyOnceWith(BUSY, PERMISSION, { kind: "permission", allow: false });
  await receipt("已拒绝：npm run bench:login");
  expect(screen.queryByRole("button", { name: ONCE })).toBeNull();
});

it("requires a separate confirmation for a destructive permission", async () => {
  const sessionId = "codex:w-index";
  const { respond, user } = open(sessionId);
  expect(screen.queryByRole("button", { name: /^换范围/u })).toBeNull();
  expect(screen.queryByRole("button", { name: ONCE })).toBeNull();
  await user.click(button("核对并允许…"));
  expect(respond).not.toHaveBeenCalled();
  await user.click(button("取消"));
  expect(screen.queryByRole("button", { name: "确认允许这一次" })).toBeNull();
  expect(respond).not.toHaveBeenCalled();
  await user.click(button("核对并允许…"));
  await user.click(button("确认允许这一次"));
  expect(respond).toHaveBeenCalledExactlyOnceWith(sessionId, "ix-index-staging", { kind: "permission", allow: true, scope: "once" });
  await receipt(/^已允许这一次：psql/u);
});

it("hands a non-runtime permission card back to the computer without continuing the turn", async () => {
  const { respond, user } = open(BUSY);
  await user.click(button("交给电脑处理"));
  expect(respond).toHaveBeenCalledExactlyOnceWith(BUSY, PERMISSION, { kind: "handBack" });
  await waitFor(() => expect(screen.queryByRole("button", { name: ONCE })).toBeNull());
  expect(screen.queryByRole("button", { name: "交给电脑处理" })).toBeNull();
  expect(screen.queryByText("好，接着做。")).toBeNull();
});
