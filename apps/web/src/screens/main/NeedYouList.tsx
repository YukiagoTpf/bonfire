import { useHub } from "@/model/hub";
import { hasSessionDraft } from "@/model/selectors";
import { batchInterruptedTitle } from "@/model/trouble";
import { boardEntryTitle } from "@/screens/board/boardState";
import { Button } from "@/ui/Button";
import { cn } from "@/ui/cn";
import { BoardIcon, ForwardIcon } from "@/ui/icons";

import { DraftMark } from "./DraftMark";
import { needRowKey } from "./layoutH/RootList";
import { needYouItems, partitionNeedYou, type NeedYouItem } from "./layoutH/useAsks";
import { StateMark } from "./layoutI/StateMark";
import { TroubleText } from "../session/TroubleNotice";

/**
 * 「需要你 N」 (IA-1 UPDATE): every conversation waiting on the user, plus
 * waiting plugin boards (`「<env>：N 件等你 ›」`), shown at the top of the
 * project tree (Desktop Sidebar, PhoneHome, FoldTree).
 */
export function NeedYouList({
  activeSessionId,
  activeBoardId,
  onSelect,
  onSelectBoard,
  onOpenDecision,
  variant = "tree",
}: {
  activeSessionId?: string;
  activeBoardId?: string;
  onSelect: (item: NeedYouItem) => void;
  onSelectBoard?: (boardId: string) => void;
  onOpenDecision?: (key?: string) => void;
  /** "tree": Desktop sidebar (`mx-2`, `min-h-ctl-sm`); "list": Layout H Phone/Fold (`mx-1`, `min-h-ctl-row`). */
  variant?: "tree" | "list";
}) {
  const hub = useHub();
  const items = needYouItems(hub);
  const entries = partitionNeedYou(items, hub);
  const waitingBoards = hub.boards.filter((b) => b.waiting > 0);
  const waitingCount = entries.length + waitingBoards.length;
  if (entries.length === 0 && (!onSelectBoard || waitingBoards.length === 0)) return null;

  return (
    <section aria-label="需要你" className={variant === "list" ? "flex flex-col gap-0.5" : undefined}>
      <div className={cn("flex items-center justify-between pb-1", variant === "tree" ? "px-4 pt-4" : "px-3 pt-2")}>
        <h2 className="text-xs font-medium text-secondary">需要你</h2>
        <span className="inline-flex min-w-4 items-center justify-center rounded-full bg-danger-solid px-1.5 text-2xs font-medium text-on-danger-solid tabular-nums">
          {waitingCount}
        </span>
      </div>
      <ul className="flex flex-col gap-0.5">
        {entries.map((entry) => {
          if (entry.kind === "batch") {
            const group = entry.group;
            const batchTitle = batchInterruptedTitle(group.count);
            const memberNames = group.items.map((member) => member.title).join("、");
            const firstMember = group.items[0];
            const firstKey = firstMember
              ? needRowKey({ targetSessionId: firstMember.session.id, kind: "error" })
              : undefined;
            const active = group.items.some((member) => member.session.id === activeSessionId);
            const openBatch = () => {
              if (onOpenDecision && firstKey) onOpenDecision(firstKey);
              else if (firstMember) onSelect(firstMember);
            };
            return (
              <li
                key={group.key}
                data-batch-interrupted={group.key}
                className={cn(
                  "flex items-center gap-1.5 rounded-md pr-1.5",
                  variant === "tree" ? "mx-2 min-h-ctl-sm" : "mx-1 min-h-ctl-row",
                  active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                )}
              >
                <button
                  type="button"
                  aria-label={`${batchTitle}，${memberNames}`}
                  onClick={openBatch}
                  className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md py-1 pl-2 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                >
                  <span data-row-leading="" aria-hidden className="inline-flex size-4 shrink-0 items-center justify-center">
                    <StateMark state="error" slot={false} />
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span data-row-title="" className="truncate text-sm font-medium text-text">{batchTitle}</span>
                    <span className="truncate text-xs text-tertiary">{memberNames}</span>
                  </span>
                </button>
                <Button size="sm" variant="secondary" aria-label={`处理 ${batchTitle}`} onClick={openBatch}>
                  处理
                </Button>
              </li>
            );
          }
          const item = entry.item;
          const active = activeSessionId === item.session.id;
          if (item.trouble?.kind === "interrupted") {
            const openInterrupted = () => {
              if (onOpenDecision) onOpenDecision(needRowKey({ targetSessionId: item.session.id, kind: "error" }));
              else onSelect(item);
            };
            return (
              <li
                key={item.session.id}
                className={cn(
                  "flex items-center gap-1.5 rounded-md pr-1.5",
                  variant === "tree" ? "mx-2 min-h-ctl-sm" : "mx-1 min-h-ctl-row",
                  active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                )}
              >
                <button
                  type="button"
                  data-need-you={item.session.id}
                  aria-label={`${item.title}，${item.question}${hasSessionDraft(item.session) ? "，草稿" : ""}`}
                  onClick={() => onSelect(item)}
                  className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md py-1 pl-2 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45"
                >
                  <span data-row-leading="" aria-hidden className="inline-flex size-4 shrink-0 items-center justify-center">
                    <StateMark state="error" slot={false} />
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="flex min-w-0 items-center gap-2">
                      <span data-row-title="" className="min-w-0 flex-1 truncate text-sm font-medium text-text">{item.title}</span>
                      {hasSessionDraft(item.session) ? <DraftMark /> : null}
                    </span>
                    <span className="truncate text-xs text-tertiary">
                      <TroubleText trouble={item.trouble} />
                    </span>
                  </span>
                </button>
                <Button size="sm" variant="secondary" aria-label={`处理 ${item.title}`} onClick={openInterrupted}>
                  处理
                </Button>
              </li>
            );
          }
          return (
            <li key={item.session.id} className="flex">
              <button
                type="button"
                data-need-you={item.session.id}
                aria-label={`${item.title}，${item.where ? `${item.where}，` : ""}${item.question}${hasSessionDraft(item.session) ? "，草稿" : ""}`}
                onClick={() => onSelect(item)}
                className={cn(
                  "flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                  variant === "tree" ? "mx-2 min-h-ctl-sm" : "mx-1 min-h-ctl-row",
                  active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                )}
              >
                <span data-row-leading="" aria-hidden className="inline-flex size-4 shrink-0 items-center justify-center">
                  <StateMark state={item.trouble ? "error" : "asks"} slot={false} />
                </span>
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="flex min-w-0 items-center gap-2">
                    <span data-row-title="" className="min-w-0 flex-1 truncate text-sm font-medium text-text">{item.title}</span>
                    {hasSessionDraft(item.session) ? <DraftMark /> : null}
                  </span>
                  <span className="truncate text-xs text-tertiary">
                    {item.where ? `${item.where} · ` : null}
                    {item.trouble ? <TroubleText trouble={item.trouble} /> : item.question}
                  </span>
                </span>
              </button>
            </li>
          );
        })}
        {onSelectBoard
          ? waitingBoards.map((board) => {
              const active = activeBoardId === board.id;
              const title = boardEntryTitle(board);
              return (
                <li key={`board:${board.id}`} className="flex">
                  <button
                    type="button"
                    data-need-you-board={board.id}
                    aria-current={active ? "page" : undefined}
                    aria-label={`${title}，打开看板`}
                    onClick={() => onSelectBoard(board.id)}
                    className={cn(
                      "flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left outline-none select-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45",
                      variant === "tree" ? "mx-2 min-h-ctl-sm" : "mx-1 min-h-ctl-row",
                      active ? "bg-selected" : "hover:bg-hover active:bg-selected",
                    )}
                  >
                    <span data-row-leading="" aria-hidden className="inline-flex size-4 shrink-0 items-center justify-center">
                      <BoardIcon className="size-3.5 text-waiting-text" />
                    </span>
                    <span data-row-title="" className="min-w-0 flex-1 truncate text-sm font-medium text-text">{title}</span>
                    <ForwardIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
                  </button>
                </li>
              );
            })
          : null}
      </ul>
    </section>
  );
}
