"use client";

import { SendIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { z } from "zod";

import { SwitchField, TextInputField } from "@/components/monitors/fields";
import { FieldGroup } from "@/components/ui/field";
import type { Channel } from "@/lib/notifications";

import type { ChannelTypeDef } from "./registry";

// Type "telegram" (internal/notify/telegram): sends every message to a chat
// with a bot. The bot token is a secret: a saved one comes back masked and
// stays when the field is left empty.

// The backend's checks, in internal/notify/telegram/config.go.
const TOKEN = /^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$/;
const CHAT_ID = /^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{4,31})$/;
// A topic ID, small enough to stay exact as a JavaScript number.
const THREAD_ID = /^[1-9][0-9]{0,14}$/;

const configSchema = z
  .object({
    // Empty keeps the saved token; a new channel needs one.
    bot_token: z.string().trim(),
    // Whether the channel has a saved token. Only the form uses it.
    saved: z.boolean(),
    chat_id: z.string().trim().min(1, "telegramChatRequired").regex(CHAT_ID, "telegramChatInvalid"),
    message_thread_id: z
      .string()
      .trim()
      .refine((s) => s === "" || THREAD_ID.test(s), "telegramThreadInvalid"),
    silent: z.boolean(),
  })
  .superRefine((v, ctx) => {
    if (v.bot_token === "" && !v.saved) ctx.addIssue({ code: "custom", path: ["bot_token"], message: "telegramTokenRequired" });
    if (v.bot_token !== "" && !TOKEN.test(v.bot_token)) ctx.addIssue({ code: "custom", path: ["bot_token"], message: "telegramTokenInvalid" });
  });

type TelegramConfig = z.infer<typeof configSchema>;

const text = (v: unknown) => (typeof v === "string" ? v : "");

function newConfig(): TelegramConfig {
  return { bot_token: "", saved: false, chat_id: "", message_thread_id: "", silent: false };
}

function fromConfig(config: Record<string, unknown>): TelegramConfig {
  return {
    // The token arrives masked; empty keeps it.
    bot_token: "",
    saved: text(config.bot_token) !== "",
    chat_id: text(config.chat_id),
    message_thread_id: typeof config.message_thread_id === "number" ? String(config.message_thread_id) : "",
    silent: config.silent === true,
  };
}

function toConfig(v: TelegramConfig): Record<string, unknown> {
  const config: Record<string, unknown> = { chat_id: v.chat_id.trim() };
  // A token left out is kept.
  if (v.bot_token.trim() !== "") config.bot_token = v.bot_token.trim();
  if (v.message_thread_id.trim() !== "") config.message_thread_id = Number(v.message_thread_id.trim());
  if (v.silent) config.silent = true;
  return config;
}

function TelegramFields({ channel }: { channel: Channel | null }) {
  const t = useTranslations("TelegramChannel");
  const saved = text(channel?.config.bot_token);

  return (
    <FieldGroup>
      <TextInputField
        name="config.bot_token"
        label={t("botToken")}
        type="password"
        autoComplete="off"
        placeholder="123456789:AAH…"
        description={saved ? t("botTokenKept", { mask: saved }) : t("botTokenDescription")}
      />
      <TextInputField name="config.chat_id" label={t("chatId")} placeholder="-1001234567890" description={t("chatIdDescription")} />
      <TextInputField name="config.message_thread_id" label={t("threadId")} placeholder="42" description={t("threadIdDescription")} />
      <SwitchField name="config.silent" label={t("silent")} description={t("silentDescription")} />
    </FieldGroup>
  );
}

export const telegram: ChannelTypeDef<TelegramConfig> = {
  type: "telegram",
  icon: SendIcon,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["bot_token", "chat_id", "message_thread_id", "silent"],
  Fields: TelegramFields,
  target: (config) => text(config.chat_id),
};
