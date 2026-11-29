import { useState, type ReactNode } from "react";

import { useAccount } from "@/model/account";
import { useHub } from "@/model/hub";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { AddIcon, BackIcon, ComputerIcon, HomeRulesIcon, TerminalIcon, type Icon } from "@/ui/icons";
import { IconButton } from "@/ui/IconButton";
import { ListRow } from "@/ui/ListRow";
import { Notice } from "@/ui/Notice";

/** Small icon badge for sidebar and management list rows. */
export function Glyph({ icon: IconGlyph }: { icon: Icon }) {
  return (
    <span aria-hidden className="flex size-6 items-center justify-center rounded-lg bg-surface-sunken text-secondary">
      <IconGlyph className="size-3.5" />
    </span>
  );
}

/** A page pushed over the strip (or inside desktop settings): back, its title, its content scrolling. */
export function SubPage({ title, onBack, short, children }: { title: string; onBack: () => void; short: boolean; children: ReactNode }) {
  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className={short ? "flex min-h-12 items-center gap-2 border-b border-border bg-surface px-2 py-1" : "flex min-h-14 items-center gap-2 border-b border-border bg-surface px-2 py-2"}>
        <IconButton icon={BackIcon} label="返回" onClick={onBack} />
        <h1 className="min-w-0 flex-1 truncate text-base font-medium text-text">{title}</h1>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto px-3 pt-3 pb-6">{children}</div>
    </div>
  );
}

const MANAGE: ReadonlyArray<{ title: string; icon: Icon }> = [
  { title: "自己开一个会话", icon: TerminalIcon },
  { title: "Agents 规则", icon: HomeRulesIcon },
  { title: "添加电脑", icon: ComputerIcon },
  { title: "添加设备", icon: AddIcon },
];

/** 管理: the rows the apps have there; the demo has none of their pages yet, and says so. */
export function ManagePage({ onBack, short }: { onBack: () => void; short: boolean }) {
  const [said, setSaid] = useState<string | null>(null);
  return (
    <SubPage title="管理" onBack={onBack} short={short}>
      <div className="flex flex-col gap-2">
        <Card padding="none">
          <ul className="divide-y divide-border">
            {MANAGE.map((item) => (
              <li key={item.title}>
                <ListRow avatar={<Glyph icon={item.icon} />} title={item.title} chevron label={item.title} onOpen={() => setSaid(item.title)} />
              </li>
            ))}
          </ul>
        </Card>
        {said ? (
          <Notice key={said} tone="info" onDismiss={() => setSaid(null)}>
            {`演示里还没有「${said}」这一页`}
          </Notice>
        ) : null}
        <RemoveFirelink />
      </div>
    </SubPage>
  );
}

/**
 * The web app's sign-out: revokes this browser on the Firelink and goes
 * back to pairing. Last on the page, red, asked first (ui-guidelines 1.5,
 * 6.1); a failure says so under it (5.10). Only where the app is paired.
 */
function RemoveFirelink() {
  const account = useAccount();
  const hub = useHub();
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!account) return null;
  return (
    <div className="mt-4 flex flex-col items-start gap-2">
      <Button variant="danger" onClick={() => setAsking(true)}>
        移除这个 Firelink
      </Button>
      {error ? (
        <Notice tone="error" onDismiss={() => setError(null)}>
          {`没移除成：${error}`}
        </Notice>
      ) : null}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={`从这个浏览器移除 ${hub.hub.name}？`}
        description="这个浏览器上的配对会失效，再用要重新配对。电脑和别的设备不受影响。"
        confirmLabel="移除"
        onConfirm={() =>
          account.signOut().catch((e: unknown) => {
            setError(e instanceof Error ? e.message : String(e));
          })
        }
      />
    </div>
  );
}
