"use client";

import { useFormatter, useTranslations, type DateTimeFormatOptions } from "next-intl";
import { useMemo } from "react";
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";

import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { useLocationName } from "@/hooks/use-agent-summaries";
import type { AgentSummary } from "@/lib/agents";
import { locationChart, type Stats } from "@/lib/monitors";

// The chart palette, a colour per location in turn.
const COLORS = ["var(--chart-1)", "var(--chart-2)", "var(--chart-3)", "var(--chart-4)", "var(--chart-5)"];

// How the time axis and the tooltip show a moment, by resolution. Daily
// buckets are UTC days, so they are shown in UTC.
const TICK: Record<Stats["resolution"], DateTimeFormatOptions> = {
  raw: { hour: "2-digit", minute: "2-digit" },
  hour: { weekday: "short", hour: "numeric" },
  day: { day: "numeric", month: "short", timeZone: "UTC" },
};
const TOOLTIP: Record<Stats["resolution"], DateTimeFormatOptions> = {
  raw: { dateStyle: "medium", timeStyle: "medium" },
  hour: { dateStyle: "medium", timeStyle: "short" },
  day: { dateStyle: "medium", timeZone: "UTC" },
};

// The average response time over one range of the stats, a line per
// location, one point per check (24h) or per bucket, broken where no check
// ran. With several locations, a legend names them. `agents` names the
// agents; null while they aren't known.
export function ResponseChart({
  stats,
  intervalSeconds,
  agents,
}: {
  stats: Stats;
  intervalSeconds: number;
  agents: readonly AgentSummary[] | null;
}) {
  const t = useTranslations("Monitor");
  const format = useFormatter();
  const locationName = useLocationName(agents);
  const { points, lines } = useMemo(() => locationChart(stats, intervalSeconds), [stats, intervalSeconds]);
  const config = Object.fromEntries(
    lines.map((line, i) => [`l${i}`, { label: locationName(line.location), color: COLORS[i % COLORS.length] }]),
  ) satisfies ChartConfig;
  const ms = (value: number) => format.number(Math.round(value), { style: "unit", unit: "millisecond", unitDisplay: "short" });
  // A check that arrived live may be newer than the stats' end.
  const end = Math.max(Date.parse(stats.to), points.at(-1)?.at ?? 0);

  if (points.length === 0) {
    return (
      <div className="flex h-64 items-center justify-center border border-dashed border-input text-sm text-muted-foreground">
        {t("chartEmpty")}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <ChartContainer config={config} className="aspect-auto h-64 w-full">
        <LineChart data={points} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
          <CartesianGrid vertical={false} />
          <XAxis
            dataKey="at"
            type="number"
            scale="time"
            domain={[Date.parse(stats.from), end]}
            tickLine={false}
            axisLine={false}
            minTickGap={32}
            tickFormatter={(at: number) => format.dateTime(new Date(at), TICK[stats.resolution])}
          />
          <YAxis width={64} allowDecimals={false} tickLine={false} axisLine={false} tickFormatter={(v: number) => ms(v)} />
          <ChartTooltip
            content={
              <ChartTooltipContent
                hideIndicator
                labelFormatter={(_, payload) => {
                  const at = payload?.[0]?.payload?.at;
                  return typeof at === "number" ? format.dateTime(new Date(at), TOOLTIP[stats.resolution]) : null;
                }}
                formatter={(value, name) => (
                  <div className="flex w-full justify-between gap-4">
                    <span className="text-muted-foreground">{lines.length > 1 ? name : t("responseTime")}</span>
                    <span className="font-mono tabular-nums">{ms(Number(value))}</span>
                  </div>
                )}
              />
            }
          />
          {/* A line per stretch; a stretch joins over the other locations' points, never over a gap. */}
          {lines.flatMap((line, i) =>
            line.keys.map((key) => (
              <Line
                key={key}
                dataKey={key}
                name={locationName(line.location)}
                type="linear"
                stroke={`var(--color-l${i})`}
                strokeWidth={1.5}
                dot={false}
                connectNulls
                isAnimationActive={false}
              />
            )),
          )}
        </LineChart>
      </ChartContainer>
      {lines.length > 1 && (
        <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground" aria-label={t("locations")}>
          {lines.map((line, i) => (
            <li key={line.location} className="flex items-center gap-1.5">
              <span className="size-2.5 shrink-0 rounded-[2px]" style={{ backgroundColor: COLORS[i % COLORS.length] }} aria-hidden />
              {locationName(line.location)}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
