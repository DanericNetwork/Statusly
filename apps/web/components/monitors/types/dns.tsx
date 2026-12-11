"use client";

import { NetworkIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useWatch } from "react-hook-form";
import { z } from "zod";

import { FieldGroup } from "@/components/ui/field";

import { SelectField, TextInputField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "dns" (internal/check/dnscheck): looks up one record type of a domain
// and, when an expected value is set, checks that one of the records has it.

const RECORD_TYPES = ["A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV"] as const;
type RecordType = (typeof RECORD_TYPES)[number];

const MAX_NAME = 253;
const MAX_EXPECTED = 1000;

// A label as the backend takes it: letters, digits, hyphens (not at either
// end) and underscores, as in _dmarc.
const LABEL = /^(?!-)[A-Za-z0-9_-]{1,63}(?<!-)$/;

function isIPv4(s: string): boolean {
  const parts = s.split(".");
  return parts.length === 4 && parts.every((p) => /^(0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255);
}

// The URL parser knows IPv6 addresses in all their forms.
function isIPv6(s: string): boolean {
  if (!s.includes(":")) return false;
  try {
    return new URL(`http://[${s}]/`).hostname !== "";
  } catch {
    return false;
  }
}

function isDomainName(s: string): boolean {
  if (isIPv4(s) || isIPv6(s)) return false;
  return s.replace(/\.$/, "").split(".").every((label) => LABEL.test(label));
}

// "IP", "IP:port" or "[IPv6]:port"; empty means the system's resolver.
function isResolver(s: string): boolean {
  if (s === "") return true;
  const m = /^(?:\[(.+)\]|([^:]+)):(\d{1,5})$/.exec(s);
  if (!m) return isIPv4(s) || isIPv6(s.replace(/^\[(.*)\]$/, "$1"));
  const port = Number(m[3]);
  return (m[1] !== undefined ? isIPv6(m[1]) : isIPv4(m[2])) && port >= 1 && port <= 65535;
}

// What an expected value must be for each record type, or "" when it fits.
function expectedProblem(type: RecordType, value: string): string {
  const v = value.trim();
  switch (type) {
    case "A":
      return isIPv4(v) ? "" : "expectedIPv4";
    case "AAAA":
      return isIPv6(v) ? "" : "expectedIPv6";
    case "TXT":
      return value.length <= MAX_EXPECTED ? "" : "expectedTooLong";
    default:
      return isDomainName(v) && v.length <= MAX_NAME ? "" : "expectedHost";
  }
}

const configSchema = z
  .object({
    hostname: z.string().trim().min(1, "hostnameRequired").max(MAX_NAME, "hostnameTooLong").refine(isDomainName, "hostnameInvalid"),
    record_type: z.enum(RECORD_TYPES),
    resolver: z.string().trim().refine(isResolver, "resolverInvalid"),
    expected: z.string(),
  })
  .superRefine((v, ctx) => {
    if (v.expected === "") return;
    const problem = expectedProblem(v.record_type, v.expected);
    if (problem !== "") ctx.addIssue({ code: "custom", path: ["expected"], message: problem });
  });

type DnsConfig = z.infer<typeof configSchema>;

function newConfig(): DnsConfig {
  return { hostname: "", record_type: "A", resolver: "", expected: "" };
}

const text = (v: unknown) => (typeof v === "string" ? v : "");

function recordType(v: unknown): RecordType {
  const type = text(v).toUpperCase();
  return (RECORD_TYPES as readonly string[]).includes(type) ? (type as RecordType) : "A";
}

function fromConfig(config: Record<string, unknown>): DnsConfig {
  return {
    hostname: text(config.hostname),
    record_type: recordType(config.record_type),
    resolver: text(config.resolver),
    expected: text(config.expected),
  };
}

function toConfig(v: DnsConfig): Record<string, unknown> {
  const config: Record<string, unknown> = { hostname: v.hostname.trim(), record_type: v.record_type };
  if (v.resolver.trim() !== "") config.resolver = v.resolver.trim();
  // A TXT record is compared whole, spaces included.
  const expected = v.record_type === "TXT" ? v.expected : v.expected.trim();
  if (expected !== "") config.expected = expected;
  return config;
}

function DnsFields() {
  const t = useTranslations("DnsMonitor");
  const type = useWatch<{ config: DnsConfig }, "config.record_type">({ name: "config.record_type" });

  return (
    <FieldGroup>
      <TextInputField name="config.hostname" label={t("hostname")} placeholder="example.com" />
      <SelectField
        name="config.record_type"
        label={t("recordType")}
        options={RECORD_TYPES.map((r) => ({ value: r, label: t(`types.${r}`) }))}
      />
      <TextInputField
        name="config.expected"
        label={t("expected")}
        description={`${t(`expectedDescription.${recordType(type)}`)} ${t("expectedHint")}`}
      />
      <TextInputField
        name="config.resolver"
        label={t("resolver")}
        description={t("resolverDescription")}
        placeholder={t("resolverPlaceholder")}
      />
    </FieldGroup>
  );
}

export const dns: MonitorTypeDef<DnsConfig> = {
  type: "dns",
  icon: NetworkIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["hostname", "record_type", "resolver", "expected"],
  Fields: DnsFields,
  target: (config) => `${text(config.hostname)} (${recordType(config.record_type)})`,
};
