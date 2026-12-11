import { useTranslations } from "next-intl";

import type { ChannelTypeDef } from "./registry";
import { webhook } from "./webhook";

export type { ChannelTypeDef } from "./registry";

// Every channel type the dialog offers, in the order the type picker shows
// them.
export const CHANNEL_TYPES: readonly ChannelTypeDef[] = [webhook];

export function channelType(type: string): ChannelTypeDef | undefined {
  return CHANNEL_TYPES.find((def) => def.type === type);
}

// A type's name and description from "ChannelTypes" in the message files. A
// type the web app doesn't know yet shows as its backend name.
export function useChannelTypeText() {
  const t = useTranslations("ChannelTypes");
  // The keys come from the backend's type names, so they can't be typed.
  const has = t.has as (key: string) => boolean;
  const translate = t as unknown as (key: string) => string;
  return {
    name: (type: string) => (has(`${type}.name`) ? translate(`${type}.name`) : type),
    description: (type: string) => (has(`${type}.description`) ? translate(`${type}.description`) : ""),
  };
}
