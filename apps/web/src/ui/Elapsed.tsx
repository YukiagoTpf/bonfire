import { useEffect, useState } from "react";

/**
 * Time since something started, running by itself: by the second for a
 * step that runs, by the minute on lists (ui-guidelines 7.8). Only this
 * span redraws, not the page around it. `now` is the Firelink's clock at
 * the last update; the span counts on from there, and starts again from
 * the new value when it changes.
 */
export function Elapsed({
  since,
  now,
  every = "second",
  format,
}: {
  since: number;
  now: number;
  every?: "second" | "minute";
  /** Milliseconds to words: 「12 秒」「25 分钟」 (11.7). */
  format: (ms: number) => string;
}) {
  const [tick, setTick] = useState({ from: now, extra: 0 });
  const extra = tick.from === now ? tick.extra : 0;
  useEffect(() => {
    const start = performance.now();
    const timer = setInterval(() => setTick({ from: now, extra: performance.now() - start }), every === "second" ? 1000 : 60_000);
    return () => clearInterval(timer);
  }, [now, every]);
  return <span className="tabular-nums">{format(Math.max(0, now + extra - since))}</span>;
}
