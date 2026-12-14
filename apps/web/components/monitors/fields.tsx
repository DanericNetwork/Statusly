"use client";

import { useTranslations } from "next-intl";
import { useId } from "react";
import { Controller, useFormContext, type ControllerRenderProps, type FieldValues } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Autocomplete } from "@/components/ui/autocomplete";
import { Combobox } from "@/components/ui/combobox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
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
  disabled = false,
  input,
}: Common & {
  horizontal?: boolean;
  disabled?: boolean;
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
          <Field data-invalid={fieldState.invalid || undefined} data-disabled={disabled || undefined}>
            <FieldLabel htmlFor={id}>{label}</FieldLabel>
            {input(field, aria)}
            {text}
          </Field>
        );
      }}
    />
  );
}

// suggestions, when given, are offered in a list under the input as you
// type; any other value can still be typed.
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
      input={(field, aria) =>
        suggestions ? (
          <Autocomplete
            {...aria}
            ref={field.ref}
            name={field.name}
            value={field.value}
            onValueChange={field.onChange}
            onBlur={field.onBlur}
            suggestions={suggestions}
            type={type}
            placeholder={placeholder}
            spellCheck={false}
          />
        ) : (
          <Input {...field} {...aria} type={type} placeholder={placeholder} autoComplete={autoComplete} spellCheck={false} />
        )
      }
    />
  );
}

// Keeps the value a number; an empty input is NaN, which the schema refuses.
// A disabled one keeps its value.
export function NumberField({ min, max, disabled, ...common }: Common & { min?: number; max?: number; disabled?: boolean }) {
  return (
    <Controlled
      {...common}
      disabled={disabled}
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
          disabled={disabled}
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

// Lists longer than this get a search box.
const SEARCHABLE_FROM = 12;

// onValueChange, when given, is called after the field took a new value.
export function SelectField({
  options,
  onValueChange,
  ...common
}: Common & { options: readonly { value: string; label: string }[]; onValueChange?: (value: string) => void }) {
  const t = useTranslations("Combobox");
  return (
    <Controlled
      {...common}
      input={(field, aria) => {
        const change = (value: string) => {
          field.onChange(value);
          onValueChange?.(value);
        };
        return options.length >= SEARCHABLE_FROM ? (
          <Combobox
            {...aria}
            className="w-full"
            ref={field.ref}
            name={field.name}
            value={field.value}
            onValueChange={change}
            onBlur={field.onBlur}
            options={options}
            searchPlaceholder={t("search")}
            emptyText={t("empty")}
          />
        ) : (
          <Select name={field.name} value={field.value} onValueChange={change}>
            <SelectTrigger {...aria} className="w-full" ref={field.ref} onBlur={field.onBlur}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {options.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        );
      }}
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
