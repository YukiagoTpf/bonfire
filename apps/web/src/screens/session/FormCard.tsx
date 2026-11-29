import { useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from "react";

import { initialFormValues, parseFormSchema, validateFormValues, type FormField, type FormValues } from "@/model/formSchema";
import type { Resolution } from "@/model/transport";
import type { InteractionView } from "@/model/types";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { cn } from "@/ui/cn";
import { TaskIcon } from "@/ui/icons";
import { Notice } from "@/ui/Notice";

type FormInteraction = Extract<InteractionView, { kind: "form" }>;

const INPUT_CLASS =
  "min-h-8 w-full rounded-lg border bg-surface px-3 py-1.5 text-sm text-text outline-none placeholder:text-tertiary focus:border-border-strong pointer-coarse:min-h-11";

/**
 * A JSON Schema form card (protocol FormRequest / FormDecision, §7.1–7.2).
 * Renders flat elicitation fields with accessible labels and Chinese validation;
 * fails closed on unsupported or oversized schemas while keeping 「拒绝」 and 「取消」.
 * Every button is light (ui-guidelines 1.6); Enter during IME composition never submits (3.6).
 */
export function FormCard({
  interaction,
  busy,
  act,
}: {
  interaction: FormInteraction;
  busy: string | null;
  act: (key: string, resolution: Resolution) => () => Promise<void>;
}) {
  const baseId = useId();
  const parsed = useMemo(() => parseFormSchema(interaction.schemaJson), [interaction.schemaJson]);
  const [values, setValues] = useState<FormValues>(() => (parsed.ok ? initialFormValues(parsed.fields) : {}));
  const [errors, setErrors] = useState<Record<string, string>>({});
  const formRef = useRef<HTMLFormElement>(null);

  const setField = (name: string, next: string | boolean | string[]) => {
    setValues((cur) => ({ ...cur, [name]: next }));
    setErrors((cur) => {
      if (!(name in cur)) return cur;
      const copy = { ...cur };
      delete copy[name];
      return copy;
    });
  };

  const toggleMulti = (name: string, value: string, checked: boolean) => {
    const cur = values[name];
    const list = Array.isArray(cur) ? cur : [];
    const next = checked ? (list.includes(value) ? list : [...list, value]) : list.filter((v) => v !== value);
    setField(name, next);
  };

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!parsed.ok || busy !== null) return;
    const result = validateFormValues(parsed.fields, values);
    if (!result.ok) {
      setErrors(result.errors);
      const firstBad = parsed.fields.find((f) => f.name in result.errors);
      if (firstBad) {
        const el = formRef.current?.querySelector<HTMLElement>(`[data-form-field="${CSS.escape(firstBad.name)}"]`);
        el?.focus();
      }
      return;
    }
    setErrors({});
    void act("accept", { kind: "form", action: "accept", contentJson: result.contentJson })();
  };

  const decline = act("decline", { kind: "form", action: "decline" });
  const cancel = act("cancel", { kind: "form", action: "cancel" });

  return (
    <Card padding="sm" accent="waiting">
      <h3 className="flex items-center gap-2 text-sm text-text">
        <TaskIcon aria-hidden className="size-4 shrink-0 text-waiting-text" />
        <span className="min-w-0 flex-1">{interaction.title || "表单"}</span>
      </h3>
      {interaction.message ? <p className="mt-1 text-xs whitespace-pre-wrap text-secondary">{interaction.message}</p> : null}

      {!parsed.ok ? (
        <div className="mt-3 flex flex-col gap-3">
          <Notice tone="warning" live={false}>
            {parsed.reason}
          </Notice>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="ghost" busy={busy === "decline"} disabled={busy !== null && busy !== "decline"} onClick={decline}>
              拒绝
            </Button>
            <Button size="sm" variant="ghost" busy={busy === "cancel"} disabled={busy !== null && busy !== "cancel"} onClick={cancel}>
              取消
            </Button>
          </div>
        </div>
      ) : (
        <form ref={formRef} noValidate onSubmit={submit} className="mt-3 flex flex-col gap-3">
          {parsed.fields.map((field) => (
            <FieldRow
              key={field.name}
              id={`${baseId}-${field.name}`}
              field={field}
              value={values[field.name]}
              error={errors[field.name]}
              disabled={busy !== null}
              onChange={(next) => setField(field.name, next)}
              onToggleMulti={(option, checked) => toggleMulti(field.name, option, checked)}
            />
          ))}
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" size="sm" busy={busy === "accept"} disabled={busy !== null && busy !== "accept"}>
              提交表单
            </Button>
            <Button size="sm" variant="ghost" busy={busy === "decline"} disabled={busy !== null && busy !== "decline"} onClick={decline}>
              拒绝
            </Button>
            <Button size="sm" variant="ghost" busy={busy === "cancel"} disabled={busy !== null && busy !== "cancel"} onClick={cancel}>
              取消
            </Button>
          </div>
        </form>
      )}
    </Card>
  );
}

function inputType(format: Extract<FormField, { kind: "string" }>["format"]): string {
  switch (format) {
    case "email":
      return "email";
    case "uri":
      return "url";
    case "date":
      return "date";
    case "date-time":
      return "datetime-local";
    case "password":
      return "password";
    default:
      return "text";
  }
}

function FieldRow({
  id,
  field,
  value,
  error,
  disabled,
  onChange,
  onToggleMulti,
}: {
  id: string;
  field: FormField;
  value: string | boolean | string[] | undefined;
  error?: string;
  disabled: boolean;
  onChange: (next: string | boolean | string[]) => void;
  onToggleMulti: (option: string, checked: boolean) => void;
}) {
  const composing = useRef(false);
  const guardImeEnter = (event: KeyboardEvent<HTMLInputElement>) => {
    // Guard IME composition Enter so selecting Chinese candidates never submits the form (ui-guidelines 3.6).
    if (event.key === "Enter" && (composing.current || event.nativeEvent.isComposing || event.keyCode === 229)) {
      event.preventDefault();
    }
  };
  const errorId = error ? `${id}-err` : undefined;
  const descId = field.description ? `${id}-desc` : undefined;
  const describedBy = [descId, errorId].filter(Boolean).join(" ") || undefined;

  if (field.kind === "boolean") {
    return (
      <div className="flex flex-col gap-1">
        <label htmlFor={id} className="flex min-h-8 cursor-pointer items-center gap-2 text-sm text-text pointer-coarse:min-h-11">
          <input
            id={id}
            data-form-field={field.name}
            type="checkbox"
            checked={Boolean(value)}
            disabled={disabled}
            aria-describedby={describedBy}
            onChange={(e) => onChange(e.target.checked)}
            className="size-4 shrink-0 rounded-sm border border-border-strong focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
          />
          <span className="min-w-0 flex-1">{field.label}</span>
        </label>
        {field.description ? (
          <p id={descId} className="text-xs text-secondary">
            {field.description}
          </p>
        ) : null}
        {error ? (
          <p id={errorId} role="alert" className="text-xs text-danger">
            {error}
          </p>
        ) : null}
      </div>
    );
  }

  if (field.kind === "multiselect") {
    const picked = Array.isArray(value) ? value : [];
    return (
      <fieldset className="flex flex-col gap-1.5" aria-describedby={describedBy}>
        <legend className="text-xs text-secondary">
          {field.label}
          {field.required ? <span className="ml-1 text-waiting-text">（必填）</span> : null}
        </legend>
        {field.description ? (
          <p id={descId} className="text-xs text-tertiary">
            {field.description}
          </p>
        ) : null}
        <div className="flex flex-col gap-1">
          {field.options.map((opt, idx) => {
            const optId = `${id}-opt-${idx}`;
            return (
              <label key={opt.value} htmlFor={optId} className="flex min-h-8 cursor-pointer items-center gap-2 text-sm text-text pointer-coarse:min-h-11">
                <input
                  id={optId}
                  data-form-field={idx === 0 ? field.name : undefined}
                  type="checkbox"
                  checked={picked.includes(opt.value)}
                  disabled={disabled}
                  onChange={(e) => onToggleMulti(opt.value, e.target.checked)}
                  className="size-4 shrink-0 rounded-sm border border-border-strong focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                />
                <span className="min-w-0 flex-1">{opt.label}</span>
              </label>
            );
          })}
        </div>
        {error ? (
          <p id={errorId} role="alert" className="text-xs text-danger">
            {error}
          </p>
        ) : null}
      </fieldset>
    );
  }

  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-xs text-secondary">
        {field.label}
        {field.required ? <span className="ml-1 text-waiting-text">（必填）</span> : null}
      </label>
      {field.kind === "select" ? (
        <select
          id={id}
          data-form-field={field.name}
          value={typeof value === "string" ? value : ""}
          disabled={disabled}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy}
          onChange={(e) => onChange(e.target.value)}
          className={cn(INPUT_CLASS, error ? "border-danger" : "border-border")}
        >
          <option value="">请选择…</option>
          {field.options.map((opt) => (
            <option key={opt.value} value={opt.value}>
              {opt.label}
            </option>
          ))}
        </select>
      ) : field.kind === "string" ? (
        <input
          id={id}
          data-form-field={field.name}
          type={inputType(field.format)}
          value={typeof value === "string" ? value : ""}
          disabled={disabled}
          minLength={field.minLength}
          maxLength={field.maxLength}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
          }}
          onKeyDown={guardImeEnter}
          onChange={(e) => onChange(e.target.value)}
          className={cn(INPUT_CLASS, error ? "border-danger" : "border-border")}
        />
      ) : (
        <input
          id={id}
          data-form-field={field.name}
          type="number"
          inputMode={field.kind === "integer" ? "numeric" : "decimal"}
          step={field.kind === "integer" ? "1" : "any"}
          min={field.minimum}
          max={field.maximum}
          value={typeof value === "string" ? value : ""}
          disabled={disabled}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
          }}
          onKeyDown={guardImeEnter}
          onChange={(e) => onChange(e.target.value)}
          className={cn(INPUT_CLASS, error ? "border-danger" : "border-border")}
        />
      )}
      {field.description ? (
        <p id={descId} className="text-xs text-tertiary">
          {field.description}
        </p>
      ) : null}
      {error ? (
        <p id={errorId} role="alert" className="text-xs text-danger">
          {error}
        </p>
      ) : null}
    </div>
  );
}
