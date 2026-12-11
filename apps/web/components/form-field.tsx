"use client";

import { useTranslations } from "next-intl";
import { useId } from "react";
import {
  Controller,
  type Control,
  type FieldError as FormError,
  type FieldPath,
  type FieldValues,
  type UseFormSetError,
} from "react-hook-form";

import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { fieldErrors } from "@/lib/api";
import { MAX_PASSWORD_LENGTH, MIN_PASSWORD_LENGTH } from "@/lib/auth";

// Schema messages are keys under "AuthErrors"; messages the backend sent in
// `fields` arrive as text with the type "server" and are shown as they are.
export function useErrorText() {
  const t = useTranslations("AuthErrors");
  // The keys come from the schemas at run time, so they can't be typed.
  const has = t.has as (key: string) => boolean;
  const translate = t as unknown as (key: string, values: Record<string, number>) => string;
  return (error: FormError | undefined) => {
    if (!error?.message) return undefined;
    if (error.type === "server" || !has(error.message)) return error.message;
    return translate(error.message, { min: MIN_PASSWORD_LENGTH, max: MAX_PASSWORD_LENGTH });
  };
}

// Puts the backend's `fields` messages on the matching form fields. Returns
// false when the answer had none for this form.
export function applyFieldErrors<T extends FieldValues>(
  err: unknown,
  setError: UseFormSetError<T>,
  names: readonly FieldPath<T>[],
): boolean {
  let applied = false;
  for (const [name, message] of Object.entries(fieldErrors(err))) {
    if (!names.includes(name as FieldPath<T>)) continue;
    setError(name as FieldPath<T>, { type: "server", message }, { shouldFocus: !applied });
    applied = true;
  }
  return applied;
}

type TextFieldProps<T extends FieldValues> = {
  control: Control<T>;
  name: FieldPath<T>;
  label: string;
  type?: "text" | "email" | "password";
  autoComplete?: string;
};

// A labelled input on the shadcn Field components, with its error below.
export function TextField<T extends FieldValues>({ control, name, label, type = "text", autoComplete }: TextFieldProps<T>) {
  const id = useId();
  const errorText = useErrorText();

  return (
    <Controller
      control={control}
      name={name}
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel htmlFor={id}>{label}</FieldLabel>
            <Input
              {...field}
              id={id}
              type={type}
              autoComplete={autoComplete}
              aria-invalid={fieldState.invalid || undefined}
              aria-describedby={message ? `${id}-error` : undefined}
            />
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}
