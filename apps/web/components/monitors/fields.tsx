"use client";

import { useId } from "react";
import { Controller, useFormContext, type ControllerRenderProps, type FieldValues } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";

// The fields of the monitor editor and the notification channel dialog.
// They read the form from context, so a type's fields component needs no
// props to place them. `name` is a dotted path such as "config.url": the
// same path the backend uses for its field errors, so those land on the
// matching field.

type Common = { name: string; label: string; description?: string };

type Aria = {
  id: string;
  "aria-invalid": true | undefined;
  "aria-describedby": string | undefined;
};

// Wires one controlled input to its label, description and error.
function Controlled({
  name,
  label,
  description,
  horizontal = false,
  input,
}: Common & {
  horizontal?: boolean;
  input: (field: ControllerRenderProps<FieldValues, string>, aria: Aria) => React.ReactNode;
}) {
  const { control } = useFormContext();
  const id = useId();
  const errorText = useErrorText();

  return (
    <Controller
      control={control}
      name={name}
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        const describedBy = [description && `${id}-description`, message && `${id}-error`].filter(Boolean).join(" ");
        const aria: Aria = { id, "aria-invalid": fieldState.invalid || undefined, "aria-describedby": describedBy || undefined };
        const text = (
          <>
            {description && <FieldDescription id={`${id}-description`}>{description}</FieldDescription>}
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </>
        );
        if (horizontal) {
          return (
            <Field orientation="horizontal" data-invalid={fieldState.invalid || undefined}>
              {input(field, aria)}
              <FieldContent>
                <FieldLabel htmlFor={id}>{label}</FieldLabel>
                {text}
              </FieldContent>
            </Field>
          );
        }
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel htmlFor={id}>{label}</FieldLabel>
            {input(field, aria)}
            {text}
          </Field>
        );
      }}
    />
  );
}

// suggestions, when given, are offered as the browser's autocomplete list;
// any other value can still be typed.
export function TextInputField({
  type = "text",
  placeholder,
  autoComplete = "off",
  suggestions,
  ...common
}: Common & {
  type?: "text" | "url" | "password" | "date" | "time" | "datetime-local";
  placeholder?: string;
  autoComplete?: string;
  suggestions?: readonly string[];
}) {
  return (
    <Controlled
      {...common}
      input={(field, aria) => (
        <>
          <Input
            {...field}
            {...aria}
            type={type}
            placeholder={placeholder}
            autoComplete={autoComplete}
            spellCheck={false}
            list={suggestions ? `${aria.id}-suggestions` : undefined}
          />
          {suggestions && (
            <datalist id={`${aria.id}-suggestions`}>
              {suggestions.map((s) => (
                <option key={s} value={s} />
              ))}
            </datalist>
          )}
        </>
      )}
    />
  );
}

// Keeps the value a number; an empty input is NaN, which the schema refuses.
export function NumberField({ min, max, ...common }: Common & { min?: number; max?: number }) {
  return (
    <Controlled
      {...common}
      input={(field, aria) => (
        <Input
          {...aria}
          ref={field.ref}
          name={field.name}
          onBlur={field.onBlur}
          type="number"
          inputMode="numeric"
          min={min}
          max={max}
          value={Number.isNaN(field.value) ? "" : String(field.value)}
          onChange={(e) => field.onChange(e.target.value === "" ? Number.NaN : e.target.valueAsNumber)}
        />
      )}
    />
  );
}

// Code-like text (headers, bodies, addresses) by default; with prose set,
// text people read, spell-checked.
export function TextareaField({
  placeholder,
  rows = 3,
  prose = false,
  ...common
}: Common & { placeholder?: string; rows?: number; prose?: boolean }) {
  return (
    <Controlled
      {...common}
      input={(field, aria) => (
        <Textarea
          {...field}
          {...aria}
          placeholder={placeholder}
          rows={rows}
          spellCheck={prose}
          className={prose ? undefined : "font-mono text-xs"}
        />
      )}
    />
  );
}

export function SelectField({ options, ...common }: Common & { options: readonly { value: string; label: string }[] }) {
  return (
    <Controlled
      {...common}
      input={(field, aria) => (
        <NativeSelect
          {...aria}
          className="w-full"
          ref={field.ref}
          name={field.name}
          value={field.value}
          onChange={field.onChange}
          onBlur={field.onBlur}
        >
          {options.map((o) => (
            <NativeSelectOption key={o.value} value={o.value}>
              {o.label}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      )}
    />
  );
}

export function SwitchField(common: Common) {
  return (
    <Controlled
      {...common}
      horizontal
      input={(field, aria) => (
        <Switch {...aria} ref={field.ref} checked={field.value === true} onCheckedChange={field.onChange} onBlur={field.onBlur} />
      )}
    />
  );
}
