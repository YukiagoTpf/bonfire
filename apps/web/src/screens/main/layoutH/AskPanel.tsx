import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { destructiveLine } from "@/model/permission";
import { failureText, putBack } from "@/model/transport";
import { permissionToolWords } from "@/model/words";
import { Button } from "@/ui/Button";
import { CodeBlock } from "@/ui/CodeBlock";
import { CloseIcon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { LineInput } from "@/ui/LineInput";
import { useAnnounce } from "@/ui/LiveRegion";
import { Notice } from "@/ui/Notice";
import { focusQuietly } from "@/ui/Tooltip";

import { AnsweredLine } from "../../cards/AnsweredLine";
import { FilesRow } from "../../cards/FilesRow";
import { useCardAnswer } from "../../cards/useCardAnswer";
import { TroubleActions } from "../../session/TroubleNotice";
import type { Ask, ReplyControls } from "./useAsks";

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
 * - A question asked in words (no card): its quick answers, if any, and a
 *   line to answer in your own words, sent as a message to whoever asked.
 *
 * The outcome is said right here (5.11); a failure stays under it.
 * Answers are light buttons (1.6).
 */
export function AskPanel({ ask, onOpen, onClose, inset = false }: { ask: Ask; onOpen: () => void; onClose: () => void; inset?: boolean }) {
  const { data, permission, destructive, trouble } = ask;
  const { state: picking, send, dismiss } = useCardAnswer(data, ask.onAnswer);
  const reply = ask.reply;
  const announce = useAnnounce();
  const panel = useRef<HTMLElement>(null);
  // Answered in words: said as a card's answer is (5.11), 「已回答：…」; kept by the row, so it outlives the panel.
  const state = reply?.sent === undefined ? picking : { kind: "done" as const, word: "已回答", line: `已回答：${reply.sent}` };
  const [picked, setPicked] = useState<number | null>(null);

  if (trouble) {
    return (
      <section
        ref={panel}
        data-ask={ask.session.id}
        aria-label={`${data.title}需要你处理`}
        className={
          inset
            ? "mx-1 mt-1 mb-2 flex flex-col gap-2 rounded-lg border border-border bg-surface p-3 in-[[data-card]]:mx-0 in-[[data-card]]:mt-0 in-[[data-card]]:mb-0 in-[[data-card]]:rounded-none in-[[data-card]]:border-0 in-[[data-card]]:bg-transparent in-[[data-card]]:px-4 in-[[data-card]]:pt-1 in-[[data-card]]:pb-3"
            : "flex flex-col gap-2 border-t border-border bg-surface px-4 py-3"
        }
      >
        <div className="flex items-start gap-2">
          <div className="min-w-0 flex-1">
            <TroubleActions session={ask.session} onOpenSession={onOpen} />
          </div>
          <IconButton data-close="" icon={CloseIcon} size="sm" label={`收起「${data.title}」需要你处理的事`} onClick={onClose} />
        </div>
      </section>
    );
  }
  const busy = state.kind === "busy";
  const done = state.kind === "done" ? state.word : undefined;
  // While words are on their way the quick answers wait: one answer at a time.
  const waiting = Boolean(reply?.sending);
  // The answers as light buttons; a question asked in words has no 「回答」 that only opens: the line below answers it.
  const answers =
    data.answer.kind === "allow" ? (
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
          disabled={waiting || ((busy || Boolean(done)) && picked !== index)}
          onClick={() => {
            setPicked(index);
            void send({ kind: "choose", index });
          }}
        >
          {choice.recommended ? `${choice.label} · 推荐` : choice.label}
        </Button>
      ))
    ) : reply ? null : (
      <Button size="sm" data-answer="" onClick={onOpen}>
        {data.answer.label}
      </Button>
    );
  // 「打开会话」 beside the answers; when it answers in words, last, under the line.
  const opens =
    data.answer.kind !== "open" || reply ? (
      <Button size="sm" variant="ghost" onClick={onOpen}>
        打开会话
      </Button>
    ) : null;
  return (
    <section
      ref={panel}
      data-ask={ask.session.id}
      aria-label={`${data.title}要你回答的事`}
      className={
        inset
          ? "mx-1 mt-1 mb-2 flex flex-col gap-2 rounded-lg border border-border bg-surface p-3 in-[[data-card]]:mx-0 in-[[data-card]]:mt-0 in-[[data-card]]:mb-0 in-[[data-card]]:rounded-none in-[[data-card]]:border-0 in-[[data-card]]:bg-transparent in-[[data-card]]:px-4 in-[[data-card]]:pt-1 in-[[data-card]]:pb-3"
          : "flex flex-col gap-2 border-t border-border bg-surface px-4 py-3"
      }
    >
      <div className="flex items-start gap-2">
        {state.kind === "done" ? (
          <div className="min-w-0 flex-1">
            <AnsweredLine size="sm" text={state.line} />
          </div>
        ) : permission ? (
          <p className="min-w-0 flex-1 text-sm text-text">
            {data.ask}
            {permission.reason ? <span className="text-secondary">：{permission.reason}</span> : null}
          </p>
        ) : (
          <p className="min-w-0 flex-1 text-sm whitespace-pre-wrap text-text select-text">{data.ask}</p>
        )}
        <IconButton data-close="" icon={CloseIcon} size="sm" label={`收起「${data.title}」要你回答的事`} onClick={onClose} />
      </div>
      {state.kind !== "done" && permission ? (
        <>
          {permission.summary.trim() ? <CodeBlock code={permission.summary} label={permissionToolWords(permission.tool).codeLabel} lines={6} /> : null}
          {destructive ? (
            <Notice tone="warning" live={false}>
              {`${destructiveLine(permission.destructiveReason)}。打开会话看清楚再定`}
            </Notice>
          ) : null}
        </>
      ) : null}
      {data.files.length && state.kind !== "done" ? <FilesRow files={data.files} /> : null}
      {state.kind === "done" ? null : (
        reply ? (
          <>
            {answers ? <div className="flex flex-wrap items-center gap-2">{answers}</div> : null}
            <ReplyLine
              title={data.title}
              reply={reply}
              onReplied={(text) => {
                announce(`已回答：${text}`);
                // The line is gone: the focus stays in the panel, on its close button.
                focusQuietly(panel.current?.querySelector<HTMLElement>("[data-close]"));
              }}
              onLetGo={ask.letGo}
            />
            <div>{opens}</div>
          </>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            {answers}
            {opens}
          </div>
        )
      )}
      {state.kind === "failed" ? (
        <Notice
          tone="error"
          onDismiss={() => {
            dismiss();
            ask.letGo();
          }}
        >
          {state.text}
        </Notice>
      ) : null}
    </section>
  );
}

/**
 * Answering a question asked in words, in place: one line, Enter sends
 * (not while the input method composes, 3.6). While it is on its way the
 * button turns and the line stays open for writing (8.6). The draft and
 * its message id live with the row (useAsks), so sending the same words
 * again after a failure types them once (messageId.ts), and a card that
 * comes and goes does not lose them. A failure says why under it; the
 * words go back in the line only when they surely did not go (5.7).
 */
function ReplyLine({ title, reply, onReplied, onLetGo }: { title: string; reply: ReplyControls; onReplied: (text: string) => void; onLetGo: () => void }) {
  const [error, setError] = useState<string | null>(null);
  // Leaving (the panel closed, a card took its place) is leaving the field too: unmounting fires no blur.
  const focusChange = useRef(reply.onFocus);
  useLayoutEffect(() => {
    focusChange.current = reply.onFocus;
  });
  useEffect(() => () => focusChange.current(false), []);
  return (
    <div className="flex flex-col gap-1.5">
      <LineInput
        value={reply.text}
        onChange={reply.onText}
        onFocusChange={reply.onFocus}
        busy={reply.sending}
        placeholder="自己写回答"
        label={`回答「${title}」的问题`}
        sendLabel={`把回答发给 ${title}`}
        onSend={(text) => {
          setError(null);
          reply.send(text).then(
            () => onReplied(text),
            (e: unknown) => {
              if (putBack(e)) reply.onText(text);
              setError(failureText("没回答成", e));
            },
          );
        }}
      />
      {error ? (
        <Notice
          tone="error"
          onDismiss={() => {
            setError(null);
            onLetGo();
          }}
        >
          {error}
        </Notice>
      ) : null}
    </div>
  );
}
