"use client";

import { PlusIcon, ServerIcon, XIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { get, useFieldArray, useFormContext, useFormState } from "react-hook-form";
import { z } from "zod";

import { useErrorText } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { FieldDescription, FieldError, FieldGroup, FieldLegend, FieldSet } from "@/components/ui/field";

import { NumberField, TextInputField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "server" (internal/check/servercheck): an agent reports the CPU,
// memory, disk, load and network of the server it runs on, and the monitor
// goes down while a value is above its threshold. A threshold of 0 is off.

// Match the backend's limits in servercheck.
const DEFAULT_PERCENT = 90;
const MAX_LOAD = 1000;
const MAX_DISKS = 32;
const MAX_MOUNT_LENGTH = 256;

const percent = () => z.number({ error: "numberRequired" }).min(0, "percentRange").max(100, "percentRange");

const diskSchema = z.object({
  mount: z.string().superRefine((s, ctx) => {
    const mount = s.trim();
    if (mount === "") ctx.addIssue({ code: "custom", message: "mountRequired" });
    else if (!mount.startsWith("/")) ctx.addIssue({ code: "custom", message: "mountInvalid" });
    else if (mount.length > MAX_MOUNT_LENGTH) ctx.addIssue({ code: "custom", message: "mountTooLong" });
  }),
  percent: percent(),
});

const configSchema = z.object({
  cpu_percent: percent(),
  memory_percent: percent(),
  disk_percent: percent(),
  load: z.number({ error: "numberRequired" }).min(0, "loadRange").max(MAX_LOAD, "loadRange"),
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
});

type ServerConfig = z.infer<typeof configSchema>;

function newConfig(): ServerConfig {
  return { cpu_percent: DEFAULT_PERCENT, memory_percent: DEFAULT_PERCENT, disk_percent: DEFAULT_PERCENT, load: 0, disks: [] };
}

const number = (v: unknown, fallback: number) => (typeof v === "number" ? v : fallback);

function fromConfig(config: Record<string, unknown>): ServerConfig {
  const disks = Array.isArray(config.disks) ? config.disks : [];
  return {
    cpu_percent: number(config.cpu_percent, DEFAULT_PERCENT),
    memory_percent: number(config.memory_percent, DEFAULT_PERCENT),
    disk_percent: number(config.disk_percent, DEFAULT_PERCENT),
    load: number(config.load, 0),
    disks: disks
      .filter((d): d is Record<string, unknown> => typeof d === "object" && d !== null)
      .map((d) => ({ mount: typeof d.mount === "string" ? d.mount : "", percent: number(d.percent, DEFAULT_PERCENT) })),
  };
}

// Every setting is sent, so a default the backend changes later doesn't
// change what this monitor checks.
function toConfig(v: ServerConfig): Record<string, unknown> {
  return {
    cpu_percent: v.cpu_percent,
    memory_percent: v.memory_percent,
    disk_percent: v.disk_percent,
    load: v.load,
    disks: v.disks.map((d) => ({ mount: d.mount.trim(), percent: d.percent })),
  };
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
        <FieldGroup className="grid gap-4 sm:grid-cols-2">
          <NumberField name="config.cpu_percent" label={t("cpu")} description={t("percentOff")} min={0} max={100} />
          <NumberField name="config.memory_percent" label={t("memory")} description={t("percentOff")} min={0} max={100} />
          <NumberField name="config.disk_percent" label={t("disk")} description={t("diskDescription")} min={0} max={100} />
          <NumberField name="config.load" label={t("load")} description={t("loadDescription")} min={0} max={MAX_LOAD} />
        </FieldGroup>
      </FieldSet>
      <DiskOverrides />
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
    "disk_percent",
    "load",
    "disks",
    ...Array.from({ length: MAX_DISKS }, (_, i) => [`disks.${i}.mount`, `disks.${i}.percent`]).flat(),
  ],
  Fields: ServerFields,
  // The server is the agent's own, which the location already names.
  target: () => "",
};
