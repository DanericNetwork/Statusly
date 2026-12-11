"use client";

import { cn } from "cn";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";

import { StatusDot } from "@/components/monitors/status-dot";
import { bucketShade } from "@/components/monitors/uptime-bar";
import type { PublicDay, PublicMonitor } from "@/lib/public-status";

import type { StyleProps } from ".";

// The default style: the groups one under the other, each monitor a row
// with its status, uptime and a bar per day of history.
export function BarsStyle({ page }: StyleProps) {
  return (
    <div className="flex flex-col gap-8">
      {page.groups
        .filter((group) => group.monitors.length > 0)
        .map((group, i) => (
          <section key={i} className="flex flex-col gap-2">
            {group.name && <h2 className="label-caps">{group.name}</h2>}
            <ul className="divide-y border bg-card shadow-node">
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
          </section>
        ))}
    </div>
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
  const percent = monitor.uptime === null ? null : format.number(monitor.uptime / 100, { style: "percent", maximumFractionDigits: 2 });

  return (
    <li className="flex flex-col gap-3 p-4">
      <div className="flex items-center gap-3">
        <StatusDot status={monitor.status} label={t(`monitor.${monitor.status}`)} />
        <span className="min-w-0 flex-1 truncate font-medium">{monitor.name}</span>
        <span className="flex shrink-0 items-center gap-3 font-mono text-xs text-muted-foreground tabular-nums">
          {showLatency && monitor.latency_ms !== null && (
            <span>{t("latency", { ms: format.number(Math.round(monitor.latency_ms)) })}</span>
          )}
          {showUptime && percent !== null && <span>{t("uptime", { percent })}</span>}
        </span>
      </div>
      <DayBar
        days={monitor.days}
        label={percent === null ? t("historyNone", { days }) : t("historyLabel", { days, percent })}
      />
      <div className="flex justify-between font-mono text-[0.6875rem] text-muted-foreground">
        <span>{t("daysAgo", { days })}</span>
        <span>{t("today")}</span>
      </div>
    </li>
  );
}

// One bar per day, oldest on the left. Pointing at a day (or tapping it)
// shows its date and checks above it; screen readers get the summary in
// label. The tooltip slides from the bar's left edge to its right as the
// day does, so it never sticks out of the page.
function DayBar({ days, label }: { days: PublicDay[]; label: string }) {
  const t = useTranslations("PublicStatus");
  const format = useFormatter();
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
    <div ref={ref} className="relative">
      <div
        role="img"
        aria-label={label}
        className="flex h-8 items-stretch gap-px"
        onPointerMove={pick}
        onPointerDown={pick}
        onPointerLeave={(e) => e.pointerType === "mouse" && setActive(null)}
      >
        {days.map((d, i) => (
          <span key={d.at} className={cn("min-w-0 flex-1", bucketShade(d), i === active && "opacity-70")} />
        ))}
      </div>
      {day && active !== null && (
        <div
          aria-hidden
          className="pointer-events-none absolute bottom-full z-10 mb-2 border bg-popover px-2 py-1 text-xs whitespace-nowrap text-popover-foreground shadow-node"
          style={{
            left: `${((active + 0.5) / days.length) * 100}%`,
            transform: `translateX(-${days.length > 1 ? (active / (days.length - 1)) * 100 : 50}%)`,
          }}
        >
          <p className="font-medium">{date}</p>
          <p className="text-muted-foreground">
            {day.checks === 0 ? t("dayNoChecks") : t("dayChecks", { up: day.up, checks: day.checks })}
          </p>
        </div>
      )}
    </div>
  );
}
