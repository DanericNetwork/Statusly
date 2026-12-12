"use client";

import { cn } from "cn";
import { ActivityIcon, ArrowLeftIcon, SearchXIcon } from "lucide-react";
import Link from "next/link";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { useCallback, useEffect, useMemo, useState } from "react";

import { StatusDot } from "@/components/monitors/status-dot";
import { useServerFormat } from "@/components/servers/format";
import { MetricChart, type ChartLine } from "@/components/servers/metric-chart";
import { Snapshot } from "@/components/servers/snapshot";
import { ReachabilityBadge } from "@/components/agents/reachability-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useDuration } from "@/hooks/use-duration";
import {
  useLiveEvents,
  type AgentStateEvent,
  type CheckResultEvent,
  type MonitorStateEvent,
} from "@/hooks/use-live-events";
import { reachability, type AgentStatus } from "@/lib/agents";
import { ApiError } from "@/lib/api";
import {
  diskChartPoints,
  diskThreshold,
  getServer,
  hostChartPoints,
  interfaceChartPoints,
  SERVER_RANGES,
  serverHistory,
  type DiskHistory,
  type InterfaceHistory,
  type Server,
  type ServerHistory,
  type ServerRange,
  type ServerThresholds,
} from "@/lib/servers";

type State = { kind: "loading" } | { kind: "missing" } | { kind: "failed" } | { kind: "ready"; server: Server };

const AGENT_DOT: Record<AgentStatus, string> = {
  pending: "bg-warning",
  online: "bg-success",
  offline: "bg-destructive",
};

// One agent's host: its state, what it runs on, its newest sample with the
// thresholds it is past, and charts of a range. Each sample of its server
// monitor reads the server and the range shown again.
// `id` is the route's, unchecked.
export function ServerDetail({ id: rawId }: { id: string }) {
  const id = /^[1-9]\d*$/.test(rawId) ? Number(rawId) : null;
  const t = useTranslations("Server");
  const tm = useTranslations("Monitors");
  const ta = useTranslations("Agents");
  const tsm = useTranslations("ServerMetrics");
  const format = useFormatter();
  const now = useNow({ updateInterval: 30_000 });
  const [state, setState] = useState<State>(id === null ? { kind: "missing" } : { kind: "loading" });
  // Bumped to read the range shown again.
  const [historyReload, setHistoryReload] = useState(0);

  const load = useCallback(() => {
    if (id === null) return;
    getServer(id).then(
      (server) => setState({ kind: "ready", server }),
      (err: unknown) =>
        setState((s) =>
          err instanceof ApiError && err.status === 404 ? { kind: "missing" } : s.kind === "ready" ? s : { kind: "failed" },
        ),
    );
  }, [id]);

  useEffect(load, [load]);

  const monitorId = state.kind === "ready" ? (state.server.monitor?.id ?? null) : null;
  const hostMonitorId = state.kind === "ready" ? (state.server.host_monitor_id ?? null) : null;

  useLiveEvents({
    // Events sent while the stream was down are lost, so read everything again.
    onOpen: () => {
      load();
      setHistoryReload((n) => n + 1);
    },
    // Every sample comes with a check.
    check_result: (e: CheckResultEvent) => {
      if (e.monitor_id !== monitorId) return;
      load();
      setHistoryReload((n) => n + 1);
    },
    monitor_state: (e: MonitorStateEvent) => {
      // The check of the agent's host is a monitor of its own.
      if (e.monitor_id === monitorId || e.monitor_id === hostMonitorId) load();
    },
    agent_state: (e: AgentStateEvent) => {
      if (e.agent_id === id) load();
    },
  });

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-6" aria-busy>
        <Skeleton className="h-16 w-full" />
        <Skeleton className="h-24 w-full" />
        <Skeleton className="h-80 w-full" />
      </div>
    );
  }

  if (state.kind === "missing") {
    return (
      <Empty className="border border-dashed border-input bg-card/50 py-16">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <SearchXIcon />
          </EmptyMedia>
          <EmptyTitle>{t("notFound")}</EmptyTitle>
          <EmptyDescription>{t("notFoundDescription")}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button variant="outline" asChild>
            <Link href="/servers">{t("back")}</Link>
          </Button>
        </EmptyContent>
      </Empty>
    );
  }

  if (state.kind === "failed") {
    return (
      <div className="flex flex-col items-start gap-4">
        <p className="text-muted-foreground">{t("loadFailed")}</p>
        <Button
          variant="outline"
          onClick={() => {
            setState({ kind: "loading" });
            load();
          }}
        >
          {t("retry")}
        </Button>
      </div>
    );
  }

  const { server } = state;
  const { monitor, latest } = server;
  const seen = server.last_seen_at ? new Date(server.last_seen_at) : null;

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-4">
        <Link
          href="/servers"
          className="flex w-fit items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeftIcon className="size-4" />
          {t("back")}
        </Link>
        <div className="flex min-w-0 flex-col gap-1.5">
          <h1 className="flex items-center gap-3 font-heading text-xl font-medium tracking-tight">
            <span className="truncate">{server.name}</span>
            <Badge variant="outline">
              <span aria-hidden className={cn("size-1.5 rounded-full", AGENT_DOT[server.status])} />
              {ta(`statuses.${server.status}`)}
            </Badge>
            {server.host_monitor_id != null && (
              <ReachabilityBadge reachability={reachability(server.host_status, server.host_probe)} />
            )}
          </h1>
          <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
            {monitor && (
              <span className="flex items-center gap-2">
                <StatusDot status={monitor.status} pulse />
                <span className="font-medium">{tm(`status.${monitor.status}`)}</span>
                <Link href={`/monitors/${monitor.id}`} className="text-muted-foreground hover:text-foreground hover:underline">
                  {monitor.name}
                </Link>
              </span>
            )}
            <span
              className="text-muted-foreground"
              title={seen ? format.dateTime(seen, { dateStyle: "full", timeStyle: "medium" }) : undefined}
            >
              {seen
                ? t("lastSeen", {
                    // `now` ticks every 30 s, so a sample that just arrived can be newer.
                    ago: format.relativeTime(seen, Math.max(now.getTime(), seen.getTime())),
                  })
                : t("neverSeen")}
            </span>
          </p>
        </div>
      </div>

      <HostInfo server={server} />

      {monitor === null ? (
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ActivityIcon />
            </EmptyMedia>
            <EmptyTitle>{t("noMonitor")}</EmptyTitle>
            <EmptyDescription>{t("noMonitorDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button variant="outline" asChild>
              <Link href="/monitors">{t("toMonitors")}</Link>
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          <section aria-labelledby="latest" className="flex flex-col gap-3">
            <h2 id="latest" className="label-caps text-muted-foreground">
              {tsm("title")}
            </h2>
            {latest === null ? (
              <p className="border border-dashed border-input bg-card/50 px-6 py-8 text-center text-sm text-muted-foreground">
                {tsm("empty")}
              </p>
            ) : (
              <Snapshot latest={latest} breaches={server.breaches} />
            )}
          </section>

          <ServerCharts
            serverId={server.id}
            intervalSeconds={monitor.interval_seconds}
            thresholds={server.thresholds}
            reload={historyReload}
          />
        </>
      )}
    </div>
  );
}

// What the host is: its name, system, agent and how often it is measured.
function HostInfo({ server }: { server: Server }) {
  const t = useTranslations("Server");
  const tsm = useTranslations("ServerMetrics");
  const format = useFormatter();
  const duration = useDuration();
  const { latest, monitor } = server;
  const os = latest?.os || server.os;

  const rows = [
    { label: t("hostname"), value: server.hostname, mono: true },
    { label: t("os"), value: os, mono: false },
    { label: t("kernel"), value: latest?.kernel ?? "", mono: true },
    { label: t("arch"), value: server.arch, mono: true },
    { label: t("version"), value: server.version, mono: true },
    { label: tsm("uptime"), value: latest ? duration(latest.uptime_seconds * 1000) : "", mono: true },
    {
      label: t("interval"),
      value: monitor ? format.number(monitor.interval_seconds, { style: "unit", unit: "second", unitDisplay: "short" }) : "",
      mono: true,
    },
  ];

  return (
    <section aria-labelledby="host" className="flex flex-col gap-3">
      <h2 id="host" className="label-caps text-muted-foreground">
        {t("host")}
      </h2>
      <dl className="grid grid-cols-2 gap-px border bg-border shadow-node md:grid-cols-4 xl:grid-cols-7">
        {rows.map((r) => (
          <div key={r.label} className="flex min-w-0 flex-col gap-1 bg-card px-4 py-3">
            <dt className="label-caps text-muted-foreground">{r.label}</dt>
            <dd className={cn("truncate text-sm", r.mono && "font-mono")} title={r.value || undefined}>
              {r.value || <span className="text-muted-foreground">—</span>}
            </dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

// The charts of the chosen range. Each range read stays, so going back to
// one shows it at once while it is read again. The range shown is read
// again each time `reload` changes.
function ServerCharts({
  serverId,
  intervalSeconds,
  thresholds,
  reload,
}: {
  serverId: number;
  intervalSeconds: number;
  thresholds: ServerThresholds | null;
  reload: number;
}) {
  const t = useTranslations("Server");
  const tsm = useTranslations("ServerMetrics");
  const tmo = useTranslations("Monitor");
  const [range, setRange] = useState<ServerRange>("24h");
  const [history, setHistory] = useState<Partial<Record<ServerRange, ServerHistory>>>({});
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let current = true;
    serverHistory(serverId, range).then(
      (h) => {
        if (!current) return;
        setHistory((all) => ({ ...all, [range]: h }));
        setFailed(false);
      },
      () => current && setFailed(true),
    );
    return () => {
      current = false;
    };
  }, [serverId, range, reload]);

  const shown = history[range];

  return (
    <Card>
      <CardHeader>
        <CardTitle>{tsm("history")}</CardTitle>
        <CardAction>
          <Tabs value={range} onValueChange={(v) => setRange(v as ServerRange)}>
            <TabsList aria-label={tmo("chartRange")}>
              {SERVER_RANGES.map((r) => (
                <TabsTrigger key={r} value={r}>
                  {t(`ranges.${r}`)}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
        </CardAction>
      </CardHeader>
      <CardContent>
        {shown ? (
          <Charts history={shown} intervalSeconds={intervalSeconds} thresholds={thresholds} />
        ) : failed ? (
          <p className="text-sm text-muted-foreground">{t("historyFailed")}</p>
        ) : (
          <Skeleton className="h-96 w-full" />
        )}
      </CardContent>
    </Card>
  );
}

type ChartsProps = { history: ServerHistory; intervalSeconds: number; thresholds: ServerThresholds | null };

// CPU, load and memory, then a chart per mount and per interface. In an
// hourly bucket, the check's rule (a sample above the threshold) shows in
// the busiest sample and the fullest the disk got, so those lines are the
// ones held against the threshold.
function Charts({ history, intervalSeconds, thresholds }: ChartsProps) {
  const t = useTranslations("ServerMetrics");
  const f = useServerFormat();
  const points = useMemo(() => hostChartPoints(history, intervalSeconds), [history, intervalSeconds]);
  const hourly = history.resolution === "hour";
  // A raw sample's busiest is itself, so only buckets get a second line.
  const cpuLines: ChartLine<"cpu" | "cpuMax">[] = hourly
    ? [
        { key: "cpu", label: t("cpuAverage"), color: "var(--chart-1)" },
        { key: "cpuMax", label: t("cpuMax"), color: "var(--chart-2)" },
      ]
    : [{ key: "cpu", label: t("cpuAverage"), color: "var(--chart-1)" }];

  return (
    <div className="flex flex-col gap-6">
      <div className="grid gap-6 md:grid-cols-2">
        <MetricChart
          title={t("cpu")}
          range={history}
          points={points}
          lines={cpuLines}
          value={f.percent}
          percent
          threshold={thresholds?.cpu_percent ?? null}
          thresholdKey={hourly ? "cpuMax" : "cpu"}
        />
        <MetricChart
          title={t("load")}
          range={history}
          points={points}
          lines={[
            { key: "load1", label: t("load1"), color: "var(--chart-1)" },
            { key: "load5", label: t("load5"), color: "var(--chart-2)" },
            { key: "load15", label: t("load15"), color: "var(--chart-3)" },
          ]}
          value={f.load}
          threshold={thresholds?.load ?? null}
          thresholdKey="load1"
        />
        <MetricChart
          title={t("memory")}
          range={history}
          points={points}
          lines={[
            { key: "memory", label: t("memory"), color: "var(--chart-1)" },
            { key: "swap", label: t("swap"), color: "var(--chart-2)" },
          ]}
          value={f.percent}
          percent
          threshold={thresholds?.memory_percent ?? null}
          thresholdKey="memory"
        />
      </div>
      {history.disks.length > 0 && (
        <div className="grid gap-6 md:grid-cols-2">
          {history.disks.map((d) => (
            <DiskChart
              key={d.mount}
              history={history}
              disk={d}
              intervalSeconds={intervalSeconds}
              threshold={diskThreshold(thresholds, d.mount)}
            />
          ))}
        </div>
      )}
      {history.interfaces.length > 0 && (
        <div className="grid gap-6 md:grid-cols-2">
          {history.interfaces.map((i) => (
            <InterfaceChart key={i.name} history={history} iface={i} intervalSeconds={intervalSeconds} />
          ))}
        </div>
      )}
    </div>
  );
}

function DiskChart({
  history,
  disk,
  intervalSeconds,
  threshold,
}: {
  history: ServerHistory;
  disk: DiskHistory;
  intervalSeconds: number;
  threshold: number | null;
}) {
  const t = useTranslations("ServerMetrics");
  const f = useServerFormat();
  const points = useMemo(() => diskChartPoints(history, disk, intervalSeconds), [history, disk, intervalSeconds]);
  const hourly = history.resolution === "hour";
  const lines: ChartLine<"used" | "usedMax">[] = hourly
    ? [
        { key: "used", label: t("diskAverage"), color: "var(--chart-1)" },
        { key: "usedMax", label: t("diskMax"), color: "var(--chart-2)" },
      ]
    : [{ key: "used", label: t("used"), color: "var(--chart-1)" }];

  return (
    <MetricChart
      title={t("diskChart", { mount: disk.mount })}
      range={history}
      points={points}
      lines={lines}
      value={f.percent}
      percent
      threshold={threshold}
      thresholdKey={hourly ? "usedMax" : "used"}
    />
  );
}

function InterfaceChart({
  history,
  iface,
  intervalSeconds,
}: {
  history: ServerHistory;
  iface: InterfaceHistory;
  intervalSeconds: number;
}) {
  const t = useTranslations("ServerMetrics");
  const f = useServerFormat();
  const points = useMemo(() => interfaceChartPoints(history, iface, intervalSeconds), [history, iface, intervalSeconds]);

  return (
    <MetricChart
      title={t("interfaceChart", { name: iface.name })}
      range={history}
      points={points}
      lines={[
        { key: "rx", label: t("received"), color: "var(--chart-1)" },
        { key: "tx", label: t("sent"), color: "var(--chart-2)" },
      ]}
      value={f.rate}
    />
  );
}
