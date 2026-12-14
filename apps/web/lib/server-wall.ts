// The rules of the server wall template: when a metric is amber or red,
// which servers come first and what the banner says. Kept apart from the
// components so the rules can be tested alone.

import type { MonitorStatus } from "./monitors";
import type { OverallStatus } from "./public-status";
import type { PrivateScreen, PrivateScreenServer, ScreenServerThresholds } from "./screens";

export type Level = "ok" | "amber" | "red";

// A metric is amber from this many points below its threshold.
export const AMBER_MARGIN = 10;

// Red is past the threshold, the rule the server monitor itself uses. A
// threshold that is off (null) colours nothing.
export function metricLevel(value: number, threshold: number | null | undefined): Level {
  if (threshold == null) return "ok";
  if (value > threshold) return "red";
  return value > threshold - AMBER_MARGIN ? "amber" : "ok";
}

export type Metric = { percent: number; level: Level };
export type DiskMetric = Metric & { mount: string };

export type WallTile = {
  key: number;
  name: string;
  status: PrivateScreenServer["status"];
  lastSeenAt: string | null;
  // Null without a sample.
  cpu: Metric | null;
  memory: Metric | null;
  // The mount closest to trouble; null without disks.
  disk: DiskMetric | null;
  // The 1-minute load and swap used (%), only when past their thresholds.
  load: number | null;
  swap: number | null;
  // Problems first.
  monitors: { name: string; status: MonitorStatus }[];
  level: Level;
};

const LEVELS: Record<Level, number> = { red: 0, amber: 1, ok: 2 };

// A mount's threshold: its own, or the one for every mount. A mount with a
// null one of its own is ignored.
function worstDisk(disks: { mount: string; used_percent: number }[], thresholds: ScreenServerThresholds | null): DiskMetric | null {
  let worst: DiskMetric | null = null;
  for (const d of disks) {
    const own = thresholds?.disks.find((t) => t.mount === d.mount);
    if (own && own.percent === null) continue;
    const level = metricLevel(d.used_percent, own ? own.percent : thresholds?.disk_percent);
    const worse =
      !worst || LEVELS[level] < LEVELS[worst.level] || (level === worst.level && d.used_percent > worst.percent);
    if (worse) worst = { mount: d.mount, percent: d.used_percent, level };
  }
  return worst;
}

const MONITOR_RANK: Record<MonitorStatus, number> = { down: 0, degraded: 1, maintenance: 2, pending: 3, paused: 4, up: 5 };

function tile(server: PrivateScreenServer): WallTile {
  const latest = server.latest;
  const thresholds = server.thresholds ?? null;
  // An offline server's sample is old: it is shown, but colours nothing.
  const current = server.status === "offline" ? null : thresholds;
  const metric = (percent: number, threshold: number | null | undefined): Metric => ({
    percent,
    level: metricLevel(percent, threshold),
  });
  const cpu = latest && metric(latest.cpu_percent, current?.cpu_percent);
  const memory =
    latest && latest.memory_total_bytes > 0
      ? metric((latest.memory_used_bytes / latest.memory_total_bytes) * 100, current?.memory_percent)
      : null;
  const disk = latest ? worstDisk(latest.disks, current) : null;
  // Load and swap have no bar: past their thresholds they show as a line.
  const breach = (metric: "load" | "swap") =>
    server.status === "offline" ? undefined : (server.breaches ?? []).find((b) => b.metric === metric);
  const overloaded = breach("load") !== undefined;
  const swap = breach("swap");
  const monitors = [...(server.monitors ?? [])].sort((a, b) => MONITOR_RANK[a.status] - MONITOR_RANK[b.status]);

  const levels = [cpu?.level, memory?.level, disk?.level];
  let level: Level = "ok";
  if (server.status === "offline" || overloaded || swap || levels.includes("red") || monitors.some((m) => m.status === "down")) {
    level = "red";
  } else if (levels.includes("amber") || monitors.some((m) => m.status === "degraded")) {
    level = "amber";
  }

  return {
    key: server.key,
    name: server.name,
    status: server.status,
    lastSeenAt: server.last_seen_at,
    cpu,
    memory,
    disk,
    load: overloaded && latest ? latest.load1 : null,
    swap: swap ? swap.value : null,
    monitors,
    level,
  };
}

// Offline servers first, then the other red ones. Amber is a warning, not a
// problem, so it keeps its place: a value hovering at the line would
// otherwise shuffle the wall with every sample.
const rank = (t: WallTile) => (t.status === "offline" ? 0 : t.level === "red" ? 1 : 2);

export function wallTiles(screen: PrivateScreen): WallTile[] {
  // The sort is stable, so the display's order holds within a rank.
  return screen.servers.map(tile).sort((a, b) => rank(a) - rank(b));
}

// The banner of a server wall speaks of its servers: its monitors and
// incidents aren't on it.
export function wallStatus(screen: PrivateScreen): OverallStatus {
  const tiles = wallTiles(screen);
  if (tiles.length === 0) return "unknown";
  const offline = tiles.filter((t) => t.status === "offline").length;
  if (offline === tiles.length) return "major_outage";
  if (offline > 0) return "partial_outage";
  if (tiles.some((t) => t.level === "red")) return "degraded";
  return tiles.every((t) => t.status === "pending") ? "unknown" : "operational";
}
