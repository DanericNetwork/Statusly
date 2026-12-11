"use client";

import { RadarIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { z } from "zod";

import { FieldGroup } from "@/components/ui/field";

import { NumberField, TextInputField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "ping" (internal/check/pingcheck): sends ICMP echo requests to a host
// and is up when at least one reply comes back. The monitor's timeout is
// how long a check waits for the replies.

const DEFAULT_COUNT = 3;
const MAX_COUNT = 5;
const MAX_HOST = 253;

// A host name, or an IPv4 or IPv6 address; the backend has the last word.
// A host with a port is invalid: ping has no port.
function validHost(s: string): boolean {
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(s)) return s.split(".").every((n) => Number(n) <= 255);
  if (s.includes(":")) return /^[0-9a-f:.]+(%[\w.-]+)?$/i.test(s) && s.split(":").length > 2;
  const name = s.endsWith(".") ? s.slice(0, -1) : s;
  return name !== "" && name.split(".").every((label) => /^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$/i.test(label));
}

const configSchema = z.object({
  host: z
    .string()
    .trim()
    .min(1, "hostRequired")
    .max(MAX_HOST, "hostTooLong")
    .refine((s) => !s.includes("/"), "hostWithPath")
    .refine((s) => s.includes("/") || validHost(s), "hostInvalid"),
  count: z.number({ error: "numberRequired" }).int("wholeNumber").min(1, "pingCountRange").max(MAX_COUNT, "pingCountRange"),
});

type PingConfig = z.infer<typeof configSchema>;

function newConfig(): PingConfig {
  return { host: "", count: DEFAULT_COUNT };
}

const text = (v: unknown) => (typeof v === "string" ? v : "");

function fromConfig(config: Record<string, unknown>): PingConfig {
  return { host: text(config.host), count: typeof config.count === "number" ? config.count : DEFAULT_COUNT };
}

function toConfig(v: PingConfig): Record<string, unknown> {
  return { host: v.host.trim(), count: v.count };
}

function PingFields() {
  const t = useTranslations("PingMonitor");
  return (
    <FieldGroup>
      <TextInputField name="config.host" label={t("host")} description={t("hostDescription")} placeholder="192.0.2.1" />
      <NumberField name="config.count" label={t("count")} description={t("countDescription")} min={1} max={MAX_COUNT} />
    </FieldGroup>
  );
}

export const ping: MonitorTypeDef<PingConfig> = {
  type: "ping",
  icon: RadarIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["host", "count"],
  Fields: PingFields,
  target: (config) => text(config.host),
};
