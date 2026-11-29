import type { QuestionAnswer } from "./choices";
import type { ReturnedToComputer, TerminalAccess, TerminalConnection, TerminalListener } from "./terminal";
import type { Delivery, HubSnapshot, PermissionScope } from "./types";

/** How the user resolved a card (proto Resolution, simplified for now). */
export type Resolution =
  | { kind: "permission"; allow: boolean; scope?: PermissionScope; message?: string }
  /** `text` as the card says it; `answers`, one per question, when the card has the parts (the real hub keys answers by question). */
  | { kind: "answer"; text: string; answers?: QuestionAnswer[] }
  /** Approved: how the agent goes on, `default` (asks each step) unless said; never left to the agent (it may take auto). */
  | { kind: "plan"; approve: boolean; mode?: "acceptEdits" | "default"; feedback?: string }
  | { kind: "dialog"; key: string }
  | { kind: "form"; action: "accept" | "decline" | "cancel"; contentJson?: string };

export type SessionOption = "model" | "effort" | "permissionMode";

/** One model the agent offers a session (protocol ModelOption, §8.3). */
export interface ModelOption {
  /** The agent's own id/label sent back in SetSessionOptions or StartSession. */
  value: string;
  /** Secondary description from the agent, when given. */
  description?: string;
  /** Marked current by the agent. */
  current?: boolean;
  /** Not in the live picker: switching ends and resumes the session with this model. */
  relaunch?: boolean;
}

/**
 * The connection to a Firelink, as the screens see it. The real one
 * (src/net/HubTransport.ts) speaks the protocol over a WebSocket; FakeTransport (src/dev/) plays
 * fixtures for the gallery, the demo and the tests. Both implement this,
 * so the screens cannot tell them apart.
 *
 * One-off actions (respond, interrupt, stop) are never queued or retried
 * on a dropped connection: they reject, and the card goes back to how it
 * was (ui-guidelines 5.7).
 */
export interface Transport {
  getSnapshot(): HubSnapshot;
  subscribe(listener: () => void): () => void;
  /**
   * A page shows this session: its turns come and stay current until the
   * returned function is called (docs/protocol.md §6.2). Sessions nobody
   * watches have their summary and cards, but no turns.
   */
  watch(sessionId: string): () => void;
  /** Pages older turns and their items on demand (protocol §6.3). */
  loadEarlier(sessionId: string): Promise<void>;
  /** 「重新连接 Firelink」: dial now rather than wait out the backoff. */
  reconnect(): void;
  terminalAccess(sessionId: string): TerminalAccess;
  openTerminal(sessionId: string, listener: TerminalListener): TerminalConnection;
  returnToComputer(sessionId: string): Promise<ReturnedToComputer>;
  /**
   * While the agent works, `delivery` picks how it lands, among those its caps allow; default: the session's.
   * `messageId`: the draft's (model/messageId.ts), the same while the same words are retried, so they are typed once.
   */
  send(sessionId: string, text: string, delivery?: Delivery, messageId?: string): Promise<void>;
  interrupt(sessionId: string): Promise<void>;
  respond(sessionId: string, interactionId: string, resolution: Resolution): Promise<void>;
  /**
   * The session's full model list (protocol §8.3). Call only when the user
   * opens the model menu: on a computer it drives the agent's own picker,
   * never on session open.
   */
  listModels(sessionId: string): Promise<ModelOption[]>;
  setOption(sessionId: string, option: SessionOption, value: string, options?: { relaunch?: boolean }): Promise<void>;
  /** Withdraws a queued message and returns its full text so the composer can restore it (protocol §6.5). */
  withdrawQueued(sessionId: string, queuedId: string): Promise<string>;
  sendQueuedNow(sessionId: string, queuedId: string): Promise<void>;
  stopTask(sessionId: string, taskId: string): Promise<void>;
  endSession(sessionId: string): Promise<void>;
  resumeSession(sessionId: string): Promise<void>;
  markSeen(sessionId: string): void;
  askKeeper(projectId: string, text: string): Promise<void>;
}

/**
 * A request that went out and got no answer (the connection dropped, the
 * Firelink took too long): it may have taken effect. Its message says so
 * whole, and what to look at; never 「没…成」 before it nor 「再点一次」 after,
 * or a retry does it twice (ui-guidelines 5.4, 5.7).
 */
export class MaybeDoneError extends Error {
  override name = "MaybeDoneError";
}

/** What to say under an action that failed: 「没发出去：<why>」, or a MaybeDoneError's own words. */
export function failureText(what: string, e: unknown, after = ""): string {
  if (e instanceof MaybeDoneError) return e.message;
  return `${what}：${e instanceof Error ? e.message : String(e)}${after}`;
}

/**
 * After a failed send: put the words back in the box only when they surely
 * did not go. Ones that may have reached the agent (MaybeDoneError) are
 * not offered for sending again (ui-guidelines 5.7).
 */
export function putBack(e: unknown): boolean {
  return !(e instanceof MaybeDoneError);
}

/**
 * Restores a withdrawn queued message into the composer without clobbering
 * an unsaved draft already typed there (follows iOS SessionView.queue).
 */
export function appendWithdrawn(draft: string, taken: string): string {
  if (!taken) return draft;
  return draft.length === 0 ? taken : `${draft}\n${taken}`;
}
