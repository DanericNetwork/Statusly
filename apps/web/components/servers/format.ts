import { useFormatter, type DateTimeFormatOptions } from "next-intl";

import { scaleBytes, type Stats } from "@/lib/monitors";

// The resolutions a server chart can have: every sample, hourly buckets, or
// (on the monitor page's longer ranges) daily ones.
export type Resolution = Stats["resolution"];

// How the time axis and the tooltip show a moment, by resolution, as in the
// response-time chart. Daily buckets are UTC days, so they are shown in UTC.
export const TICK: Record<Resolution, DateTimeFormatOptions> = {
  raw: { hour: "2-digit", minute: "2-digit" },
  hour: { weekday: "short", hour: "numeric" },
  day: { day: "numeric", month: "short", timeZone: "UTC" },
};
export const TOOLTIP: Record<Resolution, DateTimeFormatOptions> = {
  raw: { dateStyle: "medium", timeStyle: "medium" },
  hour: { dateStyle: "medium", timeStyle: "short" },
  day: { dateStyle: "medium", timeZone: "UTC" },
};

// Percentages, byte counts and byte rates in the reader's locale, such as
// "12.5%", "1.2 GB" and "3.4 MB/s".
export function useServerFormat() {
  const format = useFormatter();
  return {
    percent: (value: number) => format.number(value / 100, { style: "percent", maximumFractionDigits: 1 }),
    bytes: (value: number) => {
      const { value: scaled, unit } = scaleBytes(value);
      return format.number(scaled, { style: "unit", unit, unitDisplay: "short", maximumFractionDigits: 1 });
    },
    rate: (value: number) => {
      const { value: scaled, unit } = scaleBytes(value);
      return format.number(scaled, { style: "unit", unit: `${unit}-per-second`, unitDisplay: "short", maximumFractionDigits: 1 });
    },
    load: (value: number) => format.number(value, { minimumFractionDigits: 2, maximumFractionDigits: 2 }),
  };
}
