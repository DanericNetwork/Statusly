"use client";

import { useTranslations } from "next-intl";

import { StatusDot } from "@/components/monitors/status-dot";
import { barUptime } from "@/lib/monitors";

import type { StyleProps } from ".";
import { Groups, IncidentMark, MaintenanceMark, useUptimeFormat } from "./shared";

// The uptime the list shows: the last 30 days, the shortest history a page
// can have, so every list reads the same whatever the page's history.
const LIST_UPTIME_DAYS = 30;

// A compact style for pages with many monitors: one short row per monitor
// with its status, name and uptime over the last 30 days.
export function ListStyle({ page }: StyleProps) {
  const t = useTranslations("PublicStatus");
  const formatUptime = useUptimeFormat();

  return (
    <Groups page={page}>
      {(group) => (
        <ul className="divide-y border bg-card shadow-node">
          {group.monitors.map((monitor, i) => {
            const percent = formatUptime(barUptime(monitor.days.slice(-LIST_UPTIME_DAYS)));
            return (
              <li key={i} className="flex items-center gap-3 px-4 py-2.5">
                <StatusDot status={monitor.status} label={t(`monitor.${monitor.status}`)} />
                <span className="min-w-0 truncate text-sm font-medium">{monitor.name}</span>
                <IncidentMark monitor={monitor} />
                <MaintenanceMark monitor={monitor} />
                <span className="flex-1" />
                {page.show_uptime && (
                  <span className="shrink-0 font-mono text-xs text-muted-foreground tabular-nums">
                    {percent === null
                      ? t("historyNone", { days: LIST_UPTIME_DAYS })
                      : t("uptimeDays", { percent, days: LIST_UPTIME_DAYS })}
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Groups>
  );
}
