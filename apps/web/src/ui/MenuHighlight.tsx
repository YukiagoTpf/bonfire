import { useCallback, useLayoutEffect, useState, type RefObject } from "react";

interface HighlightRect {
  top: number;
  height: number;
  visible: boolean;
}

const BASE_HEIGHT_PX = 32;

/**
 * Tracks the currently highlighted Base UI menu or select item (`[data-highlighted]`)
 * inside a relatively positioned container so a single background pill can glide
 * smoothly between items via GPU transform only (design-system 5.2).
 */
export function useMenuHighlight(containerRef: RefObject<HTMLElement | null>) {
  const [rect, setRect] = useState<HighlightRect>({ top: 0, height: BASE_HEIGHT_PX, visible: false });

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

/** Single gliding highlight plane rendered inside Menu or Select containers (transform + opacity only). */
export function MenuHighlightPlane({ rect, inset = "1" }: { rect: HighlightRect; inset?: "0" | "1" }) {
  const scaleY = (rect.height || BASE_HEIGHT_PX) / BASE_HEIGHT_PX;
  return (
    <span
      aria-hidden
      data-menu-glide=""
      className={
        inset === "0"
          ? "pointer-events-none absolute inset-x-0 top-0 z-0 h-8 origin-top rounded-md bg-hover transition-[transform,opacity] duration-instant ease-out"
          : "pointer-events-none absolute inset-x-1 top-0 z-0 h-8 origin-top rounded-md bg-hover transition-[transform,opacity] duration-instant ease-out"
      }
      style={{
        transform: `translateY(${rect.top}px) scaleY(${scaleY})`,
        opacity: rect.visible ? 1 : 0,
      }}
    />
  );
}
