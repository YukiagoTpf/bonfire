import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Card, Tray } from "./Card";
import { CodeBlock } from "./CodeBlock";
import { Disclosure } from "./Disclosure";
import { EmptyState } from "./EmptyState";
import { AddIcon } from "./icons";
import { LazyMarkdown } from "./LazyMarkdown";
import { ListRow } from "./ListRow";
import { Markdown } from "./Markdown";
import { Notice } from "./Notice";
import { Reveal } from "./Reveal";
import { SectionHeader } from "./SectionHeader";

describe("Surface primitives", () => {
  it("Tray and Card pair with rounded-tray, machined bevel-card, shadow-card, waiting rim, and selected ring", () => {
    const base = renderToStaticMarkup(
      <Tray title="本机">
        <Card>内容</Card>
      </Tray>,
    );
    expect(base).toContain('data-tray=""');
    expect(base).toContain("rounded-tray");
    expect(base).toContain("bg-tray");
    expect(base).toContain("rounded-lg");
    expect(base).toContain("shadow-card");
    expect(base).toContain("bevel-card");
    expect(base).toContain("border-hairline");
    expect(base).toContain("bg-surface");
    expect(base).toContain("p-4");

    const lifted = renderToStaticMarkup(<Card elevated>抬升</Card>);
    expect(lifted).toContain("bg-surface-raised");
    expect(lifted).toContain("shadow-card");

    const waiting = renderToStaticMarkup(
      <Card padding="sm" accent="waiting" selected onOpen={() => {}} label="打开">
        要你回答
      </Card>,
    );
    expect(waiting).toContain("p-3");
    expect(waiting).toContain("border-focus/55");
    expect(waiting).toContain("ring-focus/15");
    expect(waiting).toContain("hover:bg-hover");
    expect(waiting).toContain("active:bg-selected");
    expect(waiting).not.toContain("press");
    expect(waiting).not.toContain("w-[3px]");

    const onlyWaiting = renderToStaticMarkup(<Card accent="waiting">等待</Card>);
    expect(onlyWaiting).toContain("border-waiting/35");
    expect(onlyWaiting).not.toContain("ring-waiting");
  });

  it("ListRow follows design-system 3.5 anatomy: fixed leading slot, data-row-title, ctl-row height, and one trailing control", () => {
    const md = renderToStaticMarkup(
      <ListRow leadingSlot="mark" title="acme-api" subtitle="my-mac" chevron label="项目 acme-api" onOpen={() => {}} />,
    );
    expect(md).not.toContain("transition-colors");
    expect(md).toContain("min-h-ctl-row");
    expect(md).toContain("py-1.5");
    expect(md).toContain("text-base");
    expect(md).toContain('data-row-title=""');
    expect(md).toContain('data-row-leading="mark"');
    expect(md).toContain("mx-1");
    expect(md).toContain("rounded-md");
    expect(md).toContain("px-2");
    expect(md).toContain("active:bg-selected");
    expect(md).toContain("size-3.5");

    const lg = renderToStaticMarkup(
      <ListRow size="lg" leadingSlot="avatar" title="acme-api Keeper" detail="正在跑" selected look="bleed" label="Keeper" onOpen={() => {}} />,
    );
    expect(lg).toContain("py-3");
    expect(lg).toContain("font-medium");
    expect(lg).toContain('data-row-leading="avatar"');
    expect(lg).toContain("bg-selected");
    expect(lg).toContain("px-4");

    const muted = renderToStaticMarkup(
      <ListRow muted title="离线电脑" subtitle="离线" time="昨天" label="离线电脑" onOpen={() => {}} />,
    );
    expect(muted).toContain("text-secondary");
    expect(muted).toContain("text-tertiary");
    expect(muted).not.toContain("opacity-");
  });

  it("Notice uses motion-appear, neutral error surface, and Button/IconButton controls", () => {
    const err = renderToStaticMarkup(
      <Notice tone="error" onRetry={() => {}} retryText="重连">
        连不上 Firelink
      </Notice>,
    );
    expect(err).toContain("motion-appear");
    expect(err).toContain("bg-surface");
    expect(err).toContain("text-danger");
    expect(err).toContain('role="alert"');
    expect(err).toContain("重连");
  });

  it("Disclosure and Reveal use motion-collapse and updated trigger sizes", () => {
    const quiet = renderToStaticMarkup(
      <Disclosure summary={<span>过程</span>}>
        <div>细节</div>
      </Disclosure>,
    );
    expect(quiet).toContain("min-h-ctl-xs");
    expect(quiet).toContain("text-sm");
    expect(quiet).toContain("ease-standard");
    expect(quiet).toContain("motion-collapse");

    const row = renderToStaticMarkup(
      <Disclosure look="row" summary={<span>事件</span>}>
        <div>内容</div>
      </Disclosure>,
    );
    expect(row).toContain("min-h-ctl-row");

    const reveal = renderToStaticMarkup(
      <Reveal open>
        <span>展开项</span>
      </Reveal>,
    );
    expect(reveal).toContain("motion-collapse");
    expect(reveal).toContain("展开项");
  });

  it("CodeBlock renders header with wrap toggle, text-sm mono body, bottom fade, and footer expand button", () => {
    const longCode = Array.from({ length: 12 }, (_, i) => `line ${i + 1}`).join("\n");
    const html = renderToStaticMarkup(<CodeBlock caption="a.ts" wrap={false} label="代码" code={longCode} />);
    expect(html).toContain('data-code-kind="text"');
    expect(html).toContain("data-code-header");
    expect(html).toContain("rounded-lg");
    expect(html).toContain("bg-surface-sunken");
    expect(html).toContain("font-mono");
    expect(html).toContain("text-sm leading-5");
    expect(html).toContain('aria-label="自动换行"');
    expect(html).toContain("data-code-fade");
    expect(html).toContain("显示全部 12 行");
  });

  it("Markdown and LazyMarkdown use text-md prose scale and updated element classes", () => {
    const html = renderToStaticMarkup(
      <Markdown>{"# 标题\n\n第一段\n\n- 列表\n\n> 引用\n\n`code`\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\n[链接](https://example.com)\n\n---"}</Markdown>,
    );
    expect(html).toContain("data-prose");
    expect(html).toContain("text-md");
    expect(html).toContain("text-xl font-semibold");
    expect(html).toContain("not-italic");
    expect(html).toContain("rounded-sm bg-surface-sunken");
    expect(html).toContain("border-b border-border-strong");
    expect(html).toContain("text-sm font-semibold");
    expect(html).toContain("text-base tabular-nums");
    expect(html).toContain("decoration-link/40");
    expect(html).toContain("my-6");

    const fallback = renderToStaticMarkup(<LazyMarkdown>加载前纯文本</LazyMarkdown>);
    expect(fallback).toContain("text-md");
  });

  it("EmptyState and SectionHeader apply updated icon tile, motion-appear, and ctl-xs sizing", () => {
    const empty = renderToStaticMarkup(<EmptyState icon={AddIcon} title="暂无任务" detail="先派发一个任务" />);
    expect(empty).toContain("motion-appear");
    expect(empty).toContain("size-10");
    expect(empty).toContain("rounded-lg");
    expect(empty).toContain("bg-surface-sunken");
    expect(empty).toContain("text-tertiary");
    expect(empty).toContain("text-base font-medium");
    expect(empty).toContain("max-w-80");

    const header = renderToStaticMarkup(<SectionHeader title="任务" count={3} trailing="全部" />);
    expect(header).toContain("min-h-ctl-xs");
    expect(header).toContain("text-xs font-medium text-secondary");
    expect(header).toContain("tabular-nums");
  });
});
