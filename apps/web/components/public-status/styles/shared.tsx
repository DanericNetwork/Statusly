"use client";

import { useFormatter } from "next-intl";

import type { PublicGroup, PublicStatusPage } from "@/lib/public-status";

// The groups of a page one under the other, each under its name (when it
// has one), in the way the style lays out their monitors. Groups without
// monitors don't show.
export function Groups({ page, children }: { page: PublicStatusPage; children: (group: PublicGroup) => React.ReactNode }) {
  return (
    <div className="flex flex-col gap-8">
      {page.groups
        .filter((group) => group.monitors.length > 0)
        .map((group, i) => (
          <section key={i} className="flex flex-col gap-2">
            {group.name && <h2 className="label-caps">{group.name}</h2>}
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
