"use client";

import { cn } from "cn";
import { TriangleAlertIcon, WrenchIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";

import type { PublicGroup, PublicMonitor, PublicStatusPage } from "@/lib/public-status";

import { IMPACT_TONES } from "../impact";

// The groups of a page one under the other, each under its name (when it
// has one), in the way the style lays out their monitors. Groups without
// monitors don't show.
export function Groups({ page, children }: { page: PublicStatusPage; children: (group: PublicGroup) => React.ReactNode }) {
  return (
    <div className="sl-groups flex flex-col gap-8">
      {page.groups
        .filter((group) => group.monitors.length > 0)
        .map((group, i) => (
          <section key={i} className="sl-group flex flex-col gap-2">
            {group.name && <h2 className="sl-group-name label-caps">{group.name}</h2>}
            {children(group)}
          </section>
        ))}
    </div>
  );
}

// Formats an uptime percentage (0 to 100) the same way in every style; null
// stays null.
export function useUptimeFormat(): (uptime: number | null) => string | null {
  const format = useFormatter();
  return (uptime) => (uptime === null ? null : format.number(uptime / 100, { style: "percent", maximumFractionDigits: 2 }));
}

// Marks a monitor that an open incident affects, in the colour of the
// worst one.
export function IncidentMark({ monitor }: { monitor: PublicMonitor }) {
  const t = useTranslations("PublicStatus");
  if (!monitor.incident_impact) return null;
  return (
    <span
      className={cn("sl-incident-mark inline-flex shrink-0 items-center gap-1 text-xs font-medium", IMPACT_TONES[monitor.incident_impact].text)}
      data-impact={monitor.incident_impact}
    >
      <TriangleAlertIcon className="size-3.5" aria-hidden />
      {t("incidentMark")}
    </span>
  );
}

// Marks a monitor in maintenance, for styles that show its status only as
// a dot.
export function MaintenanceMark({ monitor }: { monitor: PublicMonitor }) {
  const t = useTranslations("PublicStatus");
  if (monitor.status !== "maintenance") return null;
  return (
    <span className="sl-maintenance-mark inline-flex shrink-0 items-center gap-1 text-xs font-medium text-maintenance">
      <WrenchIcon className="size-3.5" aria-hidden />
      {t("monitor.maintenance")}
    </span>
  );
}

// A monitor's name, with the address it checks under it when the page shows
// it.
export function MonitorName({ monitor, className }: { monitor: PublicMonitor; className: string }) {
  const name = <span className={className}>{monitor.name}</span>;
  if (!monitor.url) return name;
  return (
    <span className="flex min-w-0 flex-col items-start">
      {name}
      <a
        href={monitor.url}
        target="_blank"
        rel="noopener noreferrer nofollow"
        className="sl-monitor-url max-w-full truncate font-mono text-xs text-muted-foreground hover:underline"
        title={monitor.url}
      >
        {monitor.url}
      </a>
    </span>
  );
}
