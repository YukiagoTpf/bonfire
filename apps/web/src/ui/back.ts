import { createContext, use, useLayoutEffect, useRef, useState } from "react";

import { usePaneVisible } from "./paneVisible";

type Layer = "overlay" | "page";

export class BackStack {
  private readonly layers: Record<Layer, Set<() => boolean>> = { overlay: new Set(), page: new Set() };

  register(handler: () => boolean, layer: Layer = "overlay"): () => void {
    const bucket = this.layers[layer];
    bucket.add(handler);
    return () => { bucket.delete(handler); };
  }

  back(): boolean {
    for (const layer of [this.layers.overlay, this.layers.page]) {
      for (const handler of [...layer].reverse()) {
        if (handler()) return true;
      }
    }
    return false;
  }
}

export const BackContext = createContext<BackStack | null>(null);

export function useBackHandler(active: boolean | string | undefined, handle: () => boolean, layer: Layer = "overlay") {
  const stack = use(BackContext);
  const visible = usePaneVisible();
  const callback = useRef(handle);
  useLayoutEffect(() => { callback.current = handle; }, [handle]);
  useLayoutEffect(() => {
    if (stack && active && visible) return stack.register(() => callback.current(), layer);
  }, [active, layer, stack, visible]);
}

/** Observe a Base UI popup and dismiss it via the same close action it uses internally. */
export function usePopupBack(open?: boolean, defaultOpen = false, onOpenChange?: (open: boolean) => void) {
  const stack = use(BackContext);
  const actionsRef = useRef<{ close: () => void; unmount: () => void }>(null);
  const [shown, setShown] = useState(defaultOpen);
  useBackHandler(open ?? shown, () => {
    if (!actionsRef.current) return false;
    actionsRef.current.close();
    return true;
  });
  return {
    actionsRef: stack ? actionsRef : undefined,
    onOpenChange: stack ? (next: boolean) => {
      setShown(next);
      onOpenChange?.(next);
    } : onOpenChange,
  };
}
