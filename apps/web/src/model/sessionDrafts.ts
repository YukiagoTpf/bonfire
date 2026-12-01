import type { DraftView } from "./types";

type Draft = Pick<DraftView, "at" | "text">;
type DraftLookup = (id: string) => { draft?: Draft } | undefined;
type Save = (id: string, text: string, at: number) => Promise<void>;

const IDLE_MS = 1_000;
export const MAX_DRAFT_BYTES = 64 * 1024;

type Record = Draft & { pending: boolean };
type Entry = {
  record?: Record;
  idleUntil: number;
  lastEdit: number;
  composing: Set<symbol>;
  listeners: Set<() => void>;
  timer?: ReturnType<typeof setTimeout>;
  inFlight?: boolean;
  attempted?: { record: Record; connection: number };
};

function readRecord(raw: string | null): Record | undefined {
  if (raw === null) return undefined;
  try {
    const record = JSON.parse(raw) as Partial<Record> | null;
    if (record && typeof record.text === "string" && typeof record.pending === "boolean" &&
      typeof record.at === "number" && Number.isSafeInteger(record.at)) {
      return { text: record.text, at: record.at, pending: record.pending };
    }
  } catch {
    // Ignore an unreadable local draft.
  }
  return undefined;
}

/** One text draft per session, shared by all its mounted composers. */
export class SessionDraftStore {
  private readonly entries = new Map<string, Entry>();
  private lookup: DraftLookup = () => undefined;
  private writable = false;
  private connection = 0;
  private disposed = false;
  private readonly prefix: string | undefined;

  constructor(private readonly save: Save, storageKey?: string) {
    this.prefix = storageKey && `${storageKey}:`;
    const prefix = this.prefix;
    if (!prefix) return;
    try {
      const storage = window.localStorage;
      for (let i = 0; i < storage.length; i++) {
        const key = storage.key(i);
        if (!key?.startsWith(prefix)) continue;
        const record = readRecord(storage.getItem(key));
        if (!record) continue;
        const entry = this.entry(key.slice(prefix.length));
        entry.record = record;
        if (record.pending) entry.lastEdit = record.at;
      }
    } catch {
      // The session still keeps its drafts in memory when storage is unavailable.
    }
  }

  get(id: string): string | undefined {
    const entry = this.entries.get(id);
    return entry ? entry.record?.text : this.lookup(id)?.draft?.text;
  }

  subscribe(id: string, listener: () => void): () => void {
    const entry = this.entry(id);
    entry.listeners.add(listener);
    return () => { entry.listeners.delete(listener); };
  }

  edit(id: string, next: string | ((current: string) => string)): void {
    const entry = this.entry(id);
    const current = entry.record?.text ?? "";
    const text = typeof next === "string" ? next : next(current);
    if (text === current) return;
    const now = Date.now();
    // Distinct local edits in the same millisecond must reach the hub in order.
    const at = Math.max(now, entry.lastEdit + 1, entry.record?.at === now ? now + 1 : now);
    entry.lastEdit = at;
    entry.idleUntil = performance.now() + IDLE_MS;
    this.set(id, entry, { text, at, pending: true });
    this.reconcile(id, entry);
  }

  composing(id: string, token: symbol, active: boolean): void {
    const entry = this.entry(id);
    if (active) entry.composing.add(token);
    else if (entry.composing.delete(token)) entry.idleUntil = performance.now() + IDLE_MS;
    else return;
    this.reconcile(id, entry);
  }

  /** A new connection waits for its initial fleet catch-up before any write. */
  updateFleet(lookup: DraftLookup, writable: boolean): void {
    this.lookup = lookup;
    if (writable && !this.writable) this.connection++;
    this.writable = writable;
    for (const [id, entry] of this.entries) this.reconcile(id, entry);
  }

  pause(): void {
    this.writable = false;
  }

  dispose(): void {
    this.writable = false;
    this.disposed = true;
    for (const entry of this.entries.values()) clearTimeout(entry.timer);
  }

  private entry(id: string): Entry {
    const existing = this.entries.get(id);
    if (existing) return existing;
    const draft = this.lookup(id)?.draft;
    const entry: Entry = {
      record: draft && { ...draft, pending: false },
      idleUntil: 0,
      lastEdit: 0,
      composing: new Set(),
      listeners: new Set(),
    };
    this.entries.set(id, entry);
    return entry;
  }

  private set(id: string, entry: Entry, record: Record): void {
    const changed = entry.record?.text !== record.text;
    entry.record = record;
    if (this.prefix) {
      try {
        const key = this.prefix + id;
        const storage = window.localStorage;
        const saved = readRecord(storage.getItem(key));
        // A reply for this tab must not replace another tab's later local edit.
        if (!saved || saved.at <= record.at) storage.setItem(key, JSON.stringify(record));
      } catch {
        // Ignore storage quota / private mode failures.
      }
    }
    if (changed) for (const listener of entry.listeners) listener();
  }

  private reconcile(id: string, entry: Entry): void {
    clearTimeout(entry.timer);
    if (this.disposed || entry.composing.size) return;
    const session = this.lookup(id);
    const remote = session?.draft;
    const record = entry.record;
    const wait = entry.idleUntil - performance.now();
    if (remote && (!record || remote.at > record.at)) {
      if (wait > 0) entry.timer = setTimeout(() => this.reconcile(id, entry), wait);
      else this.set(id, entry, { ...remote, pending: false });
      return;
    }
    if (!record?.pending) return;
    if (remote?.at === record.at) {
      this.set(id, entry, { ...record, pending: false });
      return;
    }
    if (!this.writable || !session || entry.inFlight ||
      (entry.attempted?.record === record && entry.attempted.connection === this.connection)) return;
    if (record.text && wait > 0) {
      entry.timer = setTimeout(() => this.reconcile(id, entry), wait);
      return;
    }
    entry.attempted = { record, connection: this.connection };
    if (record.text.length > MAX_DRAFT_BYTES || new TextEncoder().encode(record.text).length > MAX_DRAFT_BYTES) return;
    entry.inFlight = true;
    void this.save(id, record.text, record.at)
      .then(() => {
        if (entry.record === record) this.set(id, entry, { ...record, pending: false });
      }, () => {
        // Keep this edit on disk for the next connection or local edit.
      })
      .finally(() => {
        entry.inFlight = false;
        this.reconcile(id, entry);
      });
  }
}
