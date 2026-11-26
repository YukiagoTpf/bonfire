import { useEffect, useState } from "react";

import { middleTruncate } from "@/model/format";
import { useHub, useTransport } from "@/model/hub";
import { keeperState } from "@/model/selectors";
import { Button } from "@/ui/Button";
import { Composer } from "@/ui/Composer";
import { ExpandIcon } from "@/ui/icons";
import { Menu, MenuItem, MenuLabel } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";

import type { OpenSession } from "../parts";
import { dispatchTargets, recentProject } from "./data";

/** The toast after a send stays this long: it carries 「查看 ›」, which needs a moment to reach (5.10 says about 2 s for a bare 「done」). */
const TOAST_MS = 4000;

/** Keys for the toast, so the same words twice still start their timer again. */
let toastSeq = 0;
const nextKey = () => ++toastSeq;

type Toast = { key: number; tone: "done" | "info" | "error"; text: string; keeperId?: string };

/**
 * 「跟 Keeper 说」, always at the foot of layout F's home (19-agy M2): a
 * chip with the project on the left, the most recently active one by
 * default, and one line to its Keeper. Sending stays here: the line
 * clears and a note says 「已发给 acme-api Keeper · 查看 ›」 (agy note 6);
 * the Keeper's page opens only from that note. Its send button is the
 * page's one solid button (ui-guidelines 1.6).
 */
export function QuickDispatch({ onOpen }: { onOpen: OpenSession }) {
  const hub = useHub();
  const transport = useTransport();
  const targets = dispatchTargets(hub);
  const [project, setProject] = useState(() => recentProject(hub));
  const [draft, setDraft] = useState("");
  const [toast, setToast] = useState<Toast | null>(null);
  useEffect(() => {
    if (!toast || toast.tone === "error") return;
    const timer = setTimeout(() => setToast(null), TOAST_MS);
    return () => clearTimeout(timer);
  }, [toast]);

  const target = targets.find((t) => t.project === project) ?? targets[0];
  if (!target) return null;
  const name = `${target.project} Keeper`;

  const send = (text: string) => {
    if (!target.keeper) {
      // The fake Firelink cannot open a Keeper yet: say so rather than pretend (ui-build brief).
      setDraft(text);
      setToast({ key: nextKey(), tone: "info", text: `${target.project} 还没有 Keeper；演示里还开不了新的，话没发出去` });
      return;
    }
    const keeperId = target.keeper.id;
    transport.askKeeper(target.project, text).then(
      () => setToast({ key: nextKey(), tone: "done", text: `已发给 ${name} · 查看`, keeperId }),
      (e: unknown) => {
        setDraft(text);
        setToast({ key: nextKey(), tone: "error", text: `没发给 ${name}：${e instanceof Error ? e.message : String(e)}` });
      },
    );
  };

  return (
    <div className="flex flex-col gap-2 border-t border-border bg-bg px-3 pt-2 pb-3">
      {toast ? (
        <Notice
          key={toast.key}
          tone={toast.tone}
          onDismiss={toast.tone === "error" ? () => setToast(null) : undefined}
          onOpen={toast.keeperId ? () => onOpen(toast.keeperId ?? "") : undefined}
        >
          {toast.text}
        </Notice>
      ) : null}
      {/* With large text the line wraps under the chip rather than being squeezed (3.5): its minimum is in rem. */}
      <div className="flex min-w-0 flex-wrap items-end gap-2">
        <div className="shrink-0 pb-1.5">
          <Menu
            align="start"
            side="top"
            trigger={
              <Button size="sm" aria-label={`跟哪个项目的 Keeper 说，现在是 ${target.project}`}>
                {middleTruncate(target.project, 14)}
                <ExpandIcon aria-hidden />
              </Button>
            }
          >
            <MenuLabel>跟哪个项目的 Keeper 说</MenuLabel>
            {/* Items, not radio choices: picking one closes the menu, back to the line. The current one says so in words. */}
            {targets.map((t) => (
              <MenuItem
                key={t.project}
                detail={`${t.project === target.project ? "当前 · " : ""}${t.keeper ? `${t.machine} · ${keeperState(hub, t.keeper).text}` : `还没有 Keeper，会在 ${t.machine} 上开一个`}`}
                onSelect={() => setProject(t.project)}
              >
                {t.project}
              </MenuItem>
            ))}
          </Menu>
        </div>
        <div className="min-w-0 shrink grow basis-48">
          <Composer value={draft} onChange={setDraft} placeholder={`跟 ${name} 说`} sendLabel={`发给 ${name}`} onSend={(text) => send(text)} />
        </div>
      </div>
    </div>
  );
}
