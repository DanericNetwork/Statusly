"use client";

import { useFormatter, useTranslations } from "next-intl";

import { StatusDot } from "@/components/monitors/status-dot";
import type { PublicDay, PublicMonitor } from "@/lib/public-status";

import type { StyleProps } from ".";
import { Groups, IncidentMark, useUptimeFormat, MonitorName } from "./shared";

// A grid of tiles, one per monitor: its status, uptime and, when the page
// shows response times, a sparkline of the daily average. The grid follows
// the width it gets rather than the screen's, so the editor's narrower
// preview shows it as the public page would at that width.
export function CardsStyle({ page }: StyleProps) {
  return (
    <Groups page={page}>
      {(group) => (
        <div className="@container">
          <ul className="sl-monitors grid gap-3 @sm:grid-cols-2 @xl:grid-cols-3">
            {group.monitors.map((monitor, i) => (
              <MonitorCard
                key={i}
                monitor={monitor}
                showUptime={page.show_uptime}
                showLatency={page.show_response_times}
                days={page.history_days}
              />
            ))}
          </ul>
        </div>
      )}
    </Groups>
  );
}

function MonitorCard({
  monitor,
  showUptime,
  showLatency,
  days,
}: {
  monitor: PublicMonitor;
  showUptime: boolean;
  showLatency: boolean;
  days: number;
}) {
  const t = useTranslations("PublicStatus");
  const format = useFormatter();
  const percent = useUptimeFormat()(monitor.uptime);
  const measured = showLatency && monitor.days.some((d) => d.latency_ms !== null);

  return (
    <li className="sl-monitor flex min-w-0 flex-col gap-3 rounded-lg border bg-card p-4 shadow-node" data-status={monitor.status}>
      <div className="flex min-w-0 flex-col gap-1">
        <MonitorName monitor={monitor} className="sl-monitor-name truncate font-medium" />
        <span className="sl-monitor-status flex items-center gap-2 text-sm text-muted-foreground">
          <StatusDot className="sl-status-dot" status={monitor.status} />
          {t(`monitor.${monitor.status}`)}
        </span>
        <IncidentMark monitor={monitor} />
      </div>
      {showUptime && (
        <p className="sl-uptime font-mono text-sm tabular-nums">{percent === null ? t("historyNone", { days }) : t("uptime", { percent })}</p>
      )}
      {measured && (
        <div className="mt-auto flex flex-col gap-1">
          <Sparkline days={monitor.days} />
          {monitor.latency_ms !== null && (
            <p className="sl-latency font-mono text-xs text-muted-foreground tabular-nums">
              {t("latency", { ms: format.number(Math.round(monitor.latency_ms)) })}
            </p>
          )}
        </div>
      )}
    </li>
  );
}

const WIDTH = 100;
const HEIGHT = 32;
const PAD = 2;

// The line of a sparkline in a WIDTH by HEIGHT box: each day's average
// response time, oldest on the left, scaled between the fastest and the
// slowest day. A day without one breaks the line, so paused time shows as
// a gap; a day on its own is a dot (a line of no length, drawn with round
// caps).
function sparklinePath(latencies: readonly (number | null)[]): string {
  const known = latencies.filter((l): l is number => l !== null);
  if (known.length === 0) return "";
  const min = Math.min(...known);
  const span = Math.max(...known) - min;
  let path = "";
  let drawing = false;
  latencies.forEach((l, i) => {
    if (l === null) {
      drawing = false;
      return;
    }
    // Two decimals are finer than any screen shows, and keep the path short.
    const x = latencies.length > 1 ? Number(((i * WIDTH) / (latencies.length - 1)).toFixed(2)) : WIDTH / 2;
    // The slowest day at the top; all days alike make a flat line in the middle.
    const y = span === 0 ? HEIGHT / 2 : Number((HEIGHT - PAD - ((l - min) / span) * (HEIGHT - 2 * PAD)).toFixed(2));
    path += drawing ? `L${x} ${y}` : `M${x} ${y}L${x} ${y}`;
    drawing = true;
  });
  return path;
}

// The daily response times as a line in the accent colour. Decorative: the
// average next to it says it in words.
function Sparkline({ days }: { days: PublicDay[] }) {
  return (
    <svg
      viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
      preserveAspectRatio="none"
      aria-hidden
      className="sl-sparkline h-8 w-full overflow-visible text-primary"
    >
      <path
        d={sparklinePath(days.map((d) => d.latency_ms))}
        fill="none"
        stroke="currentColor"
        strokeWidth={1.5}
        strokeLinecap="round"
        strokeLinejoin="round"
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  );
}
