import { useLayoutEffect, useRef, type KeyboardEvent } from "react";

import type { EnterKey } from "./enterToSend";

// WebKit can deliver compositionend before the keydown that caused it.
const COMMIT_GRACE_MS = 100;

export function useComposerComposition(value: string, onCompositionChange?: (active: boolean) => void) {
  const state = useRef({
    active: false,
    endedAt: -Infinity,
    imeKey: null as { code: string; timeStamp: number } | null,
    renderedValue: value,
    editedValue: undefined as string | undefined,
  }).current;

  const setActive = (active: boolean) => {
    if (active === state.active) return;
    state.active = active;
    onCompositionChange?.(active);
  };
  const clearCommit = () => {
    state.endedAt = -Infinity;
    state.imeKey = null;
  };
  const reset = () => {
    clearCommit();
    setActive(false);
  };

  useLayoutEffect(() => {
    const edited = state.editedValue;
    state.editedValue = undefined;
    if (value === state.renderedValue) return;
    state.renderedValue = value;
    // A controlled echo of this field's own input is part of composition.
    if (value !== edited) reset();
  });

  const markEdit = (text: string) => {
    state.editedValue = text;
  };

  const keyDown = (event: KeyboardEvent, altKey = event.altKey): EnterKey => {
    const native = event.nativeEvent;
    // 229 (ProcessKey) can precede compositionstart, with isComposing false.
    const processKey = native.keyCode === 229;
    if (native.isComposing === false && !processKey) setActive(false);
    const composing = native.isComposing || processKey || state.active;
    const afterCommit = performance.now() - state.endedAt <= COMMIT_GRACE_MS;
    if (composing) {
      state.imeKey = { code: event.code, timeStamp: native.timeStamp };
    } else {
      clearCommit();
      // The editor has already committed. Don't let its Enter insert a newline.
      if (afterCommit && event.key === "Enter" && !event.shiftKey) event.preventDefault();
    }
    return { key: event.key, shiftKey: event.shiftKey, altKey, composing: composing || afterCommit };
  };

  return {
    markEdit,
    keyDown,
    handlers: {
      onCompositionStart: () => {
        clearCommit();
        setActive(true);
      },
      onCompositionEnd: () => {
        if (state.active || state.imeKey) state.endedAt = performance.now();
        setActive(false);
      },
      onBlur: reset,
      onKeyUp: (event: KeyboardEvent) => {
        if (state.imeKey?.code !== event.code) return;
        // Chromium on macOS may emit a synthetic keyup with the original
        // keydown timestamp before replaying that key after compositionend.
        if (state.imeKey.timeStamp !== event.nativeEvent.timeStamp) clearCommit();
      },
    },
  };
}
