import { ApprovalReceipt } from "@/ui/agent";

/**
 * A card once answered, in one line with a check (ui-guidelines 5.11):
 * 「已允许这一次：npm test」. Shares the exact `ApprovalReceipt` implementation.
 */
export function AnsweredLine({ text, size = "xs" }: { text: string; size?: "xs" | "sm" }) {
  return <ApprovalReceipt text={text} size={size} />;
}
