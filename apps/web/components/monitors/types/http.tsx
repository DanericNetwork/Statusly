"use client";

import { ChevronDownIcon, GlobeIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useState } from "react";
import { useFormState } from "react-hook-form";
import { z } from "zod";

import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { FieldGroup, FieldLegend, FieldSet } from "@/components/ui/field";
import type { Monitor } from "@/lib/monitors";

import { SelectField, SwitchField, TextareaField, TextInputField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "http" (internal/check/httpcheck): requests a URL and checks the
// answer. Only the URL is required; the rest is under "More settings".

const METHODS = ["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"] as const;
const OPS = ["equals", "contains"] as const;
const MAX_URL = 2048;
const DEFAULT_STATUSES = "200-299";

// "Name: value" per line; blank lines are skipped.
function parseHeaders(text: string): Record<string, string> | null {
  const headers: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (line.trim() === "") continue;
    const colon = line.indexOf(":");
    const name = line.slice(0, colon).trim();
    if (colon < 0 || name === "") return null;
    headers[name] = line.slice(colon + 1).trim();
  }
  return headers;
}

function parseStatuses(text: string): string[] {
  return text.split(/[\s,]+/).filter(Boolean);
}

function validStatus(s: string): boolean {
  const m = /^(\d{3})(?:-(\d{3}))?$/.exec(s);
  if (!m) return false;
  const lo = Number(m[1]);
  const hi = m[2] === undefined ? lo : Number(m[2]);
  return lo >= 100 && hi <= 599 && lo <= hi;
}

function isHttpUrl(s: string): boolean {
  try {
    const u = new URL(s);
    return (u.protocol === "http:" || u.protocol === "https:") && u.host !== "";
  } catch {
    return false;
  }
}

const configSchema = z.object({
  url: z.string().trim().min(1, "urlRequired").max(MAX_URL, "urlTooLong").refine(isHttpUrl, "urlInvalid"),
  method: z.enum(METHODS),
  headers: z.string().refine((s) => parseHeaders(s) !== null, "headersInvalid"),
  body: z.string(),
  accepted_statuses: z
    .string()
    .refine((s) => parseStatuses(s).length > 0, "statusesRequired")
    .refine((s) => parseStatuses(s).every(validStatus), "statusesInvalid"),
  follow_redirects: z.boolean(),
  ignore_tls_errors: z.boolean(),
  basic_auth: z.object({ username: z.string(), password: z.string() }),
  keyword: z.object({ value: z.string(), absent: z.boolean() }),
  json: z.object({ path: z.string(), op: z.enum(OPS), value: z.string() }),
});

type HttpConfig = z.infer<typeof configSchema>;

function newConfig(): HttpConfig {
  return {
    url: "",
    method: "GET",
    headers: "",
    body: "",
    accepted_statuses: DEFAULT_STATUSES,
    follow_redirects: true,
    ignore_tls_errors: false,
    basic_auth: { username: "", password: "" },
    keyword: { value: "", absent: false },
    json: { path: "", op: "equals", value: "" },
  };
}

const text = (v: unknown) => (typeof v === "string" ? v : "");
const object = (v: unknown) => (typeof v === "object" && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

function fromConfig(config: Record<string, unknown>): HttpConfig {
  const base = newConfig();
  const method = text(config.method).toUpperCase();
  const statuses = Array.isArray(config.accepted_statuses) ? config.accepted_statuses.map(String) : null;
  const auth = object(config.basic_auth);
  const keyword = object(config.keyword);
  const json = object(config.json);
  return {
    url: text(config.url),
    method: (METHODS as readonly string[]).includes(method) ? (method as HttpConfig["method"]) : base.method,
    headers: Object.entries(object(config.headers))
      .map(([name, value]) => `${name}: ${text(value)}`)
      .join("\n"),
    body: text(config.body),
    accepted_statuses: statuses ? statuses.join(", ") : base.accepted_statuses,
    follow_redirects: config.follow_redirects !== false,
    ignore_tls_errors: config.ignore_tls_errors === true,
    // The password arrives masked; empty keeps it.
    basic_auth: { username: text(auth.username), password: "" },
    keyword: { value: text(keyword.value), absent: keyword.absent === true },
    json: { path: text(json.path), op: json.op === "contains" ? "contains" : "equals", value: text(json.value) },
  };
}

function toConfig(v: HttpConfig): Record<string, unknown> {
  const config: Record<string, unknown> = {
    url: v.url.trim(),
    method: v.method,
    accepted_statuses: parseStatuses(v.accepted_statuses),
    follow_redirects: v.follow_redirects,
    ignore_tls_errors: v.ignore_tls_errors,
  };
  const headers = parseHeaders(v.headers) ?? {};
  if (Object.keys(headers).length > 0) config.headers = headers;
  if (v.body !== "") config.body = v.body;
  // Without a user name the whole object goes, password and all. An empty
  // password is left out, so the stored one stays.
  if (v.basic_auth.username !== "") {
    config.basic_auth = v.basic_auth.password === "" ? { username: v.basic_auth.username } : v.basic_auth;
  }
  if (v.keyword.value !== "") config.keyword = v.keyword;
  if (v.json.path.trim() !== "") config.json = { ...v.json, path: v.json.path.trim() };
  return config;
}

// The settings under "More settings", for opening it when one is set or
// has an error.
const ADVANCED = [
  "headers",
  "body",
  "accepted_statuses",
  "follow_redirects",
  "ignore_tls_errors",
  "basic_auth",
  "keyword",
  "json",
] as const;

function hasAdvanced(config: Record<string, unknown>): boolean {
  const defaults = toConfig(newConfig());
  const current = toConfig(fromConfig(config));
  return ADVANCED.some((key) => JSON.stringify(current[key]) !== JSON.stringify(defaults[key]));
}

function HttpFields({ monitor }: { monitor: Monitor | null }) {
  const t = useTranslations("HttpMonitor");
  const [open, setOpen] = useState(() => monitor !== null && hasAdvanced(monitor.config));
  const { errors } = useFormState<{ config: Record<string, unknown> }>();
  const advancedError = ADVANCED.some((key) => errors.config?.[key] !== undefined);
  const savedPassword = text(object(monitor?.config.basic_auth).password) !== "";

  return (
    <FieldGroup>
      <TextInputField name="config.url" label={t("url")} type="url" placeholder="https://example.com/health" />
      <SelectField name="config.method" label={t("method")} options={METHODS.map((m) => ({ value: m, label: m }))} />

      <Collapsible open={open || advancedError} onOpenChange={setOpen}>
        <CollapsibleTrigger asChild>
          <Button type="button" variant="ghost" size="sm" className="-ml-2 self-start" disabled={advancedError}>
            <ChevronDownIcon className={open || advancedError ? "rotate-180 transition-transform" : "transition-transform"} />
            {t("more")}
          </Button>
        </CollapsibleTrigger>
        <CollapsibleContent className="mt-4 flex flex-col gap-8">
          <FieldSet>
            <FieldLegend>{t("request")}</FieldLegend>
            <FieldGroup>
              <TextareaField name="config.headers" label={t("headers")} description={t("headersDescription")} placeholder="Authorization: Bearer …" />
              <TextareaField name="config.body" label={t("body")} description={t("bodyDescription")} />
              <TextInputField name="config.basic_auth.username" label={t("username")} autoComplete="off" />
              <TextInputField
                name="config.basic_auth.password"
                label={t("password")}
                type="password"
                autoComplete="new-password"
                description={savedPassword ? t("passwordKept") : undefined}
              />
            </FieldGroup>
          </FieldSet>

          <FieldSet>
            <FieldLegend>{t("answer")}</FieldLegend>
            <FieldGroup>
              <TextInputField
                name="config.accepted_statuses"
                label={t("acceptedStatuses")}
                description={t("acceptedStatusesDescription")}
                placeholder={DEFAULT_STATUSES}
              />
              <SwitchField name="config.follow_redirects" label={t("followRedirects")} description={t("followRedirectsDescription")} />
              <SwitchField name="config.ignore_tls_errors" label={t("ignoreTlsErrors")} description={t("ignoreTlsErrorsDescription")} />
            </FieldGroup>
          </FieldSet>

          <FieldSet>
            <FieldLegend>{t("keywordTitle")}</FieldLegend>
            <FieldGroup>
              <TextInputField name="config.keyword.value" label={t("keyword")} description={t("keywordDescription")} />
              <SwitchField name="config.keyword.absent" label={t("keywordAbsent")} />
            </FieldGroup>
          </FieldSet>

          <FieldSet>
            <FieldLegend>{t("jsonTitle")}</FieldLegend>
            <FieldGroup>
              <TextInputField name="config.json.path" label={t("jsonPath")} description={t("jsonPathDescription")} placeholder="data.status" />
              <SelectField name="config.json.op" label={t("jsonOp")} options={OPS.map((op) => ({ value: op, label: t(`ops.${op}`) }))} />
              <TextInputField name="config.json.value" label={t("jsonValue")} />
            </FieldGroup>
          </FieldSet>
        </CollapsibleContent>
      </Collapsible>
    </FieldGroup>
  );
}

export const http: MonitorTypeDef<HttpConfig> = {
  type: "http",
  icon: GlobeIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: [
    "url",
    "method",
    "headers",
    "body",
    "accepted_statuses",
    "follow_redirects",
    "ignore_tls_errors",
    "basic_auth.username",
    "basic_auth.password",
    "keyword.value",
    "keyword.absent",
    "json.path",
    "json.op",
    "json.value",
  ],
  Fields: HttpFields,
  target: (config) => text(config.url),
};
