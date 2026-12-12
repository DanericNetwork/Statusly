"use client";

import { cn } from "cn";
import { useFormatter, useTranslations } from "next-intl";

import type { UptimeHour } from "@/lib/monitors";

// The colour of one bucket: all checks up, some down, mostly down, or none.
// The public status page shades its days the same way.
export function bucketShade(bucket: UptimeHour): string {
  return SHADES[bucketState(bucket)];
}

export type BucketState = "none" | "up" | "degraded" | "down";

const SHADES: Record<BucketState, string> = {
  none: "bg-muted",
  up: "bg-success",
  degraded: "bg-warning",
  down: "bg-destructive",
};

// How a bucket went: no checks, all up, at least half up, or mostly down.
export function bucketState(bucket: UptimeHour): BucketState {
  if (bucket.checks === 0) return "none";
  if (bucket.up === bucket.checks) return "up";
  if (bucket.up * 2 >= bucket.checks) return "degraded";
  return "down";
}

// One slim bar per bucket, oldest on the left: the last 24 hours, or with
// period "day" the last 90 days. Hover a bucket for its numbers.
export function UptimeBar({
  hours,
  uptime,
  period = "hour",
  className,
}: {
  hours: UptimeHour[];
  uptime: number | null;
  period?: "hour" | "day";
  className?: string;
}) {
  const t = useTranslations("Monitors");
  const format = useFormatter();
  const percent = uptime === null ? null : format.number(uptime / 100, { style: "percent", maximumFractionDigits: 2 });
  const label =
    period === "day"
      ? percent === null
        ? t("uptimeDaysNone")
        : t("uptimeDaysLabel", { percent })
      : percent === null
        ? t("uptimeNone")
        : t("uptimeLabel", { percent });

  return (
    <div role="img" aria-label={label} className={cn("flex h-6 items-stretch gap-px", className)}>
      {hours.map((bucket) => (
        <span
          key={bucket.at}
          className={cn("w-1.5 min-w-0 flex-1", bucketShade(bucket))}
          title={t("uptimeBucket", {
            at: format.dateTime(
              new Date(bucket.at),
              period === "day" ? { dateStyle: "medium", timeZone: "UTC" } : { weekday: "short", hour: "numeric", minute: "2-digit" },
            ),
            up: bucket.up,
            checks: bucket.checks,
          })}
        />
      ))}
    </div>
  );
}
