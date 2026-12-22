"use client";

import { cn } from "cn";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";

import { StatusDot } from "@/components/monitors/status-dot";
import { bucketShade, bucketState } from "@/components/monitors/uptime-bar";
import type { PublicDay, PublicMonitor } from "@/lib/public-status";

import type { StyleProps } from ".";
import { IMPACT_TONES } from "../impact";
import { Groups, IncidentMark, MaintenanceMark, useUptimeFormat, MonitorName } from "./shared";

// The default style: the groups one under the other, each monitor a row
// with its status, uptime and a bar per day of history.
export function BarsStyle({ page }: StyleProps) {
  return (
    <Groups page={page}>
      {(group) => (
        <ul className="sl-monitors divide-y rounded-lg border bg-card shadow-node">
          {group.monitors.map((monitor, j) => (
            <MonitorRow
              key={j}
              monitor={monitor}
              showUptime={page.show_uptime}
              showLatency={page.show_response_times}
              days={page.history_days}
            />
          ))}
        </ul>
      )}
    </Groups>
  );
}

function MonitorRow({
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

  return (
    <li className="sl-monitor flex flex-col gap-3 p-4" data-status={monitor.status}>
      <div className="flex items-center gap-3">
        <StatusDot className="sl-status-dot" status={monitor.status} label={t(`monitor.${monitor.status}`)} />
        <MonitorName monitor={monitor} className="sl-monitor-name min-w-0 truncate font-medium" />
        <IncidentMark monitor={monitor} />
        <MaintenanceMark monitor={monitor} />
        <span className="flex-1" />
        <span className="sl-metrics flex shrink-0 items-center gap-3 font-mono text-xs text-muted-foreground tabular-nums">
          {showLatency && monitor.latency_ms !== null && (
            <span className="sl-latency">{t("latency", { ms: format.number(Math.round(monitor.latency_ms)) })}</span>
          )}
          {showUptime && percent !== null && <span className="sl-uptime">{t("uptime", { percent })}</span>}
        </span>
      </div>
      <DayBar
        days={monitor.days}
        label={percent === null ? t("historyNone", { days }) : t("historyLabel", { days, percent })}
      />
      <div className="sl-bar-legend flex justify-between font-mono text-[0.6875rem] text-muted-foreground">
        <span>{t("daysAgo", { days })}</span>
        <span>{t("today")}</span>
      </div>
    </li>
  );
}

// One bar per day, oldest on the left. Pointing at a day (or tapping it)
// shows its date, how long the monitor was down, its checks and the
// incidents that affected the monitor that day above it; screen readers
// get the summary in label. The tooltip slides from the bar's left edge
// to its right as the day does, so it never sticks out of the page.
function DayBar({ days, label }: { days: PublicDay[]; label: string }) {
  const t = useTranslations("PublicStatus");
  const format = useFormatter();
  const downTime = useDownTime();
  const [active, setActive] = useState<number | null>(null);
  const ref = useRef<HTMLDivElement>(null);

  // A tapped day stays shown until the next tap elsewhere.
  useEffect(() => {
    if (active === null) return;
    const close = (e: PointerEvent) => {
      if (!ref.current?.contains(e.target as Node)) setActive(null);
    };
    document.addEventListener("pointerdown", close);
    return () => document.removeEventListener("pointerdown", close);
  }, [active]);

  function pick(e: React.PointerEvent<HTMLDivElement>) {
    const box = e.currentTarget.getBoundingClientRect();
    if (box.width === 0) return;
    setActive(Math.min(days.length - 1, Math.max(0, Math.floor(((e.clientX - box.left) / box.width) * days.length))));
  }

  const day = active === null ? undefined : days[active];
  const date = day && format.dateTime(new Date(day.at), { dateStyle: "medium", timeZone: "UTC" });

  return (
    <div ref={ref} className="sl-bar relative">
      <div
        role="img"
        aria-label={label}
        className="sl-bar-days flex h-8 items-stretch gap-px"
        onPointerMove={pick}
        onPointerDown={pick}
        onPointerLeave={(e) => e.pointerType === "mouse" && setActive(null)}
      >
        {days.map((d, i) => (
          <span
            key={d.at}
            className={cn("sl-bar-day min-w-0 flex-1", bucketShade(d), i === active && "opacity-70")}
            data-status={bucketState(d)}
          />
        ))}
      </div>
      {day && active !== null && (
        <div
          aria-hidden
          className="sl-bar-tooltip pointer-events-none absolute bottom-full z-10 mb-2 w-max max-w-64 rounded-lg border bg-popover px-2 py-1 text-xs text-popover-foreground shadow-node"
          style={{
            left: `${((active + 0.5) / days.length) * 100}%`,
            transform: `translateX(-${days.length > 1 ? (active / (days.length - 1)) * 100 : 50}%)`,
          }}
        >
          <p className="font-medium">{date}</p>
          {!!day.down_seconds && <p>{t("dayDown", { duration: downTime(day.down_seconds) })}</p>}
          {day.down_seconds === 0 && day.checks > 0 && <p className="text-muted-foreground">{t("dayNoDowntime")}</p>}
          <p className="text-muted-foreground">
            {day.checks === 0 ? t("dayNoChecks") : t("dayChecks", { up: day.up, checks: day.checks })}
          </p>
          {day.incidents.length > 0 && (
            <ul className="mt-1 flex flex-col gap-0.5 border-t pt-1">
              {day.incidents.map((incident, i) => (
                <li key={i} className="flex items-baseline gap-1.5">
                  <span className={cn("size-2 shrink-0 translate-y-px rounded-full", IMPACT_TONES[incident.impact].dot)} />
                  {incident.title}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}

// A day's down time in whole minutes, rounded up so a short outage never
// reads as none: "1h 23m", "30m", "2h".
function useDownTime(): (seconds: number) => string {
  const format = useFormatter();
  return (seconds) => {
    const minutes = Math.ceil(seconds / 60);
    const hours = Math.floor(minutes / 60);
    const parts: string[] = [];
    if (hours > 0) parts.push(format.number(hours, { style: "unit", unit: "hour", unitDisplay: "narrow" }));
    if (minutes % 60 > 0 || hours === 0) parts.push(format.number(minutes % 60, { style: "unit", unit: "minute", unitDisplay: "narrow" }));
    return parts.join(" ");
  };
}
