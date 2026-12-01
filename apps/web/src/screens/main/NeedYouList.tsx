import { useHub } from "@/model/hub";
import { hasSessionDraft } from "@/model/selectors";
import { cn } from "@/ui/cn";

import { DraftMark } from "./DraftMark";
import { needYouItems, type NeedYouItem } from "./layoutH/useAsks";

/**
 * 「需要你 N」 (IA-1 UPDATE): every conversation waiting on the user, shown at
 * the top of the project tree (Desktop Sidebar, PhoneHome, FoldTree). Clicking
 * jumps straight to that conversation's question.
 */
export function NeedYouList({
  activeSessionId,
  onSelect,
  variant = "tree",
}: {
  activeSessionId?: string;
  onSelect: (item: NeedYouItem) => void;
  /** "tree": Desktop sidebar (`mx-2`, `min-h-ctl-sm`); "list": Layout H Phone/Fold (`mx-1`, `min-h-ctl-row`). */
  variant?: "tree" | "list";
}) {
  const hub = useHub();
  const items = needYouItems(hub);
  if (items.length === 0) return null;

  return (
    <section aria-label="需要你" className={variant === "list" ? "flex flex-col gap-0.5" : undefined}>
      <div className={cn("flex items-center justify-between px-3 pb-1", variant === "tree" ? "pt-4" : "pt-2")}>
        <h2 className="text-xs font-medium text-secondary">需要你</h2>
        <span className="inline-flex min-w-4 items-center justify-center rounded-full bg-danger-solid px-1.5 text-2xs font-medium text-on-danger-solid tabular-nums">
          {items.length}
        </span>
      </div>
      <ul className="flex flex-col gap-0.5">
        {items.map((item) => {
          const active = activeSessionId === item.session.id;
          return (
            <li key={item.session.id} className="flex">
              <button
                type="button"
                data-need-you={item.session.id}
                aria-label={`${item.title}，${item.where}，${item.question}${hasSessionDraft(item.session) ? "，草稿" : ""}`}
                onClick={() => onSelect(item)}
                className={cn(
                  "flex min-w-0 flex-1 cursor-pointer flex-col items-stretch justify-center rounded-md px-2 py-1 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                  variant === "tree" ? "mx-2 min-h-ctl-sm" : "mx-1 min-h-ctl-row",
                  active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                )}
              >
                <span className="flex min-w-0 items-center gap-2">
                  <span className="min-w-0 flex-1 truncate text-sm font-medium text-text">{item.title}</span>
                  {hasSessionDraft(item.session) ? <DraftMark /> : null}
                </span>
                <span className="truncate text-xs text-tertiary">{`${item.where} · ${item.question}`}</span>
              </button>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
