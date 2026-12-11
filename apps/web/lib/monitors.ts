// The monitors API (internal/monitor): the typed client, its types, and the
// form schema for the settings every monitor type shares. Each type's own
// config form lives in components/monitors/types/. Schema messages are keys
// under "FormErrors" in the message files.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

// "maintenance": a maintenance window covers the monitor. Its checks still
// run, but don't alert or count as down time.
export type MonitorStatus = "pending" | "up" | "down" | "paused" | "maintenance";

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
  /** Where it runs from: MASTER (this server) or an agent's id. */
  location: string;
  status: MonitorStatus;
  status_since: string;
  created_at: string;
  updated_at: string;
  push_token?: string;
  push_url?: string;
};

// The newest check of a monitor.
export type LastCheck = {
  checked_at: string;
  status: "up" | "down";
  latency_ms: number | null;
  message: string;
};

// One hour of the uptime bar: the checks in the UTC hour that starts at `at`.
export type UptimeHour = { at: string; checks: number; up: number };

// One monitor in GET /api/monitors/summary. uptime_bar has 24 hours, oldest
// first, ending with the current one.
export type MonitorSummary = {
  id: number;
  name: string;
  status: MonitorStatus;
  status_since: string;
  uptime_24h: number | null;
  uptime_30d: number | null;
  last_check: LastCheck | null;
  uptime_bar: UptimeHour[];
};

// A POST body, and a PATCH body with every field set. Without channel_ids,
// a new monitor gets the default channels and an edit keeps its channels.
// A new location starts the monitor over there, as pending; a push monitor
// always runs on MASTER.
export type MonitorInput = {
  name: string;
  type: string;
  config: Record<string, unknown>;
  interval_seconds: number;
  timeout_seconds: number;
  retries: number;
  tags: string[];
  location: string;
  channel_ids?: number[];
};

export type StatsRange = "24h" | "7d" | "30d" | "90d";
export const STATS_RANGES: readonly StatsRange[] = ["24h", "7d", "30d", "90d"];

// One point of a stats series: a bucket of checks, or one check when the
// resolution is "raw". Latencies are null when no check in it measured one.
export type StatsPoint = {
  at: string;
  checks: number;
  up: number;
  latency_avg_ms: number | null;
  latency_min_ms: number | null;
  latency_max_ms: number | null;
  latency_p95_ms: number | null;
};

// GET /api/monitors/{id}/stats. The series is oldest first and leaves out
// buckets without checks, such as paused time.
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
  location: z.string().min(1),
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

function pageQuery(before: string | null): string {
  return before ? `?before=${encodeURIComponent(before)}` : "";
}

export async function monitorResults(id: number, before: string | null = null): Promise<ResultsPage> {
  return request<ResultsPage>("GET", `/api/monitors/${id}/results${pageQuery(before)}`);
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

// The response-time chart of a range, with null wherever no check ran, so
// paused time shows as a gap rather than a line drawn across it. A raw
// series breaks wherever two results are more than two intervals apart; a
// bucketed one has every bucket from `from` to `to`, the empty ones null.
export function chartPoints(stats: Stats, intervalSeconds: number): ChartPoint[] {
  if (stats.resolution === "raw") {
    const gap = 2 * intervalSeconds * 1000;
    const points: ChartPoint[] = [];
    let prev = Number.NaN;
    for (const p of stats.series) {
      const at = Date.parse(p.at);
      if (at - prev > gap) points.push({ at: prev + (at - prev) / 2, latency: null });
      points.push({ at, latency: p.latency_avg_ms });
      prev = at;
    }
    return points;
  }
  const step = stats.resolution === "hour" ? HOUR_MS : DAY_MS;
  const byBucket = new Map(stats.series.map((p) => [Date.parse(p.at), p.latency_avg_ms]));
  const points: ChartPoint[] = [];
  for (let at = Date.parse(stats.from); at <= Date.parse(stats.to); at += step) {
    points.push({ at, latency: byBucket.get(at) ?? null });
  }
  return points;
}
