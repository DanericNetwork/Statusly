"use client";

import { useTranslations } from "next-intl";
import { useId } from "react";
import { Controller, useFormContext } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import type { StatusPageValues } from "@/lib/status-pages";

import { CodeEditor } from "./lazy-code-editor";

// The HTML tab: the page's own header and footer, such as a link to the
// main site or to support. The backend keeps only what its allow-list
// permits; the preview shows what is kept as it is typed.
export function CustomHtmlTab() {
  const t = useTranslations("StatusPageEditor");

  return (
    <div className="flex flex-col gap-8">
      <p className="text-sm text-muted-foreground">{t("customHtmlAllowed")}</p>
      <HtmlField name="header_html" label={t("headerHtml")} description={t("headerHtmlDescription")} />
      <HtmlField name="footer_html" label={t("footerHtml")} description={t("footerHtmlDescription")} />
    </div>
  );
}

function HtmlField({ name, label, description }: { name: "header_html" | "footer_html"; label: string; description: string }) {
  const { control } = useFormContext<StatusPageValues>();
  const errorText = useErrorText();
  const id = useId();

  return (
    <Controller
      control={control}
      name={name}
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        const describedBy = [`${id}-description`, message && `${id}-error`].filter(Boolean).join(" ");
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel id={`${id}-label`}>{label}</FieldLabel>
            <FieldDescription id={`${id}-description`}>{description}</FieldDescription>
            <CodeEditor
              language="html"
              value={field.value}
              onChange={field.onChange}
              onBlur={field.onBlur}
              labelledBy={`${id}-label`}
              describedBy={describedBy}
              invalid={fieldState.invalid}
              minHeight="8rem"
            />
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}
