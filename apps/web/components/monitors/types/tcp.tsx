"use client";

import { NetworkIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { z } from "zod";

import { FieldGroup } from "@/components/ui/field";

import { NumberField, TextInputField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "tcp" (internal/check/tcpcheck): connects to a port and closes the
// connection. The monitor's timeout bounds the connect.

const MAX_HOST = 253;
const MAX_PORT = 65535;

// What is wrong with a host, as a "FormErrors" key, or null. The backend
// checks the exact rules; this catches the usual mistakes before sending.
function hostProblem(host: string): string | null {
  if (host === "") return null;
  if (host.includes("/")) return "hostWithPath";
  const inner = host.startsWith("[") && host.endsWith("]") ? host.slice(1, -1) : host;
  const colons = inner.split(":").length - 1;
  // An IPv6 address has at least two colons.
  if (colons >= 2) return /^[0-9a-fA-F:.]+(%[\w.-]+)?$/.test(inner) ? null : "hostInvalid";
  if (colons === 1) return /:\d+$/.test(inner) ? "hostWithPort" : "hostInvalid";
  const labels = inner.replace(/\.$/, "").split(".");
  const valid = labels.every((l) => /^[A-Za-z0-9_](?:[A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?$/.test(l));
  return valid ? null : "hostInvalid";
}

const configSchema = z.object({
  host: z
    .string()
    .trim()
    .min(1, "hostRequired")
    .max(MAX_HOST, "hostTooLong")
    .superRefine((host, ctx) => {
      const problem = hostProblem(host);
      if (problem) ctx.addIssue({ code: "custom", message: problem });
    }),
  port: z.number({ error: "numberRequired" }).int("wholeNumber").min(1, "portRange").max(MAX_PORT, "portRange"),
});

type TcpConfig = z.infer<typeof configSchema>;

// The port starts empty (NaN, see NumberField): there is no sensible default.
function newConfig(): TcpConfig {
  return { host: "", port: Number.NaN };
}

function fromConfig(config: Record<string, unknown>): TcpConfig {
  return {
    host: typeof config.host === "string" ? config.host : "",
    port: typeof config.port === "number" ? config.port : Number.NaN,
  };
}

function toConfig(v: TcpConfig): Record<string, unknown> {
  return { host: v.host.trim(), port: v.port };
}

function TcpFields() {
  const t = useTranslations("TcpMonitor");
  return (
    <FieldGroup className="grid gap-4 sm:grid-cols-[1fr_8rem]">
      <TextInputField name="config.host" label={t("host")} description={t("hostDescription")} placeholder="db.example.com" />
      <NumberField name="config.port" label={t("port")} min={1} max={MAX_PORT} />
    </FieldGroup>
  );
}

// host:port, with an IPv6 address in brackets.
function target(config: Record<string, unknown>): string {
  const host = typeof config.host === "string" ? config.host : "";
  const port = typeof config.port === "number" ? config.port : "";
  return host.includes(":") && !host.startsWith("[") ? `[${host}]:${port}` : `${host}:${port}`;
}

export const tcp: MonitorTypeDef<TcpConfig> = {
  type: "tcp",
  icon: NetworkIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["host", "port"],
  Fields: TcpFields,
  target,
};
