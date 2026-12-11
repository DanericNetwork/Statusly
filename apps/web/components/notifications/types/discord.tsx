"use client";

import { BotMessageSquareIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useWatch } from "react-hook-form";
import { z } from "zod";

import { SelectField, TextInputField } from "@/components/monitors/fields";
import { FieldGroup } from "@/components/ui/field";
import { MAX_URL } from "@/lib/http";
import type { Channel } from "@/lib/notifications";

import type { ChannelTypeDef } from "./registry";

// Type "discord" (internal/notify/discord): posts every message as an embed
// through a Discord webhook. The webhook URL holds its token, so it is a
// secret: a saved one comes back masked and stays when the field is left
// empty.

// The backend's limits and checks, in internal/notify/discord/config.go.
const MAX_USERNAME = 80;
const HOSTS = ["discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com"];
const WEBHOOK_PATH = /^\/api(\/v[0-9]+)?\/webhooks\/[0-9]+\/[A-Za-z0-9_-]+$/;
const SNOWFLAKE = /^[0-9]{1,20}$/;

function isDiscordWebhookUrl(s: string): boolean {
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return false;
  }
  if (u.protocol !== "https:" || !HOSTS.includes(u.host) || u.username !== "" || u.password !== "" || u.hash !== "") return false;
  if (!WEBHOOK_PATH.test(u.pathname)) return false;
  // A webhook in a forum channel posts in a thread, named by thread_id.
  return [...u.searchParams].every(([key, value]) => key === "thread_id" && SNOWFLAKE.test(value));
}

const configSchema = z
  .object({
    // Empty keeps the saved URL; a new channel needs one.
    url: z.string().trim().max(MAX_URL, "urlTooLong"),
    // Whether the channel has a saved URL. Only the form uses it.
    saved: z.boolean(),
    username: z
      .string()
      .trim()
      .max(MAX_USERNAME, "discordUsernameTooLong")
      .refine((s) => !/discord|clyde/i.test(s), "discordUsernameReserved"),
    mention: z.enum(["none", "here", "role"]),
    role_id: z.string().trim(),
  })
  .superRefine((v, ctx) => {
    if (v.url === "" && !v.saved) ctx.addIssue({ code: "custom", path: ["url"], message: "discordUrlRequired" });
    if (v.url !== "" && !isDiscordWebhookUrl(v.url)) ctx.addIssue({ code: "custom", path: ["url"], message: "discordUrlInvalid" });
    if (v.mention === "role" && !SNOWFLAKE.test(v.role_id)) ctx.addIssue({ code: "custom", path: ["role_id"], message: "discordRoleInvalid" });
  });

type DiscordConfig = z.infer<typeof configSchema>;

const text = (v: unknown) => (typeof v === "string" ? v : "");

function newConfig(): DiscordConfig {
  return { url: "", saved: false, username: "", mention: "none", role_id: "" };
}

function fromConfig(config: Record<string, unknown>): DiscordConfig {
  const mention = text(config.mention);
  return {
    // The URL arrives masked; empty keeps it.
    url: "",
    saved: text(config.url) !== "",
    username: text(config.username),
    mention: mention === "" ? "none" : mention === "@here" ? "here" : "role",
    role_id: mention === "@here" ? "" : mention,
  };
}

function toConfig(v: DiscordConfig): Record<string, unknown> {
  const config: Record<string, unknown> = {};
  // A URL left out is kept.
  if (v.url.trim() !== "") config.url = v.url.trim();
  if (v.username.trim() !== "") config.username = v.username.trim();
  if (v.mention === "here") config.mention = "@here";
  else if (v.mention === "role") config.mention = v.role_id.trim();
  return config;
}

function DiscordFields({ channel }: { channel: Channel | null }) {
  const t = useTranslations("DiscordChannel");
  const saved = text(channel?.config.url);
  const mention = useWatch<{ config: DiscordConfig }, "config.mention">({ name: "config.mention" });

  return (
    <FieldGroup>
      <TextInputField
        name="config.url"
        label={t("url")}
        type="password"
        autoComplete="off"
        placeholder="https://discord.com/api/webhooks/…"
        description={saved ? t("urlKept", { mask: saved }) : t("urlDescription")}
      />
      <TextInputField name="config.username" label={t("username")} placeholder="Statusly" description={t("usernameDescription")} />
      <SelectField
        name="config.mention"
        label={t("mention")}
        description={t("mentionDescription")}
        options={[
          { value: "none", label: t("mentionNone") },
          { value: "here", label: t("mentionHere") },
          { value: "role", label: t("mentionRole") },
        ]}
      />
      {mention === "role" && (
        <TextInputField name="config.role_id" label={t("roleId")} placeholder="123456789012345678" description={t("roleIdDescription")} />
      )}
    </FieldGroup>
  );
}

export const discord: ChannelTypeDef<DiscordConfig> = {
  type: "discord",
  icon: BotMessageSquareIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["url", "username", "mention"],
  Fields: DiscordFields,
  // The URL is masked, which still tells webhooks apart.
  target: (config) => text(config.url),
};
