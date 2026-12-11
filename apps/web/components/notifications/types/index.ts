import { useTranslations } from "next-intl";

import { discord } from "./discord";
import { email } from "./email";
import { gotify } from "./gotify";
import { ntfy } from "./ntfy";
import type { ChannelTypeDef } from "./registry";
import { slack } from "./slack";
import { telegram } from "./telegram";
import { webhook } from "./webhook";
import { webpush } from "./webpush";

export type { ChannelTypeDef } from "./registry";

// Every channel type the dialog offers, in the order the type picker shows
// them. The first is picked for a new channel, so it needs nothing set up.
export const CHANNEL_TYPES: readonly ChannelTypeDef[] = [webhook, discord, slack, telegram, ntfy, gotify, email, webpush];

export function channelType(type: string): ChannelTypeDef | undefined {
  return CHANNEL_TYPES.find((def) => def.type === type);
}

// A type's name and description from "ChannelTypes" in the message files,
// and why it can't be picked while the backend says it isn't available (""
// when the type doesn't say). A type the web app doesn't know yet shows as
// its backend name.
export function useChannelTypeText() {
  const t = useTranslations("ChannelTypes");
  // The keys come from the backend's type names, so they can't be typed.
  const has = t.has as (key: string) => boolean;
  const translate = t as unknown as (key: string) => string;
  const text = (type: string, key: string) => (has(`${type}.${key}`) ? translate(`${type}.${key}`) : "");
  return {
    name: (type: string) => text(type, "name") || type,
    description: (type: string) => text(type, "description"),
    unavailable: (type: string) => text(type, "unavailable"),
  };
}
