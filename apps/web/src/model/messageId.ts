import { useState } from "react";

/**
 * One message id per draft (docs/protocol.md §8.1, SendMessage.client_msg_id):
 * the same while the same words are sent again after a failure, so the hub
 * and the daemon type them once; a new one for new words, or once they
 * went through. iOS keeps its msgID the same way (SessionView.swift).
 */
export class DraftId {
  private id = "";
  private text: string | undefined;
  private readonly make: () => string;

  constructor(make: () => string = () => crypto.randomUUID()) {
    this.make = make;
  }

  /** The id for sending these words now. */
  for(text: string): string {
    if (!this.id || text !== this.text) {
      this.id = this.make();
      this.text = text;
    }
    return this.id;
  }

  /** They went through: the next words get a new id. */
  sent(): void {
    this.id = "";
    this.text = undefined;
  }
}

/** A composer's DraftId, kept for as long as it is mounted. */
export function useDraftId(): DraftId {
  const [ids] = useState(() => new DraftId());
  return ids;
}
