import { useState } from "react";

import { codeOf, pair, PairError, type Pairing } from "@/net/pairing";
import { BonfireMark } from "@/ui/BonfireMark";
import { PastePairingIcon } from "@/ui/icons";
import { LineInput } from "@/ui/LineInput";
import { Notice } from "@/ui/Notice";

/**
 * The first page, before this browser is paired (docs/web-ui.md 8): the
 * code from `firelink kindle device <name>` on the server, or the link it
 * prints. `said`: why it is back here (turned away by the hub).
 */
export function PairScreen({ said, onPaired }: { said?: string; onPaired: (pairing: Pairing) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = (text: string) => {
    if (busy) return;
    const code = codeOf(text);
    setBusy(true);
    setError(null);
    pair(code)
      .then(onPaired)
      .catch((e: unknown) => setError(e instanceof PairError ? e.message : "没配对成，再试一次"))
      .finally(() => setBusy(false));
  };

  return (
    <main className="flex min-h-dvh items-start justify-center bg-bg px-4 py-8">
      <div className="flex w-full max-w-md flex-col gap-4">
        <div className="flex items-center gap-2">
          <BonfireMark />
          <h1 className="text-lg font-medium text-text">连上 Firelink</h1>
        </div>
        <p className="text-sm text-secondary">
          在装 Firelink 的服务器上运行 <code className="font-mono text-text">firelink kindle device 名字</code>，把打出来的配对码或链接贴到这里。
        </p>
        {said ? <Notice tone="warning">{said}</Notice> : null}
        <LineInput
          leadingIcon={PastePairingIcon}
          placeholder="配对码或配对链接"
          sendLabel="配对这个浏览器"
          onSend={submit}
          clearOnSend={false}
          focusOnMount
        />
        {busy ? <Notice tone="progress">正在配对</Notice> : null}
        {error ? (
          <Notice tone="error" onDismiss={() => setError(null)}>
            {error}
          </Notice>
        ) : null}
      </div>
    </main>
  );
}
