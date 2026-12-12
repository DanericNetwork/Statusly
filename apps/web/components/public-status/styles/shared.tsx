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
