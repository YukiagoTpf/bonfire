import type { SessionView } from "@/model/types";
import { Disclosure } from "@/ui/Disclosure";

import { nameOf } from "./layoutH/names";

const HIDDEN_HELP = "在电脑上的 herdr 里打开它们；同一个文件夹里只开一个 Codex 就能认出来。";

/**
 * Quiet machine-page disclosure for sessions whose herdr pane cannot be verified
 * (PANE_UNVERIFIED). Lists their titles and one sentence of help, with no action buttons.
 */
export function HiddenSessionsLine({ sessions }: { sessions: readonly SessionView[] }) {
  if (sessions.length === 0) return null;
  return (
    <div data-hidden-sessions={sessions.length} className="px-1">
      <Disclosure
        summary={
          <span className="tabular-nums">{`${sessions.length} 个会话认不出窗格，已隐藏`}</span>
        }
      >
        <div className="mt-1.5 flex flex-col gap-2 pl-4 text-xs text-secondary">
          <ul aria-label="已隐藏的会话" className="flex flex-col gap-1">
            {sessions.map((s) => (
              <li key={s.id} className="truncate text-text">
                {nameOf(s) || "未命名会话"}
              </li>
            ))}
          </ul>
          <p className="text-tertiary">{HIDDEN_HELP}</p>
        </div>
      </Disclosure>
    </div>
  );
}
