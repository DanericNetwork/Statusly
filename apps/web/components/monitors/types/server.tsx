"use client";

import { PlusIcon, ServerIcon, XIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { get, useFieldArray, useFormContext, useFormState, useWatch } from "react-hook-form";
import { z } from "zod";

import { useErrorText } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { FieldDescription, FieldError, FieldGroup, FieldLegend, FieldSet } from "@/components/ui/field";
import {
  DEFAULT_PERCENT,
  newServerConfig,
  SERVER_ALERT_ACTIONS,
  SERVER_METRICS,
  type ServerAlert,
  type ServerAlertAction,
  type ServerMetric,
} from "@/lib/servers";

import { NumberField, SelectField, SwitchField, TextInputField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "server" (internal/check/servercheck): an agent reports the CPU,
// memory, swap, disk, load and network of the server it runs on. Each
// metric has a threshold and an alert: off, notify (a server alert to the
// monitor's notification channels, the monitor stays up) or mark down (the
// monitor goes down), taken once the value has been above the threshold
// for the alert's minutes. A threshold of 0 is off too, so the form shows
// it as off. One disk alert covers every mount. A restart of the server
// can be notified as well.

// Match the backend's limits in servercheck.
const MAX_LOAD = 1000;
const MAX_DISKS = 32;
const MAX_MOUNT_LENGTH = 256;
const MAX_FOR_MINUTES = 1440;

const percent = () => z.number({ error: "numberRequired" }).min(0, "percentRange").max(100, "percentRange");
const loadSchema = z.number({ error: "numberRequired" }).min(0, "loadRange").max(MAX_LOAD, "loadRange");
const minutesSchema = z
  .number({ error: "numberRequired" })
  .int("minutesRange")
  .min(0, "minutesRange")
  .max(MAX_FOR_MINUTES, "minutesRange");

// The setting that holds each metric's threshold.
const THRESHOLD_KEYS = {
  cpu: "cpu_percent",
  memory: "memory_percent",
  swap: "swap_percent",
  disk: "disk_percent",
  load: "load",
} as const satisfies Record<ServerMetric, string>;

const alertSchema = z.object({ action: z.enum(SERVER_ALERT_ACTIONS), for_minutes: minutesSchema });

const diskSchema = z.object({
  mount: z.string().superRefine((s, ctx) => {
    const mount = s.trim();
    if (mount === "") ctx.addIssue({ code: "custom", message: "mountRequired" });
    else if (!mount.startsWith("/")) ctx.addIssue({ code: "custom", message: "mountInvalid" });
    else if (mount.length > MAX_MOUNT_LENGTH) ctx.addIssue({ code: "custom", message: "mountTooLong" });
  }),
  percent: percent(),
});

const settingsSchema = z.object({
  cpu_percent: percent(),
  memory_percent: percent(),
  swap_percent: percent(),
  disk_percent: percent(),
  load: loadSchema,
  disks: z
    .array(diskSchema)
    .max(MAX_DISKS, "tooManyDisks")
    .superRefine((disks, ctx) => {
      const seen = new Set<string>();
      disks.forEach((d, i) => {
        const mount = d.mount.trim();
        if (mount !== "" && seen.has(mount)) ctx.addIssue({ code: "custom", message: "mountTwice", path: [i, "mount"] });
        seen.add(mount);
      });
    }),
  alerts: z.object({ cpu: alertSchema, memory: alertSchema, swap: alertSchema, disk: alertSchema, load: alertSchema }),
  notify_reboot: z.boolean(),
});

// A threshold of 0 is off, so an alert that is on needs one above it.
const configSchema = settingsSchema.superRefine((v, ctx) => {
  for (const metric of SERVER_METRICS) {
    const key = THRESHOLD_KEYS[metric];
    if (v.alerts[metric].action !== "off" && v[key] === 0) {
      ctx.addIssue({ code: "custom", message: "thresholdRequired", path: [key] });
    }
  }
});

type ServerConfig = z.infer<typeof configSchema>;

function newConfig(): ServerConfig {
  return newServerConfig();
}

const number = (v: unknown, fallback: number) => (typeof v === "number" ? v : fallback);
const record = (v: unknown): Record<string, unknown> => (typeof v === "object" && v !== null ? (v as Record<string, unknown>) : {});

const isAction = (v: unknown): v is ServerAlertAction => SERVER_ALERT_ACTIONS.includes(v as ServerAlertAction);

// A setting missing from the config is the backend's default: a threshold
// as a new monitor's, an alert that notifies. A threshold of 0 shows as
// off, which is what it is.
function fromConfig(config: Record<string, unknown>): ServerConfig {
  const defaults = newServerConfig();
  const disks = Array.isArray(config.disks) ? config.disks : [];
  const alerts = record(config.alerts);
  const thresholds = {
    cpu_percent: number(config.cpu_percent, defaults.cpu_percent),
    memory_percent: number(config.memory_percent, defaults.memory_percent),
    swap_percent: number(config.swap_percent, defaults.swap_percent),
    disk_percent: number(config.disk_percent, defaults.disk_percent),
    load: number(config.load, defaults.load),
  };
  const alert = (metric: ServerMetric): ServerAlert => {
    const stored = record(alerts[metric]);
    const action = isAction(stored.action) ? stored.action : "notify";
    return {
      action: thresholds[THRESHOLD_KEYS[metric]] === 0 ? "off" : action,
      for_minutes: number(stored.for_minutes, defaults.alerts[metric].for_minutes),
    };
  };
  return {
    ...thresholds,
    disks: disks
      .filter((d): d is Record<string, unknown> => typeof d === "object" && d !== null)
      .map((d) => ({ mount: typeof d.mount === "string" ? d.mount : "", percent: number(d.percent, DEFAULT_PERCENT) })),
    alerts: { cpu: alert("cpu"), memory: alert("memory"), swap: alert("swap"), disk: alert("disk"), load: alert("load") },
    notify_reboot: typeof config.notify_reboot === "boolean" ? config.notify_reboot : defaults.notify_reboot,
  };
}

// Every setting is sent, so a default the backend changes later doesn't
// change what this monitor checks. An alert that is off keeps its
// threshold, for when it is turned on again.
function toConfig(v: ServerConfig): Record<string, unknown> {
  return {
    cpu_percent: v.cpu_percent,
    memory_percent: v.memory_percent,
    swap_percent: v.swap_percent,
    disk_percent: v.disk_percent,
    load: v.load,
    disks: v.disks.map((d) => ({ mount: d.mount.trim(), percent: d.percent })),
    alerts: Object.fromEntries(
      SERVER_METRICS.map((m) => [m, { action: v.alerts[m].action, for_minutes: v.alerts[m].for_minutes }]),
    ),
    notify_reboot: v.notify_reboot,
  };
}

// One metric: its threshold, its alert and how long the value stays above
// the threshold before the alert acts. Off keeps the numbers, greyed out.
function AlertRow({ metric }: { metric: ServerMetric }) {
  const t = useTranslations("ServerMonitor");
  const { getValues, setValue, clearErrors } = useFormContext();
  const thresholdName = `config.${THRESHOLD_KEYS[metric]}`;
  const minutesName = `config.alerts.${metric}.for_minutes`;
  const off = useWatch({ name: `config.alerts.${metric}.action` }) === "off";
  const thresholdSchema = metric === "load" ? loadSchema : percent();

  function changeAction(action: string) {
    const threshold: unknown = getValues(thresholdName);
    if (action === "off") {
      // A disabled field can't be corrected, so an invalid number left in
      // one goes back to a valid one.
      if (!thresholdSchema.safeParse(threshold).success) setValue(thresholdName, 0);
      if (!minutesSchema.safeParse(getValues(minutesName)).success) setValue(minutesName, newServerConfig().alerts[metric].for_minutes);
      clearErrors([thresholdName, minutesName]);
    } else if (metric !== "load" && !(typeof threshold === "number" && threshold > 0)) {
      // Load has no sensible default; the schema asks for one.
      setValue(thresholdName, DEFAULT_PERCENT);
    }
  }

  return (
    <div role="group" aria-label={t(`metrics.${metric}`)} className="grid items-start gap-3 sm:grid-cols-[minmax(0,1fr)_9rem_7rem]">
      <NumberField
        name={thresholdName}
        label={t(metric)}
        description={metric === "disk" ? t("diskDescription") : metric === "load" ? t("loadDescription") : undefined}
        min={0}
        max={metric === "load" ? MAX_LOAD : 100}
        disabled={off}
      />
      <SelectField
        name={`config.alerts.${metric}.action`}
        label={t("action")}
        options={SERVER_ALERT_ACTIONS.map((a) => ({ value: a, label: t(`actions.${a}`) }))}
        onValueChange={changeAction}
      />
      <NumberField name={minutesName} label={t("forMinutes")} min={0} max={MAX_FOR_MINUTES} disabled={off} />
    </div>
  );
}

// The mounts with a threshold of their own: a row each, added and removed
// here.
function DiskOverrides() {
  const t = useTranslations("ServerMonitor");
  const errorText = useErrorText();
  const { control } = useFormContext();
  const { fields, append, remove } = useFieldArray({ control, name: "config.disks" });
  const { errors } = useFormState({ control, name: "config.disks" });
  // The schema puts a problem with the list as a whole under "root"; the
  // backend's "config.disks" lands on the list itself.
  const listError = errorText(get(errors, "config.disks.root") ?? get(errors, "config.disks"));

  return (
    <FieldSet>
      <FieldLegend>{t("mounts")}</FieldLegend>
      <FieldDescription>{t("mountsDescription")}</FieldDescription>
      {fields.length > 0 && (
        <FieldGroup className="gap-4">
          {fields.map((field, i) => (
            <div key={field.id} className="grid grid-cols-[1fr_8rem_auto] items-start gap-3">
              <TextInputField name={`config.disks.${i}.mount`} label={t("mount")} placeholder="/data" />
              <NumberField name={`config.disks.${i}.percent`} label={t("mountPercent")} min={0} max={100} />
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="mt-6"
                aria-label={t("removeMount", { n: i + 1 })}
                onClick={() => remove(i)}
              >
                <XIcon />
              </Button>
            </div>
          ))}
        </FieldGroup>
      )}
      {listError && <FieldError>{listError}</FieldError>}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="self-start"
        disabled={fields.length >= MAX_DISKS}
        onClick={() => append({ mount: "", percent: DEFAULT_PERCENT })}
      >
        <PlusIcon />
        {t("addMount")}
      </Button>
    </FieldSet>
  );
}

function ServerFields() {
  const t = useTranslations("ServerMonitor");
  return (
    <FieldGroup>
      <FieldSet>
        <FieldLegend>{t("thresholds")}</FieldLegend>
        <FieldDescription>{t("thresholdsDescription")}</FieldDescription>
        <FieldGroup className="gap-5">
          {SERVER_METRICS.map((m) => (
            <AlertRow key={m} metric={m} />
          ))}
        </FieldGroup>
      </FieldSet>
      <DiskOverrides />
      <SwitchField name="config.notify_reboot" label={t("notifyReboot")} description={t("notifyRebootDescription")} />
    </FieldGroup>
  );
}

export const server: MonitorTypeDef<ServerConfig> = {
  type: "server",
  icon: ServerIcon,
  agentOnly: true,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  // The backend names a mount's problem by its row, so every row it could
  // name is listed.
  configFields: [
    "cpu_percent",
    "memory_percent",
    "swap_percent",
    "disk_percent",
    "load",
    ...SERVER_METRICS.flatMap((m) => [`alerts.${m}.action`, `alerts.${m}.for_minutes`]),
    "notify_reboot",
    "disks",
    ...Array.from({ length: MAX_DISKS }, (_, i) => [`disks.${i}.mount`, `disks.${i}.percent`]).flat(),
  ],
  Fields: ServerFields,
  // The server is the agent's own, which the location already names.
  target: () => "",
};
