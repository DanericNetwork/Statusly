"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { FormProvider, useForm, useWatch, type Resolver } from "react-hook-form";
import { toast } from "sonner";
import { z } from "zod";

import { applyFieldErrors } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet, FieldTitle, Field, FieldContent } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Sheet, SheetClose, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { useAgentSummaries, useLocationName } from "@/hooks/use-agent-summaries";
import { agentForLocation, MASTER, type AgentSummary } from "@/lib/agents";
import { fieldErrors } from "@/lib/api";
import {
  createMonitor,
  DEFAULT_INTERVAL,
  DEFAULT_TIMEOUT,
  MAX_INTERVAL,
  MAX_RETRIES,
  MIN_INTERVAL,
  monitorBaseSchema,
  timeoutBelowInterval,
  updateMonitor,
  type Monitor,
  type MonitorInput,
} from "@/lib/monitors";
import { listChannels } from "@/lib/notifications";

import { ChannelsField, type ChannelsState } from "./channels-field";
import { NumberField, SelectField, TextInputField } from "./fields";
import { TagsField } from "./tags-field";
import { MONITOR_TYPES, monitorType, useTypeText } from "./types";

type Values = z.infer<typeof monitorBaseSchema> & { config: Record<string, unknown> };

const BASE_FIELDS = ["name", "type", "interval_seconds", "timeout_seconds", "retries", "tags", "channel_ids", "location"] as const;

function initialValues(monitor: Monitor | null): Values {
  if (monitor) {
    return {
      name: monitor.name,
      type: monitor.type,
      interval_seconds: monitor.interval_seconds,
      timeout_seconds: monitor.timeout_seconds,
      retries: monitor.retries,
      tags: monitor.tags,
      channel_ids: monitor.channel_ids,
      location: monitor.location,
      config: monitorType(monitor.type)?.fromConfig(monitor.config) ?? monitor.config,
    };
  }
  const def = MONITOR_TYPES[0];
  return {
    name: "",
    type: def.type,
    interval_seconds: DEFAULT_INTERVAL,
    timeout_seconds: DEFAULT_TIMEOUT,
    retries: 0,
    tags: [],
    // The default channels, once they are loaded.
    channel_ids: [],
    location: MASTER,
    config: def.newConfig(),
  };
}

// The schema follows the chosen type, so its config is checked with the
// type's own schema. A push type has no timeout to check.
const resolver: Resolver<Values> = (values, context, options) => {
  const def = monitorType(values.type);
  const base = monitorBaseSchema.extend({ config: def?.configSchema ?? z.record(z.string(), z.unknown()) });
  const schema = def?.pushed ? base : base.superRefine(timeoutBelowInterval);
  return (zodResolver(schema) as unknown as Resolver<Values>)(values, context, options);
};

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // The monitor to edit, or null to add one.
  monitor: Monitor | null;
  // Tags already in use, offered as suggestions.
  knownTags: readonly string[];
  onSaved: (monitor: Monitor, created: boolean) => void;
  // The monitor changed while the editor stays open, such as by a new push
  // token.
  onChanged: (monitor: Monitor) => void;
};

// Adds or edits a monitor in a sheet. The fields under the type picker come
// from the chosen type (see components/monitors/types).
export function MonitorEditor({ open, onOpenChange, monitor, knownTags, onSaved, onChanged }: Props) {
  const t = useTranslations("MonitorEditor");

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent showCloseButton={false} className="w-full gap-0 data-[side=right]:sm:max-w-xl">
        <SheetHeader className="border-b p-5">
          <SheetTitle>{monitor ? t("editTitle", { name: monitor.name }) : t("createTitle")}</SheetTitle>
          <SheetDescription>{monitor ? t("editDescription") : t("createDescription")}</SheetDescription>
        </SheetHeader>
        {/* The sheet unmounts its content when closed, so every opening starts from the monitor as stored. */}
        <EditorForm key={monitor?.id ?? "new"} monitor={monitor} knownTags={knownTags} onSaved={onSaved} onChanged={onChanged} />
      </SheetContent>
    </Sheet>
  );
}

function EditorForm({ monitor, knownTags, onSaved, onChanged }: Omit<Props, "open" | "onOpenChange">) {
  const t = useTranslations("MonitorEditor");
  const typeText = useTypeText();
  const form = useForm<Values>({ resolver, defaultValues: initialValues(monitor) });
  const type = useWatch({ control: form.control, name: "type" });
  const def = monitorType(type);
  const [channels, setChannels] = useState<ChannelsState>({ kind: "loading" });
  const isNew = monitor === null;
  const agents = useAgentSummaries();

  // A new monitor starts with the default channels picked, unless the
  // picks were changed before the list arrived.
  useEffect(() => {
    let current = true;
    listChannels().then(
      (list) => {
        if (!current) return;
        setChannels({ kind: "ready", channels: list });
        if (isNew && !form.getFieldState("channel_ids").isDirty) {
          form.setValue("channel_ids", list.filter((c) => c.is_default).map((c) => c.id));
        }
      },
      () => current && setChannels({ kind: "failed" }),
    );
    return () => {
      current = false;
    };
  }, [form, isNew]);

  // An agent-only type has no place on this server: picking it moves "Run
  // from" to an agent, an online one if there is one.
  const firstAgent = agents?.find((a) => a.status === "online") ?? agents?.[0];

  function pickType(next: string) {
    const nextDef = monitorType(next);
    if (!nextDef) return;
    form.setValue("type", next);
    form.setValue("config", nextDef.newConfig());
    form.clearErrors("config");
    if (nextDef.agentOnly && form.getValues("location") === MASTER && firstAgent) {
      form.setValue("location", String(firstAgent.id));
    }
  }

  async function submit(values: Values) {
    if (!def) return;
    const input: MonitorInput = {
      name: values.name.trim(),
      type: values.type,
      config: def.toConfig(values.config),
      interval_seconds: values.interval_seconds,
      // A push monitor's timeout is hidden and unused, but the backend
      // still wants one shorter than the interval.
      timeout_seconds: def.pushed
        ? Math.max(1, Math.min(values.timeout_seconds, values.interval_seconds - 1))
        : values.timeout_seconds,
      retries: values.retries,
      tags: values.tags,
      // A push monitor is called, not checked, so only this server has it.
      location: def.pushed ? MASTER : values.location,
      // A new monitor whose channel list didn't load gets the defaults from
      // the backend, as the picker would have.
      ...(monitor !== null || channels.kind === "ready" ? { channel_ids: values.channel_ids } : {}),
    };
    try {
      const saved = monitor ? await updateMonitor(monitor.id, input) : await createMonitor(input);
      toast.success(t(monitor ? "saved" : def.pushed ? "createdPush" : "created", { name: saved.name }));
      onSaved(saved, monitor === null);
    } catch (err) {
      const names: string[] = [...BASE_FIELDS, ...def.configFields.map((f) => `config.${f}`)];
      const applied = applyFieldErrors(err, form.setError, names as (keyof Values)[]);
      // Problems with no field of their own, such as the config as a whole.
      const rest = Object.entries(fieldErrors(err))
        .filter(([name]) => !names.includes(name))
        .map(([, message]) => message);
      if (rest.length > 0) toast.error(rest.join(" "));
      else if (!applied) toast.error(t("saveFailed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex min-h-0 flex-1 flex-col">
        <div className="flex min-h-0 flex-1 flex-col gap-8 overflow-y-auto p-5">
          {monitor === null && (
            <FieldSet>
              <FieldLegend variant="label">{t("type")}</FieldLegend>
              <RadioGroup value={type} onValueChange={pickType} className="grid-cols-1 sm:grid-cols-2">
                {MONITOR_TYPES.map((d) => {
                  const disabled = d.agentOnly === true && !firstAgent;
                  return (
                    <FieldLabel key={d.type} htmlFor={`type-${d.type}`}>
                      <Field orientation="horizontal" data-disabled={disabled || undefined}>
                        <d.icon className="size-4 shrink-0 text-muted-foreground" />
                        <FieldContent>
                          <FieldTitle>{typeText.name(d.type)}</FieldTitle>
                          <FieldDescription>
                            {typeText.description(d.type)}
                            {disabled && ` ${t("typeNeedsAgent")}`}
                          </FieldDescription>
                        </FieldContent>
                        <RadioGroupItem value={d.type} id={`type-${d.type}`} disabled={disabled} />
                      </Field>
                    </FieldLabel>
                  );
                })}
              </RadioGroup>
            </FieldSet>
          )}

          <FieldGroup>
            <TextInputField name="name" label={t("name")} placeholder={t("namePlaceholder")} />
            <TagsField name="tags" label={t("tags")} description={t("tagsDescription")} known={knownTags} />
          </FieldGroup>

          {def ? (
            <def.Fields monitor={monitor} onMonitorChange={onChanged} />
          ) : (
            <p className="text-sm text-muted-foreground">{t("unknownType", { type })}</p>
          )}

          <FieldSet>
            <FieldLegend>{t("checking")}</FieldLegend>
            <FieldGroup className={def?.pushed ? "grid gap-4 sm:grid-cols-2" : "grid gap-4 sm:grid-cols-3"}>
              <NumberField
                name="interval_seconds"
                label={t("interval")}
                description={def?.pushed ? t("pushIntervalDescription") : t("intervalDescription")}
                min={MIN_INTERVAL}
                max={MAX_INTERVAL}
              />
              {!def?.pushed && <NumberField name="timeout_seconds" label={t("timeout")} description={t("timeoutDescription")} min={1} />}
              <NumberField
                name="retries"
                label={t("retries")}
                description={def?.pushed ? t("pushRetriesDescription") : t("retriesDescription")}
                min={0}
                max={MAX_RETRIES}
              />
            </FieldGroup>
            {def?.pushed ? (
              <FieldDescription>{t("pushLocation")}</FieldDescription>
            ) : (
              <LocationField agents={agents} stored={monitor?.location ?? null} agentOnly={def?.agentOnly === true} />
            )}
          </FieldSet>

          <ChannelsField state={channels} />
        </div>
        <SheetFooter className="flex-row justify-end border-t p-5">
          <SheetClose asChild>
            <Button type="button" variant="outline">
              {t("cancel")}
            </Button>
          </SheetClose>
          <Button type="submit" disabled={!def || form.formState.isSubmitting}>
            {monitor ? t("save") : t("create")}
          </Button>
        </SheetFooter>
      </form>
    </FormProvider>
  );
}

// Where the monitor runs from: this server or one agent. An agent that
// isn't online says so. The stored place stays selectable when the list
// doesn't have it, such as when the list didn't load. An agent-only type
// leaves this server out, unless the monitor is there now (its agent was
// revoked), so the field shows where it is.
function LocationField({
  agents,
  stored,
  agentOnly,
}: {
  agents: readonly AgentSummary[] | null;
  stored: string | null;
  agentOnly: boolean;
}) {
  const t = useTranslations("MonitorEditor");
  const locationName = useLocationName(agents);
  const location = useWatch<Values, "location">({ name: "location" });
  const list = agents ?? [];

  const options = [
    ...(agentOnly && location !== MASTER ? [] : [{ value: MASTER, label: locationName(MASTER) }]),
    ...list.map((a) => ({
      value: String(a.id),
      label:
        a.status === "online"
          ? a.name
          : t(a.status === "offline" ? "locationOffline" : "locationPending", { name: a.name }),
    })),
  ];
  if (stored !== null && stored !== MASTER && !agentForLocation(stored, list)) {
    options.push({ value: stored, label: locationName(stored) });
  }

  const status = agentForLocation(location, list)?.status;
  const description =
    status === "offline"
      ? t("locationOfflineHint")
      : status === "pending"
        ? t("locationPendingHint")
        : agentOnly && location === MASTER
          ? t("locationAgentOnly")
          : stored !== null && location !== stored
            ? t("locationChangeHint")
            : agentOnly
              ? t("locationAgentOnly")
              : t("locationDescription");

  return <SelectField name="location" label={t("location")} description={description} options={options} />;
}
