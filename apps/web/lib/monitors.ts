// The monitors API (internal/monitor): the typed client, its types, and the
// form schema for the settings every monitor type shares. Each type's own
// config form lives in components/monitors/types/. Schema messages are keys
// under "FormErrors" in the message files.

import { z } from "zod";

import { request } from "./api";
import { isHttpUrl } from "./http";
import { change } from "./session";

// "maintenance": a maintenance window covers the monitor. Its checks still
// run, but don't alert or count as down time. "degraded": some of its
// locations are down, but not enough for its confirmation rule, so it
// doesn't alert.
export type MonitorStatus = "pending" | "up" | "down" | "degraded" | "paused" | "maintenance";

// When a monitor that runs from several locations counts as down: when one
// location is down (any), more than half of them (quorum), or every one
// (all). Offline agents don't count.
export const CONFIRMATIONS = ["any", "quorum", "all"] as const;
export type Confirmation = (typeof CONFIRMATIONS)[number];
export const DEFAULT_CONFIRMATION: Confirmation = "quorum";
export const MAX_LOCATIONS = 10;

// A monitor as the API returns it. Intervals and timeouts are in seconds;
// secrets in config are masked. A push monitor has its push token and the
// URL to call with it.
export type Monitor = {
  id: number;
  name: string;
  type: string;
  config: Record<string, unknown>;
  interval_seconds: number;
  timeout_seconds: number;
  retries: number;
  paused: boolean;
  tags: string[];
  /** The notification channels its alerts go to. */
  channel_ids: number[];
  /** Where it runs from: MASTER (this server) and agents' ids, MASTER first, then agents by id. */
  locations: string[];
  confirmation: Confirmation;
  /** The address status pages show for it instead of the one it checks, or null. */
  public_url: string | null;
  status: MonitorStatus;
  status_since: string;
  created_at: string;
  updated_at: string;
  push_token?: string;
  push_url?: string;
  /** The agent whose host it checks from outside; its settings own the monitor, so it can't be edited here. */
  host_of_agent?: number | null;
};

// The newest check of a monitor.
export type LastCheck = {
  checked_at: string;
  status: "up" | "down";
  latency_ms: number | null;
  message: string;
};

// What a test of a draft found: one check from one place, stored nowhere.
export type TestResult = {
  status: "up" | "down";
  latency_ms: number;
  message: string;
};

// One hour of the uptime bar: the checks in the UTC hour that starts at `at`.
export type UptimeHour = { at: string; checks: number; up: number };

// One monitor in GET /api/monitors/summary. uptime_bar has 24 hours, oldest
// first, ending with the current one.
export type MonitorSummary = {
  id: number;
  name: string;
  // The address a status page shows: the monitor's public_url, or else the
  // one an http monitor checks, without sign-in details, query and
  // fragment. null for another type without a public_url.
  url: string | null;
  status: MonitorStatus;
  status_since: string;
  uptime_24h: number | null;
  uptime_30d: number | null;
  last_check: LastCheck | null;
  uptime_bar: UptimeHour[];
};

// A POST body, and a PATCH body with every field set. Without channel_ids,
// a new monitor gets the default channels and an edit keeps its channels.
// A new location starts as pending; a removed one stops being checked. A
// push monitor always runs on MASTER only, an agent-only type on exactly
// one agent.
export type MonitorInput = {
  name: string;
  type: string;
  config: Record<string, unknown>;
  interval_seconds: number;
  timeout_seconds: number;
  retries: number;
  tags: string[];
  locations: string[];
  confirmation?: Confirmation;
  // "" removes the monitor's own; left out, an edit keeps it.
  public_url?: string;
  channel_ids?: number[];
};

// One location of a monitor in GET /api/monitors/{id}/locations. counts is
// false for an agent that is offline or never enrolled: it doesn't count
// toward the confirmation rule. last_check is its newest result.
export type LocationState = {
  location: string;
  status: "pending" | "up" | "down";
  failures: number;
  counts: boolean;
  last_check: LastCheck | null;
};

export type StatsRange = "24h" | "7d" | "30d" | "90d";
export const STATS_RANGES: readonly StatsRange[] = ["24h", "7d", "30d", "90d"];

// The response times of one point of a series: a bucket of checks, or one
// check when the resolution is "raw". Null when no check in it measured one.
export type LatencyPoint = {
  at: string;
  latency_avg_ms: number | null;
  latency_min_ms: number | null;
  latency_max_ms: number | null;
  latency_p95_ms: number | null;
};

// One point of the monitor's stats series, with its checks and how many
// were up by the monitor's own status.
export type StatsPoint = LatencyPoint & { checks: number; up: number };

// The response times measured from one location.
export type LocationSeries = { location: string; series: LatencyPoint[] };

// GET /api/monitors/{id}/stats. The series are oldest first and leave out
// buckets without checks, such as paused time. locations has one series
// per location with checks in the range, past ones too, MASTER first.
export type Stats = {
  range: StatsRange;
  from: string;
  to: string;
  resolution: "raw" | "hour" | "day";
  checks: number;
  up: number;
  uptime: number | null;
  latency_avg_ms: number | null;
  series: StatsPoint[];
  locations: LocationSeries[];
};

// One mount of a server, as GET /api/monitors/{id}/server-metrics returns
// it. used_percent is df's: used of used plus available, so the space only
// root may use doesn't count as free.
export type ServerDisk = {
  mount: string;
  fs_type: string;
  used_bytes: number;
  available_bytes: number;
  total_bytes: number;
  used_percent: number;
};

// One network interface of a server, with its traffic since the check
// before.
export type ServerInterface = { name: string; rx_bytes_per_second: number; tx_bytes_per_second: number };

// The newest metrics a server monitor's agent sent.
export type ServerSnapshot = {
  checked_at: string;
  cpu_percent: number;
  load1: number;
  load5: number;
  load15: number;
  memory_used_bytes: number;
  memory_total_bytes: number;
  swap_used_bytes: number;
  swap_total_bytes: number;
  uptime_seconds: number;
  os: string;
  kernel: string;
  disks: ServerDisk[];
  interfaces: ServerInterface[];
};

// One point of a server's metrics: one sample when the resolution is "raw",
// else the averages of a bucket. cpu_percent_max is the busiest sample's
// and disk_used_percent the fullest disk's, null when no sample had a disk.
// Byte values of a bucket are averages, so they may have fractions.
export type ServerPoint = {
  at: string;
  samples: number;
  cpu_percent: number;
  cpu_percent_max: number;
  load1: number;
  memory_used_bytes: number;
  memory_total_bytes: number;
  swap_used_bytes: number;
  swap_total_bytes: number;
  disk_used_percent: number | null;
  net_rx_bytes_per_second: number;
  net_tx_bytes_per_second: number;
};

// GET /api/monitors/{id}/server-metrics. latest is the newest sample
// whatever the range, or null before the first one. The series is oldest
// first, at the same resolution as the stats of the range.
export type ServerMetrics = {
  range: StatsRange;
  from: string;
  to: string;
  resolution: Stats["resolution"];
  latest: ServerSnapshot | null;
  series: ServerPoint[];
};

// One raw check in GET /api/monitors/{id}/results. `maintenance`: it was
// checked during a maintenance window.
export type CheckResult = {
  id: number;
  checked_at: string;
  status: "up" | "down";
  latency_ms: number | null;
  maintenance: boolean;
  message: string;
  source: string;
};

// One stretch of down time in GET /api/monitors/{id}/outages: ended_at is
// null while it lasts. The message is the check's reason.
export type Outage = {
  id: number;
  started_at: string;
  ended_at: string | null;
  message: string;
};

// A page of history, newest first. `next` is the `before` of the page after
// it, or null on the last page.
export type ResultsPage = { results: CheckResult[]; next: string | null };
export type OutagesPage = { outages: Outage[]; next: string | null };

// Matches the backend's limits in internal/monitor.
export const MIN_INTERVAL = 20;
export const MAX_INTERVAL = 24 * 60 * 60;
export const DEFAULT_INTERVAL = 60;
export const DEFAULT_TIMEOUT = 10;
export const MAX_RETRIES = 10;
const MAX_NAME_LENGTH = 100;
const MAX_TAGS = 20;
const MAX_TAG_LENGTH = 40;
const MAX_CHANNELS = 50;
const MAX_PUBLIC_URL_LENGTH = 2048;

// A monitor's public_url: empty, or an http(s) URL without sign-in details,
// since every visitor of a status page sees it.
function publicUrlProblem(s: string): string | null {
  if (s === "") return null;
  if (!isHttpUrl(s)) return "urlInvalid";
  const u = new URL(s);
  return u.username || u.password ? "publicUrlCredentials" : null;
}

const wholeNumber = () => z.number({ error: "numberRequired" }).int("wholeNumber");

// The settings every monitor has. A type's form adds `config` to it.
export const monitorBaseSchema = z.object({
  name: z.string().trim().min(1, "monitorNameRequired").max(MAX_NAME_LENGTH, "monitorNameTooLong"),
  type: z.string().min(1, "monitorTypeRequired"),
  interval_seconds: wholeNumber().min(MIN_INTERVAL, "intervalRange").max(MAX_INTERVAL, "intervalRange"),
  // The upper bound is the interval: see timeoutBelowInterval.
  timeout_seconds: wholeNumber().min(1, "timeoutTooShort"),
  retries: wholeNumber().min(0, "retriesRange").max(MAX_RETRIES, "retriesRange"),
  tags: z.array(z.string().max(MAX_TAG_LENGTH, "tagTooLong")).max(MAX_TAGS, "tooManyTags"),
  channel_ids: z.array(z.number().int()).max(MAX_CHANNELS, "tooManyChannels"),
  locations: z.array(z.string().min(1)).min(1, "locationsRequired").max(MAX_LOCATIONS, "tooManyLocations"),
  confirmation: z.enum(CONFIRMATIONS),
  public_url: z
    .string()
    .trim()
    .max(MAX_PUBLIC_URL_LENGTH, "urlTooLong")
    .superRefine((s, ctx) => {
      const problem = publicUrlProblem(s);
      if (problem) ctx.addIssue({ code: "custom", message: problem });
    }),
});

// The backend refuses a timeout that isn't shorter than the interval.
export function timeoutBelowInterval(v: { interval_seconds: number; timeout_seconds: number }, ctx: z.RefinementCtx) {
  if (v.timeout_seconds >= v.interval_seconds) {
    ctx.addIssue({ code: "custom", message: "timeoutNotBelowInterval", path: ["timeout_seconds"] });
  }
}

export async function listMonitors(): Promise<Monitor[]> {
  return (await request<{ monitors: Monitor[] }>("GET", "/api/monitors")).monitors;
}

export async function monitorSummary(): Promise<MonitorSummary[]> {
  return (await request<{ monitors: MonitorSummary[] }>("GET", "/api/monitors/summary")).monitors;
}

export async function getMonitor(id: number): Promise<Monitor> {
  return (await request<{ monitor: Monitor }>("GET", `/api/monitors/${id}`)).monitor;
}

export async function monitorStats(id: number, range: StatsRange): Promise<Stats> {
  return request<Stats>("GET", `/api/monitors/${id}/stats?range=${range}`);
}

// Only for a monitor of type "server"; another type answers 404.
export async function serverMetrics(id: number, range: StatsRange): Promise<ServerMetrics> {
  return request<ServerMetrics>("GET", `/api/monitors/${id}/server-metrics?range=${range}`);
}

// In the order of the monitor's locations.
export async function monitorLocations(id: number): Promise<LocationState[]> {
  return (await request<{ locations: LocationState[] }>("GET", `/api/monitors/${id}/locations`)).locations;
}

function pageQuery(before: string | null, location: string | null = null): string {
  const params = new URLSearchParams();
  if (location) params.set("location", location);
  if (before) params.set("before", before);
  const query = params.toString();
  return query ? `?${query}` : "";
}

// With a location, only the checks from there.
export async function monitorResults(id: number, before: string | null = null, location: string | null = null): Promise<ResultsPage> {
  return request<ResultsPage>("GET", `/api/monitors/${id}/results${pageQuery(before, location)}`);
}

export async function monitorOutages(id: number, before: string | null = null): Promise<OutagesPage> {
  return request<OutagesPage>("GET", `/api/monitors/${id}/outages${pageQuery(before)}`);
}

// A 422 has `fields`, with config problems under "config.<setting>".
export async function createMonitor(input: MonitorInput): Promise<Monitor> {
  return (await change<{ monitor: Monitor }>("POST", "/api/monitors", input)).monitor;
}

// The config replaces the stored one; a secret left out of it is kept.
export async function updateMonitor(id: number, input: MonitorInput): Promise<Monitor> {
  return (await change<{ monitor: Monitor }>("PATCH", `/api/monitors/${id}`, input)).monitor;
}

// Runs the draft's check once without saving anything, from `location`:
// this server or an online agent, named as in `locations`. With an id the
// draft is an edit of that monitor, so a secret left out is the stored one.
// A 422 has `fields` like a save, and `location` when the agent can't run
// it.
export async function testMonitor(input: MonitorInput, id: number | null, location: string): Promise<TestResult> {
  const path = id === null ? "/api/monitors/test" : `/api/monitors/${id}/test`;
  const url = `${path}?location=${encodeURIComponent(location)}`;
  return (await change<{ result: TestResult }>("POST", url, input)).result;
}

export async function deleteMonitor(id: number): Promise<void> {
  await change<null>("DELETE", `/api/monitors/${id}`);
}

export async function pauseMonitor(id: number): Promise<Monitor> {
  return (await change<{ monitor: Monitor }>("POST", `/api/monitors/${id}/pause`)).monitor;
}

export async function resumeMonitor(id: number): Promise<Monitor> {
  return (await change<{ monitor: Monitor }>("POST", `/api/monitors/${id}/resume`)).monitor;
}

// A push monitor's new token: the old push URL stops working at once.
export async function regeneratePushToken(id: number): Promise<Monitor> {
  return (await change<{ monitor: Monitor }>("POST", `/api/monitors/${id}/push-token`)).monitor;
}

const HOUR_MS = 60 * 60 * 1000;
export const BAR_HOURS = 24;

function hourStart(ms: number): number {
  return Math.floor(ms / HOUR_MS) * HOUR_MS;
}

// An uptime bar without checks: the current UTC hour and the 23 before it.
export function emptyBar(now: Date = new Date()): UptimeHour[] {
  const last = hourStart(now.getTime());
  return Array.from({ length: BAR_HOURS }, (_, i) => ({
    at: new Date(last - (BAR_HOURS - 1 - i) * HOUR_MS).toISOString(),
    checks: 0,
    up: 0,
  }));
}

// Counts one check in the bar. A check in a later hour than the bar's last
// moves the bar on to end at that hour; a check older than its first hour
// changes nothing.
export function countCheck(bar: UptimeHour[], checkedAt: string, up: boolean): UptimeHour[] {
  const at = hourStart(Date.parse(checkedAt));
  if (Number.isNaN(at)) return bar;
  const last = bar.length > 0 ? Date.parse(bar[bar.length - 1].at) : Number.NaN;
  const hours = at <= last ? bar : emptyBar(new Date(at)).map((h) => bar.find((o) => Date.parse(o.at) === Date.parse(h.at)) ?? h);
  return hours.map((h) => (Date.parse(h.at) === at ? { ...h, checks: h.checks + 1, up: h.up + (up ? 1 : 0) } : h));
}

// The share of checks in the bar that were up, as a percentage, or null
// without checks.
export function barUptime(bar: UptimeHour[]): number | null {
  let checks = 0;
  let up = 0;
  for (const h of bar) {
    checks += h.checks;
    up += h.up;
  }
  return checks === 0 ? null : (100 * up) / checks;
}

const DAY_MS = 24 * HOUR_MS;
export const DAY_BAR_DAYS = 90;

// The 90-day bar: the current UTC day and the 89 before it, each with the
// checks of its daily bucket in the series of the 90d stats.
export function dayBar(series: StatsPoint[], now: Date = new Date()): UptimeHour[] {
  const last = Math.floor(now.getTime() / DAY_MS) * DAY_MS;
  const byDay = new Map(series.map((p) => [Date.parse(p.at), p]));
  return Array.from({ length: DAY_BAR_DAYS }, (_, i) => {
    const at = last - (DAY_BAR_DAYS - 1 - i) * DAY_MS;
    const p = byDay.get(at);
    return { at: new Date(at).toISOString(), checks: p?.checks ?? 0, up: p?.up ?? 0 };
  });
}

// One point of the response-time chart, at a time in ms. A null latency
// breaks the line.
export type ChartPoint = { at: number; latency: number | null };

// A series over a range as chart points, with `empty` wherever nothing was
// measured, so paused time shows as a gap rather than a line drawn across
// it. A raw series breaks wherever two points are more than two intervals
// apart; a bucketed one has every bucket from `from` to `to`.
export function timeline<P extends { at: string }, V extends object>(
  range: { resolution: Stats["resolution"]; from: string; to: string; series: readonly P[] },
  intervalSeconds: number,
  value: (point: P) => V,
  empty: V,
): ({ at: number } & V)[] {
  if (range.resolution === "raw") {
    const gap = 2 * intervalSeconds * 1000;
    const points: ({ at: number } & V)[] = [];
    let prev = Number.NaN;
    for (const p of range.series) {
      const at = Date.parse(p.at);
      if (at - prev > gap) points.push({ at: prev + (at - prev) / 2, ...empty });
      points.push({ at, ...value(p) });
      prev = at;
    }
    return points;
  }
  const step = range.resolution === "hour" ? HOUR_MS : DAY_MS;
  const byBucket = new Map(range.series.map((p) => [Date.parse(p.at), p]));
  const points: ({ at: number } & V)[] = [];
  for (let at = Date.parse(range.from); at <= Date.parse(range.to); at += step) {
    const p = byBucket.get(at);
    points.push({ at, ...(p ? value(p) : empty) });
  }
  return points;
}

// A response-time series over a range: one point per check (24h) or per
// bucket, null where no check ran.
export function chartPoints(
  range: { resolution: Stats["resolution"]; from: string; to: string; series: readonly LatencyPoint[] },
  intervalSeconds: number,
): ChartPoint[] {
  return timeline(range, intervalSeconds, (p) => ({ latency: p.latency_avg_ms }), { latency: null });
}

// The response-time chart of a range, a line per location. Each location's
// line is cut into stretches at the gaps chartPoints leaves, one key per
// stretch, so the points share one list: a line may join over the other
// locations' points (which don't have its key), but never over a gap.
export type LocationChart = {
  points: ({ at: number } & Record<string, number>)[];
  lines: { location: string; keys: string[] }[];
};

export function locationChart(stats: Stats, intervalSeconds: number): LocationChart {
  const rows = new Map<number, { at: number } & Record<string, number>>();
  const lines = stats.locations.map(({ location, series }, i) => {
    const keys: string[] = [];
    let open = false;
    for (const p of chartPoints({ ...stats, series }, intervalSeconds)) {
      if (p.latency === null) {
        open = false;
        continue;
      }
      if (!open) {
        keys.push(`l${i}s${keys.length}`);
        open = true;
      }
      const row = rows.get(p.at) ?? { at: p.at };
      row[keys[keys.length - 1]] = p.latency;
      rows.set(p.at, row);
    }
    return { location, keys };
  });
  return { points: [...rows.values()].sort((a, b) => a.at - b.at), lines };
}

// One point of the server charts, at a time in ms; percentages are 0–100.
// Null breaks the line.
export type ServerChartPoint = {
  at: number;
  cpu: number | null;
  cpuMax: number | null;
  memory: number | null;
  disk: number | null;
  rx: number | null;
  tx: number | null;
};

const NO_SAMPLE: Omit<ServerChartPoint, "at"> = { cpu: null, cpuMax: null, memory: null, disk: null, rx: null, tx: null };

// The server charts of a range, with gaps like the response-time chart.
export function serverChartPoints(metrics: ServerMetrics, intervalSeconds: number): ServerChartPoint[] {
  return timeline(
    metrics,
    intervalSeconds,
    (p) => ({
      cpu: p.cpu_percent,
      cpuMax: p.cpu_percent_max,
      memory: usedPercent(p.memory_used_bytes, p.memory_total_bytes),
      disk: p.disk_used_percent,
      rx: p.net_rx_bytes_per_second,
      tx: p.net_tx_bytes_per_second,
    }),
    NO_SAMPLE,
  );
}

// used as a percentage of total, or null when there is no total, such as a
// server without swap.
export function usedPercent(used: number, total: number): number | null {
  return total > 0 ? Math.min(100, Math.max(0, (used / total) * 100)) : null;
}

// The Intl units for bytes, a thousand apart, as disks and networks count.
const BYTE_UNITS = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte", "petabyte"] as const;
export type ByteUnit = (typeof BYTE_UNITS)[number];

// A number of bytes in the largest unit that keeps it at 1 or more, such
// as 1_200_000 as 1.2 megabyte, for Intl.NumberFormat's unit style with one
// decimal. A value that would round up to 1000 moves up a unit as well, so
// it reads "1 MB" rather than "1,000 kB".
export function scaleBytes(bytes: number): { value: number; unit: ByteUnit } {
  let value = Number.isFinite(bytes) ? Math.max(0, bytes) : 0;
  let i = 0;
  while (value >= 999.95 && i < BYTE_UNITS.length - 1) {
    value /= 1000;
    i++;
  }
  return { value, unit: BYTE_UNITS[i] };
}
