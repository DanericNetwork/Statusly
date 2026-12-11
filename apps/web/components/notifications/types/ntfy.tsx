"use client";

import { BellRingIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useWatch } from "react-hook-form";
import { z } from "zod";

import { SelectField, TextInputField } from "@/components/monitors/fields";
import { TagsField } from "@/components/monitors/tags-field";
import { FieldGroup } from "@/components/ui/field";
import { isHttpUrl, isServerUrl, MAX_URL } from "@/lib/http";
import type { Channel } from "@/lib/notifications";

import type { ChannelTypeDef } from "./registry";

// Type "ntfy" (internal/notify/ntfy): publishes every message to a topic on
// an ntfy server, ntfy.sh unless another is set. A server or topic that
// needs logging in takes an access token or a username and password; the
// token and the password are secrets: a saved one comes back masked and
// stays when its field is left empty.

// The backend's limits and checks, in internal/notify/ntfy/config.go.
const NTFY_SERVER = "https://ntfy.sh";
const TOPIC = /^[-_A-Za-z0-9]{1,64}$/;
const MAX_SECRET = 256;
const MAX_USERNAME = 128;
const MAX_TAGS = 20;
const MAX_TAG = 40;
// ntfy's priorities, 1 (min) to 5 (max), and the backend's defaults.
const PRIORITIES = ["1", "2", "3", "4", "5"] as const;
const DOWN_PRIORITY = "4";
const UP_PRIORITY = "3";

const configSchema = z
  .object({
    server: z.string().trim().min(1, "urlRequired").max(MAX_URL, "urlTooLong").refine(isServerUrl, "serverUrlInvalid"),
    topic: z.string().trim().min(1, "ntfyTopicRequired").regex(TOPIC, "ntfyTopicInvalid"),
    auth: z.enum(["none", "token", "basic"]),
    // Empty keeps the saved token or password; whether there is one is
    // only for the form.
    token: z.string().trim().max(MAX_SECRET, "secretTooLong").refine((s) => !/\s/.test(s), "tokenWithSpaces"),
    saved_token: z.boolean(),
    username: z.string().trim().max(MAX_USERNAME, "ntfyUsernameTooLong").refine((s) => !s.includes(":"), "ntfyUsernameColon"),
    password: z.string().max(MAX_SECRET, "secretTooLong"),
    saved_password: z.boolean(),
    down_priority: z.enum(PRIORITIES),
    up_priority: z.enum(PRIORITIES),
    tags: z.array(z.string().max(MAX_TAG, "tagTooLong")).max(MAX_TAGS, "tooManyTags"),
    click: z
      .string()
      .trim()
      .max(MAX_URL, "urlTooLong")
      .refine((s) => s === "" || isHttpUrl(s), "urlInvalid"),
  })
  .superRefine((v, ctx) => {
    if (v.auth === "token" && v.token === "" && !v.saved_token) ctx.addIssue({ code: "custom", path: ["token"], message: "tokenRequired" });
    if (v.auth === "basic") {
      if (v.username === "") ctx.addIssue({ code: "custom", path: ["username"], message: "ntfyUsernameRequired" });
      if (v.password === "" && !v.saved_password) ctx.addIssue({ code: "custom", path: ["password"], message: "ntfyPasswordRequired" });
    }
  });

type NtfyConfig = z.infer<typeof configSchema>;

const text = (v: unknown) => (typeof v === "string" ? v : "");

function priority(v: unknown, fallback: (typeof PRIORITIES)[number]): (typeof PRIORITIES)[number] {
  return PRIORITIES.find((p) => p === String(v)) ?? fallback;
}

function newConfig(): NtfyConfig {
  return {
    server: NTFY_SERVER,
    topic: "",
    auth: "none",
    token: "",
    saved_token: false,
    username: "",
    password: "",
    saved_password: false,
    down_priority: DOWN_PRIORITY,
    up_priority: UP_PRIORITY,
    tags: [],
    click: "",
  };
}

function fromConfig(config: Record<string, unknown>): NtfyConfig {
  const token = text(config.token);
  const username = text(config.username);
  return {
    server: text(config.server) || NTFY_SERVER,
    topic: text(config.topic),
    auth: token !== "" ? "token" : username !== "" ? "basic" : "none",
    // The token and password arrive masked; empty keeps them.
    token: "",
    saved_token: token !== "",
    username,
    password: "",
    saved_password: text(config.password) !== "",
    down_priority: priority(config.down_priority, DOWN_PRIORITY),
    up_priority: priority(config.up_priority, UP_PRIORITY),
    tags: Array.isArray(config.tags) ? config.tags.filter((s): s is string => typeof s === "string") : [],
    click: text(config.click),
  };
}

function toConfig(v: NtfyConfig): Record<string, unknown> {
  const config: Record<string, unknown> = {
    server: v.server.trim(),
    topic: v.topic.trim(),
    down_priority: Number(v.down_priority),
    up_priority: Number(v.up_priority),
  };
  // A secret left out is kept; "" removes the one the chosen login doesn't
  // use.
  if (v.auth === "token" && v.token !== "") config.token = v.token.trim();
  else if (v.auth !== "token" && v.saved_token) config.token = "";
  if (v.auth === "basic") {
    config.username = v.username.trim();
    if (v.password !== "") config.password = v.password;
  } else if (v.saved_password) {
    config.password = "";
  }
  if (v.tags.length > 0) config.tags = v.tags;
  if (v.click.trim() !== "") config.click = v.click.trim();
  return config;
}

function NtfyFields({ channel }: { channel: Channel | null }) {
  const t = useTranslations("NtfyChannel");
  const savedToken = text(channel?.config.token);
  const savedPassword = text(channel?.config.password);
  const auth = useWatch<{ config: NtfyConfig }, "config.auth">({ name: "config.auth" });
  const priorities = PRIORITIES.map((p) => ({ value: p, label: t(`priority${p}`) }));

  return (
    <FieldGroup>
      <TextInputField name="config.server" label={t("server")} type="url" placeholder={NTFY_SERVER} description={t("serverDescription")} />
      <TextInputField name="config.topic" label={t("topic")} placeholder="statusly-alerts" description={t("topicDescription")} />
      <SelectField
        name="config.auth"
        label={t("auth")}
        options={[
          { value: "none", label: t("authNone") },
          { value: "token", label: t("authToken") },
          { value: "basic", label: t("authBasic") },
        ]}
      />
      {auth === "token" && (
        <TextInputField
          name="config.token"
          label={t("token")}
          type="password"
          autoComplete="off"
          placeholder="tk_…"
          description={savedToken ? t("tokenKept", { mask: savedToken }) : t("tokenDescription")}
        />
      )}
      {auth === "basic" && (
        <>
          <TextInputField name="config.username" label={t("username")} autoComplete="off" />
          <TextInputField
            name="config.password"
            label={t("password")}
            type="password"
            autoComplete="new-password"
            description={savedPassword ? t("passwordKept", { mask: savedPassword }) : t("passwordDescription")}
          />
        </>
      )}
      <SelectField name="config.down_priority" label={t("downPriority")} options={priorities} />
      <SelectField name="config.up_priority" label={t("upPriority")} options={priorities} />
      <TagsField name="config.tags" label={t("tags")} description={t("tagsDescription")} known={[]} />
      <TextInputField
        name="config.click"
        label={t("click")}
        type="url"
        placeholder="https://status.example.com"
        description={t("clickDescription")}
      />
    </FieldGroup>
  );
}

export const ntfy: ChannelTypeDef<NtfyConfig> = {
  type: "ntfy",
  icon: BellRingIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["server", "topic", "token", "username", "password", "down_priority", "up_priority", "tags", "click"],
  Fields: NtfyFields,
  target: (config) => {
    const server = text(config.server) || NTFY_SERVER;
    let host = server;
    try {
      host = new URL(server).host;
    } catch {
      // Shown as stored.
    }
    return `${host}/${text(config.topic)}`;
  },
};
