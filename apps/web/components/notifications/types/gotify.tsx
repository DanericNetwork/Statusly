"use client";

import { BellDotIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { z } from "zod";

import { NumberField, TextInputField } from "@/components/monitors/fields";
import { FieldGroup } from "@/components/ui/field";
import { isServerUrl, MAX_URL } from "@/lib/http";
import type { Channel } from "@/lib/notifications";

import type { ChannelTypeDef } from "./registry";

// Type "gotify" (internal/notify/gotify): sends every message to a Gotify
// server as one of its applications. The app token is a secret: a saved one
// comes back masked and stays when the field is left empty.

// The backend's limits and defaults, in internal/notify/gotify/config.go.
const MAX_SECRET = 256;
const DOWN_PRIORITY = 8;
const UP_PRIORITY = 5;

const priority = () =>
  z.number({ error: "numberRequired" }).int("wholeNumber").min(0, "gotifyPriorityRange").max(10, "gotifyPriorityRange");

const configSchema = z
  .object({
    server: z.string().trim().min(1, "urlRequired").max(MAX_URL, "urlTooLong").refine(isServerUrl, "serverUrlInvalid"),
    // Empty keeps the saved token; a new channel needs one.
    token: z.string().trim().max(MAX_SECRET, "secretTooLong").refine((s) => !/\s/.test(s), "tokenWithSpaces"),
    // Whether the channel has a saved token. Only the form uses it.
    saved: z.boolean(),
    down_priority: priority(),
    up_priority: priority(),
  })
  .superRefine((v, ctx) => {
    if (v.token === "" && !v.saved) ctx.addIssue({ code: "custom", path: ["token"], message: "tokenRequired" });
  });

type GotifyConfig = z.infer<typeof configSchema>;

const text = (v: unknown) => (typeof v === "string" ? v : "");
const number = (v: unknown, fallback: number) => (typeof v === "number" ? v : fallback);

function fromConfig(config: Record<string, unknown>): GotifyConfig {
  return {
    server: text(config.server),
    // The token arrives masked; empty keeps it.
    token: "",
    saved: text(config.token) !== "",
    down_priority: number(config.down_priority, DOWN_PRIORITY),
    up_priority: number(config.up_priority, UP_PRIORITY),
  };
}

function toConfig(v: GotifyConfig): Record<string, unknown> {
  const config: Record<string, unknown> = { server: v.server.trim(), down_priority: v.down_priority, up_priority: v.up_priority };
  // A token left out is kept.
  if (v.token !== "") config.token = v.token.trim();
  return config;
}

function GotifyFields({ channel }: { channel: Channel | null }) {
  const t = useTranslations("GotifyChannel");
  const saved = text(channel?.config.token);

  return (
    <FieldGroup>
      <TextInputField name="config.server" label={t("server")} type="url" placeholder="https://gotify.example.com" />
      <TextInputField
        name="config.token"
        label={t("token")}
        type="password"
        autoComplete="off"
        description={saved ? t("tokenKept", { mask: saved }) : t("tokenDescription")}
      />
      <NumberField name="config.down_priority" label={t("downPriority")} min={0} max={10} description={t("priorityDescription")} />
      <NumberField name="config.up_priority" label={t("upPriority")} min={0} max={10} />
    </FieldGroup>
  );
}

export const gotify: ChannelTypeDef<GotifyConfig> = {
  type: "gotify",
  icon: BellDotIcon,
  configSchema,
  newConfig: () => ({ server: "", token: "", saved: false, down_priority: DOWN_PRIORITY, up_priority: UP_PRIORITY }),
  fromConfig,
  toConfig,
  configFields: ["server", "token", "down_priority", "up_priority"],
  Fields: GotifyFields,
  target: (config) => {
    const server = text(config.server);
    try {
      return new URL(server).host;
    } catch {
      return server;
    }
  },
};
