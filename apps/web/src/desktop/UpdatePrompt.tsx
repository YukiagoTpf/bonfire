import { useState } from "react";

import { Button } from "@/ui/Button";
import { UpdateIcon } from "@/ui/icons";

import type { DesktopUpdate } from "./bridge";

/**
 * 「新版本 build N 已就绪 · 重启更新」 in the title bar once the shell has a
 * verified build waiting (docs/desktop.md section 3). The click is the only
 * thing that restarts an open window; narrow windows keep just the verb.
 */
export function UpdatePrompt({ update, apply, failed }: {
  update: DesktopUpdate;
  apply: () => Promise<boolean>;
  failed: () => void;
}) {
  const [asked, setAsked] = useState(false);
  const label = `新版本 build ${update.build} 已就绪 · 重启更新`;
  return (
    <Button
      data-desktop-update=""
      size="sm"
      variant="secondary"
      shape="pill"
      aria-label={label}
      busy={update.applying || asked}
      onClick={() => {
        setAsked(true);
        // On success the shell quits; until then state keeps the prompt busy.
        void apply().catch(() => false).then((started) => {
          setAsked(false);
          if (!started) failed();
        });
      }}
    >
      <UpdateIcon aria-hidden />
      <span data-desktop-update-detail="">新版本 build {update.build} 已就绪 ·</span>
      重启更新
    </Button>
  );
}
