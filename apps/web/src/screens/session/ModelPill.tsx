import { useEffect, useRef, useState } from "react";

import { modelName } from "@/model/format";
import { useTransport } from "@/model/hub";
import { failureText, type ModelOption } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { MenuChoices, MenuItem, MenuLabel, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Pill } from "@/ui/Pill";

/**
 * The session model pill (docs/protocol.md §8.3, design-system 6):
 * - Loads models via ListModels ONLY when the user opens the menu (never on session open).
 * - Uses calm text while loading (no continuous Spinner beside the turn's OrbitSpinner, design-system 2.3).
 * - Confirms before relaunching into a gateway model (ui-guidelines 6.1).
 */
export function SessionModelPill({
  session,
  working,
  onPick,
}: {
  session: Session;
  working: boolean;
  onPick: (value: string, relaunch: boolean) => Promise<void>;
}) {
  const transport = useTransport();
  const [status, setStatus] = useState<"idle" | "loading" | "ready" | "error">("idle");
  const [models, setModels] = useState<ModelOption[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [relaunching, setRelaunching] = useState<ModelOption | null>(null);
  const reqId = useRef(0);

  useEffect(
    () => () => {
      reqId.current++;
    },
    [],
  );

  const load = async () => {
    const id = ++reqId.current;
    setStatus("loading");
    setError(null);
    try {
      const list = await transport.listModels(session.id);
      if (reqId.current !== id) return;
      setModels(list);
      setStatus("ready");
    } catch (e) {
      if (reqId.current !== id) return;
      setError(failureText("没读到模型列表", e));
      setStatus("error");
    }
  };

  const canSwitch = session.caps.liveModelSwitch;
  if (!canSwitch && !session.model) return null;

  const live = models.filter((m) => !m.relaunch);
  const more = models.filter((m) => m.relaunch);
  const current =
    live.find((m) => m.current || (Boolean(session.model) && (m.value === session.model || m.value.endsWith(`/${session.model}`))))?.value ??
    session.model;

  const menu = canSwitch ? (
    status === "error" ? (
      <div className="p-1">
        <Notice tone="error" onRetry={() => void load()} retryLabel="重试读模型列表">
          {error}
        </Notice>
      </div>
    ) : status === "ready" ? (
      models.length === 0 ? (
        <div className="flex min-h-12 items-center px-2 py-2 text-xs text-secondary">没有可换的模型</div>
      ) : (
        <>
          {live.length > 0 ? (
            <MenuChoices
              label="模型"
              value={current}
              options={live.map((m) => ({ value: m.value, label: modelName(m.value), detail: m.description }))}
              onChange={(value) => void onPick(value, false)}
            />
          ) : null}
          {more.length > 0 ? (
            <>
              {live.length > 0 ? <MenuSeparator /> : null}
              <MenuLabel>重开会话才能用</MenuLabel>
              {more.map((m) => (
                <MenuItem key={m.value} detail={m.description} onSelect={() => setRelaunching(m)}>
                  {modelName(m.value)}
                </MenuItem>
              ))}
            </>
          ) : null}
        </>
      )
    ) : (
      <output className="flex min-h-12 items-center px-2 py-2 text-xs text-secondary">
        正在读模型列表…
      </output>
    )
  ) : undefined;

  return (
    <>
      <Pill
        label="模型"
        disabled={working}
        onOpenChange={(open) => {
          if (open) void load();
        }}
        menu={menu}
      >
        {modelName(session.model) || "模型"}
      </Pill>
      <ConfirmDialog
        open={relaunching !== null}
        onOpenChange={(open) => {
          if (!open) setRelaunching(null);
        }}
        title={relaunching ? `重开会话换成 ${modelName(relaunching.value)}？` : ""}
        description="agent 先退出，再带着这个模型接着这段对话。"
        confirmLabel="重开"
        onConfirm={() => (relaunching ? onPick(relaunching.value, true) : undefined)}
      />
    </>
  );
}
