import { useEffect, useId, useMemo, useRef, useState, type ChangeEvent, type FormEvent, type KeyboardEvent } from "react";

import { initialFormValues, parseFormSchema, validateFormValues, type FormField, type FormValues } from "@/model/formSchema";
import { useNames } from "@/model/names";
import type { Resolution } from "@/model/transport";
import type { InteractionView } from "@/model/types";
import { StatusMark } from "@/ui/agent";
import { Button } from "@/ui/Button";
import { Card } from "@/ui/Card";
import { Checkbox } from "@/ui/Checkbox";
import { Field } from "@/ui/Field";
import { Input } from "@/ui/Input";
import { Notice } from "@/ui/Notice";
import { Select } from "@/ui/Select";
import { useComposerComposition } from "@/ui/useComposerComposition";

import { HandBackRow, useInteractionDraftStore, type InteractionHeader } from "./InteractionCard";

type FormInteraction = Extract<InteractionView, { kind: "form" }>;

/**
 * A JSON Schema form card (protocol FormRequest / FormDecision, §7.1–7.2).
 * Renders flat elicitation fields with accessible labels and Chinese validation;
 * fails closed on unsupported or oversized schemas while keeping 「拒绝」 and 「取消」.
 * Every button is light (ui-guidelines 1.6); Enter during IME composition never submits (3.6).
 */
export function FormCard({
  interaction,
  header,
  busy,
  act,
}: {
  interaction: FormInteraction;
  header?: InteractionHeader;
  busy: string | null;
  act: (key: string, resolution: Resolution) => () => Promise<void>;
}) {
  const baseId = useId();
  const draftStore = useInteractionDraftStore();
  const parsed = useMemo(() => parseFormSchema(interaction.schemaJson), [interaction.schemaJson]);
  const [values, setValues] = useState<FormValues>(() => {
    const saved = draftStore?.getForm?.(interaction.id);
    if (saved) return saved;
    return parsed.ok ? initialFormValues(parsed.fields) : {};
  });
  useEffect(() => {
    draftStore?.setForm?.(interaction.id, values);
  }, [draftStore, interaction.id, values]);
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
        const wrapper = formRef.current?.querySelector<HTMLElement>(`[data-form-field="${CSS.escape(firstBad.name)}"]`);
        const focusable = wrapper?.matches("input,button,select,textarea,[tabindex]")
          ? wrapper
          : wrapper?.querySelector<HTMLElement>("input,button,[role='radio'],[role='checkbox'],[tabindex]");
        focusable?.focus();
      }
      return;
    }
    setErrors({});
    void act("accept", { kind: "form", action: "accept", contentJson: result.contentJson })();
  };

  const names = useNames();
  const decline = act("decline", { kind: "form", action: "decline" });
  const cancel = act("cancel", { kind: "form", action: "cancel" });

  return (
    <Card padding="sm">
      <div className="flex items-center gap-2">
        <StatusMark state="needs" />
        <span className="sr-only">{names.waiting}</span>
        <h3 tabIndex={-1} data-card-heading="" className="min-w-0 flex-1 truncate text-base font-medium text-text outline-none">{header?.title ?? (interaction.title || "表单")}</h3>
        {header?.action}
        {header?.trailing}
      </div>
      {interaction.message ? <p className="mt-1.5 text-sm whitespace-pre-wrap text-secondary">{interaction.message}</p> : null}

      {!parsed.ok ? (
        <div className="mt-3 flex flex-col gap-3">
          <Notice tone="warning" live={false}>
            {parsed.reason}
          </Notice>
          <div className="flex flex-wrap justify-end gap-2">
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
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button size="sm" variant="ghost" busy={busy === "cancel"} disabled={busy !== null && busy !== "cancel"} onClick={cancel}>
              取消
            </Button>
            <Button size="sm" variant="secondary" busy={busy === "decline"} disabled={busy !== null && busy !== "decline"} onClick={decline}>
              拒绝
            </Button>
            <Button type="submit" size="sm" variant="outline" busy={busy === "accept"} disabled={busy !== null && busy !== "accept"}>
              提交表单
            </Button>
          </div>
        </form>
      )}
      {interaction.canHandBack ? <HandBackRow busy={busy} onHandBack={act("handBack", { kind: "handBack" })} /> : null}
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
  const text = typeof value === "string" ? value : "";
  const composition = useComposerComposition(text);
  const guardImeEnter = (event: KeyboardEvent<HTMLInputElement>) => {
    const key = composition.keyDown(event);
    // Block the browser's implicit submission from single-line fields.
    if (key.key === "Enter" && (key.composing || key.shiftKey)) {
      event.preventDefault();
    }
  };
  const editText = (event: ChangeEvent<HTMLInputElement>) => {
    composition.markEdit(event.currentTarget.value);
    onChange(event.currentTarget.value);
  };
  const errorId = error ? `${id}-err` : undefined;
  const descId = field.description ? `${id}-desc` : undefined;
  const describedBy = [descId, errorId].filter(Boolean).join(" ") || undefined;

  if (field.kind === "boolean") {
    return (
      <div data-form-field={field.name} className="flex flex-col gap-1">
        <Checkbox
          id={id}
          checked={Boolean(value)}
          disabled={disabled}
          aria-describedby={errorId}
          onCheckedChange={(checked) => onChange(checked)}
          label={field.label}
          description={field.description}
        />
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
      <fieldset data-form-field={field.name} className="flex flex-col gap-2" aria-describedby={describedBy}>
        <legend className="text-sm font-medium text-text">
          {field.label}
          {field.required ? (
            <span aria-hidden className="ml-1 text-danger">
              *
            </span>
          ) : null}
        </legend>
        {field.description ? (
          <p id={descId} className="text-xs text-secondary">
            {field.description}
          </p>
        ) : null}
        <div className="flex flex-col gap-2">
          {field.options.map((opt, idx) => (
            <Checkbox
              key={opt.value}
              id={`${id}-opt-${idx}`}
              checked={picked.includes(opt.value)}
              disabled={disabled}
              onCheckedChange={(checked) => onToggleMulti(opt.value, checked)}
              label={opt.label}
            />
          ))}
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
    <div data-form-field={field.name}>
      <Field
        id={id}
        label={field.label}
        description={field.description}
        error={error}
        required={field.required}
        disabled={disabled}
      >
        {field.kind === "select" ? (
          <Select
            size="sm"
            value={typeof value === "string" && value ? value : null}
            placeholder="请选择…"
            options={field.options}
            onValueChange={(next) => onChange(next)}
          />
        ) : field.kind === "string" ? (
          <Input
            size="sm"
            type={inputType(field.format)}
            mono={field.format === "uri" || field.format === "email"}
            value={text}
            minLength={field.minLength}
            maxLength={field.maxLength}
            {...composition.handlers}
            onKeyDown={guardImeEnter}
            onChange={editText}
          />
        ) : (
          <Input
            size="sm"
            mono
            type="number"
            inputMode={field.kind === "integer" ? "numeric" : "decimal"}
            step={field.kind === "integer" ? "1" : "any"}
            min={field.minimum}
            max={field.maximum}
            value={text}
            {...composition.handlers}
            onKeyDown={guardImeEnter}
            onChange={editText}
          />
        )}
      </Field>
    </div>
  );
}
