"use client";

import { useFormatter, useTranslations, type DateTimeFormatOptions } from "next-intl";
import { useSyncExternalStore } from "react";

const noop = () => () => {};

// The visitor's own time zone. The server can't know it, so the server
// and the hydrating browser use the app's (undefined here), and the
// browser switches right after.
export function useVisitorTimeZone(): string | undefined {
  return useSyncExternalStore(
    noop,
    () => Intl.DateTimeFormat().resolvedOptions().timeZone,
    () => undefined,
  );
}

const DAY = { day: "numeric", month: "short" } as const;
const CLOCK = { hour: "numeric", minute: "2-digit" } as const;

// Formats times on a public page in the visitor's time zone, with the
// zone's name so it is clear which: one moment, or a range from start to
// end (the end without its date when it is the same day). Ranges are put
// together from two times rather than with Intl's formatRange, whose
// spacing differs between Node and browsers and would make the server's
// HTML differ from the browser's.
export function useVisitorTime() {
  const t = useTranslations("PublicStatus");
  const format = useFormatter();
  const timeZone = useVisitorTimeZone();
  const zone = timeZone ? { timeZone } : {};
  const at = (iso: string, options: DateTimeFormatOptions) => format.dateTime(new Date(iso), { ...options, ...zone });
  return {
    moment: (iso: string) => at(iso, { ...DAY, ...CLOCK, timeZoneName: "short" }),
    range: (start: string, end: string) => {
      const sameDay = at(start, DAY) === at(end, DAY);
      return t("timeRange", {
        from: at(start, { ...DAY, ...CLOCK }),
        to: at(end, sameDay ? { ...CLOCK, timeZoneName: "short" } : { ...DAY, ...CLOCK, timeZoneName: "short" }),
      });
    },
  };
}
