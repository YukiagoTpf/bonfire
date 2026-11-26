import { DoneIcon } from "@/ui/icons";

/**
 * A card once answered, in one line with a check (ui-guidelines 5.11):
 * 「已允许这一次：npm test」. The same on the home page's cards, in a
 * Leader's brief and on the session page; the words come from
 * model/answered.ts.
 */
export function AnsweredLine({ text, size = "xs" }: { text: string; size?: "xs" | "sm" }) {
  return (
    <p className={size === "sm" ? "flex min-w-0 items-center gap-1.5 text-sm text-secondary" : "flex min-w-0 items-center gap-1.5 text-xs text-secondary"}>
      <DoneIcon aria-hidden className={size === "sm" ? "size-4 shrink-0" : "size-3.5 shrink-0"} />
      <span className="min-w-0 truncate">{text}</span>
    </p>
  );
}
