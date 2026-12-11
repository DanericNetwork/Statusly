"use client";

import { ArrowRightIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useEffect, useMemo, useState } from "react";

import { useServerFormat } from "@/components/servers/format";
import { MetricChart } from "@/components/servers/metric-chart";
import { Snapshot } from "@/components/servers/snapshot";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  serverChartPoints,
  serverMetrics,
  STATS_RANGES,
  type ServerMetrics,
  type ServerSnapshot,
  type StatsRange,
} from "@/lib/monitors";

// What a server monitor's agent reports: the newest sample and charts of
// the chosen range. The range shown is read again each time `reload`
// changes, such as when a new check arrives. `agentId` is the agent it runs
// on, whose server page has more; null on this server.
export function ServerMetricsSection({
  monitorId,
  intervalSeconds,
  agentId,
  reload,
}: {
  monitorId: number;
  intervalSeconds: number;
  agentId: number | null;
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
        <div className="flex items-center justify-between gap-4">
          <h2 id="server" className="label-caps text-muted-foreground">
            {t("title")}
          </h2>
          {agentId !== null && (
            <Link
              href={`/servers/${agentId}`}
              className="flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
            >
              {t("openServer")}
              <ArrowRightIcon className="size-4" />
            </Link>
          )}
        </div>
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
      <MetricChart title={t("cpu")} range={metrics} points={points} lines={cpuLines} value={f.percent} percent />
      <MetricChart
        title={t("memory")}
        range={metrics}
        points={points}
        lines={[{ key: "memory", label: t("memory"), color: "var(--chart-3)" }]}
        value={f.percent}
        percent
      />
      <MetricChart
        title={t("fullestDisk")}
        range={metrics}
        points={points}
        lines={[{ key: "disk", label: t("fullestDisk"), color: "var(--chart-4)" }]}
        value={f.percent}
        percent
      />
      <MetricChart
        title={t("network")}
        range={metrics}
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
