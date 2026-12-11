"use client";

import { WebhookIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useWatch } from "react-hook-form";
import { z } from "zod";

import { SwitchField, TextareaField, TextInputField } from "@/components/monitors/fields";
import { FieldGroup } from "@/components/ui/field";
import { headersText, isHttpUrl, MAX_URL, parseHeaders } from "@/lib/http";
import type { Channel } from "@/lib/notifications";

import type { ChannelTypeDef } from "./registry";

// Type "webhook" (internal/notify/webhook): POSTs every message as JSON to a
// URL, signed when it has a secret. Only the URL is required.

// The backend's limit on the secret.
const MAX_SECRET = 256;

const configSchema = z.object({
  url: z.string().trim().min(1, "urlRequired").max(MAX_URL, "urlTooLong").refine(isHttpUrl, "urlInvalid"),
  headers: z.string().refine((s) => parseHeaders(s) !== null, "headersInvalid"),
  // Empty keeps the saved secret, unless clear_secret is set.
  secret: z.string().max(MAX_SECRET, "secretTooLong"),
  clear_secret: z.boolean(),
});

type WebhookConfig = z.infer<typeof configSchema>;

const text = (v: unknown) => (typeof v === "string" ? v : "");
const object = (v: unknown) => (typeof v === "object" && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

function newConfig(): WebhookConfig {
  return { url: "", headers: "", secret: "", clear_secret: false };
}

function fromConfig(config: Record<string, unknown>): WebhookConfig {
  // The secret arrives masked; empty keeps it.
  return { url: text(config.url), headers: headersText(object(config.headers)), secret: "", clear_secret: false };
}

function toConfig(v: WebhookConfig): Record<string, unknown> {
  const config: Record<string, unknown> = { url: v.url.trim() };
  const headers = parseHeaders(v.headers) ?? {};
  if (Object.keys(headers).length > 0) config.headers = headers;
  // A secret left out is kept; "" removes it.
  if (v.secret !== "") config.secret = v.secret;
  else if (v.clear_secret) config.secret = "";
  return config;
}

function WebhookFields({ channel }: { channel: Channel | null }) {
  const t = useTranslations("WebhookChannel");
  const saved = text(channel?.config.secret);
  const typed = useWatch<{ config: WebhookConfig }, "config.secret">({ name: "config.secret" });

  return (
    <FieldGroup>
      <TextInputField name="config.url" label={t("url")} type="url" placeholder="https://example.com/hooks/statusly" />
      <TextareaField name="config.headers" label={t("headers")} description={t("headersDescription")} placeholder="Authorization: Bearer …" />
      <TextInputField
        name="config.secret"
        label={t("secret")}
        type="password"
        autoComplete="new-password"
        description={saved ? t("secretKept", { mask: saved }) : t("secretDescription")}
      />
      {saved && typed === "" && <SwitchField name="config.clear_secret" label={t("clearSecret")} />}
    </FieldGroup>
  );
}

export const webhook: ChannelTypeDef<WebhookConfig> = {
  type: "webhook",
  icon: WebhookIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["url", "headers", "secret"],
  Fields: WebhookFields,
  target: (config) => {
    const url = text(config.url);
    try {
      return new URL(url).host;
    } catch {
      return url;
    }
  },
};
