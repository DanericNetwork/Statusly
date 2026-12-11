"use client";

import { cn } from "cn";
import { useFormatter, useTranslations } from "next-intl";

import type { UptimeHour } from "@/lib/monitors";

// The colour of one hour: all checks up, some down, mostly down, or none.
function shade(hour: UptimeHour): string {
  if (hour.checks === 0) return "bg-muted";
  if (hour.up === hour.checks) return "bg-success";
  if (hour.up * 2 >= hour.checks) return "bg-warning";
  return "bg-destructive";
}

// The last 24 hours as one slim bar per hour, oldest on the left. Hover an
// hour for its numbers.
export function UptimeBar({ hours, uptime, className }: { hours: UptimeHour[]; uptime: number | null; className?: string }) {
  const t = useTranslations("Monitors");
  const format = useFormatter();
  const percent = uptime === null ? null : format.number(uptime / 100, { style: "percent", maximumFractionDigits: 2 });

  return (
    <div
      role="img"
      aria-label={percent === null ? t("uptimeNone") : t("uptimeLabel", { percent })}
      className={cn("flex h-6 items-stretch gap-px", className)}
    >
      {hours.map((hour) => (
        <span
          key={hour.at}
          className={cn("w-1.5 min-w-0 flex-1", shade(hour))}
          title={t("uptimeHour", {
            at: format.dateTime(new Date(hour.at), { weekday: "short", hour: "numeric", minute: "2-digit" }),
            up: hour.up,
            checks: hour.checks,
          })}
        />
      ))}
    </div>
  );
}
