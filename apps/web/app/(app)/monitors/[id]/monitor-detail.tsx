"use client";

import { ArrowLeftIcon, PauseIcon, PencilIcon, PlayIcon, SearchXIcon, Trash2Icon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { DegradedBadge } from "@/components/monitors/degraded-badge";
import { MaintenanceBadge } from "@/components/monitors/maintenance-badge";
import { MonitorEditor } from "@/components/monitors/monitor-editor";
import { StatusDot } from "@/components/monitors/status-dot";
import { monitorType, useTypeText } from "@/components/monitors/types";
import { UptimeBar } from "@/components/monitors/uptime-bar";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useAgentSummaries, useLocationName } from "@/hooks/use-agent-summaries";
import {
  useLiveEvents,
  type CheckResultEvent,
  type MonitorStateEvent,
  type NotificationResultEvent,
} from "@/hooks/use-live-events";
import { compareLocations, MASTER } from "@/lib/agents";
import { ApiError } from "@/lib/api";
import {
  barUptime,
  dayBar,
  deleteMonitor,
  getMonitor,
  monitorStats,
  pauseMonitor,
  resumeMonitor,
  STATS_RANGES,
  type Monitor,
  type MonitorStatus,
  type Stats,
  type StatsRange,
} from "@/lib/monitors";

import { Locations } from "./locations";
import { Notifications } from "./notifications";
import { Outages } from "./outages";
import { ResponseChart } from "./response-chart";
import { Results } from "./results";
import { ServerMetricsSection } from "./server-metrics";

type State = { kind: "loading" } | { kind: "missing" } | { kind: "failed" } | { kind: "ready"; monitor: Monitor };

const STATUSES: readonly MonitorStatus[] = ["up", "down", "degraded", "pending", "paused", "maintenance"];

// Adds a live check to its location's series in the 24h stats, whose
// series are every check. One the series already holds, an older one, or
// one during maintenance (which the backend leaves out of its stats)
// changes nothing.
function addCheck(stats: Stats, e: CheckResultEvent): Stats {
  if (e.maintenance) return stats;
  const ms = e.latency_ms;
  const point = { at: e.checked_at, latency_avg_ms: ms, latency_min_ms: ms, latency_max_ms: ms, latency_p95_ms: ms };
  const had = stats.locations.find((l) => l.location === e.location);
  if (!had) {
    const locations = [...stats.locations, { location: e.location, series: [point] }];
    return { ...stats, locations: locations.sort((a, b) => compareLocations(a.location, b.location)) };
  }
  const last = had.series.at(-1);
  if (last && Date.parse(last.at) >= Date.parse(e.checked_at)) return stats;
  return {
    ...stats,
    locations: stats.locations.map((l) => (l === had ? { ...l, series: [...l.series, point] } : l)),
  };
}

// One monitor with its history: live status, uptime per range, the
// response time chart (for a server monitor, its server's metrics instead),
// the last 90 days, its outages, the notifications of its events and its
// latest checks.
// `id` is the route's, unchecked.
export function MonitorDetail({ id: rawId }: { id: string }) {
  const id = /^[1-9]\d*$/.test(rawId) ? Number(rawId) : null;
  const t = useTranslations("Monitor");
  const tm = useTranslations("Monitors");
  const format = useFormatter();
  const typeText = useTypeText();
  const router = useRouter();
  const now = useNow({ updateInterval: 30_000 });
  const [state, setState] = useState<State>(id === null ? { kind: "missing" } : { kind: "loading" });
  const [stats, setStats] = useState<Partial<Record<StatsRange, Stats>>>({});
  const [range, setRange] = useState<StatsRange>("24h");
  // Bumped to read the first page of the outages, the notifications or the
  // checks again.
  const [outagesReload, setOutagesReload] = useState(0);
  const [notificationsReload, setNotificationsReload] = useState(0);
  const [resultsReload, setResultsReload] = useState(0);
  const [locationsReload, setLocationsReload] = useState(0);
  const [agentsReload, setAgentsReload] = useState(0);
  // Bumped to read a server monitor's metrics again; every check brings new
  // ones.
  const [serverReload, setServerReload] = useState(0);
  const [editorOpen, setEditorOpen] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  // To name the agent it runs from, and the agents its checks came from.
  const agents = useAgentSummaries(agentsReload);
  const locationName = useLocationName(agents);

  // The monitor and its stats. The history tables load themselves.
  const load = useCallback(() => {
    if (id === null) return;
    getMonitor(id).then(
      (monitor) => setState({ kind: "ready", monitor }),
      (err: unknown) =>
        setState((s) =>
          err instanceof ApiError && err.status === 404 ? { kind: "missing" } : s.kind === "ready" ? s : { kind: "failed" },
        ),
    );
    for (const r of STATS_RANGES) {
      monitorStats(id, r).then(
        (st) => setStats((all) => ({ ...all, [r]: st })),
        () => {},
      );
    }
  }, [id]);

  useEffect(load, [load]);

  useLiveEvents({
    // Events sent while the stream was down are lost, so read everything again.
    onOpen: () => {
      load();
      setOutagesReload((n) => n + 1);
      setNotificationsReload((n) => n + 1);
      setResultsReload((n) => n + 1);
      setLocationsReload((n) => n + 1);
      setAgentsReload((n) => n + 1);
      setServerReload((n) => n + 1);
    },
    check_result: (e: CheckResultEvent) => {
      if (e.monitor_id !== id) return;
      setStats((all) => (all["24h"] ? { ...all, "24h": addCheck(all["24h"], e) } : all));
      setResultsReload((n) => n + 1);
      setLocationsReload((n) => n + 1);
      setServerReload((n) => n + 1);
    },
    monitor_state: (e: MonitorStateEvent) => {
      if (e.monitor_id !== id || !STATUSES.includes(e.to as MonitorStatus)) return;
      const status = e.to as MonitorStatus;
      setState((s) =>
        s.kind === "ready"
          ? { kind: "ready", monitor: { ...s.monitor, status, status_since: e.at, paused: status === "paused" } }
          : s,
      );
      setOutagesReload((n) => n + 1);
      setLocationsReload((n) => n + 1);
      // A change of status queues notifications.
      setNotificationsReload((n) => n + 1);
    },
    notification_result: (e: NotificationResultEvent) => {
      if (e.monitor_id === id) setNotificationsReload((n) => n + 1);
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
            <Link href="/monitors">{t("back")}</Link>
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

  const { monitor } = state;
  const target = monitorType(monitor.type)?.target(monitor.config) ?? "";
  const since = new Date(monitor.status_since);
  const days = stats["90d"] ? dayBar(stats["90d"].series, now) : null;
  const daysUptime = days ? barUptime(days) : null;
  const chartStats = stats[range];
  // A server monitor measures its server, not a response time.
  const isServer = monitor.type === "server";

  async function togglePause() {
    try {
      const changed = monitor.paused ? await resumeMonitor(monitor.id) : await pauseMonitor(monitor.id);
      setState({ kind: "ready", monitor: changed });
      setOutagesReload((n) => n + 1);
      toast.success(tm(changed.paused ? "pausedToast" : "resumedToast", { name: changed.name }));
    } catch {
      toast.error(tm("failed"));
    }
  }

  async function remove() {
    try {
      await deleteMonitor(monitor.id);
      toast.success(tm("deletedToast", { name: monitor.name }));
      router.push("/monitors");
    } catch {
      toast.error(tm("failed"));
    }
  }

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-4">
        <Link
          href="/monitors"
          className="flex w-fit items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeftIcon className="size-4" />
          {t("back")}
        </Link>
        <div className="flex flex-col gap-4 md:flex-row md:items-start md:justify-between">
          <div className="flex min-w-0 flex-col gap-1.5">
            <h1 className="flex items-center gap-3 font-heading text-xl font-medium tracking-tight">
              <StatusDot status={monitor.status} pulse />
              <span className="truncate">{monitor.name}</span>
              {monitor.status === "maintenance" && <MaintenanceBadge />}
              {monitor.status === "degraded" && <DegradedBadge />}
            </h1>
            <p className="text-sm">
              <span className="font-medium">{tm(`status.${monitor.status}`)}</span>{" "}
              <span className="text-muted-foreground" title={format.dateTime(since, { dateStyle: "full", timeStyle: "medium" })}>
                {t("since", {
                  at: format.dateTime(since, { dateStyle: "medium", timeStyle: "short" }),
                  // `now` ticks every 30 s, so a change that just arrived can be newer.
                  ago: format.relativeTime(since, Math.max(now.getTime(), since.getTime())),
                })}
              </span>
            </p>
            {monitor.status === "degraded" && <p className="text-sm text-warning">{t("degradedExplanation")}</p>}
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              {target && <span className="truncate font-mono">{target}</span>}
              <span>{typeText.name(monitor.type)}</span>
              <span>
                {t("every", {
                  interval: format.number(monitor.interval_seconds, { style: "unit", unit: "second", unitDisplay: "short" }),
                })}
              </span>
              {(monitor.locations.length > 1 || monitor.locations[0] !== MASTER) && (
                <span>{t("runsFrom", { locations: format.list(monitor.locations.map(locationName)) })}</span>
              )}
            </p>
          </div>
          {monitor.host_of_agent != null ? (
            // The agent's settings own the check of its host.
            <p className="max-w-xs shrink-0 text-sm text-muted-foreground">
              {t.rich("hostOfAgent", {
                name: locationName(String(monitor.host_of_agent)),
                link: (chunks) => (
                  <Link href="/admin/agents" className="underline underline-offset-4 hover:text-foreground">
                    {chunks}
                  </Link>
                ),
              })}
            </p>
          ) : (
            <div className="flex shrink-0 gap-2">
              <Button variant="outline" size="sm" onClick={() => setEditorOpen(true)} disabled={!monitorType(monitor.type)}>
                <PencilIcon />
                {tm("edit")}
              </Button>
              <Button variant="outline" size="sm" onClick={() => void togglePause()}>
                {monitor.paused ? <PlayIcon /> : <PauseIcon />}
                {monitor.paused ? tm("resume") : tm("pause")}
              </Button>
              <Button variant="outline" size="sm" onClick={() => setConfirmOpen(true)}>
                <Trash2Icon />
                {tm("delete")}
              </Button>
            </div>
          )}
        </div>
      </div>

      <section aria-label={t("uptime")} className="grid grid-cols-2 gap-px border bg-border shadow-node md:grid-cols-4">
        {STATS_RANGES.map((r) => {
          const st = stats[r];
          return (
            <div key={r} className="flex flex-col gap-1 bg-card px-4 py-3">
              <span className="label-caps text-muted-foreground">{t(`ranges.${r}`)}</span>
              {st ? (
                <>
                  <span className="font-mono text-lg tabular-nums">
                    {st.uptime === null ? "—" : format.number(st.uptime / 100, { style: "percent", maximumFractionDigits: 2 })}
                  </span>
                  {!isServer && (
                    <span className="text-xs text-muted-foreground">
                      {st.latency_avg_ms === null
                        ? t("noChecks")
                        : t("avgLatency", {
                            latency: format.number(Math.round(st.latency_avg_ms), {
                              style: "unit",
                              unit: "millisecond",
                              unitDisplay: "short",
                            }),
                          })}
                    </span>
                  )}
                </>
              ) : (
                <Skeleton className="h-10 w-24" />
              )}
            </div>
          );
        })}
      </section>

      {isServer ? (
        <ServerMetricsSection
          monitorId={monitor.id}
          intervalSeconds={monitor.interval_seconds}
          // A server monitor runs from exactly one place: an agent, or this
          // server once its agent was revoked.
          agentId={monitor.locations[0] !== MASTER ? Number(monitor.locations[0]) : null}
          reload={serverReload}
        />
      ) : (
        <Card>
          <CardHeader>
            <CardTitle>{t("responseTime")}</CardTitle>
            <CardAction>
              <Tabs value={range} onValueChange={(v) => setRange(v as StatsRange)}>
                <TabsList aria-label={t("chartRange")}>
                  {STATS_RANGES.map((r) => (
                    <TabsTrigger key={r} value={r}>
                      {t(`ranges.${r}`)}
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
            </CardAction>
          </CardHeader>
          <CardContent>
            {chartStats ? (
              <ResponseChart stats={chartStats} intervalSeconds={monitor.interval_seconds} agents={agents} />
            ) : (
              <Skeleton className="h-64 w-full" />
            )}
          </CardContent>
        </Card>
      )}

      <section aria-labelledby="locations" className="flex flex-col gap-3">
        <h2 id="locations" className="label-caps text-muted-foreground">
          {t("locations")}
        </h2>
        {/* Saved with other locations, the monitor's states change too. */}
        <Locations key={monitor.locations.join()} monitorId={monitor.id} reload={locationsReload} agents={agents} />
      </section>

      <Card>
        <CardHeader>
          <CardTitle>{t("lastDays")}</CardTitle>
          {days && (
            <CardAction className="font-mono text-xs text-muted-foreground tabular-nums">
              {daysUptime === null ? "—" : format.number(daysUptime / 100, { style: "percent", maximumFractionDigits: 2 })}
            </CardAction>
          )}
        </CardHeader>
        <CardContent>
          {days ? <UptimeBar hours={days} uptime={daysUptime} period="day" className="h-8" /> : <Skeleton className="h-8 w-full" />}
        </CardContent>
      </Card>

      <section aria-labelledby="outages" className="flex flex-col gap-3">
        <h2 id="outages" className="label-caps text-muted-foreground">
          {t("outages")}
        </h2>
        <Outages monitorId={monitor.id} reload={outagesReload} />
      </section>

      <section aria-labelledby="notifications" className="flex flex-col gap-3">
        <h2 id="notifications" className="label-caps text-muted-foreground">
          {t("notifications")}
        </h2>
        <Notifications monitorId={monitor.id} reload={notificationsReload} />
      </section>

      <section aria-labelledby="results" className="flex flex-col gap-3">
        <h2 id="results" className="label-caps text-muted-foreground">
          {t("results")}
        </h2>
        <Results
          key={monitor.locations.join()}
          monitorId={monitor.id}
          reload={resultsReload}
          agents={agents}
          locations={monitor.locations}
        />
      </section>

      <MonitorEditor
        open={editorOpen}
        onOpenChange={setEditorOpen}
        monitor={monitor}
        knownTags={monitor.tags}
        onSaved={(saved) => {
          setState({ kind: "ready", monitor: saved });
          setEditorOpen(false);
        }}
        onChanged={(changed) => setState({ kind: "ready", monitor: changed })}
      />

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{tm("deleteTitle", { name: monitor.name })}</AlertDialogTitle>
            <AlertDialogDescription>{tm("deleteDescription")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{tm("cancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void remove()}>
              {tm("delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
