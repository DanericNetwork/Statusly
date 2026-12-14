"use client";

import { cn } from "cn";
import { ActivityIcon, CpuIcon, TriangleAlertIcon } from "lucide-react";
import Link from "next/link";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { ReachabilityBadge } from "@/components/agents/reachability-badge";
import { StatusDot } from "@/components/monitors/status-dot";
import { useServerFormat } from "@/components/servers/format";
import { BreachMark } from "@/components/servers/snapshot";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useCoalesced } from "@/hooks/use-coalesced";
import { useDuration } from "@/hooks/use-duration";
import { useLiveEvents, type CheckResultEvent, type MonitorStateEvent } from "@/hooks/use-live-events";
import { reachability, type AgentStatus } from "@/lib/agents";
import { usedPercent } from "@/lib/monitors";
import { findBreach, listServers, monitorServer, type Breach, type Server } from "@/lib/servers";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; servers: Server[] };

const AGENT_DOT: Record<AgentStatus, string> = {
  pending: "bg-warning",
  online: "bg-success",
  offline: "bg-destructive",
};

// Every agent's host with its status and newest sample. Breached thresholds
// are marked in the cell and counted on the row. Each sample, status change
// and agent coming or going reads the list again.
export function Servers() {
  const t = useTranslations("Servers");
  const [state, setState] = useState<State>({ kind: "loading" });
  // `now` ticks every 30 s for the "last seen" times.
  const now = useNow({ updateInterval: 30_000 });

  // A list read again keeps the one shown when it fails. Events can come
  // in faster than the backend answers, so reads don't overlap.
  const load = useCoalesced(() =>
    listServers().then(
      (servers) => setState({ kind: "ready", servers }),
      () => setState((s) => (s.kind === "ready" ? s : { kind: "failed" })),
    ),
  );

  useEffect(load, [load]);

  // Only the server monitors of the listed servers, and the checks of their
  // hosts from outside, change what it shows.
  const listed = (monitorId: number) =>
    state.kind === "ready" && state.servers.some((s) => s.monitor?.id === monitorId || s.host_monitor_id === monitorId);

  useLiveEvents({
    // Events sent while the stream was down are lost, so read the list again.
    onOpen: load,
    check_result: (e: CheckResultEvent) => {
      // A check from an agent listed without a server monitor may be the
      // first of one added since; its location is the agent's id.
      const fromBareAgent =
        state.kind === "ready" && state.servers.some((s) => s.monitor === null && String(s.id) === e.location);
      if (listed(e.monitor_id) || fromBareAgent) load();
    },
    monitor_state: (e: MonitorStateEvent) => {
      if (listed(e.monitor_id)) load();
    },
    agent_state: load,
  });

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-64 w-full" />
      </div>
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

  if (state.servers.length === 0) {
    return (
      <Empty className="border border-dashed border-input bg-card/50 py-16">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <CpuIcon />
          </EmptyMedia>
          <EmptyTitle>{t("empty")}</EmptyTitle>
          <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <div className="border bg-card shadow-node">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("name")}</TableHead>
            <TableHead>{t("status")}</TableHead>
            <TableHead className="text-right">{t("cpu")}</TableHead>
            <TableHead className="text-right">{t("memory")}</TableHead>
            <TableHead className="hidden text-right md:table-cell">{t("disk")}</TableHead>
            <TableHead className="hidden text-right lg:table-cell">{t("uptime")}</TableHead>
            <TableHead className="hidden sm:table-cell">{t("lastSeen")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {state.servers.map((server) => (
            <ServerRow key={server.id} server={server} now={now} onMonitored={load} />
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

// The disk the row shows: the fullest breached one if any, else the
// fullest one.
function shownDisk(server: Server): { mount: string; percent: number; breach: Breach | undefined } | null {
  let breach: Breach | undefined;
  for (const b of server.breaches) {
    if (b.metric === "disk" && (!breach || b.value > breach.value)) breach = b;
  }
  if (breach) return { mount: breach.mount ?? "", percent: breach.value, breach };
  const disks = server.latest?.disks ?? [];
  if (disks.length === 0) return null;
  const fullest = disks.reduce((a, b) => (b.used_percent > a.used_percent ? b : a));
  return { mount: fullest.mount, percent: fullest.used_percent, breach: undefined };
}

function ServerRow({ server, now, onMonitored }: { server: Server; now: Date; onMonitored: () => void }) {
  const t = useTranslations("Servers");
  const [adding, setAdding] = useState(false);
  const tm = useTranslations("Monitors");
  const ta = useTranslations("Agents");
  const tsm = useTranslations("ServerMetrics");
  const format = useFormatter();
  const f = useServerFormat();
  const duration = useDuration();
  const { latest, monitor, breaches } = server;
  const seen = server.last_seen_at ? new Date(server.last_seen_at) : null;
  const memory = latest ? usedPercent(latest.memory_used_bytes, latest.memory_total_bytes) : null;
  const disk = shownDisk(server);
  const cpuBreach = findBreach(breaches, "cpu");
  const loadBreach = findBreach(breaches, "load");
  const memoryBreach = findBreach(breaches, "memory");
  const swapBreach = findBreach(breaches, "swap");

  // One click to a server monitor with the default thresholds; they can be
  // changed on the monitor afterwards.
  async function addMonitor() {
    setAdding(true);
    try {
      await monitorServer(server);
      toast.success(t("monitorAdded", { name: server.name }));
      onMonitored();
    } catch {
      toast.error(t("monitorFailed"));
    } finally {
      setAdding(false);
    }
  }

  return (
    <TableRow>
      <TableCell>
        <div className="flex min-w-0 flex-col items-start gap-0.5">
          <Link href={`/servers/${server.id}`} className="max-w-full truncate font-medium hover:underline">
            {server.name}
          </Link>
          {server.hostname && <span className="max-w-full truncate font-mono text-xs text-muted-foreground">{server.hostname}</span>}
          {breaches.length > 0 && (
            <Badge variant="destructive">
              <TriangleAlertIcon aria-hidden />
              {t("breaches", { count: breaches.length })}
            </Badge>
          )}
        </div>
      </TableCell>
      <TableCell>
        {server.status !== "online" ? (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="outline">
              <span aria-hidden className={cn("size-1.5 rounded-full", AGENT_DOT[server.status])} />
              {ta(`statuses.${server.status}`)}
            </Badge>
            {/* Whether the server is down or only its agent stopped. */}
            {server.host_monitor_id != null && (
              <ReachabilityBadge reachability={reachability(server.host_status, server.host_probe)} />
            )}
          </div>
        ) : monitor ? (
          <span className="flex items-center gap-2">
            <StatusDot status={monitor.status} pulse />
            {tm(`status.${monitor.status}`)}
          </span>
        ) : (
          <div className="flex flex-col items-start gap-1">
            <span className="text-muted-foreground">{t("noMonitor")}</span>
            <Button variant="outline" size="sm" disabled={adding} onClick={() => void addMonitor()}>
              <ActivityIcon />
              {t("monitorServer")}
            </Button>
          </div>
        )}
      </TableCell>
      <Metric
        value={latest ? f.percent(latest.cpu_percent) : null}
        breach={cpuBreach}
        detail={
          latest && (
            <span className={cn("flex items-center gap-1", loadBreach && "text-destructive")}>
              <BreachMark breach={loadBreach} />
              {t("load", { load: f.load(latest.load1) })}
            </span>
          )
        }
      />
      <Metric
        value={memory === null ? null : f.percent(memory)}
        breach={memoryBreach}
        detail={
          latest &&
          // Swap has no column: past its threshold it takes the line under
          // memory.
          (swapBreach ? (
            <span className="flex items-center gap-1 text-destructive">
              <BreachMark breach={swapBreach} />
              {t("swap", { percent: f.percent(swapBreach.value) })}
            </span>
          ) : (
            tsm("usedOf", { used: f.bytes(latest.memory_used_bytes), total: f.bytes(latest.memory_total_bytes) })
          ))
        }
      />
      <Metric
        className="hidden md:table-cell"
        value={disk ? f.percent(disk.percent) : null}
        breach={disk?.breach}
        detail={disk && <span className="max-w-32 truncate font-mono">{disk.mount}</span>}
      />
      <TableCell className="hidden text-right font-mono text-xs tabular-nums lg:table-cell">
        {latest ? duration(latest.uptime_seconds * 1000) : <span className="text-muted-foreground">—</span>}
      </TableCell>
      <TableCell
        className="hidden sm:table-cell"
        title={seen ? format.dateTime(seen, { dateStyle: "full", timeStyle: "medium" }) : undefined}
      >
        {/* `now` ticks every 30 s, so a sample that just arrived can be newer. */}
        {seen ? format.relativeTime(seen, Math.max(now.getTime(), seen.getTime())) : t("never")}
      </TableCell>
    </TableRow>
  );
}

// A number of the newest sample, right-aligned, with a line under it. A
// breached one is in the destructive colour with a warning mark.
function Metric({
  value,
  breach,
  detail,
  className,
}: {
  value: string | null;
  breach: Breach | undefined;
  detail: React.ReactNode;
  className?: string;
}) {
  return (
    <TableCell className={cn("text-right", className)}>
      {value === null ? (
        <span className="text-muted-foreground">—</span>
      ) : (
        <div className="flex flex-col items-end gap-0.5">
          <span className={cn("flex items-center gap-1 font-mono tabular-nums", breach && "text-destructive")}>
            <BreachMark breach={breach} />
            {value}
          </span>
          {detail && <span className="flex text-xs text-muted-foreground">{detail}</span>}
        </div>
      )}
    </TableCell>
  );
}
