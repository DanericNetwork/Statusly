"use client";

import { useTranslations } from "next-intl";
import { useId } from "react";
import { Controller, useWatch } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { TEMPLATES } from "@/lib/displays";

// A form field picked from a few options shown side by side, each with an
// optional description. It reads the form from context.
export function ChoiceField({
  name,
  legend,
  options,
  columns = 1,
}: {
  name: string;
  legend: string;
  options: { value: string; title: string; description?: string; disabled?: boolean }[];
  columns?: 1 | 2 | 3;
}) {
  const id = useId();
  const errorText = useErrorText();

  return (
    <Controller
      name={name}
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        return (
          <FieldSet data-invalid={fieldState.invalid || undefined}>
            <FieldLegend variant="label">{legend}</FieldLegend>
            <RadioGroup
              ref={field.ref}
              value={String(field.value)}
              onValueChange={field.onChange}
              aria-invalid={fieldState.invalid || undefined}
              className={{ 1: "grid-cols-1", 2: "grid-cols-2", 3: "grid-cols-3" }[columns]}
            >
              {options.map((o) => (
                <FieldLabel key={o.value} htmlFor={`${id}-${o.value}`}>
                  <Field orientation="horizontal" data-disabled={o.disabled || undefined}>
                    <FieldContent>
                      <FieldTitle>{o.title}</FieldTitle>
                      {o.description && <FieldDescription>{o.description}</FieldDescription>}
                    </FieldContent>
                    <RadioGroupItem value={o.value} id={`${id}-${o.value}`} disabled={o.disabled} />
                  </Field>
                </FieldLabel>
              ))}
            </RadioGroup>
            {message && <FieldError>{message}</FieldError>}
          </FieldSet>
        );
      }}
    />
  );
}

// The template, each with a short description of what it shows.
export function TemplateField({ legend }: { legend: string }) {
  const t = useTranslations("DisplayTemplates");
  // A new display's form has no access field: it gets token access.
  const isPublic = useWatch({ name: "access" }) === "public";
  return (
    <ChoiceField
      name="template"
      legend={legend}
      options={TEMPLATES.map((template) => ({
        value: template,
        title: t(`${template}.name`),
        description:
          template === "server_wall" && isPublic ? t("server_wall.tokenOnly") : t(`${template}.description`),
        disabled: template === "server_wall" && isPublic,
      }))}
    />
  );
}

// A template's name; an unknown one (from a newer backend) as it is.
export function useTemplateName() {
  const t = useTranslations("DisplayTemplates");
  return (template: string) => ((TEMPLATES as readonly string[]).includes(template) ? t(`${template as (typeof TEMPLATES)[number]}.name`) : template);
}
