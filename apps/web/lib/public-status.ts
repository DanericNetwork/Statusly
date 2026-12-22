// A status page as the public sees it: only what a visitor may see, never
// a monitor's own name, URL or error messages. The public page and the
// editor's preview render the same data with the same components
// (components/public-status).

import { request } from "./api";
import type { Impact, IncidentStatus } from "./incidents";
import type { MonitorStatus } from "./monitors";
import type { StatusPageTheme } from "./status-pages";

// The state of the page as a whole, from its monitors and its open
// incidents: unknown while no monitor is up, down or degraded and no open
// incident says more. degraded is a minor incident, or a degraded monitor.
export type OverallStatus = "operational" | "degraded" | "partial_outage" | "major_outage" | "unknown";

// An incident as a day of the history names it.
export type PublicDayIncident = { title: string; impact: Impact };

// One UTC day of a monitor's history: its checks, how many were up, how
// long its status was down in seconds (null in the editor's preview, which
// doesn't know it), their average response time (null when none was
// measured, or while the page hides response times), and the page's
// incidents that affected the monitor that day.
export type PublicDay = {
  at: string;
  checks: number;
  up: number;
  down_seconds: number | null;
  latency_ms: number | null;
  incidents: PublicDayIncident[];
};

export type PublicMonitor = {
  // The page's display name, or the monitor's name when none is set.
  name: string;
  // The address the monitor checks; null unless the page shows it.
  url: string | null;
  status: MonitorStatus;
  // The worst impact of the page's open incidents that affect the monitor,
  // or null.
  incident_impact: Impact | null;
  // Uptime over the days shown, as a percentage; null without checks.
  uptime: number | null;
  // The average response time over the days shown; null when none was
  // measured.
  latency_ms: number | null;
  // The days shown, oldest first, ending with today.
  days: PublicDay[];
};

export type PublicGroup = { name: string; monitors: PublicMonitor[] };

// One post on an incident's timeline. The message is Markdown.
export type PublicIncidentUpdate = { status: IncidentStatus; message: string; created_at: string };

// An incident as a status page shows it. monitors are the display names
// of the affected monitors on the page; updates are newest first.
export type PublicIncident = {
  title: string;
  impact: Impact;
  status: IncidentStatus;
  started_at: string;
  resolved_at: string | null;
  monitors: string[];
  updates: PublicIncidentUpdate[];
};

// One occurrence of a maintenance window: in effect (active), still to
// come, or (in the history) over. monitors are the display names of the
// covered monitors on the page.
export type PublicMaintenance = {
  title: string;
  description: string;
  starts_at: string;
  ends_at: string;
  active: boolean;
  monitors: string[];
};

export type PublicStatusPage = {
  title: string;
  description: string;
  header_html: string;
  footer_html: string;
  style: string;
  theme: StatusPageTheme;
  accent_color: string | null;
  show_uptime: boolean;
  show_response_times: boolean;
  history_days: number;
  logo_url: string | null;
  // The page's own stylesheet, versioned, or null when it has none. Its CSS
  // is never part of this data, so it never ends up inline in the HTML.
  custom_css_url: string | null;
  status: OverallStatus;
  // The open incidents, the latest to start first.
  incidents: PublicIncident[];
  // Maintenance in effect, then maintenance starting within 7 days.
  maintenance: PublicMaintenance[];
  groups: PublicGroup[];
};

// A published page as GET /api/public/status/{slug} answers it: what the
// page shows, plus what its <head> needs.
export type PublishedStatusPage = PublicStatusPage & {
  noindex: boolean;
  favicon_url: string | null;
};

// The public data of a page. No session or CSRF token: anyone may ask.
export function publicStatusUrl(slug: string): string {
  return `/api/public/status/${encodeURIComponent(slug)}`;
}

// Reads a published page in the browser; 404 (an ApiError) for a draft
// or an unknown slug, 401 for a protected page the visitor hasn't unlocked.
export async function fetchPublishedStatusPage(slug: string): Promise<PublishedStatusPage> {
  return (await request<{ status_page: PublishedStatusPage }>("GET", publicStatusUrl(slug))).status_page;
}

// What a visitor sees of a password-protected page before unlocking it:
// enough to recognise it, nothing of its status.
export type LockedStatusPage = Pick<PublishedStatusPage, "title" | "theme" | "accent_color" | "logo_url" | "favicon_url">;

// The backend's error code for a protected page without access.
export const PASSWORD_REQUIRED = "password_required";

// Unlocks a protected page in the browser: the backend sets an access
// cookie. A wrong password is a 422 (code "wrong_password"), too many
// tries a 429.
export async function unlockStatusPage(slug: string, password: string): Promise<void> {
  await request<null>("POST", `${publicStatusUrl(slug)}/unlock`, {}, { password });
}

// The cookies that give access to protected pages, one per page.
const ACCESS_COOKIE = /^(__Host-)?statusly_status_\d+$/;

// The visitor's access cookies of a Cookie header, as a Cookie header of
// their own, or undefined without any. The server passes only these on to
// the backend, never another cookie such as the session.
export function accessCookies(cookie: string | null): string | undefined {
  const kept = (cookie ?? "")
    .split(";")
    .map((part) => part.trim())
    .filter((part) => ACCESS_COOKIE.test(part.slice(0, part.indexOf("="))));
  return kept.length > 0 ? kept.join("; ") : undefined;
}

// One entry of a page's history: a resolved incident or a finished
// maintenance occurrence.
export type PublicHistoryItem = { incident: PublicIncident } | { maintenance: PublicMaintenance };

// One page of what ended in the last 90 days, the latest to end first.
// pages is how many pages there are, at least 1.
export type PublicHistory = { items: PublicHistoryItem[]; page: number; pages: number };

// The history of a page, one page (from 1) at a time.
export function publicHistoryUrl(slug: string, page: number): string {
  return `${publicStatusUrl(slug)}/history?page=${page}`;
}

// The state of the page from its monitors alone (the preview has no
// incidents), as the backend works it out: operational while every monitor
// that is up, down or degraded is up, degraded while some are degraded and
// none is down, a major outage when all of them are down, a partial outage
// otherwise. Pending, paused and maintenance monitors don't count.
export function overallStatus(statuses: readonly MonitorStatus[]): OverallStatus {
  const known = statuses.filter((s) => s === "up" || s === "down" || s === "degraded");
  if (known.length === 0) return "unknown";
  const down = known.filter((s) => s === "down").length;
  const degraded = known.filter((s) => s === "degraded").length;
  if (down === 0) return degraded === 0 ? "operational" : "degraded";
  return down === known.length ? "major_outage" : "partial_outage";
}
