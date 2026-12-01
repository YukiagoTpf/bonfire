import { useCallback, useLayoutEffect, useState, type RefObject } from "react";

interface HighlightRect {
  top: number;
  height: number;
  visible: boolean;
}

/**
 * Tracks the currently highlighted Base UI menu or select item (`[data-highlighted]`)
 * inside a relatively positioned container so a single background pill can glide
 * smoothly between items without flashing over gaps or separators.
 */
export function useMenuHighlight(containerRef: RefObject<HTMLElement | null>) {
  const [rect, setRect] = useState<HighlightRect>({ top: 0, height: 0, visible: false });

  const sync = useCallback(() => {
    const container = containerRef.current;
    if (!container) return;
    const active = container.querySelector<HTMLElement>("[data-highlighted]");
    if (!active || active.hasAttribute("data-disabled")) {
      setRect((cur) => (cur.visible ? { ...cur, visible: false } : cur));
      return;
    }
    const top = active.offsetTop;
    const height = active.offsetHeight;
    setRect((cur) =>
      cur.visible && cur.top === top && cur.height === height ? cur : { top, height, visible: height > 0 },
    );
  }, [containerRef]);

  useLayoutEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    container.dataset.glide = "true";
    sync();

    const observer = new MutationObserver(sync);
    observer.observe(container, {
      attributes: true,
      attributeFilter: ["data-highlighted", "data-disabled"],
      childList: true,
      subtree: true,
    });

    const onLeave = () => setRect((cur) => (cur.visible ? { ...cur, visible: false } : cur));
    container.addEventListener("mouseleave", onLeave);
    return () => {
      observer.disconnect();
      container.removeEventListener("mouseleave", onLeave);
      delete container.dataset.glide;
    };
  }, [containerRef, sync]);

  return rect;
}

/** Single gliding highlight plane rendered inside Menu or Select containers. */
export function MenuHighlightPlane({ rect, inset = "1" }: { rect: HighlightRect; inset?: "0" | "1" }) {
  return (
    <span
      aria-hidden
      data-menu-glide=""
      className={
        inset === "0"
          ? "pointer-events-none absolute inset-x-0 top-0 z-0 rounded-md bg-hover transition-[transform,height,opacity] duration-instant ease-out"
          : "pointer-events-none absolute inset-x-1 top-0 z-0 rounded-md bg-hover transition-[transform,height,opacity] duration-instant ease-out"
      }
      style={{
        height: rect.height || 32,
        transform: `translateY(${rect.top}px)`,
        opacity: rect.visible ? 1 : 0,
      }}
    />
  );
}
