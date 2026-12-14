// The servers API: every agent's host with the metrics of its
// server monitor. A server is keyed by its agent's id; an agent without a
// server monitor is listed too, without metrics. All reads, open to every
// signed-in user.

import type { AgentStatus, HostProbe } from "./agents";
import { request } from "./api";
import {
  createMonitor,
  DEFAULT_INTERVAL,
  DEFAULT_TIMEOUT,
  timeline,
  usedPercent,
  type Monitor,
  type MonitorInput,
  type MonitorStatus,
  type ServerPoint,
  type ServerSnapshot,
} from "./monitors";

// A new server monitor's settings, as servercheck's defaults: 90% for CPU,
// memory and every disk, swap and load off. A metric past its threshold
// for 5 minutes (a disk at once) sends a server alert without taking the
// monitor down, and a restart is notified too.
export const DEFAULT_PERCENT = 90;

export const SERVER_METRICS = ["cpu", "memory", "swap", "disk", "load"] as const;
export type ServerMetric = (typeof SERVER_METRICS)[number];

// What a metric past its threshold does: nothing, a server alert to the
// monitor's notification channels, or the monitor down.
export const SERVER_ALERT_ACTIONS = ["off", "notify", "down"] as const;
export type ServerAlertAction = (typeof SERVER_ALERT_ACTIONS)[number];

// for_minutes is how long a breach lasts before its action is taken.
export type ServerAlert = { action: ServerAlertAction; for_minutes: number };

export function newServerConfig() {
  const alerts: Record<ServerMetric, ServerAlert> = {
    cpu: { action: "notify", for_minutes: 5 },
    memory: { action: "notify", for_minutes: 5 },
    // Swap and load have no threshold yet, so they start off.
    swap: { action: "off", for_minutes: 5 },
    disk: { action: "notify", for_minutes: 0 },
    load: { action: "off", for_minutes: 5 },
  };
  return {
    cpu_percent: DEFAULT_PERCENT,
    memory_percent: DEFAULT_PERCENT,
    swap_percent: 0,
    disk_percent: DEFAULT_PERCENT,
    load: 0,
    disks: [] as { mount: string; percent: number }[],
    alerts,
    notify_reboot: true,
  };
}

// A server monitor for a server that has none, with the defaults the
// monitor editor starts from, running on the server's agent.
export function serverMonitorInput(server: Pick<Server, "id" | "name">): MonitorInput {
  return {
    name: server.name,
    type: "server",
    config: newServerConfig(),
    interval_seconds: DEFAULT_INTERVAL,
    timeout_seconds: DEFAULT_TIMEOUT,
    retries: 0,
    tags: [],
    locations: [String(server.id)],
  };
}

// Adds the server monitor of a server that has none.
export async function monitorServer(server: Pick<Server, "id" | "name">): Promise<Monitor> {
  return createMonitor(serverMonitorInput(server));
}

// The thresholds of a server monitor. One that is off, by a threshold of 0
// or its alert's action, is null.
export type ServerThresholds = {
  cpu_percent: number | null;
  memory_percent: number | null;
  /** On swap used of its total. */
  swap_percent: number | null;
  /** Every mount without its own entry in `disks`. */
  disk_percent: number | null;
  /** On the 1-minute load average. */
  load: number | null;
  /** Per-mount overrides; a null percent means that mount is ignored. */
  disks: { mount: string; percent: number | null }[];
};

// A threshold the newest sample is past: strictly above it, as the check
// counts it. Percentages for cpu, memory, swap and disk, a load average
// for load.
export type Breach = {
  metric: ServerMetric;
  /** Only for "disk". */
  mount?: string;
  value: number;
  threshold: number;
};

// The server monitor of an agent: at most one, running on that agent.
export type ServerMonitor = {
  id: number;
  name: string;
  status: MonitorStatus;
  status_since: string;
  interval_seconds: number;
};

// An agent's host. Without a server monitor, monitor, thresholds and latest
// are null and breaches is empty; latest is also null before the first
// sample. hostname is "" until the agent enrolled.
export type Server = {
  id: number;
  name: string;
  status: AgentStatus;
  last_seen_at: string | null;
  hostname: string;
  os: string;
  arch: string;
  version: string;
  // The check of the agent's host from outside (a monitor of its own) and
  // its status; null when the agent isn't "publicly reachable". host_probe
  // is what it answered since the agent went offline.
  host_monitor_id?: number | null;
  host_status?: string | null;
  host_probe?: HostProbe;
  monitor: ServerMonitor | null;
  thresholds: ServerThresholds | null;
  latest: ServerSnapshot | null;
  breaches: Breach[];
};

export type ServerRange = "1h" | "24h" | "7d" | "30d";
export const SERVER_RANGES: readonly ServerRange[] = ["1h", "24h", "7d", "30d"];

// A point of the overall series. load5 and load15 are null in an hourly
// bucket built before they were kept.
export type ServerHistoryPoint = ServerPoint & { load5: number | null; load15: number | null };

// One mount over the range. A raw point is one sample, so its max is
// itself; a bucket's max is the fullest the mount got in that hour.
export type DiskHistory = { mount: string; points: { at: string; used_percent: number; used_percent_max: number }[] };

export type InterfaceHistory = {
  name: string;
  points: { at: string; rx_bytes_per_second: number; tx_bytes_per_second: number }[];
};

// GET /api/servers/{id}/metrics. Raw ranges (1h, 24h) have every sample
// from exactly now − range; hour ranges (7d, 30d) have hourly rollups from
// the first bucket's start, leaving out buckets without samples. Series
// are oldest first.
export type ServerHistory = {
  range: ServerRange;
  from: string;
  to: string;
  resolution: "raw" | "hour";
  series: ServerHistoryPoint[];
  disks: DiskHistory[];
  interfaces: InterfaceHistory[];
};

// Sorted by agent name.
export async function listServers(): Promise<Server[]> {
  return (await request<{ servers: Server[] }>("GET", "/api/servers")).servers;
}

// 404 for an unknown agent id.
export async function getServer(id: number): Promise<Server> {
  return (await request<{ server: Server }>("GET", `/api/servers/${id}`)).server;
}

// 404 for an unknown agent, and 404 with "code": "no_monitor" for an agent
// without a server monitor.
export async function serverHistory(id: number, range: ServerRange): Promise<ServerHistory> {
  return request<ServerHistory>("GET", `/api/servers/${id}/metrics?range=${range}`);
}

// The threshold of a mount: its own entry if it has one (null: ignored),
// else the one for every disk. Null is off.
export function diskThreshold(thresholds: ServerThresholds | null, mount: string): number | null {
  if (!thresholds) return null;
  const own = thresholds.disks.find((d) => d.mount === mount);
  return own ? own.percent : thresholds.disk_percent;
}

// The breach of a metric in the newest sample, if any; for "disk", of the
// given mount.
export function findBreach(breaches: readonly Breach[], metric: Breach["metric"], mount?: string): Breach | undefined {
  return breaches.find((b) => b.metric === metric && (metric !== "disk" || b.mount === mount));
}

// One point of the host charts, at a time in ms; percentages are 0–100.
// Null breaks the line.
export type HostChartPoint = {
  at: number;
  cpu: number | null;
  cpuMax: number | null;
  load1: number | null;
  load5: number | null;
  load15: number | null;
  memory: number | null;
  swap: number | null;
};

const NO_HOST_SAMPLE: Omit<HostChartPoint, "at"> = {
  cpu: null,
  cpuMax: null,
  load1: null,
  load5: null,
  load15: null,
  memory: null,
  swap: null,
};

// The CPU, load and memory charts of a range, broken where no sample was
// taken.
export function hostChartPoints(history: ServerHistory, intervalSeconds: number): HostChartPoint[] {
  return timeline(
    history,
    intervalSeconds,
    (p) => ({
      cpu: p.cpu_percent,
      cpuMax: p.cpu_percent_max,
      load1: p.load1,
      load5: p.load5,
      load15: p.load15,
      memory: usedPercent(p.memory_used_bytes, p.memory_total_bytes),
      swap: usedPercent(p.swap_used_bytes, p.swap_total_bytes),
    }),
    NO_HOST_SAMPLE,
  );
}

export type DiskChartPoint = { at: number; used: number | null; usedMax: number | null };

// One mount's chart over the range, broken where it has no sample, such as
// while it wasn't mounted.
export function diskChartPoints(history: ServerHistory, disk: DiskHistory, intervalSeconds: number): DiskChartPoint[] {
  return timeline(
    { resolution: history.resolution, from: history.from, to: history.to, series: disk.points },
    intervalSeconds,
    (p): Omit<DiskChartPoint, "at"> => ({ used: p.used_percent, usedMax: p.used_percent_max }),
    { used: null, usedMax: null },
  );
}

export type InterfaceChartPoint = { at: number; rx: number | null; tx: number | null };

// One interface's traffic over the range, broken where it has no sample.
export function interfaceChartPoints(
  history: ServerHistory,
  iface: InterfaceHistory,
  intervalSeconds: number,
): InterfaceChartPoint[] {
  return timeline(
    { resolution: history.resolution, from: history.from, to: history.to, series: iface.points },
    intervalSeconds,
    (p): Omit<InterfaceChartPoint, "at"> => ({ rx: p.rx_bytes_per_second, tx: p.tx_bytes_per_second }),
    { rx: null, tx: null },
  );
}
