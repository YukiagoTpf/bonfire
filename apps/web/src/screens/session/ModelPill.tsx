import { useEffect, useRef, useState } from "react";

import { modelName } from "@/model/format";
import { useTransport } from "@/model/hub";
import { failureText, type ModelOption } from "@/model/transport";
import type { SessionView as Session } from "@/model/types";
import { permissionModeName } from "@/model/words";
import { cn } from "@/ui/cn";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { DoneIcon, ExpandIcon } from "@/ui/icons";
import { MenuChoices } from "@/ui/Menu";
import { Notice } from "@/ui/Notice";
import { Pill } from "@/ui/Pill";
import { Popover } from "@/ui/Popover";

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

const triggerBase =
  "relative inline-flex h-ctl-sm max-w-48 shrink-0 cursor-pointer items-center gap-1 rounded-full px-2 text-sm text-secondary whitespace-nowrap select-none outline-none transition-colors duration-fast ease-out hover:bg-hover hover:text-text focus-visible:ring-2 focus-visible:ring-focus/45 focus-visible:ring-offset-1 focus-visible:ring-offset-bg disabled:cursor-not-allowed";

const choiceRow =
  "flex min-h-ctl-md w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-sm outline-none transition-colors duration-instant hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus/45";

/**
 * The session's model pill (docs/protocol.md §8.3, design-system 6, layout 13.5):
 * reads 「Opus 5.5 · high」 and opens model, effort and permission columns side by side
 * inside a persistent Popover so users can adjust multiple columns without reopening.
 * - Loads models via ListModels ONLY when opened (never on session mount).
 * - Uses calm text while loading (no continuous Spinner beside the turn's OrbitSpinner).
 * - Confirms before relaunching into a gateway model (ui-guidelines 6.1).
 * - While working, model and effort are disabled with a single full-width bottom note
 *   「这一轮做完再换」 (never distorting column widths); permission remains active.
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
  const [open, setOpen] = useState(false);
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
  const permissionColumn =
    caps.livePermissionSwitch &&
    caps.permissionModes.length > 0 &&
    Boolean(session.permissionMode) &&
    onPermission !== undefined;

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
    live.find(
      (m) => m.current || (Boolean(session.model) && (m.value === session.model || m.value.endsWith(`/${session.model}`))),
    )?.value ?? session.model;

  const columnCount = 1 + (effortColumn ? 1 : 0) + (permissionColumn ? 1 : 0);
  const triggerDisabled = working && columnCount === 1 && !permissionColumn;
  const text = [modelName(session.model) || "模型", effort].filter(Boolean).join(" · ");
  const ariaBase = effort ? "模型和思考强度" : "模型";
  const showBusyNote = working && (canSwitch || effortColumn);

  return (
    <>
      <Popover
        open={open}
        onOpenChange={(next) => {
          setOpen(next);
          if (next) void load();
        }}
        side="top"
        align="start"
        ariaLabel="模型、思考强度、权限模式"
        className={columnCount > 1 ? "w-auto max-w-2xl" : "w-60"}
        trigger={
          <button
            type="button"
            disabled={triggerDisabled}
            data-session-model-pill=""
            aria-label={`换${ariaBase}，现在是 ${text}`}
            className={cn(triggerBase, triggerDisabled && "text-disabled hover:bg-transparent hover:text-disabled")}
          >
            <span className="truncate">{text}</span>
            <ExpandIcon aria-hidden className="size-3.5 shrink-0 text-tertiary" />
          </button>
        }
      >
        <div className="-m-2 flex flex-col gap-2">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
            <section data-pill-column="model" aria-label="模型" className="min-w-44">
              <h3 className="px-2 pb-1 text-xs font-medium text-secondary">模型</h3>
              {!canSwitch ? (
                <p className="px-2 py-1 text-sm text-secondary">{modelName(session.model)}</p>
              ) : status === "error" ? (
                <div className="p-1">
                  <Notice tone="error" onRetry={() => void load()} retryLabel="重试读模型列表">
                    {error}
                  </Notice>
                </div>
              ) : status === "ready" ? (
                models.length === 0 ? (
                  <p className="flex min-h-12 items-center px-2 py-2 text-xs text-secondary">没有可换的模型</p>
                ) : (
                  <div className="flex flex-col gap-1">
                    {live.length > 0 ? (
                      <ul className="flex flex-col gap-0.5">
                        {live.map((m) => {
                          const selected = m.value === current;
                          return (
                            <li key={m.value}>
                              <button
                                type="button"
                                disabled={working}
                                data-model-option={m.value}
                                onClick={() => void onPick(m.value, false)}
                                className={cn(
                                  choiceRow,
                                  working ? "cursor-not-allowed text-disabled hover:bg-transparent" : "text-text",
                                  selected && "bg-selected font-medium",
                                )}
                              >
                                <span className="flex min-w-0 flex-1 flex-col">
                                  <span className="truncate">{modelName(m.value)}</span>
                                  {m.description ? (
                                    <span className="truncate text-xs font-normal text-tertiary">{m.description}</span>
                                  ) : null}
                                </span>
                                {selected ? <DoneIcon aria-hidden className="size-3.5 shrink-0 text-text" /> : null}
                              </button>
                            </li>
                          );
                        })}
                      </ul>
                    ) : null}
                    {more.length > 0 ? (
                      <div className="border-t border-border pt-1">
                        <p className="px-2 pb-1 text-xs font-medium text-tertiary">重开会话才能用</p>
                        <ul className="flex flex-col gap-0.5">
                          {more.map((m) => (
                            <li key={m.value}>
                              <button
                                type="button"
                                disabled={working}
                                onClick={() => {
                                  setOpen(false);
                                  setRelaunching(m);
                                }}
                                className={cn(
                                  choiceRow,
                                  working ? "cursor-not-allowed text-disabled hover:bg-transparent" : "text-text",
                                )}
                              >
                                <span className="min-w-0 flex-1 truncate">{modelName(m.value)}</span>
                              </button>
                            </li>
                          ))}
                        </ul>
                      </div>
                    ) : null}
                  </div>
                )
              ) : (
                <output className="flex min-h-12 items-center px-2 py-2 text-xs text-secondary">正在读模型列表…</output>
              )}
            </section>

            {effortColumn ? (
              <section
                data-pill-column="effort"
                aria-label="思考强度"
                className="min-w-28 border-t border-border pt-2 sm:border-t-0 sm:border-l sm:pt-0 sm:pl-3"
              >
                <h3 className="px-2 pb-1 text-xs font-medium text-secondary">思考强度</h3>
                <ul className="flex flex-col gap-0.5">
                  {session.efforts.map((level) => {
                    const selected = level === (session.effort ?? "");
                    return (
                      <li key={level}>
                        <button
                          type="button"
                          disabled={working}
                          data-effort-option={level}
                          onClick={() => onEffort?.(level)}
                          className={cn(
                            choiceRow,
                            working ? "cursor-not-allowed text-disabled hover:bg-transparent" : "text-text",
                            selected && "bg-selected font-medium",
                          )}
                        >
                          <span className="min-w-0 flex-1 truncate">{level}</span>
                          {selected ? <DoneIcon aria-hidden className="size-3.5 shrink-0 text-text" /> : null}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </section>
            ) : null}

            {permissionColumn ? (
              <section
                data-pill-column="permission"
                aria-label="权限模式"
                className="min-w-36 border-t border-border pt-2 sm:border-t-0 sm:border-l sm:pt-0 sm:pl-3"
              >
                <h3 className="px-2 pb-1 text-xs font-medium text-secondary">权限模式</h3>
                <ul className="flex flex-col gap-0.5">
                  {caps.permissionModes.map((mode) => {
                    const selected = mode === (session.permissionMode ?? "");
                    const warn = DANGEROUS_MODES.has(mode);
                    return (
                      <li key={mode}>
                        <button
                          type="button"
                          data-permission-option={mode}
                          onClick={() => onPermission?.(mode)}
                          className={cn(
                            choiceRow,
                            warn ? "text-warning" : "text-text",
                            selected && "bg-selected font-medium",
                          )}
                        >
                          <span className="min-w-0 flex-1 truncate">{permissionModeName(mode)}</span>
                          {selected ? <DoneIcon aria-hidden className="size-3.5 shrink-0 text-text" /> : null}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </section>
            ) : null}
          </div>

          {showBusyNote ? (
            <p data-busy-lock-note="" className="border-t border-border px-2 pt-2 text-xs text-tertiary">
              {WAIT_NOTE}
            </p>
          ) : null}
        </div>
      </Popover>

      <ConfirmDialog
        open={relaunching !== null}
        onOpenChange={(next) => {
          if (!next) setRelaunching(null);
        }}
        title={relaunching ? `重开会话换成 ${modelName(relaunching.value)}？` : ""}
        description="agent 先退出，再带着这个模型接着这段对话。"
        confirmLabel="重开"
        onConfirm={() => (relaunching ? onPick(relaunching.value, true) : undefined)}
      />
    </>
  );
}

/**
 * Standalone non-default permission pill rendered next to `SessionModelPill`
 * (layout 13.5, design-system 6): shown when permission is non-default or locked;
 * dangerous modes (auto / bypassPermissions) use warning tone.
 */
export function SessionPermissionPill({
  session,
  onPermission,
}: {
  session: Session;
  onPermission?: (value: string) => void;
}) {
  const caps = session.caps;
  if (
    caps.permissionModes.length === 0 ||
    !session.permissionMode ||
    (isDefaultPermission(session) && caps.livePermissionSwitch)
  ) {
    return null;
  }
  const dangerous = DANGEROUS_MODES.has(session.permissionMode);
  return (
    <span data-session-permission-pill={session.permissionMode} data-permission-warning={dangerous ? "true" : undefined}>
      <Pill
        label="权限模式"
        tone={dangerous ? "warning" : "default"}
        menu={
          caps.livePermissionSwitch && onPermission ? (
            <MenuChoices
              label="权限模式"
              value={session.permissionMode}
              options={caps.permissionModes.map((m) => ({
                value: m,
                label: permissionModeName(m),
                warning: DANGEROUS_MODES.has(m),
              }))}
              onChange={onPermission}
            />
          ) : undefined
        }
      >
        {permissionModeName(session.permissionMode)}
      </Pill>
    </span>
  );
}
