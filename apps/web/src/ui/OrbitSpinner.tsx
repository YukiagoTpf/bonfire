import { cva, type VariantProps } from "class-variance-authority";
import { useEffect, useLayoutEffect, useRef, useSyncExternalStore } from "react";

import { attachOrbitCanvas, type OrbitHandle } from "./orbit/engine";

const useIsomorphicLayoutEffect = typeof window !== "undefined" ? useLayoutEffect : useEffect;

const orbit = cva("inline-block shrink-0 align-middle", {
  variants: {
    size: { sm: "size-4", md: "size-4.5" },
    tone: { current: "text-current", secondary: "text-secondary" },
  },
  defaultVariants: { size: "md", tone: "secondary" },
});

const SIZE_PX = { sm: 16, md: 18 } as const;

function subscribeReducedMotion(listener: () => void): () => void {
  if (typeof window === "undefined") return () => undefined;
  const media = window.matchMedia?.("(prefers-reduced-motion: reduce)");
  media?.addEventListener?.("change", listener);
  let observer: MutationObserver | null = null;
  if (typeof MutationObserver === "function" && typeof document !== "undefined") {
    observer = new MutationObserver(listener);
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-motion-reduce"] });
  }
  return () => {
    media?.removeEventListener?.("change", listener);
    observer?.disconnect();
  };
}

function getReducedMotionSnapshot(): boolean {
  if (typeof window === "undefined") return false;
  const os = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
  const app = typeof document !== "undefined" && document.documentElement.getAttribute("data-motion-reduce") === "true";
  return os || app;
}

/**
 * Session-level orbital point-cloud "working" indicator (ui-guidelines 9.7):
 * 16–18 px sphere with back-face attenuation, theme-synced `currentColor`,
 * bloom-in on mount, and static single-frame fallback under reduced motion.
 */
export function OrbitSpinner({
  label,
  size = "md",
  tone = "secondary",
  active = true,
  bloom = true,
}: VariantProps<typeof orbit> & {
  label?: string;
  active?: boolean;
  bloom?: boolean;
}) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const handleRef = useRef<OrbitHandle | null>(null);
  const px = SIZE_PX[size ?? "md"];
  const toneKey = tone ?? "secondary";
  const initialOpts = useRef({ size: px, active, bloom, tone: toneKey });
  const reduced = useSyncExternalStore(subscribeReducedMotion, getReducedMotionSnapshot, () => false);
  const animated = active && !reduced;

  useIsomorphicLayoutEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return undefined;
    const handle = attachOrbitCanvas(canvas, initialOpts.current);
    handleRef.current = handle;
    return () => {
      handle.destroy();
      handleRef.current = null;
    };
  }, []);

  useEffect(() => {
    handleRef.current?.update({ size: px, active, bloom, tone: toneKey });
  }, [px, active, bloom, toneKey]);

  return (
    <canvas
      ref={canvasRef}
      width={px}
      height={px}
      role={label ? "status" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      data-orbit-spinner=""
      data-orbit-animated={animated ? "true" : "false"}
      className={orbit({ size, tone })}
    />
  );
}
