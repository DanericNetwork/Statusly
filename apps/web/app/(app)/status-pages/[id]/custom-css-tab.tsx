"use client";

import { ExternalLinkIcon } from "lucide-react";
import dynamic from "next/dynamic";
import { useTranslations } from "next-intl";
import { useId } from "react";
import { Controller, useFormContext } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { SwitchField } from "@/components/monitors/fields";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import type { StatusPageValues } from "@/lib/status-pages";

// Where the classes, attributes and variables custom CSS can use are
// documented.
export const CSS_HOOKS_DOCS_URL = "https://github.com/DanericNetwork/Statusly/blob/main/docs/status-page-css.md";

// CodeMirror is only loaded once the tab is opened.
const CssCodeEditor = dynamic(() => import("./css-code-editor"), {
  ssr: false,
  loading: () => <Skeleton className="h-64 w-full" />,
});

// The Custom CSS tab: the page's own stylesheet, which the preview applies
// as it is typed, and whether it may load images and fonts from elsewhere.
export function CustomCssTab() {
  const t = useTranslations("StatusPageEditor");
  const { control } = useFormContext<StatusPageValues>();
  const errorText = useErrorText();
  const id = useId();

  return (
    <div className="flex flex-col gap-8">
      <Controller
        control={control}
        name="custom_css"
        render={({ field, fieldState }) => {
          const message = errorText(fieldState.error);
          const describedBy = [`${id}-description`, message && `${id}-error`].filter(Boolean).join(" ");
          return (
            <Field data-invalid={fieldState.invalid || undefined}>
              <FieldLabel id={`${id}-label`}>{t("customCss")}</FieldLabel>
              <FieldDescription id={`${id}-description`}>
                {t("customCssDescription")}{" "}
                <a href={CSS_HOOKS_DOCS_URL} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 underline">
                  {t("customCssDocs")}
                  <ExternalLinkIcon className="size-3" aria-hidden />
                </a>
              </FieldDescription>
              <CssCodeEditor
                value={field.value}
                onChange={field.onChange}
                onBlur={field.onBlur}
                labelledBy={`${id}-label`}
                describedBy={describedBy}
                invalid={fieldState.invalid}
              />
              {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
            </Field>
          );
        }}
      />
      <SwitchField
        name="allow_external_resources"
        label={t("allowExternalResources")}
        description={t("allowExternalResourcesDescription")}
      />
    </div>
  );
}
