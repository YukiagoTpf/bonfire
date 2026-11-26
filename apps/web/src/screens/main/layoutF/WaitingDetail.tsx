import { useEffect, useState, type RefObject } from "react";

import type { AnswerPick, WaitingCardData } from "@/model/cards";
import { useHub } from "@/model/hub";
import type { SessionView } from "@/model/types";
import { Button } from "@/ui/Button";
import { CodeBlock } from "@/ui/CodeBlock";
import { CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";
import { Tooltip } from "@/ui/Tooltip";

import { AnsweredLine } from "../../cards/AnsweredLine";
import { FilesRow } from "../../cards/FilesRow";
import { StateText } from "../../cards/StateText";
import { useCardAnswer } from "../../cards/useCardAnswer";
import { pendingPermission } from "./data";

/**
 * A waiting item opened in place on the desktop (19-pick, agy note 2):
 * the whole question or command first, then the answer. Nothing is
 * allowed from a chip unseen. A permission shows its command in full and
 * 「允许这一次」; the A key works only here, only when this is open and
 * the command can be undone (`allowRef`; a destructive one needs the
 * click). A question shows its quick answers as buttons, the recommended
 * one first. A plan or several questions open the session on the right.
 * The outcome is said in place (ui-guidelines 5.11).
 */
export function WaitingDetail({
  session,
  data,
  onAnswer,
  onOpen,
  onClose,
  allowRef,
}: {
  session: SessionView;
  data: WaitingCardData;
  onAnswer: (pick: AnswerPick) => Promise<void>;
  /** Show it on the right, where every way to answer is. */
  onOpen: () => void;
  onClose: () => void;
  /** Set while A may allow this one. */
  allowRef: RefObject<(() => void) | null>;
}) {
  const hub = useHub();
  const permission = pendingPermission(hub, session);
  const { state, send, dismiss } = useCardAnswer(data, onAnswer);
  const [picked, setPicked] = useState<number | null>(null);
  const keyAllows = data.answer.kind === "allow" && Boolean(permission) && !permission?.destructive && state.kind === "idle";
  useEffect(() => {
    if (!keyAllows) return;
    const allow = () => void send({ kind: "allow" });
    allowRef.current = allow;
    return () => {
      if (allowRef.current === allow) allowRef.current = null;
    };
  });

  const busy = state.kind === "busy";
  const done = state.kind === "done" ? state.word : undefined;
  return (
    <section data-waiting={session.id} aria-label={`${data.title}，等你`} className="flex flex-col gap-2 border-y border-border bg-surface px-4 py-3">
      <div className="flex items-start gap-2">
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <p className="truncate text-sm font-medium text-text">{data.title}</p>
          <StateText state={data.meta} />
        </div>
        <IconButton icon={CloseIcon} label={`收起「${data.title}」`} hint="Esc" size="sm" onClick={onClose} />
      </div>
      {state.kind === "done" ? (
        <AnsweredLine size="sm" text={state.line} />
      ) : permission ? (
        <>
          <p className="text-sm text-text">
            {permission.tool === "edit" ? "要改" : "要运行"}
            {permission.reason ? <span className="text-secondary">：{permission.reason}</span> : null}
          </p>
          <CodeBlock code={permission.summary} label={permission.tool === "edit" ? "要改的文件" : "要运行的命令"} lines={6} />
          {permission.destructive ? <Notice tone="warning">这一步改不回来，看清楚再允许</Notice> : null}
        </>
      ) : (
        <p className="text-sm whitespace-pre-wrap text-text select-text">{data.ask}</p>
      )}
      {data.files.length && state.kind !== "done" ? <FilesRow files={data.files} /> : null}
      <div className="flex flex-wrap items-center gap-2">
        {data.answer.kind === "allow" ? (
          <Tooltip label={keyAllows ? "允许这一次（A）" : "允许这一次"}>
            <Button size="sm" data-answer="" busy={busy} done={done} onClick={() => void send({ kind: "allow" })}>
              允许这一次
            </Button>
          </Tooltip>
        ) : data.answer.kind === "choose" ? (
          data.answer.choices.map((choice, index) => (
            <Button
              key={choice.label}
              size="sm"
              data-answer={index === 0 ? "" : undefined}
              busy={busy && picked === index}
              done={done && picked === index ? done : undefined}
              disabled={(busy || Boolean(done)) && picked !== index}
              onClick={() => {
                setPicked(index);
                void send({ kind: "choose", index });
              }}
            >
              {choice.recommended ? `${choice.label} · 推荐` : choice.label}
            </Button>
          ))
        ) : (
          <Button size="sm" data-answer="" onClick={onOpen}>
            {data.answer.label}
          </Button>
        )}
        {data.answer.kind !== "open" && !done ? (
          <Button size="sm" variant="ghost" onClick={onOpen}>
            打开会话
          </Button>
        ) : null}
      </div>
      {state.kind === "failed" ? (
        <Notice tone="error" onDismiss={dismiss}>
          {state.text}
        </Notice>
      ) : null}
    </section>
  );
}
