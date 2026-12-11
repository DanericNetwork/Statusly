import { useTranslations } from "next-intl";

import { dns } from "./dns";
import { docker } from "./docker";
import { http } from "./http";
import { ping } from "./ping";
import { push } from "./push";
import type { MonitorTypeDef } from "./registry";
import { server } from "./server";
import { tcp } from "./tcp";

export type { MonitorTypeDef } from "./registry";

// Every monitor type the editor offers, in the order the type picker shows
// them.
export const MONITOR_TYPES: readonly MonitorTypeDef[] = [http, tcp, ping, dns, docker, server, push];

export function monitorType(type: string): MonitorTypeDef | undefined {
  return MONITOR_TYPES.find((def) => def.type === type);
}

// A type's name and description from "MonitorTypes" in the message files. A
// type the web app doesn't know yet shows as its backend name.
export function useTypeText() {
  const t = useTranslations("MonitorTypes");
  // The keys come from the backend's type names, so they can't be typed.
  const has = t.has as (key: string) => boolean;
  const translate = t as unknown as (key: string) => string;
  return {
    name: (type: string) => (has(`${type}.name`) ? translate(`${type}.name`) : type),
    description: (type: string) => (has(`${type}.description`) ? translate(`${type}.description`) : ""),
  };
}
