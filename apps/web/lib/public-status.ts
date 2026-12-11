// A status page as the public sees it: only what a visitor may see, never
// a monitor's own name, URL or error messages. The public page and the
// editor's preview render the same data with the same components
// (components/public-status).

import { request } from "./api";
import type { MonitorStatus } from "./monitors";
import type { StatusPageTheme } from "./status-pages";

// The state of the page as a whole, from its monitors: unknown while none
// of them has an up or down status.
export type OverallStatus = "operational" | "partial_outage" | "major_outage" | "unknown";

// One UTC day of a monitor's history: its checks, how many were up, and
// their average response time (null when none was measured, or while the
// page hides response times).
export type PublicDay = { at: string; checks: number; up: number; latency_ms: number | null };

export type PublicMonitor = {
  // The page's display name, or the monitor's name when none is set.
  name: string;
  status: MonitorStatus;
  // Uptime over the days shown, as a percentage; null without checks.
  uptime: number | null;
  // The average response time over the days shown; null when none was
  // measured.
  latency_ms: number | null;
  // The days shown, oldest first, ending with today.
  days: PublicDay[];
};

export type PublicGroup = { name: string; monitors: PublicMonitor[] };

export type PublicStatusPage = {
  title: string;
  description: string;
  footer_text: string;
  style: string;
  theme: StatusPageTheme;
  accent_color: string | null;
  show_uptime: boolean;
  show_response_times: boolean;
  history_days: number;
  logo_url: string | null;
  status: OverallStatus;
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
// or an unknown slug.
export async function fetchPublishedStatusPage(slug: string): Promise<PublishedStatusPage> {
  return (await request<{ status_page: PublishedStatusPage }>("GET", publicStatusUrl(slug))).status_page;
}

// Operational while every monitor that is up or down is up, a major outage
// when all of them are down, a partial outage in between. Pending, paused
// and maintenance monitors don't count.
export function overallStatus(statuses: readonly MonitorStatus[]): OverallStatus {
  const known = statuses.filter((s) => s === "up" || s === "down");
  if (known.length === 0) return "unknown";
  const down = known.filter((s) => s === "down").length;
  if (down === 0) return "operational";
  return down === known.length ? "major_outage" : "partial_outage";
}
