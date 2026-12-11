"use client";

import { useFormatter, useTranslations, type DateTimeFormatOptions } from "next-intl";
import { useEffect, useMemo, useState } from "react";
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";

import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ChartContainer, ChartLegend, ChartLegendContent, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  scaleBytes,
  serverChartPoints,
  serverMetrics,
  STATS_RANGES,
  usedPercent,
  type ServerChartPoint,
  type ServerMetrics,
  type ServerSnapshot,
  type StatsRange,
} from "@/lib/monitors";

import { useDuration } from "./outages";

// How the time axis and the tooltip show a moment, by resolution, as in the
// response-time chart. Daily buckets are UTC days, so they are shown in UTC.
const TICK: Record<ServerMetrics["resolution"], DateTimeFormatOptions> = {
  raw: { hour: "2-digit", minute: "2-digit" },
  hour: { weekday: "short", hour: "numeric" },
  day: { day: "numeric", month: "short", timeZone: "UTC" },
};
const TOOLTIP: Record<ServerMetrics["resolution"], DateTimeFormatOptions> = {
  raw: { dateStyle: "medium", timeStyle: "medium" },
  hour: { dateStyle: "medium", timeStyle: "short" },
  day: { dateStyle: "medium", timeZone: "UTC" },
};

// Percentages, byte counts and byte rates in the reader's locale, such as
// "12.5%", "1.2 GB" and "3.4 MB/s".
function useServerFormat() {
  const format = useFormatter();
  return {
    percent: (value: number) => format.number(value / 100, { style: "percent", maximumFractionDigits: 1 }),
    bytes: (value: number) => {
      const { value: scaled, unit } = scaleBytes(value);
      return format.number(scaled, { style: "unit", unit, unitDisplay: "short", maximumFractionDigits: 1 });
    },
    rate: (value: number) => {
      const { value: scaled, unit } = scaleBytes(value);
      return format.number(scaled, { style: "unit", unit: `${unit}-per-second`, unitDisplay: "short", maximumFractionDigits: 1 });
    },
    load: (value: number) => format.number(value, { minimumFractionDigits: 2, maximumFractionDigits: 2 }),
  };
}

// What a server monitor's agent reports: the newest sample and charts of
// the chosen range. The range shown is read again each time `reload`
// changes, such as when a new check arrives.
export function ServerMetricsSection({
  monitorId,
  intervalSeconds,
  reload,
}: {
  monitorId: number;
  intervalSeconds: number;
  reload: number;
}) {
  const t = useTranslations("ServerMetrics");
  const tm = useTranslations("Monitor");
  const [range, setRange] = useState<StatsRange>("24h");
  const [metrics, setMetrics] = useState<Partial<Record<StatsRange, ServerMetrics>>>({});
  // The newest sample of the latest answer; undefined until one arrives.
  const [latest, setLatest] = useState<ServerSnapshot | null | undefined>(undefined);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let current = true;
    serverMetrics(monitorId, range).then(
      (m) => {
        if (!current) return;
        setMetrics((all) => ({ ...all, [range]: m }));
        setLatest(m.latest);
        setFailed(false);
      },
      () => current && setFailed(true),
    );
    return () => {
      current = false;
    };
  }, [monitorId, range, reload]);

  const shown = metrics[range];

  return (
    <>
      <section aria-labelledby="server" className="flex flex-col gap-3">
        <h2 id="server" className="label-caps text-muted-foreground">
          {t("title")}
        </h2>
        {latest === undefined ? (
          failed ? (
            <p className="text-sm text-muted-foreground">{t("loadFailed")}</p>
          ) : (
            <Skeleton className="h-40 w-full" />
          )
        ) : latest === null ? (
          <p className="border border-dashed border-input bg-card/50 px-6 py-8 text-center text-sm text-muted-foreground">
            {t("empty")}
          </p>
        ) : (
          <Snapshot latest={latest} />
        )}
      </section>

      <Card>
        <CardHeader>
          <CardTitle>{t("history")}</CardTitle>
          <CardAction>
            <Tabs value={range} onValueChange={(v) => setRange(v as StatsRange)}>
              <TabsList aria-label={tm("chartRange")}>
                {STATS_RANGES.map((r) => (
                  <TabsTrigger key={r} value={r}>
                    {tm(`ranges.${r}`)}
                  </TabsTrigger>
                ))}
              </TabsList>
            </Tabs>
          </CardAction>
        </CardHeader>
        <CardContent>
          {shown ? <Charts metrics={shown} intervalSeconds={intervalSeconds} /> : <Skeleton className="h-96 w-full" />}
        </CardContent>
      </Card>
    </>
  );
}

function Snapshot({ latest }: { latest: ServerSnapshot }) {
  const t = useTranslations("ServerMetrics");
  const format = useFormatter();
  const f = useServerFormat();
  const duration = useDuration();
  const memory = usedPercent(latest.memory_used_bytes, latest.memory_total_bytes);
  const swap = usedPercent(latest.swap_used_bytes, latest.swap_total_bytes);
  const checkedAt = new Date(latest.checked_at);

  const cells = [
    { label: t("cpu"), value: f.percent(latest.cpu_percent), detail: null },
    {
      label: t("memory"),
      value: memory === null ? "—" : f.percent(memory),
      detail: t("usedOf", { used: f.bytes(latest.memory_used_bytes), total: f.bytes(latest.memory_total_bytes) }),
    },
    {
      label: t("swap"),
      value: swap === null ? "—" : f.percent(swap),
      detail:
        swap === null ? t("noSwap") : t("usedOf", { used: f.bytes(latest.swap_used_bytes), total: f.bytes(latest.swap_total_bytes) }),
    },
    {
      label: t("load"),
      value: [latest.load1, latest.load5, latest.load15].map(f.load).join(" · "),
      detail: t("loadMinutes"),
    },
    { label: t("uptime"), value: duration(latest.uptime_seconds * 1000), detail: null },
  ];

  return (
    <div className="flex flex-col gap-3">
      <div className="grid grid-cols-2 gap-px border bg-border shadow-node md:grid-cols-5">
        {cells.map((c) => (
          <div key={c.label} className="flex flex-col gap-1 bg-card px-4 py-3">
            <span className="label-caps text-muted-foreground">{c.label}</span>
            <span className="font-mono text-lg tabular-nums">{c.value}</span>
            {c.detail && <span className="text-xs text-muted-foreground">{c.detail}</span>}
          </div>
        ))}
      </div>
      <p className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
        {latest.os && <span>{latest.os}</span>}
        {latest.kernel && <span className="font-mono">{t("kernel", { kernel: latest.kernel })}</span>}
        <span title={format.dateTime(checkedAt, { dateStyle: "full", timeStyle: "medium" })}>
          {t("measuredAt", { at: format.dateTime(checkedAt, { dateStyle: "medium", timeStyle: "medium" }) })}
        </span>
      </p>

      <div className="grid gap-3 lg:grid-cols-2">
        <div className="border bg-card shadow-node">
          <Table aria-label={t("disks")}>
            <TableHeader>
              <TableRow>
                <TableHead>{t("mount")}</TableHead>
                <TableHead>{t("fsType")}</TableHead>
                <TableHead className="text-right">{t("used")}</TableHead>
                <TableHead className="w-40">{t("usage")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {latest.disks.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={4} className="text-center text-muted-foreground">
                    {t("noDisks")}
                  </TableCell>
                </TableRow>
              ) : (
                latest.disks.map((d) => (
                  <TableRow key={d.mount}>
                    <TableCell className="max-w-48 truncate font-mono text-xs" title={d.mount}>
                      {d.mount}
                    </TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">{d.fs_type}</TableCell>
                    <TableCell className="text-right font-mono text-xs whitespace-nowrap tabular-nums">
                      {t("usedOf", { used: f.bytes(d.used_bytes), total: f.bytes(d.total_bytes) })}
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-2">
                        <Progress value={d.used_percent} aria-label={t("usageOf", { mount: d.mount })} className="flex-1" />
                        <span className="w-12 text-right font-mono text-xs tabular-nums">{f.percent(d.used_percent)}</span>
                      </div>
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>

        <div className="border bg-card shadow-node">
          <Table aria-label={t("network")}>
            <TableHeader>
              <TableRow>
                <TableHead>{t("interface")}</TableHead>
                <TableHead className="text-right">{t("received")}</TableHead>
                <TableHead className="text-right">{t("sent")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {latest.interfaces.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={3} className="text-center text-muted-foreground">
                    {t("noInterfaces")}
                  </TableCell>
                </TableRow>
              ) : (
                latest.interfaces.map((i) => (
                  <TableRow key={i.name}>
                    <TableCell className="font-mono text-xs">{i.name}</TableCell>
                    <TableCell className="text-right font-mono text-xs whitespace-nowrap tabular-nums">
                      {f.rate(i.rx_bytes_per_second)}
                    </TableCell>
                    <TableCell className="text-right font-mono text-xs whitespace-nowrap tabular-nums">
                      {f.rate(i.tx_bytes_per_second)}
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>
      </div>
    </div>
  );
}

type ChartKey = Exclude<keyof ServerChartPoint, "at">;

// One chart of the range: a line per key, broken where no sample was taken.
function MetricChart({
  title,
  metrics,
  points,
  lines,
  value,
  percent = false,
}: {
  title: string;
  metrics: ServerMetrics;
  points: ServerChartPoint[];
  lines: readonly { key: ChartKey; label: string; color: string }[];
  value: (v: number) => string;
  percent?: boolean;
}) {
  const t = useTranslations("ServerMetrics");
  const format = useFormatter();
  const config = Object.fromEntries(lines.map((l) => [l.key, { label: l.label, color: l.color }])) satisfies ChartConfig;
  const end = Math.max(Date.parse(metrics.to), points.at(-1)?.at ?? 0);
  const hasData = points.some((p) => lines.some((l) => p[l.key] !== null));

  return (
    <figure className="flex flex-col gap-2">
      <figcaption className="text-sm font-medium">{title}</figcaption>
      {hasData ? (
        <ChartContainer config={config} className="aspect-auto h-48 w-full">
          <LineChart data={points} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} />
            <XAxis
              dataKey="at"
              type="number"
              scale="time"
              domain={[Date.parse(metrics.from), end]}
              tickLine={false}
              axisLine={false}
              minTickGap={32}
              tickFormatter={(at: number) => format.dateTime(new Date(at), TICK[metrics.resolution])}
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
                    return typeof at === "number" ? format.dateTime(new Date(at), TOOLTIP[metrics.resolution]) : null;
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
            {lines.length > 1 && <ChartLegend content={<ChartLegendContent />} />}
            {lines.map((l) => (
              <Line
                key={l.key}
                dataKey={l.key}
                type="linear"
                stroke={`var(--color-${l.key})`}
                strokeWidth={1.5}
                dot={false}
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

function Charts({ metrics, intervalSeconds }: { metrics: ServerMetrics; intervalSeconds: number }) {
  const t = useTranslations("ServerMetrics");
  const f = useServerFormat();
  const points = useMemo(() => serverChartPoints(metrics, intervalSeconds), [metrics, intervalSeconds]);
  // A raw sample's busiest is itself, so only buckets get a second line.
  const cpuLines =
    metrics.resolution === "raw"
      ? [{ key: "cpu" as const, label: t("cpuAverage"), color: "var(--chart-1)" }]
      : [
          { key: "cpu" as const, label: t("cpuAverage"), color: "var(--chart-1)" },
          { key: "cpuMax" as const, label: t("cpuMax"), color: "var(--chart-2)" },
        ];

  return (
    <div className="grid gap-6 md:grid-cols-2">
      <MetricChart title={t("cpu")} metrics={metrics} points={points} lines={cpuLines} value={f.percent} percent />
      <MetricChart
        title={t("memory")}
        metrics={metrics}
        points={points}
        lines={[{ key: "memory", label: t("memory"), color: "var(--chart-3)" }]}
        value={f.percent}
        percent
      />
      <MetricChart
        title={t("fullestDisk")}
        metrics={metrics}
        points={points}
        lines={[{ key: "disk", label: t("fullestDisk"), color: "var(--chart-4)" }]}
        value={f.percent}
        percent
      />
      <MetricChart
        title={t("network")}
        metrics={metrics}
        points={points}
        lines={[
          { key: "rx", label: t("received"), color: "var(--chart-1)" },
          { key: "tx", label: t("sent"), color: "var(--chart-5)" },
        ]}
        value={f.rate}
      />
    </div>
  );
}
