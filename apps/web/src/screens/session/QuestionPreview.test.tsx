// @vitest-environment jsdom
import { create } from "@bufbuild/protobuf";
import { act, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { QUESTION_PREVIEW_SCENARIO, QUESTION_PREVIEW_SESSION_ID } from "@/dev/fixtures/questionPreview";
import { answerData } from "@/model/cards";
import { TransportProvider } from "@/model/hub";
import { InteractionUnconfirmedError, type Resolution } from "@/model/transport";
import type { InteractionView } from "@/model/types";
import { resolutionOf } from "@/net/resolution";
import { InteractionSchema, InteractionState } from "@/protocol/bonfire/v1/types_pb";
import { LiveRegionProvider } from "@/ui/LiveRegion";

import { PinnedAsk } from "../main/layoutI/PinnedAsk";
import { InteractionCard } from "./InteractionCard";

const PREVIEW_INTERACTION: Extract<InteractionView, { kind: "question" }> = {
  kind: "question",
  id: "ix-preview",
  state: "pending",
  questions: [
    {
      header: "其他会话位置",
      question: "你想要哪种排法？",
      multiSelect: false,
      options: [
        {
          label: "留在电脑下 (Recommended)",
          description: "每台电脑底下一行",
          preview: "∨ 本机 · my-mac      8 个项目\n    bonfire\n    ○ 其他会话            3  ›\nline 4\nline 5\nline 6",
        },
        {
          label: "其他会话提到顶层",
          description: "其他会话和电脑平级",
          preview: "∨ 其他会话              3\n    整理周报   my-mac",
        },
        {
          label: "暂不调整",
          description: "保持原状",
        },
      ],
    },
  ],
};

const MULTI_PREVIEW_INTERACTION: Extract<InteractionView, { kind: "question" }> = {
  kind: "question",
  id: "ix-multi-preview",
  state: "pending",
  questions: [
    {
      header: "侧栏元素",
      question: "希望保留哪些线索？",
      multiSelect: true,
      options: [
        {
          label: "树引导线",
          preview: "bonfire\n  │ 正在跑单测",
        },
        {
          label: "其他会话角标",
          preview: "○ 其他会话  3 ›",
        },
        {
          label: "保持精简",
        },
      ],
    },
  ],
};

let host: HTMLDivElement | undefined;
let root: Root | undefined;

function mount(node: ReactElement) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => {
    root!.render(<LiveRegionProvider>{node}</LiveRegionProvider>);
  });
  return host;
}

function setInputValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

afterEach(() => {
  act(() => {
    root?.unmount();
  });
  host?.remove();
  root = undefined;
  host = undefined;
  vi.unstubAllGlobals();
});

describe("QuestionCard with option previews", () => {
  it("renders container-queried wide/narrow preview panes without inline truncation, switches preview on hover/focus/pick, and shows muted text when an option lacks a preview", () => {
    const el = mount(<InteractionCard interaction={PREVIEW_INTERACTION} onRespond={async () => {}} />);

    // Container query shell and split panes.
    expect(el.querySelector(".\\@container\\/choice")).toBeTruthy();
    const wide = el.querySelector<HTMLElement>('[data-preview-pane="wide"]');
    const narrow = el.querySelector<HTMLElement>('[data-preview-pane="narrow"]');
    expect(wide).toBeTruthy();
    expect(narrow).toBeTruthy();
    expect(wide?.className).toContain("hidden");
    expect(wide?.className).toContain("@xl/choice:flex");
    expect(narrow?.className).toContain("@xl/choice:hidden");

    // No inline previews between options and no 4-line CodeBlock truncation.
    expect(el.textContent).not.toContain("显示全部");
    expect(el.querySelectorAll('[data-preview-pane="wide"] pre')).toHaveLength(1);
    expect(wide?.textContent).toContain("line 6");
    expect(wide?.querySelector("[data-preview-caption]")?.textContent).toBe("留在电脑下");

    // Option label stays single-line truncated so 「推荐」 and check mark never wrap to an orphan line.
    const firstRadio = el.querySelector<HTMLButtonElement>('[role="radio"]');
    expect(firstRadio?.querySelector(".truncate")?.textContent).toBe("留在电脑下");
    expect(firstRadio?.innerHTML).not.toContain("flex-wrap");

    // Narrow preview starts collapsed behind 「看预览」 and expands on click.
    const narrowTrigger = narrow?.querySelector<HTMLButtonElement>("button");
    expect(narrowTrigger?.textContent).toContain("看预览");
    expect(narrowTrigger?.getAttribute("aria-expanded")).toBe("false");
    act(() => {
      narrowTrigger?.click();
    });
    expect(narrowTrigger?.getAttribute("aria-expanded")).toBe("true");
    expect(narrow?.querySelector("pre")?.textContent).toContain("∨ 本机 · my-mac");

    const radios = [...el.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    expect(radios).toHaveLength(3);

    // Keyboard focus updates wide preview; pointer hover takes precedence over focus and picked.
    act(() => {
      radios[1]?.focus();
    });
    expect(wide?.querySelector("[data-preview-caption]")?.textContent).toBe("其他会话提到顶层");
    expect(wide?.textContent).toContain("整理周报");

    // Hovering option without preview shows muted 「这个选项没有预览」.
    act(() => {
      radios[2]?.dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
    });
    expect(wide?.querySelector("[data-preview-caption]")?.textContent).toBe("暂不调整");
    expect(wide?.textContent).toContain("这个选项没有预览");

    // Leaving hover falls back to focused option.
    act(() => {
      radios[2]?.dispatchEvent(new MouseEvent("mouseout", { bubbles: true }));
    });
    expect(wide?.querySelector("[data-preview-caption]")?.textContent).toBe("其他会话提到顶层");
  });

  it("picks without answering on click or number key, rejects note-only submission, and sends picked label + note text on explicit button click", async () => {
    const onRespond = vi.fn<(r: Resolution) => Promise<void>>().mockResolvedValue(undefined);
    const el = mount(<InteractionCard interaction={PREVIEW_INTERACTION} onRespond={onRespond} />);

    // Replaces 「自己写…」 with optional note input 「加备注…」 and explicit light submit button 「就选这个」.
    expect(el.textContent).not.toContain("自己写…");
    const noteInput = el.querySelector<HTMLInputElement>('input[placeholder="加备注…"]');
    expect(noteInput).toBeTruthy();
    const submitBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "就选这个");
    expect(submitBtn).toBeTruthy();
    expect(submitBtn?.disabled).toBe(true);

    // Words alone are not an answer for preview questions.
    act(() => {
      setInputValue(noteInput!, "只写备注不选选项");
    });
    expect(submitBtn?.disabled).toBe(true);
    act(() => {
      noteInput?.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    });
    expect(onRespond).not.toHaveBeenCalled();

    // Clicking an option only picks; does not answer yet.
    const radios = [...el.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    act(() => {
      radios[1]?.click();
    });
    expect(onRespond).not.toHaveBeenCalled();
    expect(radios[1]?.getAttribute("aria-checked")).toBe("true");
    expect(submitBtn?.disabled).toBe(false);

    // Number key 1 switches pick without answering, preserving the typed note.
    act(() => {
      radios[1]?.dispatchEvent(new KeyboardEvent("keydown", { key: "1", bubbles: true }));
    });
    expect(onRespond).not.toHaveBeenCalled();
    expect(radios[0]?.getAttribute("aria-checked")).toBe("true");
    expect(noteInput?.value).toBe("只写备注不选选项");

    // Explicit button click sends picked label + note text.
    await act(async () => {
      submitBtn?.click();
      await Promise.resolve();
    });
    expect(onRespond).toHaveBeenCalledTimes(1);
    const resolution = onRespond.mock.calls[0]![0];
    expect(resolution).toEqual({
      kind: "answer",
      text: "留在电脑下、只写备注不选选项",
      answers: [{ picked: ["留在电脑下"], own: "只写备注不选选项" }],
    });

    // Verify protocol mapping sends original option label in `selected` and note in `text`.
    const protoIx = create(InteractionSchema, {
      id: "ix-preview",
      state: InteractionState.PENDING,
      content: {
        case: "question",
        value: {
          questions: [
            {
              id: "q1",
              question: "你想要哪种排法？",
              options: PREVIEW_INTERACTION.questions[0]!.options.map((o) => ({ label: o.label, preview: o.preview ?? "" })),
            },
          ],
        },
      },
    });
    const mapped = resolutionOf(protoIx, resolution);
    expect(mapped.decision.case).toBe("answers");
    if (mapped.decision.case === "answers") {
      expect(mapped.decision.value.answers[0]).toMatchObject({
        selected: ["留在电脑下 (Recommended)"],
        text: "只写备注不选选项",
      });
    }
  });

  it("shows NOT_CONFIRMED failure inside the card at the top with 看终端, keeps the pick, and does not auto-resend", async () => {
    const onOpenTerminal = vi.fn();
    const onRespond = vi
      .fn<(r: Resolution) => Promise<void>>()
      .mockRejectedValueOnce(new InteractionUnconfirmedError("没答上，去终端看看"))
      .mockResolvedValueOnce(undefined);

    const el = mount(
      <InteractionCard interaction={PREVIEW_INTERACTION} onOpenTerminal={onOpenTerminal} onRespond={onRespond} />,
    );

    const radios = [...el.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    const submitBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "就选这个")!;
    act(() => {
      radios[0]?.click();
    });
    await act(async () => {
      submitBtn.click();
      await Promise.resolve();
    });

    // Rendered inside the card at the top, NOT below the card.
    const card = el.querySelector("[data-card]")!;
    const topError = card.querySelector("[data-card-top-error]");
    expect(topError).toBeTruthy();
    expect(topError?.textContent).toContain("没答上，去终端看看");
    // Top error appears before the question heading.
    const heading = card.querySelector("h3")!;
    expect(topError!.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // Only one error notice (none duplicated below the card).
    expect(el.querySelectorAll('[role="alert"]')).toHaveLength(1);

    // 「看终端」 calls onOpenTerminal.
    const terminalBtn = [...topError!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "看终端");
    expect(terminalBtn).toBeTruthy();
    act(() => {
      terminalBtn?.click();
    });
    expect(onOpenTerminal).toHaveBeenCalledTimes(1);

    // Pick stays picked, nothing resent automatically, and card remains answerable.
    expect(onRespond).toHaveBeenCalledTimes(1);
    expect(radios[0]?.getAttribute("aria-checked")).toBe("true");
    expect(submitBtn.disabled).toBe(false);

    await act(async () => {
      submitBtn.click();
      await Promise.resolve();
    });
    expect(onRespond).toHaveBeenCalledTimes(2);
    expect(card.querySelector("[data-card-top-error]")).toBeNull();
  });

  it("keeps other errors in the bottom Notice below the card", async () => {
    const onRespond = vi.fn<(r: Resolution) => Promise<void>>().mockRejectedValueOnce(new Error("连不上 Firelink，再点一次"));
    const el = mount(<InteractionCard interaction={PREVIEW_INTERACTION} onOpenTerminal={() => {}} onRespond={onRespond} />);

    const radios = [...el.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    const submitBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "就选这个")!;
    act(() => {
      radios[0]?.click();
    });
    await act(async () => {
      submitBtn.click();
      await Promise.resolve();
    });

    const card = el.querySelector("[data-card]")!;
    expect(card.querySelector("[data-card-top-error]")).toBeNull();
    const bottomAlert = el.querySelector('[role="alert"]');
    expect(bottomAlert?.textContent).toContain("没回答成：连不上 Firelink，再点一次");
    expect(card.contains(bottomAlert)).toBe(false);
  });

  it("supports multiSelect with previews (checkboxes, last toggled preview, empty preview, no crash)", async () => {
    const onRespond = vi.fn<(r: Resolution) => Promise<void>>().mockResolvedValue(undefined);
    const el = mount(<InteractionCard interaction={MULTI_PREVIEW_INTERACTION} onRespond={onRespond} />);

    const boxes = [...el.querySelectorAll<HTMLButtonElement>('[role="checkbox"]')];
    expect(boxes).toHaveLength(3);
    const wide = el.querySelector<HTMLElement>('[data-preview-pane="wide"]')!;
    const narrow = el.querySelector<HTMLElement>('[data-preview-pane="narrow"]')!;

    act(() => {
      boxes[1]?.click();
    });
    expect(boxes[1]?.getAttribute("aria-checked")).toBe("true");
    expect(wide.querySelector("[data-preview-caption]")?.textContent).toBe("其他会话角标");
    expect(narrow.textContent).toContain("其他会话角标");

    // Toggle option without preview.
    act(() => {
      boxes[2]?.click();
    });
    expect(boxes[2]?.getAttribute("aria-checked")).toBe("true");
    expect(wide.textContent).toContain("这个选项没有预览");

    const submitBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "提交回答")!;
    await act(async () => {
      submitBtn.click();
      await Promise.resolve();
    });
    expect(onRespond).toHaveBeenCalledWith({
      kind: "answer",
      text: "其他会话角标、保持精简",
      answers: [{ picked: ["其他会话角标", "保持精简"], own: "" }],
    });
  });

  it("opens the session from row answerData when a single-choice question has previews and wires onOpenTerminal in PinnedAsk", async () => {
    const snap = QUESTION_PREVIEW_SCENARIO.snapshot();
    const session = snap.sessions.find((s) => s.id === QUESTION_PREVIEW_SESSION_ID)!;
    expect(answerData(snap, session)).toEqual({ kind: "open", label: "回答" });

    const onOpenTerminal = vi.fn();
    const transport = new FakeTransport({
      ...QUESTION_PREVIEW_SCENARIO,
      fake: { ...QUESTION_PREVIEW_SCENARIO.fake, respondOutcome: "not_confirmed" },
    });
    const el = mount(
      <TransportProvider transport={transport}>
        <PinnedAsk session={session} onOpenWorker={() => {}} onOpenTerminal={onOpenTerminal} />
      </TransportProvider>,
    );

    const radios = [...el.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    const submitBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "就选这个")!;
    act(() => {
      radios[0]?.click();
    });
    vi.useFakeTimers();
    try {
      await act(async () => {
        submitBtn.click();
        await vi.advanceTimersByTimeAsync(600);
      });
    } finally {
      vi.useRealTimers();
    }

    const topError = el.querySelector("[data-card-top-error]");
    expect(topError?.textContent).toContain("没答上，去终端看看");
    const terminalBtn = [...topError!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "看终端");
    expect(terminalBtn).toBeTruthy();
    act(() => {
      terminalBtn?.click();
    });
    expect(onOpenTerminal).toHaveBeenCalledTimes(1);
    transport.dispose();
  });
});
