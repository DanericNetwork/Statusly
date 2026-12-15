"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { Loader2Icon, PlayIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useId, useRef, useState } from "react";
import { Controller, FormProvider, useForm, useFormContext, useWatch, type Resolver } from "react-hook-form";
import { toast } from "sonner";
import { z } from "zod";

import { applyFieldErrors, useErrorText } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
  Field,
  FieldContent,
} from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Sheet, SheetClose, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { useAgentSummaries, useLocationName } from "@/hooks/use-agent-summaries";
import { agentForLocation, compareLocations, MASTER, type AgentSummary } from "@/lib/agents";
import { fieldErrors } from "@/lib/api";
import {
  CONFIRMATIONS,
  createMonitor,
  DEFAULT_CONFIRMATION,
  DEFAULT_INTERVAL,
  DEFAULT_TIMEOUT,
  MAX_INTERVAL,
  MAX_RETRIES,
  MIN_INTERVAL,
  monitorBaseSchema,
  testMonitor,
  timeoutBelowInterval,
  updateMonitor,
  type Monitor,
  type MonitorInput,
  type TestResult,
} from "@/lib/monitors";
import { listChannels } from "@/lib/notifications";

import { ChannelsField, type ChannelsState } from "./channels-field";
import { NumberField, SelectField, TextInputField } from "./fields";
import { StatusDot } from "./status-dot";
import { TagsField } from "./tags-field";
import { MONITOR_TYPES, monitorType, useTypeText, type MonitorTypeDef } from "./types";

type Values = z.infer<typeof monitorBaseSchema> & { config: Record<string, unknown> };

const BASE_FIELDS = [
  "name",
  "type",
  "interval_seconds",
  "timeout_seconds",
  "retries",
  "tags",
  "channel_ids",
  "locations",
  "confirmation",
  "public_url",
] as const;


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
      locations: monitor.locations,
      confirmation: monitor.confirmation,
      public_url: monitor.public_url ?? "",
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
    locations: [MASTER],
    confirmation: DEFAULT_CONFIRMATION,
    public_url: "",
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

  // An agent-only type has no place on this server and runs from one agent:
  // picking it keeps the first agent picked, or else moves "Run from" to an
  // agent, an online one if there is one.
  const firstAgent = agents?.find((a) => a.status === "online") ?? agents?.[0];

  function pickType(next: string) {
    const nextDef = monitorType(next);
    if (!nextDef) return;
    form.setValue("type", next);
    form.setValue("config", nextDef.newConfig());
    form.clearErrors("config");
    if (nextDef.agentOnly) {
      const agent = form.getValues("locations").find((l) => l !== MASTER) ?? (firstAgent && String(firstAgent.id));
      if (agent) form.setValue("locations", [agent]);
    }
  }

  // A test result is about the settings it ran with: changing what the check
  // uses drops it, and drops a test still running too. It says where it ran.
  const [test, setTest] = useState<TestState>({ kind: "idle" });
  const testRun = useRef(0);
  useEffect(
    () =>
      form.subscribe({
        name: ["type", "timeout_seconds", "config"],
        formState: { values: true },
        callback: () => {
          testRun.current++;
          setTest({ kind: "idle" });
        },
      }),
    [form],
  );
  const testable = def !== undefined && !def.pushed && !def.agentOnly;
  // A test runs from this server, or from an online agent picked for it.
  const [testFrom, setTestFrom] = useState(MASTER);
  const testPlaces = [MASTER, ...(agents ?? []).filter((a) => a.status === "online").map((a) => String(a.id))];
  const from = testPlaces.includes(testFrom) ? testFrom : MASTER;

  function toInput(values: Values, def: MonitorTypeDef): MonitorInput {
    return {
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
      locations: def.pushed ? [MASTER] : [...new Set(values.locations)].sort(compareLocations),
      confirmation: values.confirmation,
      public_url: values.public_url.trim(),
      // A new monitor whose channel list didn't load gets the defaults from
      // the backend, as the picker would have.
      ...(monitor !== null || channels.kind === "ready" ? { channel_ids: values.channel_ids } : {}),
    };
  }

  // Puts a 422's problems under their fields; the rest, such as the config
  // as a whole, goes to a toast, or `failed` when there is nothing to show.
  function showErrors(err: unknown, failed: string) {
    const names: string[] = [...BASE_FIELDS, ...(def?.configFields.map((f) => `config.${f}`) ?? [])];
    const applied = applyFieldErrors(err, form.setError, names as (keyof Values)[]);
    const rest = Object.entries(fieldErrors(err))
      .filter(([name]) => !names.includes(name))
      .map(([, message]) => message);
    if (rest.length > 0) toast.error(rest.join(" "));
    else if (!applied) toast.error(failed);
  }

  // Runs the check once with the settings in the form, before saving, so a
  // mistake in them never counts against the monitor's uptime. Only the
  // settings the check uses have to be valid.
  async function runTest() {
    if (!def || !testable || !(await form.trigger(["config", "timeout_seconds"]))) return;
    const run = ++testRun.current;
    setTest({ kind: "running", location: from });
    try {
      const result = await testMonitor(toInput(form.getValues(), def), monitor?.id ?? null, from);
      if (run === testRun.current) setTest({ kind: "done", location: from, result });
    } catch (err) {
      if (run !== testRun.current) return;
      setTest({ kind: "idle" });
      showErrors(err, t("testFailed"));
    }
  }

  async function submit(values: Values) {
    if (!def) return;
    try {
      const input = toInput(values, def);
      const saved = monitor ? await updateMonitor(monitor.id, input) : await createMonitor(input);
      toast.success(t(monitor ? "saved" : def.pushed ? "createdPush" : "created", { name: saved.name }));
      onSaved(saved, monitor === null);
    } catch (err) {
      showErrors(err, t("saveFailed"));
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
            <TextInputField
              name="public_url"
              label={t("publicUrl")}
              description={def?.type === "http" ? t("publicUrlHttpDescription") : t("publicUrlDescription")}
              type="url"
              placeholder="https://example.com"
            />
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
              <LocationsField agents={agents} stored={monitor?.locations ?? null} agentOnly={def?.agentOnly === true} />
            )}
          </FieldSet>

          <ChannelsField state={channels} />
        </div>
        {test.kind !== "idle" && <TestPanel test={test} agents={agents} />}
        <SheetFooter className="flex-row flex-wrap justify-between border-t p-5">
          {testable ? (
            <div className="flex gap-2">
              {testPlaces.length > 1 && <TestFromSelect agents={agents} places={testPlaces} value={from} onChange={setTestFrom} />}
              <Button type="button" variant="outline" disabled={test.kind === "running"} onClick={() => void runTest()}>
                {test.kind === "running" ? <Loader2Icon className="animate-spin" /> : <PlayIcon />}
                {test.kind === "running" ? t("testing") : t("test")}
              </Button>
            </div>
          ) : (
            <span />
          )}
          <div className="flex gap-2">
            <SheetClose asChild>
              <Button type="button" variant="outline">
                {t("cancel")}
              </Button>
            </SheetClose>
            <Button type="submit" disabled={!def || form.formState.isSubmitting}>
              {monitor ? t("save") : t("create")}
            </Button>
          </div>
        </SheetFooter>
      </form>
    </FormProvider>
  );
}

type TestState = { kind: "idle" } | { kind: "running"; location: string } | { kind: "done"; location: string; result: TestResult };

// Where to test from: this server or an online agent.
function TestFromSelect({
  agents,
  places,
  value,
  onChange,
}: {
  agents: readonly AgentSummary[] | null;
  places: string[];
  value: string;
  onChange: (location: string) => void;
}) {
  const t = useTranslations("MonitorEditor");
  const name = useLocationName(agents);
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger aria-label={t("testFrom")} className="max-w-48">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {places.map((p) => (
          <SelectItem key={p} value={p}>
            {name(p)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

// What a test found, or that it is running, and where. Announced to screen
// readers as it changes.
function TestPanel({ test, agents }: { test: Exclude<TestState, { kind: "idle" }>; agents: readonly AgentSummary[] | null }) {
  const t = useTranslations("MonitorEditor");
  const tm = useTranslations("Monitors");
  const format = useFormatter();
  const name = useLocationName(agents);
  const locations = useWatch<Values, "locations">({ name: "locations" });
  const onMaster = test.location === MASTER;
  // Tested here, but checked only from agents, where the result can differ.
  const fromAgents = onMaster && !locations.includes(MASTER);
  return (
    <div role="status" className="flex flex-col gap-1 border-t px-5 py-3 text-sm">
      {test.kind === "running" ? (
        <p className="text-muted-foreground">{onMaster ? t("testRunning") : t("testRunningAgent", { name: name(test.location) })}</p>
      ) : (
        <>
          <p className="flex items-center gap-2">
            <StatusDot status={test.result.status} />
            <span className="font-medium">{tm(`status.${test.result.status}`)}</span>
            <span className="text-muted-foreground tabular-nums">
              {format.number(test.result.latency_ms, { style: "unit", unit: "millisecond", unitDisplay: "short" })}
            </span>
          </p>
          {test.result.message && <p className="break-words">{test.result.message}</p>}
          <p className="text-muted-foreground">
            {onMaster ? t("testNote") : t("testNoteAgent", { name: name(test.location) })}
            {fromAgents && ` ${t("testFromAgents")}`}
          </p>
        </>
      )}
    </div>
  );
}

// The label of a place to run from: an agent that isn't online says so.
function useLocationLabel(agents: readonly AgentSummary[] | null): (location: string) => string {
  const t = useTranslations("MonitorEditor");
  const locationName = useLocationName(agents);
  return (location) => {
    const agent = agentForLocation(location, agents ?? []);
    if (!agent || agent.status === "online") return locationName(location);
    return t(agent.status === "offline" ? "locationOffline" : "locationPending", { name: agent.name });
  };
}

// Where the monitor runs from. An agent-only type runs from one agent;
// another type from this server and online agents, one or more, with the
// rule for when it counts as down once there are several.
function LocationsField({
  agents,
  stored,
  agentOnly,
}: {
  agents: readonly AgentSummary[] | null;
  stored: string[] | null;
  agentOnly: boolean;
}) {
  const t = useTranslations("MonitorEditor");
  const locations = useWatch<Values, "locations">({ name: "locations" });
  if (agentOnly) return <AgentField agents={agents} stored={stored} />;

  const list = agents ?? [];
  const statuses = locations.map((l) => agentForLocation(l, list)?.status);
  const changed = stored !== null && [...stored].sort(compareLocations).join() !== [...locations].sort(compareLocations).join();
  const description = statuses.includes("offline")
    ? t("locationsOfflineHint")
    : statuses.includes("pending")
      ? t("locationsPendingHint")
      : changed
        ? t("locationsChangeHint")
        : t("locationDescription");

  return (
    <>
      <LocationsPicker agents={agents} stored={stored} description={description} />
      {locations.length > 1 && <ConfirmationField />}
    </>
  );
}

// One checkbox per place: this server, the online agents, and the places
// picked or stored that aren't online or that the list doesn't have, such
// as when it didn't load.
function LocationsPicker({
  agents,
  stored,
  description,
}: {
  agents: readonly AgentSummary[] | null;
  stored: string[] | null;
  description: string;
}) {
  const t = useTranslations("MonitorEditor");
  const label = useLocationLabel(agents);
  const errorText = useErrorText();
  const { control } = useFormContext<Values>();
  const picked = useWatch<Values, "locations">({ name: "locations" });
  const list = agents ?? [];
  const kept = new Set([...(stored ?? []), ...picked]);
  const options = [
    MASTER,
    ...list.filter((a) => a.status === "online" || kept.has(String(a.id))).map((a) => String(a.id)),
    ...[...kept].filter((l) => l !== MASTER && !agentForLocation(l, list)),
  ];

  return (
    <Controller
      control={control}
      name="locations"
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        const on = new Set(field.value);
        return (
          <FieldSet data-invalid={fieldState.invalid || undefined}>
            <FieldLegend variant="label">{t("location")}</FieldLegend>
            <FieldDescription>{description}</FieldDescription>
            <FieldGroup data-slot="checkbox-group" className="gap-3">
              {options.map((location) => {
                const id = `location-${location}`;
                return (
                  <Field key={location} orientation="horizontal">
                    <Checkbox
                      id={id}
                      checked={on.has(location)}
                      aria-invalid={fieldState.invalid || undefined}
                      onCheckedChange={(checked) =>
                        field.onChange(checked === true ? [...field.value, location] : field.value.filter((l) => l !== location))
                      }
                    />
                    <FieldLabel htmlFor={id} className="font-normal">
                      {label(location)}
                    </FieldLabel>
                  </Field>
                );
              })}
            </FieldGroup>
            {message && <FieldError>{message}</FieldError>}
          </FieldSet>
        );
      }}
    />
  );
}

// When a monitor with several locations counts as down.
function ConfirmationField() {
  const t = useTranslations("MonitorEditor");
  const confirmation = useWatch<Values, "confirmation">({ name: "confirmation" });
  return (
    <SelectField
      name="confirmation"
      label={t("confirmation")}
      description={t(`confirmationDescription.${confirmation}`)}
      options={CONFIRMATIONS.map((c) => ({ value: c, label: t(`confirmations.${c}`) }))}
    />
  );
}

// The one agent an agent-only type runs from. An agent that isn't online
// says so. The stored agent stays selectable when the list doesn't have
// it, such as when the list didn't load. This server is left out, unless
// the monitor is there now (its agent was revoked), so the field shows
// where it is.
function AgentField({ agents, stored }: { agents: readonly AgentSummary[] | null; stored: string[] | null }) {
  const t = useTranslations("MonitorEditor");
  const label = useLocationLabel(agents);
  const errorText = useErrorText();
  const { control } = useFormContext<Values>();
  const location = useWatch<Values, "locations">({ name: "locations" })[0] ?? "";
  const id = useId();
  const list = agents ?? [];

  const options = [
    ...(location === MASTER ? [MASTER] : []),
    ...list.map((a) => String(a.id)),
    ...(stored ?? []).filter((l) => l !== MASTER && !agentForLocation(l, list)),
  ];

  const status = agentForLocation(location, list)?.status;
  const description =
    status === "offline"
      ? t("locationOfflineHint")
      : status === "pending"
        ? t("locationPendingHint")
        : stored !== null && location !== MASTER && location !== stored[0]
          ? t("locationChangeHint")
          : t("locationAgentOnly");

  return (
    <Controller
      control={control}
      name="locations"
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel htmlFor={id}>{t("location")}</FieldLabel>
            <Select name={field.name} value={field.value[0] ?? ""} onValueChange={(v) => field.onChange([v])}>
              <SelectTrigger
                id={id}
                className="w-full"
                ref={field.ref}
                onBlur={field.onBlur}
                aria-invalid={fieldState.invalid || undefined}
                aria-describedby={message ? `${id}-description ${id}-error` : `${id}-description`}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {options.map((o) => (
                  <SelectItem key={o} value={o}>
                    {label(o)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <FieldDescription id={`${id}-description`}>{description}</FieldDescription>
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}
