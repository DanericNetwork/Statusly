"use client";

import { HashIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { z } from "zod";

import { TextInputField } from "@/components/monitors/fields";
import { FieldGroup } from "@/components/ui/field";
import { MAX_URL } from "@/lib/http";
import type { Channel } from "@/lib/notifications";

import type { ChannelTypeDef } from "./registry";

// Type "slack" (internal/notify/slack): posts every message as Block Kit
// blocks through a Slack incoming webhook. The webhook URL holds its token,
// so it is a secret: a saved one comes back masked and stays when the field
// is left empty.

// The backend's checks, in internal/notify/slack/config.go.
const HOSTS = ["hooks.slack.com", "hooks.slack-gov.com"];
const WEBHOOK_PATH = /^\/services\/[A-Z0-9]+\/[A-Z0-9]+\/[A-Za-z0-9]+$/;

function isSlackWebhookUrl(s: string): boolean {
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return false;
  }
  return (
    u.protocol === "https:" &&
    HOSTS.includes(u.host) &&
    u.username === "" &&
    u.password === "" &&
    !s.includes("?") &&
    !s.includes("#") &&
    WEBHOOK_PATH.test(u.pathname)
  );
}

const configSchema = z
  .object({
    // Empty keeps the saved URL; a new channel needs one.
    url: z.string().trim().max(MAX_URL, "urlTooLong"),
    // Whether the channel has a saved URL. Only the form uses it.
    saved: z.boolean(),
  })
  .superRefine((v, ctx) => {
    if (v.url === "" && !v.saved) ctx.addIssue({ code: "custom", path: ["url"], message: "slackUrlRequired" });
    if (v.url !== "" && !isSlackWebhookUrl(v.url)) ctx.addIssue({ code: "custom", path: ["url"], message: "slackUrlInvalid" });
  });

type SlackConfig = z.infer<typeof configSchema>;

const text = (v: unknown) => (typeof v === "string" ? v : "");

function newConfig(): SlackConfig {
  return { url: "", saved: false };
}

function fromConfig(config: Record<string, unknown>): SlackConfig {
  // The URL arrives masked; empty keeps it.
  return { url: "", saved: text(config.url) !== "" };
}

function toConfig(v: SlackConfig): Record<string, unknown> {
  // A URL left out is kept.
  return v.url.trim() === "" ? {} : { url: v.url.trim() };
}

function SlackFields({ channel }: { channel: Channel | null }) {
  const t = useTranslations("SlackChannel");
  const saved = text(channel?.config.url);

  return (
    <FieldGroup>
      <TextInputField
        name="config.url"
        label={t("url")}
        type="password"
        autoComplete="off"
        placeholder="https://hooks.slack.com/services/…"
        description={saved ? t("urlKept", { mask: saved }) : t("urlDescription")}
      />
    </FieldGroup>
  );
}

export const slack: ChannelTypeDef<SlackConfig> = {
  type: "slack",
  icon: HashIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["url"],
  Fields: SlackFields,
  // The URL is masked, which still tells webhooks apart.
  target: (config) => text(config.url),
};
