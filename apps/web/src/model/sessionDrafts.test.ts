// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SessionDraftStore } from "./sessionDrafts";

const ID = "m1/native/codex:example";
const NOW = 1_000_000;
const STORAGE_KEY = "bonfire.test.drafts";
const getFleet = (text?: string, at = 0) => (id: string) => id === ID ? { draft: text === undefined ? undefined : { text, at } } : undefined;
const tick = (ms: number) => vi.advanceTimersByTimeAsync(ms);

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
  localStorage.clear();
});
afterEach(() => vi.useRealTimers());

describe("session drafts", () => {
  it("debounces local text and takes only newer remote edits", async () => {
    const save = vi.fn(() => Promise.resolve());
    const d = new SessionDraftStore(save);
    d.updateFleet(getFleet("remote", NOW - 1), true);
    d.edit(ID, "first");
    await tick(900);
    d.edit(ID, "typed here");
    d.updateFleet(getFleet("stale text", NOW), true);
    await tick(999);
    expect(d.get(ID)).toBe("typed here");
    expect(save).not.toHaveBeenCalled();
    await tick(1);
    expect(save).toHaveBeenCalledExactlyOnceWith(ID, "typed here", NOW + 900);
    const listener = vi.fn();
    const off = d.subscribe(ID, listener);
    d.updateFleet(getFleet("edited elsewhere", NOW + 1_000), true);
    expect(d.get(ID)).toBe("edited elsewhere");
    expect(listener).toHaveBeenCalledTimes(1);
    off();
  });

  it("holds newer remote text through IME composition and for one second after input", async () => {
    const save = vi.fn(() => Promise.resolve());
    const d = new SessionDraftStore(save);
    const field = Symbol();
    d.updateFleet(getFleet("old", NOW - 1), true);
    d.composing(ID, field, true);
    d.updateFleet(getFleet("remote", NOW + 100), true);
    await tick(1_500);
    expect(d.get(ID)).toBe("old");
    d.composing(ID, field, false);
    await tick(999);
    expect(d.get(ID)).toBe("old");
    await tick(1);
    expect(d.get(ID)).toBe("remote");

    d.edit(ID, "local");
    d.updateFleet(getFleet("remote while typing", NOW + 2_600), true);
    await tick(999);
    expect(d.get(ID)).toBe("local");
    await tick(1);
    expect(d.get(ID)).toBe("remote while typing");
    expect(save).not.toHaveBeenCalled();
  });

  it("serializes a clear after a pending first write and rejects older text after a tombstone", async () => {
    let finish!: () => void;
    const save = vi.fn((): Promise<void> => Promise.resolve())
      .mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    const d = new SessionDraftStore(save);
    d.updateFleet(getFleet(), true);
    d.edit(ID, "will send");
    await tick(1_000);
    d.edit(ID, "");
    expect(save).toHaveBeenCalledExactlyOnceWith(ID, "will send", NOW);
    finish();
    await tick(0);
    expect(save).toHaveBeenNthCalledWith(2, ID, "", NOW + 1_000);
    d.updateFleet(getFleet("old", NOW), true);
    expect(d.get(ID)).toBe("");
    d.updateFleet(getFleet("", NOW + 2_000), true);
    await tick(1_000);
    d.updateFleet(getFleet("also old", NOW + 1_999), true);
    expect(d.get(ID)).toBe("");
  });

  it("persists offline edits and only pushes them after receiving fresh fleet", async () => {
    const save = vi.fn(() => Promise.resolve());
    const first = new SessionDraftStore(save, STORAGE_KEY);
    first.updateFleet(getFleet("cached", NOW - 1), true);
    first.pause();
    first.edit(ID, "offline");
    await tick(1_000);
    expect(save).not.toHaveBeenCalled();
    const reopened = new SessionDraftStore(save, STORAGE_KEY);
    expect(reopened.get(ID)).toBe("offline");
    await tick(100);
    expect(save).not.toHaveBeenCalled();
    reopened.updateFleet(getFleet("still old", NOW - 1), true);
    await tick(0);
    expect(save).toHaveBeenCalledExactlyOnceWith(ID, "offline", NOW);
    reopened.pause();
    reopened.edit(ID, "another offline edit");
    reopened.updateFleet(getFleet("newer from the hub", NOW + 1_200), true);
    await tick(1_000);
    expect(reopened.get(ID)).toBe("newer from the hub");
    expect(save).toHaveBeenCalledTimes(1);
  });
});
