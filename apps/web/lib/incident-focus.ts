// What incident focus puts on screen: the open incidents, then the monitors
// that are down or degraded. Maintenance is never a problem.

import type { Impact } from "./incidents";
import { isPrivate, type AnyScreen, type PrivateScreenMonitor, type PublicScreenMonitor, type ScreenIncident } from "./screens";

export type Problem =
  | { kind: "incident"; id: string; incident: ScreenIncident }
  | {
      kind: "monitor";
      id: string;
      monitor: PublicScreenMonitor;
      // Null on a public display.
      details: PrivateScreenMonitor | null;
      // The open incidents that affect it.
      incidents: ScreenIncident[];
    };

const IMPACT_RANK: Record<Impact, number> = { critical: 0, major: 1, minor: 2, none: 3 };

// The start of a time as a sort key: unknown ones last.
const began = (iso: string | null | undefined) => (iso ? Date.parse(iso) : Number.MAX_SAFE_INTEGER);

// Worst first, and of equals the one that has lasted longest.
export function problemsOf(screen: AnyScreen): Problem[] {
  const incidents = [...screen.incidents]
    .sort((a, b) => (IMPACT_RANK[a.impact] ?? 4) - (IMPACT_RANK[b.impact] ?? 4) || began(a.started_at) - began(b.started_at))
    .map((incident): Problem => ({ kind: "incident", id: `i${incident.started_at} ${incident.title}`, incident }));

  const inner = isPrivate(screen);
  const monitors = screen.groups
    .flatMap((g): PublicScreenMonitor[] => g.monitors)
    .filter((m) => m.status === "down" || m.status === "degraded")
    .sort((a, b) => Number(a.status !== "down") - Number(b.status !== "down") || began(a.status_since) - began(b.status_since))
    .map(
      (monitor): Problem => ({
        kind: "monitor",
        id: `m${monitor.key}`,
        monitor,
        details: inner ? (monitor as PrivateScreenMonitor) : null,
        incidents: screen.incidents.filter((i) => i.monitors.includes(monitor.key)),
      }),
    );

  return [...incidents, ...monitors];
}
