import { useEffect, useRef, useState, type ReactNode } from "react";

import { modelName } from "@/model/format";
import { useTransport } from "@/model/hub";
import { failureText, type ModelOption } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { permissionModeName } from "@/model/words";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { MenuChoices, MenuItem, MenuLabel, MenuSeparator } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Pill } from "@/ui/Pill";

const WAIT_NOTE = "这一轮做完再换";

/** Permission modes that let everything through (ui-guidelines 4.1). */
export const DANGEROUS_MODES = new Set(["auto", "full access", "bypassPermissions"]);

/** What the effort reads as: the agent's level, else 「默认」 when the model has levels to pick (design-system 6). */
export function effortText(session: Session): string {
  if (session.effort) return session.effort;
  return session.efforts.length > 0 ? "默认" : "";
}

/** The agent's own default permission mode: the first the adapter lists. */
export function isDefaultPermission(session: Session): boolean {
  const modes = session.caps.permissionModes;
  return !session.permissionMode || modes.length === 0 || session.permissionMode === modes[0];
}

/**
 * The session's model pill (docs/protocol.md §8.3, design-system 6): reads
 * 「Opus 5.5 · xhigh」 and opens the model, effort and permission columns
 * side by side (narrow screens stack them), the way agent GUIs put the
 * reasoning level with the model.
 * - Loads models via ListModels ONLY when the user opens the menu (never on session open).
 * - Uses calm text while loading (no continuous Spinner beside the turn's OrbitSpinner, design-system 2.3).
 * - Confirms before relaunching into a gateway model (ui-guidelines 6.1).
 * - Effort with no level set reads 「默认」; the levels stay pickable.
 * - While the agent works, model and effort are greyed with 「这一轮做完再换」; permission still changes.
 */
export function SessionModelPill({
  session,
  working,
  onPick,
  onEffort,
  onPermission,
}: {
  session: Session;
  working: boolean;
  onPick: (value: string, relaunch: boolean) => Promise<void>;
  onEffort?: (value: string) => void;
  onPermission?: (value: string) => void;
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

  const caps = session.caps;
  const canSwitch = caps.liveModelSwitch;
  const effort = effortText(session);
  const effortColumn = caps.liveEffortSwitch && session.efforts.length > 0 && onEffort !== undefined;
  const permissionColumn = caps.livePermissionSwitch && caps.permissionModes.length > 0 && Boolean(session.permissionMode) && onPermission !== undefined;

  const load = async () => {
    if (!canSwitch) return;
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

  if (!canSwitch && !session.model && !effortColumn && !permissionColumn) return null;

  const live = models.filter((m) => !m.relaunch);
  const more = models.filter((m) => m.relaunch);
  const current =
    live.find((m) => m.current || (Boolean(session.model) && (m.value === session.model || m.value.endsWith(`/${session.model}`))))?.value ??
    session.model;

  const modelColumn: ReactNode = !canSwitch ? (
    <>
      <MenuLabel>模型</MenuLabel>
      <div className="px-2 pb-1.5 text-sm text-secondary">{modelName(session.model)}</div>
    </>
  ) : status === "error" ? (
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
            disabled={working}
            note={working ? WAIT_NOTE : undefined}
          />
        ) : null}
        {more.length > 0 ? (
          <>
            {live.length > 0 ? <MenuSeparator /> : null}
            <MenuLabel>重开会话才能用</MenuLabel>
            {more.map((m) => (
              <MenuItem key={m.value} detail={m.description} disabled={working} onSelect={() => setRelaunching(m)}>
                {modelName(m.value)}
              </MenuItem>
            ))}
          </>
        ) : null}
      </>
    )
  ) : (
    <output className="flex min-h-12 items-center px-2 py-2 text-xs text-secondary">正在读模型列表…</output>
  );

  const columns: ReactNode[] = [
    <section key="model" data-pill-column="model" className="min-w-0 sm:min-w-44">
      {modelColumn}
    </section>,
  ];
  if (effortColumn) {
    columns.push(
      <section key="effort" data-pill-column="effort" className="min-w-0 sm:min-w-28">
        <MenuChoices
          label="思考强度"
          value={session.effort ?? ""}
          options={session.efforts.map((m) => ({ value: m, label: m }))}
          onChange={(value) => onEffort?.(value)}
          disabled={working}
          note={working ? WAIT_NOTE : undefined}
        />
      </section>,
    );
  }
  if (permissionColumn) {
    columns.push(
      <section key="permission" data-pill-column="permission" className="min-w-0 sm:min-w-36">
        <MenuChoices
          label="权限模式"
          value={session.permissionMode ?? ""}
          options={caps.permissionModes.map((m) => ({ value: m, label: permissionModeName(m), warning: DANGEROUS_MODES.has(m) }))}
          onChange={(value) => onPermission?.(value)}
        />
      </section>,
    );
  }

  const text = [modelName(session.model) || "模型", effort].filter(Boolean).join(" · ");
  return (
    <>
      <Pill
        label={effort ? "模型和思考强度" : "模型"}
        // While it works the model and effort wait for the turn; permission still changes (it always could).
        disabled={working && columns.length === 1}
        wide={columns.length > 1}
        onOpenChange={(open) => {
          if (open) void load();
        }}
        menu={
          columns.length > 1 ? (
            <div className="flex flex-col gap-1 sm:flex-row sm:items-start sm:gap-0 sm:divide-x sm:divide-border [&>section]:sm:px-1 [&>section:first-child]:sm:pl-0 [&>section:last-child]:sm:pr-0">
              {columns}
            </div>
          ) : (
            modelColumn
          )
        }
      >
        {text}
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
