"use client";

import { useFormatter, useTranslations, type DateTimeFormatOptions } from "next-intl";
import { useMemo } from "react";
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";

import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { chartPoints, type Stats } from "@/lib/monitors";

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

// The average response time over one range of the stats, one point per
// check (24h) or per bucket, broken where no check ran.
export function ResponseChart({ stats, intervalSeconds }: { stats: Stats; intervalSeconds: number }) {
  const t = useTranslations("Monitor");
  const format = useFormatter();
  const points = useMemo(() => chartPoints(stats, intervalSeconds), [stats, intervalSeconds]);
  const config = { latency: { label: t("responseTime"), color: "var(--chart-1)" } } satisfies ChartConfig;
  const ms = (value: number) => format.number(Math.round(value), { style: "unit", unit: "millisecond", unitDisplay: "short" });
  // A check that arrived live may be newer than the stats' end.
  const end = Math.max(Date.parse(stats.to), points.at(-1)?.at ?? 0);

  if (!points.some((p) => p.latency !== null)) {
    return (
      <div className="flex h-64 items-center justify-center border border-dashed border-input text-sm text-muted-foreground">
        {t("chartEmpty")}
      </div>
    );
  }

  return (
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
              formatter={(value) => (
                <div className="flex w-full justify-between gap-4">
                  <span className="text-muted-foreground">{t("responseTime")}</span>
                  <span className="font-mono tabular-nums">{ms(Number(value))}</span>
                </div>
              )}
            />
          }
        />
        <Line
          dataKey="latency"
          type="linear"
          stroke="var(--color-latency)"
          strokeWidth={1.5}
          dot={false}
          connectNulls={false}
          isAnimationActive={false}
        />
      </LineChart>
    </ChartContainer>
  );
}
