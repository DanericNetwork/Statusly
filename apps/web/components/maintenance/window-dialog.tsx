"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { SearchIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useMemo, useState } from "react";
import { Controller, FormProvider, useForm, useFormContext, useWatch } from "react-hook-form";
import { toast } from "sonner";

import { useErrorText } from "@/components/form-field";
import { NumberField, SelectField, SwitchField, TextareaField, TextInputField } from "@/components/monitors/fields";
import { monitorType } from "@/components/monitors/types";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useAgentSummaries, useLocationName } from "@/hooks/use-agent-summaries";
import { fieldErrors } from "@/lib/api";
import {
  formField,
  initialValues,
  MAX_DURATION,
  maintenanceApi,
  maintenanceSchema,
  RECURRENCES,
  toInput,
  type MaintenanceLocation,
  type MaintenanceValues,
  type MaintenanceWindow,
} from "@/lib/maintenance";
import { listMonitors, type Monitor } from "@/lib/monitors";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // The window to edit, or null to add one.
  window: MaintenanceWindow | null;
  // Every place monitors run from, for the agent picker.
  locations: MaintenanceLocation[];
  onSaved: (window: MaintenanceWindow) => void;
};

// Adds or edits a maintenance window.
export function WindowDialog({ open, onOpenChange, window, locations, onSaved }: Props) {
  const t = useTranslations("MaintenanceDialog");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 sm:max-w-xl">
        <DialogHeader className="border-b p-5">
          <DialogTitle>{window ? t("editTitle", { title: window.title }) : t("createTitle")}</DialogTitle>
          <DialogDescription>{t("description")}</DialogDescription>
        </DialogHeader>
        <WindowForm key={window?.id ?? "new"} window={window} locations={locations} onSaved={onSaved} />
      </DialogContent>
    </Dialog>
  );
}

export function WindowForm({ window, locations, onSaved }: Pick<Props, "window" | "locations" | "onSaved">) {
  const t = useTranslations("MaintenanceDialog");
  const form = useForm<MaintenanceValues>({ resolver: zodResolver(maintenanceSchema), defaultValues: initialValues(window) });
  const recurrence = useWatch({ control: form.control, name: "recurrence" });
  const [monitors, setMonitors] = useState<Monitor[] | null | "failed">(null);
  const locationName = useLocationName(useAgentSummaries());
  const zones = useMemo(() => {
    const all = Intl.supportedValuesOf("timeZone");
    const current = form.getValues("time_zone");
    return all.includes(current) ? all : [current, ...all];
  }, [form]);

  useEffect(() => {
    let live = true;
    listMonitors().then(
      (list) => live && setMonitors([...list].sort((a, b) => a.name.localeCompare(b.name))),
      () => live && setMonitors("failed"),
    );
    return () => {
      live = false;
    };
  }, []);

  async function submit(values: MaintenanceValues) {
    try {
      const saved = window ? await maintenanceApi.update(window.id, toInput(values)) : await maintenanceApi.create(toInput(values));
      toast.success(t(window ? "saved" : "created", { title: saved.title }));
      onSaved(saved);
    } catch (err) {
      const fields = fieldErrors(err);
      const rest: string[] = [];
      let focused = false;
      for (const [name, message] of Object.entries(fields)) {
        const target = formField(name, values.recurrence);
        if (!target) {
          rest.push(message);
          continue;
        }
        form.setError(target, { type: "server", message }, { shouldFocus: !focused });
        focused = true;
      }
      if (rest.length > 0) toast.error(rest.join(" "));
      else if (Object.keys(fields).length === 0) toast.error(t("saveFailed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex min-h-0 flex-1 flex-col">
        <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto p-5">
          <TextInputField name="title" label={t("title")} placeholder={t("titlePlaceholder")} />
          <TextareaField name="description" label={t("descriptionLabel")} prose />

          <SelectField
            name="recurrence"
            label={t("recurrence")}
            options={RECURRENCES.map((r) => ({ value: r, label: t(`recurrences.${r}`) }))}
          />

          {recurrence === "once" ? (
            <div className="grid gap-4 sm:grid-cols-2">
              <TextInputField type="datetime-local" name="starts_at" label={t("startsAt")} />
              <TextInputField type="datetime-local" name="ends_at" label={t("endsAt")} />
            </div>
          ) : (
            <>
              {recurrence === "weekly" && <WeekdaysField />}
              {recurrence === "monthly" && (
                <NumberField name="day_of_month" label={t("dayOfMonth")} description={t("dayOfMonthDescription")} min={1} max={31} />
              )}
              <div className="grid gap-4 sm:grid-cols-3">
                <TextInputField type="date" name="start_date" label={t("startDate")} />
                <TextInputField type="time" name="start_time" label={t("startTime")} />
                <NumberField
                  name="duration_minutes"
                  label={t("duration")}
                  description={t("durationDescription", { max: MAX_DURATION[recurrence] })}
                  min={1}
                  max={MAX_DURATION[recurrence]}
                />
              </div>
            </>
          )}

          <SelectField name="time_zone" label={t("timeZone")} options={zones.map((z) => ({ value: z, label: z }))} />

          <PickerField
            name="monitor_ids"
            legend={t("monitors")}
            description={t("monitorsDescription")}
            loading={monitors === null}
            failed={monitors === "failed"}
            empty={t("noMonitors")}
            search={t("searchMonitors")}
            noMatch={t("noMonitorsMatch")}
            options={
              Array.isArray(monitors)
                ? monitors.map((m) => ({
                    value: m.id,
                    label: m.name,
                    keywords: [monitorType(m.type)?.target(m.config) ?? "", ...m.tags],
                  }))
                : []
            }
          />
          <PickerField
            name="locations"
            legend={t("agents")}
            description={t("agentsDescription")}
            empty={t("noAgents")}
            search={t("searchAgents")}
            noMatch={t("noAgentsMatch")}
            options={locations.map((l) => ({
              value: l.location,
              label: locationName(l.location),
              hint: t("agentMonitors", { count: l.monitors }),
            }))}
          />

          <FieldGroup>
            <SwitchField name="enabled" label={t("enabled")} description={t("enabledDescription")} />
            <SwitchField name="notify" label={t("notify")} description={t("notifyDescription")} />
          </FieldGroup>
        </div>
        <DialogFooter className="m-0">
          <DialogClose asChild>
            <Button type="button" variant="outline">
              {t("cancel")}
            </Button>
          </DialogClose>
          <Button type="submit" disabled={form.formState.isSubmitting}>
            {window ? t("save") : t("create")}
          </Button>
        </DialogFooter>
      </form>
    </FormProvider>
  );
}

// Sunday to Saturday as toggles, named in the viewer's language.
function WeekdaysField() {
  const t = useTranslations("MaintenanceDialog");
  const format = useFormatter();
  const errorText = useErrorText();
  const { control } = useFormContext<MaintenanceValues>();
  // 2023-01-01 was a Sunday.
  const days = Array.from({ length: 7 }, (_, i) => new Date(Date.UTC(2023, 0, 1 + i)));

  return (
    <Controller
      control={control}
      name="weekdays"
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel>{t("weekdays")}</FieldLabel>
            <ToggleGroup type="multiple" variant="outline" value={field.value} onValueChange={field.onChange} aria-label={t("weekdays")}>
              {days.map((d, i) => (
                <ToggleGroupItem
                  key={i}
                  value={String(i)}
                  aria-label={format.dateTime(d, { weekday: "long", timeZone: "UTC" })}
                >
                  {format.dateTime(d, { weekday: "short", timeZone: "UTC" })}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
            {message && <FieldError>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}

// What a picker shows per monitor or agent. The search matches the label
// and the keywords (a monitor's target and tags), not the hint.
type Option<V> = { value: V; label: string; hint?: string; keywords?: string[] };

// A checkbox per monitor or agent, with a search above them. A ticked one
// the search hides stays ticked.
function PickerField<V extends number | string>({
  name,
  legend,
  description,
  empty,
  search,
  noMatch,
  options,
  loading = false,
  failed = false,
}: {
  name: "monitor_ids" | "locations";
  legend: string;
  description: string;
  empty: string;
  search: string;
  noMatch: string;
  options: Option<V>[];
  loading?: boolean;
  failed?: boolean;
}) {
  const t = useTranslations("MaintenanceDialog");
  const errorText = useErrorText();
  const { control } = useFormContext<MaintenanceValues>();
  const [query, setQuery] = useState("");
  const needle = query.trim().toLowerCase();
  const shown =
    needle === ""
      ? options
      : options.filter((o) => [o.label, ...(o.keywords ?? [])].some((text) => text.toLowerCase().includes(needle)));

  return (
    <FieldSet>
      <FieldLegend>{legend}</FieldLegend>
      <FieldDescription>{description}</FieldDescription>
      <Controller
        control={control}
        name={name}
        render={({ field, fieldState }) => {
          const message = errorText(fieldState.error);
          const value = field.value as V[];
          return (
            <>
              {loading && <Skeleton className="h-10 w-full" />}
              {failed && <p className="text-sm text-muted-foreground">{t("monitorsFailed")}</p>}
              {!loading && !failed && options.length === 0 && <p className="text-sm text-muted-foreground">{empty}</p>}
              {options.length > 0 && (
                <div className="relative">
                  <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    // Enter in a text field would submit the whole window.
                    onKeyDown={(e) => e.key === "Enter" && e.preventDefault()}
                    placeholder={search}
                    aria-label={search}
                    className="pl-8"
                  />
                </div>
              )}
              {options.length > 0 && shown.length === 0 && <p className="text-sm text-muted-foreground">{noMatch}</p>}
              {shown.length > 0 && (
                <FieldGroup data-slot="checkbox-group" className="max-h-48 gap-3 overflow-y-auto">
                  {shown.map((o) => {
                    const id = `${name}-${o.value}`;
                    return (
                      <Field key={o.value} orientation="horizontal">
                        <Checkbox
                          id={id}
                          checked={value.includes(o.value)}
                          onCheckedChange={(on) => field.onChange(on === true ? [...value, o.value] : value.filter((v) => v !== o.value))}
                        />
                        <FieldLabel htmlFor={id} className="font-normal">
                          {o.label}
                          {o.hint && <span className="text-muted-foreground">{o.hint}</span>}
                        </FieldLabel>
                      </Field>
                    );
                  })}
                </FieldGroup>
              )}
              {message && <FieldError>{message}</FieldError>}
            </>
          );
        }}
      />
    </FieldSet>
  );
}
