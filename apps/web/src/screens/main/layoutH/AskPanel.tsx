import { useState } from "react";

import { destructiveLine } from "@/model/permission";
import { Button } from "@/ui/Button";
import { CodeBlock } from "@/ui/CodeBlock";
import { CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { Notice } from "@/ui/Notice";

import { AnsweredLine } from "../../cards/AnsweredLine";
import { FilesRow } from "../../cards/FilesRow";
import { useCardAnswer } from "../../cards/useCardAnswer";
import type { Ask } from "./useAsks";

/**
 * A row's question opened in place (layout H, docs/layout.md 12.3): the whole
 * question or command first, then the answer, so nothing is allowed from
 * a red dot unseen.
 *
 * - A permission: the command in full and 「允许这一次」. One that cannot
 *   be undone has no allow here: it says so and opens the session, where
 *   the whole card is, with its scope and 「拒绝」 (6.4).
 * - One question with a few answers: the answers as buttons, the
 *   recommended first (8.12).
 * - A plan or several questions: the session.
 *
 * The outcome is said right here (5.11); a failure stays under it.
 * Answers are light buttons (1.6).
 */
export function AskPanel({ ask, onOpen, onClose, inset = false }: { ask: Ask; onOpen: () => void; onClose: () => void; inset?: boolean }) {
  const { data, permission, destructive } = ask;
  const { state, send, dismiss } = useCardAnswer(data, ask.onAnswer);
  const [picked, setPicked] = useState<number | null>(null);
  const busy = state.kind === "busy";
  const done = state.kind === "done" ? state.word : undefined;
  return (
    <section
      data-ask={ask.session.id}
      aria-label={`${data.title}要你回答的事`}
      className={inset ? "flex flex-col gap-2 px-4 pt-1 pb-3" : "flex flex-col gap-2 border-t border-border bg-surface px-4 py-3"}
    >
      <div className="flex items-start gap-2">
        {state.kind === "done" ? (
          <div className="min-w-0 flex-1">
            <AnsweredLine size="sm" text={state.line} />
          </div>
        ) : permission ? (
          <p className="min-w-0 flex-1 text-sm text-text">
            {permission.tool === "edit" ? "要改" : "要运行"}
            {permission.reason ? <span className="text-secondary">：{permission.reason}</span> : null}
          </p>
        ) : (
          <p className="min-w-0 flex-1 text-sm whitespace-pre-wrap text-text select-text">{data.ask}</p>
        )}
        <IconButton icon={CloseIcon} size="sm" label={`收起「${data.title}」要你回答的事`} onClick={onClose} />
      </div>
      {state.kind !== "done" && permission ? (
        <>
          <CodeBlock code={permission.summary} label={permission.tool === "edit" ? "要改的文件" : "要运行的命令"} lines={6} />
          {destructive ? (
            <Notice tone="warning" live={false}>
              {`${destructiveLine(permission.destructiveReason)}。打开会话看清楚再定`}
            </Notice>
          ) : null}
        </>
      ) : null}
      {data.files.length && state.kind !== "done" ? <FilesRow files={data.files} /> : null}
      {state.kind === "done" ? null : (
        <div className="flex flex-wrap items-center gap-2">
          {data.answer.kind === "allow" ? (
            <Button size="sm" data-answer="" busy={busy} done={done} onClick={() => void send({ kind: "allow" })}>
              允许这一次
            </Button>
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
          {data.answer.kind !== "open" ? (
            <Button size="sm" variant="ghost" onClick={onOpen}>
              打开会话
            </Button>
          ) : null}
        </div>
      )}
      {state.kind === "failed" ? (
        <Notice tone="error" onDismiss={dismiss}>
          {state.text}
        </Notice>
      ) : null}
    </section>
  );
}
