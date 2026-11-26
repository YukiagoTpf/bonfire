import type { AnswerData, AnswerPick } from "@/model/cards";
import { Button } from "@/ui/Button";
import { Menu, MenuItem, MenuSeparator } from "@/ui/Menu";

import type { CardAnswerState } from "./useCardAnswer";

/**
 * 「允许」 or 「回答」 on a waiting card (docs/layout.md 11.2), light
 * (ui-guidelines 1.6): turning while it is sent (1.8), a check and
 * 「已允许」 once it went through (1.12). Quick answers come from a menu,
 * the recommended first, whose last item opens the conversation. The
 * button carries `data-answer` so the page can move the focus to the next
 * card's answer (8.11).
 */
export function AnswerButtons({
  answer,
  state,
  onAnswer,
  onOpen,
}: {
  answer: AnswerData;
  state: CardAnswerState;
  onAnswer: (pick: AnswerPick) => void;
  onOpen: () => void;
}) {
  const busy = state.kind === "busy";
  const done = state.kind === "done" ? state.word : undefined;
  switch (answer.kind) {
    case "allow":
      return (
        <Button size="sm" data-answer="" busy={busy} done={done} onClick={() => onAnswer({ kind: "allow" })}>
          允许
        </Button>
      );
    case "choose":
      if (done) {
        return (
          <Button size="sm" data-answer="" done={done}>
            回答
          </Button>
        );
      }
      return (
        <Menu
          trigger={
            <Button size="sm" data-answer="" busy={busy}>
              回答
            </Button>
          }
        >
          {answer.choices.map((choice, index) => (
            <MenuItem key={choice.label} detail={choice.recommended ? "推荐" : undefined} onSelect={() => onAnswer({ kind: "choose", index })}>
              {choice.label}
            </MenuItem>
          ))}
          <MenuSeparator />
          <MenuItem onSelect={onOpen}>打开会话</MenuItem>
        </Menu>
      );
    case "open":
      return (
        <Button size="sm" data-answer="" onClick={onOpen}>
          {answer.label}
        </Button>
      );
  }
}
