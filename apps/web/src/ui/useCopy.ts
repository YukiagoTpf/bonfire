import { useEffect, useRef, useState } from "react";

import { copyText } from "@/lib/clipboard";
import { AlertIcon, CopyIcon } from "./icons";
import { useAnnounce } from "./LiveRegion";

export const COPY_FAILED = "没复制成，可手动选中复制";
type CopyState = "idle" | "copied" | "failed";

export function copyIconProps(state: CopyState, label: string, copiedLabel = "已复制") {
  return {
    label: state === "failed" ? COPY_FAILED : state === "copied" ? copiedLabel : label,
    icon: state === "failed" ? AlertIcon : CopyIcon,
    className: state === "failed" ? "[&_svg]:text-danger" : undefined,
    done: state === "copied",
  };
}

export function useCopy() {
  const [state, setState] = useState<CopyState>("idle");
  const attempt = useRef(0);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const announce = useAnnounce();

  useEffect(() => () => {
    attempt.current++;
    clearTimeout(timer.current);
  }, []);

  async function copy(text: string, copiedLabel = "已复制") {
    const current = ++attempt.current;
    clearTimeout(timer.current);
    setState("idle");
    const copied = await copyText(text);
    if (attempt.current !== current) return;
    setState(copied ? "copied" : "failed");
    announce(copied ? copiedLabel : COPY_FAILED);
    timer.current = setTimeout(() => setState("idle"), 1500);
  }

  return { state, copy };
}
