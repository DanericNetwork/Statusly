"use client";

import { cn } from "cn";
import { useFormatter, useTranslations } from "next-intl";

import { StatusDot } from "@/components/monitors/status-dot";
import { bucketShade } from "@/components/monitors/uptime-bar";
import type { PublicMonitor } from "@/lib/public-status";

import type { StyleProps } from ".";

// The default style: the groups one under the other, each monitor a row
// with its status, uptime and a bar per day of history.
export function BarsStyle({ page }: StyleProps) {
  return (
    <div className="flex flex-col gap-8">
      {page.groups
        .filter((group) => group.monitors.length > 0)
        .map((group, i) => (
          <section key={i} className="flex flex-col gap-2">
            {group.name && <h2 className="label-caps">{group.name}</h2>}
            <ul className="divide-y border bg-card shadow-node">
              {group.monitors.map((monitor, j) => (
                <MonitorRow
                  key={j}
                  monitor={monitor}
                  showUptime={page.show_uptime}
                  showLatency={page.show_response_times}
                  days={page.history_days}
                />
              ))}
            </ul>
          </section>
        ))}
    </div>
  );
}

function MonitorRow({
  monitor,
  showUptime,
  showLatency,
  days,
}: {
  monitor: PublicMonitor;
  showUptime: boolean;
  showLatency: boolean;
  days: number;
}) {
  const t = useTranslations("PublicStatus");
  const format = useFormatter();
  const percent = monitor.uptime === null ? null : format.number(monitor.uptime / 100, { style: "percent", maximumFractionDigits: 2 });

  return (
    <li className="flex flex-col gap-3 p-4">
      <div className="flex items-center gap-3">
        <StatusDot status={monitor.status} label={t(`monitor.${monitor.status}`)} />
        <span className="min-w-0 flex-1 truncate font-medium">{monitor.name}</span>
        <span className="flex shrink-0 items-center gap-3 font-mono text-xs text-muted-foreground tabular-nums">
          {showLatency && monitor.latency_ms !== null && (
            <span>{t("latency", { ms: format.number(Math.round(monitor.latency_ms)) })}</span>
          )}
          {showUptime && percent !== null && <span>{t("uptime", { percent })}</span>}
        </span>
      </div>
      <div
        role="img"
        aria-label={percent === null ? t("historyNone", { days }) : t("historyLabel", { days, percent })}
        className="flex h-8 items-stretch gap-px"
      >
        {monitor.days.map((day) => {
          const date = format.dateTime(new Date(day.at), { dateStyle: "medium", timeZone: "UTC" });
          return (
            <span
              key={day.at}
              className={cn("min-w-0 flex-1", bucketShade(day))}
              title={day.checks === 0 ? t("dayNone", { date }) : t("day", { date, up: day.up, checks: day.checks })}
            />
          );
        })}
      </div>
      <div className="flex justify-between font-mono text-[0.6875rem] text-muted-foreground">
        <span>{t("daysAgo", { days })}</span>
        <span>{t("today")}</span>
      </div>
    </li>
  );
}
