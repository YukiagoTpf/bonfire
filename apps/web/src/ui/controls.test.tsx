import { Menu as BaseMenu } from "@base-ui/react/menu";
import { Tooltip as BaseTooltip } from "@base-ui/react/tooltip";
import { isValidElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { BackButton } from "./BackButton";
import { Button } from "./Button";
import { ChoiceList } from "./ChoiceList";
import { CodeBlock } from "./CodeBlock";
import { CountBadge } from "./CountBadge";
import { IconButton } from "./IconButton";
import { AddIcon, MoreIcon, RenameIcon, SendIcon } from "./icons";
import { Input } from "./Input";
import { LineInput } from "./LineInput";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "./Menu";
import { OrbitSpinner } from "./OrbitSpinner";
import { Pill, PillSummary } from "./Pill";
import { Skeleton, SkeletonRow, SkeletonText } from "./Skeleton";
import { Spinner } from "./Spinner";
import { StateCounts } from "./StateCounts";
import { StateLabel, StatusDot } from "./StatusDot";
import { Tabs } from "./Tabs";
import { Textarea } from "./Textarea";
import { TooltipProvider } from "./Tooltip";

describe("Button", () => {
  it("supports sm, md (default), and lg token sizes without pointer-coarse size overrides", () => {
    const sm = renderToStaticMarkup(<Button size="sm">提交回答</Button>);
    const md = renderToStaticMarkup(<Button>允许</Button>);
    const lg = renderToStaticMarkup(<Button size="lg">登录</Button>);

    expect(sm).toContain("h-ctl-sm");
    expect(sm).toContain("px-3");
    expect(sm).toContain("text-sm");
    expect(sm).toContain("[&amp;_svg]:size-3.5");
    expect(sm).toContain("pointer-coarse:after:-inset-y-1");
    expect(sm).not.toContain("pointer-coarse:h-");

    expect(md).toContain("h-ctl-md");
    expect(md).toContain("px-3");
    expect(md).toContain("text-sm");
    expect(md).toContain("[&amp;_svg]:size-4");
    expect(md).not.toContain("pointer-coarse:h-");

    expect(lg).toContain("h-ctl-lg");
    expect(lg).toContain("px-4");
    expect(lg).toContain("text-base");
    expect(lg).toContain("[&amp;_svg]:size-4");
  });

  it("renders all variants with press motion, token hover/active states, and disabled/busy/done semantics", () => {
    const primary = renderToStaticMarkup(<Button variant="primary">发送</Button>);
    expect(primary).toContain("bg-ink");
    expect(primary).toContain("hover:bg-ink-hover");
    expect(primary).toContain("active:bg-ink-pressed");
    expect(primary).toContain("press");

    const secondary = renderToStaticMarkup(<Button variant="secondary">允许</Button>);
    expect(secondary).toContain("bg-control");
    expect(secondary).toContain("hover:bg-control-hover");
    expect(secondary).toContain("active:bg-control-pressed");
    expect(secondary).not.toContain("border-border");

    const ghost = renderToStaticMarkup(<Button variant="ghost">打回</Button>);
    expect(ghost).toContain("hover:bg-hover");
    expect(ghost).toContain("active:bg-selected");

    const danger = renderToStaticMarkup(<Button variant="danger">结束</Button>);
    expect(danger).toContain("bg-danger-solid");
    expect(danger).toContain("text-on-danger-solid");
    expect(danger).toContain("hover:bg-danger-solid-hover");

    const outline = renderToStaticMarkup(<Button variant="outline">更多操作</Button>);
    expect(outline).toContain("bevel-control");
    expect(outline).toContain("border-border-input");

    const busy = renderToStaticMarkup(<Button busy>压缩上下文</Button>);
    expect(busy).toContain('aria-busy="true"');
    expect(busy).toContain('aria-disabled="true"');
    expect(busy).toContain("data-essential-motion");
    expect(busy).toContain("motion-btn-slot");
    expect(busy).toContain("压缩上下文");

    const done = renderToStaticMarkup(<Button done="已允许">允许这一次</Button>);
    expect(done).toContain('aria-disabled="true"');
    expect(done).toContain('data-slot-state="done"');
    expect(done).toContain("已允许");
    expect(done).toContain("允许这一次");
  });
});

describe("IconButton & TooltipProvider", () => {
  it("uses ctl sizes, press-icon shrink, square/round radii, and coarse hit expansion on sm", () => {
    const sm = renderToStaticMarkup(<IconButton icon={MoreIcon} label="更多操作" size="sm" noTooltip />);
    const mdRound = renderToStaticMarkup(<IconButton icon={SendIcon} label="发送消息" variant="primary" shape="round" noTooltip />);

    expect(sm).toContain("size-ctl-sm");
    expect(sm).toContain("rounded-md");
    expect(sm).toContain("press");
    expect(sm).toContain("press-icon");
    expect(sm).toContain("pointer-coarse:after:-inset-1");
    expect(sm).not.toContain("pointer-coarse:size-");

    expect(mdRound).toContain("size-ctl-md");
    expect(mdRound).toContain("rounded-full");
    expect(mdRound).toContain("bg-ink");
    expect(mdRound).toContain("hover:bg-ink-hover");
    expect(mdRound).toContain('aria-label="发送消息"');
  });

  it("configures Base UI Tooltip.Provider with 400 ms open delay and 0 ms closeDelay", () => {
    const tree = TooltipProvider({ children: null });
    expect(isValidElement(tree)).toBe(true);
    if (!isValidElement<{ delay?: number; closeDelay?: number; timeout?: number }>(tree)) throw new Error("expected element");
    expect(tree.type).toBe(BaseTooltip.Provider);
    expect(tree.props.delay).toBe(400);
    expect(tree.props.closeDelay).toBe(0);
    expect(tree.props.timeout).toBe(400);
  });
});

describe("Menu", () => {
  it("marks icon slots for :has alignment, supports inset, and formats separators and labels", () => {
    const withIcon = renderToStaticMarkup(
      <Menu trigger={<Button>打开</Button>}>
        <MenuLabel>分组</MenuLabel>
        <MenuItem icon={RenameIcon}>改名字</MenuItem>
        <MenuItem inset detail="推荐">
          对齐项
        </MenuItem>
        <MenuSeparator />
      </Menu>,
    );
    expect(withIcon).toContain("打开");

    const insideRoot = renderToStaticMarkup(
      <BaseMenu.Root>
        <MenuLabel>分组</MenuLabel>
        <MenuItem icon={AddIcon}>新建</MenuItem>
        <MenuItem inset detail="推荐">
          对齐项
        </MenuItem>
        <MenuItem>无图标</MenuItem>
        <MenuItem danger>删除</MenuItem>
        <MenuSeparator />
      </BaseMenu.Root>,
    );
    expect(insideRoot).toContain("data-menu-icon");
    expect(insideRoot).toContain("min-h-ctl-md");
    expect(insideRoot).toContain("inline-flex");
    expect(insideRoot).toContain("推荐");
    expect(insideRoot).toContain("group-has-[[data-menu-icon]]/menu:inline-flex");
    expect(insideRoot).toContain("text-danger");
    expect(insideRoot).toContain("-mx-1");
    expect(insideRoot).toContain("bg-border");
  });
});

describe("Pill & PillSummary", () => {
  it("renders ghost pills without a resting border, preserves tones, and uses ctl-sm height", () => {
    const plain = renderToStaticMarkup(<Pill label="权限模式">read-only</Pill>);
    expect(plain).toContain("<span");
    expect(plain).toContain("h-ctl-sm");
    expect(plain).toContain("text-sm");
    expect(plain).not.toContain("border-border");
    expect(plain).not.toContain("<button");

    const warn = renderToStaticMarkup(
      <Pill label="权限模式" tone="warning" menu={<MenuLabel>选项</MenuLabel>}>
        auto
      </Pill>,
    );
    expect(warn).toContain("<button");
    expect(warn).toContain("text-warning");
    expect(warn).toContain("size-3.5");
    expect(warn).toContain("data-[popup-open]:bg-selected");

    const summary = renderToStaticMarkup(
      <PillSummary
        label="改设置"
        items={[
          { key: "m", text: "Opus 5.5" },
          { key: "c", text: "上下文 97%", tone: "danger" },
        ]}
        onOpen={() => {}}
      />,
    );
    expect(summary).toContain("h-ctl-sm");
    expect(summary).toContain("rounded-full");
    expect(summary).toContain("hover:bg-hover");
    expect(summary).toContain("focus-visible:ring-2");
    expect(summary).toContain("text-danger");
  });
});

describe("Tabs", () => {
  it("uses ctl-xs segmented tabs by default and quiet pills variant with sliding indicator and 2xs tabular count", () => {
    const html = renderToStaticMarkup(
      <Tabs
        label="切换视图"
        value="team"
        onChange={() => {}}
        items={[
          { value: "talk", label: "对话" },
          { value: "team", label: "队伍", count: 3 },
        ]}
      />,
    );
    expect(html).toContain("rounded-md");
    expect(html).toContain("bg-control");
    expect(html).toContain("p-0.5");
    expect(html).toContain("h-ctl-xs");
    expect(html).toContain("text-sm");
    expect(html).toContain("text-2xs");
    expect(html).toContain("tabular-nums");
    expect(html).toContain("bg-surface-raised");
    expect(html).toContain("shadow-thumb");
    expect(html).toContain("transition-transform");
    expect(html).toContain("duration-base");
    expect(html).toContain("ease-snappy");
    expect(html).not.toContain("transition-[left,width]");
    expect(html).not.toContain("pointer-coarse:h-");

    const pills = renderToStaticMarkup(
      <Tabs
        label="切换分类"
        variant="pills"
        value="team"
        onChange={() => {}}
        items={[
          { value: "talk", label: "对话" },
          { value: "team", label: "队伍" },
        ]}
      />,
    );
    expect(pills).toContain("rounded-full");
    expect(pills).toContain("bg-selected");
  });
});

describe("LineInput & ChoiceList", () => {
  it("styles LineInput with ctl-lg shell, soft focus ring, base input text, and sm ghost send button", () => {
    const html = renderToStaticMarkup(<LineInput placeholder="随手记一句…" sendLabel="发送" onSend={() => {}} />);
    expect(html).toContain("h-ctl-lg");
    expect(html).toContain("rounded-md");
    expect(html).toContain("bg-surface");
    expect(html).toContain("focus-within:ring-2");
    expect(html).toContain("focus-within:ring-focus/25");
    expect(html).toContain("text-base");
    expect(html).toContain("size-ctl-sm");
  });

  it("styles ChoiceList rows with ctl-lg, press, border-focus/55 selected, and kbd-like number hints", () => {
    const html = renderToStaticMarkup(
      <ChoiceList
        label="选择方案"
        value={["a"]}
        onChange={() => {}}
        options={[
          { value: "a", label: "选项一", recommended: true },
          { value: "b", label: "选项二" },
        ]}
      />,
    );
    expect(html).toContain("min-h-ctl-lg");
    expect(html).toContain("rounded-md");
    expect(html).toContain("press");
    expect(html).toContain("border-focus/55");
    expect(html).toContain("bg-selected");
    expect(html).toContain("rounded-xs");
    expect(html).toContain("text-2xs");
  });
});

describe("Spinner, CountBadge, StatusDot, StateCounts & Skeleton", () => {
  it("renders Spinner as an SVG track + 90-degree arc with sizes, data-essential-motion, and a11y", () => {
    const sm = renderToStaticMarkup(<Spinner size="sm" />);
    const lg = renderToStaticMarkup(<Spinner size="lg" label="正在加载" />);

    expect(sm).toContain("<svg");
    expect(sm).toContain("size-3");
    // oxlint-disable-next-line bonfire/no-decorative-animation -- asserting Spinner's own essential spin class
    expect(sm).toContain("animate-spin");
    expect(sm).toContain("data-essential-motion");
    expect(sm).toContain('aria-hidden="true"');
    expect(sm).toContain("stroke-border-strong");
    expect(sm).toContain('stroke="currentColor"');
    expect(sm).toContain('stroke-width="1.75"');
    expect(sm).toContain('stroke-linecap="round"');

    expect(lg).toContain("size-6");
    expect(lg).toContain('role="status"');
    expect(lg).toContain('aria-label="正在加载"');
  });

  it("renders OrbitSpinner as a 16-18 px canvas with Spinner a11y API and no data-essential-motion", () => {
    const sm = renderToStaticMarkup(<OrbitSpinner size="sm" />);
    const labelled = renderToStaticMarkup(<OrbitSpinner size="md" tone="current" label="工作中" />);

    expect(sm).toContain("<canvas");
    expect(sm).toContain('width="16"');
    expect(sm).toContain('height="16"');
    expect(sm).toContain("size-4");
    expect(sm).toContain("text-secondary");
    expect(sm).toContain("data-orbit-spinner");
    expect(sm).toContain('aria-hidden="true"');
    expect(sm).not.toContain("data-essential-motion");

    expect(labelled).toContain('width="18"');
    expect(labelled).toContain('height="18"');
    expect(labelled).toContain("size-4.5");
    expect(labelled).toContain("text-current");
    expect(labelled).toContain('role="status"');
    expect(labelled).toContain('aria-label="工作中"');
  });

  it("renders CountBadge with token h-4, text-2xs, font-medium, tabular-nums, and 99+ cap", () => {
    expect(renderToStaticMarkup(<CountBadge count={0} label="0" />)).toBe("");
    const html = renderToStaticMarkup(<CountBadge count={120} label="120 条" />);
    expect(html).toContain("h-4");
    expect(html).toContain("min-w-4");
    expect(html).toContain("text-2xs");
    expect(html).toContain("font-medium");
    expect(html).toContain("tabular-nums");
    expect(html).toContain("99+");
  });

  it("renders StatusDot, StateLabel (text-xs tabular-nums), and StateCounts (omitting zeros)", () => {
    const dot = renderToStaticMarkup(<StatusDot tone="waiting" />);
    expect(dot).toContain("size-2");
    expect(dot).toContain("rounded-full");

    const label = renderToStaticMarkup(<StateLabel tone="working">2 个在跑</StateLabel>);
    expect(label).toContain("text-xs");
    expect(label).toContain("tabular-nums");
    expect(label).toContain("text-working-text");

    const counts = renderToStaticMarkup(<StateCounts waiting={1} working={0} fresh={2} />);
    expect(counts).toContain("tabular-nums");
    expect(counts).toContain("件要你回答");
    expect(counts).not.toContain("个工作中");
    expect(counts).toContain("个新进展");
  });

  it("provides a generic static Skeleton block alongside SkeletonRow and SkeletonText", () => {
    const block = renderToStaticMarkup(<Skeleton className="h-4 w-32" />);
    expect(block).toContain("rounded-md");
    expect(block).toContain("bg-surface-sunken");
    expect(block).toContain("h-4");
    expect(block).toContain("w-32");
    expect(block).toContain('aria-hidden="true"');
    expect(block).not.toContain("animate-");

    const row = renderToStaticMarkup(<SkeletonRow />);
    const text = renderToStaticMarkup(<SkeletonText lines={2} />);
    expect(row).toContain("bg-surface-sunken");
    expect(text).toContain("bg-surface-sunken");
  });
});

describe("Touch and WebView UI craft primitives", () => {
  it("expands BackButton coarse touch height cleanly and keeps Input/Textarea >= 16px token under coarse pointer", () => {
    const back = renderToStaticMarkup(<BackButton label="Bonfire" ariaLabel="回到列表（Bonfire）" onClick={() => {}} />);
    expect(back).toContain("h-ctl-sm");
    expect(back).toContain("min-w-ctl-md");
    expect(back).toContain("pointer-coarse:after:-inset-y-1");

    const inputHtml = renderToStaticMarkup(<Input aria-label="输入" value="" onChange={() => {}} />);
    const areaHtml = renderToStaticMarkup(<Textarea aria-label="多行" value="" onChange={() => {}} />);
    expect(inputHtml).toContain("pointer-coarse:h-12");
    expect(inputHtml).toContain("pointer-coarse:text-md");
    expect(areaHtml).toContain("pointer-coarse:text-md");

    const lineHtml = renderToStaticMarkup(<LineInput placeholder="随手记" sendLabel="发送" onSend={() => {}} />);
    expect(lineHtml).toContain("pointer-coarse:h-12");
    expect(lineHtml).toContain("pointer-coarse:text-md");

    const tabsHtml = renderToStaticMarkup(
      <Tabs label="示例" value="a" onChange={() => {}} items={[{ value: "a", label: "一" }]} />,
    );
    expect(tabsHtml).toContain("overflow-y-hidden");

    const codeHtml = renderToStaticMarkup(<CodeBlock code={"const a = 1;\nconst b = 2;"} label="ts 代码" caption="ts" wrapToggle />);
    expect(codeHtml).toContain("gap-2");
  });
});
