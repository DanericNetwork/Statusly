"use client";

import { TriangleAlertIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { CartesianGrid, Line, LineChart, ReferenceArea, ReferenceLine, XAxis, YAxis } from "recharts";

import { Badge } from "@/components/ui/badge";
import { ChartContainer, ChartLegend, ChartLegendContent, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";

import { TICK, TOOLTIP, type Resolution } from "./format";

export type ChartLine<K extends string> = { key: K; label: string; color: string };

// One chart of a range: a line per key, broken where no sample was taken.
// With a threshold, a dashed line marks it; when the watched line (the first
// one unless `thresholdKey` says otherwise) goes above it, the band above
// it is tinted, each point above it gets a dot and the title a badge.
export function MetricChart<K extends string>({
  title,
  range,
  points,
  lines,
  value,
  percent = false,
  threshold = null,
  thresholdKey,
}: {
  title: string;
  range: { from: string; to: string; resolution: Resolution };
  points: readonly ({ at: number } & Record<NoInfer<K>, number | null>)[];
  lines: readonly ChartLine<K>[];
  value: (v: number) => string;
  percent?: boolean;
  threshold?: number | null;
  thresholdKey?: NoInfer<K>;
}) {
  const t = useTranslations("ServerMetrics");
  const format = useFormatter();
  const config = Object.fromEntries(lines.map((l) => [l.key, { label: l.label, color: l.color }])) satisfies ChartConfig;
  // A sample that arrived live may be newer than the range's end.
  const end = Math.max(Date.parse(range.to), points.at(-1)?.at ?? 0);
  const hasData = points.some((p) => lines.some((l) => p[l.key] !== null));
  const watched = thresholdKey ?? lines[0]?.key;
  // Strictly above, as the check counts a breach.
  const above = (v: unknown): boolean => threshold !== null && typeof v === "number" && v > threshold;
  const breached = watched !== undefined && points.some((p) => above(p[watched]));

  return (
    <figure className="flex flex-col gap-2">
      <figcaption className="flex min-h-5 items-center gap-2 text-sm font-medium">
        {title}
        {hasData && breached && (
          <Badge variant="destructive">
            <TriangleAlertIcon aria-hidden />
            {t("aboveThreshold")}
          </Badge>
        )}
      </figcaption>
      {hasData ? (
        <ChartContainer config={config} className="aspect-auto h-48 w-full">
          <LineChart data={points as ({ at: number } & Record<K, number | null>)[]} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} />
            <XAxis
              dataKey="at"
              type="number"
              scale="time"
              domain={[Date.parse(range.from), end]}
              tickLine={false}
              axisLine={false}
              minTickGap={32}
              tickFormatter={(at: number) => format.dateTime(new Date(at), TICK[range.resolution])}
            />
            <YAxis
              width={72}
              domain={percent ? [0, 100] : [0, "auto"]}
              tickLine={false}
              axisLine={false}
              tickFormatter={(v: number) => value(v)}
            />
            <ChartTooltip
              content={
                <ChartTooltipContent
                  labelFormatter={(_, payload) => {
                    const at = payload?.[0]?.payload?.at;
                    return typeof at === "number" ? format.dateTime(new Date(at), TOOLTIP[range.resolution]) : null;
                  }}
                  formatter={(v, name) => (
                    <div className="flex w-full justify-between gap-4">
                      <span className="text-muted-foreground">{config[String(name)]?.label}</span>
                      <span className="font-mono tabular-nums">{value(Number(v))}</span>
                    </div>
                  )}
                />
              }
            />
            {/* Recharts sorts the legend by name by default ("load15" before "load5"). */}
            {lines.length > 1 && <ChartLegend content={<ChartLegendContent />} itemSorter={null} />}
            {threshold !== null && breached && <ReferenceArea y1={threshold} fill="var(--destructive)" fillOpacity={0.08} />}
            {threshold !== null && (
              // Extends a load chart's axis to the threshold when the load
              // stays below it.
              <ReferenceLine
                y={threshold}
                stroke="var(--destructive)"
                strokeDasharray="4 4"
                ifOverflow="extendDomain"
                label={{
                  value: t("thresholdLine", { value: value(threshold) }),
                  position: "insideTopRight",
                  fill: "var(--destructive)",
                  fontSize: 10,
                }}
              />
            )}
            {lines.map((l) => (
              <Line
                key={l.key}
                dataKey={l.key}
                type="linear"
                stroke={`var(--color-${l.key})`}
                strokeWidth={1.5}
                dot={
                  breached && l.key === watched
                    ? ({ cx, cy, value: v, index }: { cx?: number; cy?: number; value?: unknown; index: number }) =>
                        above(v) && cx !== undefined && cy !== undefined ? (
                          <circle key={`above-${index}`} cx={cx} cy={cy} r={3} fill="var(--destructive)" data-above-threshold />
                        ) : null
                    : false
                }
                connectNulls={false}
                isAnimationActive={false}
              />
            ))}
          </LineChart>
        </ChartContainer>
      ) : (
        <div className="flex h-48 items-center justify-center border border-dashed border-input text-sm text-muted-foreground">
          {t("chartEmpty")}
        </div>
      )}
    </figure>
  );
}
