import { afterEach, describe, expect, it, vi } from "vitest";

import {
  attachOrbitCanvas,
  createFrameBuffer,
  evaluateOrbitFrame,
  makeOrbitContext,
  ORBIT_NODES,
  sliceTargetIndex,
  STATIC_ORBIT_TIME_SEC,
} from "./engine";

function fakeCanvas() {
  const arcs: Array<{ x: number; y: number; r: number }> = [];
  let clears = 0;
  const ctx2d = {
    fillStyle: "",
    globalAlpha: 1,
    setTransform: vi.fn(),
    clearRect: () => {
      clears++;
    },
    beginPath: vi.fn(),
    arc: (x: number, y: number, r: number) => arcs.push({ x, y, r }),
    fill: vi.fn(),
  } as unknown as CanvasRenderingContext2D;

  const canvas = {
    width: 0,
    height: 0,
    getContext: () => ctx2d,
  } as unknown as HTMLCanvasElement;
  return { canvas, arcs, getClears: () => clears };
}

describe("orbit engine geometry and frame evaluation", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("builds 27 lattice nodes with center at origin and 26 distinct outer unit sphere vertices", () => {
    expect(ORBIT_NODES).toHaveLength(27);
    const origin = ORBIT_NODES.find((n) => n.rx === 0 && n.ry === 0 && n.rz === 0);
    expect(origin).toBeDefined();
    expect([origin?.sx, origin?.sy, origin?.sz]).toEqual([0, 0, 0]);

    const outer = ORBIT_NODES.filter((n) => n.rx !== 0 || n.ry !== 0 || n.rz !== 0);
    expect(outer).toHaveLength(26);
    for (const node of outer) {
      expect(Math.hypot(node.sx, node.sy, node.sz)).toBeCloseTo(1, 5);
    }
  });

  it("closes sliceTargetIndex in 4 quarter-turns around every axis", () => {
    for (const axis of [0, 1, 2] as const) {
      for (const qSign of [1, -1] as const) {
        for (const node of ORBIT_NODES) {
          let cur = node.index;
          for (let k = 0; k < 4; k++) {
            const c = ORBIT_NODES[cur]!;
            cur = sliceTargetIndex(c.rx, c.ry, c.rz, axis, qSign);
          }
          expect(cur).toBe(node.index);
        }
      }
    }
  });

  it("evaluates deterministic back-cut frames within bounds and reuses preallocated dot buffers", () => {
    const ctx18 = makeOrbitContext(18, true);
    const ctxRaw = makeOrbitContext(18, false);
    const buf = createFrameBuffer();
    const firstRefs = buf.dots.slice();

    const countCut = evaluateOrbitFrame(ctx18, STATIC_ORBIT_TIME_SEC, 1, 1, buf);
    expect(countCut).toBeGreaterThan(5);
    expect(countCut).toBeLessThan(27);
    const snapshot = buf.sorted.slice(0, countCut).map((d) => ({ ...d }));
    for (let i = 0; i < countCut; i++) {
      const dot = buf.sorted[i]!;
      expect(dot.x).toBeGreaterThan(0);
      expect(dot.x).toBeLessThan(18);
      expect(dot.y).toBeGreaterThan(0);
      expect(dot.y).toBeLessThan(18);
      if (i > 0) expect(dot.z).toBeGreaterThanOrEqual(buf.sorted[i - 1]!.z);
    }

    const countRaw = evaluateOrbitFrame(ctxRaw, STATIC_ORBIT_TIME_SEC, 1, 1, buf);
    expect(countRaw).toBeGreaterThan(countCut);

    const repeatCount = evaluateOrbitFrame(ctx18, STATIC_ORBIT_TIME_SEC, 1, 1, buf);
    expect(repeatCount).toBe(countCut);
    expect(buf.sorted.slice(0, repeatCount)).toEqual(snapshot);
    expect(buf.dots).toEqual(firstRefs);
    const coreDot = buf.sorted.slice(0, countCut).find((d) => d.core);
    expect(coreDot).toBeDefined();
    expect(coreDot?.x).toBeCloseTo(9, 4);
    expect(coreDot?.y).toBeCloseTo(9, 4);
  });

  it("draws a centered disc at bloom=0 and clears visibility at fade=0", () => {
    const ctx = makeOrbitContext(18, true);
    const buf = createFrameBuffer();

    const atZero = evaluateOrbitFrame(ctx, 0, 0, 1, buf);
    expect(atZero).toBe(1);
    expect(buf.sorted[0]?.x).toBeCloseTo(9, 4);
    expect(buf.sorted[0]?.y).toBeCloseTo(9, 4);

    const hidden = evaluateOrbitFrame(ctx, STATIC_ORBIT_TIME_SEC, 1, 0, buf);
    expect(hidden).toBe(0);
  });

  it("shares one rAF loop, pauses when hidden or off-screen, obeys reduced motion, and cleans up on destroy", () => {
    let nextId = 1;
    const queued = new Map<number, FrameRequestCallback>();
    let ioCallback: IntersectionObserverCallback | null = null;
    const observed = new Set<Element>();
    const ioDisconnect = vi.fn();

    let hidden = false;
    const docListeners = new Map<string, Set<EventListener>>();
    vi.stubGlobal("document", {
      get visibilityState() {
        return hidden ? "hidden" : "visible";
      },
      documentElement: {
        getAttribute: () => null,
        style: { getPropertyValue: () => "" },
      },
      addEventListener: (type: string, fn: EventListener) => {
        if (!docListeners.has(type)) docListeners.set(type, new Set());
        docListeners.get(type)!.add(fn);
      },
      removeEventListener: (type: string, fn: EventListener) => {
        docListeners.get(type)?.delete(fn);
      },
    });

    let reduced = false;
    const mediaListeners = new Set<() => void>();
    vi.stubGlobal("window", {
      devicePixelRatio: 2,
      matchMedia: (query: string) => ({
        matches: query.includes("reduced-motion") ? reduced : false,
        addEventListener: (_: string, fn: () => void) => mediaListeners.add(fn),
        removeEventListener: (_: string, fn: () => void) => mediaListeners.delete(fn),
      }),
    });
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => {
      const id = nextId++;
      queued.set(id, cb);
      return id;
    });
    vi.stubGlobal("cancelAnimationFrame", (id: number) => {
      queued.delete(id);
    });
    vi.stubGlobal("IntersectionObserver", class {
      constructor(cb: IntersectionObserverCallback) {
        ioCallback = cb;
      }
      observe(el: Element) {
        observed.add(el);
      }
      unobserve(el: Element) {
        observed.delete(el);
      }
      disconnect = ioDisconnect;
    });

    const a = fakeCanvas();
    const b = fakeCanvas();
    const hA = attachOrbitCanvas(a.canvas, { size: 18, active: true, bloom: true });
    const hB = attachOrbitCanvas(b.canvas, { size: 16, active: true, bloom: true });

    // Both share one rAF registration and immediately painted static frame at 2x DPR (36x36 / 32x32).
    expect(a.canvas.width).toBe(36);
    expect(b.canvas.width).toBe(32);
    expect(queued.size).toBe(1);

    // Stepping rAF animates both in one tick and reschedules one rAF.
    const [rafCb] = [...queued.values()];
    queued.clear();
    const prevA = a.arcs.length;
    const prevB = b.arcs.length;
    rafCb!(100);
    expect(a.arcs.length).toBeGreaterThan(prevA);
    expect(b.arcs.length).toBeGreaterThan(prevB);
    expect(queued.size).toBe(1);

    // Off-screen pauses instance A while B continues; hiding tab cancels rAF completely.
    ioCallback!([{ target: a.canvas, isIntersecting: false } as unknown as IntersectionObserverEntry], {} as IntersectionObserver);
    const aPausedAt = a.arcs.length;
    const [rafCb2] = [...queued.values()];
    queued.clear();
    rafCb2!(150);
    expect(a.arcs.length).toBe(aPausedAt);

    hidden = true;
    for (const fn of docListeners.get("visibilitychange") ?? []) fn(new Event("visibilitychange"));
    expect(queued.size).toBe(0);

    // Restoring tab & intersection resumes rAF; enabling reduced motion draws static frame and stops rAF.
    hidden = false;
    for (const fn of docListeners.get("visibilitychange") ?? []) fn(new Event("visibilitychange"));
    expect(queued.size).toBe(1);

    reduced = true;
    for (const fn of mediaListeners) fn();
    expect(queued.size).toBe(0);

    // Destroying all handles disconnects IntersectionObserver & document/media listeners.
    hA.destroy();
    expect(ioDisconnect).not.toHaveBeenCalled();
    hB.destroy();
    expect(ioDisconnect).toHaveBeenCalledTimes(1);
    expect(docListeners.get("visibilitychange")?.size ?? 0).toBe(0);
    expect(mediaListeners.size).toBe(0);
  });
});
