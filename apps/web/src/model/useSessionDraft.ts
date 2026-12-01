import { useCallback, useEffect, useState, useSyncExternalStore } from "react";

import { useSpaceDraft } from "@/spaces";

import type { Transport } from "./transport";

export function useSessionDraft(transport: Transport, sessionId: string, legacyKey: string) {
  const drafts = transport.drafts;
  const [legacy, setLegacy] = useSpaceDraft(legacyKey);
  const [token] = useState(() => Symbol("composer"));
  const subscribe = useCallback((listener: () => void) => drafts?.subscribe(sessionId, listener) ?? (() => undefined), [drafts, sessionId]);
  const get = useCallback(() => drafts?.get(sessionId), [drafts, sessionId]);
  const text = useSyncExternalStore(subscribe, get, get) ?? legacy;
  const edit = useCallback((next: string | ((current: string) => string)) => {
    if (drafts) drafts.edit(sessionId, next);
    else setLegacy(next);
  }, [drafts, sessionId, setLegacy]);
  const composing = useCallback((active: boolean) => drafts?.composing(sessionId, token, active), [drafts, sessionId, token]);

  useEffect(() => {
    if (!drafts || !legacy) return;
    if (drafts.get(sessionId) === undefined) drafts.edit(sessionId, legacy);
    setLegacy("");
  }, [drafts, legacy, sessionId, setLegacy]);
  useEffect(() => () => composing(false), [composing]);

  return [text, edit, composing] as const;
}
