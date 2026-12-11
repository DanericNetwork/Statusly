"use client";

import { XIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";
import { Controller, useFormContext, type FieldError as FormError } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { Badge } from "@/components/ui/badge";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

// Tags as chips, such as a monitor's or an ntfy channel's. Enter, a comma or
// leaving the input adds what was typed; Backspace in an empty input takes
// the last tag off. `known` tags are offered as suggestions.
export function TagsField({ name, label, description, known }: { name: string; label: string; description: string; known: readonly string[] }) {
  const t = useTranslations("MonitorEditor");
  const { control } = useFormContext();
  const id = useId();
  const errorText = useErrorText();
  const [draft, setDraft] = useState("");

  return (
    <Controller
      control={control}
      name={name}
      render={({ field, fieldState }) => {
        const tags = field.value as string[];
        // A problem with one tag sits at its index, one with the list as a
        // whole (or from the backend) at the root.
        const error = fieldState.error;
        const itemError = Object.values(error ?? {}).find(
          (e): e is FormError => typeof e === "object" && e !== null && "message" in e,
        );
        const message = errorText(error?.message ? error : itemError);
        const add = (raw: string) => {
          const next = raw
            .split(",")
            .map((s) => s.trim())
            .filter((s) => s !== "" && !tags.includes(s));
          if (next.length > 0) field.onChange([...tags, ...new Set(next)]);
          setDraft("");
        };
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel htmlFor={id}>{label}</FieldLabel>
            {tags.length > 0 && (
              <ul className="flex flex-wrap gap-1.5" aria-label={label}>
                {tags.map((tag) => (
                  <li key={tag}>
                    <Badge variant="secondary" className="gap-1 pr-1">
                      {tag}
                      <button
                        type="button"
                        className="text-muted-foreground hover:text-foreground"
                        aria-label={t("removeTag", { tag })}
                        onClick={() => field.onChange(tags.filter((x) => x !== tag))}
                      >
                        <XIcon className="size-3" />
                      </button>
                    </Badge>
                  </li>
                ))}
              </ul>
            )}
            <Input
              id={id}
              ref={field.ref}
              value={draft}
              list={`${id}-known`}
              placeholder={t("tagsPlaceholder")}
              autoComplete="off"
              aria-invalid={fieldState.invalid || undefined}
              aria-describedby={`${id}-description${message ? ` ${id}-error` : ""}`}
              onChange={(e) => {
                const value = e.target.value;
                if (value.includes(",")) add(value);
                else setDraft(value);
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  add(draft);
                } else if (e.key === "Backspace" && draft === "" && tags.length > 0) {
                  field.onChange(tags.slice(0, -1));
                }
              }}
              onBlur={() => {
                add(draft);
                field.onBlur();
              }}
            />
            <datalist id={`${id}-known`}>
              {known
                .filter((tag) => !tags.includes(tag))
                .map((tag) => (
                  <option key={tag} value={tag} />
                ))}
            </datalist>
            <FieldDescription id={`${id}-description`}>{description}</FieldDescription>
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}
