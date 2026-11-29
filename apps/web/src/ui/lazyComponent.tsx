import { Component, createContext, lazy, Suspense, use, useState, type ComponentType, type ReactNode } from "react";

export interface LazyLoaded<P extends object> {
  Component: ComponentType<P>;
  /** Resolves the dynamic import ahead of render (used only by the preview gallery's paused-clock frames). */
  preload: () => Promise<void>;
}

const RetryContext = createContext<() => void>(() => {});

/**
 * Small error boundary around lazy chunks so a failed import or render error
 * shows a recovery fallback instead of unmounting the whole app to a blank page.
 */
export class ChunkErrorBoundary extends Component<
  { fallback: () => ReactNode; children: ReactNode },
  { failed: boolean }
> {
  override state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  override render(): ReactNode {
    return this.state.failed ? this.props.fallback() : this.props.children;
  }
}

/**
 * React.lazy wrapper with error boundary and retryable loading.
 * - Never caches a rejected promise: a failed import clears the pending cache
 *   and creates a fresh lazy wrapper so retrying or remounting imports again.
 * - Production never calls preload(), so chunks load strictly on demand behind
 *   Suspense; the preview gallery preloads frames before mount so paused-clock
 *   scans never stall on React's Suspense reveal throttle timer.
 */
export function lazyComponent<P extends object>(
  load: () => Promise<{ default: ComponentType<P> }>,
  loadingFallback: (props: P) => ReactNode,
  errorFallback: (props: P, retry: () => void) => ReactNode,
): LazyLoaded<P> {
  let Resolved: ComponentType<P> | null = null;
  let pending: Promise<{ default: ComponentType<P> }> | null = null;

  function LoadFailed(props: P) {
    const retry = use(RetryContext);
    return <>{errorFallback(props, retry)}</>;
  }

  let Lazy: ComponentType<P>;
  const loadOnce = () => {
    if (!pending) {
      let attempt: Promise<{ default: ComponentType<P> }>;
      try {
        attempt = load();
      } catch (err) {
        attempt = Promise.reject(err);
      }
      pending = attempt.then(
        (mod) => {
          Resolved = mod.default;
          return mod;
        },
        () => {
          pending = null;
          Lazy = lazy(loadOnce);
          return { default: LoadFailed };
        },
      );
    }
    return pending;
  };
  Lazy = lazy(loadOnce);

  function LazyBoundary(props: P) {
    // Freeze target & sync mode per attempt so resolving a chunk mid-lifecycle
    // never swaps tree shape and unmounts stateful children.
    const [slot, setSlot] = useState<{ attempt: number; Target: ComponentType<P>; sync: boolean }>(() =>
      Resolved ? { attempt: 0, Target: Resolved, sync: true } : { attempt: 0, Target: Lazy, sync: false },
    );
    const retry = () => {
      if (!Resolved) {
        pending = null;
        Lazy = lazy(loadOnce);
      }
      setSlot((prev) => ({
        attempt: prev.attempt + 1,
        Target: Resolved ?? Lazy,
        sync: Resolved !== null,
      }));
    };
    const { attempt, Target, sync } = slot;
    return (
      <RetryContext value={retry}>
        <ChunkErrorBoundary key={attempt} fallback={() => errorFallback(props, retry)}>
          {sync ? (
            <Target {...props} />
          ) : (
            <Suspense fallback={loadingFallback(props)}>
              <Target {...props} />
            </Suspense>
          )}
        </ChunkErrorBoundary>
      </RetryContext>
    );
  }

  return {
    Component: LazyBoundary,
    preload: async () => {
      await loadOnce();
    },
  };
}
