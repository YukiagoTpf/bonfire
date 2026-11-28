import type { QuestionAnswer } from "./choices";
import type { Delivery, HubSnapshot, PermissionScope } from "./types";

/** How the user resolved a card (proto Resolution, simplified for now). */
export type Resolution =
  | { kind: "permission"; allow: boolean; scope?: PermissionScope; message?: string }
  /** `text` as the card says it; `answers`, one per question, when the card has the parts (the real hub keys answers by question). */
  | { kind: "answer"; text: string; answers?: QuestionAnswer[] }
  | { kind: "plan"; approve: boolean; feedback?: string }
  | { kind: "dialog"; key: string };

export type SessionOption = "model" | "effort" | "permissionMode";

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
  /** 「重新连接 Firelink」: dial now rather than wait out the backoff. */
  reconnect(): void;
  /** While the agent works, `delivery` picks how it lands, among those its caps allow; default: the session's. */
  send(sessionId: string, text: string, delivery?: Delivery): Promise<void>;
  interrupt(sessionId: string): Promise<void>;
  respond(sessionId: string, interactionId: string, resolution: Resolution): Promise<void>;
  setOption(sessionId: string, option: SessionOption, value: string): Promise<void>;
  withdrawQueued(sessionId: string, queuedId: string): Promise<void>;
  sendQueuedNow(sessionId: string, queuedId: string): Promise<void>;
  stopTask(sessionId: string, taskId: string): Promise<void>;
  endSession(sessionId: string): Promise<void>;
  resumeSession(sessionId: string): Promise<void>;
  markSeen(sessionId: string): void;
  askKeeper(projectId: string, text: string): Promise<void>;
}
