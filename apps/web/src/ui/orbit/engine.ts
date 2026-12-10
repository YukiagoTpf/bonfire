// Lightweight 3D point-cloud orbit spinner engine for Web working indicators (ui-guidelines 9.7).
// Renders the default thinking-sphere preset with back-face attenuation, bloom-in on mount,
// theme-synced currentColor, paused off-screen / hidden tabs, and static fallback under
// reduced motion or paused fixture clocks. Zero heap allocations during steady animation frames.

const TAU = Math.PI * 2;
const PHI = (1 + Math.sqrt(5)) / 2;
const GOLDEN_ANGLE = Math.PI * (3 - Math.sqrt(5));
const INV_SQRT3 = 1 / Math.sqrt(3);

export const STATIC_ORBIT_TIME_SEC = 0.36;

const TUNING = {
  nodeMin: 0.3,
  nodeMax: 1.5,
  nodeBase: 0.42,
  nodeDepth: 0.9,
  nodeSizePower: 0.5,
  emphasisMax: 0.45,
  inkFar: 0.12,
  inkDepthPower: 1.8,
  smallBelow: 21,
  smallNodes: 1.2,
  smallSpeed: 0.9,
  smallBackCut: 0.7,
  smallBackFade: 0.18,
  smallBackRim: 0.55,
  spread: 0.88,
  perspective: 9,
  spin: 0.55,
  tilt: 1.22,
  nod: 0.05,
  roll: 0.08,
  breath: 0.05,
  breathPeriod: 2.8,
  drift: 0.03,
  twistEvery: 0.26,
  twistDuration: 0.18,
  twistOvershoot: 1.2,
  twistInk: 0.56,
  twistSize: 0.34,
  bloomDisc: 6,
  bloomDurationMs: 700,
  collapseDurationMs: 220,
  bloomStagger: 0.2,
  bloomOvershoot: 0.15,
} as const;

export interface OrbitDot {
  x: number;
  y: number;
  z: number;
  r: number;
  a: number;
  core?: boolean;
}

export interface OrbitContext {
  readonly size: number;
  readonly center: number;
  readonly radius: number;
  readonly dotScale: number;
  readonly backCut: number;
  readonly backFade: number;
  readonly backRim: number;
  readonly clock: number;
}

export interface OrbitNode {
  readonly index: number;
  readonly rx: -1 | 0 | 1;
  readonly ry: -1 | 0 | 1;
  readonly rz: -1 | 0 | 1;
  readonly sx: number;
  readonly sy: number;
  readonly sz: number;
  readonly driftFreq: number;
  readonly driftPhase: number;
}

export const clamp01 = (t: number): number => Math.min(1, Math.max(0, t));
const smoothstep = (t: number): number => {
  const x = clamp01(t);
  return x * x * (3 - 2 * x);
};
const smootherstep = (t: number): number => {
  const x = clamp01(t);
  return x * x * x * (x * (6 * x - 15) + 10);
};
const easeSmootherOvershoot = (t: number, overshoot: number): number => {
  const x = clamp01(t);
  const s = Math.sin(Math.PI * x);
  return smootherstep(x) + 0.44 * overshoot * x * x * x * s * s;
};
const hash = (a: number, b: number): number => {
  const v = 43758.5453 * Math.sin(12.9898 * a + 78.233 * b);
  return v - Math.floor(v);
};

interface Vec3Scratch {
  x: number;
  y: number;
  z: number;
}

interface RotMatrix {
  r00: number;
  r01: number;
  r02: number;
  r10: number;
  r11: number;
  r12: number;
  r20: number;
  r21: number;
  r22: number;
}

export function setEulerMatrix(m: RotMatrix, yaw: number, pitch: number, roll: number): void {
  const cy = Math.cos(yaw);
  const sy = Math.sin(yaw);
  const cp = Math.cos(pitch);
  const sp = Math.sin(pitch);
  const cr = Math.cos(roll);
  const sr = Math.sin(roll);
  m.r00 = cy * cr - sy * sp * sr;
  m.r01 = -cp * sr;
  m.r02 = sy * cr + cy * sp * sr;
  m.r10 = cy * sr + sy * sp * cr;
  m.r11 = cp * cr;
  m.r12 = sy * sr - cy * sp * cr;
  m.r20 = -sy * cp;
  m.r21 = sp;
  m.r22 = cy * cp;
}

function slerpInto(
  ax: number,
  ay: number,
  az: number,
  bx: number,
  by: number,
  bz: number,
  t: number,
  out: Vec3Scratch,
): void {
  const la = Math.hypot(ax, ay, az);
  const lb = Math.hypot(bx, by, bz);
  if (la < 1e-6 || lb < 1e-6) {
    out.x = ax + (bx - ax) * t;
    out.y = ay + (by - ay) * t;
    out.z = az + (bz - az) * t;
    return;
  }
  const nax = ax / la;
  const nay = ay / la;
  const naz = az / la;
  const nbx = bx / lb;
  const nby = by / lb;
  const nbz = bz / lb;
  const dot = Math.max(-1, Math.min(1, nax * nbx + nay * nby + naz * nbz));
  const ang = Math.acos(dot);
  const s = Math.sin(ang);
  let dx: number;
  let dy: number;
  let dz: number;
  if (s < 1e-4) {
    dx = nax + (nbx - nax) * t;
    dy = nay + (nby - nay) * t;
    dz = naz + (nbz - naz) * t;
  } else {
    const wa = Math.sin((1 - t) * ang) / s;
    const wb = Math.sin(t * ang) / s;
    dx = nax * wa + nbx * wb;
    dy = nay * wa + nby * wb;
    dz = naz * wa + nbz * wb;
  }
  const len = la + (lb - la) * t;
  out.x = dx * len;
  out.y = dy * len;
  out.z = dz * len;
}

export const rawNodeIndex = (rx: number, ry: number, rz: number): number => (ry + 1) * 9 + (rx + 1) * 3 + (rz + 1);

/** Exact quarter-turn target node index for `(rx, ry, rz)` around `axis` by `qSign * PI/2`. */
export function sliceTargetIndex(rx: number, ry: number, rz: number, axis: 0 | 1 | 2, qSign: 1 | -1): number {
  if (axis === 0) return rawNodeIndex(rx, -rz * qSign, ry * qSign);
  if (axis === 1) return rawNodeIndex(rz * qSign, ry, -rx * qSign);
  return rawNodeIndex(-ry * qSign, rx * qSign, rz);
}

const dist3 = (a: readonly [number, number, number], b: readonly [number, number, number]) =>
  Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);

// Build 3x3x3 lattice and pair its 26 outer vertices with a Fibonacci sphere using 2-opt swap minimization.
export const ORBIT_NODES: readonly OrbitNode[] = (() => {
  const coords: Array<[-1 | 0 | 1, -1 | 0 | 1, -1 | 0 | 1]> = [];
  for (const y of [-1, 0, 1] as const) {
    for (const x of [-1, 0, 1] as const) {
      for (const z of [-1, 0, 1] as const) {
        coords.push([x, y, z]);
      }
    }
  }
  const isoM: RotMatrix = { r00: 0, r01: 0, r02: 0, r10: 0, r11: 0, r12: 0, r20: 0, r21: 0, r22: 0 };
  setEulerMatrix(isoM, Math.PI / 4, 0, Math.atan(Math.SQRT2));
  const cubes: Array<[number, number, number]> = coords.map(([rx, ry, rz]) => {
    const x = rx * INV_SQRT3;
    const y = ry * INV_SQRT3;
    const z = rz * INV_SQRT3;
    return [
      isoM.r00 * x + isoM.r01 * y + isoM.r02 * z,
      isoM.r10 * x + isoM.r11 * y + isoM.r12 * z,
      isoM.r20 * x + isoM.r21 * y + isoM.r22 * z,
    ];
  });

  const outerIdx = coords.flatMap((p, i) => (p[0] !== 0 || p[1] !== 0 || p[2] !== 0 ? [i] : []));
  const fib: Array<[number, number, number]> = Array.from({ length: outerIdx.length }, (_, i) => {
    const y = 1 - (2 * (i + 0.5)) / outerIdx.length;
    const r = Math.sqrt(1 - y * y);
    const theta = i * GOLDEN_ANGLE;
    return [r * Math.cos(theta), y, r * Math.sin(theta)];
  });

  const match = new Map<number, number>();
  const used = new Set<number>();
  for (const idx of outerIdx) {
    const c = cubes[idx]!;
    const cl = Math.hypot(c[0], c[1], c[2]);
    let best = 0;
    let bestScore = -Infinity;
    for (let fi = 0; fi < fib.length; fi++) {
      if (used.has(fi)) continue;
      const f = fib[fi]!;
      const sc = (c[0] * f[0] + c[1] * f[1] + c[2] * f[2]) / cl;
      if (sc > bestScore) {
        bestScore = sc;
        best = fi;
      }
    }
    used.add(best);
    match.set(idx, best);
  }

  let improved = true;
  while (improved) {
    improved = false;
    for (const i of outerIdx) {
      for (const j of outerIdx) {
        if (j <= i) continue;
        const fi = match.get(i)!;
        const fj = match.get(j)!;
        const cur = dist3(cubes[i]!, fib[fi]!) + dist3(cubes[j]!, fib[fj]!);
        const swp = dist3(cubes[i]!, fib[fj]!) + dist3(cubes[j]!, fib[fi]!);
        if (swp < cur - 1e-9) {
          match.set(i, fj);
          match.set(j, fi);
          improved = true;
        }
      }
    }
  }

  return coords.map(([rx, ry, rz], index) => {
    const fi = match.get(index);
    const s = fi !== undefined ? fib[fi]! : ([0, 0, 0] as const);
    return {
      index,
      rx,
      ry,
      rz,
      sx: s[0],
      sy: s[1],
      sz: s[2],
      driftFreq: 0.7 + 0.5 * hash(index, 1.3),
      driftPhase: hash(index, 4.1) * TAU,
    };
  });
})();

const CONTEXT_CACHE = new Map<number, OrbitContext>();

export function makeOrbitContext(size: number, enableBackCut = true): OrbitContext {
  const key = enableBackCut ? size : -size;
  const cached = CONTEXT_CACHE.get(key);
  if (cached) return cached;
  const isSmall = size < TUNING.smallBelow;
  const ctx: OrbitContext = {
    size,
    center: size / 2,
    radius: (size / 2) * TUNING.spread,
    dotScale: (size / 32) ** TUNING.nodeSizePower * (isSmall ? TUNING.smallNodes : 1),
    backCut: isSmall && enableBackCut ? TUNING.smallBackCut : 0,
    backFade: TUNING.smallBackFade,
    backRim: TUNING.smallBackRim,
    clock: isSmall ? TUNING.smallSpeed : 1,
  };
  CONTEXT_CACHE.set(key, ctx);
  return ctx;
}

export interface OrbitFrameBuffer {
  readonly dots: OrbitDot[];
  readonly sorted: OrbitDot[];
  readonly rot: RotMatrix;
  readonly slerp: Vec3Scratch;
  count: number;
}

export function createFrameBuffer(): OrbitFrameBuffer {
  const dots: OrbitDot[] = Array.from({ length: ORBIT_NODES.length + 1 }, () => ({ x: 0, y: 0, z: 0, r: 0, a: 0, core: false }));
  return {
    dots,
    sorted: dots.slice(),
    rot: { r00: 1, r01: 0, r02: 0, r10: 0, r11: 1, r12: 0, r20: 0, r21: 0, r22: 1 },
    slerp: { x: 0, y: 0, z: 0 },
    count: 0,
  };
}

/** Compute thinking-sphere dots (with optional bloom/fade) into a pre-allocated buffer (zero heap allocations). */
export function evaluateOrbitFrame(
  ctx: OrbitContext,
  tSec: number,
  bloom01: number,
  fade: number,
  buf: OrbitFrameBuffer,
): number {
  const t = tSec * ctx.clock;
  const yaw = t * TUNING.spin;
  const pitch = TUNING.tilt + TUNING.nod * Math.sin(t * (TUNING.spin / PHI));
  const roll = TUNING.roll * Math.sin(t * (TUNING.spin / (PHI * PHI)));
  setEulerMatrix(buf.rot, yaw, pitch, roll);

  const breath = 1 + TUNING.breath * Math.sin((t / TUNING.breathPeriod) * TAU);
  const step = Math.floor(t / TUNING.twistEvery);
  const prog = clamp01((t - step * TUNING.twistEvery) / TUNING.twistDuration);
  const qSign: 1 | -1 = hash(step, 7.7) < 0.5 ? 1 : -1;
  const axis = (((step % 3) + 3) % 3) as 0 | 1 | 2;
  const layer = Math.floor(3 * hash(step, 5.5)) - 1;
  const twistFrac = easeSmootherOvershoot(prog, TUNING.twistOvershoot);
  const twistMotion = Math.sin(Math.PI * prog);
  const targetBlend = smootherstep(prog);

  const zoom = ctx.size > 48 ? ctx.size / 44 : 1;
  const effScale = ctx.size > 48 ? (44 / 32) ** TUNING.nodeSizePower * zoom : ctx.dotScale;
  const nodeCount = ORBIT_NODES.length;

  for (let i = 0; i < nodeCount; i++) {
    const node = ORBIT_NODES[i]!;
    const isCore = node.rx === 0 && node.ry === 0 && node.rz === 0;
    if (isCore) {
      const dot = buf.dots[i]!;
      dot.x = ctx.center;
      dot.y = ctx.center;
      dot.z = 0.05;
      dot.r = Math.max(TUNING.nodeMin * zoom, (TUNING.nodeBase + TUNING.nodeDepth * 0.72) * effScale);
      dot.a = 0.96;
      dot.core = true;
      continue;
    }
    const coord = axis === 0 ? node.rx : axis === 1 ? node.ry : node.rz;
    const inSlice = coord === layer;

    let dx = TUNING.drift * Math.sin(t * node.driftFreq + node.driftPhase);
    let dy = TUNING.drift * Math.sin(t * node.driftFreq * 1.13 + node.driftPhase * 1.7);
    let dz = TUNING.drift * Math.sin(t * node.driftFreq * 0.87 + node.driftPhase * 2.3);

    let sx = node.sx;
    let sy = node.sy;
    let sz = node.sz;
    if (inSlice) {
      const targetNode = ORBIT_NODES[sliceTargetIndex(node.rx, node.ry, node.rz, axis, qSign)]!;
      const tdx = TUNING.drift * Math.sin(t * targetNode.driftFreq + targetNode.driftPhase);
      const tdy = TUNING.drift * Math.sin(t * targetNode.driftFreq * 1.13 + targetNode.driftPhase * 1.7);
      const tdz = TUNING.drift * Math.sin(t * targetNode.driftFreq * 0.87 + targetNode.driftPhase * 2.3);
      dx += (tdx - dx) * targetBlend;
      dy += (tdy - dy) * targetBlend;
      dz += (tdz - dz) * targetBlend;

      slerpInto(node.sx, node.sy, node.sz, targetNode.sx, targetNode.sy, targetNode.sz, twistFrac, buf.slerp);
      sx = buf.slerp.x;
      sy = buf.slerp.y;
      sz = buf.slerp.z;
    }

    const bx = sx * breath + dx;
    const by = sy * breath + dy;
    const bz = sz * breath + dz;

    const px = buf.rot.r00 * bx + buf.rot.r01 * by + buf.rot.r02 * bz;
    const py = buf.rot.r10 * bx + buf.rot.r11 * by + buf.rot.r12 * bz;
    const pz = buf.rot.r20 * bx + buf.rot.r21 * by + buf.rot.r22 * bz;

    const persp = TUNING.perspective / (TUNING.perspective - pz);
    const depth01 = clamp01((pz + 1) / 2);
    const baseR = Math.min(TUNING.nodeMax * zoom, (TUNING.nodeBase + TUNING.nodeDepth * depth01) * effScale);
    const emphInk = inSlice ? TUNING.twistInk * twistMotion : 0;
    const emphRad = inSlice ? TUNING.twistSize * twistMotion : 0;
    const boostR = Math.min(baseR * emphRad, TUNING.emphasisMax * effScale);
    const baseInk = TUNING.inkFar + (1 - TUNING.inkFar) * depth01 ** TUNING.inkDepthPower;

    let backMask = 1;
    if (ctx.backCut > 0) {
      const rim = clamp01(Math.hypot(px, py));
      backMask = smoothstep((depth01 - ctx.backCut * (1 - ctx.backRim * rim)) / ctx.backFade);
    }

    const dot = buf.dots[i]!;
    dot.x = ctx.center + px * ctx.radius * persp;
    dot.y = ctx.center - py * ctx.radius * persp;
    dot.z = pz;
    dot.r = Math.max(TUNING.nodeMin * zoom, baseR + boostR);
    dot.a = clamp01((baseInk + emphInk) * backMask);
    dot.core = false;
  }

  let writeIdx = nodeCount;
  if (bloom01 < 0.999) {
    const r = clamp01(bloom01);
    const c = ctx.center;
    const discR = (TUNING.bloomDisc / 2) * (ctx.size / 20);
    const discP = 1 - smootherstep(r / 0.5);
    const stag = TUNING.bloomStagger;

    writeIdx = 0;
    for (let i = 0; i < nodeCount; i++) {
      const d = buf.dots[i]!;
      const persp = TUNING.perspective / (TUNING.perspective - d.z);
      const rad = ctx.radius * persp;
      const p3x = (d.x - c) / rad;
      const p3y = (c - d.y) / rad;
      const p3z = d.z;
      const len = Math.hypot(p3x, p3y, p3z);
      let rimX = p3x;
      let rimY = p3y;
      let rimZ = p3z;
      if (len > 0) {
        const sc = smoothstep(len / 0.35) / len;
        rimX *= sc;
        rimY *= sc;
        rimZ *= sc;
      }
      const rimPersp = TUNING.perspective / (TUNING.perspective - rimZ);
      const rx = c + rimX * ctx.radius * rimPersp;
      const ry = c - rimY * ctx.radius * rimPersp;
      const radial = Math.hypot(rx - c, ry - c);
      const u = easeSmootherOvershoot((r - stag * clamp01(radial / c)) / (1 - stag), TUNING.bloomOvershoot);
      if (u <= 0) continue;

      const s0 = (discR * discP) / ctx.radius;
      const startX = radial > 0 ? ((rx - c) / radial) * s0 : 0;
      const startY = radial > 0 ? ((c - ry) / radial) * s0 : 0;
      const ctrlX = rimX + (rimX - 0.5 * (startX + p3x)) * 0.4;
      const ctrlY = rimY + (rimY - 0.5 * (startY + p3y)) * 0.4;
      const ctrlZ = rimZ + (rimZ - 0.5 * p3z) * 0.4;
      const om = 1 - u;
      const om2 = om * om;
      const omu2 = 2 * om * u;
      const u2 = u * u;
      const curX = startX * om2 + ctrlX * omu2 + p3x * u2;
      const curY = startY * om2 + ctrlY * omu2 + p3y * u2;
      const curZ = ctrlZ * omu2 + p3z * u2;
      const curPersp = TUNING.perspective / (TUNING.perspective - curZ);

      const out = buf.dots[writeIdx++]!;
      out.x = c + curX * ctx.radius * curPersp;
      out.y = c - curY * ctx.radius * curPersp;
      out.z = curZ;
      out.r = d.r * (0.3 + 0.7 * clamp01(u));
      out.a = d.a * smoothstep(u / 0.35);
      out.core = d.core;
    }

    if (discP > 0) {
      const disc = buf.dots[writeIdx++]!;
      disc.x = c;
      disc.y = c;
      disc.z = -2;
      disc.r = Math.max(0.5, discR * discP);
      disc.a = 1 - smoothstep((r - 0.3) / 0.2);
      disc.core = true;
    }
  }

  let visible = 0;
  for (let i = 0; i < writeIdx; i++) {
    const d = buf.dots[i]!;
    if (d.a * fade >= 0.015) {
      buf.sorted[visible++] = d;
    }
  }
  for (let i = 1; i < visible; i++) {
    const key = buf.sorted[i]!;
    let j = i - 1;
    while (j >= 0 && buf.sorted[j]!.z > key.z) {
      buf.sorted[j + 1] = buf.sorted[j]!;
      j--;
    }
    buf.sorted[j + 1] = key;
  }
  buf.count = visible;
  return visible;
}

function drawFrameBuffer(
  canvas: HTMLCanvasElement,
  size: number,
  color: string,
  emberColor: string,
  fade: number,
  buf: OrbitFrameBuffer,
): void {
  const g = canvas.getContext("2d");
  if (!g) return;
  const dpr = Math.max(1, window.devicePixelRatio || 1);
  const pw = Math.round(size * dpr);
  if (canvas.width !== pw || canvas.height !== pw) {
    canvas.width = pw;
    canvas.height = pw;
  }
  g.setTransform(dpr, 0, 0, dpr, 0, 0);
  g.clearRect(0, 0, size, size);
  for (let i = 0; i < buf.count; i++) {
    const d = buf.sorted[i]!;
    g.fillStyle = d.core ? emberColor : color;
    g.globalAlpha = clamp01(d.a * fade);
    g.beginPath();
    g.arc(d.x, d.y, d.r, 0, TAU);
    g.fill();
  }
  g.globalAlpha = 1;
}

// --- Shared global scheduler + environment observation ---

export interface OrbitHandle {
  update(opts: { size: number; active: boolean; bloom: boolean; tone: string }): void;
  destroy(): void;
}

interface OrbitController extends OrbitHandle {
  canvas: HTMLCanvasElement;
  size: number;
  ctx: OrbitContext;
  active: boolean;
  bloom: boolean;
  inView: boolean;
  color: string;
  emberColor: string;
  colorEpoch: number;
  animTimeSec: number;
  lastRafMs: number | null;
  pendingMountBloom: boolean;
  bloomVal: number;
  bloomFrom: number;
  bloomTo: number;
  bloomStartMs: number;
  bloomDurMs: number;
  fadeVal: number;
  fadeFrom: number;
  fadeTo: number;
  fadeStartMs: number;
  buf: OrbitFrameBuffer;
  collapsed: boolean;
}

const controllers = new Set<OrbitController>();
const canvasMap = new WeakMap<Element, OrbitController>();
let rafId: number | null = null;
let io: IntersectionObserver | null = null;
let rootObserver: MutationObserver | null = null;
let reduceMedia: MediaQueryList | null = null;
let schemeMedia: MediaQueryList | null = null;
let envSubscribed = false;
let globalColorEpoch = 0;
let cachedReduced = false;
let cachedSpeed = 1;

function readReducedMotion(): boolean {
  if (typeof window === "undefined") return false;
  const osReduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
  const rootReduced = typeof document !== "undefined" && document.documentElement.getAttribute("data-motion-reduce") === "true";
  return osReduced || rootReduced;
}

function readMotionSpeed(): number {
  if (typeof document === "undefined") return 1;
  const raw = document.documentElement.style.getPropertyValue("--duration-base").trim();
  if (!raw) return 1;
  const ms = raw.endsWith("ms") ? Number.parseFloat(raw) : Number.parseFloat(raw) * 1000;
  if (!Number.isFinite(ms) || ms <= 0) return 1;
  return clamp01(200 / ms) || 0.25;
}

export function isOrbitReducedMotion(): boolean {
  if (typeof window === "undefined") return false;
  return envSubscribed ? cachedReduced : readReducedMotion();
}

function isTabVisible(): boolean {
  return typeof document === "undefined" ? true : document.visibilityState !== "hidden";
}

function readCanvasColor(canvas: HTMLCanvasElement): string {
  if (typeof getComputedStyle !== "function") return "#8a8a8a";
  return getComputedStyle(canvas).color || "#8a8a8a";
}

function readCanvasEmberColor(canvas: HTMLCanvasElement): string {
  if (typeof getComputedStyle !== "function") return "#d97028";
  return getComputedStyle(canvas).getPropertyValue("--ember").trim() || "#d97028";
}

function syncColorIfNeeded(inst: OrbitController): void {
  if (inst.colorEpoch === globalColorEpoch) return;
  inst.colorEpoch = globalColorEpoch;
  inst.color = readCanvasColor(inst.canvas);
  inst.emberColor = readCanvasEmberColor(inst.canvas);
}

function renderStatic(inst: OrbitController): void {
  syncColorIfNeeded(inst);
  evaluateOrbitFrame(inst.ctx, STATIC_ORBIT_TIME_SEC, 1, inst.active ? 1 : 0, inst.buf);
  drawFrameBuffer(inst.canvas, inst.size, inst.color, inst.emberColor, inst.active ? 1 : 0, inst.buf);
}

function stepController(inst: OrbitController, nowMs: number): void {
  syncColorIfNeeded(inst);

  if (inst.pendingMountBloom) {
    inst.pendingMountBloom = false;
    inst.bloomVal = 0;
    inst.bloomFrom = 0;
    inst.bloomTo = 1;
    inst.bloomStartMs = nowMs;
    inst.bloomDurMs = TUNING.bloomDurationMs;
    inst.animTimeSec = 0;
    inst.lastRafMs = nowMs;
  }

  const dtSec = inst.lastRafMs !== null ? Math.min(0.1, Math.max(0, (nowMs - inst.lastRafMs) / 1000)) : 0;
  inst.lastRafMs = nowMs;
  inst.animTimeSec += dtSec * cachedSpeed;

  const bU = inst.bloomDurMs > 0 ? clamp01(((nowMs - inst.bloomStartMs) * cachedSpeed) / inst.bloomDurMs) : 1;
  inst.bloomVal = inst.bloomFrom + (inst.bloomTo - inst.bloomFrom) * smoothstep(bU);

  if (inst.bloomTo === 0 && inst.bloomVal <= 0.001 && inst.fadeTo !== 0) {
    inst.fadeFrom = inst.fadeVal;
    inst.fadeTo = 0;
    inst.fadeStartMs = nowMs;
  }
  const fU = clamp01(((nowMs - inst.fadeStartMs) * cachedSpeed) / TUNING.collapseDurationMs);
  inst.fadeVal = inst.fadeFrom + (inst.fadeTo - inst.fadeFrom) * smoothstep(fU);

  if (!inst.active && inst.fadeVal <= 0.015 && inst.fadeTo === 0) {
    inst.collapsed = true;
    const g = inst.canvas.getContext("2d");
    g?.clearRect(0, 0, inst.size, inst.size);
    return;
  }

  evaluateOrbitFrame(inst.ctx, inst.animTimeSec, inst.bloomVal, inst.fadeVal, inst.buf);
  drawFrameBuffer(inst.canvas, inst.size, inst.color, inst.emberColor, inst.fadeVal, inst.buf);
}

function needsAnimation(inst: OrbitController): boolean {
  return !cachedReduced && inst.inView && !inst.collapsed;
}

function cancelSharedRaf(): void {
  if (rafId !== null && typeof cancelAnimationFrame === "function") {
    cancelAnimationFrame(rafId);
  }
  rafId = null;
}

function onRafTick(nowMs: number): void {
  rafId = null;
  if (!isTabVisible() || cachedReduced) {
    for (const inst of controllers) inst.lastRafMs = null;
    return;
  }
  let anyActive = false;
  for (const inst of controllers) {
    if (!needsAnimation(inst)) {
      inst.lastRafMs = null;
      continue;
    }
    stepController(inst, nowMs);
    if (needsAnimation(inst)) anyActive = true;
  }
  if (anyActive && typeof requestAnimationFrame === "function") {
    rafId = requestAnimationFrame(onRafTick);
  }
}

function ensureRaf(): void {
  if (rafId !== null || cachedReduced || !isTabVisible() || typeof requestAnimationFrame !== "function") return;
  for (const inst of controllers) {
    if (needsAnimation(inst)) {
      rafId = requestAnimationFrame(onRafTick);
      return;
    }
  }
}

function onEnvironmentChange(): void {
  const prevReduced = cachedReduced;
  cachedReduced = readReducedMotion();
  cachedSpeed = readMotionSpeed();
  globalColorEpoch++;

  if (cachedReduced) {
    cancelSharedRaf();
    for (const inst of controllers) {
      inst.lastRafMs = null;
      inst.pendingMountBloom = false;
      renderStatic(inst);
    }
    return;
  }

  for (const inst of controllers) {
    syncColorIfNeeded(inst);
    if (prevReduced && !cachedReduced) {
      inst.bloomVal = 1;
      inst.bloomTo = 1;
      inst.fadeVal = inst.active ? 1 : 0;
      inst.lastRafMs = null;
      inst.collapsed = !inst.active;
      renderStatic(inst);
    } else if (!inst.inView || !isTabVisible()) {
      renderStatic(inst);
    }
  }
  ensureRaf();
}

function onVisibilityChange(): void {
  if (!isTabVisible()) {
    cancelSharedRaf();
    for (const inst of controllers) inst.lastRafMs = null;
    return;
  }
  for (const inst of controllers) {
    inst.lastRafMs = null;
  }
  ensureRaf();
}

function onIntersect(entries: IntersectionObserverEntry[]): void {
  let anyVisible = false;
  for (const entry of entries) {
    const inst = canvasMap.get(entry.target);
    if (!inst) continue;
    const wasInView = inst.inView;
    inst.inView = entry.isIntersecting;
    if (!inst.inView) {
      inst.lastRafMs = null;
    } else if (!wasInView) {
      inst.lastRafMs = null;
      anyVisible = true;
      if (cachedReduced) renderStatic(inst);
    }
  }
  if (anyVisible) ensureRaf();
}

function ensureEnvListeners(): void {
  if (envSubscribed || typeof window === "undefined") return;
  envSubscribed = true;
  cachedReduced = readReducedMotion();
  cachedSpeed = readMotionSpeed();

  document.addEventListener("visibilitychange", onVisibilityChange);
  reduceMedia = window.matchMedia?.("(prefers-reduced-motion: reduce)") ?? null;
  reduceMedia?.addEventListener?.("change", onEnvironmentChange);
  schemeMedia = window.matchMedia?.("(prefers-color-scheme: dark)") ?? null;
  schemeMedia?.addEventListener?.("change", onEnvironmentChange);

  if (typeof MutationObserver === "function" && typeof document !== "undefined") {
    rootObserver = new MutationObserver(onEnvironmentChange);
    rootObserver.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme", "data-motion-reduce", "class", "style"],
    });
  }
  if (typeof IntersectionObserver === "function") {
    io = new IntersectionObserver(onIntersect);
  }
}

function teardownEnvListenersIfEmpty(): void {
  if (controllers.size > 0) return;
  cancelSharedRaf();
  if (typeof document !== "undefined") {
    document.removeEventListener("visibilitychange", onVisibilityChange);
  }
  reduceMedia?.removeEventListener?.("change", onEnvironmentChange);
  schemeMedia?.removeEventListener?.("change", onEnvironmentChange);
  reduceMedia = null;
  schemeMedia = null;
  rootObserver?.disconnect();
  rootObserver = null;
  io?.disconnect();
  io = null;
  envSubscribed = false;
}

export function attachOrbitCanvas(
  canvas: HTMLCanvasElement,
  opts: { size: number; active: boolean; bloom: boolean; tone?: string },
): OrbitHandle {
  ensureEnvListeners();

  const inst: OrbitController = {
    canvas,
    size: opts.size,
    ctx: makeOrbitContext(opts.size, true),
    active: opts.active,
    bloom: opts.bloom,
    inView: true,
    color: readCanvasColor(canvas),
    emberColor: readCanvasEmberColor(canvas),
    colorEpoch: globalColorEpoch,
    animTimeSec: STATIC_ORBIT_TIME_SEC,
    lastRafMs: null,
    pendingMountBloom: !cachedReduced && opts.active && opts.bloom,
    bloomVal: 1,
    bloomFrom: 1,
    bloomTo: 1,
    bloomStartMs: 0,
    bloomDurMs: TUNING.bloomDurationMs,
    fadeVal: opts.active ? 1 : 0,
    fadeFrom: opts.active ? 1 : 0,
    fadeTo: opts.active ? 1 : 0,
    fadeStartMs: 0,
    buf: createFrameBuffer(),
    collapsed: !opts.active,
    update(next) {
      const sizeChanged = next.size !== inst.size;
      const nextColor = readCanvasColor(inst.canvas);
      const nextEmber = readCanvasEmberColor(inst.canvas);
      const colorChanged = nextColor !== inst.color || nextEmber !== inst.emberColor;
      if (colorChanged) {
        inst.color = nextColor;
        inst.emberColor = nextEmber;
        inst.colorEpoch = globalColorEpoch;
      }
      if (sizeChanged) {
        inst.size = next.size;
        inst.ctx = makeOrbitContext(next.size, true);
      }
      const prevActive = inst.active;
      inst.active = next.active;
      inst.bloom = next.bloom;
      if (cachedReduced) {
        inst.collapsed = !next.active;
        renderStatic(inst);
        return;
      }
      if (next.active !== prevActive) {
        const now = typeof performance !== "undefined" ? performance.now() : 0;
        inst.collapsed = false;
        inst.bloomFrom = inst.bloomVal;
        inst.bloomTo = next.active ? 1 : 0;
        inst.bloomStartMs = now;
        inst.bloomDurMs = next.active ? TUNING.bloomDurationMs : TUNING.collapseDurationMs;
        if (next.active) {
          inst.fadeVal = 1;
          inst.fadeFrom = 1;
          inst.fadeTo = 1;
        }
        inst.lastRafMs = null;
        ensureRaf();
      } else if ((sizeChanged || colorChanged) && (!inst.inView || !isTabVisible())) {
        renderStatic(inst);
      }
    },
    destroy() {
      controllers.delete(inst);
      canvasMap.delete(canvas);
      io?.unobserve(canvas);
      teardownEnvListenersIfEmpty();
    },
  };

  controllers.add(inst);
  canvasMap.set(canvas, inst);
  io?.observe(canvas);

  // Draw synchronous canonical static frame immediately so paused-clock scans
  // (where rAF does not advance) and reduced-motion renders are 100% deterministic.
  renderStatic(inst);
  ensureRaf();

  return inst;
}
