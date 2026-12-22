"use client";

import { useNow, useTranslations } from "next-intl";
import { useEffect, useMemo, useRef, useState } from "react";

import { StatusPageView } from "@/components/public-status/status-page-view";
import { Badge } from "@/components/ui/badge";
import { barUptime, dayBar, monitorStats, type MonitorSummary, type StatsPoint } from "@/lib/monitors";
import { overallStatus, type PublicMonitor, type PublicStatusPage } from "@/lib/public-status";
import { htmlPreview, publicPath, type CustomHtml, type StatusPageValues } from "@/lib/status-pages";

import type { Layout } from "./layout-state";
import { PREVIEW_SCOPE_ATTRIBUTE, scopedPreviewCss } from "./preview-css";

// The average response time of the points from `from` on, weighted by
// their checks; null when none measured one.
function averageLatency(series: StatsPoint[], from: number): number | null {
  let total = 0;
  let checks = 0;
  for (const p of series) {
    if (p.latency_avg_ms === null || Date.parse(p.at) < from) continue;
    total += p.latency_avg_ms * p.checks;
    checks += p.checks;
  }
  return checks === 0 ? null : total / checks;
}

// The public data of a page as it would be with the editor's values and
// layout: what the public page will show once saved, from the monitors'
// current status and their daily history (as far as it has loaded). The
// header and footer HTML are the backend's sanitized copy of the values'
// (useSanitizedHtml). The preview shows no incidents or maintenance: they
// come and go on their own, apart from the page's settings. Nor does it
// know each day's down time, which the public page reads from the
// monitors' status changes.
export function previewPage(
  values: StatusPageValues,
  layout: Layout,
  monitors: ReadonlyMap<number, MonitorSummary>,
  history: ReadonlyMap<number, StatsPoint[]>,
  logoUrl: string | null,
  now: Date,
  html: CustomHtml,
): PublicStatusPage {
  const groups = layout.map((g) => ({
    name: g.name.trim(),
    monitors: g.monitors.map((m): PublicMonitor => {
      const series = history.get(m.monitor_id) ?? [];
      const latency = new Map(series.map((p) => [Date.parse(p.at), p.latency_avg_ms]));
      const days = dayBar(series, now)
        .slice(-values.history_days)
        .map((d) => ({ ...d, down_seconds: null, latency_ms: latency.get(Date.parse(d.at)) ?? null, incidents: [] }));
      return {
        name: m.display_name.trim() || monitors.get(m.monitor_id)?.name || m.monitor_name,
        url: m.show_url ? (monitors.get(m.monitor_id)?.url ?? null) : null,
        status: monitors.get(m.monitor_id)?.status ?? "pending",
        incident_impact: null,
        uptime: barUptime(days),
        latency_ms: days.length > 0 ? averageLatency(series, Date.parse(days[0].at)) : null,
        days,
      };
    }),
  }));
  return {
    title: values.title.trim(),
    description: values.description.trim(),
    header_html: html.header_html,
    footer_html: html.footer_html,
    style: values.style,
    theme: values.theme,
    accent_color: /^#[0-9a-fA-F]{6}$/.test(values.accent_color) ? values.accent_color.toLowerCase() : null,
    show_uptime: values.show_uptime,
    show_response_times: values.show_response_times,
    history_days: values.history_days,
    logo_url: logoUrl,
    // The preview applies the unsaved CSS itself (scopedPreviewCss).
    custom_css_url: null,
    status: overallStatus(groups.flatMap((g) => g.monitors.map((m) => m.status))),
    incidents: [],
    maintenance: [],
    groups,
  };
}

// Loads the 90-day history of each monitor once, as it shows up in ids.
function useHistory(ids: readonly number[]): ReadonlyMap<number, StatsPoint[]> {
  const [history, setHistory] = useState<ReadonlyMap<number, StatsPoint[]>>(new Map());
  const requested = useRef(new Set<number>());
  const key = ids.join(",");

  useEffect(() => {
    if (key === "") return;
    for (const id of key.split(",").map(Number)) {
      if (requested.current.has(id)) continue;
      requested.current.add(id);
      monitorStats(id, "90d").then(
        (stats) => setHistory((h) => new Map(h).set(id, stats.series)),
        // The bar stays empty; a later preview tries again.
        () => requested.current.delete(id),
      );
    }
  }, [key]);

  return history;
}

// How long the HTML has to stay unchanged before it is sanitized again.
const SANITIZE_DELAY_MS = 300;

// The header and footer HTML as the backend sanitizes them, following the
// editor's values. The web app never sanitizes HTML itself, so the preview
// shows the backend's answer: what saving keeps. Until the first answer,
// and while the HTML is too long, it shows the last one it has.
export function useSanitizedHtml(headerHtml: string, footerHtml: string): CustomHtml {
  const [sanitized, setSanitized] = useState<CustomHtml>({ header_html: "", footer_html: "" });
  const latest = useRef(0);
  const first = useRef(true);

  useEffect(() => {
    const request = ++latest.current;
    const html = { header_html: headerHtml.trim(), footer_html: footerHtml.trim() };
    const delay = first.current ? 0 : SANITIZE_DELAY_MS;
    first.current = false;
    const timer = setTimeout(() => {
      if (html.header_html === "" && html.footer_html === "") {
        setSanitized(html);
        return;
      }
      htmlPreview(html).then(
        (answer) => {
          if (request === latest.current) setSanitized(answer);
        },
        // The form shows a size problem; anything else, the next change
        // tries again.
        () => {},
      );
    }, delay);
    return () => clearTimeout(timer);
  }, [headerHtml, footerHtml]);

  return sanitized;
}

// The public page as it will look, rendered by the same component with the
// editor's unsaved values, next to the form.
export function Preview({
  values,
  layout,
  monitors,
  logoUrl,
}: {
  values: StatusPageValues;
  layout: Layout;
  monitors: ReadonlyMap<number, MonitorSummary>;
  logoUrl: string | null;
}) {
  const t = useTranslations("StatusPageEditor");
  const now = useNow({ updateInterval: 60_000 });
  const history = useHistory(layout.flatMap((g) => g.monitors.map((m) => m.monitor_id)));
  const html = useSanitizedHtml(values.header_html, values.footer_html);
  const page = previewPage(values, layout, monitors, history, logoUrl, now, html);
  const customCss = useMemo(() => scopedPreviewCss(values.custom_css), [values.custom_css]);

  return (
    <section aria-label={t("preview")} className="flex min-h-0 w-full min-w-0 flex-col border bg-card shadow-node">
      <div className="flex items-center gap-2 border-b px-3 py-2">
        <span className="label-caps">{t("preview")}</span>
        <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">{publicPath(values.slug.trim() || "…")}</span>
        {!values.published && <Badge variant="outline">{t("draft")}</Badge>}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto" {...{ [PREVIEW_SCOPE_ATTRIBUTE]: "" }}>
        {customCss && <style>{customCss}</style>}
        <StatusPageView page={page} className="min-h-full" />
      </div>
    </section>
  );
}
