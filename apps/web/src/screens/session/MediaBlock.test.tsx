// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it } from "vitest";

import { FakeTransport } from "@/dev/FakeTransport";
import { SCENARIOS } from "@/dev/fixtures/scenarios";
import { TransportProvider } from "@/model/hub";

import { imageBoxSize, MediaBlock } from "./MediaBlock";

const BLOB = "0123456789abcdef0123456789abcdef";
const URL = `/v1/blobs/${BLOB}?session=m1%2Fnative%2Fclaude%3Aa`;

afterEach(() => {
  cleanup();
});

describe("imageBoxSize", () => {
  it("fits known dimensions inside role caps without upscaling and uses fixed boxes when unknown", () => {
    expect(imageBoxSize({ width: 160, height: 100 }, true)).toEqual({ width: 160, height: 100 });
    expect(imageBoxSize({ width: 160, height: 100 }, false)).toEqual({ width: 160, height: 100 });
    expect(imageBoxSize({ width: 1200, height: 800 }, true)).toEqual({ width: 448, height: 299 });
    expect(imageBoxSize({ width: 800, height: 1600 }, true)).toEqual({ width: 160, height: 320 });
    expect(imageBoxSize({ width: 1200, height: 800 }, false)).toEqual({ width: 240, height: 160 });
    expect(imageBoxSize({}, true)).toEqual({ width: 288, height: 180 });
    expect(imageBoxSize({}, false)).toEqual({ width: 192, height: 120 });
    expect(imageBoxSize({ width: 0, height: -10 }, true)).toEqual({ width: 288, height: 180 });
  });
});

describe("MediaBlock", () => {
  it("renders raster images with same-origin blob URLs, larger caps and fade for agent output, and keeps user thumbs compact", () => {
    const agentHtml = renderToStaticMarkup(<MediaBlock files={[{ id: BLOB, name: "shot.png", mime: "image/png", size: 4096, url: URL }]} />);
    expect(agentHtml).toContain("<img");
    expect(agentHtml).toContain(URL);
    expect(agentHtml).toContain("max-w-112");
    expect(agentHtml).toContain("max-h-80");
    expect(agentHtml).toContain("motion-fade");
    expect(agentHtml).toContain("width:288px");
    expect(agentHtml).toContain("aspect-ratio:288 / 180");

    const userHtml = renderToStaticMarkup(<MediaBlock align="end" files={[{ id: BLOB, name: "shot.png", mime: "image/png", size: 4096, url: URL }]} />);
    expect(userHtml).toContain("max-w-60");
    expect(userHtml).toContain("max-h-40");
    expect(userHtml).not.toContain("motion-fade");
    expect(userHtml).toContain("width:192px");
    expect(userHtml).toContain("aspect-ratio:192 / 120");
  });

  it("keeps the exact same reserved image box across loading, loaded, and error states", () => {
    const { container } = render(
      <MediaBlock
        files={[{ id: BLOB, name: "shot.png", mime: "image/png", width: 160, height: 100, url: URL }]}
      />,
    );

    const loadingBox = container.querySelector<HTMLElement>('[data-media-box="image"]');
    expect(loadingBox?.getAttribute("data-media-state")).toBe("loading");
    expect(loadingBox?.style.width).toBe("160px");
    expect(loadingBox?.style.aspectRatio).toBe("160 / 100");
    expect(loadingBox?.className).toContain("bg-surface-sunken");

    const img = container.querySelector("img");
    expect(img).not.toBeNull();
    fireEvent.load(img!);
    expect(loadingBox?.getAttribute("data-media-state")).toBe("loaded");
    expect(loadingBox?.style.width).toBe("160px");
    expect(loadingBox?.style.aspectRatio).toBe("160 / 100");

    fireEvent.error(img!);
    const errorBox = container.querySelector<HTMLElement>('[data-media-box="image"]');
    expect(errorBox?.getAttribute("data-media-state")).toBe("error");
    expect(errorBox?.style.width).toBe("160px");
    expect(errorBox?.style.aspectRatio).toBe("160 / 100");
    expect(screen.getByText("图片没加载出来")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试加载shot.png" })).toBeTruthy();
  });

  it("keeps the reserved image box while a cross-origin blob URL is resolving", async () => {
    let finish!: (resolvedUrl: string | undefined) => void;
    const pending = new Promise<string | undefined>((resolve) => {
      finish = resolve;
    });
    const transport = new FakeTransport(SCENARIOS.default);
    const crossOriginTransport = Object.assign(transport, {
      crossOrigin: true,
      resolveMediaUrl: () => pending,
    });

    const { container } = render(
      <TransportProvider transport={crossOriginTransport}>
        <MediaBlock
          files={[{ id: BLOB, name: "remote.png", mime: "image/png", width: 320, height: 200, url: URL }]}
        />
      </TransportProvider>,
    );

    const pendingBox = container.querySelector<HTMLElement>('[data-media-box="image"]');
    expect(pendingBox?.getAttribute("data-media-state")).toBe("loading");
    expect(pendingBox?.style.width).toBe("320px");
    expect(pendingBox?.style.aspectRatio).toBe("320 / 200");
    expect(container.querySelector("img")).toBeNull();

    finish("blob:https://example.test/remote-img");
    await waitFor(() => {
      expect(container.querySelector("img")?.getAttribute("src")).toBe("blob:https://example.test/remote-img");
    });
    const resolvedBox = container.querySelector<HTMLElement>('[data-media-box="image"]');
    expect(resolvedBox?.style.width).toBe("320px");
    expect(resolvedBox?.style.aspectRatio).toBe("320 / 200");
  });

  it("reserves a video stage with metadata or 16/9 aspect ratio and preserves it on error", () => {
    const { container } = render(
      <MediaBlock
        files={[{ id: BLOB, name: "clip.webm", mime: "video/webm", size: 9639, width: 160, height: 90, url: URL }]}
      />,
    );

    const card = container.querySelector<HTMLElement>('[data-media-box="video"]');
    const stage = card?.firstElementChild as HTMLElement | null;
    expect(card?.getAttribute("data-media-state")).toBe("ready");
    expect(stage?.style.aspectRatio).toBe("160 / 90");

    const video = container.querySelector("video");
    expect(video).not.toBeNull();
    fireEvent.error(video!);

    expect(card?.getAttribute("data-media-state")).toBe("error");
    expect(stage?.style.aspectRatio).toBe("160 / 90");
    expect(screen.getByText("视频没加载出来")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试加载clip.webm" })).toBeTruthy();
  });

  it("never renders HTML or SVG attachments as HTML/iframe/img and offers safe download instead", () => {
    const html = renderToStaticMarkup(
      <MediaBlock
        files={[
          { id: BLOB, name: "report.html", mime: "text/html", size: 2048, url: URL },
          { id: "svg-1", name: "diagram.svg", mime: "image/svg+xml", size: 1024, url: URL },
        ]}
      />,
    );
    expect(html).not.toContain("<iframe");
    expect(html).not.toContain("<img");
    expect(html).toContain('download="report.html"');
    expect(html).toContain('download="diagram.svg"');
  });

  it("drops unsafe URLs like javascript: or data:text/html", () => {
    const html = renderToStaticMarkup(
      <MediaBlock
        files={[
          { id: "bad1", name: "evil.html", mime: "text/html", url: "javascript:alert(1)" },
          { id: "bad2", name: "evil.png", mime: "image/png", url: "data:text/html;base64,PHNjcmlwdD4=" },
        ]}
      />,
    );
    expect(html).not.toContain("javascript:");
    expect(html).not.toContain("data:text/html");
    expect(html).not.toContain("<img");
  });
});
