// What a screen reads: a display opened by its public link or a display
// token, without a session (internal/display, access.go and view.go). The
// display's access says how much there is: a public display shows only
// what a public status page would, a token display also its internal
// details. Monitors and servers are named by their key, their place on the
// display, which the stream's events use too.

import type { AgentStatus } from "./agents";
import type { DimSchedule, DisplayAccess, DisplayAlert, DisplayTheme } from "./displays";
import type { Impact, IncidentStatus } from "./incidents";
import type { MonitorStatus } from "./monitors";
import { overallStatus, type OverallStatus } from "./public-status";

export type ScreenSettings = {
  slug: string;
  name: string;
  template: string;
  access: DisplayAccess;
  theme: DisplayTheme;
  low_power: boolean;
  pixel_shift: boolean;
  alert: DisplayAlert;
  alert_repeat_minutes: number;
  dim_schedule: DimSchedule | null;
  // Changes with every change of the settings or contents.
  updated_at: string;
};

export type PublicScreenMonitor = {
  key: number;
  name: string;
  status: MonitorStatus;
  // When the status began.
  status_since: string | null;
};
export type PublicScreenServer = { key: number; name: string; status: AgentStatus };

// One location of a monitor: "master" or an agent's id; name is the
// agent's name, "" for the master.
export type ScreenLocation = {
  location: string;
  name: string;
  status: string;
  offline: boolean;
  last_checked_at: string | null;
  last_status: "up" | "down" | null;
  last_latency_ms: number | null;
  last_message: string;
};

export type PrivateScreenMonitor = PublicScreenMonitor & {
  type: string;
  // A URL without credentials or query, a host, host:port or container;
  // "" for types that check nothing of their own.
  target: string;
  last_checked_at: string | null;
  last_latency_ms: number | null;
  last_message: string;
  locations: ScreenLocation[];
};

export type ServerSample = {
  checked_at: string;
  cpu_percent: number;
  load1: number;
  memory_used_bytes: number;
  memory_total_bytes: number;
  uptime_seconds: number;
  disks: { mount: string; used_percent: number }[];
};

export type PrivateScreenServer = PublicScreenServer & {
  last_seen_at: string | null;
  hostname: string;
  os: string;
  arch: string;
  // Null without a server monitor or before its first sample.
  latest: ServerSample | null;
  // value is the metric's in the newest sample: a percentage, or the load.
  breaches: { metric: "cpu" | "memory" | "swap" | "load" | "disk"; mount?: string; value: number }[];
  // The server monitor's; null without one.
  thresholds: ScreenServerThresholds | null;
  // The monitors that run on the server and the one that checks its host.
  monitors: { name: string; status: MonitorStatus }[];
};

// A null threshold is off; a mount's null percent ignores the mount.
export type ScreenServerThresholds = {
  cpu_percent: number | null;
  memory_percent: number | null;
  swap_percent: number | null;
  disk_percent: number | null;
  disks: { mount: string; percent: number | null }[];
};

// An open incident that affects a monitor on the display: monitors are
// the keys of those it affects; update is its newest update (Markdown).
// A public display shows only the incidents a status page publishes.
export type ScreenIncident = {
  title: string;
  impact: Impact;
  status: IncidentStatus;
  started_at: string;
  update: { status: IncidentStatus; message: string; created_at: string } | null;
  monitors: number[];
};

// Maintenance that covers a monitor on the display: the occurrence in
// effect, or the next one if it starts within a day. active is as of the
// read; a screen works it out from the times (maintenanceActive).
export type ScreenMaintenance = {
  title: string;
  description: string;
  starts_at: string;
  ends_at: string;
  active: boolean;
  monitors: number[];
};

type Screen<M, S> = {
  display: ScreenSettings;
  // From the monitors and the open incidents, by the status pages' rule.
  status: OverallStatus;
  groups: { name: string; monitors: M[] }[];
  servers: S[];
  incidents: ScreenIncident[];
  maintenance: ScreenMaintenance[];
};

export type PublicScreen = Screen<PublicScreenMonitor, PublicScreenServer>;
export type PrivateScreen = Screen<PrivateScreenMonitor, PrivateScreenServer>;
export type AnyScreen = PublicScreen | PrivateScreen;

// Whether a screen's data has the internal details.
export function isPrivate(screen: AnyScreen): screen is PrivateScreen {
  return screen.display.access === "token";
}

// How a screen opened its display.
export type ScreenSource = { kind: "public"; slug: string } | { kind: "token"; token: string };

export function screenUrl(source: ScreenSource): string {
  return source.kind === "public"
    ? `/api/public/displays/${encodeURIComponent(source.slug)}`
    : `/api/display-token/${encodeURIComponent(source.token)}`;
}

export function screenEventsUrl(source: ScreenSource): string {
  return `${screenUrl(source)}/events`;
}

// The events of a display's stream (filter.go).
export type ScreenEvents = {
  // The first event: when the display last changed, and the backend's
  // version, which changes with a deploy.
  hello: { updated_at: string; version?: string };
  // A monitor's status changed; token displays add from and message.
  monitor: { key: number; status: MonitorStatus; at: string; from?: string; message?: string };
  // A server went online or offline.
  server: { key: number; status: AgentStatus; from: AgentStatus; at: string };
  // Token displays only: a check result at one location.
  check: {
    key: number;
    location: string;
    checked_at: string;
    status: "up" | "down";
    latency_ms: number | null;
    message: string;
    maintenance: boolean;
    monitor_down: boolean;
  };
  // Token displays only: a server sent new metrics.
  server_sample: { key: number; checked_at: string };
  // An incident or a maintenance window changed: read the data again.
  notices: Record<string, never>;
  // The display changed or the token was revoked: read the data again.
  // The stream ends after it.
  changed: Record<string, never>;
  // The keep-alive, every 25 s: the stream is alive.
  ping: Record<string, never>;
};

// The header that names the backend's version on a screen's data.
export const VERSION_HEADER = "X-Statusly-Version";

export type ScreenRead = { screen: AnyScreen; version: string };

// Reads a screen's data in the browser with the backend's version: null
// when the display or the link is gone (404), or an error to retry.
export async function readScreen(source: ScreenSource, signal?: AbortSignal): Promise<ScreenRead | null> {
  const res = await fetch(screenUrl(source), { headers: { Accept: "application/json" }, cache: "no-store", signal });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const screen = (await res.json()) as AnyScreen;
  return { screen: withNotices(screen), version: res.headers.get(VERSION_HEADER) ?? "" };
}

// Fills in the lists a backend from before incidents on displays leaves
// out, so a screen open across the deploy keeps working.
export function withNotices(screen: AnyScreen): AnyScreen {
  return { ...screen, incidents: screen.incidents ?? [], maintenance: screen.maintenance ?? [] } as AnyScreen;
}

// The overall state an open incident's impact calls for (statuspage's
// impactOverall), and the worse of two states.
const IMPACT_OVERALL: Record<Impact, OverallStatus> = {
  none: "unknown",
  minor: "degraded",
  major: "partial_outage",
  critical: "major_outage",
};
const OVERALL_ORDER: OverallStatus[] = ["unknown", "operational", "degraded", "partial_outage", "major_outage"];

function worse(a: OverallStatus, b: OverallStatus): OverallStatus {
  return OVERALL_ORDER.indexOf(b) > OVERALL_ORDER.indexOf(a) ? b : a;
}

// A screen's overall state from its monitors and its open incidents: the
// same rule as the backend's.
export function screenStatus(screen: Pick<AnyScreen, "groups" | "incidents">): OverallStatus {
  const monitors = overallStatus(screen.groups.flatMap((g) => g.monitors.map((m) => m.status)));
  return screen.incidents.reduce((s, inc) => worse(s, IMPACT_OVERALL[inc.impact] ?? "unknown"), monitors);
}

// Whether maintenance is in effect at now (ms), from its times: a window
// begins and ends without a change to the data.
export function maintenanceActive(m: ScreenMaintenance, now: number): boolean {
  return Date.parse(m.starts_at) <= now && now < Date.parse(m.ends_at);
}

// Applies a stream event to a screen's data. Events for keys the data
// doesn't have are ignored.
export function applyEvent<K extends keyof ScreenEvents>(screen: AnyScreen, name: K, event: ScreenEvents[K]): AnyScreen {
  switch (name) {
    case "monitor": {
      const e = event as ScreenEvents["monitor"];
      const next = mapMonitors(screen, e.key, (m) => ({
        ...m,
        status: e.status,
        status_since: e.at,
        ...("last_message" in m && e.message !== undefined ? { last_message: e.message } : {}),
      }));
      // The same rule as the backend's.
      return { ...next, status: screenStatus(next) };
    }
    case "check": {
      const e = event as ScreenEvents["check"];
      return mapMonitors<PrivateScreenMonitor>(screen, e.key, (m) =>
        "locations" in m
          ? {
              ...m,
              last_checked_at: e.checked_at,
              last_latency_ms: e.latency_ms,
              last_message: e.message,
              locations: m.locations.map((l) =>
                l.location === e.location
                  ? { ...l, last_checked_at: e.checked_at, last_status: e.status, last_latency_ms: e.latency_ms, last_message: e.message }
                  : l,
              ),
            }
          : m,
      );
    }
    case "server": {
      const e = event as ScreenEvents["server"];
      return {
        ...screen,
        servers: screen.servers.map((s) => (s.key === e.key ? { ...s, status: e.status } : s)),
      } as AnyScreen;
    }
    default:
      return screen;
  }
}

function mapMonitors<M extends PublicScreenMonitor>(screen: AnyScreen, key: number, f: (m: M) => M): AnyScreen {
  return {
    ...screen,
    groups: screen.groups.map((g) => ({
      ...g,
      monitors: (g.monitors as M[]).map((m) => (m.key === key ? f(m) : m)),
    })),
  } as AnyScreen;
}
