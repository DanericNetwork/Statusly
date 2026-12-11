"use client";

import { useTranslations } from "next-intl";
import { useEffect, useId, useState } from "react";
import { Controller, useFormContext } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { SelectField, TextareaField, TextInputField } from "@/components/monitors/fields";
import { Checkbox } from "@/components/ui/checkbox";
import { FieldDescription, FieldError, FieldGroup, FieldLegend, FieldSet } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { IMPACTS } from "@/lib/incidents";
import { listMonitors } from "@/lib/monitors";
import { listStatusPages } from "@/lib/status-pages";

type Choice = { id: number; label: string };

// What an incident can be linked to: every monitor and status page, by name.
// null while loading; failed when either list couldn't be read.
export type Choices = { monitors: Choice[] | null; statusPages: Choice[] | null; failed: boolean };

const byLabel = (a: Choice, b: Choice) => a.label.localeCompare(b.label);

export function useIncidentChoices(): Choices {
  const [choices, setChoices] = useState<Choices>({ monitors: null, statusPages: null, failed: false });

  useEffect(() => {
    let live = true;
    Promise.all([listMonitors(), listStatusPages()]).then(
      ([monitors, pages]) => {
        if (!live) return;
        setChoices({
          monitors: monitors.map((m) => ({ id: m.id, label: m.name })).sort(byLabel),
          statusPages: pages.map((p) => ({ id: p.id, label: p.title })).sort(byLabel),
          failed: false,
        });
      },
      () => live && setChoices({ monitors: [], statusPages: [], failed: true }),
    );
    return () => {
      live = false;
    };
  }, []);

  return choices;
}

// Ticks any number of items; the value is their ids.
function CheckboxListField({
  name,
  label,
  description,
  items,
  emptyText,
}: {
  name: string;
  label: string;
  description: string;
  items: Choice[] | null;
  emptyText: string;
}) {
  const { control } = useFormContext();
  const id = useId();
  const errorText = useErrorText();

  return (
    <Controller
      control={control}
      name={name}
      render={({ field, fieldState }) => {
        const value = field.value as number[];
        const message = errorText(fieldState.error);
        const toggle = (itemId: number, on: boolean) =>
          field.onChange(on ? [...value, itemId] : value.filter((v) => v !== itemId));
        return (
          <FieldSet data-invalid={fieldState.invalid || undefined}>
            <FieldLegend variant="label">{label}</FieldLegend>
            <FieldDescription>{description}</FieldDescription>
            {items === null ? (
              <Skeleton className="h-16 w-full" />
            ) : items.length === 0 ? (
              <p className="text-sm text-muted-foreground">{emptyText}</p>
            ) : (
              <ul className="flex max-h-48 flex-col overflow-y-auto border">
                {items.map((item) => (
                  <li key={item.id}>
                    <label
                      htmlFor={`${id}-${item.id}`}
                      className="flex cursor-pointer items-center gap-3 px-3 py-2 hover:bg-accent/50"
                    >
                      <Checkbox
                        id={`${id}-${item.id}`}
                        checked={value.includes(item.id)}
                        onCheckedChange={(on) => toggle(item.id, on === true)}
                      />
                      <span className="truncate text-sm">{item.label}</span>
                    </label>
                  </li>
                ))}
              </ul>
            )}
            {message && <FieldError>{message}</FieldError>}
          </FieldSet>
        );
      }}
    />
  );
}

// The fields of an incident's details, for the create and edit dialogs.
// With `withMessage`, also the first update's message.
export function IncidentFields({ choices, withMessage = false }: { choices: Choices; withMessage?: boolean }) {
  const t = useTranslations("Incidents");

  return (
    <FieldGroup>
      <TextInputField name="title" label={t("incidentTitle")} placeholder={t("incidentTitlePlaceholder")} />
      <SelectField name="impact" label={t("impactLabel")} options={IMPACTS.map((i) => ({ value: i, label: t(`impact.${i}`) }))} />
      {withMessage && (
        <TextareaField name="message" label={t("firstMessage")} description={t("markdownHint")} rows={4} prose />
      )}
      <TextInputField
        name="started_at"
        type="datetime-local"
        label={t("startedAt")}
        description={withMessage ? t("startedAtNewDescription") : undefined}
      />
      {choices.failed && <p className="text-sm text-muted-foreground">{t("choicesFailed")}</p>}
      <CheckboxListField
        name="monitor_ids"
        label={t("affectedMonitors")}
        description={t("affectedMonitorsDescription")}
        items={choices.monitors}
        emptyText={t("noMonitors")}
      />
      <CheckboxListField
        name="status_page_ids"
        label={t("statusPages")}
        description={t("statusPagesDescription")}
        items={choices.statusPages}
        emptyText={t("noStatusPages")}
      />
    </FieldGroup>
  );
}
