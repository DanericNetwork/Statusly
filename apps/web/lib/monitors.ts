// The monitors API (internal/monitor): the typed client, its types, and the
// form schema for the settings every monitor type shares. Each type's own
// config form lives in components/monitors/types/. Schema messages are keys
// under "FormErrors" in the message files.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

export type MonitorStatus = "pending" | "up" | "down" | "paused";

// A monitor as the API returns it. Intervals and timeouts are in seconds;
// secrets in config are masked.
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
  status: MonitorStatus;
  status_since: string;
  created_at: string;
  updated_at: string;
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

// A POST body, and a PATCH body with every field set.
export type MonitorInput = {
  name: string;
  type: string;
  config: Record<string, unknown>;
  interval_seconds: number;
  timeout_seconds: number;
  retries: number;
  tags: string[];
};

// Matches the backend's limits in internal/monitor.
export const MIN_INTERVAL = 20;
export const MAX_INTERVAL = 24 * 60 * 60;
export const DEFAULT_INTERVAL = 60;
export const DEFAULT_TIMEOUT = 10;
export const MAX_RETRIES = 10;
const MAX_NAME_LENGTH = 100;
const MAX_TAGS = 20;
const MAX_TAG_LENGTH = 40;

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
