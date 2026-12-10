import { Card, Tray } from "../Card";
import { cn } from "../cn";

export type ActivityTone = "neutral" | "working" | "error" | "needs";

export interface ActivityItem {
  id: string;
  /** Who performed the step, e.g. `w-bench`, `Leader`, `Keeper`. */
  actor: string;
  /** Action verb phrase, e.g. 「跑了」「改了」「派了 Leader」. */
  action: string;
  /** Optional object of the action (file, command, task). */
  target?: string;
  /** Render `target` inside a monospace chip. */
  mono?: boolean;
  /** Optional short trailing note, e.g. 「· 失败」. */
  suffix?: string;
  tone?: ActivityTone;
  /** Timestamp or relative time (tabular-nums), e.g. 「刚刚」「14:32」. */
  time: string;
  /** Animate entry with `motion-appear` for freshly prepended live items. */
  live?: boolean;
}

export interface ActivityProps {
  /** Optional tray heading above the card. */
  title?: string;
  items: readonly ActivityItem[];
  /** Omit the outer Tray wrapper when already nested inside a card/panel. */
  bare?: boolean;
  /** Fallback text when `items` is empty. */
  emptyText?: string;
}

function ActivityDot({ tone }: { tone: ActivityTone }) {
  if (tone === "needs") {
    return <span className="size-2.5 rounded-full border-2 border-needs" />;
  }
  return (
    <span
      className={cn(
        "size-2 rounded-full",
        tone === "working" && "bg-ember",
        tone === "error" && "bg-danger",
        tone === "neutral" && "bg-tertiary",
      )}
    />
  );
}

/**
 * Team activity timeline (design-system 6):
 * who, did what, object, time — newest on top, live insertions gently appear.
 */
export function Activity({
  title,
  items,
  bare = false,
  emptyText = "还没有动态",
}: ActivityProps) {
  const list = (
    <div data-activity-timeline="" className="px-3 py-2">
      {items.length === 0 ? (
        <p className="py-2 text-xs text-tertiary">{emptyText}</p>
      ) : (
        <ol className="flex flex-col">
          {items.map((item, idx) => {
            const tone = item.tone ?? "neutral";
            const isLast = idx === items.length - 1;
            return (
              <li
                key={item.id}
                data-activity-tone={tone}
                className={cn(
                  "relative grid grid-cols-[1rem_minmax(0,1fr)_auto] items-start gap-2 py-1.5",
                  item.live && "motion-appear",
                )}
              >
                {!isLast ? (
                  <span
                    aria-hidden
                    className="pointer-events-none absolute top-6 bottom-0 left-2 w-px bg-border"
                  />
                ) : null}
                <span aria-hidden className="mt-0.5 inline-grid size-4 place-items-center">
                  <ActivityDot tone={tone} />
                </span>
                <span className="min-w-0 text-sm leading-5 text-text">
                  <span className="font-medium text-text">{item.actor}</span>{" "}
                  <span>{item.action}</span>
                  {item.target ? (
                    item.mono ? (
                      <>
                        {" "}
                        <span className="inline-block max-w-full truncate align-bottom rounded-sm bg-surface-sunken px-1.5 py-0.5 font-mono text-xs text-text">
                          {item.target}
                        </span>
                      </>
                    ) : (
                      <> {item.target}</>
                    )
                  ) : null}
                  {item.suffix ? (
                    <span className={cn("text-xs tabular-nums", tone === "error" ? "text-danger" : "text-secondary")}>
                      {" "}
                      {item.suffix}
                    </span>
                  ) : null}
                </span>
                <span className="pt-0.5 text-xs text-tertiary tabular-nums whitespace-nowrap">
                  {item.time}
                </span>
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );

  if (bare) return <Card padding="none">{list}</Card>;

  return (
    <Tray title={title}>
      <Card padding="none">{list}</Card>
    </Tray>
  );
}
