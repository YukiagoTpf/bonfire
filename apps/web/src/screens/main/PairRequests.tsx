import { createContext, use, useEffect, useState, type ReactNode } from "react";

import { useHub, useTransport } from "@/model/hub";
import { MaybeDoneError } from "@/model/transport";
import type { PairRequestView } from "@/model/types";
import { matchApproveSpace, parseApproveLink, type PairRequestSpace } from "@/net/approveLink";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Notice } from "@/ui/Notice";
import { Sheet } from "@/ui/Sheet";
import { Switch } from "@/ui/Switch";

type Target = { id: string; spaceId?: string; code?: string; request?: PairRequestView } | { error: string };

/** The native host keeps this hook mounted across space changes and passes it to MainScreen. */
export function usePairRequestRoutes({ activeId, spaces = [], selectSpace }: {
  activeId?: string;
  spaces?: readonly PairRequestSpace[];
  selectSpace?: (id: string) => void | Promise<void>;
} = {}) {
  const [target, setTarget] = useState<Target | null>(null);
  return {
    activeId, target, setTarget,
    openPairRequest: (id: string) => {
      if (id.trim()) setTarget({ id, spaceId: activeId });
    },
    openApproveLink: async (text: string) => {
      const link = parseApproveLink(text);
      if (!link) { setTarget({ error: "这个登录链接格式不对" }); return; }
      const match = matchApproveSpace(link, spaces);
      if (!match.space) { setTarget({ error: match.error }); return; }
      const next = { id: link.req, spaceId: match.space.id, code: link.code };
      setTarget(next);
      if (match.space.id === activeId) return;
      try {
        if (!selectSpace) throw new Error();
        await selectSpace(match.space.id);
      } catch {
        setTarget((current) => current === next ? { error: "没能打开这个空间" } : current);
      }
    },
  };
}

export type PairRequestRoutes = ReturnType<typeof usePairRequestRoutes>;
const PairRequestContext = createContext<PairRequestRoutes | null>(null);

export function PairRequestProvider({ routes, children }: { routes: PairRequestRoutes; children: ReactNode }) {
  const local = !routes.target || "error" in routes.target || routes.target.spaceId === routes.activeId;
  return (
    <PairRequestContext value={routes}>
      {children}
      {local && routes.target ? <PairRequestSheet key={"id" in routes.target ? `${routes.target.spaceId}:${routes.target.id}:${routes.target.code}` : routes.target.error} target={routes.target} onClose={() => routes.setTarget(null)} /> : null}
    </PairRequestContext>
  );
}

export function PairRequestCards() {
  const routes = use(PairRequestContext);
  const { hub, pairRequests, now: snapshotTime } = useHub();
  const now = useExpiryClock(pairRequests ?? [], snapshotTime);
  if (!routes || hub.role !== "owner" || !hub.caps.pairRequests || !hub.connected) return null;
  const pending = pairRequests?.filter((request) => !expired(request, now));
  if (!pending?.length) return null;
  return (
    <section aria-label="登录请求" className="flex flex-col gap-2">
      {pending.map((request) => (
        <Card key={request.requestId} accent="waiting" padding="sm" label={`查看 ${request.name} 的登录请求`}
          onOpen={() => routes.setTarget({ id: request.requestId, spaceId: routes.activeId, request })}>
          <p className="text-xs text-secondary">登录请求</p>
          <p className="break-words text-base font-medium">{request.name}</p>
          <p className="break-words text-sm text-secondary">{[deviceSubtitle(request), originText(request)].filter(Boolean).join(" · ")}</p>
        </Card>
      ))}
    </section>
  );
}

export function PairRequestSheet({ target, onClose }: { target: Target; onClose: () => void }) {
  const transport = useTransport();
  const { hub, now: snapshotTime } = useHub();
  const id = "id" in target ? target.id : undefined;
  const code = "id" in target ? target.code : undefined;
  const direct = "id" in target ? target.request : undefined;
  const [retry, setRetry] = useState(0);
  const [lookup, setLookup] = useState<{ attempt: number; request?: PairRequestView; error?: string }>();
  const [limited, setLimited] = useState(false);
  const [busy, setBusy] = useState<"approve" | "deny">();
  const [done, setDone] = useState("");
  const [submitError, setSubmitError] = useState("");
  const [uncertain, setUncertain] = useState(false);
  const result = lookup?.attempt === retry ? lookup : undefined;
  const request = direct ?? result?.request;
  const error = result?.error;
  const now = useExpiryClock(request ? [request] : [], snapshotTime);
  const allowed = hub.connected && hub.role === "owner" && hub.caps.pairRequests === true;

  useEffect(() => {
    if (!id || direct || !allowed) return;
    let current = true;
    void transport.getPairRequest(id).then((reply) => {
      if (!current) return;
      if (code && reply.matchCode !== code) {
        setLookup({ attempt: retry, error: `链接里的核对码（${code}）和 Firelink（${reply.matchCode}）对不上` });
      } else setLookup({ attempt: retry, request: reply });
    }, (reason: unknown) => {
      if (current) setLookup({ attempt: retry, error: message(reason) });
    });
    return () => { current = false; };
  }, [transport, id, code, direct, allowed, retry]);

  const unavailable = "error" in target ? target.error
    : !hub.connected ? "没连上 Firelink，连上后再试"
    : hub.caps.pairRequests === false ? (hub.role === "owner" ? "这个 Firelink 还不支持登录请求" : "只有 owner 设备能批准登录")
    : "";
  const timedOut = Boolean(request && expired(request, now));
  const validCode = Boolean(request && /^\d{4}$/.test(request.matchCode));
  const disabled = !allowed || timedOut || !validCode || Boolean(busy || done) || uncertain;

  async function answer(approve: boolean) {
    if (!request || disabled || expired(request, Date.now())) return;
    setBusy(approve ? "approve" : "deny");
    setSubmitError("");
    try {
      await transport.answerPairRequest(request.requestId, approve, approve && limited);
      setDone(approve ? "已允许登录" : "已拒绝登录");
    } catch (reason) {
      setUncertain(reason instanceof MaybeDoneError);
      setSubmitError(message(reason));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <Sheet open title="登录请求" onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <div className="flex flex-col gap-4">
        {unavailable ? <Notice tone="error">{unavailable}</Notice> : error ? (
          <>
            <Notice tone="error">{error}</Notice>
            <div><Button onClick={() => setRetry((count) => count + 1)}>重新读取</Button></div>
          </>
        ) : !request ? <Notice tone="progress">正在读取登录请求…</Notice> : (
          <>
            <p className="text-sm text-secondary">{hub.name}</p>
            <Card>
              <p className="text-sm text-secondary">核对这 4 位数字和电脑屏幕上显示的一样</p>
              <p className="font-mono text-2xl" aria-label={request.matchCode.split("").join(" ")}>{request.matchCode}</p>
            </Card>
            <div className="flex flex-col gap-1 break-words">
              <p className="font-medium">{request.name}</p>
              <p className="text-sm text-secondary">{deviceSubtitle(request)}</p>
              <p className="text-sm text-secondary">{originText(request)}</p>
            </div>
            {!request.fromMachine ? <Notice tone="warning">只批准你面前这台电脑上的请求</Notice> : null}
            <Switch label="受限设备" description="能查看、回答和发消息。桌面端管理电脑需要关闭此项。" checked={limited} onCheckedChange={setLimited} disabled={disabled} />
            {done ? <Notice tone="done">{done}</Notice> : timedOut ? <Notice tone="warning">这个登录请求已过期</Notice> : !validCode ? <Notice tone="error">Firelink 没有返回有效的核对码</Notice> : null}
            {submitError ? <Notice tone="error">{submitError}</Notice> : null}
            <div className="flex flex-wrap justify-end gap-2">
              {done ? <Button onClick={onClose}>关闭</Button> : <>
                <Button disabled={disabled} busy={busy === "deny"} onClick={() => void answer(false)}>拒绝</Button>
                <Button variant="primary" disabled={disabled} busy={busy === "approve"} onClick={() => void answer(true)}>允许</Button>
              </>}
            </div>
          </>
        )}
      </div>
    </Sheet>
  );
}

function useExpiryClock(requests: readonly PairRequestView[], snapshotTime: number) {
  const [tick, setTick] = useState(Date.now);
  const now = Math.max(tick, snapshotTime);
  const deadline = requests.reduce((next, { expiresAtMs }) => expiresAtMs > now ? Math.min(next, expiresAtMs) : next, Infinity);
  useEffect(() => {
    if (!Number.isFinite(deadline)) return;
    const timer = setTimeout(() => setTick(Date.now()), Math.min(2_147_483_647, Math.max(0, deadline - Date.now())));
    return () => clearTimeout(timer);
  }, [deadline]);
  return now;
}

function expired(request: PairRequestView, now: number) {
  return request.expiresAtMs > 0 && request.expiresAtMs <= now;
}

const OS_LABELS: Record<string, string> = { darwin: "macOS", macos: "macOS", windows: "Windows", linux: "Linux" };

function deviceSubtitle(request: PairRequestView) {
  const key = request.os.toLowerCase();
  const os = Object.hasOwn(OS_LABELS, key) ? OS_LABELS[key] : request.os;
  return [os, request.platform.toLowerCase() === "desktop" ? "桌面端" : request.platform].filter(Boolean).join(" · ");
}

function originText(request: PairRequestView) {
  if (request.fromMachine) return request.machineName ? `来自已连接的电脑 ${request.machineName}` : "来自已连接的电脑";
  return request.remoteIp ? `来自 ${request.remoteIp}` : "来自网络请求";
}

function message(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}
