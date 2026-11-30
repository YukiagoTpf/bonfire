import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { applyTheme, type ThemeChoice } from "@/app/theme";
import { Disclosure } from "@/ui/Disclosure";
import { Tabs } from "@/ui/Tabs";

import { frameHref, galleryHref, reviewHref } from "../routes";
import { GALLERY } from "./registry";

export interface GalleryQuery {
  theme: ThemeChoice;
  width: "360" | "768" | "1280" | "fill";
  text: "100" | "200";
}

export function readQuery(search: string): GalleryQuery {
  const q = new URLSearchParams(search);
  const pick = <T extends string>(key: string, allowed: readonly T[], fallback: T): T => {
    const value = q.get(key);
    return allowed.includes(value as T) ? (value as T) : fallback;
  };
  return {
    theme: pick("theme", ["light", "dark", "system"], "light"),
    width: pick("width", ["360", "768", "1280", "fill"], "1280"),
    text: pick("text", ["100", "200"], "100"),
  };
}

function frameUrl(screen: string, state: string, query: GalleryQuery): string {
  const q = new URLSearchParams({ theme: query.theme, text: query.text });
  return frameHref(screen, state, q);
}

/**
 * /dev/gallery: every screen in every state, each at a fixed address, in
 * a frame of the chosen width and theme (docs/web-ui.md section 5).
 */
export function Gallery({
  screen,
  state,
  search = typeof window !== "undefined" ? window.location.search : "",
  navigate,
}: {
  screen: string;
  state: string;
  search?: string;
  navigate: (path: string) => void;
}) {
  const [query, setQuery] = useState(() => readQuery(search));
  const current = GALLERY[screen]?.states[state] ? { screen, state } : { screen: "main", state: "default" };
  const screenInfo = GALLERY[current.screen];

  useEffect(() => applyTheme(query.theme), [query.theme]);

  const update = (patch: Partial<GalleryQuery>) => {
    const next = { ...query, ...patch };
    setQuery(next);
    const q = new URLSearchParams({ ...next });
    window.history.replaceState(null, "", galleryHref(current.screen, current.state, q));
  };
  const go = (s: string, st: string) => navigate(galleryHref(s, st, new URLSearchParams({ ...query })));
  const src = frameUrl(current.screen, current.state, query);
  const reviewUrl = reviewHref(
    new URLSearchParams({ theme: query.theme === "dark" ? "dark" : "light", screen: current.screen, state: current.state }),
  );

  const index = (
    <ul className="flex flex-col gap-3 py-2">
      {Object.entries(GALLERY).map(([name, info]) => (
        <li key={name}>
          <h2 className="px-3 pb-1 text-xs text-secondary">{info.title}</h2>
          <ul>
            {Object.entries(info.states).map(([stateName, st]) => {
              const active = name === current.screen && stateName === current.state;
              return (
                <li key={stateName}>
                  <a
                    href={galleryHref(name, stateName)}
                    aria-current={active ? "page" : undefined}
                    onClick={(e) => {
                      e.preventDefault();
                      go(name, stateName);
                    }}
                    className={
                      active
                        ? "block rounded-md bg-selected px-3 py-1.5 text-sm text-text"
                        : "block rounded-md px-3 py-1.5 text-sm text-secondary hover:bg-hover hover:text-text"
                    }
                  >
                    {st.title}
                  </a>
                </li>
              );
            })}
          </ul>
        </li>
      ))}
    </ul>
  );

  return (
    <div className="flex h-dvh min-h-0 flex-col bg-bg text-text">
      <header className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border bg-surface px-3 py-2">
        <span className="text-sm font-medium">Bonfire gallery</span>
        <span className="min-w-0 flex-1 truncate text-xs text-secondary">
          {screenInfo?.title} · {screenInfo?.states[current.state]?.title}
        </span>
        <a
          href={reviewUrl}
          onClick={(e) => {
            e.preventDefault();
            navigate(reviewUrl);
          }}
          className="text-xs text-link underline underline-offset-2"
        >
          审阅总览
        </a>
        <div className="shrink-0">
          <Tabs
            label="主题"
            value={query.theme}
            onChange={(theme) => update({ theme })}
            items={[
              { value: "light", label: "浅" },
              { value: "dark", label: "深" },
              { value: "system", label: "跟系统" },
            ]}
          />
        </div>
        <div className="shrink-0">
          <Tabs
            label="宽度"
            value={query.width}
            onChange={(width) => update({ width })}
            items={[
              { value: "360", label: "360" },
              { value: "768", label: "768" },
              { value: "1280", label: "1280" },
              { value: "fill", label: "铺满" },
            ]}
          />
        </div>
        <div className="shrink-0">
          <Tabs
            label="字号"
            value={query.text}
            onChange={(text) => update({ text })}
            items={[
              { value: "100", label: "字 100%" },
              { value: "200", label: "200%" },
            ]}
          />
        </div>
        <a href={src} target="_blank" rel="noreferrer" className="text-xs text-link underline underline-offset-2">
          单独打开
        </a>
      </header>
      <div className="flex min-h-0 flex-1 flex-col md:flex-row">
        <nav aria-label="屏幕和状态" className="hidden w-64 shrink-0 overflow-y-auto border-r border-border bg-surface md:block">
          {index}
        </nav>
        <div className="border-b border-border bg-surface px-2 md:hidden">
          <Disclosure look="row" summary={<span>目录</span>}>
            {index}
          </Disclosure>
        </div>
        <ScaledFrame src={src} width={query.width} title={`${screenInfo?.title ?? ""} ${screenInfo?.states[current.state]?.title ?? ""}`} />
      </div>
    </div>
  );
}

/** The frame at the chosen width, scaled down when the window is narrower. */
function ScaledFrame({ src, width, title }: { src: string; width: GalleryQuery["width"]; title: string }) {
  const area = useRef<HTMLDivElement>(null);
  const [box, setBox] = useState({ w: 0, h: 0 });
  useLayoutEffect(() => {
    const element = area.current;
    if (!element) return;
    const measure = () => setBox({ w: element.clientWidth, h: element.clientHeight });
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const frameWidth = width === "fill" ? box.w : Number(width);
  const scale = frameWidth > 0 && box.w > 0 ? Math.min(1, box.w / frameWidth) : 1;
  const frameHeight = scale > 0 ? box.h / scale : box.h;
  return (
    <div ref={area} className="relative min-h-0 flex-1 overflow-hidden bg-surface-sunken">
      {box.w > 0 ? (
        // oxlint-disable-next-line react/iframe-missing-sandbox -- the gallery's own page on its own origin; a sandbox would only break its scripts
        <iframe
          key={src}
          src={src}
          title={title}
          className="absolute top-0 left-1/2 box-content origin-top border-x border-border bg-bg"
          style={{
            width: frameWidth,
            height: frameHeight,
            transform: `translateX(-50%) scale(${scale})`,
          }}
        />
      ) : null}
    </div>
  );
}
