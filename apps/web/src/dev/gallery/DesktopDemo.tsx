import { useRef, useState } from "react";

import type { DesktopBridge, LocalStatus, SignInResult } from "@/desktop/bridge";
import { DesktopFrame, DesktopSheet, type DesktopPlatform } from "@/desktop/DesktopFrame";
import LocalPanel from "@/desktop/LocalPanel";
import { PairForm } from "@/desktop/PairForm";
import { MainScreen } from "@/screens/main/MainScreen";
import { SpaceSwitcher, SpaceSwitcherInToolbar, type SpaceSwitcherEntry } from "@/spaces/SpaceSwitcher";
import { CloseIcon } from "@/ui/icons";

import { SCENARIOS } from "../fixtures/scenarios";
import { Demo } from "./Demo";
import qr from "./desktop-review-qr.png";
import "./desktop-demo.css";

type SignInState = "address" | "requesting" | "waiting" | "approved" | "denied" | "expired" | "retry" | "code";
type Panel = "add" | "local";

export const reviewPairTarget = { address: "https://hub.example.com", pin: "" };
export const reviewLocal: LocalStatus = {
  state: "running", machineId: "m-1", version: "0.4.0", installed: true, running: true, ipcReachable: true, busy: false, action: null,
};
const unpairedLocal: LocalStatus = {
  state: "stopped", version: "0.4.0", installed: true, running: false, ipcReachable: false, busy: false, action: "start",
};
const personal: SpaceSwitcherEntry = { id: "personal", name: "个人空间", icon: "laptop", color: "blue", hasWaiting: false };
const company: SpaceSwitcherEntry = { id: "company", name: "团队空间", icon: "work", color: "teal", hasWaiting: true };

export function createDesktopReviewBridge(state: SignInState, gates?: { request: Promise<void>; approval: Promise<SignInResult> }):
  Pick<DesktopBridge, "startSignIn" | "waitForSignIn" | "cancelSignIn" | "pair" | "localAction" | "switchSpace"> {
  let requests = 0;
  const pending = new Promise<never>(() => {});
  return {
    async startSignIn() {
      ++requests;
      await gates?.request;
      if (state === "requesting") return pending;
      if (state === "retry" && requests === 1) throw new Error("这台电脑上的 Bonfire 没连上 Firelink，请重新申请");
      if (state === "code") return null;
      return { id: `review-${requests}`, code: "3817", qr, expiresAt: Date.now() + 300_000 };
    },
    async waitForSignIn() {
      if (gates) return gates.approval;
      if (requests === 1 && (state === "approved" || state === "denied" || state === "expired")) return state;
      return pending;
    },
    async cancelSignIn() {},
    async pair() {},
    async localAction() {},
    async switchSpace() {},
  };
}

function ReviewWindowControls({ platform }: { platform: DesktopPlatform }) {
  if (platform === "mac") return <span data-review-window-buttons="mac" aria-hidden><i /><i /><i /></span>;
  return <span data-review-window-buttons="windows" aria-hidden>
    <span><i data-review-minimize="" /></span>
    <span><i data-review-maximize="" /></span>
    <span><CloseIcon className="size-4" /></span>
  </span>;
}

export function DesktopDemo({ platform = "mac", paired = false, panel, signIn = "address" }: {
  platform?: DesktopPlatform;
  paired?: boolean;
  panel?: Panel;
  signIn?: SignInState;
}) {
  const [open, setOpen] = useState<Panel | null>(panel ?? null);
  const [bridge] = useState(() => createDesktopReviewBridge(signIn));
  const [snapshot] = useState(() => SCENARIOS.default.snapshot());
  const [active, setActive] = useState(personal);
  const [session, setSession] = useState<string>();
  const add = useRef<HTMLButtonElement>(null);
  const local = useRef<HTMLButtonElement>(null);
  const switcher = paired && (
    <SpaceSwitcher variant="toolbar" snapshot={{ active, visible: [personal, company] }}
      onSelect={(id) => setActive(id === company.id ? company : personal)}
      onAdd={() => setOpen("add")} addRef={add} />
  );
  return (
    <div data-desktop-review="">
      <DesktopFrame platform={platform} windowControls={<ReviewWindowControls platform={platform} />}
        switcher={switcher} localRef={local} onLocal={() => setOpen("local")}>
        {paired ? (
          <SpaceSwitcherInToolbar value>
            <Demo scenario={SCENARIOS.default}>
              <MainScreen key={session ?? active.id} initial={session ? { page: "agents", session } : undefined} />
            </Demo>
          </SpaceSwitcherInToolbar>
        ) : (
          <main data-desktop-pair-area="" className="bg-bg p-6">
            <PairForm bridge={bridge} local={signIn === "address" ? undefined : reviewPairTarget} />
          </main>
        )}
        <DesktopSheet open={open === "add"} title="添加 Firelink" finalFocus={add} onOpenChange={(next) => {
          if (!next) {
            void bridge.cancelSignIn();
            setOpen(null);
          }
        }}>
          <PairForm bridge={bridge} inSheet />
        </DesktopSheet>
        <LocalPanel open={open === "local"} bridge={bridge} local={paired ? reviewLocal : unpairedLocal}
          snapshot={paired ? snapshot : undefined} machineId={paired ? reviewLocal.machineId : undefined}
          finalFocus={local} close={() => setOpen(null)} openSession={(id) => { setSession(id); setOpen(null); }} />
      </DesktopFrame>
    </div>
  );
}
