import { useState } from "react";

/**
 * One message id per draft (docs/protocol.md §8.1, SendMessage.client_msg_id):
 * a retry keeps the id for the same text and files so delivery is deduplicated.
 */
export class DraftId {
  private id = "";
  private draft: string | undefined;
  private readonly make: () => string;

  constructor(make: () => string = () => crypto.randomUUID()) {
    this.make = make;
  }

  for(text: string, blobIds: readonly string[] = []): string {
    const draft = JSON.stringify([text, blobIds]);
    if (!this.id || draft !== this.draft) {
      this.id = this.make();
      this.draft = draft;
    }
    return this.id;
  }

  /** A late reply must leave a newer draft's id alone. */
  sent(id = this.id): void {
    if (id !== this.id) return;
    this.id = "";
    this.draft = undefined;
  }
}

/** A composer's DraftId, kept for as long as it is mounted. */
export function useDraftId(): DraftId {
  const [ids] = useState(() => new DraftId());
  return ids;
}
