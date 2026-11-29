import { lazy, Suspense, type ComponentType, type ReactNode } from "react";

export interface LazyLoaded<P extends object> {
  Component: ComponentType<P>;
  /** Resolves the dynamic import ahead of render (used only by the preview gallery's paused-clock frames). */
  preload: () => Promise<void>;
}

/**
 * React.lazy wrapper that renders synchronously once preloaded.
 * Production never calls preload(), so chunks load strictly on demand behind
 * Suspense; the preview gallery preloads frames before mount so paused-clock
 * scans never stall on React's Suspense reveal throttle timer.
 */
export function lazyComponent<P extends object>(
  load: () => Promise<{ default: ComponentType<P> }>,
  fallback: (props: P) => ReactNode,
): LazyLoaded<P> {
  let Resolved: ComponentType<P> | null = null;
  let pending: Promise<{ default: ComponentType<P> }> | null = null;
  const loadOnce = () => {
    pending ??= load().then((mod) => {
      Resolved = mod.default;
      return mod;
    });
    return pending;
  };
  const Lazy = lazy(loadOnce);
  function Component(props: P) {
    if (Resolved) return <Resolved {...props} />;
    return (
      <Suspense fallback={fallback(props)}>
        <Lazy {...props} />
      </Suspense>
    );
  }
  return {
    Component,
    preload: async () => {
      await loadOnce();
    },
  };
}
