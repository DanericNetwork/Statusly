import type { LucideIcon } from "lucide-react";
import type { useTranslations } from "next-intl";
import type { ComponentType } from "react";
import type { z } from "zod";

import type { Channel } from "@/lib/notifications";

// The "ChannelTypes" messages, for a target that is words rather than an
// address.
export type ChannelTypesText = ReturnType<typeof useTranslations<"ChannelTypes">>;

// One notification channel type in the channel dialog and the channel list.
// A type is one file in this folder that exports its definition; list it in
// CHANNEL_TYPES (./index.ts) and add its name and description under
// "ChannelTypes" in the message files. A type that needs something set up
// first (the backend's GET /api/notifications/types says whether it is
// available) also gets an "unavailable" message that says what. Its
// notifier is backend code in internal/notify.
//
// C is the type's `config` as the form holds it, which may differ from the
// API's config (headers as lines of text, for example). The methods convert
// between the two.
export type ChannelTypeDef<C extends Record<string, unknown> = Record<string, unknown>> = {
  // The backend's type name, such as "webhook".
  type: string;
  icon: LucideIcon;
  configSchema: z.ZodType<C>;
  // The form's config for a new channel.
  newConfig(): C;
  // The form's config for a stored channel. Secrets arrive masked and start
  // empty in the form.
  fromConfig(config: Record<string, unknown>): C;
  // The config to send. A secret left empty is left out, so the backend
  // keeps the stored one.
  toConfig(values: C): Record<string, unknown>;
  // The config settings the backend may send field errors for, as
  // "config.<setting>" paths of the form.
  configFields: readonly string[];
  // The type's form fields, under "config." in the form. channel is the one
  // being edited, with its masked secrets, or null for a new one.
  Fields: ComponentType<{ channel: Channel | null }>;
  // Where the channel sends to, in a few words, such as a URL's host.
  target(config: Record<string, unknown>, t: ChannelTypesText): string;
};
